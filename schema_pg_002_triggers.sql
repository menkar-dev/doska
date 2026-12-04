-- Миграция №2 схемы Postgres (DOSKA-125, часть «b»): триггеры SQLite, которые не стали ограничениями.
-- Карта «какой триггер куда» — шапка schema_pg.sql. Поведение то же, что у SQLite после миграции v25
-- (schema.go); сообщения об отказе те же. Идемпотентна (CREATE OR REPLACE, DROP TRIGGER IF EXISTS).
--
-- Что здесь и почему именно в базе, а не в коде: «кто следит и кого будить», «журнал не переписывают»,
-- «осиротевший файл вложения» — инварианты, которые не должен обойти ни один путь записи (в том числе
-- ручной SQL владельца), как и в SQLite. Счётчик flow_rev — тоже триггерами: write() сравнивает его до и
-- после, и код записи не обязан помнить, какие его операции задевают срез cumulative flow.

-- ---------- счётчик правок flow_rev ----------

-- Построчно, как в SQLite: оператор без строк (DELETE ... WHERE без совпадений) счётчик не двигает и
-- лишнего среза cumulative flow в write() не вызывает.

CREATE OR REPLACE FUNCTION flow_rev_bump() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	UPDATE flow_rev SET n = n + 1;
	RETURN NULL;
END
$$;

DROP TRIGGER IF EXISTS flow_rev_task_ins ON tasks;
CREATE TRIGGER flow_rev_task_ins AFTER INSERT ON tasks FOR EACH ROW EXECUTE FUNCTION flow_rev_bump();
DROP TRIGGER IF EXISTS flow_rev_task_del ON tasks;
CREATE TRIGGER flow_rev_task_del AFTER DELETE ON tasks FOR EACH ROW EXECUTE FUNCTION flow_rev_bump();
-- Только когда статус, проект или оценка правда другие.
DROP TRIGGER IF EXISTS flow_rev_task_upd ON tasks;
CREATE TRIGGER flow_rev_task_upd AFTER UPDATE OF status, project, points ON tasks FOR EACH ROW
	WHEN (NEW.status IS DISTINCT FROM OLD.status OR NEW.project IS DISTINCT FROM OLD.project OR NEW.points IS DISTINCT FROM OLD.points)
	EXECUTE FUNCTION flow_rev_bump();
DROP TRIGGER IF EXISTS flow_rev_st_ins ON workflow_statuses;
CREATE TRIGGER flow_rev_st_ins AFTER INSERT ON workflow_statuses FOR EACH ROW EXECUTE FUNCTION flow_rev_bump();
DROP TRIGGER IF EXISTS flow_rev_st_del ON workflow_statuses;
CREATE TRIGGER flow_rev_st_del AFTER DELETE ON workflow_statuses FOR EACH ROW EXECUTE FUNCTION flow_rev_bump();
DROP TRIGGER IF EXISTS flow_rev_st_upd ON workflow_statuses;
CREATE TRIGGER flow_rev_st_upd AFTER UPDATE OF category, queue ON workflow_statuses FOR EACH ROW
	WHEN (NEW.category IS DISTINCT FROM OLD.category OR NEW.queue IS DISTINCT FROM OLD.queue)
	EXECUTE FUNCTION flow_rev_bump();
DROP TRIGGER IF EXISTS flow_rev_proj_upd ON projects;
CREATE TRIGGER flow_rev_proj_upd AFTER UPDATE OF workflow_id ON projects FOR EACH ROW EXECUTE FUNCTION flow_rev_bump();
DROP TRIGGER IF EXISTS flow_rev_proj_del ON projects;
CREATE TRIGGER flow_rev_proj_del AFTER DELETE ON projects FOR EACH ROW EXECUTE FUNCTION flow_rev_bump();

-- ---------- наблюдатели и уведомления ----------

-- Исполнитель становится наблюдателем.
CREATE OR REPLACE FUNCTION watch_assignee() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	INSERT INTO watchers(task_id, who, since) VALUES (NEW.id, NEW.assignee, now()) ON CONFLICT DO NOTHING;
	RETURN NULL;
END
$$;
DROP TRIGGER IF EXISTS watch_assignee_ins ON tasks;
CREATE TRIGGER watch_assignee_ins AFTER INSERT ON tasks FOR EACH ROW WHEN (NEW.assignee <> '')
	EXECUTE FUNCTION watch_assignee();
DROP TRIGGER IF EXISTS watch_assignee_upd ON tasks;
CREATE TRIGGER watch_assignee_upd AFTER UPDATE OF assignee ON tasks FOR EACH ROW
	WHEN (NEW.assignee <> '' AND NEW.assignee IS DISTINCT FROM OLD.assignee)
	EXECUTE FUNCTION watch_assignee();

