package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

// migration — шаг схемы. fkOff — шаг пересобирает таблицы, на которые ссылаются внешние ключи:
// SQLite разрешает это только при выключенных foreign_keys (иначе DROP TABLE tasks каскадом
// снёс бы журнал и теги), вне транзакции; перед коммитом
// проверяется foreign_key_check. fn — шаг данных на Go после sql в той же транзакции.
type migration struct {
	sql   string
	fkOff bool
	fn    func(ctx context.Context, tx *sql.Tx) error
}

// migrations применяются по порядку; номер применённой лежит в user_version.
// Править уже выпущенную миграцию нельзя — только дописывать новую. Исключение — защита повторного наката,
// не меняющая результат первого.
var migrations = []migration{
	{sql: `CREATE TABLE tasks (
		id          INTEGER PRIMARY KEY,
		title       TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		status      TEXT NOT NULL DEFAULT 'todo',
		project     TEXT NOT NULL DEFAULT '',
		priority    INTEGER NOT NULL DEFAULT 2,
		assignee    TEXT NOT NULL DEFAULT '',
		refs        TEXT NOT NULL DEFAULT '',
		due         TEXT,
		points      INTEGER,
		hours       REAL,
		value       INTEGER,
		rank        TEXT NOT NULL UNIQUE,
		search      TEXT NOT NULL DEFAULT '',
		created_at  TEXT NOT NULL,
		updated_at  TEXT NOT NULL,
		done_at     TEXT
	);
	CREATE INDEX tasks_status ON tasks(status);
	CREATE TABLE task_tags (
		task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		tag     TEXT NOT NULL,
		PRIMARY KEY (task_id, tag)
	);
	CREATE TABLE task_links (
		id         INTEGER PRIMARY KEY,
		kind       TEXT NOT NULL,
		src        INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		dst        INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		created_at TEXT NOT NULL,
		UNIQUE (kind, src, dst),
		CHECK (src <> dst)
	);
	CREATE UNIQUE INDEX task_links_one_parent ON task_links(dst) WHERE kind = 'parent';
	CREATE INDEX task_links_dst ON task_links(dst, kind);
	CREATE TABLE entries (
		id      INTEGER PRIMARY KEY,
		task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		kind    TEXT NOT NULL,
		author  TEXT NOT NULL,
		text    TEXT NOT NULL,
		at      TEXT NOT NULL
	);
	CREATE INDEX entries_task ON entries(task_id, id);`},

	// №2: CHECK на то, что код и так проверяет, — чтобы запись мимо кода (руками
	// через sqlite3, будущей миграцией) не положила в базу то, что код потом не
	// прочтёт. Статус не проверяется: набор статусов — дело процесса проекта.
	{fkOff: true, sql: `CREATE TABLE tasks_new (
		id          INTEGER PRIMARY KEY,
		title       TEXT NOT NULL CHECK (length(trim(title)) BETWEEN 1 AND 200),
		description TEXT NOT NULL DEFAULT '' CHECK (length(CAST(description AS BLOB)) <= 65536),
		status      TEXT NOT NULL DEFAULT 'todo' CHECK (status <> ''),
		project     TEXT NOT NULL DEFAULT '',
		priority    INTEGER NOT NULL DEFAULT 2 CHECK (priority BETWEEN 0 AND 3),
		assignee    TEXT NOT NULL DEFAULT '',
		refs        TEXT NOT NULL DEFAULT '' CHECK (length(CAST(refs AS BLOB)) <= 65536),
		due         TEXT CHECK (due IS NULL OR date(due) IS due),
		points      INTEGER CHECK (points IS NULL OR points IN (1, 2, 3, 5, 8, 13)),
		hours       REAL CHECK (hours IS NULL OR hours > 0),
		value       INTEGER CHECK (value IS NULL OR value BETWEEN 1 AND 5),
		rank        TEXT NOT NULL UNIQUE CHECK (rank <> '' AND rank NOT GLOB '*0' AND rank NOT GLOB '*[^0-9a-z]*'),
		search      TEXT NOT NULL DEFAULT '',
		created_at  TEXT NOT NULL,
		updated_at  TEXT NOT NULL,
		done_at     TEXT
	);
	INSERT INTO tasks_new SELECT id, title, description, status, project, priority, assignee, refs, due, points,
		hours, value, rank, search, created_at, updated_at, done_at FROM tasks;
	DROP TABLE tasks;
	ALTER TABLE tasks_new RENAME TO tasks;
	CREATE INDEX tasks_status ON tasks(status);

	CREATE TABLE task_links_new (
		id         INTEGER PRIMARY KEY,
		kind       TEXT NOT NULL CHECK (kind IN ('blocks', 'parent', 'relates_to', 'duplicates')),
		src        INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		dst        INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		created_at TEXT NOT NULL,
		UNIQUE (kind, src, dst),
		CHECK (src <> dst),
		CHECK (kind <> 'relates_to' OR src < dst)
	);
	INSERT INTO task_links_new SELECT id, kind, src, dst, created_at FROM task_links;
	DROP TABLE task_links;
	ALTER TABLE task_links_new RENAME TO task_links;
	CREATE UNIQUE INDEX task_links_one_parent ON task_links(dst) WHERE kind = 'parent';
	CREATE INDEX task_links_dst ON task_links(dst, kind);

	CREATE TABLE entries_new (
		id      INTEGER PRIMARY KEY,
		task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		kind    TEXT NOT NULL CHECK (kind IN ('comment', 'event')),
		author  TEXT NOT NULL CHECK (author <> ''),
		text    TEXT NOT NULL,
		at      TEXT NOT NULL
	);
	INSERT INTO entries_new SELECT id, task_id, kind, author, text, at FROM entries;
	DROP TABLE entries;
	ALTER TABLE entries_new RENAME TO entries;
	CREATE INDEX entries_task ON entries(task_id, id);

	CREATE TABLE task_tags_new (
		task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		tag     TEXT NOT NULL CHECK (tag <> ''),
		PRIMARY KEY (task_id, tag)
	);
	INSERT INTO task_tags_new SELECT task_id, tag FROM task_tags;
	DROP TABLE task_tags;
	ALTER TABLE task_tags_new RENAME TO task_tags;`},

	// №3: проекты, процессы (workflow) и метки становятся сущностями.
	// Процесс «Стандартный» — ровно прежние семь статусов с прежними
	// подписями; все существующие проекты (и задачи без проекта) — на нём,
	// поэтому для текущих данных ничего не меняется. Проекты и метки
	// переносятся как были: ключ = прежний текст.
	{sql: `CREATE TABLE workflows (
		id         INTEGER PRIMARY KEY,
		name       TEXT NOT NULL UNIQUE CHECK (length(trim(name)) BETWEEN 1 AND 80),
		is_default INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE UNIQUE INDEX workflows_one_default ON workflows(is_default) WHERE is_default = 1;
	CREATE TABLE workflow_statuses (
		workflow_id INTEGER NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
		key         TEXT NOT NULL CHECK (length(key) BETWEEN 1 AND 40 AND key NOT GLOB '*[^a-z0-9_]*'),
		label       TEXT NOT NULL CHECK (length(trim(label)) BETWEEN 1 AND 60),
		color       TEXT NOT NULL DEFAULT '' CHECK (color = '' OR (length(color) = 7 AND color GLOB '#[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]')),
		category    TEXT NOT NULL CHECK (category IN ('backlog', 'active', 'waiting', 'done', 'cancelled')),
		wip         INTEGER CHECK (wip IS NULL OR wip > 0),
		pos         INTEGER NOT NULL,
		PRIMARY KEY (workflow_id, key)
	);
	CREATE TABLE workflow_transitions (
		workflow_id INTEGER NOT NULL,
		from_key    TEXT NOT NULL,
		to_key      TEXT NOT NULL,
		PRIMARY KEY (workflow_id, from_key, to_key),
		FOREIGN KEY (workflow_id, from_key) REFERENCES workflow_statuses(workflow_id, key) ON DELETE CASCADE,
		FOREIGN KEY (workflow_id, to_key) REFERENCES workflow_statuses(workflow_id, key) ON DELETE CASCADE,
		CHECK (from_key <> to_key)
	);
	CREATE TABLE projects (
		key         TEXT PRIMARY KEY CHECK (length(trim(key)) BETWEEN 1 AND 60),
		name        TEXT NOT NULL CHECK (length(trim(name)) BETWEEN 1 AND 80),
		color       TEXT NOT NULL DEFAULT '' CHECK (color = '' OR (length(color) = 7 AND color GLOB '#[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]')),
		workflow_id INTEGER NOT NULL REFERENCES workflows(id),
		archived_at TEXT,
		created_at  TEXT NOT NULL
	);
	CREATE TABLE labels (
		key         TEXT PRIMARY KEY CHECK (length(key) BETWEEN 1 AND 60),
		name        TEXT NOT NULL CHECK (length(trim(name)) BETWEEN 1 AND 60),
		color       TEXT NOT NULL DEFAULT '' CHECK (color = '' OR (length(color) = 7 AND color GLOB '#[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]')),
		description TEXT NOT NULL DEFAULT '' CHECK (length(description) <= 500),
		created_at  TEXT NOT NULL
	);
	-- Журнал изменений настроек: процессы, проекты, метки — кто, что, когда.
	CREATE TABLE audit (
		id      INTEGER PRIMARY KEY,
		at      TEXT NOT NULL,
		author  TEXT NOT NULL CHECK (author <> ''),
		subject TEXT NOT NULL,
		text    TEXT NOT NULL
	);

	INSERT INTO workflows (id, name, is_default, created_at, updated_at)
		VALUES (1, 'Standard', 1, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now'));
	INSERT INTO workflow_statuses (workflow_id, key, label, color, category, pos) VALUES
		(1, 'todo',           'Backlog',          '#868e96', 'backlog',   0),
		(1, 'in_progress',    'In Progress',      '#3b5bdb', 'active',    1),
		(1, 'blocked',        'Blocked',          '#c0362c', 'waiting',   2),
		(1, 'waiting_owner',  'Waiting for owner', '#b54708', 'waiting',   3),
		(1, 'waiting_device', 'Waiting for device', '#7048e8', 'waiting',   4),
		(1, 'done',           'Done',             '#2b8a3e', 'done',      5),
		(1, 'cancelled',      'Cancelled',        '#adb5bd', 'cancelled', 6);
	INSERT INTO projects (key, name, workflow_id, created_at)
		SELECT DISTINCT project, project, 1, strftime('%Y-%m-%dT%H:%M:%fZ', 'now') FROM tasks WHERE project <> '';
	INSERT INTO labels (key, name, created_at)
		SELECT DISTINCT tag, tag, strftime('%Y-%m-%dT%H:%M:%fZ', 'now') FROM task_tags;
	INSERT INTO audit (at, author, subject, text)
		VALUES (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), 'миграция', 'workflow:1',
			'Процесс «Стандартный» создан из прежних семи статусов; на нём все проекты');

	-- Метка задачи ссылается на метку: удаление метки снимает её с задач.
	CREATE TABLE task_tags_new (
		task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		tag     TEXT NOT NULL REFERENCES labels(key) ON DELETE CASCADE,
		PRIMARY KEY (task_id, tag)
	);
	INSERT INTO task_tags_new SELECT task_id, tag FROM task_tags;
	DROP TABLE task_tags;
	ALTER TABLE task_tags_new RENAME TO task_tags;
	CREATE INDEX task_tags_tag ON task_tags(tag);

	-- Проект задачи — ключ проекта или пусто. Внешний ключ потребовал бы
	-- пересобрать tasks ещё раз; триггеры держат то же правило.
	CREATE TRIGGER tasks_project_insert BEFORE INSERT ON tasks
		WHEN NEW.project <> '' AND NOT EXISTS (SELECT 1 FROM projects WHERE key = NEW.project)
		BEGIN SELECT RAISE(ABORT, 'нет такого проекта'); END;
	CREATE TRIGGER tasks_project_update BEFORE UPDATE OF project ON tasks
		WHEN NEW.project <> '' AND NOT EXISTS (SELECT 1 FROM projects WHERE key = NEW.project)
		BEGIN SELECT RAISE(ABORT, 'нет такого проекта'); END;
	CREATE TRIGGER projects_delete BEFORE DELETE ON projects
		WHEN EXISTS (SELECT 1 FROM tasks WHERE project = OLD.key)
		BEGIN SELECT RAISE(ABORT, 'в проекте есть задачи'); END;
	CREATE INDEX tasks_project ON tasks(project);

	-- task_state — статус задачи глазами её процесса: категория, подпись,
	-- цвет и место; плюс проект. Вся логика (бэклог, доска, блокеры, архив)
	-- идёт по категории, а не по ключу статуса. Задача без проекта живёт по
	-- процессу по умолчанию.
	CREATE VIEW task_state AS
	SELECT t.id AS task_id,
		w.id AS workflow_id,
		COALESCE(ws.category, 'active') AS category,
		COALESCE(ws.label, t.status) AS label,
		COALESCE(ws.color, '') AS color,
		COALESCE(ws.pos, 999) AS pos,
		COALESCE(p.name, '') AS project_name,
		COALESCE(p.color, '') AS project_color,
		p.archived_at IS NOT NULL AS project_archived
	FROM tasks t
	LEFT JOIN projects p ON p.key = t.project
	JOIN workflows w ON w.id = COALESCE(p.workflow_id, (SELECT id FROM workflows WHERE is_default = 1))
	LEFT JOIN workflow_statuses ws ON ws.workflow_id = w.id AND ws.key = t.status;`},

	// №4: сессии интерфейса — чтобы выход отзывал cookie, а не только стирал её
	// в одном браузере (session_repo.go).
	{sql: `CREATE TABLE sessions (
		id         TEXT PRIMARY KEY CHECK (length(id) = 32),
		created_at TEXT NOT NULL,
		expires_at TEXT NOT NULL
	);`},

	// №5: типы задач и ключи проекта (types.go). Тип — по правилам
	// backfillTypesAndKeys; номер задачи в проекте — по возрастанию id;
	// префикс — из ключа проекта. task_keys — прежние ключи задач (после
	// переноса в другой проект или смены префикса), чтобы ссылки не умирали.
	{sql: `ALTER TABLE tasks ADD COLUMN type TEXT NOT NULL DEFAULT 'task'
		CHECK (type IN ('task', 'bug', 'story', 'epic', 'subtask'));
	ALTER TABLE tasks ADD COLUMN seq INTEGER CHECK (seq IS NULL OR seq > 0);
	CREATE UNIQUE INDEX tasks_project_seq ON tasks(project, seq) WHERE seq IS NOT NULL;
	CREATE INDEX tasks_type ON tasks(type);
	ALTER TABLE projects ADD COLUMN prefix TEXT
		CHECK (prefix IS NULL OR (length(prefix) BETWEEN 2 AND 10 AND prefix GLOB '[A-Z]*' AND prefix NOT GLOB '*[^A-Z0-9]*'));
	ALTER TABLE projects ADD COLUMN next_seq INTEGER NOT NULL DEFAULT 1 CHECK (next_seq > 0);
	CREATE UNIQUE INDEX projects_prefix ON projects(prefix);
	CREATE TABLE task_keys (
		key     TEXT PRIMARY KEY,
		task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE
	);
	CREATE INDEX task_keys_task ON task_keys(task_id);

	DROP VIEW task_state;
	CREATE VIEW task_state AS
	SELECT t.id AS task_id,
		w.id AS workflow_id,
		COALESCE(ws.category, 'active') AS category,
		COALESCE(ws.label, t.status) AS label,
		COALESCE(ws.color, '') AS color,
		COALESCE(ws.pos, 999) AS pos,
		COALESCE(p.name, '') AS project_name,
		COALESCE(p.color, '') AS project_color,
		p.archived_at IS NOT NULL AS project_archived,
		COALESCE(p.prefix, '') AS project_prefix
	FROM tasks t
	LEFT JOIN projects p ON p.key = t.project
	JOIN workflows w ON w.id = COALESCE(p.workflow_id, (SELECT id FROM workflows WHERE is_default = 1))
	LEFT JOIN workflow_statuses ws ON ws.workflow_id = w.id AND ws.key = t.status;`,
		fn: backfillTypesAndKeys},

	// №6: релизы — версии проекта (versions.go). У задачи не больше одной
	// версии и только своего проекта: триггеры держат это и мимо кода.
	{sql: `CREATE TABLE versions (
		id           INTEGER PRIMARY KEY,
		project      TEXT NOT NULL REFERENCES projects(key) ON DELETE CASCADE,
		name         TEXT NOT NULL CHECK (length(trim(name)) BETWEEN 1 AND 60),
		description  TEXT NOT NULL DEFAULT '' CHECK (length(CAST(description AS BLOB)) <= 2000),
		start_date   TEXT CHECK (start_date IS NULL OR date(start_date) IS start_date),
		release_date TEXT CHECK (release_date IS NULL OR date(release_date) IS release_date),
		status       TEXT NOT NULL DEFAULT 'unreleased' CHECK (status IN ('unreleased', 'released')),
		released_at  TEXT,
		created_at   TEXT NOT NULL,
		UNIQUE (project, name)
	);
	ALTER TABLE tasks ADD COLUMN fix_version INTEGER REFERENCES versions(id) ON DELETE SET NULL;
	CREATE INDEX tasks_fix_version ON tasks(fix_version);
	CREATE TRIGGER tasks_version_insert BEFORE INSERT ON tasks
		WHEN NEW.fix_version IS NOT NULL AND NOT EXISTS (SELECT 1 FROM versions WHERE id = NEW.fix_version AND project = NEW.project)
		BEGIN SELECT RAISE(ABORT, 'версия задачи — из другого проекта'); END;
	CREATE TRIGGER tasks_version_update BEFORE UPDATE OF fix_version, project ON tasks
		WHEN NEW.fix_version IS NOT NULL AND NOT EXISTS (SELECT 1 FROM versions WHERE id = NEW.fix_version AND project = NEW.project)
		BEGIN SELECT RAISE(ABORT, 'версия задачи — из другого проекта'); END;`},

	// №7: спринты (sprints.go). Идущий спринт в проекте один; задача — в
	// спринте своего проекта (триггер). sprint_burndown — объём и остаток SP
	// активного спринта по дням, пишется после каждой записи.
	{sql: `CREATE TABLE sprints (
		id           INTEGER PRIMARY KEY,
		project      TEXT NOT NULL REFERENCES projects(key) ON DELETE CASCADE,
		name         TEXT NOT NULL CHECK (length(trim(name)) BETWEEN 1 AND 60),
		goal         TEXT NOT NULL DEFAULT '' CHECK (length(CAST(goal AS BLOB)) <= 2000),
		state        TEXT NOT NULL DEFAULT 'planned' CHECK (state IN ('planned', 'active', 'closed')),
		start_date   TEXT CHECK (start_date IS NULL OR date(start_date) IS start_date),
		end_date     TEXT CHECK (end_date IS NULL OR date(end_date) IS end_date),
		capacity     INTEGER CHECK (capacity IS NULL OR capacity > 0),
		committed    INTEGER CHECK (committed IS NULL OR committed >= 0),
		started_at   TEXT,
		completed_at TEXT,
		created_at   TEXT NOT NULL,
		UNIQUE (project, name)
	);
	CREATE UNIQUE INDEX sprints_one_active ON sprints(project) WHERE state = 'active';
	ALTER TABLE tasks ADD COLUMN sprint INTEGER REFERENCES sprints(id) ON DELETE SET NULL;
	CREATE INDEX tasks_sprint ON tasks(sprint);
	CREATE TRIGGER tasks_sprint_insert BEFORE INSERT ON tasks
		WHEN NEW.sprint IS NOT NULL AND NOT EXISTS (SELECT 1 FROM sprints WHERE id = NEW.sprint AND project = NEW.project)
		BEGIN SELECT RAISE(ABORT, 'спринт задачи — из другого проекта'); END;
	CREATE TRIGGER tasks_sprint_update BEFORE UPDATE OF sprint, project ON tasks
		WHEN NEW.sprint IS NOT NULL AND NOT EXISTS (SELECT 1 FROM sprints WHERE id = NEW.sprint AND project = NEW.project)
		BEGIN SELECT RAISE(ABORT, 'спринт задачи — из другого проекта'); END;
	CREATE TABLE sprint_burndown (
		sprint_id INTEGER NOT NULL REFERENCES sprints(id) ON DELETE CASCADE,
		day       TEXT NOT NULL CHECK (date(day) IS day),
		scope     INTEGER NOT NULL,
		remaining INTEGER NOT NULL,
		PRIMARY KEY (sprint_id, day)
	);`},

	// №8: учёт времени (worklog.go). Оценка в часах уже есть (tasks.hours);
	// остаток — явный, если задан; журнал работ — минутами по дням.
	{sql: `ALTER TABLE tasks ADD COLUMN remaining REAL CHECK (remaining IS NULL OR remaining >= 0);
	CREATE TABLE worklogs (
		id         INTEGER PRIMARY KEY,
		task_id    INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		author     TEXT NOT NULL CHECK (author <> ''),
		minutes    INTEGER NOT NULL CHECK (minutes BETWEEN 1 AND 1440),
		day        TEXT NOT NULL CHECK (date(day) IS day),
		comment    TEXT NOT NULL DEFAULT '' CHECK (length(CAST(comment AS BLOB)) <= 4000),
		created_at TEXT NOT NULL
	);
	CREATE INDEX worklogs_task ON worklogs(task_id, day);`},

	// №9: остаток — целыми минутами, и запись журнала помнит, на сколько
	// уменьшила остаток: удаление возвращает ровно это, без дрейфа округлений.
	// Прежние значения в часах округляются до минут; прежним записям дельта —
	// их минуты (так они и возвращались до сих пор).
	{sql: `ALTER TABLE tasks ADD COLUMN remaining_min INTEGER
		CHECK (remaining_min IS NULL OR remaining_min BETWEEN 0 AND 600000);
	UPDATE tasks SET remaining_min = MIN(600000, CAST(round(remaining * 60) AS INTEGER)) WHERE remaining IS NOT NULL;
	ALTER TABLE tasks DROP COLUMN remaining;
	ALTER TABLE worklogs ADD COLUMN delta_min INTEGER;
	UPDATE worklogs SET delta_min = minutes;`},

	// №10: закрытый спринт — история. Его состав замораживается при завершении
	// (sprint_tasks: задача, SP и категория на тот момент), и отчёт закрытого
	// спринта читает его отсюда, а не из tasks.sprint: переоткрытая задача
	// уходит из спринта в планирование, а отчёт не меняется. task_id без
	// внешнего ключа намеренно — удаление задачи историю не переписывает.
	// Уже закрытые спринты замораживаются как есть; незакрытые задачи в них
	// (переоткрытые до этой миграции) вынимаются в бэклог.
	{sql: `CREATE TABLE sprint_tasks (
		sprint_id INTEGER NOT NULL REFERENCES sprints(id) ON DELETE CASCADE,
		task_id   INTEGER NOT NULL,
		points    INTEGER,
		category  TEXT NOT NULL,
		PRIMARY KEY (sprint_id, task_id)
	);
	INSERT INTO sprint_tasks(sprint_id, task_id, points, category)
		SELECT t.sprint, t.id, t.points, st.category
		FROM tasks t JOIN task_state st ON st.task_id = t.id JOIN sprints s ON s.id = t.sprint
		WHERE s.state = 'closed';
	UPDATE tasks SET sprint = NULL
		WHERE sprint IN (SELECT id FROM sprints WHERE state = 'closed')
		AND id IN (SELECT task_id FROM task_state WHERE category NOT IN ('done', 'cancelled'));
	CREATE VIEW sprint_members AS
		SELECT t.sprint AS sprint_id, t.id AS task_id, t.points AS points, st.category AS category
		FROM tasks t JOIN task_state st ON st.task_id = t.id JOIN sprints s ON s.id = t.sprint
		WHERE s.state <> 'closed'
		UNION ALL
		SELECT sprint_id, task_id, points, category FROM sprint_tasks;`},

	// №11: оценки в часах больше потолка (10000 ч) или бесконечные, оставшиеся
	// с до-потолочных версий, снимаются с записью в журнал; задачам, которые
	// миграция №10 вынула из закрытых спринтов, дописываются события.
	{fn: fixHoursAndDetachEvents},

	// №12: сохранённые фильтры (filters.go) — именованные запросы JQL.
	{sql: `CREATE TABLE saved_filters (
		id         INTEGER PRIMARY KEY,
		name       TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 320),
		name_key   TEXT NOT NULL UNIQUE, -- имя в нижнем регистре (Юникод, из Go)
		jql        TEXT NOT NULL CHECK (length(jql) BETWEEN 1 AND 2000),
		author     TEXT NOT NULL CHECK (author <> ''),
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);`},

	// №13: срезы для cumulative flow (reports.go) — по проекту и категории
	// на каждый день; пишутся в Write() той же транзакцией. Прошлое
	// восстанавливается приблизительно по датам создания и закрытия (approx).
	{sql: `CREATE TABLE flow_daily (
		project  TEXT NOT NULL,
		day      TEXT NOT NULL,
		category TEXT NOT NULL,
		tasks    INTEGER NOT NULL,
		points   INTEGER NOT NULL,
		approx   INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (project, day, category)
	) WITHOUT ROWID;`, fn: backfillFlow},

	// №14: правки по проверке Э2.
	// - waits_owner: «ждёт владельца» — флаг статуса, а не ключ waiting_owner;
	//   в «Стандартном» (и копиях) он ставится статусу waiting_owner.
	// - flow_rev: счётчик правок, от которых зависит cumulative flow (задачи,
	//   статусы процессов, процесс проекта); Write() пересчитывает срез, только
	//   если он сдвинулся.
	// - срезы удалённых проектов, оставшиеся до этой правки, — долой.
	{sql: `ALTER TABLE workflow_statuses ADD COLUMN waits_owner INTEGER NOT NULL DEFAULT 0 CHECK (waits_owner IN (0, 1));
	UPDATE workflow_statuses SET waits_owner = 1 WHERE key = 'waiting_owner' AND category = 'waiting';
	DELETE FROM flow_daily WHERE project NOT IN (SELECT key FROM projects);
	CREATE TABLE flow_rev (id INTEGER PRIMARY KEY CHECK (id = 1), n INTEGER NOT NULL);
	INSERT INTO flow_rev VALUES (1, 0);
	CREATE TRIGGER flow_rev_task_ins AFTER INSERT ON tasks BEGIN UPDATE flow_rev SET n = n + 1; END;
	CREATE TRIGGER flow_rev_task_del AFTER DELETE ON tasks BEGIN UPDATE flow_rev SET n = n + 1; END;
	CREATE TRIGGER flow_rev_task_upd AFTER UPDATE OF status, project, points ON tasks BEGIN UPDATE flow_rev SET n = n + 1; END;
	CREATE TRIGGER flow_rev_st_ins AFTER INSERT ON workflow_statuses BEGIN UPDATE flow_rev SET n = n + 1; END;
	CREATE TRIGGER flow_rev_st_del AFTER DELETE ON workflow_statuses BEGIN UPDATE flow_rev SET n = n + 1; END;
	CREATE TRIGGER flow_rev_st_upd AFTER UPDATE OF category ON workflow_statuses BEGIN UPDATE flow_rev SET n = n + 1; END;
	CREATE TRIGGER flow_rev_proj_upd AFTER UPDATE OF workflow_id ON projects BEGIN UPDATE flow_rev SET n = n + 1; END;
	CREATE TRIGGER flow_rev_proj_del AFTER DELETE ON projects BEGIN UPDATE flow_rev SET n = n + 1; END;`},

	// №15: вложения (attachments.go) — содержимое в каталоге по SHA-256, здесь описание.
	{sql: `CREATE TABLE attachments (
		id         INTEGER PRIMARY KEY,
		task_id    INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		name       TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
		mime       TEXT NOT NULL,
		size       INTEGER NOT NULL CHECK (size > 0),
		sha256     TEXT NOT NULL CHECK (length(sha256) = 64),
		author     TEXT NOT NULL CHECK (author <> ''),
		created_at TEXT NOT NULL
	);
	CREATE INDEX attachments_task ON attachments(task_id, id);
	CREATE INDEX attachments_sha ON attachments(sha256);
	-- Файл удалённого вложения живёт ещё срок хранения резервных копий:
	-- восстановленная из копии база должна найти свои файлы.
	CREATE TABLE attachment_orphans (
		sha256 TEXT PRIMARY KEY,
		since  TEXT NOT NULL
	) WITHOUT ROWID;
	CREATE TRIGGER attachments_orphan AFTER DELETE ON attachments BEGIN
		INSERT OR REPLACE INTO attachment_orphans(sha256, since) VALUES (OLD.sha256, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'));
	END;`},

	// №16: наблюдатели и уведомления (notify.go). Кто следит и кого будить —
	// решают триггеры, чтобы ни один путь записи не прошёл мимо.
	{sql: `CREATE TABLE watchers (
		task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		who     TEXT NOT NULL CHECK (who <> ''),
		since   TEXT NOT NULL,
		PRIMARY KEY (task_id, who)
	) WITHOUT ROWID;
	CREATE INDEX watchers_who ON watchers(who);
	CREATE TABLE notifications (
		id       INTEGER PRIMARY KEY,
		who      TEXT NOT NULL CHECK (who <> ''),
		task_id  INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
		kind     TEXT NOT NULL CHECK (kind IN ('watch', 'mention')),
		at       TEXT NOT NULL,
		read_at  TEXT,
		UNIQUE (who, entry_id)
	);
	CREATE INDEX notifications_inbox ON notifications(who, read_at, id);
	CREATE INDEX notifications_entry ON notifications(entry_id);
	CREATE INDEX notifications_task ON notifications(task_id);
	-- Уже существующие задачи: следят автор (первая запись журнала),
	-- исполнитель и все, кто комментировал. Старые записи никого не будят.
	INSERT OR IGNORE INTO watchers(task_id, who, since)
		SELECT e.task_id, e.author, e.at FROM entries e
		WHERE e.id = (SELECT MIN(id) FROM entries WHERE task_id = e.task_id);
	INSERT OR IGNORE INTO watchers(task_id, who, since)
		SELECT id, assignee, updated_at FROM tasks WHERE assignee <> '';
	INSERT OR IGNORE INTO watchers(task_id, who, since)
		SELECT task_id, author, MIN(at) FROM entries WHERE kind = 'comment' GROUP BY task_id, author;
	CREATE TRIGGER watch_assignee_ins AFTER INSERT ON tasks WHEN NEW.assignee <> '' BEGIN
		INSERT OR IGNORE INTO watchers(task_id, who, since) VALUES (NEW.id, NEW.assignee, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'));
	END;
	CREATE TRIGGER watch_assignee_upd AFTER UPDATE OF assignee ON tasks
		WHEN NEW.assignee <> '' AND NEW.assignee IS NOT OLD.assignee BEGIN
		INSERT OR IGNORE INTO watchers(task_id, who, since) VALUES (NEW.id, NEW.assignee, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'));
	END;
	-- Запись журнала будит наблюдателей (кроме автора); автор первой записи
	-- (создатель) и каждый комментатор начинают следить сами.
	CREATE TRIGGER notify_watchers AFTER INSERT ON entries BEGIN
		INSERT OR IGNORE INTO notifications(who, task_id, entry_id, kind, at)
			SELECT w.who, NEW.task_id, NEW.id, 'watch', NEW.at FROM watchers w
			WHERE w.task_id = NEW.task_id AND w.who <> NEW.author;
		INSERT OR IGNORE INTO watchers(task_id, who, since)
			SELECT NEW.task_id, NEW.author, NEW.at
			WHERE NEW.kind = 'comment' OR NOT EXISTS (SELECT 1 FROM entries WHERE task_id = NEW.task_id AND id < NEW.id);
	END;`},

	// №17: правка и удаление комментариев с историей (comments.go); лента
	// активности идёт по entries(id) — индекс по задаче уже есть.
	{sql: `ALTER TABLE entries ADD COLUMN edited_at TEXT;
	ALTER TABLE entries ADD COLUMN deleted_at TEXT;
	ALTER TABLE entries ADD COLUMN deleted_by TEXT;
	CREATE TABLE entry_revisions (
		id       INTEGER PRIMARY KEY,
		entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
		text     TEXT NOT NULL,
		author   TEXT NOT NULL CHECK (author <> ''),
		at       TEXT NOT NULL,
		action   TEXT NOT NULL CHECK (action IN ('edit', 'delete'))
	);
	CREATE INDEX entry_revisions_entry ON entry_revisions(entry_id, id);
	CREATE INDEX entries_author ON entries(author, id);
	-- События — история: их текст не меняется никогда, а комментарий меняется
	-- только вместе с записью прежнего текста (comments.go).
	CREATE TRIGGER entries_events_frozen BEFORE UPDATE OF text, kind, author, task_id ON entries
		WHEN OLD.kind = 'event' OR NEW.kind <> OLD.kind OR NEW.author <> OLD.author OR NEW.task_id <> OLD.task_id BEGIN
		SELECT RAISE(ABORT, 'события журнала, автор и задача записи не меняются');
	END;`},

	// №18: дата начала задачи (роадмап эпиков, roadmap.go). Начало не позже
	// срока — проверяет код с понятной ошибкой, а триггер страхует любой путь.
	{sql: `ALTER TABLE tasks ADD COLUMN start_date TEXT CHECK (start_date IS NULL OR date(start_date) IS start_date);
	CREATE TRIGGER tasks_start_due_ins BEFORE INSERT ON tasks
		WHEN NEW.start_date IS NOT NULL AND NEW.due IS NOT NULL AND NEW.start_date > NEW.due BEGIN
		SELECT RAISE(ABORT, 'начало позже срока');
	END;
	CREATE TRIGGER tasks_start_due_upd BEFORE UPDATE OF start_date, due ON tasks
		WHEN NEW.start_date IS NOT NULL AND NEW.due IS NOT NULL AND NEW.start_date > NEW.due BEGIN
		SELECT RAISE(ABORT, 'начало позже срока');
	END;`},

	// №19: служебные подписи («api» — запись без автора, «неизвестно» — из
	// старых данных) — не люди и не агенты: наблюдателями не бывают, их
	// уведомления, набранные при заполнении №16, — мусор.
	{sql: `DELETE FROM notifications WHERE who IN ('api', 'неизвестно');
	DELETE FROM watchers WHERE who IN ('api', 'неизвестно');
	DROP TRIGGER notify_watchers;
	CREATE TRIGGER notify_watchers AFTER INSERT ON entries BEGIN
		INSERT OR IGNORE INTO notifications(who, task_id, entry_id, kind, at)
			SELECT w.who, NEW.task_id, NEW.id, 'watch', NEW.at FROM watchers w
			WHERE w.task_id = NEW.task_id AND w.who <> NEW.author;
		INSERT OR IGNORE INTO watchers(task_id, who, since)
			SELECT NEW.task_id, NEW.author, NEW.at
			WHERE NEW.author NOT IN ('api', 'неизвестно')
			AND (NEW.kind = 'comment' OR NOT EXISTS (SELECT 1 FROM entries WHERE task_id = NEW.task_id AND id < NEW.id));
	END;`},

	// №20: история комментариев неизменна — кроме одного пути: владелец стирает
	// прежние тексты навсегда (text → '', отметка purged_*; остальное как
	// было). Удалить строку истории можно только вместе с записью (каскад
	// при удалении задачи). Время записи журнала тоже не меняется. Счётчик
	// cumulative flow — только когда статус, проект или оценка правда другие.
	{sql: `ALTER TABLE entry_revisions ADD COLUMN purged_at TEXT;
	ALTER TABLE entry_revisions ADD COLUMN purged_by TEXT;
	CREATE TRIGGER entry_revisions_frozen BEFORE UPDATE ON entry_revisions
		WHEN NOT (OLD.purged_at IS NULL AND NEW.purged_at IS NOT NULL AND NEW.purged_by <> '' AND NEW.text = ''
			AND NEW.id = OLD.id AND NEW.entry_id = OLD.entry_id AND NEW.author = OLD.author
			AND NEW.at = OLD.at AND NEW.action = OLD.action) BEGIN
		SELECT RAISE(ABORT, 'история комментария не меняется — стереть её навсегда может только владелец');
	END;
	CREATE TRIGGER entry_revisions_kept BEFORE DELETE ON entry_revisions
		WHEN EXISTS (SELECT 1 FROM entries WHERE id = OLD.entry_id) BEGIN
		SELECT RAISE(ABORT, 'история комментария не удаляется — только вместе с задачей');
	END;
	DROP TRIGGER entries_events_frozen;
	CREATE TRIGGER entries_events_frozen BEFORE UPDATE OF text, kind, author, task_id, at ON entries
		WHEN OLD.kind = 'event' OR NEW.kind <> OLD.kind OR NEW.author <> OLD.author OR NEW.task_id <> OLD.task_id
			OR NEW.at <> OLD.at BEGIN
		SELECT RAISE(ABORT, 'события журнала, автор, задача и время записи не меняются');
	END;
	DROP TRIGGER flow_rev_task_upd;
	CREATE TRIGGER flow_rev_task_upd AFTER UPDATE OF status, project, points ON tasks
		WHEN NEW.status IS NOT OLD.status OR NEW.project IS NOT OLD.project OR NEW.points IS NOT OLD.points BEGIN
		UPDATE flow_rev SET n = n + 1;
	END;`},

	// №21: объём закрытого спринта на момент завершения. Незакрытые задачи
	// уезжают из спринта до заморозки состава, и без этого «сделано N из M»
	// у закрытого спринта всегда выходило «N из N».
	{sql: `ALTER TABLE sprints ADD COLUMN scope_points INTEGER CHECK (scope_points IS NULL OR scope_points >= 0);`},

	// №22 (BOARD-15): триггер истории комментариев с purged_by IS NOT NULL.
	// Условие было дописано в текст уже применённой №20, и живые базы (v20+)
	// остались с прежним: NEW.purged_by <> '' при NULL даёт NULL, WHEN — ложь,
	// и стирание без «кем» проходило. Теперь триггер пересоздаётся отдельно.
	{sql: `DROP TRIGGER entry_revisions_frozen;
	CREATE TRIGGER entry_revisions_frozen BEFORE UPDATE ON entry_revisions
		WHEN NOT (OLD.purged_at IS NULL AND NEW.purged_at IS NOT NULL AND NEW.purged_by IS NOT NULL AND NEW.purged_by <> '' AND NEW.text = ''
			AND NEW.id = OLD.id AND NEW.entry_id = OLD.entry_id AND NEW.author = OLD.author
			AND NEW.at = OLD.at AND NEW.action = OLD.action) BEGIN
		SELECT RAISE(ABORT, 'история комментария не меняется — стереть её навсегда может только владелец');
	END;`},

	// №23 (BOARD-34): «в работе» — только когда задачу правда делают. Статус
	// To Do (ready) стоит в категории active (первая колонка доски), но это
	// очередь, а не работа: флаг queue у статуса. Дашборд и cumulative flow
	// считают такие задачи отдельно. В существующих процессах флаг ставится
	// статусу ready категории active; сегодняшний срез cumulative flow
	// пересчитывается уже с очередью (прошлые дни истории статусов не несут).
	{sql: `ALTER TABLE workflow_statuses ADD COLUMN queue INTEGER NOT NULL DEFAULT 0 CHECK (queue IN (0, 1));
	UPDATE workflow_statuses SET queue = 1 WHERE key = 'ready' AND category = 'active';
	DROP VIEW task_state;
	CREATE VIEW task_state AS
	SELECT t.id AS task_id,
		w.id AS workflow_id,
		COALESCE(ws.category, 'active') AS category,
		COALESCE(ws.label, t.status) AS label,
		COALESCE(ws.color, '') AS color,
		COALESCE(ws.pos, 999) AS pos,
		COALESCE(p.name, '') AS project_name,
		COALESCE(p.color, '') AS project_color,
		p.archived_at IS NOT NULL AS project_archived,
		COALESCE(p.prefix, '') AS project_prefix,
		COALESCE(ws.queue, 0) AS queue
	FROM tasks t
	LEFT JOIN projects p ON p.key = t.project
	JOIN workflows w ON w.id = COALESCE(p.workflow_id, (SELECT id FROM workflows WHERE is_default = 1))
	LEFT JOIN workflow_statuses ws ON ws.workflow_id = w.id AND ws.key = t.status;
	DROP TRIGGER flow_rev_st_upd;
	CREATE TRIGGER flow_rev_st_upd AFTER UPDATE OF category, queue ON workflow_statuses
		WHEN NEW.category IS NOT OLD.category OR NEW.queue IS NOT OLD.queue BEGIN
		UPDATE flow_rev SET n = n + 1;
	END;`, fn: resnapFlowToday},

	// №24 (DOSKA-31): спринт один на все проекты. Колонка sprints.project и
	// ограничения «спринт своего проекта» уходят; идущий спринт — один на
	// доску; имя уникально на всю доску. Спринты разных проектов с одним
	// именем и датами (три «Спринт 1» 04.12–11.12) сливаются в один «Sprint 1»,
	// задачи, burndown и замороженный состав переезжают в него.
	{fkOff: true, sql: `SELECT 1;`, fn: mergeSprints},

	// №25 (DOSKA-60): статуса «Blocked» больше нет ни в одном процессе. Блокировка —
	// маркер по связи blocked_by (пока блокер не закрыт), а не место на доске.
	// Задачи в таком статусе уезжают в To Do (если в спринте) или в Backlog.
	{sql: `SELECT 1;`, fn: dropBlockedStatus},

	// №26 (DOSKA-144): процесс «Standard» — как он работает на живой доске: девять статусов
	// с флагами и WIP и 35 переходов (standard_workflow.json). Только если процесс №1 всё ещё
	// нетронутый посев №3; правленый (живая доска) остаётся как есть.
	{sql: `SELECT 1;`, fn: standardWorkflowSQLite},

	// №27 (DOSKA-153): поля-чеклисты DoR/DoD. tasks.custom — значения полей задачи (JSON), fields —
	// описания полей; шаблон, переключатель и режим по проектам лежат в fields.config.
	{sql: `ALTER TABLE tasks ADD COLUMN custom TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(custom));
	CREATE TABLE fields (
		key         TEXT PRIMARY KEY,
		name        TEXT NOT NULL,
		type        TEXT NOT NULL,
		config      TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(config)),
		archived_at TEXT
	);
	INSERT INTO fields(key, name, type, config) VALUES
		('cf_dor', 'Ready', 'checklist', '{"projects":{}}'),
		('cf_dod', 'Done', 'checklist', '{"projects":{}}');`},
	// №28 (DOSKA-174): пользователи, участники проектов, сессия с пользователем.
	// username хранится в нижнем регистре (уникальность без учёта регистра — в Go).
	{sql: `CREATE TABLE users (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		username   TEXT NOT NULL UNIQUE CHECK (length(username) BETWEEN 2 AND 32),
		name       TEXT NOT NULL DEFAULT '',
		pw_hash    TEXT NOT NULL DEFAULT '',
		role       TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('admin', 'member')),
		disabled_at TEXT,
		created_at TEXT NOT NULL
	);
	CREATE TABLE project_members (
		project TEXT NOT NULL REFERENCES projects(key) ON DELETE CASCADE,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		role    TEXT NOT NULL CHECK (role IN ('editor', 'viewer')),
		PRIMARY KEY (project, user_id)
	);
	CREATE INDEX project_members_user ON project_members(user_id);
	ALTER TABLE sessions ADD COLUMN user_id INTEGER REFERENCES users(id) ON DELETE CASCADE;
	CREATE INDEX sessions_user ON sessions(user_id);`},
	// №29 (DOSKA-165): событие журнала и аудита — ключ каталога и JSON-аргументы. Прежние строки
	// остаются как были (key IS NULL): их text и есть содержимое.
	{sql: `SELECT 1;`, fn: addEventColumns},
	// №30 (DOSKA-191): состав закрытых спринтов дополняется хвостом, уехавшим при завершении
	// (раньше он не замораживался); только данные.
	{sql: `SELECT 1;`, fn: restoreClosedTailsSQLite},
	// №31 (DOSKA-224): статус задачи — по номеру (tasks.status_id → workflow_statuses.id), проект обязателен.
	// Текстовый tasks.status остаётся зеркалом для записи; status_id из него выводят триггеры (до №32).
	{fkOff: true, sql: `SELECT 1;`, fn: addStatusIDs},
	// №32 (DOSKA-246): текстовый tasks.status и триггеры статуса и проекта уходят; status_id NOT NULL и FK на проект —
	// настоящие, как в Postgres. Статус пишет слой статусов (issue.StatusInProject).
	{fkOff: true, sql: dropTaskStatusSQL, fn: checkTasksStatusPlaced},
	// №33 (DOSKA-247): статусы в аргументах журнала задач и журнала настроек — номером; только данные.
	{sql: `SELECT 1;`, fn: journalStatusIDsSQLite},
	// №34 (DOSKA-99, DOSKA-112): справочник пользователей — вид записи и подпись в данных, агенты строками
	// справочника; личные API-токены и учёт запросов по общему токену.
	{sql: `SELECT 1;`, fn: migrateDirectorySQLite},
	// №35 (DOSKA-114): роли, группы, схемы прав и участники проектов с ролью; сегодняшние права переносятся данными.
	{sql: `SELECT 1;`, fn: migrateRolesSQLite},
	// №36: состояние демо-проекта (demo_repo.go). Строка 'pending' появляется только в базе, созданной с нуля (migrate).
	{sql: `CREATE TABLE IF NOT EXISTS demo_state (
		id       INTEGER PRIMARY KEY CHECK (id = 1),
		state    TEXT NOT NULL CHECK (state IN ('pending', 'installed', 'removed')),
		manifest TEXT NOT NULL DEFAULT '{}',
		at       TEXT NOT NULL
	);`},
	// №37: участники проекта ссылаются на пользователя и группу внешними ключами.
	{sql: `SELECT 1;`, fn: migrateMemberRefsSQLite},
	// №38: привязки личностей входа (identity_migration.go).
	{sql: identitiesSQL},
	// №39: пул агентов (agent_migration.go).
	{sql: agentProfilesSQL},
	// №40 занят запусками агентов (ветка launch-agents): на базах, где они были, он уже накатан.
	{sql: `SELECT 1;`},
	// №41: отметка «следующий спринт» — задача ждёт спринт, которого ещё нет.
	{sql: `SELECT 1;`, fn: addNextSprint},
	// №42: след импорта задач (import_repo.go).
	{sql: `CREATE TABLE IF NOT EXISTS task_imports (
		task_id     INTEGER PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
		project     TEXT NOT NULL REFERENCES projects(key) ON DELETE CASCADE,
		source      TEXT NOT NULL,
		orig_key    TEXT NOT NULL DEFAULT '',
		orig_id     TEXT NOT NULL DEFAULT '',
		imported_at TEXT NOT NULL,
		hashes      TEXT NOT NULL DEFAULT '{}'
	);
	CREATE UNIQUE INDEX IF NOT EXISTS task_imports_key ON task_imports(project, source, orig_key) WHERE orig_key <> '';`},
}

