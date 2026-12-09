-- 001320_wiki_region_cost_fields_deactivate.up.sql
-- §80 rollup contract follow-up to 001319: region Cost of Living pages are
-- also read-time rollups of their city descendants. The seeded exp_*/qf_*
-- fields duplicate that rollup as manually editable schema, so retire them
-- from frontend/wiki reads without deleting field definitions or cfv rows.
--
-- Ref: .jeos/sections/80-destination-wiki.md

BEGIN;

UPDATE custom_fields f
SET show_in_frontend = false
FROM custom_field_groups g
WHERE f.group_id = g.id
  AND g.slug = 'wiki_region_cost_of_living'
  AND f.key IN (
    'exp_accommodation',
    'exp_food',
    'exp_transportation',
    'exp_utilities',
    'exp_internet',
    'exp_mobile',
    'exp_entertainment',
    'exp_health',
    'qf_monthly_range',
    'qf_best_for'
  );

COMMIT;
