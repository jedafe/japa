-- 001338_release_sort_order_schema.down.sql
-- Removes the sort_order schema exposure for rollback symmetry.

BEGIN;

UPDATE ai_tools
SET config = config #- '{parameters,properties,sort_order}',
    updated_at = now()
WHERE name IN ('roadmap.release.create', 'roadmap.release.update');

COMMIT;
