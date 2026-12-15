-- 001343_seed_news_agent_content_type.up.sql
-- Seed the missing per-type agent grant for news. §14 makes news a
-- user-authored standard composer type as well as the intelligence-pipeline
-- promotion target, and §103 gates agent/MCP creation by
-- agent.content_type.<type>. Without this node a scoped publishing identity
-- could never select news through content.create/content.create_draft even
-- when it held content.create.
--
-- Ref: .jeos/sections/14-content-type-system.md (News Content Type)
--      .jeos/sections/103-ai-agent-executor.md

BEGIN;

INSERT INTO permissions (key, description) VALUES
    ('agent.content_type.news', 'AI Agent — create news content')
ON CONFLICT (key) DO NOTHING;

-- Inherit the established agent.content_type family grants, mirroring the
-- list/review node backfills. Deriving from blog_post preserves member,
-- super-admin, pro, business, and any custom-role grants already made for
-- the family without hardcoding role slugs.
INSERT INTO role_permissions (role_id, permission_id)
SELECT DISTINCT rp.role_id, p.id
FROM role_permissions rp
JOIN permissions src ON src.id = rp.permission_id AND src.key = 'agent.content_type.blog_post'
JOIN permissions p ON p.key = 'agent.content_type.news'
ON CONFLICT DO NOTHING;

COMMIT;
