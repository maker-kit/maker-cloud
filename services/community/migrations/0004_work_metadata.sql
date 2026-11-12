ALTER TABLE works ADD COLUMN IF NOT EXISTS category TEXT;
ALTER TABLE works ADD COLUMN IF NOT EXISTS support TEXT;
ALTER TABLE works ADD COLUMN IF NOT EXISTS source_attribution JSONB;

DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'works_category_check' AND conrelid = 'works'::regclass) THEN
        ALTER TABLE works ADD CONSTRAINT works_category_check
            CHECK (category IS NULL OR category IN ('nameplate', 'pattern', 'glass', 'furniture'));
    END IF;
END $$;

DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'works_support_check' AND conrelid = 'works'::regclass) THEN
        ALTER TABLE works ADD CONSTRAINT works_support_check
            CHECK (support IS NULL OR support IN ('editable', 'inspiration'));
    END IF;
END $$;

DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'works_source_attribution_check' AND conrelid = 'works'::regclass) THEN
        ALTER TABLE works ADD CONSTRAINT works_source_attribution_check
            CHECK (source_attribution IS NULL OR jsonb_typeof(source_attribution) = 'object');
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_works_browse_metadata
    ON works (category, support, created_at DESC, work_id DESC);
