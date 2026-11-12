package pgrepo

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS works (
		work_id UUID PRIMARY KEY,
		publisher_user_id TEXT NOT NULL,
		title TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		artifacts JSONB NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now()
	)`,
	`ALTER TABLE works ADD COLUMN IF NOT EXISTS client_publish_id UUID`,
	`ALTER TABLE works ADD COLUMN IF NOT EXISTS request_hash TEXT`,
	`ALTER TABLE works ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ`,
	`UPDATE works SET updated_at = created_at WHERE updated_at IS NULL`,
	`ALTER TABLE works ALTER COLUMN updated_at SET DEFAULT now()`,
	`ALTER TABLE works ALTER COLUMN updated_at SET NOT NULL`,
	`ALTER TABLE works ADD COLUMN IF NOT EXISTS category TEXT`,
	`ALTER TABLE works ADD COLUMN IF NOT EXISTS support TEXT`,
	`ALTER TABLE works ADD COLUMN IF NOT EXISTS source_attribution JSONB`,
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'works_category_check' AND conrelid = 'works'::regclass) THEN
			ALTER TABLE works ADD CONSTRAINT works_category_check
				CHECK (category IS NULL OR category IN ('nameplate', 'pattern', 'glass', 'furniture'));
		END IF;
	END $$`,
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'works_support_check' AND conrelid = 'works'::regclass) THEN
			ALTER TABLE works ADD CONSTRAINT works_support_check
				CHECK (support IS NULL OR support IN ('editable', 'inspiration'));
		END IF;
	END $$`,
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'works_source_attribution_check' AND conrelid = 'works'::regclass) THEN
			ALTER TABLE works ADD CONSTRAINT works_source_attribution_check
				CHECK (source_attribution IS NULL OR jsonb_typeof(source_attribution) = 'object');
		END IF;
	END $$`,
	`CREATE INDEX IF NOT EXISTS idx_works_publisher ON works (publisher_user_id)`,
	`CREATE INDEX IF NOT EXISTS idx_works_created_at ON works (created_at DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_works_browse_metadata
		ON works (category, support, created_at DESC, work_id DESC)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_works_publisher_client_publish
		ON works (publisher_user_id, client_publish_id)
		WHERE client_publish_id IS NOT NULL`,
}

// Migrate applies additive, idempotent schema changes before the service starts.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	for _, statement := range schemaStatements {
		if _, err := pool.Exec(ctx, statement); err != nil {
			return fmt.Errorf("migrate community schema: %w", err)
		}
	}
	return nil
}
