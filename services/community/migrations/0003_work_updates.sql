ALTER TABLE works ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ;
UPDATE works SET updated_at = created_at WHERE updated_at IS NULL;
ALTER TABLE works ALTER COLUMN updated_at SET DEFAULT now();
ALTER TABLE works ALTER COLUMN updated_at SET NOT NULL;
