package store

import (
	"context"
	"database/sql"
)

// SQLite has no ADD COLUMN IF NOT EXISTS, and a lowered user_version must not fail the replay.
func addSessionRun(ctx context.Context, tx *sql.Tx) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('agent_sessions') WHERE name = 'run_id'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE agent_sessions ADD COLUMN run_id INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS agent_sessions_run ON agent_sessions(run_id)`)
	return err
}
