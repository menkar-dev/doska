package store

import (
	"context"
	"database/sql"
)

// The marker says what an unset TASKBOARD_SHARED_TOKEN_MODE means: an installation that existed before this
// step keeps the shared token (warn); migrate and MigratePG turn a brand new database to off.
const agentSessionsSQL = `
	CREATE TABLE IF NOT EXISTS agent_sessions (
		id             INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		prefix         TEXT NOT NULL UNIQUE,
		hash           TEXT NOT NULL,
		secret_gen     TEXT NOT NULL,
		created_at     TEXT NOT NULL,
		expires_at     TEXT NOT NULL,
		max_expires_at TEXT NOT NULL,
		revoked_at     TEXT
	);
	CREATE INDEX IF NOT EXISTS agent_sessions_user ON agent_sessions(user_id);
	INSERT INTO fields(key, name, type, config) VALUES ('shared_default', 'Shared token default', 'settings', '"warn"')
		ON CONFLICT DO NOTHING;`

// SQLite has no ADD COLUMN IF NOT EXISTS, and a lowered user_version must not fail the replay.
func addLeaseSession(ctx context.Context, tx *sql.Tx) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('agent_profiles') WHERE name = 'lease_session'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := tx.ExecContext(ctx, `ALTER TABLE agent_profiles ADD COLUMN lease_session INTEGER NOT NULL DEFAULT 0`)
	return err
}

const (
	fieldSharedDefault = "shared_default"
	freshSharedSQL     = `UPDATE fields SET config = '"off"' WHERE key = 'shared_default'`
)
