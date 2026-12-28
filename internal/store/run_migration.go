package store

const agentRunsSQL = `
	CREATE TABLE IF NOT EXISTS launch_projects (
		project   TEXT PRIMARY KEY REFERENCES projects(key) ON DELETE CASCADE,
		enabled   INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
		run_limit INTEGER NOT NULL DEFAULT 1 CHECK (run_limit BETWEEN 1 AND 20)
	);
	CREATE TABLE IF NOT EXISTS runners (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		name         TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
		prefix       TEXT NOT NULL UNIQUE,
		hash         TEXT NOT NULL,
		created_by   TEXT NOT NULL,
		created_at   TEXT NOT NULL,
		last_seen_at TEXT,
		revoked_at   TEXT
	);
	CREATE TABLE IF NOT EXISTS runner_projects (
		runner_id INTEGER NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
		project   TEXT NOT NULL REFERENCES projects(key) ON DELETE CASCADE,
		PRIMARY KEY (runner_id, project)
	);
	CREATE INDEX IF NOT EXISTS runner_projects_project ON runner_projects(project);
	CREATE TABLE IF NOT EXISTS launch_people (
		user_id    INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
		allowed_by TEXT NOT NULL,
		allowed_at TEXT NOT NULL
	);
	CREATE TABLE IF NOT EXISTS launch_home (
		id          INTEGER PRIMARY KEY CHECK (id = 1),
		home        TEXT NOT NULL,
		restored_at TEXT
	);
	CREATE TABLE IF NOT EXISTS agent_runs (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		task_id      INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		project      TEXT NOT NULL,
		agent        TEXT NOT NULL DEFAULT '',
		role         TEXT NOT NULL DEFAULT '',
		state        TEXT NOT NULL CHECK (state IN ('queued', 'claimed', 'running', 'stopping', 'done', 'failed', 'stopped', 'lost')),
		note         TEXT NOT NULL DEFAULT '',
		started_by   TEXT NOT NULL,
		stopped_by   TEXT NOT NULL DEFAULT '',
		runner_id    INTEGER REFERENCES runners(id) ON DELETE SET NULL,
		claim_hash   TEXT NOT NULL DEFAULT '',
		created_at   TEXT NOT NULL,
		claimed_at   TEXT,
		running_at   TEXT,
		ended_at     TEXT,
		leased_until TEXT
	);
	CREATE UNIQUE INDEX IF NOT EXISTS agent_runs_active ON agent_runs(task_id) WHERE state IN ('queued', 'claimed', 'running', 'stopping');
	CREATE INDEX IF NOT EXISTS agent_runs_task ON agent_runs(task_id, id);
	CREATE INDEX IF NOT EXISTS agent_runs_state ON agent_runs(state, project);
	-- Rows older than this step missed revocations: SettleLaunch resets them as for a restored copy.
	INSERT INTO launch_home(id, home) SELECT 1, 'copy'
	WHERE EXISTS (SELECT 1 FROM runners) OR EXISTS (SELECT 1 FROM launch_people) OR EXISTS (SELECT 1 FROM agent_runs)
	ON CONFLICT (id) DO UPDATE SET home = excluded.home;`
