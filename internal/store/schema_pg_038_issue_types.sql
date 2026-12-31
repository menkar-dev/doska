-- Input aliases of issue types move to their rows; a project may narrow the types it uses. Idempotent.

ALTER TABLE issue_types ADD COLUMN IF NOT EXISTS aliases text NOT NULL DEFAULT '[]' CHECK (aliases::jsonb IS NOT NULL);
UPDATE issue_types SET aliases = v.aliases FROM (VALUES
	('task', '["задача","issue"]'),
	('bug', '["баг","ошибка","defect"]'),
	('story', '["история","user story","userstory"]'),
	('epic', '["эпик"]'),
	('subtask', '["подзадача","sub-task","sub_task"]')
) AS v(key, aliases) WHERE issue_types.key = v.key AND issue_types.aliases = '[]';

-- No rows for a project means every type.
CREATE TABLE IF NOT EXISTS project_issue_types (
	project    text    NOT NULL REFERENCES projects(key) ON UPDATE CASCADE ON DELETE CASCADE,
	type       text    NOT NULL REFERENCES issue_types(key),
	is_default boolean NOT NULL DEFAULT false,
	PRIMARY KEY (project, type)
);
CREATE UNIQUE INDEX IF NOT EXISTS project_issue_types_default ON project_issue_types(project) WHERE is_default;
