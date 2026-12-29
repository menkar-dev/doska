package store

// Postgres: schema_pg_023_github.sql.
const githubSQL = `
CREATE TABLE IF NOT EXISTS git_remotes (
	repo_id    INTEGER PRIMARY KEY REFERENCES git_repos(id) ON DELETE CASCADE,
	suggested  TEXT NOT NULL DEFAULT '',
	github     TEXT NOT NULL DEFAULT '',
	checked_at TEXT,
	error      TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS git_github (
	project TEXT PRIMARY KEY,
	token   TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS git_pulls (
	repo_id INTEGER NOT NULL REFERENCES git_repos(id) ON DELETE CASCADE,
	number  INTEGER NOT NULL,
	title   TEXT NOT NULL,
	state   TEXT NOT NULL,
	tests   TEXT NOT NULL,
	branch  TEXT NOT NULL,
	head    TEXT NOT NULL,
	PRIMARY KEY (repo_id, number)
);
CREATE TABLE IF NOT EXISTS git_pull_links (
	repo_id INTEGER NOT NULL,
	number  INTEGER NOT NULL,
	task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
	PRIMARY KEY (repo_id, number, task_id),
	FOREIGN KEY (repo_id, number) REFERENCES git_pulls(repo_id, number) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS git_pull_links_task ON git_pull_links(task_id);`
