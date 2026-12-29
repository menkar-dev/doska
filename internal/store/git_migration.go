package store

// Postgres: schema_pg_022_git.sql.
const gitSQL = `
CREATE TABLE IF NOT EXISTS git_repos (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	project      TEXT NOT NULL,
	name         TEXT NOT NULL DEFAULT '',
	host         TEXT NOT NULL DEFAULT '',
	prefix       TEXT NOT NULL UNIQUE,
	hash         TEXT NOT NULL,
	created_at   TEXT NOT NULL,
	last_at      TEXT,
	committed_at TEXT
);
CREATE INDEX IF NOT EXISTS git_repos_project ON git_repos(project);
CREATE TABLE IF NOT EXISTS git_branches (
	repo_id    INTEGER NOT NULL REFERENCES git_repos(id) ON DELETE CASCADE,
	task_id    INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
	branch     TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (repo_id, task_id, branch)
);
CREATE INDEX IF NOT EXISTS git_branches_task ON git_branches(task_id);
CREATE TABLE IF NOT EXISTS git_commits (
	repo_id      INTEGER NOT NULL REFERENCES git_repos(id) ON DELETE CASCADE,
	task_id      INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
	sha          TEXT NOT NULL,
	branch       TEXT NOT NULL,
	title        TEXT NOT NULL,
	author       TEXT NOT NULL,
	committed_at TEXT NOT NULL,
	PRIMARY KEY (repo_id, task_id, sha)
);
CREATE INDEX IF NOT EXISTS git_commits_task ON git_commits(task_id);`
