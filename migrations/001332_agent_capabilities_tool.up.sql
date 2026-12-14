-- 001332_agent_capabilities_tool.up.sql
-- Seed agent.capabilities (§103 capability-introspection amendment,
-- 2026-12-14). The tool lets MCP/agent callers verify their own effective
-- RBAC capabilities — most importantly whether agent.skip_hitl will bypass
-- review — before using identity-sensitive write paths.

BEGIN;

INSERT INTO public.ai_tools (id, name, description, category, config, is_enabled, required_permission, created_at, updated_at)
VALUES
    ('a3320001-0000-4000-8000-000000000001', 'agent.capabilities',
     'Read the caller''s own agent capabilities: user id, whether the caller holds agent.skip_hitl, and an effective-RBAC permission map for requested permission keys (or publishing-safety defaults). Use before identity-sensitive write paths such as content.create_draft, content.campaign.run, and content.regenerate_from_source; exposes only the caller''s own permission state, never secrets or other users.',
     'agent_user',
     '{"handler":"agent.capabilities","is_blocked":false,"parameters":{"type":"object","additionalProperties":false,"properties":{"permission_keys":{"type":"array","maxItems":64,"description":"Optional permission keys to resolve for the caller (at most 64). When omitted, a publishing-safety default set is returned.","items":{"type":"string","maxLength":128}}}},"description":"Read the caller''s own effective RBAC capabilities.","function_name":"agent.capabilities","requires_hitl":false,"reads_user_data":true,"writes_user_data":false,"mcp_annotations":{"read_only_hint":true,"destructive_hint":false,"idempotent_hint":true,"open_world_hint":false}}'::jsonb,
     true, 'agent.use', now(), now())
ON CONFLICT (name) DO UPDATE SET description = EXCLUDED.description, category = EXCLUDED.category, config = EXCLUDED.config, is_enabled = EXCLUDED.is_enabled, required_permission = EXCLUDED.required_permission;

COMMIT;
