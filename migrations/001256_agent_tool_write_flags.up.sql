-- 001256_agent_tool_write_flags.up.sql
-- Correct writes_user_data on persisted agent-tool catalog rows. The MCP
-- bridge derives connector-directory annotations from this flag (§119); the
-- affected tools mutate platform state but were advertised as read-only.
--
-- content.generate_draft is intentionally unchanged: it generates text only
-- and does not persist a row (the persistent draft tool is content.create_draft).

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(config, '{writes_user_data}', 'true'::jsonb, true),
    updated_at = now()
WHERE name IN (
    'academy.lessons.create',
    'academy.lessons.update',
    'academy.lessons.reorder',
    'academy.tracks.create',
    'academy.tracks.update',
    'custom_field_groups.create',
    'custom_fields.create',
    'custom_fields.update',
    'docs.approve',
    'docs.create',
    'docs.delete',
    'docs.organize',
    'docs.publish',
    'docs.update',
    'menu.create',
    'menu.delete',
    'menu.update',
    'record.update_now',
    'settings.set',
    'spaces.create',
    'spaces.update'
);

COMMIT;
