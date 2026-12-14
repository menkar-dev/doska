package store

import (
	"context"
	"database/sql"

	"github.com/menkar-dev/doska/internal/issue"
)

const worklogCols = `SELECT id, task_id, author, minutes, day, comment, created_at, delta_min FROM worklogs WHERE `

const (
	qWorklogByID    = worklogCols + `id = ? ORDER BY day DESC, id DESC`
	qWorklogsOfTask = worklogCols + `task_id = ? ORDER BY day DESC, id DESC`
)

// worklogRepo — чтения журнала работ: запросы и сборка модели, правил нет. Записей у него нет по типу: пишет только
// worklogTx.
type worklogRepo struct{ q Querier }

// worklogTx — репозиторий над транзакцией единицы работы: чтения видят её записи, записи идут в неё.
type worklogTx struct {
	worklogRepo
	tx    *sql.Tx
	stamp func() string
}

var (
	_ issue.WorklogRepo = worklogRepo{}
	_ issue.WorklogTx   = worklogTx{}
)

// WorklogRepo — чтения журнала работ для сервисного слоя.
func (s *Store) WorklogRepo() issue.WorklogRepo { return worklogRepo{q: s.DB} }

// WorklogUnits — граница транзакции сценариев учёта времени.
func (s *Store) WorklogUnits() issue.WorklogUnits { return worklogUnits{s} }

func scanWorklogs(rows *sql.Rows, err error) ([]*Worklog, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Worklog{}
	for rows.Next() {
		var w Worklog
		var d sql.NullInt64
		if err := rows.Scan(&w.ID, &w.TaskID, &w.Author, &w.Minutes, &w.Day, &w.Comment, &w.CreatedAt, &d); err != nil {
			return nil, err
		}
		if d.Valid {
			v := int(d.Int64)
			w.Delta = &v
		}
		out = append(out, &w)
	}
	return out, rows.Err()
}

func (r worklogRepo) Worklog(ctx context.Context, id int64) (*Worklog, bool, error) {
	ws, err := scanWorklogs(r.q.QueryContext(ctx, qWorklogByID, id))
	if err != nil || len(ws) == 0 {
		return nil, false, err
	}
	return ws[0], true, nil
}

func (r worklogRepo) TaskWorklogs(ctx context.Context, task int64) ([]*Worklog, error) {
	return scanWorklogs(r.q.QueryContext(ctx, qWorklogsOfTask, task))
}

func (r worklogTx) InsertWorklog(ctx context.Context, task int64, author string, minutes int, day, comment string, delta *int) (int64, error) {
	return InsertID(ctx, r.tx, `INSERT INTO worklogs(task_id, author, minutes, day, comment, created_at, delta_min) VALUES (?,?,?,?,?,?,?)`,
		task, author, minutes, day, comment, r.stamp(), delta)
}

func (r worklogTx) DeleteWorklog(ctx context.Context, id int64) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM worklogs WHERE id = ?`, id)
	return err
}

type worklogUnits struct{ s *Store }

func (r worklogUnits) Write(ctx context.Context, fn func(issue.WorklogUnit) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(worklogUnit{r.s, tx}) })
}

// worklogUnit — единица работы учёта времени: раздаёт репозиторий работ, пишет остаток задачи и события журнала.
type worklogUnit struct {
	s  *Store
	tx *sql.Tx
}

var _ issue.WorklogUnit = worklogUnit{}

func (u worklogUnit) WorklogTx() issue.WorklogTx {
	return worklogTx{worklogRepo{q: u.tx}, u.tx, u.s.Stamp}
}

func (u worklogUnit) Emit(ctx context.Context, e issue.Event) error {
	return u.s.effects(u.tx).Emit(ctx, e)
}

// Чтение и запись домена задач: остаток в минутах.

func (u worklogUnit) WorkTask(ctx context.Context, id int64) (issue.WorkTask, error) {
	t, err := getTx(ctx, u.tx, id)
	if err != nil {
		return issue.WorkTask{}, err
	}
	return issue.WorkTask{Project: t.Project, Handle: t.Handle(), Archived: t.ProjectArchived, Remaining: t.RemainingMin, Explicit: t.ExplicitMin}, nil
}

func (u worklogUnit) SetRemaining(ctx context.Context, task int64, minutes *int) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE tasks SET remaining_min = ?, updated_at = ? WHERE id = ?`, minutes, u.s.Stamp(), task)
	return err
}
