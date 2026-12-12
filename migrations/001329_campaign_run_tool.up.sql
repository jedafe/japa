-- 001329_campaign_run_tool.up.sql
-- Seed the content.campaign.run agent tool and correct the content_type
-- token documentation on content.campaign.create (§104 amendments,
-- 2026-12-12).
--
-- The run tool closes the two-phase workflow hole: previously execution was
-- only reachable at creation time (run_immediately) or through the admin
-- REST route, so API clients that needed a review-the-plan step had to
-- create a replacement campaign row — orphaning the original — just to run
-- it. RBAC mirrors the REST route: campaign.run. Lane scoping mirrors
-- ADR-144: absent from every editorial lane, full agent.write only.
--
-- The content_type correction replaces the seed-time tokens (blog, story,
-- guide, discussion, reply) — blog/reply do not exist in the Studio
-- generation catalog; blog_post is the blog type and there is no reply
-- generation type. Pinned types are now validated at creation (ErrInvalid-
-- ContentType in the campaign service), so the description documents the
-- failure mode.

BEGIN;

INSERT INTO public.ai_tools (id, name, description, category, config, is_enabled, required_permission, created_at, updated_at)
VALUES
    ('a3290001-0000-4000-8000-000000000001', 'content.campaign.run',
     'Run a planned content campaign: atomically transitions it to generating, creates the Studio batch and per-item generation jobs, and returns the dispatch summary (batch id + job count). Errors with invalid_status_transition when the campaign is not in planned status — a repeated run never duplicates the batch. Exact retries should carry the original client_operation_id so the executor replays the first response.',
     'agent_content',
     '{"handler":"ContentCampaignRun","is_blocked":false,"parameters":{"type":"object","required":["campaign_id"],"properties":{"campaign_id":{"type":"string","description":"UUID of the planned campaign to run"},"client_operation_id":{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}}},"description":"Run a planned content campaign through the Studio pipeline.","function_name":"content.campaign.run","requires_hitl":false,"reads_user_data":false,"writes_user_data":true,"mcp_annotations":{"read_only_hint":false,"destructive_hint":false,"idempotent_hint":false,"open_world_hint":false}}'::jsonb,
     true, 'campaign.run', now(), now())
ON CONFLICT (name) DO UPDATE SET description = EXCLUDED.description, category = EXCLUDED.category, config = EXCLUDED.config, is_enabled = EXCLUDED.is_enabled, required_permission = EXCLUDED.required_permission;

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,content_type,description}',
        '"Optional content type pinning every piece to one Studio generation type (e.g. blog_post, guide, story, discussion); omit to let the planner infer mixed types. Validated at creation against the Studio content-type catalog — an unknown type fails with invalid_content_type listing the valid types."'::jsonb,
        true
    ),
    updated_at = now()
WHERE name = 'content.campaign.create';

COMMIT;
