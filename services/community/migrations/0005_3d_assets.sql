-- Reusable GLB/glTF source assets are distinct from editable Studio projects and image-only inspiration.
ALTER TABLE works DROP CONSTRAINT IF EXISTS works_category_check;
ALTER TABLE works ADD CONSTRAINT works_category_check
    CHECK (category IS NULL OR category IN (
        'nameplate', 'pattern', 'glass', 'furniture', 'toy', 'figurine', 'decor'
    ));

ALTER TABLE works DROP CONSTRAINT IF EXISTS works_support_check;
ALTER TABLE works ADD CONSTRAINT works_support_check
    CHECK (support IS NULL OR support IN ('editable', 'inspiration', 'asset'));
