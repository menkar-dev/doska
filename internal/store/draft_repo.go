package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/issue"
)

// The draft is the next sprint before anybody planned it. It is a row of sprint_rows only: the view sprints leaves it
// out, so this file alone may name the table.

// For queries over taskFrom: the sprint of the issue is not among the sprints, so it is the draft.
const inDraftSQL = `(t.sprint IS NOT NULL AND sp.id IS NULL)`

// For queries without that join.
const (
	draftQuery = `SELECT id FROM sprint_rows WHERE state = 'draft'`
	draftIDSQL = `(` + draftQuery + `)`
)

// Makes the draft at the first issue that needs it. Looks first: an insert that conflicts still spends an id.
func ensureDraft(ctx context.Context, q *sql.Tx, stamp string) (id int64, err error) {
	err = q.QueryRowContext(ctx, draftQuery).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	if _, err = q.ExecContext(ctx, `INSERT INTO sprint_rows(name, state, created_at) VALUES ('', 'draft', ?) ON CONFLICT DO NOTHING`, stamp); err != nil {
		return 0, err
	}
	err = q.QueryRowContext(ctx, draftQuery).Scan(&id)
	return id, err
}

// found == false — no draft.
func (r sprintTx) FillDraft(ctx context.Context, name string, sp issue.Sprint) (int64, bool, error) {
	var id int64
	err := r.tx.QueryRowContext(ctx, `UPDATE sprint_rows SET state = 'planned', name = ?, goal = ?, start_date = ?, end_date = ?, capacity = ?, filled_at = ?
		WHERE state = 'draft' RETURNING id`, name, sp.Goal, nullStr(sp.StartDate), nullStr(sp.EndDate), sp.Capacity, r.stamp()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

// The sprint made of the draft that existed at that moment.
func (r sprintRefs) FilledSince(ctx context.Context, at string) (int64, bool, error) {
	var id int64
	err := r.q.QueryRowContext(ctx, `SELECT id FROM sprint_rows WHERE created_at <= ? AND filled_at > ? ORDER BY filled_at LIMIT 1`, at, at).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}
