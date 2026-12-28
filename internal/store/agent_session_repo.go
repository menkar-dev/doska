package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/menkar-dev/doska/internal/issue"
)

const agentSessionCols = `id, user_id, prefix, secret_gen, created_at, expires_at, max_expires_at, revoked_at`

func scanAgentSession(r rowScanner, extra ...any) (*issue.AgentSession, error) {
	s := &issue.AgentSession{}
	var rev sql.NullString
	err := r.Scan(append([]any{&s.ID, &s.UserID, &s.Prefix, &s.SecretGen, &s.CreatedAt, &s.ExpiresAt, &s.MaxExpiresAt, &rev}, extra...)...)
	s.RevokedAt = rev.String
	return s, err
}

func (r agentRepo) AgentSessionByPrefix(ctx context.Context, prefix string) (*issue.AgentSession, string, bool, error) {
	var hash string
	s, err := scanAgentSession(r.q.QueryRowContext(ctx, `SELECT `+agentSessionCols+`, hash FROM agent_sessions WHERE prefix = ?`, prefix), &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, nil
	}
	return s, hash, err == nil, err
}

func (r agentRepo) AgentSessionByID(ctx context.Context, id int64) (*issue.AgentSession, bool, error) {
	s, err := scanAgentSession(r.q.QueryRowContext(ctx, `SELECT `+agentSessionCols+` FROM agent_sessions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return s, err == nil, err
}

func (r agentRepo) SessionAgents(ctx context.Context, session int64, now string) ([]*issue.Agent, error) {
	return scanAgents(r.q.QueryContext(ctx, agentCols+` AND p.lease_session = ? AND p.leased_until > ? ORDER BY u.author`, session, now))
}

func (r agentTx) InsertAgentSession(ctx context.Context, s issue.AgentSession, hash string) (int64, error) {
	var id int64
	err := r.tx.QueryRowContext(ctx, `INSERT INTO agent_sessions(user_id, prefix, hash, secret_gen, created_at, expires_at, max_expires_at)
		VALUES (?,?,?,?,?,?,?) RETURNING id`, s.UserID, s.Prefix, hash, s.SecretGen, s.CreatedAt, s.ExpiresAt, s.MaxExpiresAt).Scan(&id)
	return id, err
}

func (r agentTx) RenewAgentSession(ctx context.Context, id int64, expires string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE agent_sessions SET expires_at = ? WHERE id = ? AND revoked_at IS NULL`, expires, id)
	return err
}

func (r agentTx) RevokeAgentSession(ctx context.Context, id int64, at string) error {
	if _, err := r.tx.ExecContext(ctx, `UPDATE agent_sessions SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, at, id); err != nil {
		return err
	}
	_, err := r.tx.ExecContext(ctx, `UPDATE agent_profiles SET leased_until = NULL, lease_session = 0 WHERE lease_session = ?`, id)
	return err
}

func (r agentTx) RevokeAgentSessionsExcept(ctx context.Context, gen, at string) (int64, error) {
	if _, err := r.tx.ExecContext(ctx, `UPDATE agent_profiles SET leased_until = NULL, lease_session = 0
		WHERE lease_session IN (SELECT id FROM agent_sessions WHERE revoked_at IS NULL AND secret_gen <> ?)`, gen); err != nil {
		return 0, err
	}
	res, err := r.tx.ExecContext(ctx, `UPDATE agent_sessions SET revoked_at = ? WHERE revoked_at IS NULL AND secret_gen <> ?`, at, gen)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (r agentTx) PruneAgentSessions(ctx context.Context, before string) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM agent_sessions WHERE max_expires_at < ?`, before)
	return err
}

// "warn" or "off"; a missing or unreadable marker is warn.
func (s *Store) SharedTokenDefault(ctx context.Context) (string, error) {
	var raw, v string
	err := s.DB.QueryRowContext(ctx, `SELECT config FROM fields WHERE key = ?`, fieldSharedDefault).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "warn", nil
	}
	if err != nil {
		return "", err
	}
	if json.Unmarshal([]byte(raw), &v) != nil || v != "off" {
		return "warn", nil
	}
	return v, nil
}
