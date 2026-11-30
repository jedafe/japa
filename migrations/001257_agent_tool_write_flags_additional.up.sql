-- 001257_agent_tool_write_flags_additional.up.sql
-- Additional write-tool rows identified after 001256 was applied. Kept as a
-- fix-forward migration because applied migration files are immutable.
--
-- moderation.flag_content and the tools.* rows are disabled seeds today, but
-- their catalog flags must still be correct before those surfaces are enabled.

UPDATE ai_tools
SET config = jsonb_set(config, '{writes_user_data}', 'true'::jsonb, true),
    updated_at = now()
WHERE name IN (
    'moderation.flag_content',
    'source.crawl_now',
    'tools.assign_geo',
    'tools.create',
    'tools.update'
);
