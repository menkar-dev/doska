package store

import (
	"context"
	"database/sql"

	"github.com/menkar-dev/doska/internal/issue"
)

// Планирование спринта и ранг бэклога: чтения и записи переноса, решения — в issue.Plan и issue.MoveInBacklog.

// Planning — порт планирования спринта: пакет правок задач плюс чтения вне единицы работы.
func (s *Store) Planning() issue.PlanRepo { return planRepo{issueRepo{s}} }

type planRepo struct{ issueRepo }

func (r planRepo) TaskRef(ctx context.Context, ref string) (int64, error) {
	return ResolveRef(ctx, r.s.DB, ref)
}

func (r planRepo) Velocity(ctx context.Context) (float64, error) {
	return r.s.VelocityAvg(ctx, r.s.DB, 3)
}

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
