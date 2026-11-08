-- New Studio callers use an idempotency key; legacy callers leave both columns NULL.
ALTER TABLE works ADD COLUMN IF NOT EXISTS client_publish_id UUID;
ALTER TABLE works ADD COLUMN IF NOT EXISTS request_hash TEXT;

-- PostgreSQL permits multiple NULL values, preserving legacy create-on-every-call semantics.
CREATE UNIQUE INDEX IF NOT EXISTS idx_works_publisher_client_publish
    ON works (publisher_user_id, client_publish_id)
    WHERE client_publish_id IS NOT NULL;
