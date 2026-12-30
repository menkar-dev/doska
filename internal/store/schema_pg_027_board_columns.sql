-- The board columns a project chose. No rows means the default board; a status without a row follows its category.
CREATE TABLE IF NOT EXISTS board_columns (
	project text    NOT NULL REFERENCES projects(key) ON DELETE CASCADE,
	status  text    NOT NULL,
	pos     integer NOT NULL,
	shown   boolean NOT NULL,
	PRIMARY KEY (project, status)
);
