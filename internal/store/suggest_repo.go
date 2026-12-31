package store

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/sqlq"
)

type suggestRepo struct {
	q   Querier
	now func() time.Time
}

var _ issue.SuggestRepo = suggestRepo{}

func (s *Store) SuggestRepo() issue.SuggestRepo {
	return suggestRepo{q: s.DB, now: func() time.Time { return s.Now() }}
}

func visPart(ctx context.Context, before, col, after sqlq.Frag) sqlq.Frag {
	hidden := issue.HiddenProject(ctx)
	if hidden == "" {
		return visKeysPart(ctx, before, col, after)
	}
	not := sqlq.Cat(sqlq.Const(`(`), col, sqlq.Const(` IS NULL OR `), col, sqlq.Const(` <> `), sqlq.Arg(hidden), sqlq.Const(`)`))
	if visibleProjects(ctx) == nil {
		return sqlq.Cat(before, not, after)
	}
	return visKeysPart(ctx, before, col, sqlq.Cat(sqlq.Const(` AND `), not, after))
}

func visKeysPart(ctx context.Context, before, col, after sqlq.Frag) sqlq.Frag {
	keys := visibleProjects(ctx)
	switch {
	case keys == nil:
		return sqlq.Cat()
	case len(keys) == 0:
		return sqlq.Cat(before, sqlq.Const(`1 = 0`), after)
	}
	in := sqlq.Cat(col, sqlq.Const(` IN (`), sqlq.In(keys), sqlq.Const(`)`))
	if orNoProject(keys) {
		in = sqlq.Cat(sqlq.Const(`(`), in, sqlq.Const(` OR `), col, sqlq.Const(` IS NULL)`))
	}
	return sqlq.Cat(before, in, after)
}

func (r suggestRepo) ValidateJQL(ctx context.Context, jql string) error {
	_, err := CompileJQL(ctx, r.q, jql, r.now())
	return err
}

func (r suggestRepo) Types(ctx context.Context) (issue.Types, error) { return readTypes(ctx, r.q) }

func (r suggestRepo) CustomFields(ctx context.Context) ([]issue.FieldDef, error) {
	return CustomFieldDefs(ctx, r.q)
}

func (r suggestRepo) TaskCounts(ctx context.Context, by string) (map[string]int, error) {
	vis := visPart(ctx, sqlq.Const(` WHERE `), sqlq.Const(`project`), sqlq.Cat())
	var q sqlq.Frag
	switch by {
	case issue.CountByStatus:
		q = sqlq.Cat(sqlq.Const(`SELECT st.status_key, COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id`), vis, sqlq.Const(` GROUP BY st.status_key`))
	case issue.CountByStatusID:
		q = sqlq.Cat(sqlq.Const(`SELECT st.status_id, COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id`), vis, sqlq.Const(` GROUP BY st.status_id`))
	case issue.CountByPriority:
		q = sqlq.Cat(sqlq.Const(`SELECT priority, COUNT(*) FROM tasks`), vis, sqlq.Const(` GROUP BY priority`))
	case issue.CountByType:
		q = sqlq.Cat(sqlq.Const(`SELECT type, COUNT(*) FROM tasks`), vis, sqlq.Const(` GROUP BY type`))
	case issue.CountByCategory:
		q = sqlq.Cat(sqlq.Const(`SELECT st.category, COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id`), vis, sqlq.Const(` GROUP BY st.category`))
	default:
		return nil, fmt.Errorf("suggest: unknown count kind %q", by)
	}
	rows, err := r.q.QueryContext(ctx, q.SQL(), q.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k any
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		switch v := k.(type) {
		case string:
			out[v] = n
		case int64:
			out[strconv.FormatInt(v, 10)] = n
		}
	}
	return out, rows.Err()
}

func (r suggestRepo) Statuses(ctx context.Context, projects []string) ([]issue.SuggestStatus, error) {
	where := sqlq.Cat()
	if len(projects) > 0 {
		lower, upper := make([]string, len(projects)), make([]string, len(projects))
		for i, p := range projects {
			lower[i], upper[i] = strings.ToLower(p), strings.ToUpper(p)
		}
		where = sqlq.Cat(sqlq.Const(` WHERE w.id IN (SELECT workflow_id FROM projects WHERE key IN (`), sqlq.In(lower),
			sqlq.Const(`) OR prefix IN (`), sqlq.In(upper), sqlq.Const(`) OR ulower(name) IN (`), sqlq.In(lower), sqlq.Const(`))`))
	}
	// статусы процесса только чужих проектов выдали бы их
	own := visPart(ctx, sqlq.Const(` OR w.project_key IN (SELECT key FROM projects WHERE `), sqlq.Const(`key`), sqlq.Const(`)`))
	if vis := visPart(ctx, sqlq.Const(`(w.id IN (SELECT workflow_id FROM projects WHERE `), sqlq.Const(`key`),
		sqlq.Cat(sqlq.Const(`)`), own,
			sqlq.Const(` OR w.project_key IS NULL AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.workflow_id = w.id))`))); vis.SQL() != "" {
		if where.SQL() == "" {
			where = sqlq.Cat(sqlq.Const(` WHERE `), vis)
		} else {
			where = sqlq.Cat(where, sqlq.Const(` AND `), vis)
		}
	}
	q := sqlq.Cat(sqlq.Const(`SELECT w.id, w.name FROM workflows w`), where, sqlq.Const(` ORDER BY w.id`))
	rows, err := r.q.QueryContext(ctx, q.SQL(), q.Args()...)
	if err != nil {
		return nil, err
	}
	names := map[int64]string{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return nil, err
		}
		names[id] = name
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	all, err := statusRepo{q: r.q}.All(ctx)
	if err != nil {
		return nil, err
	}
	var out []issue.SuggestStatus
	for _, s := range all {
		if name, ok := names[s.WorkflowID]; ok {
			out = append(out, issue.SuggestStatus{ID: s.ID, Key: s.Key, Label: s.Label, Category: s.Category, Color: s.Color, Workflow: name})
		}
	}
	return out, nil
}

