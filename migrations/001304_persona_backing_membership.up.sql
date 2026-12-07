-- 001304_persona_backing_membership.up.sql
-- §68: persona backing accounts act as ordinary community members. Existing
-- backing users predate the base members-group assignment; backfill it so
-- RBAC and field-level form visibility resolve like real member accounts.

BEGIN;

INSERT INTO user_group_memberships (user_id, group_id)
SELECT u.id, ug.id
FROM users u
JOIN ai_personas ap ON ap.user_id = u.id
JOIN user_groups ug ON ug.slug = 'members'
WHERE u.is_bot = true
ON CONFLICT (user_id, group_id) DO NOTHING;

COMMIT;
