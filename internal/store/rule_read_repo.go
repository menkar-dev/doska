package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/workflow"
)

const ruleIssueCols = `t.seq, st.project_prefix, COALESCE(t.project, ''), t.type, t.title, t.priority, t.assignee, t.due, t.start_date,
	t.points, t.hours, t.value, COALESCE(sp.name, ''), COALESCE(fv.name, ''), st.status_key, st.label, st.category,
	COALESCE((SELECT string_agg(g.tag, chr(10) ORDER BY g.tag) FROM task_tags g WHERE g.task_id = t.id), ''),
	COALESCE((SELECT pp.prefix || '-' || pt.seq FROM task_links pl JOIN tasks pt ON pt.id = pl.src JOIN projects pp ON pp.key = pt.project
		WHERE pl.kind = 'parent' AND pl.dst = t.id AND pt.project = t.project), '')`

// ruleReadRepo answers the reads of a rule: its own project, and of a neighbour in another only whether it is closed.
type ruleReadRepo struct {
	tx  *sql.Tx
	now func() time.Time
}

var _ issue.NeighbourReads = ruleReadRepo{}

const queryCanceled = "57014"

// minRead: the limit of a read holds for the return to the savepoint too, and that one must not be cut short.
const minRead = 5 * time.Millisecond

// read reads inside the write in the time left. The savepoint gives the limit of time back and keeps the write
// alive after an error; a cancelled context would close its connection instead.
func (r ruleReadRepo) read(ctx context.Context, left time.Duration, fn func(q Querier) error) error {
	if left < minRead {
		return issue.ErrRuleTime
	}
	if r.tx == nil {
		return &issue.RuleLostError{Err: errors.New("a rule reads only inside a write")}
	}
	until := time.Now().Add(left)
	if _, err := r.tx.ExecContext(ctx, fmt.Sprintf("SAVEPOINT doska_rule; SET LOCAL statement_timeout = %d", left.Milliseconds()+1)); err != nil {
		return &issue.RuleLostError{Err: err}
	}
	err := fn(ruleQuerier{r.tx, until})
	if _, back := r.tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT doska_rule; RELEASE SAVEPOINT doska_rule"); back != nil {
		return &issue.RuleLostError{Err: errors.Join(back, err)}
	}
	var pg *pgconn.PgError
	switch {
	case err != nil && time.Now().After(until): // whatever it says, it was cut short
		return issue.ErrRuleTime
	case err == nil, errors.Is(err, i18n.ErrInvalid), errors.Is(err, i18n.ErrNotFound):
		return err
	case errors.Is(err, issue.ErrRuleTime), errors.As(err, &pg) && pg.Code == queryCanceled:
		return issue.ErrRuleTime
	}
	log.Printf("read of a rule: %v", err)
	return issue.ErrRuleRead
}

// ruleQuerier starts no query after the time of the read: one read may take several.
type ruleQuerier struct {
	Querier
	until time.Time
}

func (q ruleQuerier) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if time.Now().After(q.until) {
		return nil, issue.ErrRuleTime
	}
	return q.Querier.QueryContext(ctx, query, args...)
}

func (q ruleQuerier) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if time.Now().After(q.until) { // a context cancelled beforehand gives an error and does not reach the connection
		var stop context.CancelFunc
		ctx, stop = context.WithCancel(ctx)
		stop()
	}
	return q.Querier.QueryRowContext(ctx, query, args...)
}

func scanRuleIssue(rows *sql.Rows, project string, more ...any) (*issue.RuleNeighbour, error) {
	s, st := &issue.State{}, &workflow.WStatus{}
	n := &issue.RuleNeighbour{State: s, Status: st}
	var seq, points, value sql.NullInt64
	var hours sql.NullFloat64
	var due, start sql.NullString
	var prefix, labels string
	if err := rows.Scan(append([]any{&seq, &prefix, &s.Project, &s.Type, &s.Title, &s.Priority, &s.Assignee, &due, &start,
		&points, &hours, &value, &s.SprintName, &s.FixVersion, &st.Key, &st.Label, &st.Category, &labels, &n.Parent}, more...)...); err != nil {
		return nil, err
	}
	if s.Project != project {
		return &issue.RuleNeighbour{Hidden: true, Status: &workflow.WStatus{Category: st.Category}}, nil
	}
	if seq.Valid {
		s.Key = taskKey(prefix, &seq.Int64)
	}
	s.Due, s.Start = due.String, start.String
	if points.Valid {
		v := int(points.Int64)
		s.Points = &v
	}
	if value.Valid {
		v := int(value.Int64)
		s.Value = &v
	}
	if hours.Valid {
		s.Hours = &hours.Float64
	}
	if labels != "" {
		n.Labels = strings.Split(labels, "\n")
	}
	return n, nil
}

