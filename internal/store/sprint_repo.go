package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Репозиторий сценариев спринта и ранга: читает и пишет строки, решений в нём нет — они в internal/issue
// (sprint_ops.go, sprint_rules.go, plan.go, rank_move.go).

// SprintRepo — порт сценариев спринта над единицей работы хранилища.
func (s *Store) SprintRepo() issue.SprintRepo { return sprintRepo{s} }

// Planning — порт планирования спринта: пакет правок задач плюс чтения вне единицы работы.
func (s *Store) Planning() issue.PlanRepo { return planRepo{issueRepo{s}} }

type sprintRepo struct{ s *Store }

func (r sprintRepo) RequireAdmin(ctx context.Context) error { return issue.RequireAdmin(IsAdmin(ctx)) }

func (r sprintRepo) Write(ctx context.Context, fn func(issue.SprintTx) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(sprintUnit{newIssueTx(r.s, tx)}) })
}

// sprintUnit — единица работы спринта; Emit, Author, Workflow и ResolveSprint берёт у issueTx.
type sprintUnit struct{ issueTx }

func (u sprintUnit) SprintCount(ctx context.Context) (int, error) {
	return rowNames{u.tx}.SprintCount(ctx)
}

func (u sprintUnit) SprintNameTaken(ctx context.Context, name string, except int64) (bool, error) {
	return rowNames{u.tx}.SprintNameTaken(ctx, name, except)
}

func (u sprintUnit) Today() string { return u.s.Today() }

func (u sprintUnit) ProjectOf(ctx context.Context, task int64) (string, error) {
	var project string
	err := u.tx.QueryRowContext(ctx, `SELECT COALESCE(project, '') FROM tasks WHERE id = ?`, task).Scan(&project)
	return project, err
}

func (u sprintUnit) Sprint(ctx context.Context, id int64) (*issue.Sprint, error) {
	return sprintTx(ctx, u.s, u.tx, id)
}

func (u sprintUnit) ActiveSprintName(ctx context.Context) (string, bool, error) {
	var name string
	err := u.tx.QueryRowContext(ctx, `SELECT name FROM sprints WHERE state = 'active'`).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return name, err == nil, err
}

func (u sprintUnit) NextPlanned(ctx context.Context, except int64) (*issue.Sprint, error) {
	ss, err := u.s.scanSprints(ctx, u.tx, `s.state = 'planned' AND s.id <> ?`, except)
	if err != nil || len(ss) == 0 {
		return nil, err
	}
	return ss[0], nil
}

func (u sprintUnit) SprintTasks(ctx context.Context, id int64, openOnly bool) ([]issue.Ref, error) {
	if openOnly {
		return refsTx(ctx, u.tx, `t.sprint = ? AND st.category NOT IN ('done', 'cancelled')`, id)
	}
	return refsTx(ctx, u.tx, `t.sprint = ?`, id)
}

func (u sprintUnit) InsertSprint(ctx context.Context, name string, sp issue.Sprint) (int64, error) {
	return InsertID(ctx, u.tx, `INSERT INTO sprints(name, goal, start_date, end_date, capacity, created_at) VALUES (?,?,?,?,?,?)`,
		name, sp.Goal, nullStr(sp.StartDate), nullStr(sp.EndDate), sp.Capacity, u.s.Stamp())
}

func (u sprintUnit) SaveSprint(ctx context.Context, id int64, sp *issue.Sprint) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE sprints SET name = ?, goal = ?, start_date = ?, end_date = ?, capacity = ? WHERE id = ?`,
		sp.Name, sp.Goal, nullStr(sp.StartDate), nullStr(sp.EndDate), sp.Capacity, id)
	return err
}

func (u sprintUnit) Activate(ctx context.Context, id int64, sp *issue.Sprint) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE sprints SET state = 'active', started_at = ?, start_date = ?, end_date = ?, goal = ?, capacity = ?, committed = ? WHERE id = ?`,
		u.s.Stamp(), sp.StartDate, sp.EndDate, sp.Goal, sp.Capacity, sp.Points, id)
	return err
}

func (u sprintUnit) Freeze(ctx context.Context, id int64) error {
	_, err := u.tx.ExecContext(ctx, `INSERT INTO sprint_tasks(sprint_id, task_id, points, category)
		SELECT t.sprint, t.id, t.points, st.category FROM tasks t JOIN task_state st ON st.task_id = t.id
		WHERE t.sprint = ?`, id)
	return err
}

func (u sprintUnit) MoveTask(ctx context.Context, task int64, to *int64) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE tasks SET sprint = ?, updated_at = ? WHERE id = ?`, to, u.s.Stamp(), task)
	return err
}

func (u sprintUnit) SetStatus(ctx context.Context, task int64, status string) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE tasks SET status = ? WHERE id = ?`, status, task)
	return err
}

func (u sprintUnit) DetachAll(ctx context.Context, sprint int64) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE tasks SET sprint = NULL WHERE sprint = ?`, sprint)
	return err
}

func (u sprintUnit) Close(ctx context.Context, id int64, scope int) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE sprints SET state = 'closed', completed_at = ?, scope_points = ? WHERE id = ?`, u.s.Stamp(), scope, id)
	return err
}

func (u sprintUnit) Remove(ctx context.Context, id int64) error {
	_, err := u.tx.ExecContext(ctx, `DELETE FROM sprints WHERE id = ?`, id)
	return err
}

func (u sprintUnit) SnapBurndown(ctx context.Context) error { return u.s.snapBurndown(ctx, u.tx) }

func (u sprintUnit) Audit(ctx context.Context, author, subject string, e i18n.M) error {
	return u.s.audit(ctx, u.tx, author, subject, e)
}

type planRepo struct{ issueRepo }

func (r planRepo) SprintFor(ctx context.Context, id int64) (*issue.Sprint, error) {
	return r.s.Sprint(ctx, id)
}

func (r planRepo) TaskRef(ctx context.Context, ref string) (int64, error) {
	return ResolveRef(ctx, r.s.DB, ref)
}

func (r planRepo) Velocity(ctx context.Context) (float64, error) {
	return r.s.VelocityAvg(ctx, r.s.DB, 3)
}

// Ранг бэклога: чтения и записи переноса, решения — в issue.MoveInBacklog.

func (t issueTx) NeighborRank(ctx context.Context, rank string, except int64, below bool) (string, error) {
	var nb sql.NullString
	var err error
	if below {
		err = t.tx.QueryRowContext(ctx, `SELECT MAX(rank) FROM tasks WHERE rank < ? AND id <> ?`, rank, except).Scan(&nb)
	} else {
		err = t.tx.QueryRowContext(ctx, `SELECT MIN(rank) FROM tasks WHERE rank > ? AND id <> ?`, rank, except).Scan(&nb)
	}
	return nb.String, err
}

func (t issueTx) SetRank(ctx context.Context, id int64, rank string) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET rank = ?, updated_at = ? WHERE id = ?`, rank, t.s.Stamp(), id)
	return err
}

func (t issueTx) TaskLabel(ctx context.Context, id int64) string { return taskLabel(ctx, t.tx, id) }
