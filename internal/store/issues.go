package store

import (
	"context"
	"database/sql"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// NewTask — вход создания; правила и сценарий живут в internal/issue, здесь только запись.
type NewTask = issue.NewTask

// Issues — репозиторий задач для сценариев сервиса.
func (s *Store) Issues() issue.Repo { return issueRepo{s} }

type issueRepo struct{ s *Store }

// CheckWrite — права на запись в проект, родителя и блокирующие задачи.
func (r issueRepo) CheckWrite(ctx context.Context, project string, parent int64, blockedBy []int64) error {
	if err := requireWrite(ctx, project); err != nil {
		return err
	}
	if parent != 0 {
		if err := r.s.canWriteTask(ctx, parent); err != nil {
			return err
		}
	}
	return r.s.writeIDs(ctx, blockedBy...)
}

func (r issueRepo) Write(ctx context.Context, fn func(issue.Tx) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(issueTx{r.s, tx}) })
}

type issueTx struct {
	s  *Store
	tx *sql.Tx
}

// Insert пишет строку задачи; поиск и «нет проекта» выводятся из полей.
func (t issueTx) Insert(r issue.Row) (int64, error) {
	now := t.s.Stamp()
	var doneAt, due, start any
	if r.Done {
		doneAt = now
	}
	if r.Due != "" {
		due = r.Due
	}
	if r.Start != "" {
		start = r.Start
	}
	return InsertID(t.tx, `INSERT INTO tasks
		(title, description, status, project, priority, assignee, refs, due, points, hours, value, rank, search, created_at, updated_at, done_at, type, seq, fix_version, sprint, start_date)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Title, r.Description, r.Status, t.s.Dialect.noProject(r.Project), r.Priority, NormAssignee(r.Assignee),
		r.Refs, due, r.Points, r.Hours, r.Value, r.Rank,
		searchText(r.Title, r.Description, r.Refs, r.Project), now, now, doneAt, r.Type, r.Seq, r.FixVersion, r.Sprint, start)
}

func (t issueTx) NextRank() (string, error) {
	var last sql.NullString
	if err := t.tx.QueryRow(`SELECT MAX(rank) FROM tasks`).Scan(&last); err != nil {
		return "", err
	}
	return rankAfter(last.String), nil
}

func (t issueTx) RankOverflow(rank string) bool { return len(rank) > rankMaxLen }

func (t issueTx) Rebalance() error { return rebalanceTx(t.tx) }

func (t issueTx) EnsureLabels(tags []string, create bool, author string) error {
	return t.s.ensureLabels(t.tx, tags, create, author)
}

func (t issueTx) AddTags(id int64, tags []string) error {
	for _, tag := range tags {
		if _, err := t.tx.Exec(`INSERT INTO task_tags(task_id, tag) VALUES (?,?)`, id, tag); err != nil {
			return err
		}
	}
	return nil
}

func (t issueTx) LogCreated(id int64, author string, c issue.Created) (int64, error) {
	var why Paren
	if c.ViaSprint {
		why = Paren{i18n.Key("ev.why_sprint")}
	}
	msg := ev("ev.created", Typ(c.Type), stOf(c.Workflow, c.Status), why)
	if c.Points != nil {
		msg = ev("ev.created_sp", Typ(c.Type), stOf(c.Workflow, c.Status), why, *c.Points)
	}
	return t.s.logIDTx(t.tx, id, author, msg)
}

func (t issueTx) Mention(id, entry int64, author, text string) error {
	return t.s.mentionTx(t.tx, id, entry, author, text, "")
}

func (t issueTx) LogEvents(id int64, author string, events []i18n.M) error {
	for _, e := range events {
		if err := t.s.logTx(t.tx, id, author, e); err != nil {
			return err
		}
	}
	return nil
}

func (t issueTx) Link(id int64, kind string, other int64, author string) error {
	return t.s.linkTx(t.tx, id, kind, other, author)
}

func (t issueTx) TypeConflict(id int64) error { return typeConflict(t.tx, id) }
