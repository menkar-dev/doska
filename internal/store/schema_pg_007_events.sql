-- Journal and audit events as a catalog key and JSON arguments; older entries keep only text. Idempotent.

ALTER TABLE entries ADD COLUMN IF NOT EXISTS key  text;
ALTER TABLE entries ADD COLUMN IF NOT EXISTS args text;
ALTER TABLE audit   ADD COLUMN IF NOT EXISTS key  text;
ALTER TABLE audit   ADD COLUMN IF NOT EXISTS args text;
