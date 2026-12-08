-- Restore the former region → subregion scope chain for the countries type.
UPDATE comparison_type_definitions
SET config = jsonb_set(COALESCE(config, '{}'::jsonb), '{scope_chain}', '["region", "subregion"]'::jsonb, true)
WHERE slug = 'countries';
