-- 001310_publishing_helper_tools.up.sql
-- publishing.preflight + publishing.verify — deterministic read-only
-- publishing helpers (§103 "Deterministic Publishing Helper Tools").

BEGIN;

INSERT INTO public.ai_tools (id, name, description, category, config, is_enabled, required_permission, created_at, updated_at)
VALUES
    ('a3100001-0000-4000-8000-000000000001', 'publishing.preflight',
     'Pre-write dedupe and risk assessment for content publishing: searches for existing content matching the proposed title, applies the same high-stakes gate the write path uses, and recommends the correct creation tool.',
     'agent_content',
     '{"handler":"PublishingPreflight","is_blocked":false,"parameters":{"type":"object","required":["title"],"properties":{"title":{"type":"string","description":"Proposed content title"},"content_type":{"type":"string","description":"Optional content type filter (article, guide, question, ...) "},"geo_space_id":{"type":"string","description":"Optional space UUID to scope the duplicate search"},"guide_category":{"type":"string","description":"Guide category — input to the high-stakes HITL gate"},"tags":{"type":"array","items":{"type":"string"},"description":"Topic tags — input to the high-stakes HITL gate"}}},"description":"Assess a proposed content publish before writing: duplicates, high-stakes HITL outcome, recommended path.","function_name":"publishing.preflight","requires_hitl":false,"reads_user_data":true,"writes_user_data":false}'::jsonb,
     true, NULL, now(), now()),
    ('a3100001-0000-4000-8000-000000000002', 'publishing.verify',
     'Post-write read-back verification for a content row: reports live state, visibility, body presence, field values, and every machine-checkable defect.',
     'agent_content',
     '{"handler":"PublishingVerify","is_blocked":false,"parameters":{"type":"object","required":["content_id"],"properties":{"content_id":{"type":"string","description":"Content UUID to verify"}}},"description":"Read back a content row and verify its publish state.","function_name":"publishing.verify","requires_hitl":false,"reads_user_data":true,"writes_user_data":false}'::jsonb,
     true, NULL, now(), now())
ON CONFLICT (name) DO NOTHING;

COMMIT;
