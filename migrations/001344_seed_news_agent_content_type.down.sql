-- 001344_seed_news_agent_content_type.down.sql

BEGIN;

DELETE FROM role_permissions
WHERE permission_id IN (
    SELECT id FROM permissions WHERE key = 'agent.content_type.news'
);

DELETE FROM permissions
WHERE key = 'agent.content_type.news';

COMMIT;
