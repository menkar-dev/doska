-- Order of field definitions; values live in tasks.custom. Idempotent.

ALTER TABLE fields ADD COLUMN IF NOT EXISTS pos integer NOT NULL DEFAULT 0;
