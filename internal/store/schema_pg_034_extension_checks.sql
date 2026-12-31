-- The tables of doska.validate as they were read at installing, so that a change asks them without the script. Empty for
-- a version installed before: such a package has none.
ALTER TABLE extension_versions ADD COLUMN IF NOT EXISTS checks text NOT NULL DEFAULT '';
