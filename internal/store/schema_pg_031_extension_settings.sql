-- Settings stay while the extension is off or its current version lacks them.
CREATE TABLE IF NOT EXISTS extension_settings (
	extension text NOT NULL REFERENCES extensions(id) ON DELETE CASCADE,
	project   text NOT NULL REFERENCES projects(key) ON DELETE CASCADE ON UPDATE CASCADE,
	key       text NOT NULL,
	-- JSON
	value     text NOT NULL,
	PRIMARY KEY (extension, project, key)
);
