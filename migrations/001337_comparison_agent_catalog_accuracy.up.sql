-- 001337_comparison_agent_catalog_accuracy.up.sql
-- Comparison agent catalog accuracy (§103 amendment, 2026-12-14).
--
-- The advertised visibility description inherited the legacy generic-create
-- default. JCE quick workspaces are always private and detailed JCE matrices
-- default to private drafts; only the no-depth plain-name fallback uses the
-- legacy members default. MCP callers need that distinction because depth
-- determines whether a matrix can ever become a public publishable artifact.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,depth}',
        '{"type":"string","description":"JCE comparison depth: quick or detailed. Pass explicitly — item_ref use without depth defaults to quick, while omitting depth for plain-name items uses the legacy comparison flow. Quick workspaces are private drafts; detailed matrices are publishable."}'::jsonb,
        false
    ),
    updated_at = now()
WHERE name = 'comparison.create';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,visibility}',
        '{"type":"string","description":"Visibility for a detailed JCE comparison. Detailed matrices default to private when omitted; quick workspaces are always private. Only the legacy no-depth fallback defaults to members."}'::jsonb,
        false
    ),
    updated_at = now()
WHERE name = 'comparison.create';

COMMIT;
