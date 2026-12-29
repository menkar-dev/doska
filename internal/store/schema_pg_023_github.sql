-- Pull requests and test results read from GitHub (SQLite #51).
CREATE TABLE IF NOT EXISTS git_remotes (
	repo_id    bigint PRIMARY KEY REFERENCES git_repos(id) ON DELETE CASCADE,
	suggested  text   NOT NULL DEFAULT '',
	github     text   NOT NULL DEFAULT '',
	checked_at timestamptz,
	error      text   NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS git_github (
	project text PRIMARY KEY,
	token   text NOT NULL
);

CREATE TABLE IF NOT EXISTS git_pulls (
	repo_id bigint NOT NULL REFERENCES git_repos(id) ON DELETE CASCADE,
	number  integer NOT NULL,
	title   text   NOT NULL,
	state   text   NOT NULL,
	tests   text   NOT NULL,
	branch  text   NOT NULL,
	head    text   NOT NULL,
	PRIMARY KEY (repo_id, number)
);

CREATE TABLE IF NOT EXISTS git_pull_links (
	repo_id bigint NOT NULL,
	number  integer NOT NULL,
	task_id bigint NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
	PRIMARY KEY (repo_id, number, task_id),
	FOREIGN KEY (repo_id, number) REFERENCES git_pulls(repo_id, number) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS git_pull_links_task ON git_pull_links (task_id);