func addNextSprint(ctx context.Context, tx *sql.Tx) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('tasks') WHERE name = 'next_sprint'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := tx.ExecContext(ctx, `ALTER TABLE tasks ADD COLUMN next_sprint INTEGER NOT NULL DEFAULT 0`)
	return err
}

// addEventColumns добавляет key и args журналу и аудиту, если их ещё нет: SQLite не знает
// ADD COLUMN IF NOT EXISTS, а откат user_version на ручной правке не должен ронять повторный накат.
func addEventColumns(ctx context.Context, tx *sql.Tx) error {
	for _, table := range []string{"entries", "audit"} {
		for _, col := range []string{"key", "args"} {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, col).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `ALTER TABLE `+table+` ADD COLUMN `+col+` TEXT`); err != nil {
				return err
			}
		}
	}
	return nil
}

// dropBlockedStatus — данные миграции №25: убрать статус с ключом blocked из
// всех процессов вместе с его переходами, а сидящие в нём задачи перевести.
func dropBlockedStatus(ctx context.Context, tx *sql.Tx) error {
	at := time.Now().UTC().Format(TimeLayout)
	rows, err := tx.QueryContext(ctx, `SELECT workflow_id, label FROM workflow_statuses WHERE key = 'blocked' ORDER BY workflow_id`)
	if err != nil {
		return err
	}
	type wf struct {
		id    int64
		label string
	}
	var wfs []wf
	for rows.Next() {
		var w wf
		if err := rows.Scan(&w.id, &w.label); err != nil {
			rows.Close()
			return err
		}
		wfs = append(wfs, w)
	}
	rows.Close()
	pick := func(wid int64, cat string) (key, label string, err error) {
		order := "pos"
		if cat == "active" {
			order = "queue DESC, pos"
		}
		err = tx.QueryRowContext(ctx, `SELECT key, label FROM workflow_statuses WHERE workflow_id = ? AND category = ? AND key <> 'blocked'
			ORDER BY `+order+` LIMIT 1`, wid, cat).Scan(&key, &label)
		return
	}
	for _, w := range wfs {
		// Целевых статусов может не быть: редактор процесса требует backlog, но не active
		// (review r6, S6). Миграция падает, только если задаче правда некуда идти.
		toSprint, sprintLabel, errA := pick(w.id, "active")
		toBacklog, backlogLabel, errB := pick(w.id, "backlog")
		trows, err := tx.QueryContext(ctx, `SELECT t.id, t.sprint IS NOT NULL, COALESCE(p.prefix || '-' || t.seq, '#' || t.id)
			FROM tasks t JOIN task_state st ON st.task_id = t.id LEFT JOIN projects p ON p.key = t.project
			WHERE st.workflow_id = ? AND t.status = 'blocked' ORDER BY t.id`, w.id)
		if err != nil {
			return err
		}
		type tk struct {
			id       int64
			inSprint bool
			key      string
		}
		var ts []tk
		for trows.Next() {
			var x tk
			if err := trows.Scan(&x.id, &x.inSprint, &x.key); err != nil {
				trows.Close()
				return err
			}
			ts = append(ts, x)
		}
		trows.Close()
		var keys []string
		for _, x := range ts {
			key, label, leave := toBacklog, backlogLabel, false
			switch {
			case x.inSprint && errA == nil:
				key, label = toSprint, sprintLabel
			case x.inSprint && errB == nil:
				leave = true // в процессе нет active: из спринта в бэклог, как и требует правило «статус ⇔ спринт»
			case errB == nil:
			case errA == nil:
				key, label = toSprint, sprintLabel
			default:
				return fmt.Errorf("workflow #%d: no status of category active or backlog to move %s to from blocked", w.id, x.key)
			}
			if leave {
				if _, err := tx.ExecContext(ctx, `UPDATE tasks SET sprint = NULL WHERE id = ?`, x.id); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE tasks SET status = ?, updated_at = ? WHERE id = ?`, key, at, x.id); err != nil {
				return err
			}
			note := ""
			if leave {
				note = "; в процессе нет статуса «в работе», задача вынута из спринта"
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (?, 'event', 'taskboard', ?, ?)`,
				x.id, fmt.Sprintf("Статус «%s» → «%s»: статус Blocked убран из процессов (DOSKA-60); блокировку показывает маркер по связи blocked_by%s", w.label, label, note), at); err != nil {
				return err
			}
			keys = append(keys, x.key)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM workflow_transitions WHERE workflow_id = ? AND (from_key = 'blocked' OR to_key = 'blocked')`, w.id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM workflow_statuses WHERE workflow_id = ? AND key = 'blocked'`, w.id); err != nil {
			return err
		}
		text := fmt.Sprintf("Статус «%s» убран из процесса по ключу blocked (подпись и категория не важны; статус другого ключа с подписью Blocked остаётся), карточек переведено: %d (DOSKA-60)", w.label, len(ts))
		if len(keys) > 0 {
			text += ". Были в нём: " + strings.Join(keys, ", ") + " — блокировку теперь задаёт связь blocked_by, привяжите её заново, если она нужна"
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO audit(at, author, subject, text) VALUES (?, 'миграция', ?, ?)`, at, fmt.Sprintf("workflow:%d", w.id), text); err != nil {
			return err
		}
	}
	return nil
}

// sprintRow — строка sprints до слияния (миграция №24).
type sprintRow struct {
	id                                          int64
	project, name, goal, state                  string
	start, end, startedAt, completedAt, created sql.NullString
	capacity, committed, scope                  sql.NullInt64
}

var oldSprintName = regexp.MustCompile(`^Спринт (\d+)$`)

// mergeSprints — данные миграции №24: пересобрать sprints без project и
// слить одноимённые спринты разных проектов. Группа — все идущие вместе
// (идущий на доске один) либо совпадающие имя, состояние и даты.
func mergeSprints(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{
		`DROP TRIGGER tasks_sprint_insert`, `DROP TRIGGER tasks_sprint_update`,
		`DROP VIEW sprint_members`, `DROP INDEX sprints_one_active`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, project, name, goal, state, start_date, end_date, started_at, completed_at, created_at,
		capacity, committed, scope_points FROM sprints ORDER BY id`)
	if err != nil {
		return err
	}
	var all []sprintRow
	for rows.Next() {
		var r sprintRow
		if err := rows.Scan(&r.id, &r.project, &r.name, &r.goal, &r.state, &r.start, &r.end, &r.startedAt, &r.completedAt, &r.created,
			&r.capacity, &r.committed, &r.scope); err != nil {
			rows.Close()
			return err
		}
		r.name = oldSprintName.ReplaceAllString(r.name, "Sprint $1")
		all = append(all, r)
	}
	rows.Close()

	// Группы: ключ → представитель (наименьший номер) и участники.
	type group struct {
		rep     *sprintRow
		members []*sprintRow
	}
	var groups []*group
	byKey := map[string]*group{}
	for i := range all {
		r := &all[i]
		key := strings.Join([]string{r.name, r.state, r.start.String, r.end.String}, "\x00")
		if r.state == "active" {
			key = "active"
		}
		g := byKey[key]
		if g == nil {
			g = &group{rep: r}
			byKey[key] = g
			groups = append(groups, g)
		}
		g.members = append(g.members, r)
	}

	if _, err := tx.ExecContext(ctx, `CREATE TABLE sprints_new (
		id           INTEGER PRIMARY KEY,
		name         TEXT NOT NULL CHECK (length(trim(name)) BETWEEN 1 AND 60),
		goal         TEXT NOT NULL DEFAULT '' CHECK (length(CAST(goal AS BLOB)) <= 2000),
		state        TEXT NOT NULL DEFAULT 'planned' CHECK (state IN ('planned', 'active', 'closed')),
		start_date   TEXT CHECK (start_date IS NULL OR date(start_date) IS start_date),
		end_date     TEXT CHECK (end_date IS NULL OR date(end_date) IS end_date),
		capacity     INTEGER CHECK (capacity IS NULL OR capacity > 0),
		committed    INTEGER CHECK (committed IS NULL OR committed >= 0),
		started_at   TEXT,
		completed_at TEXT,
		created_at   TEXT NOT NULL,
		scope_points INTEGER CHECK (scope_points IS NULL OR scope_points >= 0),
		UNIQUE (name)
	);
	CREATE TEMP TABLE sprint_merge (old INTEGER PRIMARY KEY, rep INTEGER NOT NULL)`); err != nil {
		return err
	}
	used := map[string]bool{}
	for _, g := range groups {
		m := *g.rep
		name := m.name
		if used[name] { // то же имя, но другие даты или состояние — различаем проектом
			name = fmt.Sprintf("%s (%s)", name, m.project)
			for n := 2; used[name]; n++ {
				name = fmt.Sprintf("%s (%s) %d", m.name, m.project, n)
			}
		}
		if r := []rune(name); len(r) > sprintNameMax {
			name = string(r[:sprintNameMax])
		}
		// После обрезки имя снова проверяем: коллизия уронила бы UNIQUE и запуск доски (ревью r5, N3).
		for n := 2; used[name]; n++ {
			suffix := fmt.Sprintf(" %d", n)
			r := []rune(m.name)
			if len(r)+len(suffix) > sprintNameMax {
				r = r[:sprintNameMax-len(suffix)]
			}
			name = string(r) + suffix
		}
		used[name] = true
		var goals []string
		var capSum, comSum, scopeSum int64
		var capOK, comOK, scopeOK bool
		for _, x := range g.members {
			if x.goal != "" && !slices.Contains(goals, x.goal) {
				goals = append(goals, x.goal)
			}
			if x.capacity.Valid {
				capSum, capOK = capSum+x.capacity.Int64, true
			}
			if x.committed.Valid {
				comSum, comOK = comSum+x.committed.Int64, true
			}
			if x.scope.Valid {
				scopeSum, scopeOK = scopeSum+x.scope.Int64, true
			}
			if x.start.Valid && (!m.start.Valid || x.start.String < m.start.String) {
				m.start = x.start
			}
			if x.end.Valid && (!m.end.Valid || x.end.String > m.end.String) {
				m.end = x.end
			}
			if x.startedAt.Valid && (!m.startedAt.Valid || x.startedAt.String < m.startedAt.String) {
				m.startedAt = x.startedAt
			}
			if x.completedAt.Valid && (!m.completedAt.Valid || x.completedAt.String > m.completedAt.String) {
				m.completedAt = x.completedAt
			}
			if x.created.String < m.created.String {
				m.created = x.created
			}
		}
		goal := strings.Join(goals, "; ")
		if len(goal) > 2000 {
			cut := 2000
			for cut > 0 && !utf8.RuneStart(goal[cut]) { // по границе руны, не посреди неё (ревью r5, N4)
				cut--
			}
			goal = goal[:cut]
		}
		nn := func(v int64, ok bool) any {
			if !ok {
				return nil
			}
			return v
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO sprints_new(id, name, goal, state, start_date, end_date, capacity, committed, started_at, completed_at, created_at, scope_points)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, g.rep.id, name, goal, m.state, m.start, m.end, nn(capSum, capOK), nn(comSum, comOK),
			m.startedAt, m.completedAt, m.created.String, nn(scopeSum, scopeOK)); err != nil {
			return fmt.Errorf("спринт «%s»: %w", name, err)
		}
		for _, x := range g.members {
			if _, err := tx.ExecContext(ctx, `INSERT INTO sprint_merge(old, rep) VALUES (?, ?)`, x.id, g.rep.id); err != nil {
				return err
			}
			if x.id != g.rep.id {
				log.Printf("миграция №24: спринт #%d «%s» (%s) слит в #%d «%s»", x.id, x.name, x.project, g.rep.id, name)
			}
		}
	}
	for _, q := range []string{
		`UPDATE tasks SET sprint = (SELECT rep FROM sprint_merge WHERE old = tasks.sprint) WHERE sprint IS NOT NULL`,
		// Объём и остаток слитых за один день складываются.
		`CREATE TEMP TABLE bd AS SELECT m.rep AS sprint_id, b.day AS day, SUM(b.scope) AS scope, SUM(b.remaining) AS remaining
			FROM sprint_burndown b JOIN sprint_merge m ON m.old = b.sprint_id GROUP BY m.rep, b.day`,
		`DELETE FROM sprint_burndown`,
		`INSERT INTO sprint_burndown(sprint_id, day, scope, remaining) SELECT sprint_id, day, scope, remaining FROM bd`,
		`DROP TABLE bd`,
		`CREATE TEMP TABLE st AS SELECT m.rep AS sprint_id, t.task_id AS task_id, MAX(t.points) AS points, MIN(t.category) AS category
			FROM sprint_tasks t JOIN sprint_merge m ON m.old = t.sprint_id GROUP BY m.rep, t.task_id`,
		`DELETE FROM sprint_tasks`,
		`INSERT INTO sprint_tasks(sprint_id, task_id, points, category) SELECT sprint_id, task_id, points, category FROM st`,
		`DROP TABLE st`,
		`DROP TABLE sprints`,
		`ALTER TABLE sprints_new RENAME TO sprints`,
		`DROP TABLE sprint_merge`,
		`CREATE UNIQUE INDEX sprints_one_active ON sprints(state) WHERE state = 'active'`,
		`CREATE VIEW sprint_members AS
		SELECT t.sprint AS sprint_id, t.id AS task_id, t.points AS points, st.category AS category
		FROM tasks t JOIN task_state st ON st.task_id = t.id JOIN sprints s ON s.id = t.sprint
		WHERE s.state <> 'closed'
		UNION ALL
		SELECT sprint_id, task_id, points, category FROM sprint_tasks`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("%s: %w", strings.Fields(q)[0], err)
		}
	}
	return nil
}

