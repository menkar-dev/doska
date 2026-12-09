-- Миграция №7 схемы Postgres (DOSKA-165, SQLite №29): событие журнала и аудита — ключ каталога
-- и JSON-аргументы; text остаётся, у прежних записей он и есть содержимое. Идемпотентна.

ALTER TABLE entries ADD COLUMN IF NOT EXISTS key  text;
ALTER TABLE entries ADD COLUMN IF NOT EXISTS args text;
ALTER TABLE audit   ADD COLUMN IF NOT EXISTS key  text;
ALTER TABLE audit   ADD COLUMN IF NOT EXISTS args text;
