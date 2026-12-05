-- 001294_wiki_featured_destinations_seed.down.sql — remove the seeded setting.

BEGIN;

DELETE FROM system_settings WHERE key = 'wiki.featured_destination_slugs';

COMMIT;
