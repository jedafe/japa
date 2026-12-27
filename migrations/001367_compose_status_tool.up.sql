BEGIN;

-- content.compose_status — completion observability for the async
-- composition contract (§103 spec 2026-12-23). Read-only: no lane scoping,
-- ownership-enforced in the handler (creator or studio.view).
INSERT INTO ai_tools (id, name, description, category, config, is_enabled, required_permission, created_at, updated_at)
VALUES
    ('a3670001-0000-4000-8000-000000000001', 'content.compose_status',
     'Check whether a composition job started with content.compose has finished. Returns the pipeline status plus draft_content_id/review_id when generation has completed, or error detail when it failed. The message field tells you exactly what to tell the user — repeat it rather than improvising. USE THIS when the user asks whether their composed article is done; never guess completion.',
     'agent_content',
     '{"handler":"ContentComposeStatus","is_blocked":false,"parameters":{"type":"object","required":["job_id"],"properties":{"job_id":{"type":"string","description":"The job handle returned by content.compose"}},"additionalProperties":false},"description":"Check a composition job''s completion status.","function_name":"content.compose_status","requires_hitl":false,"reads_user_data":false,"writes_user_data":false,"mcp_annotations":{"read_only_hint":true,"destructive_hint":false,"idempotent_hint":true,"open_world_hint":false}}'::jsonb,
     true, 'agent.use', now(), now())
ON CONFLICT (name) DO UPDATE SET description = EXCLUDED.description, category = EXCLUDED.category, config = EXCLUDED.config, is_enabled = EXCLUDED.is_enabled, required_permission = EXCLUDED.required_permission;

COMMIT;
