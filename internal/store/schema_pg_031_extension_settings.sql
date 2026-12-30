-- What a project administrator filled in for an extension. It stays while the extension is off or the current version
-- has no such setting.
CREATE TABLE IF NOT EXISTS extension_settings (
	extension text NOT NULL REFERENCES extensions(id) ON DELETE CASCADE,
	project   text NOT NULL REFERENCES projects(key) ON DELETE CASCADE ON UPDATE CASCADE,
	key       text NOT NULL,
	-- JSON
	value     text NOT NULL,
	PRIMARY KEY (extension, project, key)
);
