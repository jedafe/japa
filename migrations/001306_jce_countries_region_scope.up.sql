-- Countries comparison uses the grouped public region taxonomy directly.
-- The separate raw subregion picker is removed from the type's scope chain.
UPDATE comparison_type_definitions
SET config = jsonb_set(COALESCE(config, '{}'::jsonb), '{scope_chain}', '["region"]'::jsonb, true)
WHERE slug = 'countries';