func (r suggestRepo) Projects(ctx context.Context) ([]issue.SuggestProject, error) {
	vis := visPart(ctx, sqlq.Const(` WHERE `), sqlq.Const(`p.key`), sqlq.Cat())
	if vis.SQL() == "" {
		vis = sqlq.Const(` WHERE 1 = 1`)
	}
	q := sqlq.Cat(sqlq.Const(`SELECT p.key, p.name, p.color, p.archived_at IS NOT NULL, COUNT(t.id)
		FROM projects p LEFT JOIN tasks t ON t.project = p.key`), vis, sqlq.Const(` GROUP BY p.key ORDER BY p.archived_at IS NOT NULL, COUNT(t.id) DESC`))
	rows, err := r.q.QueryContext(ctx, q.SQL(), q.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.SuggestProject
	for rows.Next() {
		var p issue.SuggestProject
		if err := rows.Scan(&p.Key, &p.Name, &p.Color, &p.Archived, &p.Tasks); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	// Порядок текста в Postgres зависит от локали базы.
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Archived != b.Archived {
			return !a.Archived
		}
		if a.Tasks != b.Tasks {
			return a.Tasks > b.Tasks
		}
		return a.Key < b.Key
	})
	return out, rows.Err()
}

func (r suggestRepo) Labels(ctx context.Context, byteOrder bool) ([]issue.SuggestLabel, error) {
	vis := visPart(ctx, sqlq.Const(` AND g.task_id IN (SELECT id FROM tasks WHERE `), sqlq.Const(`project`), sqlq.Const(`)`))
	q := sqlq.Cat(sqlq.Const(`SELECT l.key, l.color, COUNT(g.task_id) FROM labels l LEFT JOIN task_tags g ON g.tag = l.key`), vis,
		sqlq.Const(` GROUP BY l.key, l.color ORDER BY COUNT(g.task_id) DESC, l.key`))
	rows, err := r.q.QueryContext(ctx, q.SQL(), q.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.SuggestLabel
	for rows.Next() {
		var l issue.SuggestLabel
		if err := rows.Scan(&l.Key, &l.Color, &l.Tasks); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	if byteOrder {
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Tasks != out[j].Tasks {
				return out[i].Tasks > out[j].Tasks
			}
			return out[i].Key < out[j].Key
		})
	}
	return out, rows.Err()
}

// Assignees of visible issues plus accounts that belong to visible projects.
func (r suggestRepo) Assignees(ctx context.Context, byteOrder bool) ([]issue.SuggestAssignee, error) {
	vis := visPart(ctx, sqlq.Const(` AND `), sqlq.Const(`project`), sqlq.Cat())
	q := sqlq.Cat(sqlq.Const(`SELECT x.n, SUM(x.c), COALESCE(MAX(CASE WHEN u.disabled_at IS NULL AND u.name <> x.n THEN u.name END), ''),
			COALESCE(MAX(u.kind), '')
		FROM (SELECT assignee AS n, COUNT(*) AS c FROM tasks WHERE assignee <> ''`), vis, sqlq.Const(` GROUP BY assignee
			UNION ALL SELECT a.author, 0 FROM users a WHERE a.disabled_at IS NULL`), memberPart(ctx), sqlq.Const(`) x
		LEFT JOIN users u ON u.author = x.n GROUP BY x.n ORDER BY SUM(x.c) DESC, x.n`))
	rows, err := r.q.QueryContext(ctx, q.SQL(), q.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.SuggestAssignee
	for rows.Next() {
		var a issue.SuggestAssignee
		var kind string
		if err := rows.Scan(&a.Name, &a.Tasks, &a.Display, &kind); err != nil {
			return nil, err
		}
		a.Human = kind == issue.KindHuman
		out = append(out, a)
	}
	if byteOrder {
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Tasks != out[j].Tasks {
				return out[i].Tasks > out[j].Tasks
			}
			return out[i].Name < out[j].Name
		})
	}
	return out, rows.Err()
}

