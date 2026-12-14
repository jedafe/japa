-- 001339_campaign_count_schema_parity.up.sql
-- Campaign count catalog parity (§104, 2026-12-14).
--
-- content.campaign.create rejects an omitted/zero count. The seeded schema
-- nevertheless left count out of the required set and advertised a default 1,
-- causing schema-driven MCP callers to plan calls the handler must reject.
-- The upper bound is operational config (campaign.max_count, default 50,
-- hard-capped at 100), not a fixed 50 constant.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,required}',
        '["prompt","count"]'::jsonb,
        false
    ),
    updated_at = now()
WHERE name = 'content.campaign.create';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,count}',
        '{"type":"integer","description":"Number of content pieces to generate (required; maximum is the campaign.max_count setting, default 50 and hard-capped at 100)"}'::jsonb,
        false
    ),
    updated_at = now()
WHERE name = 'content.campaign.create';

COMMIT;
