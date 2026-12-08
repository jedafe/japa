-- 001308_agent_catalog_drift_fixes.down.sql
-- Reverts the catalog corrections: re-enables the JCE analysis rows (they
-- remain dead without handlers — the up migration is the correct end
-- state) and drops the tags property from the content.create schema.

BEGIN;

UPDATE ai_tools
SET is_enabled = true,
    config = config - 'is_blocked',
    updated_at = now()
WHERE name IN (
    'comparison.analyze',
    'comparison.rank',
    'comparison.explain',
    'comparison.recommend_next_step'
);

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties}', (config->'parameters'->'properties') - 'tags', false),
    updated_at = now()
WHERE name = 'content.create';

COMMIT;
