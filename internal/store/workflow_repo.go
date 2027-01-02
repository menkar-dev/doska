package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/sqlq"
	"github.com/menkar-dev/doska/internal/workflow"
)

type workflowRepo struct{ q Querier }

type workflowTx struct {
	workflowRepo
	tx    *sql.Tx
	stamp func() string
}

var (
	_ issue.WorkflowRepo = workflowRepo{}
	_ issue.WorkflowTx   = workflowTx{}
)

func (s *Store) WorkflowRepo() issue.WorkflowRepo { return workflowRepo{q: s.DB} }

func (r workflowRepo) Workflow(ctx context.Context, id int64) (*workflow.Workflow, bool, error) {
	w := &workflow.Workflow{ID: id, Statuses: []workflow.WStatus{}, Transitions: []workflow.Transition{}, Projects: []string{}}
	err := r.q.QueryRowContext(ctx, `SELECT name, is_default, updated_at, COALESCE(project_key, '') FROM workflows WHERE id = ?`, id).Scan(&w.Name, &w.Default, &w.UpdatedAt, &w.Project)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if err := r.statuses(ctx, w); err != nil {
		return nil, false, err
	}
	if err := r.transitions(ctx, w); err != nil {
		return nil, false, err
	}
	projects, err := StringList(ctx, r.q, `SELECT key FROM projects WHERE workflow_id = ? ORDER BY key`, id)
	if err != nil {
		return nil, false, err
	}
	w.Projects = append(w.Projects, projects...)
	return w, true, nil
}

func (r workflowRepo) statuses(ctx context.Context, w *workflow.Workflow) error {
	sts, err := statusRepo{q: r.q}.OfWorkflow(ctx, w.ID)
	if err != nil {
		return err
	}
	for _, s := range sts {
		w.Statuses = append(w.Statuses, workflow.WStatus{ID: s.ID, Key: s.Key, Label: s.Label, Color: s.Color, Category: s.Category,
			WIP: s.WIP, WaitsOwner: s.WaitsOwner, Queue: s.Queue})
	}
	return nil
}

