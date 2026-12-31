-- The next sprint not planned yet is a row of its own instead of tasks.next_sprint. Idempotent.
-- sprints is a view without that row: a new column of sprint_rows needs the view recreated.

DO $$
BEGIN
	IF to_regclass('sprint_rows') IS NULL THEN
		ALTER TABLE sprints RENAME TO sprint_rows;
	END IF;
END $$;

-- when the draft became a sprint
ALTER TABLE sprint_rows ADD COLUMN IF NOT EXISTS filled_at timestamptz;
ALTER TABLE sprint_rows DROP CONSTRAINT IF EXISTS sprints_state_check;
ALTER TABLE sprint_rows ADD CONSTRAINT sprints_state_check CHECK (state IN ('draft', 'planned', 'active', 'closed'));
ALTER TABLE sprint_rows DROP CONSTRAINT IF EXISTS sprints_name_check;
ALTER TABLE sprint_rows ADD CONSTRAINT sprints_name_check CHECK (CASE WHEN state = 'draft'
	THEN name = '' AND start_date IS NULL AND end_date IS NULL ELSE char_length(btrim(name)) BETWEEN 1 AND 60 END);
CREATE UNIQUE INDEX IF NOT EXISTS sprints_one_draft ON sprint_rows (state) WHERE state = 'draft';

CREATE OR REPLACE VIEW sprints AS SELECT * FROM sprint_rows WHERE state <> 'draft'
	WITH CASCADED CHECK OPTION;
-- default privileges cover only what the role of the first migration creates
GRANT SELECT, INSERT, UPDATE, DELETE ON sprints TO taskboard_app;

-- the old view follows the renamed table, draft included
CREATE OR REPLACE VIEW sprint_members AS
	SELECT t.sprint AS sprint_id, t.id AS task_id, t.points AS points, st.category AS category
	FROM tasks t JOIN task_state st ON st.task_id = t.id JOIN sprints s ON s.id = t.sprint
	WHERE s.state <> 'closed'
	UNION ALL
	SELECT sprint_id, task_id, points, category FROM sprint_tasks;

DO $$
BEGIN
	IF EXISTS (SELECT 1 FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'tasks' AND column_name = 'next_sprint') THEN
		IF EXISTS (SELECT 1 FROM tasks WHERE next_sprint <> 0 AND sprint IS NULL) THEN
			INSERT INTO sprint_rows (name, state, created_at) VALUES ('', 'draft', now()) ON CONFLICT DO NOTHING;
			UPDATE tasks SET sprint = (SELECT id FROM sprint_rows WHERE state = 'draft')
				WHERE next_sprint <> 0 AND sprint IS NULL;
		END IF;
		ALTER TABLE tasks DROP COLUMN next_sprint;
	END IF;
END $$;
