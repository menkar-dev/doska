-- Миграция №3 схемы Postgres (DOSKA-126, часть «c»): текстовый поиск через pg_trgm.
-- Условие «содержит» (JQL text/title/description ~ и поиск ?q=) — LIKE по нижнему регистру на обоих бэкендах
-- (store.go, textMatch) — под него и триграммные GIN-индексы: подстрока любой длины от трёх символов
-- находится по индексу, короче — последовательным чтением, ответ тот же.
--
-- ТРЕБОВАНИЕ К БАЗЕ: UTF-8 и ctype, знающий кириллицу (en_US.utf8, C.UTF-8; в compose — ICU + ctype контейнера).
-- При LC_CTYPE C pg_trgm не видит букв в многобайтовых символах и триграмм из кириллицы не строит: ответы
-- верные (условие перепроверяется по строке), но GIN для русского текста бесполезен — поиск идёт последовательным
-- чтением. Миграция этого не ловит (ASCII работает), OpenPG пишет предупреждение в лог (pgTextCheck).
-- Идемпотентна (IF NOT EXISTS, CREATE OR REPLACE).
--
-- pg_trgm — «доверенное» расширение (с PG 13): ставит владелец базы (право CREATE на базу), суперпользователь не нужен.

CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- ulower нужен Юникод: «Вложения» должно находиться по «вложения». lower() в Postgres понижает
-- кириллицу по локали базы, а в базе с локалью C (и по умолчанию в некоторых образах) — только ASCII.
-- Поэтому проверяем на деле: если lower() по умолчанию кириллицу понижает — оставляем (поведение
-- совпадает с Go strings.ToLower, которым понижены search и значение запроса; у libc lower() посимвольный,
-- у ICU — полное отображение с контекстом (конечная сигма ς, İ), там возможны расхождения для греческого и
-- турецкого), иначе подставляем ICU-сортировку, а если нет и её — миграция падает, не оставляя
-- поиск, который молча расходится с SQLite.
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

-- search — готовый нижний регистр (его понижает код при записи), title/description — через ulower, как в запросе:
-- индекс по выражению подхватывается только при точном совпадении выражения.
CREATE INDEX IF NOT EXISTS tasks_search_trgm ON tasks USING gin (search gin_trgm_ops);
CREATE INDEX IF NOT EXISTS tasks_title_trgm ON tasks USING gin (ulower(title) gin_trgm_ops);
CREATE INDEX IF NOT EXISTS tasks_description_trgm ON tasks USING gin (ulower(description) gin_trgm_ops);
