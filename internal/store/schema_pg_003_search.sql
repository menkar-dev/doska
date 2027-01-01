-- Text search by substring: trigram GIN indexes over lower case. The database must be UTF-8 with a ctype that
-- knows Cyrillic; with LC_CTYPE C the indexes do not help for it (pgTextCheck warns).
--
-- pg_trgm is a trusted extension since PG 13: the database owner can create it.

CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- ulower must lower Cyrillic as Go strings.ToLower does. The default lower() is kept if it does, else an ICU
-- collation is used, and without one the migration fails.
DO $$
BEGIN
	IF lower('ЖУК Ёё') = 'жук ёё' THEN
		RETURN;
	END IF;
	IF EXISTS (SELECT 1 FROM pg_collation WHERE collname = 'und-x-icu') THEN
		EXECUTE 'CREATE OR REPLACE FUNCTION ulower(text) RETURNS text LANGUAGE sql IMMUTABLE PARALLEL SAFE STRICT '
			|| 'AS ''SELECT lower($1 COLLATE "und-x-icu")''';
		IF ulower('ЖУК Ёё') = 'жук ёё' THEN
			RETURN;
		END IF;
	END IF;
	RAISE EXCEPTION 'lower() не понижает кириллицу: локаль базы % без ICU; создайте базу с UTF-8 локалью (en_US.utf8, C.UTF-8) или соберите Postgres с ICU',
		(SELECT datcollate FROM pg_database WHERE datname = current_database());
END
$$;

-- search is already lower case. An expression index is used only when the query has the same expression.
CREATE INDEX IF NOT EXISTS tasks_search_trgm ON tasks USING gin (search gin_trgm_ops);
CREATE INDEX IF NOT EXISTS tasks_title_trgm ON tasks USING gin (ulower(title) gin_trgm_ops);
CREATE INDEX IF NOT EXISTS tasks_description_trgm ON tasks USING gin (ulower(description) gin_trgm_ops);