// resnapFlowToday — данные миграции №23: сегодняшний срез cumulative flow
// заново, уже с очередью отдельно от работы.
func resnapFlowToday(ctx context.Context, tx *sql.Tx) error {
	day := time.Now().Format(DateLayout)
	if _, err := tx.ExecContext(ctx, `DELETE FROM flow_daily WHERE day = ?`, day); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO flow_daily(project, day, category, tasks, points, approx) `+flowSnapSelect, day)
	return err
}

// fixHoursAndDetachEvents — данные миграции №11.
func fixHoursAndDetachEvents(ctx context.Context, tx *sql.Tx) error {
	at := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	rows, err := tx.QueryContext(ctx, `SELECT id, hours FROM tasks WHERE hours IS NOT NULL AND NOT (hours >= 0 AND hours <= ?)`, maxHours)
	if err != nil {
		return err
	}
	type bad struct {
		id int64
		h  float64
	}
	var fix []bad
	for rows.Next() {
		var b bad
		if err := rows.Scan(&b.id, &b.h); err != nil {
			rows.Close()
			return err
		}
		fix = append(fix, b)
	}
	rows.Close()
	for _, b := range fix {
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET hours = NULL WHERE id = ?`, b.id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (?, 'event', 'taskboard', ?, ?)`,
			b.id, fmt.Sprintf("Оценка, ч: %v → — (больше %d ч — снята миграцией №11)", b.h, maxHours), at); err != nil {
			return err
		}
	}
	if len(fix) > 0 {
		log.Printf("миграция №11, подготовка данных: оценка больше %d ч или бесконечная снята — строк: %d", maxHours, len(fix))
	}
	// Незакрытые задачи в замороженном составе — ровно те, что миграция №10
	// вынула: завершение спринта замораживает только сделанные и отменённые.
	res, err := tx.ExecContext(ctx, `INSERT INTO entries(task_id, kind, author, text, at)
		SELECT m.task_id, 'event', 'taskboard', 'Спринт: вынута из закрытого спринта «' || sp.name || '» (была переоткрыта до миграции №10)', ?
		FROM sprint_tasks m JOIN sprints sp ON sp.id = m.sprint_id JOIN tasks t ON t.id = m.task_id
		WHERE m.category NOT IN ('done', 'cancelled') AND t.sprint IS NOT m.sprint_id`, at)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("миграция №11: событие «вынута из закрытого спринта» дописано задачам — строк: %d", n)
	}
	return nil
}

// ErrNewerSchema — базу записала более новая версия. Старый бинарь её не
// трогает: иначе он писал бы в схему, которой не знает.
var ErrNewerSchema = errors.New("the database schema is newer than this binary")

func (s *Store) migrate() error {
	ctx := context.Background()
	// Своё соединение на всю миграцию: PRAGMA foreign_keys действует на
	// соединение, и с выключенными ключами оно не должно уйти в общий пул.
	var v int
	if err := s.DB.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("%w: user_version %d, but this binary knows schemas up to #%d — "+
			"update doska or restore the database from a snapshot of this version", ErrNewerSchema, v, len(migrations))
	}
	// Перед миграцией существующей базы — проверенный снимок файла: если
	// миграция или подготовка данных окажутся не тем, есть куда вернуться.
	// Пустая база (v = 0) снимка не требует.
	if v > 0 && v < len(migrations) && s.schemaBackupDir != "" {
		name := fmt.Sprintf("%sschema-v%d-%s%s", premigrationPrefix, v, time.Now().Format(premigrationStamp), BackupSuffix)
		n, _, err := vacuumSnapshot(ctx, s.DB, s.schemaBackupDir, name)
		if err != nil {
			return fmt.Errorf("snapshot before the schema migration failed, database untouched: %w", err)
		}
		log.Printf("снимок перед миграцией схемы v%d → v%d: %s, задач %d", v, len(migrations), name, n)
	}
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	for i := v; i < len(migrations); i++ {
		if err := preflight(ctx, conn, i); err != nil {
			return fmt.Errorf("data preparation for #%d: %w", i+1, err)
		}
		if err := applyMigration(ctx, conn, i, migrations[i]); err != nil {
			return fmt.Errorf("№%d: %w", i+1, err)
		}
	}
	if v == 0 {
		_, err := conn.ExecContext(ctx, demoPendingSQL, time.Now().UTC().Format(TimeLayout))
		return err
	}
	return nil
}

// demoPendingSQL — пометка новой базы: на уже жившей доске демо само не появляется.
const demoPendingSQL = `INSERT INTO demo_state(id, state, at) VALUES (1, 'pending', ?) ON CONFLICT DO NOTHING`

// fixup — правка данных, которые новая схема иначе не приняла бы.
type fixup struct{ what, sql string }

// fixups[i] — правки перед миграцией №i+1: CHECK новой схемы ложатся на
// данные, записанные без них (руками, старым бинарём). Каждая правка мягкая —
// обрезать, снять необязательное, поставить значение по умолчанию — и
// пишется в лог со счётом строк. Исходные данные остаются в снимке выше.
var fixups = map[int][]fixup{
	1: { // перед №2: CHECK на задачи, связи, журнал, теги
		{"пустой заголовок → «(без заголовка)»", `UPDATE tasks SET title = '(без заголовка)' WHERE length(trim(title)) = 0`},
		{"заголовок длиннее 200 символов обрезан", `UPDATE tasks SET title = substr(trim(title), 1, 200) WHERE length(trim(title)) > 200`},
		{"описание больше 64 КБ обрезано", `UPDATE tasks SET description = substr(description, 1, 16000) WHERE length(CAST(description AS BLOB)) > 65536`},
		{"ссылки больше 64 КБ обрезаны", `UPDATE tasks SET refs = substr(refs, 1, 16000) WHERE length(CAST(refs AS BLOB)) > 65536`},
		{"пустой статус → todo", `UPDATE tasks SET status = 'todo' WHERE status = ''`},
		{"приоритет вне 0–3 → P2", `UPDATE tasks SET priority = 2 WHERE priority NOT BETWEEN 0 AND 3`},
		{"неверная дата срока снята", `UPDATE tasks SET due = NULL WHERE due IS NOT NULL AND date(due) IS NOT due`},
		{"оценка вне шкалы снята", `UPDATE tasks SET points = NULL WHERE points IS NOT NULL AND points NOT IN (1, 2, 3, 5, 8, 13)`},
		{"часы ≤ 0 сняты", `UPDATE tasks SET hours = NULL WHERE hours IS NOT NULL AND hours <= 0`},
		{"ценность вне 1–5 снята", `UPDATE tasks SET value = NULL WHERE value IS NOT NULL AND value NOT BETWEEN 1 AND 5`},
		{"неверный ранг → в конец бэклога", `UPDATE tasks SET rank = 'zzzz' || lower(hex(id)) || '1'
			WHERE rank = '' OR rank GLOB '*0' OR rank GLOB '*[^0-9a-z]*'`},
		{"связи неизвестного вида удалены", `DELETE FROM task_links WHERE kind NOT IN ('blocks', 'parent', 'relates_to', 'duplicates')`},
		{"зеркальные дубли relates_to удалены", `DELETE FROM task_links WHERE kind = 'relates_to' AND src > dst
			AND EXISTS (SELECT 1 FROM task_links o WHERE o.kind = 'relates_to' AND o.src = task_links.dst AND o.dst = task_links.src)`},
		{"relates_to развёрнуты в src < dst", `UPDATE task_links SET src = dst, dst = src WHERE kind = 'relates_to' AND src > dst`},
		{"записи журнала неизвестного вида → событие", `UPDATE entries SET kind = 'event' WHERE kind NOT IN ('comment', 'event')`},
		{"записи журнала без автора → «неизвестно»", `UPDATE entries SET author = 'неизвестно' WHERE author = ''`},
		{"пустые теги удалены", `DELETE FROM task_tags WHERE trim(tag) = ''`},
	},
	2: { // перед №3: проекты и метки становятся сущностями с ограничениями
		{"проект из одних пробелов → без проекта", `UPDATE tasks SET project = '' WHERE project <> '' AND trim(project) = ''`},
		{"проект длиннее 60 символов обрезан", `UPDATE tasks SET project = rtrim(substr(trim(project), 1, 60)) WHERE length(trim(project)) > 60`},
		{"пробелы вокруг проекта убраны", `UPDATE tasks SET project = trim(project) WHERE project <> trim(project)`},
		{"пустые теги удалены", `DELETE FROM task_tags WHERE trim(tag) = ''`},
		{"длинные теги обрезаны до 60 символов", `UPDATE OR IGNORE task_tags SET tag = rtrim(substr(trim(tag), 1, 60)) WHERE length(tag) > 60 OR tag <> trim(tag)`},
		{"дубли обрезанных тегов удалены", `DELETE FROM task_tags WHERE length(tag) > 60 OR tag <> trim(tag)`},
	},
}

// preflight применяет fixups[i] одной транзакцией и пишет в лог, что поправлено.
func preflight(ctx context.Context, conn *sql.Conn, i int) error {
	fs := fixups[i]
	if len(fs) == 0 {
		return nil
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, f := range fs {
		res, err := tx.ExecContext(ctx, f.sql)
		if err != nil {
			return fmt.Errorf("%s: %w", f.what, err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			log.Printf("миграция №%d, подготовка данных: %s — строк: %d", i+1, f.what, n)
		}
	}
	return tx.Commit()
}

func applyMigration(ctx context.Context, conn *sql.Conn, i int, m migration) (err error) {
	if m.fkOff {
		if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
			return err
		}
		defer func() {
			if _, e := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); e != nil && err == nil {
				err = e
			}
		}()
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return err
	}
	if m.fn != nil {
		if err := m.fn(ctx, tx); err != nil {
			return err
		}
	}
	if m.fkOff {
		rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
		if err != nil {
			return err
		}
		bad := rows.Next()
		rows.Close()
		if bad {
			return errors.New("foreign keys are violated after the table rebuild")
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
		return err
	}
	return tx.Commit()
}

// Tx — транзакция единицы работы: репозитории сервиса и store получают её из Write.
type Tx = *sql.Tx

// Write — единица работы записи: мьютекс записи, открытие транзакции бэкенда (SQLite IMMEDIATE,
// Postgres advisory-блокировка), fn, снимки burndown и flow до фиксации, commit.
func (s *Store) Write(ctx context.Context, fn func(tx Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.f.beginWrite(ctx, s.DB)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var rev0 int64
	if err := tx.QueryRowContext(ctx, `SELECT n FROM flow_rev`).Scan(&rev0); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	// Точка burndown идущих спринтов — после любой записи; срез cumulative
	// flow — если запись тронула задачи или процессы (flow_rev сдвинулся).
	// Всё той же транзакцией.
	if err := s.snapBurndown(ctx, tx); err != nil {
		return err
	}
	var rev1 int64
	if err := tx.QueryRowContext(ctx, `SELECT n FROM flow_rev`).Scan(&rev1); err != nil {
		return err
	}
	if rev1 != rev0 {
		if err := s.snapFlow(ctx, tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// backfillTypesAndKeys — данные к миграции №5: эпик — задача с подзадачами, названная эпиком
// (метка или заголовок «Эпик…»/«Э<цифра>…»).
func backfillTypesAndKeys(ctx context.Context, tx *sql.Tx) error {
	const hasKids = `EXISTS (SELECT 1 FROM task_links k WHERE k.kind = 'parent' AND k.src = tasks.id)`
	const hasParent = `EXISTS (SELECT 1 FROM task_links k WHERE k.kind = 'parent' AND k.dst = tasks.id)`
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET type = 'epic' WHERE `+hasKids+` AND NOT `+hasParent+`
		AND (EXISTS (SELECT 1 FROM task_tags g WHERE g.task_id = tasks.id AND g.tag IN ('epic', 'эпик'))
			OR title LIKE 'Эпик%' OR title GLOB 'Э[0-9]*')`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET type = 'subtask' WHERE NOT `+hasKids+`
		AND EXISTS (SELECT 1 FROM task_links k JOIN tasks p ON p.id = k.src
			WHERE k.kind = 'parent' AND k.dst = tasks.id AND p.type <> 'epic')`); err != nil {
		return err
	}

	rows, err := tx.QueryContext(ctx, `SELECT key FROM projects ORDER BY created_at, key`)
	if err != nil {
		return err
	}
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, k)
	}
	rows.Close()
	sort.Strings(keys)
	taken := map[string]bool{}
	var prefixes []string
	for _, k := range keys {
		p := issue.DerivePrefix(k, taken)
		prefixes = append(prefixes, k+"="+p)
		if _, err := tx.ExecContext(ctx, `UPDATE projects SET prefix = ? WHERE key = ?`, p, k); err != nil {
			return err
		}
		ids, err := intList(ctx, tx, `SELECT id FROM tasks WHERE project = ? ORDER BY id`, k)
		if err != nil {
			return err
		}
		for i, id := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE tasks SET seq = ? WHERE id = ?`, i+1, id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE projects SET next_seq = ? WHERE key = ?`, len(ids)+1, k); err != nil {
			return err
		}
	}

	count := map[string]int{}
	rows, err = tx.QueryContext(ctx, `SELECT type, COUNT(*) FROM tasks GROUP BY type`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var t string
		var n int
		if err := rows.Scan(&t, &n); err != nil {
			rows.Close()
			return err
		}
		count[t] = n
	}
	rows.Close()
	text := fmt.Sprintf("Типы задач: эпиков %d, подзадач %d, задач %d (историй и багов при переносе нет). Префиксы ключей: %s",
		count["epic"], count["subtask"], count["task"], strings.Join(prefixes, ", "))
	_, err = tx.ExecContext(ctx, `INSERT INTO audit (at, author, subject, text)
		VALUES (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), 'миграция', 'schema:5', ?)`, text)
	return err
}

func intList(ctx context.Context, q Querier, query string, args ...any) ([]int64, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// backfillFlow — срезы за прошлые дни для миграции: по датам создания и закрытия.
// Помечается approx: точной истории категорий до этого дня нет.
func backfillFlow(ctx context.Context, tx *sql.Tx) error {
	type tk struct {
		project, cat  string
		created, done string
		points        int
	}
	rows, err := tx.QueryContext(ctx, `SELECT COALESCE(t.project, ''), st.category, t.created_at, t.done_at, COALESCE(t.points, 0)
		FROM tasks t JOIN task_state st ON st.task_id = t.id`)
	if err != nil {
		return err
	}
	var ts []tk
	first := ""
	localDay := func(stamp string) string {
		at, err := time.Parse(TimeLayout, stamp)
		if err != nil {
			if len(stamp) >= 10 {
				return stamp[:10]
			}
			return ""
		}
		return at.Local().Format(DateLayout)
	}
	for rows.Next() {
		var x tk
		var done sql.NullString // NULL — не закрыта (в Postgres done_at бывает только NULL)
		if err := rows.Scan(&x.project, &x.cat, &x.created, &done, &x.points); err != nil {
			rows.Close()
			return err
		}
		x.done = done.String
		x.created = localDay(x.created)
		if x.done != "" {
			x.done = localDay(x.done)
		}
		if x.created != "" && (first == "" || x.created < first) {
			first = x.created
		}
		ts = append(ts, x)
	}
	rows.Close()
	today := time.Now()
	// Сегодня — точный срез: нынешнее состояние известно.
	if _, err := tx.ExecContext(ctx, `INSERT INTO flow_daily(project, day, category, tasks, points, approx)
		SELECT COALESCE(t.project, ''), ?, st.category, COUNT(*), COALESCE(SUM(t.points), 0), false
		FROM tasks t JOIN task_state st ON st.task_id = t.id GROUP BY COALESCE(t.project, ''), st.category`, today.Format(DateLayout)); err != nil {
		return err
	}
	if first == "" {
		return nil
	}
	start, _ := time.ParseInLocation(DateLayout, first, time.Local)
	if lim := today.AddDate(0, 0, -365); start.Before(lim) {
		start = lim
	}
	for d := start; d.Format(DateLayout) < today.Format(DateLayout); d = d.AddDate(0, 0, 1) {
		day := d.Format(DateLayout)
		type key struct{ p, c string }
		agg := map[key][2]int{}
		for _, x := range ts {
			if x.created == "" || x.created > day {
				continue
			}
			c := x.cat
			switch {
			case x.done != "" && x.done <= day:
				if !workflow.IsClosed(c) {
					c = "done"
				}
			case workflow.IsClosed(c):
				c = "active"
			}
			v := agg[key{x.project, c}]
			agg[key{x.project, c}] = [2]int{v[0] + 1, v[1] + x.points}
		}
		for k, v := range agg {
			if _, err := tx.ExecContext(ctx, `INSERT INTO flow_daily(project, day, category, tasks, points, approx) VALUES (?,?,?,?,?,true) ON CONFLICT DO NOTHING`,
				k.p, day, k.c, v[0], v[1]); err != nil {
				return err
			}
		}
	}
	return nil
}

// taskStateView — task_state над номером статуса: процесс задачи — процесс её проекта, статус — по tasks.status_id.
const taskStateView = `CREATE VIEW task_state AS
	SELECT t.id AS task_id,
		p.workflow_id AS workflow_id,
		ws.category AS category,
		ws.label AS label,
		ws.color AS color,
		ws.pos AS pos,
		p.name AS project_name,
		p.color AS project_color,
		p.archived_at IS NOT NULL AS project_archived,
		COALESCE(p.prefix, '') AS project_prefix,
		ws.queue AS queue,
		ws.id AS status_id,
		ws.key AS status_key
	FROM tasks t
	JOIN projects p ON p.key = t.project
	JOIN workflow_statuses ws ON ws.id = t.status_id`

const sprintMembersView = `CREATE VIEW sprint_members AS
	SELECT t.sprint AS sprint_id, t.id AS task_id, t.points AS points, st.category AS category
	FROM tasks t JOIN task_state st ON st.task_id = t.id JOIN sprints s ON s.id = t.sprint
	WHERE s.state <> 'closed'
	UNION ALL
	SELECT sprint_id, task_id, points, category FROM sprint_tasks`

// Номер статуса по ключу в процессе проекта (NULL — такого нет): для строки tasks.
const statusIDOfTask = `SELECT ws.id FROM projects p JOIN workflow_statuses ws ON ws.workflow_id = p.workflow_id AND ws.key = tasks.status
	WHERE p.key = tasks.project`

// syncStatusID — тело триггеров: status_id выводится из status и project; нет такого — отказ записи.
const syncStatusID = `UPDATE tasks SET status_id = (SELECT ws.id FROM projects p JOIN workflow_statuses ws ON ws.workflow_id = p.workflow_id AND ws.key = NEW.status
		WHERE p.key = NEW.project) WHERE id = NEW.id;
	SELECT RAISE(ABORT, 'нет такого статуса в процессе проекта') WHERE (SELECT status_id FROM tasks WHERE id = NEW.id) IS NULL;`

// addStatusIDs — миграция №31: номера статусов, tasks.status_id, обязательный проект. Идемпотентна (откат
// user_version не должен ронять повторный накат). Задачи без проекта или со статусом, которого нет в процессе
// проекта, не теряются и не чинятся молча: миграция отказывает и откатывается, база остаётся прежней.
func addStatusIDs(ctx context.Context, tx *sql.Tx) error {
	errOf := func(_ sql.Result, err error) error { return err }
	has := func(table, col string) (bool, error) {
		var n int
		err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, col).Scan(&n)
		return n > 0, err
	}
	if ok, err := has("tasks", "status"); err != nil || !ok {
		return err // текстового статуса уже нет (после №32): при откате user_version шаг пуст
	}
	// Номер статуса — суррогатный PK с AUTOINCREMENT: номер удалённого не достаётся новому. Таблица пересобирается
	// (миграция идёт с выключенными внешними ключами: иначе DROP снёс бы переходы каскадом); представления и триггеры
	// на ней пересоздаются.
	var pk int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(pk), 0) FROM pragma_table_info('workflow_statuses') WHERE name = 'id'`).Scan(&pk); err != nil {
		return err
	}
	if pk == 0 {
		for _, drop := range []func() error{
			func() error { return errOf(tx.ExecContext(ctx, `DROP VIEW IF EXISTS sprint_members`)) },
			func() error { return errOf(tx.ExecContext(ctx, `DROP VIEW IF EXISTS task_state`)) },
			func() error {
				return errOf(tx.ExecContext(ctx, `CREATE TABLE workflow_statuses_new (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		workflow_id INTEGER NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
		key         TEXT NOT NULL CHECK (length(key) BETWEEN 1 AND 40 AND key NOT GLOB '*[^a-z0-9_]*'),
		label       TEXT NOT NULL CHECK (length(trim(label)) BETWEEN 1 AND 60),
		color       TEXT NOT NULL DEFAULT '' CHECK (color = '' OR (length(color) = 7 AND color GLOB '#[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]')),
		category    TEXT NOT NULL CHECK (category IN ('backlog', 'active', 'waiting', 'done', 'cancelled')),
		wip         INTEGER CHECK (wip IS NULL OR wip > 0),
		pos         INTEGER NOT NULL,
		waits_owner INTEGER NOT NULL DEFAULT 0 CHECK (waits_owner IN (0, 1)),
		queue       INTEGER NOT NULL DEFAULT 0 CHECK (queue IN (0, 1)),
		UNIQUE (workflow_id, key)
	)`))
			},
			func() error {
				return errOf(tx.ExecContext(ctx, `INSERT INTO workflow_statuses_new(workflow_id, key, label, color, category, wip, pos, waits_owner, queue)
		SELECT workflow_id, key, label, color, category, wip, pos, waits_owner, queue FROM workflow_statuses ORDER BY rowid`))
			},
			func() error { return errOf(tx.ExecContext(ctx, `DROP TABLE workflow_statuses`)) },
			func() error {
				return errOf(tx.ExecContext(ctx, `ALTER TABLE workflow_statuses_new RENAME TO workflow_statuses`))
			},
			func() error {
				return errOf(tx.ExecContext(ctx, `CREATE TRIGGER flow_rev_st_ins AFTER INSERT ON workflow_statuses BEGIN UPDATE flow_rev SET n = n + 1; END`))
			},
			func() error {
				return errOf(tx.ExecContext(ctx, `CREATE TRIGGER flow_rev_st_del AFTER DELETE ON workflow_statuses BEGIN UPDATE flow_rev SET n = n + 1; END`))
			},
			func() error {
				return errOf(tx.ExecContext(ctx, `CREATE TRIGGER flow_rev_st_upd AFTER UPDATE OF category, queue ON workflow_statuses
		WHEN NEW.category IS NOT OLD.category OR NEW.queue IS NOT OLD.queue BEGIN
		UPDATE flow_rev SET n = n + 1;
	END`))
			},
		} {
			if err := drop(); err != nil {
				return err
			}
		}
	}
	if ok, err := has("tasks", "status_id"); err != nil {
		return err
	} else if !ok {
		if err := errOf(tx.ExecContext(ctx, `ALTER TABLE tasks ADD COLUMN status_id INTEGER REFERENCES workflow_statuses(id)`)); err != nil {
			return err
		}
	}
	if err := checkTasksPlaced(ctx, tx); err != nil {
		return err
	}
	if err := errOf(tx.ExecContext(ctx, `UPDATE tasks SET status_id = (`+statusIDOfTask+`)`)); err != nil {
		return err
	}
	if err := errOf(tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS tasks_status_id ON tasks(status_id)`)); err != nil {
		return err
	}
	for _, drop := range []func() error{
		func() error { return errOf(tx.ExecContext(ctx, `DROP TRIGGER IF EXISTS tasks_project_insert`)) },
		func() error { return errOf(tx.ExecContext(ctx, `DROP TRIGGER IF EXISTS tasks_project_update`)) },
		func() error { return errOf(tx.ExecContext(ctx, `DROP TRIGGER IF EXISTS tasks_status_id_ins`)) },
		func() error { return errOf(tx.ExecContext(ctx, `DROP TRIGGER IF EXISTS tasks_status_id_upd`)) },
		func() error { return errOf(tx.ExecContext(ctx, `DROP TRIGGER IF EXISTS projects_status_ids`)) },
		func() error { return errOf(tx.ExecContext(ctx, `DROP VIEW IF EXISTS sprint_members`)) },
		func() error { return errOf(tx.ExecContext(ctx, `DROP VIEW IF EXISTS task_state`)) },
	} {
		if err := drop(); err != nil {
			return err
		}
	}
	if err := errOf(tx.ExecContext(ctx, `CREATE TRIGGER tasks_project_insert BEFORE INSERT ON tasks
		WHEN NOT EXISTS (SELECT 1 FROM projects WHERE key = NEW.project)
		BEGIN SELECT RAISE(ABORT, 'нет такого проекта'); END`)); err != nil {
		return err
	}
	if err := errOf(tx.ExecContext(ctx, `CREATE TRIGGER tasks_project_update BEFORE UPDATE OF project ON tasks
		WHEN NOT EXISTS (SELECT 1 FROM projects WHERE key = NEW.project)
		BEGIN SELECT RAISE(ABORT, 'нет такого проекта'); END`)); err != nil {
		return err
	}
	if err := errOf(tx.ExecContext(ctx, `CREATE TRIGGER tasks_status_id_ins AFTER INSERT ON tasks BEGIN `+syncStatusID+` END`)); err != nil {
		return err
	}
	if err := errOf(tx.ExecContext(ctx, `CREATE TRIGGER tasks_status_id_upd AFTER UPDATE OF status, project ON tasks BEGIN `+syncStatusID+` END`)); err != nil {
		return err
	}
	// Смена процесса проекта: статусы, чей ключ есть и в новом процессе, переезжают сами; остальные доедут записью
	// переноса в той же транзакции.
	if err := errOf(tx.ExecContext(ctx, `CREATE TRIGGER projects_status_ids AFTER UPDATE OF workflow_id ON projects BEGIN
		UPDATE tasks SET status_id = (SELECT ws.id FROM workflow_statuses ws WHERE ws.workflow_id = NEW.workflow_id AND ws.key = tasks.status)
		WHERE project = NEW.key AND EXISTS (SELECT 1 FROM workflow_statuses ws WHERE ws.workflow_id = NEW.workflow_id AND ws.key = tasks.status);
	END`)); err != nil {
		return err
	}
	if err := errOf(tx.ExecContext(ctx, taskStateView)); err != nil {
		return err
	}
	return errOf(tx.ExecContext(ctx, sprintMembersView))
}

// checkTasksPlaced — каждая задача в существующем проекте и в статусе его процесса, иначе отказ со списком.
func checkTasksPlaced(ctx context.Context, tx *sql.Tx) error {
	noProject, err := intList(ctx, tx, `SELECT t.id FROM tasks t WHERE NOT EXISTS (SELECT 1 FROM projects p WHERE p.key = t.project) ORDER BY t.id LIMIT 20`)
	if err != nil {
		return err
	}
	if len(noProject) > 0 {
		return fmt.Errorf("миграция №31 отказана: есть задачи без проекта или в несуществующем проекте (первые id: %v) — "+
			"исправьте их вручную и повторите; база не тронута", noProject)
	}
	noStatus, err := intList(ctx, tx, `SELECT t.id FROM tasks t WHERE NOT EXISTS (SELECT 1 FROM projects p
		JOIN workflow_statuses ws ON ws.workflow_id = p.workflow_id AND ws.key = t.status WHERE p.key = t.project) ORDER BY t.id LIMIT 20`)
	if err != nil {
		return err
	}
	if len(noStatus) > 0 {
		return fmt.Errorf("миграция №31 отказана: есть задачи в статусе, которого нет в процессе их проекта (первые id: %v) — "+
			"исправьте их вручную и повторите; база не тронута", noStatus)
	}
	return nil
}

// tasksTable — tasks без текстового статуса: status_id NOT NULL с внешним ключом, project NOT NULL → projects(key).
const tasksTable = `CREATE TABLE tasks_new (
		id          INTEGER PRIMARY KEY,
		title       TEXT NOT NULL CHECK (length(trim(title)) BETWEEN 1 AND 200),
		description TEXT NOT NULL DEFAULT '' CHECK (length(CAST(description AS BLOB)) <= 65536),
		status_id   INTEGER NOT NULL REFERENCES workflow_statuses(id),
		project     TEXT NOT NULL REFERENCES projects(key) ON DELETE RESTRICT,
		priority    INTEGER NOT NULL DEFAULT 2 CHECK (priority BETWEEN 0 AND 3),
		assignee    TEXT NOT NULL DEFAULT '',
		refs        TEXT NOT NULL DEFAULT '' CHECK (length(CAST(refs AS BLOB)) <= 65536),
		due         TEXT CHECK (due IS NULL OR date(due) IS due),
		points      INTEGER CHECK (points IS NULL OR points IN (1, 2, 3, 5, 8, 13)),
		hours       REAL CHECK (hours IS NULL OR hours > 0),
		value       INTEGER CHECK (value IS NULL OR value BETWEEN 1 AND 5),
		rank        TEXT NOT NULL UNIQUE CHECK (rank <> '' AND rank NOT GLOB '*0' AND rank NOT GLOB '*[^0-9a-z]*'),
		search      TEXT NOT NULL DEFAULT '',
		created_at  TEXT NOT NULL,
		updated_at  TEXT NOT NULL,
		done_at     TEXT,
		type        TEXT NOT NULL DEFAULT 'task' CHECK (type IN ('task', 'bug', 'story', 'epic', 'subtask')),
		seq         INTEGER CHECK (seq IS NULL OR seq > 0),
		fix_version INTEGER REFERENCES versions(id) ON DELETE SET NULL,
		sprint      INTEGER REFERENCES sprints(id) ON DELETE SET NULL,
		remaining_min INTEGER CHECK (remaining_min IS NULL OR remaining_min BETWEEN 0 AND 600000),
		start_date  TEXT CHECK (start_date IS NULL OR date(start_date) IS start_date),
		custom      TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(custom))
	)`

// taskTails — индексы и триггеры, которые теряются вместе со старой таблицей (кроме пяти временных триггеров статуса и
// проекта, ради которых пересборка и делалась).
var taskTails = []string{
	`CREATE INDEX tasks_fix_version ON tasks(fix_version)`,
	`CREATE INDEX tasks_project ON tasks(project)`,
	`CREATE UNIQUE INDEX tasks_project_seq ON tasks(project, seq) WHERE seq IS NOT NULL`,
	`CREATE INDEX tasks_sprint ON tasks(sprint)`,
	`CREATE INDEX tasks_status_id ON tasks(status_id)`,
	`CREATE INDEX tasks_type ON tasks(type)`,
	`CREATE TRIGGER flow_rev_task_ins AFTER INSERT ON tasks BEGIN UPDATE flow_rev SET n = n + 1; END`,
	`CREATE TRIGGER flow_rev_task_del AFTER DELETE ON tasks BEGIN UPDATE flow_rev SET n = n + 1; END`,
	`CREATE TRIGGER flow_rev_task_upd AFTER UPDATE OF status_id, project, points ON tasks
		WHEN NEW.status_id IS NOT OLD.status_id OR NEW.project IS NOT OLD.project OR NEW.points IS NOT OLD.points BEGIN
		UPDATE flow_rev SET n = n + 1;
	END`,
	`CREATE TRIGGER tasks_start_due_ins BEFORE INSERT ON tasks
		WHEN NEW.start_date IS NOT NULL AND NEW.due IS NOT NULL AND NEW.start_date > NEW.due BEGIN
		SELECT RAISE(ABORT, 'начало позже срока');
	END`,
	`CREATE TRIGGER tasks_start_due_upd BEFORE UPDATE OF start_date, due ON tasks
		WHEN NEW.start_date IS NOT NULL AND NEW.due IS NOT NULL AND NEW.start_date > NEW.due BEGIN
		SELECT RAISE(ABORT, 'начало позже срока');
	END`,
	`CREATE TRIGGER tasks_version_insert BEFORE INSERT ON tasks
		WHEN NEW.fix_version IS NOT NULL AND NOT EXISTS (SELECT 1 FROM versions WHERE id = NEW.fix_version AND project = NEW.project)
		BEGIN SELECT RAISE(ABORT, 'версия задачи — из другого проекта'); END`,
	`CREATE TRIGGER tasks_version_update BEFORE UPDATE OF fix_version, project ON tasks
		WHEN NEW.fix_version IS NOT NULL AND NOT EXISTS (SELECT 1 FROM versions WHERE id = NEW.fix_version AND project = NEW.project)
		BEGIN SELECT RAISE(ABORT, 'версия задачи — из другого проекта'); END`,
	`CREATE TRIGGER watch_assignee_ins AFTER INSERT ON tasks WHEN NEW.assignee <> '' BEGIN
		INSERT OR IGNORE INTO watchers(task_id, who, since) VALUES (NEW.id, NEW.assignee, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'));
	END`,
	`CREATE TRIGGER watch_assignee_upd AFTER UPDATE OF assignee ON tasks
		WHEN NEW.assignee <> '' AND NEW.assignee IS NOT OLD.assignee BEGIN
		INSERT OR IGNORE INTO watchers(task_id, who, since) VALUES (NEW.id, NEW.assignee, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'));
	END`,
	`CREATE TRIGGER projects_delete BEFORE DELETE ON projects
		WHEN EXISTS (SELECT 1 FROM tasks WHERE project = OLD.key)
		BEGIN SELECT RAISE(ABORT, 'в проекте есть задачи'); END`,
}

const taskCopyCols = `id, title, description, project, priority, assignee, refs, due, points, hours, value, rank, search,
	created_at, updated_at, done_at, type, seq, fix_version, sprint, remaining_min, start_date, custom`

// dropTaskStatusSQL — миграция №32: пересборка tasks без текстового статуса (create new → copy → drop → rename).
// Представления и триггеры, ссылающиеся на tasks, мешают переименованию (SQLite разбирает всю схему), поэтому снимаются
// и пересоздаются. Повторный накат безвреден: копируются только столбцы новой таблицы.
var dropTaskStatusSQL = strings.Join(append(append([]string{
	`DROP VIEW IF EXISTS sprint_members`,
	`DROP VIEW IF EXISTS task_state`,
	`DROP TRIGGER IF EXISTS projects_delete`,
	`DROP TRIGGER IF EXISTS projects_status_ids`,
	`DROP TRIGGER IF EXISTS tasks_project_insert`,
	`DROP TRIGGER IF EXISTS tasks_project_update`,
	`DROP TRIGGER IF EXISTS tasks_status_id_ins`,
	`DROP TRIGGER IF EXISTS tasks_status_id_upd`,
	`DROP TABLE IF EXISTS tasks_new`,
	tasksTable,
	`INSERT INTO tasks_new(status_id, ` + taskCopyCols + `) SELECT status_id, ` + taskCopyCols + ` FROM tasks ORDER BY id`,
	`DROP TABLE tasks`,
	`ALTER TABLE tasks_new RENAME TO tasks`,
}, taskTails...), taskStateView, sprintMembersView), ";\n")

// checkTasksStatusPlaced — после пересборки каждая задача в статусе процесса своего проекта, иначе отказ со списком
// (транзакция откатывается, база остаётся на v31).
func checkTasksStatusPlaced(ctx context.Context, tx *sql.Tx) error {
	bad, err := intList(ctx, tx, `SELECT t.id FROM tasks t WHERE NOT EXISTS (SELECT 1 FROM projects p
		JOIN workflow_statuses ws ON ws.workflow_id = p.workflow_id AND ws.id = t.status_id WHERE p.key = t.project) ORDER BY t.id LIMIT 20`)
	if err != nil {
		return err
	}
	if len(bad) > 0 {
		return fmt.Errorf("миграция №32 отказана: есть задачи без статуса из процесса их проекта (первые id: %v) — "+
			"исправьте их вручную и повторите; база не тронута", bad)
	}
	return nil
}

// Миграция журнала задач и журнала настроек: статус в аргументах записи — номером. Процесс берётся из записи, а если
// процесса в записи не было — из проекта задачи на момент миграции. Статус, которого
// нигде нет, остаётся прежним (ключ и подпись в записи целы) с пометкой "u":1. Повторный запуск ничего не меняет:
// записанное номером пропускается.

// wfStatusAudit — записи настроек, чей первый аргумент — ключ статуса процесса; у removed статуса уже нет,
// заново заведённый с тем же ключом не его.
var wfStatusAudit = []string{"au.wf_status_added", "au.wf_status_renamed", "au.wf_status_cat", "au.wf_status_color",
	"au.wf_status_wip", "au.wf_status_queue"}

type journalIDStats struct {
	Rows, Changed int // записей с аргументами-статусами и из них изменённых
	Args, Done    int // аргументов-статусов всего и переведённых номером
	Left          int // оставлено с пометкой
}

type wfKey struct {
	wf  int64
	key string
}

type statusIndex struct {
	id    map[wfKey]int64  // (процесс, ключ) → номер
	label map[int64]string // номер → подпись сейчас
	wfOf  map[string]int64 // проект → процесс
}

func loadStatusIndex(db migRunner) (*statusIndex, error) {
	ix := &statusIndex{id: map[wfKey]int64{}, label: map[int64]string{}, wfOf: map[string]int64{}}
	rs, err := db.rows(`SELECT id, workflow_id, key, label FROM workflow_statuses`)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		ix.id[wfKey{migInt(r[1]), migStr(r[2])}] = migInt(r[0])
		ix.label[migInt(r[0])] = migStr(r[3])
	}
	ps, err := db.rows(`SELECT key, workflow_id FROM projects`)
	if err != nil {
		return nil, err
	}
	for _, r := range ps {
		ix.wfOf[migStr(r[0])] = migInt(r[1])
	}
	return ix, nil
}

// resolve — номер статуса и процесс, в котором он найден. Записанный процесс — точное указание: нет в нём ключа —
// статус не найден. Без процесса в записи берётся процесс проекта задачи, но только если записанная подпись совпала
// с нынешней: иначе рендер записи изменился бы, а ключ мог принадлежать другому процессу.
func (ix *statusIndex) resolve(wf int64, key, label string, fallback int64) (id, in int64) {
	if wf != 0 {
		id, ok := ix.id[wfKey{wf, key}]
		if ok {
			return id, wf
		}
		return 0, 0
	}
	if id, ok := ix.id[wfKey{fallback, key}]; ok && fallback != 0 && ix.label[id] == label {
		return id, fallback
	}
	return 0, 0
}

func numOf(v any) int64 {
	n, _ := v.(json.Number)
	i, _ := n.Int64()
	return i
}

// convert переписывает статусы в разобранных аргументах на месте; subjectWF — процесс записи настроек,
// taskWF — процесс проекта задачи.
func (ix *statusIndex) convert(v any, subjectWF, taskWF int64, st *journalIDStats, changed *bool) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			ix.convert(e, subjectWF, taskWF, st, changed)
		}
	case map[string]any:
		switch x["$"] {
		case "s":
			st.Args++
			if numOf(x["id"]) != 0 {
				st.Done++
				break
			}
			key, _ := x["k"].(string)
			label, _ := x["l"].(string)
			if id, in := ix.resolve(numOf(x["wf"]), key, label, taskWF); id != 0 {
				x["id"], x["wf"] = id, in
				delete(x, "u")
				st.Done++
				*changed = true
			} else {
				if x["u"] == nil {
					x["u"] = 1
					*changed = true
				}
				st.Left++
			}
		case "m":
			key, _ := x["k"].(string)
			args, _ := x["a"].([]any)
			if slices.Contains(wfStatusAudit, key) && len(args) > 0 && subjectWF != 0 {
				if k, ok := args[0].(string); ok {
					args[0] = ix.statusKeyArg(k, subjectWF, st)
					*changed = true
				}
			}
			ix.convert(args, subjectWF, taskWF, st, changed)
		case "p":
			ix.convert(x["a"], subjectWF, taskWF, st, changed)
		}
	}
}

// statusKeyArg — ключ статуса в записи настроек как аргумент-статус; нет такого — ключ с пометкой.
func (ix *statusIndex) statusKeyArg(key string, wf int64, st *journalIDStats) any {
	st.Args++
	m := map[string]any{"$": "sk", "wf": wf, "k": key}
	if id, ok := ix.id[wfKey{wf, key}]; ok {
		m["id"] = id
		st.Done++
	} else {
		m["u"] = 1
		st.Left++
	}
	return m
}

func journalStatusIDs(db migRunner) (journalIDStats, error) {
	var st journalIDStats
	ix, err := loadStatusIndex(db)
	if err != nil {
		return st, err
	}
	tp, err := db.rows(`SELECT id, COALESCE(project, '') FROM tasks`)
	if err != nil {
		return st, err
	}
	projectOf := make(map[int64]string, len(tp))
	for _, r := range tp {
		projectOf[migInt(r[0])] = migStr(r[1])
	}
	rows, err := db.rows(`SELECT id, task_id, args FROM entries WHERE kind = 'event' AND args LIKE '%"$":"s"%' ORDER BY id`)
	if err != nil {
		return st, err
	}
	for _, r := range rows {
		taskWF := ix.wfOf[projectOf[migInt(r[1])]]
		if err := convertRow(db, ix, &st, false, migInt(r[0]), migStr(r[2]), 0, taskWF); err != nil {
			return st, err
		}
	}
	rows, err = db.rows(`SELECT id, subject, args FROM audit WHERE args LIKE '%au.wf_status_%' ORDER BY id`)
	if err != nil {
		return st, err
	}
	for _, r := range rows {
		var wf int64
		if rest, ok := strings.CutPrefix(migStr(r[1]), "workflow:"); ok {
			wf, _ = strconv.ParseInt(rest, 10, 64)
		}
		if err := convertRow(db, ix, &st, true, migInt(r[0]), migStr(r[2]), wf, 0); err != nil {
			return st, err
		}
	}
	return st, nil
}

func convertRow(db migRunner, ix *statusIndex, st *journalIDStats, audit bool, id int64, raw string, subjectWF, taskWF int64) error {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var args []any
	if err := dec.Decode(&args); err != nil {
		return nil // битые аргументы читаются запасным текстом, как и раньше
	}
	before, changed := st.Args, false
	ix.convert(args, subjectWF, taskWF, st, &changed)
	if st.Args > before {
		st.Rows++
	}
	if !changed {
		return nil
	}
	var b bytes.Buffer
	if err := json.NewEncoder(&b).Encode(args); err != nil {
		return err
	}
	st.Changed++
	out := strings.TrimRight(b.String(), "\n")
	if audit {
		return db.exec(`UPDATE audit SET args = ? WHERE id = ?`, out, id)
	}
	return db.exec(`UPDATE entries SET args = ? WHERE id = ?`, out, id)
}

func logJournalIDs(st journalIDStats) {
	if st.Args == 0 {
		return
	}
	log.Printf("журнал: статусы номером — записей %d, изменено %d; аргументов %d, переведено %d, оставлено с пометкой %d",
		st.Rows, st.Changed, st.Args, st.Done, st.Left)
}

func journalStatusIDsSQLite(ctx context.Context, tx *sql.Tx) error {
	st, err := journalStatusIDs(sqlRunner{ctx, tx})
	if err == nil {
		logJournalIDs(st)
	}
	return err
}
