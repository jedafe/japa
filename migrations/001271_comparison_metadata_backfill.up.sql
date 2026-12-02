-- 001271_comparison_metadata_backfill.up.sql
-- §30: comparison is a contents discriminator whose canonical read model is
-- the JCE API. That API joins comparison_content_metadata, so comparison
-- rows written directly through the generic contents pipeline without a
-- metadata row were unreachable end-to-end.
--
-- Missing rows are treated as detailed comparisons: quick comparisons are
-- always minted by the JCE creation service with explicit metadata, while
-- generic/legacy comparison rows belong to the publishable detailed surface.

BEGIN;

INSERT INTO comparison_content_metadata (content_id, depth, config)
SELECT c.id, 'detailed', '{}'::jsonb
FROM contents c
WHERE c.content_type = 'comparison'
  AND NOT EXISTS (
      SELECT 1
      FROM comparison_content_metadata m
      WHERE m.content_id = c.id
  );

COMMIT;
