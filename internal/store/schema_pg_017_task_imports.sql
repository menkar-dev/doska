-- Миграция №21 схемы Postgres (SQLite №42): след импорта задач. Идемпотентна.

CREATE TABLE IF NOT EXISTS task_imports (
	task_id     bigint      PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
	project     text        NOT NULL REFERENCES projects(key) ON DELETE CASCADE,
	source      text        NOT NULL,
	orig_key    text        NOT NULL DEFAULT '',
	orig_id     text        NOT NULL DEFAULT '',
	imported_at timestamptz NOT NULL,
	hashes      text        NOT NULL DEFAULT '{}'
);
CREATE UNIQUE INDEX IF NOT EXISTS task_imports_key ON task_imports (project, source, orig_key) WHERE orig_key <> '';