// which accounts `a` the reader may learn of: all for one who sees everything (bar those only in a hidden project)
func memberPart(ctx context.Context) sqlq.Frag {
	const of = `SELECT 1 FROM project_role_members m LEFT JOIN group_members g ON g.group_key = m.group_key
		WHERE (m.user_id = a.id OR g.user_id = a.id)`
	if visibleProjects(ctx) != nil {
		return visPart(ctx, sqlq.Cat(sqlq.Const(` AND EXISTS (`), sqlq.Const(of), sqlq.Const(` AND `)), sqlq.Const(`m.project`), sqlq.Const(`)`))
	}
	hidden := issue.HiddenProject(ctx)
	if hidden == "" {
		return sqlq.Cat()
	}
	return sqlq.Cat(sqlq.Const(` AND (NOT EXISTS (`), sqlq.Const(of), sqlq.Const(` AND m.project = `), sqlq.Arg(hidden),
		sqlq.Const(`) OR EXISTS (`), sqlq.Const(of), sqlq.Const(` AND m.project <> `), sqlq.Arg(hidden), sqlq.Const(`))`))
}

func (r suggestRepo) Sprints(ctx context.Context) ([]issue.SuggestSprint, error) {
	closedVis := visPart(ctx, sqlq.Const(` AND m.task_id IN (SELECT id FROM tasks WHERE `), sqlq.Const(`project`), sqlq.Const(`)`))
	openVis := visPart(ctx, sqlq.Const(` AND `), sqlq.Const(`t.project`), sqlq.Cat())
	q := sqlq.Cat(sqlq.Const(`SELECT s.name, s.state,
		CASE WHEN s.state = 'closed' THEN (SELECT COUNT(*) FROM sprint_tasks m WHERE m.sprint_id = s.id`), closedVis,
		sqlq.Const(`)
		     ELSE (SELECT COUNT(*) FROM tasks t WHERE t.sprint = s.id`), openVis,
		sqlq.Const(`) END
		FROM sprints s ORDER BY CASE s.state WHEN 'active' THEN 0 WHEN 'planned' THEN 1 ELSE 2 END, s.id DESC LIMIT 60`))
	rows, err := r.q.QueryContext(ctx, q.SQL(), q.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.SuggestSprint
	for rows.Next() {
		var s issue.SuggestSprint
		if err := rows.Scan(&s.Name, &s.State, &s.Tasks); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r suggestRepo) SprintNames(ctx context.Context) ([]issue.SuggestSprint, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT s.name, s.state FROM sprints s
		ORDER BY CASE s.state WHEN 'active' THEN 0 WHEN 'planned' THEN 1 ELSE 2 END, s.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.SuggestSprint
	for rows.Next() {
		var s issue.SuggestSprint
		if err := rows.Scan(&s.Name, &s.State); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r suggestRepo) Versions(ctx context.Context) ([]issue.SuggestVersion, error) {
	projects := sqlq.Const(`string_agg(DISTINCT v.project, ',')`)
	vis := visPart(ctx, sqlq.Const(` WHERE `), sqlq.Const(`v.project`), sqlq.Cat())
	q := sqlq.Cat(sqlq.Const(`SELECT v.name, MIN(v.status), `), projects, sqlq.Const(`, COUNT(t.id)
		FROM versions v LEFT JOIN tasks t ON t.fix_version = v.id`), vis, sqlq.Const(` GROUP BY v.name ORDER BY MIN(v.status) DESC, MAX(v.id) DESC LIMIT 60`))
	rows, err := r.q.QueryContext(ctx, q.SQL(), q.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.SuggestVersion
	for rows.Next() {
		var v issue.SuggestVersion
		if err := rows.Scan(&v.Name, &v.Status, &v.Projects, &v.Tasks); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r suggestRepo) VersionNames(ctx context.Context) ([]issue.SuggestVersion, error) {
	vis := visPart(ctx, sqlq.Const(` WHERE `), sqlq.Const(`project`), sqlq.Cat())
	q := sqlq.Cat(sqlq.Const(`SELECT name, MIN(status) FROM versions`), vis, sqlq.Const(` GROUP BY name ORDER BY MIN(status) DESC, MAX(id) DESC`))
	rows, err := r.q.QueryContext(ctx, q.SQL(), q.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.SuggestVersion
	for rows.Next() {
		var v issue.SuggestVersion
		if err := rows.Scan(&v.Name, &v.Status); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r suggestRepo) Issues(ctx context.Context, epicsOnly bool) ([]issue.SuggestIssue, error) {
	where := sqlq.Const(`true`)
	if epicsOnly {
		where = sqlq.Const(`t.type IN (SELECT key FROM issue_types WHERE level = 2)`)
	}
	vis := visPart(ctx, sqlq.Const(` AND `), sqlq.Const(`t.project`), sqlq.Cat())
	q := sqlq.Cat(sqlq.Const(`SELECT COALESCE(p.prefix || '-' || t.seq, '#' || t.id), t.title FROM tasks t
		LEFT JOIN projects p ON p.key = t.project WHERE `), where, vis, sqlq.Const(` ORDER BY t.updated_at DESC, t.id DESC LIMIT 40`))
	rows, err := r.q.QueryContext(ctx, q.SQL(), q.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.SuggestIssue
	for rows.Next() {
		var i issue.SuggestIssue
		if err := rows.Scan(&i.Key, &i.Title); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}
