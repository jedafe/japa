-- +migrate NoTransaction
-- §14/§29: one non-deleted review per author per product. The JSONB key is
-- normalized for comparison so harmless case/whitespace variation cannot
-- bypass the invariant. Product-unassigned drafts are outside the index:
-- they are not yet reviews of an entity, and publish validation requires a
-- product before they can go live.
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS idx_contents_review_author_product_unique
    ON contents (author_id, (btrim(lower(field_values ->> 'product_id'))))
    WHERE content_type = 'review'
      AND deleted_at IS NULL
      AND btrim(COALESCE(field_values ->> 'product_id', '')) <> '';

-- CREATE INDEX CONCURRENTLY can leave an invalid index if interrupted.
-- IF NOT EXISTS alone would mistake that leftover for a successful retry and
-- record the migration without uniqueness enforcement, so fail loudly instead;
-- drop the invalid leftover with DROP INDEX CONCURRENTLY before retrying.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM pg_class c
        JOIN pg_index i ON i.indexrelid = c.oid
        JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE n.nspname = current_schema()
          AND c.relname = 'idx_contents_review_author_product_unique'
          AND NOT i.indisvalid
    ) THEN
        RAISE EXCEPTION 'invalid leftover unique review index; drop it with DROP INDEX CONCURRENTLY and retry migration 001290';
    END IF;
END $$;
