-- 001319_wiki_parent_cost_fields_deactivate.up.sql
-- §80 rollup contract: country/state Cost of Living pages aggregate their
-- city descendants at read time; their own category groups stay empty or
-- reserved for genuinely level-specific fields. The seeded exp_*/qf_* fields
-- duplicate that rollup as manually editable schema, so retire them from
-- frontend/wiki reads while preserving every definition and stored cfv row.
-- show_in_frontend=false is the non-destructive deactivation path: the wiki
-- schema, item tables, suggest-edit form, and rollup value reads all exclude
-- these fields, while admins can still inspect or re-enable them deliberately.
--
-- Ref: .jeos/sections/80-destination-wiki.md

BEGIN;

UPDATE custom_fields f
SET show_in_frontend = false
FROM custom_field_groups g
WHERE f.group_id = g.id
  AND g.slug IN ('wiki_country_cost_of_living', 'wiki_state_cost_of_living')
  AND f.key IN (
    'exp_accommodation',
    'exp_food',
    'exp_transportation',
    'exp_utilities',
    'exp_internet',
    'exp_mobile',
    'exp_entertainment',
    'exp_health',
    'qf_currency',
    'qf_monthly_range',
    'qf_best_for'
  );

COMMIT;
