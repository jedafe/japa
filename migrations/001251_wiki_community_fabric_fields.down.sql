-- 001251_wiki_community_fabric_fields.down.sql
-- Removes gathering_spots and restores community_groups to its unstructured
-- (NULL options) form. Content-protective: custom_fields hard-deletes cascade
-- to custom_field_values, so a gathering_spots field that has attracted ANY
-- community-contributed value is left in place — the rollback yields the
-- schema but never destroys fabric (same precedent as 001250's revision
-- guard). community_groups values are safe either way: repeater arrays
-- remain valid jsonb with or without an item schema.

BEGIN;

DELETE FROM custom_field_permissions
WHERE field_id IN (
    SELECT f.id FROM custom_fields f
    JOIN custom_field_groups g ON g.id = f.group_id
    WHERE g.slug IN ('wiki_country_community', 'wiki_state_community', 'wiki_city_community')
      AND f.key = 'gathering_spots'
      AND NOT EXISTS (
          SELECT 1 FROM custom_field_values v
          WHERE v.field_id = f.id
      )
);

DELETE FROM custom_fields
WHERE key = 'gathering_spots'
  AND group_id IN (
      SELECT id FROM custom_field_groups
      WHERE slug IN ('wiki_country_community', 'wiki_state_community', 'wiki_city_community')
  )
  AND NOT EXISTS (
      SELECT 1 FROM custom_field_values v
      WHERE v.field_id = custom_fields.id
  );

UPDATE custom_fields SET options = NULL
WHERE key = 'community_groups'
  AND group_id IN (
      SELECT id FROM custom_field_groups
      WHERE slug IN ('wiki_country_community', 'wiki_state_community', 'wiki_city_community')
  );

COMMIT;
