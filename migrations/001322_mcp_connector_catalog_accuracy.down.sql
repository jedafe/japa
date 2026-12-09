-- 001322_mcp_connector_catalog_accuracy.down.sql
-- Remove the explicit annotations and restore the legacy crs.calculate
-- free-form schema.

BEGIN;

UPDATE ai_tools
SET config = config - 'mcp_annotations',
    updated_at = now()
WHERE name IN ('academy.modules.list', 'academy.modules.create', 'academy.modules.update', 'academy.modules.reorder', 'academy.modules.delete', 'wiki.generate_draft', 'publishing.preflight', 'publishing.verify');

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters}', '{"type":"object","description":"CRS profile \u2014 same JSON contract as POST /crs/calculate","additionalProperties":true}'::jsonb, true),
    updated_at = now()
WHERE name = 'crs.calculate';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,payload,description}', '"Page fields: space_id or space_slug, slug, title, category, optional content (TipTap JSON object or HTML string), summary, position"'::jsonb, true),
    updated_at = now()
WHERE name = 'wiki_page.create';

COMMIT;
