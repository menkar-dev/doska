-- Миграция №10 схемы Postgres (DOSKA-246, SQLite №32): текстовый tasks.status и триггеры, выводившие из него
-- status_id, уходят; status_id NOT NULL. Статус пишет слой статусов приложения, целостность «статус из процесса
-- проекта» — его проверка, внешний ключ status_id → workflow_statuses(id) стережёт существование.
-- Идемпотентна. Задача без статуса из процесса проекта не теряется и не чинится молча: миграция отказывает,
-- откатывается вся транзакция, база остаётся прежней.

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

-- Триггер движения потока читал status: пересоздаётся на status_id до удаления колонки.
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
