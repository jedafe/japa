-- Remove the database-level public slug history triggers. Existing
-- slug_history rows are retained as audit/redirect data.

BEGIN;

DROP TRIGGER IF EXISTS trg_contents_slug_history ON contents;
DROP TRIGGER IF EXISTS trg_coupons_slug_history ON coupons;
DROP TRIGGER IF EXISTS trg_spaces_slug_history ON spaces;
DROP TRIGGER IF EXISTS trg_blog_series_slug_history ON blog_series;
DROP TRIGGER IF EXISTS trg_doc_pages_slug_history ON doc_pages;
DROP TRIGGER IF EXISTS trg_forms_slug_history ON forms;
DROP TRIGGER IF EXISTS trg_tags_slug_history ON tags;
DROP TRIGGER IF EXISTS trg_video_sources_slug_history ON video_sources;
DROP TRIGGER IF EXISTS trg_visa_routes_slug_history ON visa_routes;
DROP TRIGGER IF EXISTS trg_organizations_slug_history ON organizations;
DROP TRIGGER IF EXISTS trg_products_slug_history ON products;
DROP TRIGGER IF EXISTS trg_roadmap_items_slug_history ON roadmap_items;
DROP TRIGGER IF EXISTS trg_roadmap_releases_slug_history ON roadmap_releases;
DROP TRIGGER IF EXISTS trg_intel_sources_slug_history ON intel_sources;
DROP TRIGGER IF EXISTS trg_academy_tracks_slug_history ON academy_tracks;
DROP TRIGGER IF EXISTS trg_academy_modules_slug_history ON academy_modules;
DROP TRIGGER IF EXISTS trg_academy_lessons_slug_history ON academy_lessons;
DROP TRIGGER IF EXISTS trg_wiki_pages_slug_history ON wiki_pages;
DROP TRIGGER IF EXISTS trg_university_course_catalog_slug_history ON university_course_catalog;
DROP TRIGGER IF EXISTS trg_university_course_offerings_slug_history ON university_course_offerings;

DROP FUNCTION IF EXISTS record_public_slug_history();

COMMIT;
