-- Dictionaries of issue types, priorities and link types: the lists the code checks become rows, and
-- the database refers to them. Idempotent; the whole file is one transaction.

-- Writers wait for the commit instead of meeting the migration half-way (same lock as beginWrite).
SELECT pg_advisory_xact_lock(727502);
-- A long reader (a running copy) must not hold everybody up: the start fails and is tried again.
SET LOCAL lock_timeout = '30s';

CREATE TABLE IF NOT EXISTS issue_types (
	key   text    PRIMARY KEY CHECK (key <> ''),
	name  text    NOT NULL CHECK (name <> ''),
	icon  text    NOT NULL DEFAULT '',
	color text    NOT NULL DEFAULT '' CHECK (color = '' OR color ~ '^#[0-9a-f]{6}$'),
	level integer NOT NULL CHECK (level IN (0, 1, 2)),
	pos   integer NOT NULL
);
CREATE TABLE IF NOT EXISTS priorities (
	id         integer PRIMARY KEY,
	key        text    NOT NULL UNIQUE CHECK (key <> ''),
	name       text    NOT NULL CHECK (name <> ''),
	color      text    NOT NULL DEFAULT '' CHECK (color = '' OR color ~ '^#[0-9a-f]{6}$'),
	pos        integer NOT NULL,
	is_default boolean NOT NULL DEFAULT false,
	aliases    text    NOT NULL DEFAULT '[]' CHECK (aliases::jsonb IS NOT NULL)
);
-- "symmetric" is a reserved word here.
CREATE TABLE IF NOT EXISTS link_types (
	key         text    PRIMARY KEY CHECK (key <> '' AND key <> 'parent'),
	outward     text    NOT NULL CHECK (outward <> ''),
	inward      text    NOT NULL CHECK (inward <> ''),
	"symmetric" boolean NOT NULL DEFAULT false,
	acyclic     boolean NOT NULL DEFAULT false,
	blocking    boolean NOT NULL DEFAULT false,
	no_mutual   boolean NOT NULL DEFAULT false
);
INSERT INTO issue_types(key, name, icon, color, level, pos) VALUES
	('task', 'Task', '<path d="M4 5h6M4 7.5h6M4 10h3.5" fill="none" stroke="#fff" stroke-width="1.5" stroke-linecap="round"/>', '#3d7be6', 1, 0),
	('bug', 'Bug', '<circle cx="7" cy="7" r="3.2" fill="#fff"/>', '#d9443a', 1, 1),
	('story', 'Story', '<path d="M4.5 3.5h5v7.5L7 9.2l-2.5 1.8z" fill="#fff"/>', '#2f9e6a', 1, 2),
	('epic', 'Epic', '<path d="M8 2.5 4 8h3l-1 3.5L10 6H7z" fill="#fff"/>', '#8146d8', 2, 3),
	('subtask', 'Subtask', '<rect x="3" y="3" width="5" height="5" rx="1" fill="none" stroke="#fff" stroke-width="1.3"/><rect x="6" y="6" width="5" height="5" rx="1" fill="#fff"/>', '#3b93cf', 0, 4)
ON CONFLICT DO NOTHING;
INSERT INTO priorities(id, key, name, color, pos, is_default, aliases) VALUES
	(0, 'P0', 'Critical', '#c4262e', 0, false, '["0","critical","критично","критичный"]'),
	(1, 'P1', 'High', '#b45309', 1, false, '["1","high","высокий"]'),
	(2, 'P2', 'Normal', '', 2, true, '["2","normal","обычный"]'),
	(3, 'P3', 'Low', '', 3, false, '["3","low","низкий"]')
ON CONFLICT DO NOTHING;
INSERT INTO link_types(key, outward, inward, "symmetric", acyclic, blocking, no_mutual) VALUES
	('blocks', 'blocks', 'is blocked by', false, true, true, false),
	('relates_to', 'relates to', 'relates to', true, false, false, false),
	('duplicates', 'duplicates', 'is duplicated by', false, false, false, true)
