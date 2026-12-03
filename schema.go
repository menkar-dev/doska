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
