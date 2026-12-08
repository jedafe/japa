-- 001307_wiki_generate_draft_agent_tool.down.sql
-- Removes the wiki.generate_draft agent tool seeded by the up migration.

BEGIN;

DELETE FROM ai_tools
WHERE name IN ('wiki.generate_draft');

COMMIT;