-- Запись журнала будит наблюдателей (кроме автора); автор первой записи (создатель) и каждый
-- комментатор начинают следить сами; служебные имена — нет.
CREATE OR REPLACE FUNCTION notify_watchers() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	INSERT INTO notifications(who, task_id, entry_id, kind, at)
		SELECT w.who, NEW.task_id, NEW.id, 'watch', NEW.at FROM watchers w
		WHERE w.task_id = NEW.task_id AND w.who <> NEW.author
		ON CONFLICT DO NOTHING;
	IF NEW.author NOT IN ('api', 'неизвестно')
	   AND (NEW.kind = 'comment' OR NOT EXISTS (SELECT 1 FROM entries WHERE task_id = NEW.task_id AND id < NEW.id)) THEN
		INSERT INTO watchers(task_id, who, since) VALUES (NEW.task_id, NEW.author, NEW.at) ON CONFLICT DO NOTHING;
	END IF;
	RETURN NULL;
END
$$;
DROP TRIGGER IF EXISTS notify_watchers ON entries;
CREATE TRIGGER notify_watchers AFTER INSERT ON entries FOR EACH ROW EXECUTE FUNCTION notify_watchers();

-- ---------- вложения ----------

-- Удалённое вложение: файл по хэшу — кандидат на сборку мусора (см. attachments.go).
CREATE OR REPLACE FUNCTION attachments_orphan() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	INSERT INTO attachment_orphans(sha256, since) VALUES (OLD.sha256, now())
		ON CONFLICT (sha256) DO UPDATE SET since = EXCLUDED.since;
	RETURN NULL;
END
$$;
DROP TRIGGER IF EXISTS attachments_orphan ON attachments;
CREATE TRIGGER attachments_orphan AFTER DELETE ON attachments FOR EACH ROW EXECUTE FUNCTION attachments_orphan();

-- ---------- журнал не переписывают ----------

CREATE OR REPLACE FUNCTION entries_events_frozen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	RAISE EXCEPTION 'события журнала, автор, задача и время записи не меняются' USING ERRCODE = '23000';
END
$$;
DROP TRIGGER IF EXISTS entries_events_frozen ON entries;
CREATE TRIGGER entries_events_frozen BEFORE UPDATE OF text, kind, author, task_id, at ON entries FOR EACH ROW
	WHEN (OLD.kind = 'event' OR NEW.kind <> OLD.kind OR NEW.author <> OLD.author OR NEW.task_id <> OLD.task_id
		OR NEW.at <> OLD.at)
	EXECUTE FUNCTION entries_events_frozen();

-- История комментария неизменна — кроме одного пути: владелец стирает прежние тексты навсегда
-- (text -> '', отметка purged_*; остальное как было).
CREATE OR REPLACE FUNCTION entry_revisions_frozen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	RAISE EXCEPTION 'история комментария не меняется — стереть её навсегда может только владелец' USING ERRCODE = '23000';
END
$$;
DROP TRIGGER IF EXISTS entry_revisions_frozen ON entry_revisions;
CREATE TRIGGER entry_revisions_frozen BEFORE UPDATE ON entry_revisions FOR EACH ROW
	WHEN (NOT (OLD.purged_at IS NULL AND NEW.purged_at IS NOT NULL AND NEW.purged_by IS NOT NULL AND NEW.purged_by <> ''
		AND NEW.text = '' AND NEW.id = OLD.id AND NEW.entry_id = OLD.entry_id AND NEW.author = OLD.author
		AND NEW.at = OLD.at AND NEW.action = OLD.action))
	EXECUTE FUNCTION entry_revisions_frozen();

-- Строку истории удаляют только вместе с записью (каскад); в WHEN подзапрос нельзя — условие в теле.
CREATE OR REPLACE FUNCTION entry_revisions_kept() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	IF EXISTS (SELECT 1 FROM entries WHERE id = OLD.entry_id) THEN
		RAISE EXCEPTION 'история комментария не удаляется — только вместе с задачей' USING ERRCODE = '23000';
	END IF;
	RETURN OLD;
END
$$;
DROP TRIGGER IF EXISTS entry_revisions_kept ON entry_revisions;
CREATE TRIGGER entry_revisions_kept BEFORE DELETE ON entry_revisions FOR EACH ROW EXECUTE FUNCTION entry_revisions_kept();

-- ---------- функции для запросов ----------

-- ulower — lower() с Юникодом под этим именем (в SQLite его регистрирует код, jql.go): JQL и поиск
-- пишутся одним текстом. lower() в Postgres Юникод понижает по локали базы (en_US.utf8 и подобные).
CREATE OR REPLACE FUNCTION ulower(text) RETURNS text LANGUAGE sql IMMUTABLE PARALLEL SAFE STRICT
	AS 'SELECT lower($1)';
