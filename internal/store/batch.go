package store

import (
	"context"
	"database/sql"

	"github.com/menkar-dev/doska/internal/issue"
)

// Пакетная правка: решения — в issue.Bulk и issue.RunBatch, здесь только точка сохранения, чтения итогов и сборка ответа.

// CheckTargets — права на проект назначения и нового родителя правки.
func (r issueRepo) CheckTargets(ctx context.Context, p issue.Patch) error {
	return r.s.checkPatchTargets(ctx, p)
}

// CheckIDs — права на запись в каждую задачу списка.
func (r issueRepo) CheckIDs(ctx context.Context, ids ...int64) error {
	return r.s.writeIDs(ctx, ids...)
}

func (t issueTx) Savepoint(ctx context.Context) error {
	_, err := t.tx.ExecContext(ctx, `SAVEPOINT bulk_one`)
	return err
}

func (t issueTx) RollbackToSavepoint(ctx context.Context) error {
	_, err := t.tx.ExecContext(ctx, `ROLLBACK TO bulk_one`)
	return err
}

func (t issueTx) ReleaseSavepoint(ctx context.Context) error {
	_, err := t.tx.ExecContext(ctx, `RELEASE bulk_one`)
	return err
}

// SprintLoads — незакрытые спринты: номер → SP и число задач.
func (t issueTx) SprintLoads(ctx context.Context) (map[int64]issue.Load, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT t.sprint, COALESCE(SUM(t.points), 0), COUNT(*) FROM tasks t JOIN sprints sp ON sp.id = t.sprint
		WHERE sp.state <> 'closed' GROUP BY t.sprint`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]issue.Load{}
	for rows.Next() {
		var id int64
		var l issue.Load
		if err := rows.Scan(&id, &l.Points, &l.Tasks); err != nil {
			return nil, err
		}
		out[id] = l
	}
	return out, rows.Err()
}

// SprintHead — имя, состояние, ёмкость спринта и velocity проекта.
func (t issueTx) SprintHead(ctx context.Context, id int64) (issue.SprintHead, error) {
	sp, err := sprintRepo{q: t.tx}.sprintOrNotFound(ctx, id)
	if err != nil {
		return issue.SprintHead{}, err
	}
	v, err := t.s.VelocityAvg(ctx, t.tx, 3)
	if err != nil {
		return issue.SprintHead{}, err
	}
	return issue.SprintHead{Name: sp.Name, State: sp.State, Capacity: sp.Capacity, Velocity: v}, nil
}

// SprintOf — спринт задачи; found == false, если задачи нет.
func (t issueTx) SprintOf(ctx context.Context, id int64) (*int64, bool, error) {
	var cur sql.NullInt64
	err := t.tx.QueryRowContext(ctx, `SELECT sprint FROM tasks WHERE id = ?`, id).Scan(&cur)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !cur.Valid {
		return nil, true, nil
	}
	return &cur.Int64, true, nil
}

// Preview — задачи «после» из этой же транзакции, с вычисляемыми полями; []*Task.
func (t issueTx) Preview(ctx context.Context, ids []int64) (any, error) {
	var tasks []*Task
	for _, id := range ids {
		task, err := getTx(ctx, t.tx, id)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	if err := t.s.taskRepo().decorateIn(ctx, t.tx, tasks); err != nil {
		return nil, err
	}
	return tasks, nil
}

// Batched собирает ответ пакета: задачи «после» пробного прогона пришли из его транзакции, иначе
// перечитываются одним запросом в порядке ids.
func (s *Store) Batched(ctx context.Context, ids []int64, dry bool, out *issue.BatchOut) (*BulkResult, error) {
	res := &BulkResult{DryRun: dry, Sprints: out.Sprints, Warnings: out.Warnings}
	if dry {
		res.Tasks, _ = out.Preview.([]*Task)
		res.Count = len(res.Tasks)
		return res, nil
	}
	got, err := s.List(ctx, Filter{IDs: ids})
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*Task, len(got))
	for _, t := range got {
		byID[t.ID] = t
	}
	res.Tasks = make([]*Task, 0, len(ids))
	for _, id := range ids {
		if t := byID[id]; t != nil {
			res.Tasks = append(res.Tasks, t)
		}
	}
	res.Count = len(res.Tasks)
	return res, nil
}
