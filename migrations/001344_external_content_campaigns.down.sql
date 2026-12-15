-- 001344_external_content_campaigns.down.sql
-- Reverse the external-campaign schema amendment. The two legacy FKs are
-- restored NOT VALID: rows written while the polymorphic contract was live
-- may validly reference ai_hitl_reviews or non-contents target tables, and
-- the down migration must not rewrite or delete operational metadata just to
-- satisfy the older inaccurate constraints. New writes are constrained again
-- after the migration, matching the pre-up shape as closely as possible
-- without data loss.

-- Remove the agent-tool catalog rows added by the up migration.
DELETE FROM public.ai_tools
WHERE name IN (
    'content.campaign.list',
    'content.campaign.get',
    'content.campaign.create_external',
    'content.campaign.attach_external'
);

ALTER TABLE public.content_campaign_items
    ADD CONSTRAINT content_campaign_items_review_id_fkey
    FOREIGN KEY (review_id) REFERENCES public.content_reviews(id) NOT VALID;

ALTER TABLE public.content_campaign_items
    ADD CONSTRAINT content_campaign_items_content_id_fkey
    FOREIGN KEY (content_id) REFERENCES public.contents(id) NOT VALID;

ALTER TABLE public.content_campaign_items
    DROP COLUMN IF EXISTS target_table;

ALTER TABLE public.content_campaigns
    DROP CONSTRAINT IF EXISTS content_campaigns_execution_mode_check;

ALTER TABLE public.content_campaigns
    DROP COLUMN IF EXISTS external_executor;

ALTER TABLE public.content_campaigns
    DROP COLUMN IF EXISTS execution_mode;