ON CONFLICT DO NOTHING;

-- Rows from older versions or from hand edits: say which and what to do instead of a bare constraint error.
DO $$
DECLARE
	bad text;
BEGIN
	SELECT string_agg(line, '; ' ORDER BY id) INTO bad FROM (
		SELECT t.id, format('issue id %s has type %L and priority %s', t.id, left(t.type, 40), t.priority) AS line FROM tasks t
		WHERE NOT EXISTS (SELECT 1 FROM issue_types d WHERE d.key = t.type)
			OR NOT EXISTS (SELECT 1 FROM priorities p WHERE p.id = t.priority)
		ORDER BY t.id LIMIT 20) x;
	IF bad IS NOT NULL THEN
		RAISE EXCEPTION 'this step changed nothing, but earlier steps of the update may have run, so correct the rows rather than go back to the previous version: some issues have a type or a priority that does not exist (first 20 shown): %. Set tasks.type to one of % and tasks.priority to one of % (for example UPDATE tasks SET type = ''task'' WHERE id = ...), then run the migration again',
			bad, (SELECT string_agg(key, ', ' ORDER BY pos) FROM issue_types), (SELECT string_agg(id::text, ', ' ORDER BY pos) FROM priorities);
	END IF;

	SELECT string_agg(line, '; ' ORDER BY id) INTO bad FROM (
		SELECT l.id, format('link id %s (%s -> %s) has kind %L', l.id, l.src, l.dst, left(l.kind, 40)) AS line FROM task_links l
		WHERE l.kind <> 'parent' AND NOT EXISTS (SELECT 1 FROM link_types d WHERE d.key = l.kind)
		ORDER BY l.id LIMIT 20) x;
	IF bad IS NOT NULL THEN
		RAISE EXCEPTION 'this step changed nothing, but earlier steps of the update may have run, so correct the rows rather than go back to the previous version: some links have a kind that does not exist (first 20 shown): %. Change task_links.kind to parent or one of %, or delete those rows, then run the migration again',
			bad, (SELECT string_agg(key, ', ' ORDER BY key) FROM link_types);
	END IF;
END
$$;

-- parent is the engine's hierarchy, not a row of the dictionary
ALTER TABLE task_links ADD COLUMN IF NOT EXISTS link_type text GENERATED ALWAYS AS (NULLIF(kind, 'parent')) STORED;

DO $$
BEGIN
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'task_links_link_type_fkey' AND conrelid = 'task_links'::regclass) THEN
		ALTER TABLE task_links ADD CONSTRAINT task_links_link_type_fkey FOREIGN KEY (link_type) REFERENCES link_types(key);
	END IF;
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'tasks_type_fkey' AND conrelid = 'tasks'::regclass) THEN
		ALTER TABLE tasks ADD CONSTRAINT tasks_type_fkey FOREIGN KEY (type) REFERENCES issue_types(key);
	END IF;
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'tasks_priority_fkey' AND conrelid = 'tasks'::regclass) THEN
		ALTER TABLE tasks ADD CONSTRAINT tasks_priority_fkey FOREIGN KEY (priority) REFERENCES priorities(id);
	END IF;
END
$$;

-- The fixed list goes only after the references are in place.
ALTER TABLE task_links DROP CONSTRAINT IF EXISTS task_links_kind_check;
DO $$
DECLARE
	left_over text;
BEGIN
	SELECT string_agg(conname, ', ') INTO left_over FROM pg_constraint
		WHERE conrelid = 'task_links'::regclass AND contype = 'c' AND pg_get_constraintdef(oid) LIKE '%duplicates%';
	IF left_over IS NOT NULL THEN
		RAISE EXCEPTION 'this step changed nothing, but earlier steps of the update may have run, so correct the rows rather than go back to the previous version: task_links still has a fixed list of link types (constraint %). Drop it with ALTER TABLE task_links DROP CONSTRAINT, then run the migration again', left_over;
	END IF;
END
$$;
