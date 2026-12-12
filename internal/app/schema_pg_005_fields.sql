-- Миграция №5 схемы Postgres (DOSKA-153, SQLite №27): описания полей и два поля-чеклиста DoR/DoD.
-- tasks.custom уже есть в базовой схеме. Шаблон, переключатель и режим по проектам лежат в
-- fields.config: {"projects": {"<KEY>": {"enabled", "mode", "items"}}}. Идемпотентна.

CREATE TABLE IF NOT EXISTS fields (
	key         text        PRIMARY KEY,
	name        text        NOT NULL,
	type        text        NOT NULL,
	config      jsonb       NOT NULL DEFAULT '{}',
	archived_at timestamptz
);

INSERT INTO fields(key, name, type, config) VALUES
	('cf_dor', 'Ready', 'checklist', '{"projects":{}}'),
	('cf_dod', 'Done', 'checklist', '{"projects":{}}')
ON CONFLICT (key) DO NOTHING;
