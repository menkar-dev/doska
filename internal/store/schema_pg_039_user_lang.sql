-- The language of the interface a person chose; empty: as the browser says.
ALTER TABLE users ADD COLUMN IF NOT EXISTS lang text NOT NULL DEFAULT '';
