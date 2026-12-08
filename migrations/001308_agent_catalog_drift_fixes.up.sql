-- 001308_agent_catalog_drift_fixes.up.sql
-- Two agent-catalog drift corrections surfaced by the migration-replay
-- contract test (internal/server/agent_catalog_contract_test.go):
--
-- 1. comparison.analyze / comparison.rank / comparison.explain /
--    comparison.recommend_next_step are still seeded enabled, but §30
--    dropped them along with the comparison_score_factors/scores/
--    recommendations tables and the jce.ai_advisor RBAC nodes. They have
--    no registered handler — they advertise in the agent catalog and MCP
--    tools/list, then fail at call time. Disable + block them, matching
--    the 000788 dead-tool precedent.
--
-- 2. content.create schema drift: the handler accepts a top-level `tags`
--    array (merged into field_values; input to the high-stakes HITL gate)
--    but the advertised parameters schema never listed it, so MCP/LLM
--    callers strictly following the schema could not discover it.
--
-- Ref: .jeos/sections/30-generic-comparison-system.md (dropped JCE tooling)
--      .jeos/sections/103-ai-agent-executor.md

BEGIN;

-- ---- 1. Dead JCE analysis tools --------------------------------------------

UPDATE ai_tools
SET is_enabled = false,
    config = config || '{"is_blocked": true}'::jsonb,
    updated_at = now()
WHERE name IN (
    'comparison.analyze',
    'comparison.rank',
    'comparison.explain',
    'comparison.recommend_next_step'
);

-- ---- 2. content.create tags schema ------------------------------------------

UPDATE ai_tools
SET config = jsonb_set(
    config,
    '{parameters,properties,tags}',
    '{"type":"array","items":{"type":"string"},"description":"Topic tags for the content — merged into field_values and used by the high-stakes HITL gate (e.g. immigration-advice, financial-advice)"}'::jsonb,
    true
),
    updated_at = now()
WHERE name = 'content.create';

COMMIT;
