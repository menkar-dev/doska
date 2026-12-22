package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/sqlq"
)

// statusRepo — issue.Statuses над базой, без кэша.
type statusRepo struct{ q Querier }

var _ issue.Statuses = statusRepo{}

// Statuses — слой статусов для сервисов.
func (s *Store) Statuses() issue.Statuses { return statusRepo{q: s.DB} }

const statusSelect = `SELECT ws.id, ws.workflow_id, ws.key, ws.label, ws.color, ws.category, ws.wip, ws.pos, ws.waits_owner, ws.queue
	FROM workflow_statuses ws`

func scanStatus(r rowScanner) (issue.Status, error) {
	var s issue.Status
	var wip sql.NullInt64
	if err := r.Scan(&s.ID, &s.WorkflowID, &s.Key, &s.Label, &s.Color, &s.Category, &wip, &s.Pos, &s.WaitsOwner, &s.Queue); err != nil {
		return s, err
	}
	if wip.Valid {
		v := int(wip.Int64)
		s.WIP = &v
	}
	return s, nil
}

func (r statusRepo) one(row *sql.Row) (issue.Status, bool, error) {
	s, err := scanStatus(row)
	if errors.Is(err, sql.ErrNoRows) {
		return issue.Status{}, false, nil
	}
	return s, err == nil, err
}

func statusRows(rows *sql.Rows, err error) ([]issue.Status, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.Status
	for rows.Next() {
		s, err := scanStatus(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r statusRepo) ByID(ctx context.Context, id int64) (issue.Status, bool, error) {
	return r.one(r.q.QueryRowContext(ctx, statusSelect+` WHERE ws.id = ?`, id))
}

func (r statusRepo) ByKey(ctx context.Context, workflowID int64, key string) (issue.Status, bool, error) {
	return r.one(r.q.QueryRowContext(ctx, statusSelect+` WHERE ws.workflow_id = ? AND ws.key = ?`, workflowID, key))
}

func (r statusRepo) OfProject(ctx context.Context, project string) ([]issue.Status, error) {
	return statusRows(r.q.QueryContext(ctx, statusSelect+` JOIN projects p ON p.workflow_id = ws.workflow_id WHERE p.key = ? ORDER BY ws.pos`, project))
}

func (r statusRepo) OfWorkflow(ctx context.Context, workflowID int64) ([]issue.Status, error) {
	return statusRows(r.q.QueryContext(ctx, statusSelect+` WHERE ws.workflow_id = ? ORDER BY ws.pos`, workflowID))
}

func (r statusRepo) OfLiveProjects(ctx context.Context) ([]issue.Status, error) {
	// участнику — только процессы видимых проектов: статус чужого процесса выдал бы проект
	q := sqlq.Cat(sqlq.Const(statusSelect+` WHERE ws.workflow_id IN (SELECT workflow_id FROM projects WHERE archived_at IS NULL`),
		visPart(ctx, sqlq.Const(` AND `), sqlq.Const(`key`), sqlq.Cat()), sqlq.Const(`) ORDER BY ws.workflow_id, ws.pos`))
	return statusRows(r.q.QueryContext(ctx, q.SQL(), q.Args()...))
}

// visibleAll — статусы процессов, которые читающий видит: процессов видимых проектов и ничьих.
func (r statusRepo) visibleAll(ctx context.Context) ([]issue.Status, error) {
	vis := visPart(ctx, sqlq.Const(` WHERE (ws.workflow_id IN (SELECT workflow_id FROM projects WHERE `), sqlq.Const(`key`),
		sqlq.Const(`) OR NOT EXISTS (SELECT 1 FROM projects p WHERE p.workflow_id = ws.workflow_id))`))
	q := sqlq.Cat(sqlq.Const(statusSelect), vis, sqlq.Const(` ORDER BY ws.workflow_id, ws.pos`))
	return statusRows(r.q.QueryContext(ctx, q.SQL(), q.Args()...))
}

func (r statusRepo) All(ctx context.Context) ([]issue.Status, error) {
	return statusRows(r.q.QueryContext(ctx, statusSelect+` ORDER BY ws.workflow_id, ws.pos`))
}
