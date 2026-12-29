-- Git servers behind one interface: a repository is a path on a server, the token is one per server for the board.
ALTER TABLE git_remotes RENAME COLUMN github TO path;
ALTER TABLE git_remotes ADD COLUMN server text NOT NULL DEFAULT 'github';
ALTER TABLE git_remotes ADD COLUMN missing text NOT NULL DEFAULT '';
UPDATE git_remotes SET error = '' WHERE error = 'access';

-- A repository added by its path has no token for the hook.
ALTER TABLE git_repos ALTER COLUMN prefix DROP NOT NULL;
ALTER TABLE git_repos ALTER COLUMN hash DROP NOT NULL;

-- The former tokens of projects work until the common one reads all their repositories.
ALTER TABLE git_github RENAME TO git_project_tokens;
ALTER TABLE git_project_tokens ADD COLUMN server text NOT NULL DEFAULT 'github';
ALTER TABLE git_project_tokens DROP CONSTRAINT git_github_pkey;
ALTER TABLE git_project_tokens ADD PRIMARY KEY (project, server);

CREATE TABLE IF NOT EXISTS git_server_tokens (
	server  text PRIMARY KEY,
	token   text NOT NULL,
	state   text NOT NULL DEFAULT '',
	expires timestamptz
);

-- true: told by the server, so the next reading may take it away
ALTER TABLE git_branches ADD COLUMN from_server boolean NOT NULL DEFAULT false;
ALTER TABLE git_branches ADD COLUMN commits_total integer NOT NULL DEFAULT 0;
ALTER TABLE git_commits ADD COLUMN from_server boolean NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS git_heads (
	repo_id bigint NOT NULL REFERENCES git_repos(id) ON DELETE CASCADE,
	branch  text   NOT NULL,
	head    text   NOT NULL,
	PRIMARY KEY (repo_id, branch)
);
