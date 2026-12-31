-- Input aliases of issue types move to their rows, a type can be archived, and every project gets its own set of
-- types. Idempotent; the whole file is one transaction.

-- The same lock as beginWrite, and a long reader must not hold everybody up: see 037.
SELECT pg_advisory_xact_lock(727502);
SET LOCAL lock_timeout = '30s';

ALTER TABLE issue_types ADD COLUMN IF NOT EXISTS aliases text NOT NULL DEFAULT '[]' CHECK (aliases::jsonb IS NOT NULL);
ALTER TABLE issue_types ADD COLUMN IF NOT EXISTS archived boolean NOT NULL DEFAULT false;
UPDATE issue_types SET aliases = v.aliases FROM (VALUES
	('task', '["задача","issue"]'),
	('bug', '["баг","ошибка","defect"]'),
	('story', '["история","user story","userstory"]'),
	('epic', '["эпик"]'),
	('subtask', '["подзадача","sub-task","sub_task"]')
) AS v(key, aliases) WHERE issue_types.key = v.key AND issue_types.aliases = '[]';

CREATE TABLE IF NOT EXISTS project_issue_types (
	project    text    NOT NULL REFERENCES projects(key) ON UPDATE CASCADE ON DELETE CASCADE,
	type       text    NOT NULL REFERENCES issue_types(key),
	is_default boolean NOT NULL DEFAULT false,
	PRIMARY KEY (project, type)
);
CREATE UNIQUE INDEX IF NOT EXISTS project_issue_types_default ON project_issue_types(project) WHERE is_default;

-- Only a project that has no set yet: a second run brings back nothing an administrator removed.
INSERT INTO project_issue_types (project, type, is_default)
SELECT p.key, t.key, t.key = 'task' FROM projects p
	JOIN issue_types t ON t.key IN ('task', 'bug', 'story', 'epic', 'subtask')
	WHERE NOT EXISTS (SELECT 1 FROM project_issue_types s WHERE s.project = p.key);
