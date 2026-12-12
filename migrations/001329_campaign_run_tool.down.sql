-- 001329_campaign_run_tool.down.sql

BEGIN;

DELETE FROM public.ai_tools WHERE name = 'content.campaign.run';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,content_type,description}',
        '"Optional content type (blog, story, guide, discussion, reply); omit to let the planner infer mixed types"'::jsonb,
        true
    ),
    updated_at = now()
WHERE name = 'content.campaign.create';

COMMIT;
