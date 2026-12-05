-- 001294_wiki_featured_destinations_seed.up.sql
-- §80 Hub UX: curated space slugs for the wiki featured-destination
-- carousel, in display order. Empty array = pure page_count fallback. Code
-- falls back to "" via GetStringOr when absent; the seed makes the key
-- admin-editable (system-settings-catalog convention).
--
-- Ref: japaconnect-engineering/sections/80-destination-wiki.md

BEGIN;

INSERT INTO system_settings (key, value) VALUES
    ('wiki.featured_destination_slugs', '[]'::jsonb)
ON CONFLICT (key) DO NOTHING;

COMMIT;
