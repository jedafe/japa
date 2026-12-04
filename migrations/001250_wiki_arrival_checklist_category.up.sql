-- 001250_wiki_arrival_checklist_category.up.sql
-- §92 ↔ §80 surface conformance: backfill the Settling In wiki page for
-- existing country spaces (tool-surface-fit-matrix.md — §92 is wiki-fit).
--
-- REVISED after first real-database verification: the country wiki type
-- ALREADY carries the settling_in category — slug 'settling-in', label
-- 'Settling In', position 22, group wiki_country_settling_in with structured
-- fields (first_week_checklist, sim_card_note, bank_setup_note, …) — it was
-- configured on production and snapshotted in 001035. The original draft of
-- this migration re-created the category under a different slug and violated
-- UNIQUE(space_type_id, category); nothing about the category or group needs
-- migrating. What the snapshot cannot guarantee is that every existing
-- country space actually has the page: categories added after wiki
-- activation only reach spaces when the seed fan-out is re-run.
--
-- What remains here is exactly that gap — an idempotent stub-page backfill
-- matching what SeedStubPages would create (slug, title, category verbatim
-- from the category template row). New spaces seed through the standard
-- wiki:seed_stub_pages fan-out regardless.

BEGIN;

INSERT INTO wiki_pages (space_id, slug, title, category, created_by)
SELECT s.id, 'settling-in', 'Settling In', 'settling_in', NULL
FROM spaces s
JOIN space_types st ON st.id = s.space_type_id AND st.slug = 'country'
WHERE s.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM wiki_pages p
      WHERE p.space_id = s.id AND p.slug = 'settling-in'
  );

COMMIT;
