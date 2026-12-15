-- 001344_external_content_campaigns.up.sql
-- First-class host-executed campaigns (specs/2026-12-15-external-content-campaigns.md).
--
-- Schema half:
--   * content_campaigns gains execution_mode + external_executor so the row
--     distinguishes server-generated Studio execution from external-agent
--     execution and carries executor audit metadata.
--   * content_campaign_items gains target_table. content_id is the same kind
--     of polymorphic target id as ai_hitl_reviews.content_id, not always a
--     contents.id.
--   * the legacy single-table FKs on content_id and review_id are dropped.
--     They contradict the shipped ADR-076 polymorphic target model and the
--     current ai_hitl_reviews queue; write-path validation owns referential
--     correctness, as it already does for studio_jobs.draft_content_id.

ALTER TABLE public.content_campaigns
    ADD COLUMN IF NOT EXISTS execution_mode text NOT NULL DEFAULT 'studio';

ALTER TABLE public.content_campaigns
    ADD COLUMN IF NOT EXISTS external_executor text;

ALTER TABLE public.content_campaigns
    DROP CONSTRAINT IF EXISTS content_campaigns_execution_mode_check;

ALTER TABLE public.content_campaigns
    ADD CONSTRAINT content_campaigns_execution_mode_check
    CHECK (execution_mode IN ('studio', 'external')) NOT VALID;

ALTER TABLE public.content_campaigns
    VALIDATE CONSTRAINT content_campaigns_execution_mode_check;

ALTER TABLE public.content_campaign_items
    ADD COLUMN IF NOT EXISTS target_table text;

-- Every pre-existing linked target was produced before polymorphic routing
-- was representable here and is therefore a contents row.
UPDATE public.content_campaign_items
SET target_table = 'contents'
WHERE content_id IS NOT NULL
  AND target_table IS NULL;

ALTER TABLE public.content_campaign_items
    DROP CONSTRAINT IF EXISTS content_campaign_items_content_id_fkey;

ALTER TABLE public.content_campaign_items
    DROP CONSTRAINT IF EXISTS content_campaign_items_review_id_fkey;

-- Agent/MCP tool catalog rows. Read tools are delegated-read infrastructure;
-- the two external writes are deterministic metadata writes that perform no
-- server-side inference and no publication/approval. Their lane enforcement
-- lives in the MCP credential gate (agent.write.campaigns) while these rows
-- carry the underlying RBAC nodes.
BEGIN;

