-- 001256_agent_tool_write_flags.down.sql
-- Restore the prior incorrect catalog flags. Kept explicit so the down
-- migration is a true reversal of the fix-forward update.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(config, '{writes_user_data}', 'false'::jsonb, true),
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
