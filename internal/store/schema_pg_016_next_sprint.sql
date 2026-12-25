-- Миграция №20 схемы Postgres (SQLite №40): отметка «следующий спринт». Идемпотентна.

ALTER TABLE tasks ADD COLUMN IF NOT EXISTS next_sprint integer NOT NULL DEFAULT 0;
