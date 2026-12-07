-- 001304_persona_backing_membership.down.sql

BEGIN;

DELETE FROM user_group_memberships ugm
USING users u, ai_personas ap, user_groups ug
WHERE ugm.user_id = u.id
  AND ugm.group_id = ug.id
  AND ap.user_id = u.id
  AND u.is_bot = true
  AND ug.slug = 'members';

COMMIT;
