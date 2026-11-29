-- 001251_wiki_community_fabric_fields.up.sql
-- §80 informal-fabric amendment: structure the community category's fabric
-- repeaters at all geo levels. gathering_spots is new — the physical venues
-- where diaspora communities actually congregate; community_groups existed
-- since 000883 but with NULL options (freeform repeater) and gains its item
-- schema here. The item schema deliberately omits contact details, meeting
-- times, and membership data — naming-and-linking is fabric, operational
-- org data belongs to the org's own administration surface (ADR-141 split).
-- Permissions follow the 000883 convention: view all, edit every non-guest.
--
-- Pre-existing freeform community_groups values are not rewritten: repeater
-- values are jsonb arrays and older items simply lack the new keys — the
-- item-table renders the columns it knows, and community editors bring rows
-- into shape over time (wiki fabric is living content by design).

BEGIN;

-- 1. gathering_spots — new field at all three geo levels.
INSERT INTO custom_fields (group_id, key, label, field_type, options, position, is_system, show_in_frontend)
SELECT g.id, 'gathering_spots', 'Gathering Spots', 'repeater',
       '{"item_fields":[
           {"key":"name","label":"Name"},
           {"key":"type","label":"Type","type":"select","options":["Restaurant or Food","Place of Worship","Community Center","Shop or Market","Venue or Club","Other"]},
           {"key":"area","label":"Area / Neighborhood"},
           {"key":"community","label":"Community (e.g. Nigerian)"},
           {"key":"note","label":"Note"}
        ]}'::jsonb,
       v.pos, false, true
FROM custom_field_groups g
JOIN (VALUES
    ('wiki_country_community', 5),
    ('wiki_state_community',   4),
    ('wiki_city_community',    5)
) AS v(slug, pos) ON v.slug = g.slug
ON CONFLICT (group_id, key) DO UPDATE SET
    options = EXCLUDED.options;

-- 2. community_groups — backfill the item schema onto the existing
--    unstructured repeater (options was NULL in 000883/001035). DO UPDATE
--    only fills options; position/label/type are untouched.
INSERT INTO custom_fields (group_id, key, label, field_type, options, position, is_system, show_in_frontend)
SELECT g.id, 'community_groups', v.label, 'repeater',
       '{"item_fields":[
           {"key":"name","label":"Name"},
           {"key":"link","label":"Link","type":"url"},
           {"key":"community","label":"Community (e.g. Nigerian)"},
           {"key":"note","label":"Note"}
        ]}'::jsonb,
       v.pos, false, true
FROM custom_field_groups g
JOIN (VALUES
    ('wiki_country_community', 'Community Groups & Forums',  3),
    ('wiki_state_community',   'Community Groups & Forums',  1),
    ('wiki_city_community',    'Community Groups & Meetups', 2)
) AS v(slug, label, pos) ON v.slug = g.slug
ON CONFLICT (group_id, key) DO UPDATE SET
    options = EXCLUDED.options;

-- 3. Permissions — 000883 convention: view all groups, edit non-guest.
--    Covers both the new gathering_spots rows and the restructured
--    community_groups rows (grants are per-field and did not exist for
--    gathering_spots before).
INSERT INTO custom_field_permissions (field_id, user_group_id, can_view, can_edit)
SELECT f.id, ug.id, true, ug.slug <> 'guest'
FROM custom_fields f
JOIN custom_field_groups g ON g.id = f.group_id
CROSS JOIN user_groups ug
WHERE g.slug IN ('wiki_country_community', 'wiki_state_community', 'wiki_city_community')
  AND f.key IN ('gathering_spots', 'community_groups')
ON CONFLICT (field_id, user_group_id) DO NOTHING;

COMMIT;
