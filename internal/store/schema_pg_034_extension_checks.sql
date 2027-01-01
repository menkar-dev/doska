-- doska.validate tables as read at installation, so a change needs no script run. Empty for older versions.
ALTER TABLE extension_versions ADD COLUMN IF NOT EXISTS checks text NOT NULL DEFAULT '';
