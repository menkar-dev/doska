package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strconv"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

type runRepo struct {
	q  Querier
	pg bool
}

type runTx struct {
	runRepo
	tx *sql.Tx
}

const runCols = `SELECT r.id, r.task_id, r.project, r.agent, r.role, r.state, r.note, r.started_by, r.stopped_by,
	COALESCE(r.runner_id, 0), r.claim_hash, r.created_at, r.claimed_at, r.running_at, r.ended_at, r.leased_until FROM agent_runs r`

const (
	runHeldSQL   = `r.state IN ('claimed', 'running', 'stopping')`
	runActiveSQL = `r.state IN ('queued', 'claimed', 'running', 'stopping')`
)

func scanRun(s rowScanner) (*issue.Run, error) {
	r := &issue.Run{}
	var claimed, running, ended, lease sql.NullString
	err := s.Scan(&r.ID, &r.Task, &r.Project, &r.Agent, &r.Role, &r.State, &r.Note, &r.StartedBy, &r.StoppedBy,
		&r.Runner, &r.ClaimHash, &r.CreatedAt, &claimed, &running, &ended, &lease)
	r.ClaimedAt, r.RunningAt, r.EndedAt, r.Lease = claimed.String, running.String, ended.String, lease.String
	return r, err
}

// runRow and friends are wrappers: callers pass literal SQL (checked by sqlguard).
func (r runRepo) runRow(ctx context.Context, where string, args ...any) (*issue.Run, bool, error) {
	x, err := scanRun(r.q.QueryRowContext(ctx, runCols+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return x, true, nil
}

func (r runRepo) runRows(ctx context.Context, where string, args ...any) ([]*issue.Run, error) {
	rows, err := r.q.QueryContext(ctx, runCols+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.Run
	for rows.Next() {
		x, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (r runRepo) RunByID(ctx context.Context, id int64) (*issue.Run, bool, error) {
	return r.runRow(ctx, ` WHERE r.id = ?`, id)
}

func (r runRepo) ActiveRun(ctx context.Context, task int64) (*issue.Run, bool, error) {
	return r.runRow(ctx, ` WHERE r.task_id = ? AND `+runActiveSQL, task)
}

func (r runRepo) AgentRun(ctx context.Context, agent string) (*issue.Run, bool, error) {
	return r.runRow(ctx, ` WHERE r.agent = ? AND `+runHeldSQL+` ORDER BY r.id DESC LIMIT 1`, agent)
}

func (r runRepo) TaskRuns(ctx context.Context, task int64, limit int) ([]*issue.Run, error) {
	return r.runRows(ctx, ` WHERE r.task_id = ? ORDER BY r.id DESC LIMIT ?`, task, limit)
}

func (r runRepo) OpenRuns(ctx context.Context) ([]*issue.Run, error) {
	return r.runRows(ctx, ` WHERE r.state NOT IN ('done', 'stopped')
		AND NOT EXISTS (SELECT 1 FROM agent_runs x WHERE x.task_id = r.task_id AND x.id > r.id)`)
}

func (r runRepo) QueuedRuns(ctx context.Context) ([]*issue.Run, error) {
	return r.runRows(ctx, ` WHERE r.state = 'queued' ORDER BY r.id`)
}

func (r runRepo) RunnerRuns(ctx context.Context, runner int64) ([]*issue.Run, error) {
	return r.runRows(ctx, ` WHERE r.runner_id = ? AND `+runHeldSQL+` ORDER BY r.id`, runner)
}

func (r runRepo) UnfinishedRuns(ctx context.Context) ([]*issue.Run, error) {
	return r.runRows(ctx, ` WHERE r.state NOT IN ('done', 'failed', 'stopped') ORDER BY r.id`)
}

func (r runRepo) StaleRuns(ctx context.Context, now, queuedBefore string) ([]int64, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT r.id FROM agent_runs r JOIN tasks t ON t.id = r.task_id JOIN task_state st ON st.task_id = t.id
		WHERE (`+runHeldSQL+` AND r.leased_until < ?) OR (r.state = 'queued' AND (r.created_at < ?
			OR COALESCE(t.project, '') <> r.project OR st.category IN (`+closedCategoriesSQL+`) OR st.project_archived)) ORDER BY r.id`, now, queuedBefore)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (r runRepo) Working(ctx context.Context, project string) (int, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_runs r WHERE r.project = ? AND `+runHeldSQL, project).Scan(&n)
	return n, err
}

func (r runRepo) RunIssueOf(ctx context.Context, task int64) (issue.RunIssue, bool, error) {
	var i issue.RunIssue
	var seq sql.NullInt64
	var prefix string
	err := r.q.QueryRowContext(ctx, `SELECT COALESCE(t.project, ''), t.seq, st.project_prefix, st.category IN (`+closedCategoriesSQL+`),
		st.project_archived, `+OpenBlockerSQL+` FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.id = ?`, task).
		Scan(&i.Project, &seq, &prefix, &i.Closed, &i.Archived, &i.Blocked)
	if errors.Is(err, sql.ErrNoRows) {
		return i, false, nil
	}
	i.Key = "#" + strconv.FormatInt(task, 10)
	if seq.Valid && prefix != "" {
		i.Key = taskKey(prefix, &seq.Int64)
	}
	return i, err == nil, err
}

func (r runRepo) LaunchOf(ctx context.Context, project string) (issue.LaunchSettings, error) {
	s := issue.LaunchSettings{Project: project, Limit: 1}
	var on int
	err := r.q.QueryRowContext(ctx, `SELECT enabled, run_limit FROM launch_projects WHERE project = ?`, project).Scan(&on, &s.Limit)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	s.Enabled = on == 1
	return s, err
}

const runnerCols = `SELECT id, name, prefix, created_by, created_at, last_seen_at, revoked_at, hash FROM runners`

func (r runRepo) runnerRows(ctx context.Context, where string, args ...any) ([]*issue.Runner, []string, error) {
	rows, err := r.q.QueryContext(ctx, runnerCols+where, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []*issue.Runner
	var hashes []string
	for rows.Next() {
		x := &issue.Runner{}
		var seen, revoked sql.NullString
		var hash string
		if err := rows.Scan(&x.ID, &x.Name, &x.Prefix, &x.CreatedBy, &x.CreatedAt, &seen, &revoked, &hash); err != nil {
			return nil, nil, err
		}
		x.LastSeenAt, x.RevokedAt = seen.String, revoked.String
		out, hashes = append(out, x), append(hashes, hash)
	}
	return out, hashes, rows.Err()
}

func (r runRepo) withProjects(ctx context.Context, rs []*issue.Runner) error {
	byID := map[int64]*issue.Runner{}
	for _, x := range rs {
		byID[x.ID] = x
	}
	rows, err := r.q.QueryContext(ctx, `SELECT runner_id, project FROM runner_projects ORDER BY project`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			return err
		}
		if x := byID[id]; x != nil {
			x.Projects = append(x.Projects, p)
		}
	}
	return rows.Err()
}

func (r runRepo) Runners(ctx context.Context) ([]*issue.Runner, error) {
	rs, _, err := r.runnerRows(ctx, ` WHERE revoked_at IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return rs, r.withProjects(ctx, rs)
}

func (r runRepo) runnerRow(ctx context.Context, where string, arg any) (*issue.Runner, string, bool, error) {
	rs, hashes, err := r.runnerRows(ctx, where, arg)
	if err != nil || len(rs) == 0 {
		return nil, "", false, err
	}
	return rs[0], hashes[0], true, r.withProjects(ctx, rs)
}

func (r runRepo) RunnerByID(ctx context.Context, id int64) (*issue.Runner, bool, error) {
	x, _, found, err := r.runnerRow(ctx, ` WHERE id = ?`, id)
	return x, found, err
}

func (r runRepo) RunnerByPrefix(ctx context.Context, prefix string) (*issue.Runner, string, bool, error) {
	return r.runnerRow(ctx, ` WHERE prefix = ?`, prefix)
}

func (r runRepo) Launcher(ctx context.Context, user int64) (bool, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM launch_people WHERE user_id = ?`, user).Scan(&n)
	return n == 1, err
}

func (r runRepo) Launchers(ctx context.Context) (map[int64]bool, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT user_id FROM launch_people`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// A restored copy is told apart by launch_home: a marker in SQLite snapshots, table and xact ids in Postgres.
const liteHome = "live"

func (r runRepo) AtHome(ctx context.Context) (known, same bool, err error) {
	var home, here string
	if r.pg {
		err = r.q.QueryRowContext(ctx, `SELECT home, 'launch_home'::regclass::oid::text || '/' || xmin::text FROM launch_home`).Scan(&home, &here)
	} else {
		here = liteHome
		err = r.q.QueryRowContext(ctx, `SELECT home FROM launch_home`).Scan(&home)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	return true, home == here, err
}

func (r runRepo) RestoredAt(ctx context.Context) (string, error) {
	var at sql.NullString
	err := r.q.QueryRowContext(ctx, `SELECT restored_at FROM launch_home`).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return at.String, err
}

func (r runTx) SetHome(ctx context.Context, restoredAt string) error {
	at := sql.NullString{String: restoredAt, Valid: restoredAt != ""}
	if r.pg {
		_, err := r.tx.ExecContext(ctx, `INSERT INTO launch_home(id, home, restored_at)
			VALUES (1, 'launch_home'::regclass::oid::text || '/' || pg_current_xact_id()::xid::text, ?)
			ON CONFLICT (id) DO UPDATE SET home = excluded.home, restored_at = COALESCE(excluded.restored_at, launch_home.restored_at)`, at)
		return err
	}
	_, err := r.tx.ExecContext(ctx, `INSERT INTO launch_home(id, home, restored_at) VALUES (1, ?, ?)
		ON CONFLICT (id) DO UPDATE SET home = excluded.home, restored_at = COALESCE(excluded.restored_at, launch_home.restored_at)`, liteHome, at)
	return err
}

const markCopySQL = `INSERT INTO launch_home(id, home) VALUES (1, 'copy') ON CONFLICT (id) DO UPDATE SET home = excluded.home`

func (r runTx) MarkCopy(ctx context.Context) error {
	_, err := r.tx.ExecContext(ctx, markCopySQL)
	return err
}

func markCopy(ctx context.Context, db *sql.DB) error {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'launch_home'`).Scan(&n); err != nil || n == 0 {
		return err
	}
	_, err := db.ExecContext(ctx, markCopySQL)
	return err
}

func MarkSQLiteCopy(ctx context.Context, path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	return markCopy(ctx, db)
}

func (r runTx) SetLauncher(ctx context.Context, user int64, on bool, by, at string) (bool, error) {
	if on {
		return r.runMoved(ctx, `INSERT INTO launch_people(user_id, allowed_by, allowed_at) VALUES (?,?,?) ON CONFLICT (user_id) DO NOTHING`, user, by, at)
	}
	return r.runMoved(ctx, `DELETE FROM launch_people WHERE user_id = ?`, user)
}

func (r runTx) ClearLaunchers(ctx context.Context) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM launch_people`)
	return err
}

func (r runTx) runMoved(ctx context.Context, query string, args ...any) (bool, error) {
	res, err := r.tx.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (r runTx) InsertRun(ctx context.Context, x issue.Run) (int64, error) {
	var id int64
	err := r.tx.QueryRowContext(ctx, `INSERT INTO agent_runs(task_id, project, agent, role, state, started_by, created_at)
		VALUES (?,?,?,?,?,?,?) RETURNING id`, x.Task, x.Project, x.Agent, x.Role, x.State, x.StartedBy, x.CreatedAt).Scan(&id)
	return id, err
}

func (r runTx) TakeRun(ctx context.Context, id, runner int64, claimHash, agent, role, at, until string) (bool, error) {
	return r.runMoved(ctx, `UPDATE agent_runs SET state = 'claimed', runner_id = ?, claim_hash = ?, agent = ?, role = ?, note = '',
		claimed_at = ?, leased_until = ? WHERE id = ? AND state = 'queued'`, runner, claimHash, agent, role, at, until, id)
}

func (r runTx) BeatRun(ctx context.Context, id int64, from, to, at, until string) (bool, error) {
	if at != "" {
		if _, err := r.tx.ExecContext(ctx, `UPDATE agent_runs SET running_at = ? WHERE id = ? AND state = ?`, at, id, from); err != nil {
			return false, err
		}
	}
	return r.runMoved(ctx, `UPDATE agent_runs SET state = ?, leased_until = ?, ended_at = NULL WHERE id = ? AND state = ?`, to, until, id, from)
}

// A launch token does not outlive the work it was given for: a stop, an end or a revoked runner revokes it.
func (r runTx) dropTokens(ctx context.Context, moved bool, err error, run int64, at string) (bool, error) {
	if err != nil || !moved {
		return moved, err
	}
	_, err = r.tx.ExecContext(ctx, `UPDATE agent_sessions SET revoked_at = ? WHERE run_id = ? AND revoked_at IS NULL`,
		at, run)
	return moved, err
}

func (r runTx) MoveRun(ctx context.Context, id int64, from, to, stoppedBy string) (bool, error) {
	moved, err := r.runMoved(ctx, `UPDATE agent_runs SET state = ?, stopped_by = ? WHERE id = ? AND state = ?`, to, stoppedBy, id, from)
	return r.dropTokens(ctx, moved, err, id, time.Now().UTC().Format(issue.TimeLayout))
}

func (r runTx) EndRun(ctx context.Context, id int64, from, to, note, stoppedBy, at string) (bool, error) {
	moved, err := r.runMoved(ctx, `UPDATE agent_runs SET state = ?, note = ?, stopped_by = ?, ended_at = ?, leased_until = NULL
		WHERE id = ? AND state = ?`, to, note, stoppedBy, at, id, from)
	return r.dropTokens(ctx, moved, err, id, at)
}

func (r runTx) SetRunNote(ctx context.Context, id int64, note string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE agent_runs SET note = ? WHERE id = ?`, note, id)
	return err
}

func (r runTx) PutLaunch(ctx context.Context, s issue.LaunchSettings) error {
	on := 0
	if s.Enabled {
		on = 1
	}
	_, err := r.tx.ExecContext(ctx, `INSERT INTO launch_projects(project, enabled, run_limit) VALUES (?,?,?)
		ON CONFLICT (project) DO UPDATE SET enabled = excluded.enabled, run_limit = excluded.run_limit`, s.Project, on, s.Limit)
	return err
}

func (r runTx) InsertRunner(ctx context.Context, x issue.Runner, hash string) (int64, error) {
	var id int64
	err := r.tx.QueryRowContext(ctx, `INSERT INTO runners(name, prefix, hash, created_by, created_at) VALUES (?,?,?,?,?) RETURNING id`,
		x.Name, x.Prefix, hash, x.CreatedBy, x.CreatedAt).Scan(&id)
	return id, err
}

func (r runTx) RevokeRunner(ctx context.Context, id int64, at string) error {
	if _, err := r.tx.ExecContext(ctx, `UPDATE runners SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, at, id); err != nil {
		return err
	}
	_, err := r.tx.ExecContext(ctx, `UPDATE agent_sessions SET revoked_at = ? WHERE revoked_at IS NULL
		AND run_id IN (SELECT id FROM agent_runs WHERE runner_id = ?)`, at, id)
	return err
}

func (r runTx) TouchRunner(ctx context.Context, id int64, at string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE runners SET last_seen_at = ? WHERE id = ?`, at, id)
	return err
}

func (r runTx) SetRunnerProject(ctx context.Context, runner int64, project string, on bool) error {
	if on {
		_, err := r.tx.ExecContext(ctx, `INSERT INTO runner_projects(runner_id, project) VALUES (?,?) ON CONFLICT (runner_id, project) DO NOTHING`, runner, project)
		return err
	}
	_, err := r.tx.ExecContext(ctx, `DELETE FROM runner_projects WHERE runner_id = ? AND project = ?`, runner, project)
	return err
}

func (s *Store) RunRepo() issue.RunRepo { return runRepo{s.DB, s.Dialect.name() == "postgres"} }

func (u userUnit) RunTx() issue.RunTx {
	return runTx{runRepo{u.tx, u.s.Dialect.name() == "postgres"}, u.tx}
}

func (u userUnit) Rights() issue.PermissionRepo { return permissionRepo{u.tx} }

func (u userUnit) TaskScope() issue.Tx { return issue.NewScope(newTaskUnit(u.s, u.tx)) }
