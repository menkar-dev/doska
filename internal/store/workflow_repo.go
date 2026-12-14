package store

import (
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

// workflowRepo — хранение процессов: запросы и сборка модели из строк. Правил здесь нет.
type workflowRepo struct{ q Querier }

var _ issue.WorkflowRepo = workflowRepo{}

func (r workflowRepo) Workflow(id int64) (*workflow.Workflow, bool, error) {
	w := &workflow.Workflow{ID: id, Statuses: []workflow.WStatus{}, Transitions: []workflow.Transition{}, Projects: []string{}}
	err := r.q.QueryRow(`SELECT name, is_default, updated_at FROM workflows WHERE id = ?`, id).Scan(&w.Name, &w.Default, &w.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if err := r.statuses(w); err != nil {
		return nil, false, err
	}
	if err := r.transitions(w); err != nil {
		return nil, false, err
	}
	projects, err := StringList(r.q, `SELECT key FROM projects WHERE workflow_id = ? ORDER BY key`, id)
	if err != nil {
		return nil, false, err
	}
	w.Projects = append(w.Projects, projects...)
	return w, true, nil
}

func (r workflowRepo) statuses(w *workflow.Workflow) error {
	rows, err := r.q.Query(`SELECT key, label, color, category, wip, waits_owner, queue FROM workflow_statuses WHERE workflow_id = ? ORDER BY pos`, w.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var s workflow.WStatus
		var wip sql.NullInt64
		if err := rows.Scan(&s.Key, &s.Label, &s.Color, &s.Category, &wip, &s.WaitsOwner, &s.Queue); err != nil {
			return err
		}
		if wip.Valid {
			v := int(wip.Int64)
			s.WIP = &v
		}
		w.Statuses = append(w.Statuses, s)
	}
	return rows.Err()
}

// transitions — в порядке статусов процесса: по исходному, затем по целевому.
func (r workflowRepo) transitions(w *workflow.Workflow) error {
	rows, err := r.q.Query(`SELECT t.from_key, t.to_key FROM workflow_transitions t
		JOIN workflow_statuses a ON a.workflow_id = t.workflow_id AND a.key = t.from_key
		JOIN workflow_statuses b ON b.workflow_id = t.workflow_id AND b.key = t.to_key
		WHERE t.workflow_id = ? ORDER BY a.pos, b.pos`, w.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var t workflow.Transition
		if err := rows.Scan(&t.From, &t.To); err != nil {
			return err
		}
		w.Transitions = append(w.Transitions, t)
	}
	return rows.Err()
}

func (r workflowRepo) DefaultWorkflowID() (int64, error) {
	var id int64
	err := r.q.QueryRow(`SELECT id FROM workflows WHERE is_default`).Scan(&id)
	return id, err
}

func (r workflowRepo) ProjectWorkflowID(project string) (int64, bool, error) {
	var id int64
	err := r.q.QueryRow(`SELECT workflow_id FROM projects WHERE key = ?`, project).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

func (r workflowRepo) StatusCounts(wid int64, archived bool) (map[string]int, error) {
	return r.counts(`SELECT t.status, COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id
		WHERE st.workflow_id = ? AND st.project_archived = ? GROUP BY t.status`, wid, archived)
}

// ProjectStatusCounts — карточек проекта в каждом статусе.
func (r workflowRepo) ProjectStatusCounts(project string) (map[string]int, error) {
	return r.counts(`SELECT status, COUNT(*) FROM tasks WHERE project = ? GROUP BY status`, project)
}

func (r workflowRepo) counts(query string, args ...any) (map[string]int, error) {
	rows, err := r.q.Query(query, args...)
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

func (r workflowRepo) WorkflowIDs() ([]int64, error) {
	rows, err := r.q.Query(`SELECT id FROM workflows ORDER BY is_default DESC, name`)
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
