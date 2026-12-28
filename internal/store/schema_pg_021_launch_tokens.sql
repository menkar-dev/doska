-- Launch tokens: a session token bound to one run (SQLite #47).
ALTER TABLE agent_sessions ADD COLUMN IF NOT EXISTS run_id bigint NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS agent_sessions_run ON agent_sessions (run_id);
