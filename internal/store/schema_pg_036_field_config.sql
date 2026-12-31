-- Which fields an issue of a project and type shows and asks for; '' is any project or type. Idempotent.

CREATE TABLE IF NOT EXISTS field_config (
	project    text    NOT NULL DEFAULT '',
	issue_type text    NOT NULL DEFAULT '',
	field      text    NOT NULL,
	on_create  boolean NOT NULL,
	on_view    boolean NOT NULL,
	required   boolean NOT NULL DEFAULT false,
	pos        integer NOT NULL DEFAULT 0,
	PRIMARY KEY (project, issue_type, field)
);
