-- fields.config: {"projects": {"<KEY>": {"enabled", "mode", "items"}}}. Idempotent.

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