func ruleIssues(ctx context.Context, q Querier, project, query string, total *int, args ...any) ([]*issue.RuleNeighbour, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.RuleNeighbour
	for rows.Next() {
		var more []any
		if total != nil {
			more = append(more, total)
		}
		n, err := scanRuleIssue(rows, project, more...)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (r ruleReadRepo) RuleIssue(ctx context.Context, key, project string, left time.Duration) (*issue.RuleNeighbour, error) {
	var out *issue.RuleNeighbour
	err := r.read(ctx, left, func(q Querier) error {
		id, err := ResolveRef(ctx, q, key)
		if errors.Is(err, i18n.ErrNotFound) || errors.Is(err, i18n.ErrInvalid) { // no such issue, or not a key at all
			return nil
		}
		if err != nil {
			return err
		}
		got, err := ruleIssues(ctx, q, project, `SELECT `+ruleIssueCols+` FROM `+taskFrom+` WHERE t.id = ? AND t.project = ?`, nil, id, project)
		if len(got) > 0 {
			out = got[0]
		}
		return err
	})
	return out, err
}

// the links of an issue by the word a rule names them with
var ruleRelations = map[string]string{
	luaapi.RelSubtasks:     "l.kind = 'parent' AND l.src = ? AND t.id = l.dst",
	luaapi.RelBlocks:       "l.kind = 'blocks' AND l.src = ? AND t.id = l.dst",
	luaapi.RelBlockedBy:    "l.kind = 'blocks' AND l.dst = ? AND t.id = l.src",
	luaapi.RelDuplicates:   "l.kind = 'duplicates' AND l.src = ? AND t.id = l.dst",
	luaapi.RelDuplicatedBy: "l.kind = 'duplicates' AND l.dst = ? AND t.id = l.src",
	luaapi.RelRelatesTo:    "l.kind = 'relates_to' AND (l.src = ? OR l.dst = ?) AND t.id = l.src + l.dst - ?",
}

func (r ruleReadRepo) RuleRelated(ctx context.Context, task int64, key, kind, project string, left time.Duration) ([]*issue.RuleNeighbour, error) {
	var out []*issue.RuleNeighbour
	err := r.read(ctx, left, func(q Querier) error {
		if task == 0 {
			id, err := ResolveRef(ctx, q, key)
			if errors.Is(err, i18n.ErrNotFound) || errors.Is(err, i18n.ErrInvalid) {
				return nil
			}
			if err != nil {
				return err
			}
			own, err := ruleIssues(ctx, q, project, `SELECT `+ruleIssueCols+` FROM `+taskFrom+` WHERE t.id = ? AND t.project = ?`, nil, id, project)
			if err != nil || len(own) == 0 {
				return err
			}
			task = id
		}
		args := []any{task}
		if kind == luaapi.RelRelatesTo {
			args = append(args, task, task)
		}
		var err error
		out, err = ruleIssues(ctx, q, project, `SELECT `+ruleIssueCols+` FROM task_links l, `+taskFrom+` WHERE `+ruleRelations[kind]+
			` ORDER BY st.category IN (`+closedCategoriesSQL+`), t.id LIMIT `+fmt.Sprint(luaapi.MaxFound), nil, args...)
		return err
	})
	return out, err
}

// ruleReader is the one who makes the change, with the sight of the rule: its own project and no other.
func ruleReader(ctx context.Context, project string) context.Context {
	p := &issue.Principal{Roles: map[string]string{project: issue.RoleViewer}}
	if w := issue.WriterOf(ctx); w != nil {
		p.UserID, p.Name, p.Author, p.Owner = w.UserID, w.Name, w.Author, w.Owner
	}
	return issue.WithWriter(ctx, p)
}

func (r ruleReadRepo) RuleSearch(ctx context.Context, jql string, values []string, project string, left time.Duration) ([]*issue.RuleNeighbour, int, error) {
	var out []*issue.RuleNeighbour
	total := 0
	err := r.read(ctx, left, func(q Querier) error {
		ctx := ruleReader(ctx, project)
		jq, err := CompileRuleJQL(ctx, q, jql, values, r.now())
		if err != nil {
			return err
		}
		where, order := "t.project = ?", " ORDER BY t.id"
		args := []any{project}
		if jq.Where != "" {
			where, args = "("+jq.Where+") AND "+where, append(jq.Args, project)
		}
		if jq.Order != "" {
			order = jq.Order
		}
		out, err = ruleIssues(ctx, q, project, `SELECT `+ruleIssueCols+`, COUNT(*) OVER () FROM `+taskFrom+` WHERE `+where+order+
			` LIMIT `+fmt.Sprint(luaapi.MaxFound), &total, args...)
		return err
	})
	return out, total, err
}
