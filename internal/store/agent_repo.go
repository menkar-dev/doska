package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/menkar-dev/doska/internal/issue"
)

const fieldAgentLease = "agent_lease"

type agentRepo struct{ q Querier }

type agentTx struct {
	agentRepo
	tx *sql.Tx
}

const agentCols = `SELECT u.id, u.author, COALESCE(p.role, ''), u.role = 'admin', u.disabled_at IS NOT NULL,
	COALESCE(p.alias_of, 0), p.leased_until, COALESCE(p.lease_card, '')
	FROM users u LEFT JOIN agent_profiles p ON p.user_id = u.id WHERE u.kind = 'agent'`

func scanAgent(r rowScanner) (*issue.Agent, error) {
	a := &issue.Agent{}
	var until sql.NullString
	err := r.Scan(&a.ID, &a.Name, &a.Role, &a.Admin, &a.Disabled, &a.AliasOf, &until, &a.LeaseCard)
	a.LeasedUntil = until.String
	return a, err
}

func scanAgents(rows *sql.Rows, err error) ([]*issue.Agent, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.Agent
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func oneAgent(row *sql.Row) (*issue.Agent, bool, error) {
	a, err := scanAgent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return a, true, nil
}

func (r agentRepo) Agents(ctx context.Context) ([]*issue.Agent, error) {
	return scanAgents(r.q.QueryContext(ctx, agentCols+` ORDER BY u.author`))
}

func (r agentRepo) AgentByName(ctx context.Context, name string) (*issue.Agent, bool, error) {
	return oneAgent(r.q.QueryRowContext(ctx, agentCols+` AND u.author = ?`, name))
}

func (r agentRepo) AgentByID(ctx context.Context, id int64) (*issue.Agent, bool, error) {
	return oneAgent(r.q.QueryRowContext(ctx, agentCols+` AND u.id = ?`, id))
}

func (r agentRepo) Pool(ctx context.Context, role string) ([]*issue.Agent, error) {
	return scanAgents(r.q.QueryContext(ctx, agentCols+` AND p.role = ? AND p.alias_of IS NULL AND u.disabled_at IS NULL
		ORDER BY (p.leased_until IS NOT NULL), p.leased_until, u.author`, role))
}

// Facts — по всем агентам сразу: пять запросов при любом их числе.
func (r agentRepo) Facts(ctx context.Context, now string) (map[int64]issue.AgentFacts, error) {
	out := map[int64]issue.AgentFacts{}
	count := func(rows *sql.Rows, err error, set func(*issue.AgentFacts, int)) error {
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var n int
			if err := rows.Scan(&id, &n); err != nil {
				return err
			}
			f := out[id]
			set(&f, n)
			out[id] = f
		}
		return rows.Err()
	}
	rows, err := r.q.QueryContext(ctx, `SELECT u.id, COUNT(*) FROM users u JOIN entries e ON e.author = u.author
		WHERE u.kind = 'agent' GROUP BY u.id`)
	if err := count(rows, err, func(f *issue.AgentFacts, n int) { f.Entries = n }); err != nil {
		return nil, err
	}
	rows, err = r.q.QueryContext(ctx, `SELECT u.id, COUNT(*) FROM users u JOIN tasks t ON t.assignee = u.author
		JOIN workflow_statuses s ON s.id = t.status_id JOIN projects p ON p.key = t.project
		WHERE u.kind = 'agent' AND s.category NOT IN ('done', 'cancelled') AND p.archived_at IS NULL GROUP BY u.id`)
	if err := count(rows, err, func(f *issue.AgentFacts, n int) { f.OpenTasks = n }); err != nil {
		return nil, err
	}
	rows, err = r.q.QueryContext(ctx, `SELECT user_id, COUNT(*) FROM api_tokens WHERE revoked_at IS NULL
		AND (expires_at IS NULL OR expires_at > ?) GROUP BY user_id`, now)
	if err := count(rows, err, func(f *issue.AgentFacts, n int) { f.Tokens = n }); err != nil {
		return nil, err
	}
	rows, err = r.q.QueryContext(ctx, `SELECT user_id, COUNT(*) FROM group_members GROUP BY user_id`)
	if err := count(rows, err, func(f *issue.AgentFacts, n int) { f.Groups = n }); err != nil {
		return nil, err
	}
	rows, err = r.q.QueryContext(ctx, `SELECT user_id, project FROM project_role_members
		WHERE user_id IS NOT NULL ORDER BY project`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		f := out[id]
		f.Projects = append(f.Projects, p)
		out[id] = f
	}
	return out, rows.Err()
}

