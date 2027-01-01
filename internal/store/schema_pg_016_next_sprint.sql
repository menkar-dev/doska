-- The "next sprint" mark. Idempotent.

ALTER TABLE tasks ADD COLUMN IF NOT EXISTS next_sprint integer NOT NULL DEFAULT 0;
