-- Drops the text tasks.status, status_id becomes NOT NULL. Idempotent. An issue with a status outside its
-- project's workflow makes the migration fail and roll back.

DO $$
DECLARE
	ids text;
BEGIN
	IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'tasks' AND column_name = 'status') THEN
		SELECT string_agg(id::text, ', ' ORDER BY id) INTO ids FROM (SELECT t.id FROM tasks t
			WHERE t.status_id IS NULL OR NOT EXISTS (SELECT 1 FROM projects p JOIN workflow_statuses ws
				ON ws.workflow_id = p.workflow_id AND ws.id = t.status_id WHERE p.key = t.project) ORDER BY t.id LIMIT 20) x;
		IF ids IS NOT NULL THEN
			RAISE EXCEPTION 'миграция №10 отказана: есть задачи без статуса из процесса их проекта (первые id: %) — исправьте их вручную и повторите; база не тронута', ids;
		END IF;
	END IF;
END
$$;

DROP TRIGGER IF EXISTS tasks_status_id_sync ON tasks;
DROP FUNCTION IF EXISTS tasks_status_id_sync();
DROP TRIGGER IF EXISTS projects_status_ids ON projects;
DROP FUNCTION IF EXISTS projects_status_ids();

-- The flow trigger reads status, so it moves to status_id before the column goes.
DO $$
BEGIN
	IF EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'flow_rev_task_upd' AND tgrelid = 'tasks'::regclass) THEN
		DROP TRIGGER flow_rev_task_upd ON tasks;
		CREATE TRIGGER flow_rev_task_upd AFTER UPDATE OF status_id, project, points ON tasks FOR EACH ROW
			WHEN (NEW.status_id IS DISTINCT FROM OLD.status_id OR NEW.project IS DISTINCT FROM OLD.project OR NEW.points IS DISTINCT FROM OLD.points)
			EXECUTE FUNCTION flow_rev_bump();
	END IF;
END
$$;

ALTER TABLE tasks ALTER COLUMN status_id SET NOT NULL;
DROP INDEX IF EXISTS tasks_status;
ALTER TABLE tasks DROP COLUMN IF EXISTS status;
