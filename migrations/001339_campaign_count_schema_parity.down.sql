-- 001339_campaign_count_schema_parity.down.sql
-- Restores the stale campaign count schema for rollback symmetry.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,required}',
        '["prompt"]'::jsonb,
        false
    ),
    updated_at = now()
WHERE name = 'content.campaign.create';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,count}',
        '{"type":"integer","description":"Number of content pieces to generate (1-50, default 1)"}'::jsonb,
        false
    ),
    updated_at = now()
WHERE name = 'content.campaign.create';

COMMIT;
