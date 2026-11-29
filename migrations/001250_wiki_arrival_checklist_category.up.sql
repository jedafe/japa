-- 001250_wiki_arrival_checklist_category.up.sql
-- §92 ↔ §80 surface conformance: the arrival checklist joins the country
-- wiki as a seeded page/category (tool-surface-fit-matrix.md — §92 is
-- wiki-fit; post-arrival settlement knowledge is community fabric). Follows
-- the 000901 part-(c) convention: a dedicated empty field group
-- wiki_country_settling_in scoped to entity_class 'space_type:country',
-- one wiki_type_categories row on the country type, then a direct stub-page
-- backfill for existing active country spaces (the runtime fan-out only
-- covers activation-time seeding; both paths are idempotent on
-- space_id+slug).
--
-- Category token 'settling_in' is the wiki-side topic name; the seed page
-- carries the tool-facing title 'Arrival Checklist' so members recognise
-- the counterpart of the interactive tool.

BEGIN;

-- 1. Dedicated per-type field group (prose-first page — the group starts
--    empty and can accrete structured fields later without a category
--    migration).
INSERT INTO custom_field_groups (name, slug, is_system)
VALUES ('Arrival Checklist (country)', 'wiki_country_settling_in', true)
ON CONFLICT (slug) DO NOTHING;

-- 2. Category template row on the country wiki type. Positions: 000901
--    expanded country to 13 (weather); this takes 14.
INSERT INTO wiki_type_categories (id, space_type_id, slug, category, label, field_group_id, position, is_system)
SELECT gen_random_uuid(), st.id, 'arrival-checklist', 'settling_in', 'Arrival Checklist', g.id, 14, true
FROM space_types st
JOIN custom_field_groups g ON g.slug = 'wiki_country_settling_in'
WHERE st.slug = 'country'
ON CONFLICT (space_type_id, slug) DO NOTHING;

-- 3. Scope the group to the country entity class.
INSERT INTO custom_field_group_assignments (group_id, entity_class, entity_id, position)
SELECT g.id, 'space_type:country', NULL::uuid, 0
FROM custom_field_groups g
WHERE g.slug = 'wiki_country_settling_in'
  AND NOT EXISTS (
      SELECT 1 FROM custom_field_group_assignments a
      WHERE a.group_id = g.id AND a.entity_class = 'space_type:country' AND a.entity_id IS NULL
  );

-- 4. Backfill the stub page for every existing active country space.
--    created_by NULL — system-seeded stub, same as activation-time seeds.
INSERT INTO wiki_pages (space_id, slug, title, category, created_by)
SELECT s.id, 'arrival-checklist', 'Arrival Checklist', 'settling_in', NULL
FROM spaces s
JOIN space_types st ON st.id = s.space_type_id AND st.slug = 'country'
WHERE s.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM wiki_pages p
      WHERE p.space_id = s.id AND p.slug = 'arrival-checklist'
  );

COMMIT;
