-- 001243_seed_ai_privacy_admin_permission.up.sql
-- Seed the administrative AI privacy override node (§103). Users manage only
-- their own exemptions through /me/ai-privacy; this node gates the admin
-- route that can set ai_exempt on any content, custom-field value, or user.

BEGIN;

INSERT INTO permissions (key, description) VALUES
    ('agent.privacy.manage', 'Manage AI privacy exemptions on any entity')
ON CONFLICT (key) DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT ur.id, p.id
FROM user_roles ur, permissions p
WHERE ur.slug = 'super_admin'
  AND p.key = 'agent.privacy.manage'
ON CONFLICT DO NOTHING;

COMMIT;
