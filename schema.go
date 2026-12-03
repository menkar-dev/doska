package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// migration — шаг схемы. fkOff — шаг пересобирает таблицы, на которые
// ссылаются внешние ключи: SQLite разрешает это только с выключенными
// foreign_keys (иначе DROP TABLE tasks каскадом снёс бы журнал и теги), а
// выключить их можно только вне транзакции. Перед коммитом такой шаг
// проверяется foreign_key_check.
type migration struct {
	sql   string
	fkOff bool
}

// migrations применяются по порядку; номер применённой лежит в user_version.
// Править уже выпущенную миграцию нельзя — только дописывать новую.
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
		VALUES (1, 'Стандартный', 1, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now'));
	INSERT INTO workflow_statuses (workflow_id, key, label, color, category, pos) VALUES
		(1, 'todo',           'Бэклог',          '#868e96', 'backlog',   0),
		(1, 'in_progress',    'В работе',        '#3b5bdb', 'active',    1),
		(1, 'blocked',        'Заблокирована',   '#c0362c', 'waiting',   2),
		(1, 'waiting_owner',  'Ждёт владельца',  '#b54708', 'waiting',   3),
		(1, 'waiting_device', 'Ждёт устройства', '#7048e8', 'waiting',   4),
		(1, 'done',           'Готово',          '#2b8a3e', 'done',      5),
		(1, 'cancelled',      'Отменена',        '#adb5bd', 'cancelled', 6);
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
}

// ErrNewerSchema — базу записала более новая версия. Старый бинарь её не
// трогает: иначе он писал бы в схему, которой не знает.
var ErrNewerSchema = errors.New("схема базы новее этого бинаря")

func (s *Store) migrate() error {
	ctx := context.Background()
	// Своё соединение на всю миграцию: PRAGMA foreign_keys действует на
	// соединение, и с выключенными ключами оно не должно уйти в общий пул.
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var v int
	if err := conn.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("%w: user_version %d, а этот бинарь знает схемы до №%d — "+
			"обновите taskboard или восстановите базу из снимка этой версии", ErrNewerSchema, v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		if err := applyMigration(ctx, conn, i, migrations[i]); err != nil {
			return fmt.Errorf("№%d: %w", i+1, err)
		}
	}
	return nil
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
	if m.fkOff {
		rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
		if err != nil {
			return err
		}
		bad := rows.Next()
		rows.Close()
		if bad {
			return errors.New("после пересборки таблиц нарушены внешние ключи")
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
		return err
	}
	return tx.Commit()
}

// write выполняет fn в одной транзакции под мьютексом записи. Ошибка fn —
// откат всего, что fn успела сделать.
func (s *Store) write(ctx context.Context, fn func(tx *sql.Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
