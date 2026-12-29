-- Git servers behind one interface: a repository is a path on a server, the token is one per server for the board.
DO $$
BEGIN
	IF EXISTS (SELECT 1 FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'git_remotes' AND column_name = 'github') THEN
		ALTER TABLE git_remotes RENAME COLUMN github TO path;
	END IF;
	-- The former tokens of projects work until the common one reads all their repositories.
	IF to_regclass('git_project_tokens') IS NULL THEN
		ALTER TABLE git_github RENAME TO git_project_tokens;
		ALTER TABLE git_project_tokens ADD COLUMN server text NOT NULL DEFAULT 'github';
		ALTER TABLE git_project_tokens DROP CONSTRAINT git_github_pkey;
		ALTER TABLE git_project_tokens ADD PRIMARY KEY (project, server);
	ELSE
		-- created anew by a repeated run of the migration before this one
		DROP TABLE IF EXISTS git_github;
	END IF;
END $$;
ALTER TABLE git_remotes ADD COLUMN IF NOT EXISTS server text NOT NULL DEFAULT 'github';
ALTER TABLE git_remotes ADD COLUMN IF NOT EXISTS missing text NOT NULL DEFAULT '';
UPDATE git_remotes SET error = '' WHERE error = 'access';

-- A repository added by its path has no token for the hook.
ALTER TABLE git_repos ALTER COLUMN prefix DROP NOT NULL;
ALTER TABLE git_repos ALTER COLUMN hash DROP NOT NULL;

CREATE TABLE IF NOT EXISTS git_server_tokens (
	server  text PRIMARY KEY,
	token   text NOT NULL,
	state   text NOT NULL DEFAULT '',
	expires timestamptz
);

-- true: told by the server, so the next reading may take it away
ALTER TABLE git_branches ADD COLUMN IF NOT EXISTS from_server boolean NOT NULL DEFAULT false;
ALTER TABLE git_branches ADD COLUMN IF NOT EXISTS commits_total integer NOT NULL DEFAULT 0;
ALTER TABLE git_commits ADD COLUMN IF NOT EXISTS from_server boolean NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS git_heads (
	repo_id bigint NOT NULL REFERENCES git_repos(id) ON DELETE CASCADE,
	branch  text   NOT NULL,
	head    text   NOT NULL,
	PRIMARY KEY (repo_id, branch)
);
