-- +migrate NoTransaction
-- §80 Topics amendment: topic page listings filter wiki_pages by
-- (category, is_active, deleted_at IS NULL) across all spaces.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_wiki_pages_category_active
    ON wiki_pages (category)
    WHERE is_active = true AND deleted_at IS NULL;

-- CREATE INDEX CONCURRENTLY can leave an invalid index if interrupted.
-- IF NOT EXISTS alone would mistake that leftover for a successful retry and
-- record the migration without the scan benefit, so fail loudly instead;
-- drop the invalid leftover with DROP INDEX CONCURRENTLY before retrying.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM pg_class c
        JOIN pg_index i ON i.indexrelid = c.oid
        JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE n.nspname = current_schema()
          AND c.relname = 'idx_wiki_pages_category_active'
          AND NOT i.indisvalid
    ) THEN
        RAISE EXCEPTION 'invalid leftover category index; drop it with DROP INDEX CONCURRENTLY and retry migration 001296';
    END IF;
END $$;
