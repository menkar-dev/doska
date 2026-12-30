package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

func (r workflowRepo) RememberedBy(ctx context.Context, wid int64) ([]string, error) {
	return StringList(ctx, r.q, `SELECT key FROM projects WHERE full_workflow_id = ? ORDER BY key`, wid)
}

func (r workflowTx) SimpleTemplate() []workflow.WStatus { return simpleColumns() }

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

func (r projectRepo) ModeState(ctx context.Context, key string) (issue.ModeState, bool, error) {
	var s issue.ModeState
	var full, private sql.NullInt64
	err := r.q.QueryRowContext(ctx, `SELECT p.mode, p.workflow_id, p.full_workflow_id, p.archived_at IS NOT NULL,
			(SELECT w.id FROM workflows w WHERE w.project_key = p.key) FROM projects p WHERE p.key = ?`, key).
		Scan(&s.Mode, &s.Workflow, &full, &s.Archived, &private)
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	s.Full, s.Private = full.Int64, private.Int64
	return s, err == nil, err
}

func (r projectRepo) ModeCounts(ctx context.Context, key string) (issue.ModeCounts, error) {
	var c issue.ModeCounts
	err := r.q.QueryRowContext(ctx, `WITH t AS (SELECT id, type, points, sprint FROM tasks WHERE project = ?1)
		SELECT (SELECT COUNT(*) FROM workflow_statuses s JOIN projects p ON p.workflow_id = s.workflow_id WHERE p.key = ?1),
			(SELECT COUNT(*) FROM t),
			(SELECT COUNT(DISTINCT g.tag) FROM task_tags g JOIN t ON t.id = g.task_id),
			(SELECT COUNT(*) FROM entries e JOIN t ON t.id = e.task_id WHERE e.kind = 'comment' AND e.deleted_at IS NULL),
			(SELECT COUNT(*) FROM attachments a JOIN t ON t.id = a.task_id),
			(SELECT COUNT(*) FROM (SELECT sprint FROM t WHERE sprint IS NOT NULL
				UNION SELECT m.sprint_id FROM sprint_tasks m JOIN t ON t.id = m.task_id) x),
			(SELECT COUNT(*) FROM t WHERE points IS NOT NULL),
			(SELECT COUNT(*) FROM t WHERE type = 'epic'),
			(SELECT COUNT(*) FROM task_links l WHERE l.src IN (SELECT id FROM t) OR l.dst IN (SELECT id FROM t)),
			(SELECT COUNT(*) FROM versions v WHERE v.project = ?1)`, key).
		Scan(&c.Columns, &c.Cards, &c.Labels, &c.Comments, &c.Files, &c.Sprints, &c.Estimates, &c.Epics, &c.Links, &c.Releases)
	return c, err
}

func (r projectRepo) ParkedCards(ctx context.Context, project string) ([]issue.ParkedCard, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT t.id, t.done_at, p.column_key, p.moved_to FROM simple_parked p
		JOIN tasks t ON t.id = p.task_id JOIN task_state st ON st.task_id = t.id
		WHERE t.project = ? AND st.status_key = p.moved_to ORDER BY t.id`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.ParkedCard
	for rows.Next() {
		var c issue.ParkedCard
		var done sql.NullString
		if err := rows.Scan(&c.ID, &done, &c.Column, &c.At); err != nil {
			return nil, err
		}
		if done.Valid {
			c.DoneAt = &done.String
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r projectTx) SetMode(ctx context.Context, key, mode string, wid, full int64) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE projects SET mode = ?, workflow_id = ?, full_workflow_id = ? WHERE key = ?`,
		mode, wid, sql.NullInt64{Int64: full, Valid: full != 0}, key)
	return err
}

func (r projectTx) ParkCard(ctx context.Context, task int64, column, at string) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO simple_parked(task_id, column_key, moved_to) VALUES (?,?,?)
		ON CONFLICT (task_id) DO UPDATE SET column_key = excluded.column_key, moved_to = excluded.moved_to`, task, column, at)
	return err
}

func (r projectTx) DropParked(ctx context.Context, project string) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM simple_parked WHERE task_id IN (SELECT id FROM tasks WHERE project = ?)`, project)
	return err
}
