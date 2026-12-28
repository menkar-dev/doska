-- Strict link next to the text assignee. Only a change of the text links: a later user inherits nothing.
ALTER TABLE tasks ADD COLUMN assignee_id bigint REFERENCES users(id) ON DELETE SET NULL;
CREATE INDEX tasks_assignee_id ON tasks (assignee_id);
UPDATE tasks SET assignee_id = (SELECT id FROM users WHERE author = tasks.assignee) WHERE assignee <> '';

CREATE OR REPLACE FUNCTION tasks_assignee_link() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	IF TG_OP = 'UPDATE' THEN
		IF NEW.assignee IS NOT DISTINCT FROM OLD.assignee THEN
			RETURN NEW;
		END IF;
	END IF;
	NEW.assignee_id := (SELECT id FROM users WHERE author = NEW.assignee);
	RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS assignee_link ON tasks;
CREATE TRIGGER assignee_link BEFORE INSERT OR UPDATE OF assignee ON tasks
	FOR EACH ROW EXECUTE FUNCTION tasks_assignee_link();