type agentLeaseCfg struct {
	Minutes int `json:"minutes"`
}

func (r agentRepo) LeaseMinutes(ctx context.Context) (int, error) {
	var raw string
	err := r.q.QueryRowContext(ctx, `SELECT config FROM fields WHERE key = ?`, fieldAgentLease).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return issue.DefaultLeaseMinutes, nil
	}
	if err != nil {
		return 0, err
	}
	var c agentLeaseCfg
	if err := json.Unmarshal([]byte(raw), &c); err != nil || c.Minutes < 1 {
		return issue.DefaultLeaseMinutes, nil
	}
	return c.Minutes, nil
}

func (r agentTx) TakeLease(ctx context.Context, id int64, now, until, card string, session int64) (bool, error) {
	res, err := r.tx.ExecContext(ctx, `UPDATE agent_profiles SET leased_until = ?, lease_card = ?, lease_session = ?
		WHERE user_id = ? AND (leased_until IS NULL OR leased_until <= ?)`, until, card, session, id, now)
	return oneRow(res, err)
}

func (r agentTx) BindLease(ctx context.Context, id, session int64, now, until string) (bool, error) {
	res, err := r.tx.ExecContext(ctx, `UPDATE agent_profiles SET leased_until = ?, lease_session = ?
		WHERE user_id = ? AND (lease_session IN (0, ?) OR leased_until IS NULL OR leased_until <= ?)`, until, session, id, session, now)
	return oneRow(res, err)
}

func oneRow(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (r agentTx) ExtendLease(ctx context.Context, id int64, now, until string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE agent_profiles SET leased_until = ? WHERE user_id = ? AND leased_until > ?`, until, id, now)
	return err
}

func (r agentTx) ExtendSessionLease(ctx context.Context, session, id int64, now, until string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE agent_profiles SET leased_until = ?
		WHERE user_id = ? AND lease_session = ? AND leased_until > ? AND leased_until < ?`, until, id, session, now, until)
	return err
}

func (r agentTx) DropLease(ctx context.Context, id int64) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE agent_profiles SET leased_until = NULL, lease_session = 0 WHERE user_id = ?`, id)
	return err
}

func (r agentTx) PutRole(ctx context.Context, id int64, role string) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO agent_profiles(user_id, role) VALUES (?, ?)
		ON CONFLICT (user_id) DO UPDATE SET role = excluded.role`, id, role)
	return err
}

func (r agentTx) PutLeaseMinutes(ctx context.Context, minutes int) error {
	b, err := json.Marshal(agentLeaseCfg{minutes})
	if err != nil {
		return err
	}
	_, err = r.tx.ExecContext(ctx, `INSERT INTO fields(key, name, type, config) VALUES (?, 'Agent lease', 'settings', ?)
		ON CONFLICT (key) DO UPDATE SET config = excluded.config`, fieldAgentLease, string(b))
	return err
}

func (r agentTx) MakeAlias(ctx context.Context, id, main int64) error {
	if _, err := r.tx.ExecContext(ctx, `UPDATE agent_profiles SET alias_of = ? WHERE alias_of = ?`, main, id); err != nil {
		return err
	}
	if _, err := r.tx.ExecContext(ctx, `INSERT INTO agent_profiles(user_id, alias_of) VALUES (?, ?)
		ON CONFLICT (user_id) DO UPDATE SET alias_of = excluded.alias_of, leased_until = NULL, lease_session = 0`, id, main); err != nil {
		return err
	}
	if err := moveAuthor(ctx, r.tx, id, main); err != nil {
		return err
	}
	return dropUserRoles(ctx, r.tx, id)
}

func (r agentTx) DeleteAgent(ctx context.Context, id int64) error {
	if err := deleteAgentRow(ctx, r.tx, id); err != nil {
		return err
	}
	return syncLegacyMembers(ctx, r.tx)
}

func (s *Store) AgentRepo() issue.AgentRepo { return agentRepo{s.DB} }

func (u userUnit) AgentTx() issue.AgentTx { return agentTx{agentRepo{u.tx}, u.tx} }
