-- Reverse 001286_wiki_moderator_group. Membership rows cascade with the group;
-- role grants and group-role links cascade with the backing role.

BEGIN;

DELETE FROM custom_field_permissions
WHERE source = 'migration:001286_wiki_moderator_group';

DELETE FROM user_roles WHERE slug = 'wiki-moderators-role';
DELETE FROM user_groups WHERE slug = 'wiki-moderators';

COMMIT;
