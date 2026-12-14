-- 001337_comparison_agent_catalog_accuracy.down.sql
-- Restores the stale comparison catalog descriptions for rollback symmetry.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,depth}',
        '{"type":"string","description":"JCE comparison depth: ''quick'' or ''detailed'' (optional; default ''quick'' when item_ref is present)"}'::jsonb,
        false
    ),
    updated_at = now()
WHERE name = 'comparison.create';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,visibility}',
        '{"type":"string","description":"Visibility (default members)"}'::jsonb,
        false
    ),
    updated_at = now()
WHERE name = 'comparison.create';

COMMIT;
