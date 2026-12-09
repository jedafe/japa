-- 001319_wiki_parent_cost_fields_deactivate.down.sql
-- Restore the seeded country/state cost-of-living fields to frontend-visible
-- manual-entry schema. Stored cfv rows were never removed by the up migration.

BEGIN;

UPDATE custom_fields f
SET show_in_frontend = true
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
