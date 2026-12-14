-- 001340_roadmap_item_release_schema.down.sql
-- Removes the release_id schema exposure for rollback symmetry.

BEGIN;

UPDATE ai_tools
SET config = config #- '{parameters,properties,release_id}',
    updated_at = now()
WHERE name IN ('roadmap.item.create', 'roadmap.item.update');

COMMIT;
