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