INSERT INTO public.ai_tools (id, name, description, category, config, is_enabled, required_permission, created_at, updated_at)
VALUES
    ('c3440001-0000-4000-8000-000000000001', 'content.campaign.list',
     'List content campaigns with execution mode, external executor metadata, status, targeting, and timestamps. Read-only campaign discovery for operators and external campaign executors. Does not include item rows; call content.campaign.get for the canonical item/attachment view. Requires campaign.view.',
     'agent_content',
     '{"handler":"content.campaign.list","is_blocked":false,"parameters":{"type":"object","properties":{"status":{"type":"string","enum":["planning","planned","generating","completed","failed","cancelled"],"description":"Optional campaign status filter."},"limit":{"type":"integer","minimum":1,"maximum":100,"default":50,"description":"Maximum campaigns to return. Defaults to 50; capped at 100."},"offset":{"type":"integer","minimum":0,"default":0,"description":"Zero-based pagination offset."}},"additionalProperties":false},"description":"List content campaigns with execution mode, external executor metadata, status, targeting, and timestamps. Read-only campaign discovery for operators and external campaign executors. Does not include item rows; call content.campaign.get for the canonical item/attachment view. Requires campaign.view.","function_name":"content.campaign.list","requires_hitl":false,"reads_user_data":true,"writes_user_data":false,"mcp_annotations":{"read_only_hint":true,"destructive_hint":false,"idempotent_hint":true,"open_world_hint":false}}'::jsonb,
     true, 'campaign.view', now(), now()),
    ('c3440002-0000-4000-8000-000000000002', 'content.campaign.get',
     'Read one content campaign plus every item in sort order. Returns execution_mode, external executor metadata, item ids, persona/type/topic assignments, target_table+content_id polymorphic target linkage, review_id, status, and error_message. This is the canonical verification and resumption read for external campaign execution. Requires campaign.view.',
     'agent_content',
     '{"handler":"content.campaign.get","is_blocked":false,"parameters":{"type":"object","properties":{"campaign_id":{"type":"string","format":"uuid","description":"Campaign UUID returned by content.campaign.create_external or content.campaign.list."}},"required":["campaign_id"],"additionalProperties":false},"description":"Read one content campaign plus every item in sort order. Returns execution_mode, external executor metadata, item ids, persona/type/topic assignments, target_table+content_id polymorphic target linkage, review_id, status, and error_message. This is the canonical verification and resumption read for external campaign execution. Requires campaign.view.","function_name":"content.campaign.get","requires_hitl":false,"reads_user_data":true,"writes_user_data":false,"mcp_annotations":{"read_only_hint":true,"destructive_hint":false,"idempotent_hint":true,"open_world_hint":false}}'::jsonb,
     true, 'campaign.view', now(), now()),
    ('c3440003-0000-4000-8000-000000000003', 'content.campaign.create_external',
     'Atomically import a complete externally planned content campaign as a first-class japa.to campaign. The connected agent host has already done the planning; this tool performs deterministic validation only (count, distinct active personas, known content types, target spaces, and type pinning), creates the campaign in status ''generating'', and creates every item in status ''planned''. It never invokes server-side AI planning, persona auto-provisioning, Studio generation, publication, or review approval. Provision missing personas first through personas.create when the operator has explicitly approved that separate write. Returns the item ids in sort order; those ids are the required attachment handles. Requires campaign.create and the agent.write.campaigns lane for delegated credentials.',
     'agent_content',
     '{"handler":"content.campaign.create_external","is_blocked":false,"parameters":{"type":"object","properties":{"name":{"type":"string","description":"Optional display name. When omitted the server derives a concise name from the prompt."},"prompt":{"type":"string","description":"Operator brief and campaign spine. Required."},"content_type":{"type":"string","description":"Optional type pin; every item must use this exact type when present."},"target_space_id":{"type":"string","format":"uuid","description":"Optional campaign-level default target space UUID."},"target_tags":{"type":"array","items":{"type":"string"},"description":"Optional campaign-level default tags."},"external_executor":{"type":"string","maxLength":128,"description":"Short audit label for the external executor, for example japa-publisher/0.4. Maximum 128 characters."},"items":{"type":"array","minItems":1,"maxItems":100,"items":{"type":"object","properties":{"persona_id":{"type":"string","format":"uuid","description":"Active AI persona UUID assigned to this item. Personas must be distinct across the campaign; provision personas separately before import when needed."},"content_type":{"type":"string","description":"Content type for this item. Must be a valid contents type or a type in the generation type vocabulary. If the campaign-level content_type pin is present, it must match."},"title":{"type":"string","description":"Optional working title for the piece."},"topic_prompt":{"type":"string","description":"Piece-specific angle, factual scope, requirements, and writing instructions supplied by the external planner."},"target_space_id":{"type":"string","format":"uuid","description":"Optional item-level target space UUID overriding the campaign default."},"target_tags":{"type":"array","items":{"type":"string"},"description":"Optional item-level tags."}},"required":["persona_id","content_type","topic_prompt"],"additionalProperties":false},"description":"Complete final host-produced item plan. One persona may appear at most once."},"client_operation_id":{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload \u2014 the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}},"required":["prompt","items"],"additionalProperties":false},"description":"Atomically import a complete externally planned content campaign as a first-class japa.to campaign. The connected agent host has already done the planning; this tool performs deterministic validation only (count, distinct active personas, known content types, target spaces, and type pinning), creates the campaign in status ''generating'', and creates every item in status ''planned''. It never invokes server-side AI planning, persona auto-provisioning, Studio generation, publication, or review approval. Provision missing personas first through personas.create when the operator has explicitly approved that separate write. Returns the item ids in sort order; those ids are the required attachment handles. Requires campaign.create and the agent.write.campaigns lane for delegated credentials.","function_name":"content.campaign.create_external","requires_hitl":false,"reads_user_data":false,"writes_user_data":true,"mcp_annotations":{"read_only_hint":false,"destructive_hint":false,"idempotent_hint":false,"open_world_hint":false}}'::jsonb,
     true, 'campaign.create', now(), now()),
    ('c3440004-0000-4000-8000-000000000004', 'content.campaign.attach_external',
     'Attach one externally produced outcome to one item of an execution_mode=''external'' campaign. This records the outcome of a write that already happened through the appropriate surface tool; it never creates, publishes, approves, or rejects the target. Target-bearing outcomes use target_table+content_id (polymorphic target identity) and optionally review_id. For contents targets the server validates existence, type, persona authorship, and live status; a supplied review must be a matching current ai_hitl_reviews row. Valid statuses: draft_ready, in_review, published, rejected, failed. failed requires error_message and no target/review ids. Success-terminal items reject changed attachments; a failed or rejected item requires retry=true for replacement; cancelled items can never be resurrected. Requires campaign.run and the agent.write.campaigns lane for delegated credentials.',
     'agent_content',
     '{"handler":"content.campaign.attach_external","is_blocked":false,"parameters":{"type":"object","properties":{"campaign_item_id":{"type":"string","format":"uuid","description":"Campaign item UUID returned by content.campaign.create_external or content.campaign.get."},"status":{"type":"string","enum":["draft_ready","in_review","published","rejected","failed"],"description":"Outcome being attached. in_review and rejected require review_id; draft_ready forbids review_id; published may omit review_id for legitimate direct-publish paths."},"target_table":{"type":"string","pattern":"^[a-z][a-z0-9_]{0,62}$","maxLength":63,"description":"Backing table of the target row. Defaults to contents for target-bearing outcomes."},"content_id":{"type":"string","format":"uuid","description":"Polymorphic target row UUID. Despite the legacy field name, this is not necessarily a contents.id when target_table names another table."},"review_id":{"type":"string","format":"uuid","description":"Current ai_hitl_reviews UUID when the target is in or decided by the unified review queue."},"error_message":{"type":"string","maxLength":2000,"description":"Required for status=failed; forbidden for target-bearing outcomes."},"retry":{"type":"boolean","default":false,"description":"Set true only when deliberately replacing a failed or rejected external outcome. Never resurrects items whose error_message is ''cancelled''."},"client_operation_id":{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload \u2014 the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}},"required":["campaign_item_id","status"],"additionalProperties":false},"description":"Attach one externally produced outcome to one item of an execution_mode=''external'' campaign. This records the outcome of a write that already happened through the appropriate surface tool; it never creates, publishes, approves, or rejects the target. Target-bearing outcomes use target_table+content_id (polymorphic target identity) and optionally review_id. For contents targets the server validates existence, type, persona authorship, and live status; a supplied review must be a matching current ai_hitl_reviews row. Valid statuses: draft_ready, in_review, published, rejected, failed. failed requires error_message and no target/review ids. Success-terminal items reject changed attachments; a failed or rejected item requires retry=true for replacement; cancelled items can never be resurrected. Requires campaign.run and the agent.write.campaigns lane for delegated credentials.","function_name":"content.campaign.attach_external","requires_hitl":false,"reads_user_data":false,"writes_user_data":true,"mcp_annotations":{"read_only_hint":false,"destructive_hint":false,"idempotent_hint":false,"open_world_hint":false}}'::jsonb,
     true, 'campaign.run', now(), now())
ON CONFLICT (name) DO UPDATE SET description = EXCLUDED.description, category = EXCLUDED.category, config = EXCLUDED.config, is_enabled = EXCLUDED.is_enabled, required_permission = EXCLUDED.required_permission;

COMMIT;
