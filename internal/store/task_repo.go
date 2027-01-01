package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

type taskRepo struct {
	q            Querier
	now          func() time.Time
	archiveAfter func() time.Duration // read on every query: tests replace it after construction
}

func (s *Store) taskRepo() taskRepo {
	return taskRepo{q: s.DB, now: func() time.Time { return s.Now() }, archiveAfter: func() time.Duration { return s.archiveAfter }}
}

func (s *Store) TaskRepo() issue.TaskRepo { return s.taskRepo() }

// The argument is the number of the nearest planned sprint, 0 if none.
const NextSprintSQL = `((` + inDraftSQL + ` AND st.category NOT IN ('done', 'cancelled')) OR COALESCE(sp.id, 0) = NULLIF(?, 0))`

const taskFrom = `tasks t JOIN task_state st ON st.task_id = t.id LEFT JOIN versions fv ON fv.id = t.fix_version LEFT JOIN sprints sp ON sp.id = t.sprint`

const taskCols = `t.id, t.title, t.description, st.status_key, COALESCE(t.project, ''), t.priority, t.assignee, t.refs,
	t.due, t.points, t.hours, t.value, t.rank, t.created_at, t.updated_at, t.done_at,
	st.label, st.category, st.color, st.workflow_id, st.project_name, st.project_color, st.project_archived,
	t.type, t.seq, st.project_prefix, t.fix_version, COALESCE(fv.name, ''), fv.release_date, sp.id, COALESCE(sp.name, ''), COALESCE(sp.state, ''),
	t.remaining_min, (SELECT COALESCE(SUM(w.minutes), 0) FROM worklogs w WHERE w.task_id = t.id), t.start_date, st.queue, t.custom, ` + inDraftSQL + `, t.assignee_id, t.author_id`

type scanner interface{ Scan(dest ...any) error }

func scanTask(r scanner) (*Task, error) {
	var t Task
	var due, doneAt, start, release sql.NullString
	var points, value sql.NullInt64
	var hours sql.NullFloat64
	var seq, fixv, spr, assignee, author sql.NullInt64
	var remaining sql.NullInt64
	var prefix string
	var next bool
	if err := r.Scan(&t.ID, &t.Title, &t.Description, &t.Status, &t.Project, &t.Priority, &t.Assignee, &t.Refs,
		&due, &points, &hours, &value, &t.Rank, &t.CreatedAt, &t.UpdatedAt, &doneAt,
		&t.StatusLabel, &t.Category, &t.StatusColor, &t.WorkflowID, &t.ProjectName, &t.ProjectColor, &t.ProjectArchived,
		&t.Type, &seq, &prefix, &fixv, &t.FixVersion, &release, &spr, &t.SprintName, &t.SprintState, &remaining, &t.SpentMin, &start, &t.Queue, &t.Custom, &next, &assignee, &author); err != nil {
		return nil, err
	}
	t.AssigneeID, t.AssigneeLinked = assignee.Int64, assignee.Valid
	t.AuthorID = author.Int64
	if seq.Valid {
		v := seq.Int64
		t.Seq = &v
		t.Key = taskKey(prefix, t.Seq)
	}
	if fixv.Valid {
		v := fixv.Int64
		t.FixVersionID = &v
	}
	t.ReleaseDate = release.String
	if spr.Valid {
		v := spr.Int64
		t.SprintID = &v
	}
	t.NextSprint = next
	if remaining.Valid {
		v := int(remaining.Int64)
		t.ExplicitMin = &v
	}
	t.Spent = minToHours(t.SpentMin)
	t.Due, t.DoneAt, t.Start = due.String, doneAt.String, start.String
	if points.Valid {
		p := int(points.Int64)
		t.Points = &p
	}
	if hours.Valid {
		h := hours.Float64
		t.Hours = &h
	}
	if value.Valid {
		v := int(value.Int64)
		t.Value = &v
	}
	if t.RemainingMin = issue.RemainingMin(t.ExplicitMin, t.Hours, t.SpentMin); t.RemainingMin != nil {
		h := minToHours(*t.RemainingMin)
		t.RemainingHours = &h
	}
	return &t, nil
}