// The order of statuses comes from the status layer.
func (r workflowRepo) transitions(ctx context.Context, w *workflow.Workflow) error {
	rows, err := r.q.QueryContext(ctx, `SELECT from_key, to_key FROM workflow_transitions WHERE workflow_id = ?`, w.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	pos := make(map[string]int, len(w.Statuses))
	for i, s := range w.Statuses {
		pos[s.Key] = i
	}
	for rows.Next() {
		var t workflow.Transition
		if err := rows.Scan(&t.From, &t.To); err != nil {
			return err
		}
		_, a := pos[t.From]
		_, b := pos[t.To]
		if a && b {
			w.Transitions = append(w.Transitions, t)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	sort.Slice(w.Transitions, func(i, j int) bool {
		x, y := w.Transitions[i], w.Transitions[j]
		if pos[x.From] != pos[y.From] {
			return pos[x.From] < pos[y.From]
		}
		return pos[x.To] < pos[y.To]
	})
	return nil
}

func (r workflowRepo) DefaultWorkflowID(ctx context.Context) (int64, error) {
	var id int64
	err := r.q.QueryRowContext(ctx, `SELECT id FROM workflows WHERE is_default`).Scan(&id)
	return id, err
}

func (r workflowRepo) ProjectWorkflowID(ctx context.Context, project string) (int64, bool, error) {
	var id int64
	err := r.q.QueryRowContext(ctx, `SELECT workflow_id FROM projects WHERE key = ?`, project).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

func (r workflowRepo) StatusCounts(ctx context.Context, wid int64, archived bool) (map[string]int, error) {
	return countRows(r.q.QueryContext(ctx, `SELECT st.status_key, COUNT(*) FROM task_state st
		WHERE st.workflow_id = ? AND st.project_archived = ? GROUP BY st.status_key`, wid, archived))
}

func (r workflowRepo) ProjectStatusCounts(ctx context.Context, project string) (map[string]int, error) {
	return countRows(r.q.QueryContext(ctx, `SELECT st.status_key, COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id
		WHERE t.project = ? GROUP BY st.status_key`, project))
}

func countRows(rows *sql.Rows, err error) (map[string]int, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

func (r workflowRepo) WorkflowIDs(ctx context.Context) ([]int64, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT id FROM workflows ORDER BY is_default DESC, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r workflowRepo) WorkflowNameTaken(ctx context.Context, name string, except int64) (bool, error) {
	var n int
	if err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM workflows WHERE name = ? AND id <> ?`, name, except).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r workflowRepo) ArchivedIn(ctx context.Context, wid int64, statuses []string) ([]issue.Ref, error) {
	w := archivedInWhere(wid, statuses)
	return refsTx(ctx, r.q, w.SQL(), w.Args()...)
}

func (r workflowRepo) MovableTasks(ctx context.Context, status string, scope issue.MoveScope) ([]issue.MovableTask, error) {
	q := movableQuery(status, scope)
	rows, err := r.q.QueryContext(ctx, q.SQL(), q.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.MovableTask
	for rows.Next() {
		var t issue.MovableTask
		var done sql.NullString
		if err := rows.Scan(&t.ID, &done); err != nil {
			return nil, err
		}
		if done.Valid {
			t.DoneAt = &done.String
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r workflowTx) InsertWorkflow(ctx context.Context, name string) (int64, error) {
	return InsertID(ctx, r.tx, `INSERT INTO workflows(name, created_at, updated_at) VALUES (?,?,?)`, name, r.stamp(), r.stamp())
}

func (r workflowTx) InsertPrivateWorkflow(ctx context.Context, project string) (int64, error) {
	base := project + " (simple)"
	name := base
	for i := 2; ; i++ {
		taken, err := r.WorkflowNameTaken(ctx, name, 0)
		if err != nil {
			return 0, err
		}
		if !taken {
			break
		}
		name = base + " " + strconv.Itoa(i)
	}
	return InsertID(ctx, r.tx, `INSERT INTO workflows(name, created_at, updated_at, project_key) VALUES (?,?,?,?)`,
		name, r.stamp(), r.stamp(), project)
}

// Removed statuses have no cards by now.
func (r workflowTx) WriteStatuses(ctx context.Context, wid int64, ss []workflow.WStatus, tr []workflow.Transition) error {
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM workflow_transitions WHERE workflow_id = ?`, wid); err != nil {
		return err
	}
	keys := make([]string, len(ss))
	for i, st := range ss {
		keys[i] = st.Key
	}
	del := deleteStatusesQuery(wid, keys)
	if _, err := r.tx.ExecContext(ctx, del.SQL(), del.Args()...); err != nil {
		return err
	}
	for i, st := range ss {
		if _, err := r.tx.ExecContext(ctx, `INSERT INTO workflow_statuses(workflow_id, key, label, color, category, wip, waits_owner, queue, pos) VALUES (?,?,?,?,?,?,?,?,?)
			ON CONFLICT(workflow_id, key) DO UPDATE SET label = excluded.label, color = excluded.color,
				category = excluded.category, wip = excluded.wip, waits_owner = excluded.waits_owner, queue = excluded.queue, pos = excluded.pos`,
			wid, st.Key, st.Label, st.Color, st.Category, st.WIP, st.WaitsOwner, st.Queue, i); err != nil {
			return err
		}
	}
	for _, t := range tr {
		if _, err := r.tx.ExecContext(ctx, `INSERT INTO workflow_transitions(workflow_id, from_key, to_key) VALUES (?,?,?)`, wid, t.From, t.To); err != nil {
			return err
		}
	}
	return nil
}

func (r workflowTx) UpsertStatuses(ctx context.Context, wid int64, ss []workflow.WStatus) error {
	// pos moves out of range for a while so new statuses do not collide with old ones.
	for i, st := range ss {
		if _, err := r.tx.ExecContext(ctx, `INSERT INTO workflow_statuses(workflow_id, key, label, color, category, wip, waits_owner, queue, pos) VALUES (?,?,?,?,?,?,?,?,?)
			ON CONFLICT(workflow_id, key) DO UPDATE SET label = excluded.label, color = excluded.color,
				category = excluded.category, wip = excluded.wip, waits_owner = excluded.waits_owner, queue = excluded.queue`,
			wid, st.Key, st.Label, st.Color, st.Category, st.WIP, st.WaitsOwner, st.Queue, 1000+i); err != nil {
			return err
		}
	}
	return nil
}

func (r workflowTx) RenameWorkflow(ctx context.Context, id int64, name string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE workflows SET name = ?, updated_at = ? WHERE id = ?`, name, r.stamp(), id)
	return err
}

func (r workflowTx) RemoveWorkflow(ctx context.Context, id int64) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM workflows WHERE id = ?`, id)
	return err
}

func archivedInWhere(wid int64, statuses []string) sqlq.Frag {
	return sqlq.Cat(sqlq.Const(`st.workflow_id = `), sqlq.Arg(wid),
		sqlq.Const(` AND st.project_archived AND st.status_key IN (`), sqlq.In(statuses), sqlq.Const(`)`))
}

func movableQuery(status string, scope issue.MoveScope) sqlq.Frag {
	cond := sqlq.Cat(sqlq.Const(`st.workflow_id = `), sqlq.Arg(scope.Workflow))
	if scope.Project != "" {
		cond = sqlq.Cat(sqlq.Const(`t.project = `), sqlq.Arg(scope.Project))
	}
	live := sqlq.Const(` AND NOT st.project_archived AND `)
	if scope.Archived {
		live = sqlq.Const(` AND `)
	}
	return sqlq.Cat(sqlq.Const(`SELECT t.id, t.done_at FROM tasks t JOIN task_state st ON st.task_id = t.id
		WHERE st.status_key = `), sqlq.Arg(status), live, cond)
}

func deleteStatusesQuery(wid int64, keys []string) sqlq.Frag {
	return sqlq.Cat(sqlq.Const(`DELETE FROM workflow_statuses WHERE workflow_id = `), sqlq.Arg(wid),
		sqlq.Const(` AND key NOT IN (`), sqlq.In(keys), sqlq.Const(`)`))
}

// A read error gives an empty or partial list.
func workflowIDs(ctx context.Context, q Querier) []int64 {
	var ids []int64
	if rows, err := q.QueryContext(ctx, `SELECT id FROM workflows`); err == nil {
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
	}
	return ids
}

// StatusesByName finds the visible statuses that name calls: by key in every process, by label only where it is the label.
// wide: they are all the visible statuses of their keys, so the keys say the same.
func StatusesByName(ctx context.Context, q Querier, name string) (found []issue.Status, wide bool) {
	all, _ := statusRepo{q: q}.visibleAll(ctx)
	return pickStatuses(all, func(s issue.Status) bool { return s.Key == name || strings.EqualFold(s.Label, name) })
}

// SameNamedStatuses adds to ids the visible statuses with the key and the label of one of them.
func SameNamedStatuses(ctx context.Context, q Querier, ids []int64) (found []issue.Status, wide bool) {
	type name struct{ key, label string }
	all, _ := statusRepo{q: q}.visibleAll(ctx)
	names := map[name]bool{}
	for _, s := range all {
		if slices.Contains(ids, s.ID) {
			names[name{s.Key, strings.ToLower(s.Label)}] = true
		}
	}
	return pickStatuses(all, func(s issue.Status) bool { return names[name{s.Key, strings.ToLower(s.Label)}] })
}

func pickStatuses(all []issue.Status, take func(issue.Status) bool) (found []issue.Status, wide bool) {
	keys, wide := map[string]bool{}, true
	for _, s := range all {
		if take(s) {
			keys[s.Key] = true
			found = append(found, s)
		}
	}
	for _, s := range all {
		wide = wide && (!keys[s.Key] || take(s))
	}
	sort.Slice(found, func(i, j int) bool { return found[i].ID < found[j].ID })
	return found, wide
}

func StatusByID(ctx context.Context, q Querier, id int64) (issue.Status, bool) {
	s, found, err := statusRepo{q: q}.visibleByID(ctx, id)
	return s, found && err == nil
}

func StatusKeysHint(ctx context.Context, q Querier) string {
	all, _ := statusRepo{q: q}.visibleAll(ctx)
	seen := map[string]bool{}
	var vs []string
	for _, s := range all {
		if !seen[s.Key] {
			seen[s.Key] = true
			vs = append(vs, s.Key)
		}
	}
	sort.Strings(vs)
	return OptStr(strings.Join(vs, ", "))
}

// Two steps through temporary keys, so a permutation does not hit the unique index.
func (r workflowTx) RenameStatuses(ctx context.Context, wid int64, ren []issue.StatusRename) error {
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM workflow_transitions WHERE workflow_id = ?`, wid); err != nil {
		return err
	}
	// simple_parked names a status by key, so it follows the rename
	const parked = `UPDATE simple_parked SET moved_to = ? WHERE task_id IN
		(SELECT t.id FROM tasks t JOIN projects p ON p.key = t.project WHERE p.workflow_id = ?) AND moved_to = `
	for _, x := range ren {
		tmp := "_rename_" + strconv.FormatInt(x.ID, 10)
		if _, err := r.tx.ExecContext(ctx, parked+`(SELECT key FROM workflow_statuses WHERE id = ? AND workflow_id = ?)`,
			tmp, wid, x.ID, wid); err != nil {
			return err
		}
		if _, err := r.tx.ExecContext(ctx, `UPDATE workflow_statuses SET key = ? WHERE id = ? AND workflow_id = ?`,
			tmp, x.ID, wid); err != nil {
			return err
		}
	}
	for _, x := range ren {
		if _, err := r.tx.ExecContext(ctx, `UPDATE workflow_statuses SET key = ? WHERE id = ? AND workflow_id = ?`, x.To, x.ID, wid); err != nil {
			return err
		}
		if _, err := r.tx.ExecContext(ctx, parked+`?`, x.To, wid, "_rename_"+strconv.FormatInt(x.ID, 10)); err != nil {
			return err
		}
	}
	return nil
}
