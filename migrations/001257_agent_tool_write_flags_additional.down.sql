-- 001257_agent_tool_write_flags_additional.down.sql
-- Reverse only the additional rows changed by 001257. Rows corrected by
-- 001256 are intentionally untouched.

UPDATE ai_tools
SET config = jsonb_set(config, '{writes_user_data}', 'false'::jsonb, true),
    updated_at = now()
WHERE name IN (
    'moderation.flag_content',
    'source.crawl_now',
    'tools.assign_geo',
    'tools.create',
    'tools.update'
);