func getTx(ctx context.Context, q Querier, id int64) (*Task, error) {
	t, err := scanTask(q.QueryRowContext(ctx, `SELECT `+taskCols+` FROM `+taskFrom+` WHERE t.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, taskNotFound(id)
	}
	return t, err
}

func (r taskRepo) decorate(ctx context.Context, tasks []*Task) error {
	return r.decorateIn(ctx, r.q, tasks)
}

// In a dry run q must be the transaction, or a pool of one connection hangs and step edits are not seen.
func (r taskRepo) decorateIn(ctx context.Context, q Querier, tasks []*Task) error {
	if len(tasks) == 0 {
		return nil
	}
	if err := decorateChecklists(ctx, q, tasks); err != nil {
		return err
	}
	byID := map[int64]*Task{}
	for _, t := range tasks {
		byID[t.ID] = t
		t.Tags = []string{}
		t.BlockedByOpen = []string{}
		t.PriorityLabel = PriorityLabel(t.Priority)
		t.ReadOnly = !issue.WriterOf(ctx).CanOn(issue.PermEdit, t.Project, t.AssigneeID, t.AuthorID)
		if t.Value != nil && t.Points != nil && *t.Points > 0 {
			sc := scoreOf(*t.Value, *t.Points)
			t.Score = &sc
		}
		if t.Due != "" && !workflow.IsClosed(t.Category) && t.Due < r.now().Format(DateLayout) {
			t.Overdue = true
		}
	}
	labels := map[string]*issue.Label{}
	rows, err := q.QueryContext(ctx, `SELECT g.task_id, l.key, l.name, l.color FROM task_tags g JOIN labels l ON l.key = g.tag ORDER BY l.key`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var l issue.Label
		if err := rows.Scan(&id, &l.Key, &l.Name, &l.Color); err != nil {
			rows.Close()
			return err
		}
		if t := byID[id]; t != nil {
			if labels[l.Key] == nil {
				labels[l.Key] = &l
			}
			t.Tags = append(t.Tags, l.Key)
			t.LabelInfo = append(t.LabelInfo, labels[l.Key])
		}
	}
	rows.Close()
	if err := markBranches(ctx, q, byID); err != nil {
		return err
	}
	if err := markPulls(ctx, q, byID); err != nil {
		return err
	}

	rows, err = q.QueryContext(ctx, `SELECT l.kind, l.src, l.dst, ost.category, o.points, o.title, o.seq, ost.project_prefix, o.project, s.project
		FROM task_links l JOIN tasks s ON s.id = l.src JOIN tasks o ON o.id = CASE l.kind WHEN '`+linkBlocks+`' THEN l.src ELSE l.dst END
		JOIN task_state ost ON ost.task_id = o.id
		WHERE l.kind IN ('`+linkBlocks+`', 'parent') ORDER BY l.src`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, cat string
		var src, dst int64
		var pts, oseq sql.NullInt64
		var otitle, oprefix string
		var oproject, sproject sql.NullString
		if err := rows.Scan(&kind, &src, &dst, &cat, &pts, &otitle, &oseq, &oprefix, &oproject, &sproject); err != nil {
			return err
		}
		switch kind {
		case linkBlocks:
			if t := byID[dst]; t != nil && !workflow.IsClosed(cat) && canSee(ctx, oproject.String) {
				t.OpenBlockers = append(t.OpenBlockers, src)
				var sq *int64
				if oseq.Valid {
					sq = &oseq.Int64
				}
				br := BlockerRef{ID: src, Key: taskKey(oprefix, sq), Title: otitle}
				t.BlockerRefs = append(t.BlockerRefs, br)
				t.BlockedByOpen = append(t.BlockedByOpen, br.Handle())
			}
		case "parent":
			// the number of an invisible parent is not given out: the card shows an empty hidden link
			if t := byID[dst]; t != nil && canSee(ctx, sproject.String) {
				t.Parent = src
			}
			// an invisible subtask stays out of the summary of a visible parent
			if t := byID[src]; t != nil && cat != "cancelled" && canSee(ctx, oproject.String) {
				if t.Subtasks == nil {
					t.Subtasks = &Rollup{}
				}
				r := t.Subtasks
				r.Total++
				if pts.Valid {
					r.Points += int(pts.Int64)
				} else {
					r.Unestimated++
				}
				if cat == "done" {
					r.Done++
					if pts.Valid {
						r.DonePoints += int(pts.Int64)
					}
				}
			}
		}
	}
	return rows.Err()
}

// The service decides the visibility of the neighbours.
func (r taskRepo) Links(ctx context.Context, id int64) ([]issue.TaskLink, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT l.kind, l.src = ?, o.id, o.type, o.seq, ost.project_prefix, o.title, ost.status_key, ost.label, ost.category, ost.color, o.priority, o.points, o.project
		FROM task_links l JOIN tasks o ON o.id = CASE WHEN l.src = ? THEN l.dst ELSE l.src END
		JOIN task_state ost ON ost.task_id = o.id
		WHERE l.src = ? OR l.dst = ? ORDER BY o.rank`, id, id, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.TaskLink
	for rows.Next() {
		var l issue.TaskLink
		var pts, seq sql.NullInt64
		var prefix string
		var oproject sql.NullString
		ref := &l.Ref
		if err := rows.Scan(&l.Kind, &l.Outgoing, &ref.ID, &ref.Type, &seq, &prefix, &ref.Title, &ref.Status, &ref.StatusLabel, &ref.Category, &ref.StatusColor, &ref.Priority, &pts, &oproject); err != nil {
			return nil, err
		}
		l.Project = oproject.String
		if seq.Valid {
			ref.Key = taskKey(prefix, &seq.Int64)
		}
		if pts.Valid {
			p := int(pts.Int64)
			ref.Points = &p
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (r taskRepo) Assignee(ctx context.Context, id int64) (string, int64, error) {
	var name sql.NullString
	var user sql.NullInt64
	err := r.q.QueryRowContext(ctx, `SELECT assignee, assignee_id FROM tasks WHERE id = ?`, id).Scan(&name, &user)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	return name.String, user.Int64, err
}

func (r taskRepo) AuthorID(ctx context.Context, id int64) (int64, error) {
	var who sql.NullInt64
	err := r.q.QueryRowContext(ctx, `SELECT author_id FROM tasks WHERE id = ?`, id).Scan(&who)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return who.Int64, err
}

func (r taskRepo) ProjectOf(ctx context.Context, id int64) (string, bool, error) {
	var p sql.NullString
	err := r.q.QueryRowContext(ctx, `SELECT project FROM tasks WHERE id = ?`, id).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return p.String, err == nil, err
}

// Also by a former key.
func (r taskRepo) ResolveRef(ctx context.Context, ref string) (int64, error) {
	return ResolveRef(ctx, r.q, ref)
}

func (r taskRepo) CardCounts(ctx context.Context, project string) (map[int64]issue.CardCount, error) {
	of := ` IN (SELECT id FROM tasks t WHERE t.project = ?` + AndVis(ctx, "t.project") + `)`
	rows, err := r.q.QueryContext(ctx, `SELECT x.task_id, SUM(x.comments), SUM(x.files) FROM (
		SELECT task_id, 1 AS comments, 0 AS files FROM entries WHERE kind = 'comment' AND deleted_at IS NULL AND task_id`+of+`
		UNION ALL SELECT task_id, 0, 1 FROM attachments WHERE task_id`+of+`) x GROUP BY x.task_id`, project, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]issue.CardCount{}
	for rows.Next() {
		var id int64
		var n issue.CardCount
		if err := rows.Scan(&id, &n.Comments, &n.Files); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// Signatures to offer, in byte order.
func (r taskRepo) Assignees(ctx context.Context) ([]string, error) {
	all, err := suggestRepo{q: r.q}.Assignees(ctx, false)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, a := range all {
		out = append(out, a.Name)
	}
	slices.Sort(out)
	return out, nil
}

func (r taskRepo) Task(ctx context.Context, id int64) (*Task, bool, error) {
	t, err := scanTask(r.q.QueryRowContext(ctx, `SELECT `+taskCols+` FROM `+taskFrom+` WHERE t.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return t, true, r.decorate(ctx, []*Task{t})
}

func (r taskRepo) List(ctx context.Context, f Filter) ([]*Task, error) {
	var where []string
	var args []any
	if vis, va := VisSQL(ctx, "t.project"); vis != "" {
		where = append(where, vis)
		args = append(args, va...)
	}
	if f.Backlog {
		f.Category = []string{"backlog"}
		// The backlog holds what no open sprint took, including what came back from a closed one.
		where = append(where, "(sp.id IS NULL OR sp.state = 'closed')")
		if f.Sort == "" {
			f.Sort = "rank"
		}
	}
	in := func(col string, vals []string) {
		ph := make([]string, len(vals))
		for i, v := range vals {
			ph[i] = "?"
			args = append(args, v)
		}
		where = append(where, col+" IN ("+strings.Join(ph, ",")+")")
	}
	if len(f.Status) > 0 {
		known := map[string]bool{}
		all, err := statusRepo{q: r.q}.visibleAll(ctx)
		if err != nil {
			return nil, err
		}
		for _, s := range all {
			known[s.Key] = true
		}
		for _, st := range f.Status {
			if !known[st] {
				if strings.EqualFold(st, LegacyBlockedKey) {
					return nil, i18n.Invalid("err.task.blocked_gone")
				}
				return nil, i18n.Invalid("err.task.status_unknown", st)
			}
		}
		in("st.status_key", f.Status)
	}
	if len(f.Category) > 0 {
		for _, c := range f.Category {
			if !workflow.ValidCategory(c) {
				return nil, i18n.Invalid("err.jql.category", c)
			}
		}
		in("st.category", f.Category)
	}
	if f.Queued {
		where = append(where, "(st.category <> 'backlog' OR sp.state IN ('planned', 'active'))")
	}
	if len(f.Type) > 0 {
		var types issue.Types
		for i, v := range f.Type {
			if key, ok := issue.StandardKey(v); ok {
				f.Type[i] = key
				continue
			}
			if types == nil {
				var err error
				if types, err = ReadTypes(ctx, r.q); err != nil {
					return nil, err
				}
			}
			t, err := types.Norm(v)
			if err != nil {
				return nil, err
			}
			f.Type[i] = t
		}
		in("t.type", f.Type)
	}
	switch v := strings.TrimSpace(f.FixVersion); {
	case v == "":
	case strings.EqualFold(v, "none"):
		where = append(where, "t.fix_version IS NULL")
	default:
		if n, err := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64); err == nil {
			where = append(where, "t.fix_version = ?")
			args = append(args, n)
		} else {
			where = append(where, "fv.name = ?")
			args = append(args, v)
		}
	}
	switch v := strings.TrimSpace(f.Sprint); {
	case v == "":
	case strings.EqualFold(v, "none"), strings.EqualFold(v, "backlog"):
		where = append(where, "sp.id IS NULL")
	case strings.EqualFold(v, "active"):
		where = append(where, "sp.state = 'active'")
	case strings.EqualFold(v, "next"):
		id, _, err := NextPlannedID(ctx, r.q)
		if err != nil {
			return nil, err
		}
		where = append(where, NextSprintSQL)
		args = append(args, id)
	default:
		// Frozen members include issues reopened and taken out after the close.
		if n, err := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64); err == nil {
			where = append(where, "(sp.id = ? OR t.id IN (SELECT task_id FROM sprint_tasks WHERE sprint_id = ?))")
			args = append(args, n, n)
		} else {
			where = append(where, `(sp.name = ? OR t.id IN (SELECT m.task_id FROM sprint_tasks m JOIN sprints x ON x.id = m.sprint_id
				WHERE x.name = ?))`)
			args = append(args, v, v)
		}
	}
	if f.NextMarked {
		where = append(where, inDraftSQL)
	}
	var jq *JQLQuery
	if strings.TrimSpace(f.JQL) != "" {
		var err error
		if jq, err = CompileJQL(ctx, r.q, f.JQL, r.now()); err != nil {
			return nil, err
		}
		if jq.Where != "" {
			where = append(where, jq.Where)
			args = append(args, jq.Args...)
		}
	}
	for _, src := range f.Also {
		q, err := CompileJQL(ctx, r.q, src, r.now())
		if err != nil {
			return nil, err
		}
		if q.Where != "" {
			where = append(where, q.Where)
			args = append(args, q.Args...)
		}
	}
	if len(f.IDs) > 0 {
		ph := make([]string, len(f.IDs))
		for i, id := range f.IDs {
			ph[i] = "?"
			args = append(args, id)
		}
		where = append(where, "t.id IN ("+strings.Join(ph, ",")+")")
		f.ArchivedProject, f.IncludeArchived = true, true
	}
	if f.Project != "" {
		where = append(where, "t.project = ?")
		args = append(args, f.Project)
	} else if !f.ArchivedProject && (jq == nil || !jq.Projects) {
		where = append(where, "NOT st.project_archived")
	}
	if f.Tag != "" {
		where = append(where, "EXISTS (SELECT 1 FROM task_tags g WHERE g.task_id = t.id AND g.tag = ?)")
		args = append(args, strings.ToLower(strings.TrimPrefix(f.Tag, "#")))
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		cond, targs := TextMatch("t.search", strings.ToLower(q))
		args = append(args, targs...)
		if n, err := strconv.ParseInt(strings.TrimPrefix(q, "#"), 10, 64); err == nil {
			cond += " OR t.id = ?"
			args = append(args, n)
		} else if reKey.MatchString(q) {
			if id, err := ResolveRef(ctx, r.q, q); err == nil {
				cond += " OR t.id = ?"
				args = append(args, id)
			}
		}
		where = append(where, "("+cond+")")
	}
	switch a := strings.TrimSpace(f.Assignee); a {
	case "":
	case "mine", "me":
		cond, arg := MineSQL(ctx)
		where = append(where, cond)
		args = append(args, arg)
	case "agents":
		where = append(where, AgentsSQL)
		args = append(args, Owner())
	case "none":
		where = append(where, "t.assignee = ''")
	default:
		where = append(where, "t.assignee = ?")
		args = append(args, NormAssignee(a))
	}
	if f.Priority != nil {
		where = append(where, "t.priority = ?")
		args = append(args, *f.Priority)
	}
	if f.Blocked {
		where = append(where, OpenBlockerSQL)
	}
	if f.HasOpenBlockers {
		where = append(where, OpenBlockerSQL)
	}
	if f.ParentRef != "" {
		// the key of an invisible issue is refused like a missing one
		id, err := issue.ResolveVisible(ctx, r, f.ParentRef, func(p string) bool { return canSee(ctx, p) })
		if err != nil {
			return nil, err
		}
		f.Parent = id
	}
	if f.Parent != 0 {
		where = append(where, "EXISTS (SELECT 1 FROM task_links p WHERE p.kind = 'parent' AND p.src = ? AND p.dst = t.id)")
		args = append(args, f.Parent)
	}
	if f.DueBefore != "" {
		if err := issue.CheckDue(f.DueBefore); err != nil {
			return nil, err
		}
		where = append(where, "t.due IS NOT NULL AND t.due < ?")
		args = append(args, f.DueBefore)
	}
	if f.Unestimated {
		// An epic without its own estimate is estimated by its subtasks.
		where = append(where, "t.points IS NULL AND NOT EXISTS (SELECT 1 FROM task_links e WHERE e.kind = 'parent' AND e.src = t.id)")
	}
	if !f.IncludeArchived && jq == nil && r.archiveAfter() > 0 {
		where = append(where, "NOT (st.category IN ('done', 'cancelled') AND t.done_at < ?)")
		args = append(args, r.now().Add(-r.archiveAfter()).UTC().Format(TimeLayout))
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	if f.CountInto != nil {
		return nil, r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+taskFrom+cond, args...).Scan(f.CountInto)
	}
	if f.CountByStatus != nil {
		rows, err := r.q.QueryContext(ctx, `SELECT st.status_key, COUNT(*) FROM `+taskFrom+cond+` GROUP BY st.status_key`, args...)
		if err != nil {
			return nil, err
		}
		return nil, scanCounts(rows, f.CountByStatus)
	}
	if f.CountByProject != nil {
		rows, err := r.q.QueryContext(ctx, `SELECT st.status_key, t.project, COUNT(*) FROM `+taskFrom+cond+` GROUP BY st.status_key, t.project`, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var status, project string
			var n int
			if err := rows.Scan(&status, &project, &n); err != nil {
				return nil, err
			}
			if f.CountByProject[status] == nil {
				f.CountByProject[status] = map[string]int{}
			}
			f.CountByProject[status][project] = n
		}
		return nil, rows.Err()
	}
	q := `SELECT ` + taskCols + ` FROM ` + taskFrom + cond
	switch {
	case jq != nil && jq.Order != "":
		q += jq.Order
	case f.Sort == "rank":
		q += " ORDER BY t.rank"
	case f.Sort == "" || f.Sort == "priority":
		q += " ORDER BY t.priority, t.updated_at DESC, t.id"
	case f.Sort == "updated":
		q += " ORDER BY t.updated_at DESC, t.id"
	case f.Sort == "created":
		q += " ORDER BY t.id DESC"
	case f.Sort == "score":
		q += " ORDER BY " + scoreOrderSQL + ", t.rank"
	case f.Sort == "due":
		q += " ORDER BY t.due IS NULL, t.due, t.priority, t.id"
	default:
		return nil, i18n.Invalid("err.task.sort", f.Sort)
	}
	if f.Limit > 0 {
		// #nosec G202 -- Limit — int
		q += " LIMIT " + strconv.Itoa(f.Limit)
	}
	rows, err := r.q.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	var out []*Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		out = []*Task{}
	}
	// Only the frozen members that are not in the sprint now.
	if v := strings.TrimSpace(f.Sprint); v != "" && !strings.EqualFold(v, "active") && !strings.EqualFold(v, "none") && !strings.EqualFold(v, "backlog") {
		n, nerr := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64)
		for _, t := range out {
			if nerr == nil {
				t.LeftSprint = t.SprintID == nil || *t.SprintID != n
			} else {
				t.LeftSprint = t.SprintName != v
			}
		}
	}
	return out, r.decorate(ctx, out)
}

func (r taskRepo) TaskBySeq(ctx context.Context, prefix string, seq int64) (int64, bool, error) {
	if seq > math.MaxInt32 {
		return 0, false, nil // tasks.seq is integer in Postgres, a larger argument would fail the query
	}
	var id int64
	err := r.q.QueryRowContext(ctx, `SELECT t.id FROM tasks t JOIN projects p ON p.key = t.project
		WHERE p.prefix = ? AND t.seq = ?`, prefix, seq).Scan(&id)
	return id, err == nil, notNoRows(err)
}

func (r taskRepo) TaskByOldKey(ctx context.Context, key string) (int64, bool, error) {
	var id int64
	err := r.q.QueryRowContext(ctx, `SELECT task_id FROM task_keys WHERE key = ?`, key).Scan(&id)
	return id, err == nil, notNoRows(err)
}

func (s *Store) projectOfTask(ctx context.Context, id int64) (string, error) {
	var p sql.NullString
	if err := s.DB.QueryRowContext(ctx, `SELECT project FROM tasks WHERE id = ?`, id).Scan(&p); err != nil {
		if err == sql.ErrNoRows {
			return "", taskNotFound(id)
		}
		return "", err
	}
	return p.String, nil
}

func refsTx(ctx context.Context, q Querier, where string, args ...any) ([]Ref, error) {
	rows, err := q.QueryContext(ctx, `SELECT t.id, t.type, t.seq, st.project_prefix, t.title, st.status_key, st.label, st.category, st.color, t.priority, t.points
		FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE `+where+` ORDER BY t.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Ref{}
	for rows.Next() {
		var r Ref
		var pts, seq sql.NullInt64
		var prefix string
		if err := rows.Scan(&r.ID, &r.Type, &seq, &prefix, &r.Title, &r.Status, &r.StatusLabel, &r.Category, &r.StatusColor, &r.Priority, &pts); err != nil {
			return nil, err
		}
		if seq.Valid {
			r.Key = taskKey(prefix, &seq.Int64)
		}
		if pts.Valid {
			p := int(pts.Int64)
			r.Points = &p
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func TaskInfo(ctx context.Context, q Querier, id int64) (key, title string, ok bool) {
	var prefix sql.NullString
	var seq sql.NullInt64
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(p.prefix, ''), t.seq, t.title FROM tasks t
		LEFT JOIN projects p ON p.key = t.project WHERE t.id = ?`, id).Scan(&prefix, &seq, &title); err != nil {
		return "", "", false
	}
	if seq.Valid {
		key = taskKey(prefix.String, &seq.Int64)
	}
	return key, title, true
}

func (s *Store) Info(ctx context.Context, id int64) (key, title string, ok bool) {
	return TaskInfo(ctx, s.DB, id)
}

func TaskVisible(ctx context.Context, q Querier, id int64) bool {
	if issue.SeesAll(ctx) {
		return true
	}
	var p sql.NullString
	if err := q.QueryRowContext(ctx, `SELECT project FROM tasks WHERE id = ?`, id).Scan(&p); err != nil {
		return false
	}
	return canSee(ctx, p.String)
}

// AgentsSQL takes the owner's signature: people are out by their directory kind, a signature without a row is an agent.
const AgentsSQL = "t.assignee <> '' AND t.assignee <> ? AND t.assignee NOT IN (SELECT author FROM users WHERE kind <> 'agent')"

// MineSQL is the condition on tasks t for "the caller is the assignee".
func MineSQL(ctx context.Context) (string, any) {
	self := issue.Me(ctx)
	if self.UserID != 0 {
		return "(t.assignee_id IS NOT NULL AND t.assignee_id = ?)", self.UserID
	}
	return "t.assignee = ?", self.Author
}

// Conditions on tasks t about the author. The account of a signature makes the index on author_id usable.
const (
	CreatedBySQL    = "t.author_id = (" + accountSQL + ")"
	AgentCreatedSQL = "t.author_id IN (SELECT id FROM users WHERE kind = 'agent')"
)

// MyCreatedSQL is the condition on tasks t for "the caller created it".
func MyCreatedSQL(ctx context.Context) (string, any) {
	self := issue.Me(ctx)
	if self.UserID != 0 {
		return "t.author_id = ?", self.UserID
	}
	return CreatedBySQL, self.Author
}

func scanCounts(rows *sql.Rows, into map[string]int) error {
	defer rows.Close()
	for rows.Next() {
		var key string
		var n int
		if err := rows.Scan(&key, &n); err != nil {
			return err
		}
		into[key] = n
	}
	return rows.Err()
}
