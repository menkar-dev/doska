-- A project has a mode. A simple project works by a private workflow (workflows.project_key) and remembers
-- the workflow the full mode returns to; simple_parked holds the cards that left a simple column on the way to full.
ALTER TABLE projects ADD COLUMN IF NOT EXISTS mode text NOT NULL DEFAULT 'full' CHECK (mode IN ('simple', 'full'));
ALTER TABLE projects ADD COLUMN IF NOT EXISTS full_workflow_id bigint REFERENCES workflows(id);
ALTER TABLE workflows ADD COLUMN IF NOT EXISTS project_key text REFERENCES projects(key) ON DELETE CASCADE;
CREATE UNIQUE INDEX IF NOT EXISTS workflows_project_key ON workflows (project_key) WHERE project_key IS NOT NULL;
CREATE TABLE IF NOT EXISTS simple_parked (
	task_id    bigint PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
	column_key text   NOT NULL,
	moved_to   text   NOT NULL
);
