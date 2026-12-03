-- Drops the case-insensitive content invariant and lookup indexes. The data
-- canonicalization is intentionally not reversed: original mixed-case values
-- are preserved in slug_history, and lowercased canonical slugs remain valid.

BEGIN;

DROP INDEX IF EXISTS idx_slug_history_entity_old_slug_lower_lookup;
DROP INDEX IF EXISTS idx_products_slug_lower_lookup;
DROP INDEX IF EXISTS idx_coupons_slug_lower_lookup;
DROP INDEX IF EXISTS idx_intel_sources_slug_lower_lookup;
DROP INDEX IF EXISTS idx_roadmap_releases_slug_lower_lookup;
DROP INDEX IF EXISTS idx_roadmap_items_slug_lower_lookup;
DROP INDEX IF EXISTS idx_academy_lessons_slug_lower_lookup;
DROP INDEX IF EXISTS idx_academy_modules_slug_lower_lookup;
DROP INDEX IF EXISTS idx_academy_tracks_slug_lower_lookup;
DROP INDEX IF EXISTS idx_wiki_pages_space_slug_lower_lookup;
DROP INDEX IF EXISTS idx_doc_pages_audience_slug_lower_lookup;
DROP INDEX IF EXISTS idx_organizations_slug_lower_lookup;
DROP INDEX IF EXISTS idx_forum_threads_slug_lower_lookup;
DROP INDEX IF EXISTS idx_blog_series_slug_lower_lookup;
DROP INDEX IF EXISTS idx_spaces_slug_lower_lookup;
DROP INDEX IF EXISTS idx_contents_slug_lower;

COMMIT;
