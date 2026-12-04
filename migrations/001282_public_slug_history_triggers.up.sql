-- Record every future public slug rename in slug_history at the database
-- boundary. Keeping this invariant in triggers covers admin SQL queries and
-- future service paths as well as the current application write paths.

BEGIN;

CREATE OR REPLACE FUNCTION record_public_slug_history() RETURNS trigger
LANGUAGE plpgsql AS $fn$
BEGIN
	IF OLD.slug IS DISTINCT FROM NEW.slug AND OLD.slug <> '' AND NEW.slug <> '' THEN
		INSERT INTO slug_history (entity_type, entity_id, old_slug, new_slug)
		VALUES (TG_ARGV[0], NEW.id, OLD.slug, NEW.slug);
	END IF;
	RETURN NEW;
END;
$fn$;

DROP TRIGGER IF EXISTS trg_contents_slug_history ON contents;
CREATE TRIGGER trg_contents_slug_history
AFTER UPDATE OF slug ON contents
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('content');

DROP TRIGGER IF EXISTS trg_coupons_slug_history ON coupons;
CREATE TRIGGER trg_coupons_slug_history
AFTER UPDATE OF slug ON coupons
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('coupon');

DROP TRIGGER IF EXISTS trg_spaces_slug_history ON spaces;
CREATE TRIGGER trg_spaces_slug_history
AFTER UPDATE OF slug ON spaces
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('space');

DROP TRIGGER IF EXISTS trg_blog_series_slug_history ON blog_series;
CREATE TRIGGER trg_blog_series_slug_history
AFTER UPDATE OF slug ON blog_series
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('blog_series');

DROP TRIGGER IF EXISTS trg_doc_pages_slug_history ON doc_pages;
CREATE TRIGGER trg_doc_pages_slug_history
AFTER UPDATE OF slug ON doc_pages
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('doc_page');

DROP TRIGGER IF EXISTS trg_forms_slug_history ON forms;
CREATE TRIGGER trg_forms_slug_history
AFTER UPDATE OF slug ON forms
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('form');

DROP TRIGGER IF EXISTS trg_tags_slug_history ON tags;
CREATE TRIGGER trg_tags_slug_history
AFTER UPDATE OF slug ON tags
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('tag');

DROP TRIGGER IF EXISTS trg_video_sources_slug_history ON video_sources;
CREATE TRIGGER trg_video_sources_slug_history
AFTER UPDATE OF slug ON video_sources
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('video_source');

DROP TRIGGER IF EXISTS trg_visa_routes_slug_history ON visa_routes;
CREATE TRIGGER trg_visa_routes_slug_history
AFTER UPDATE OF slug ON visa_routes
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('visa_route');

DROP TRIGGER IF EXISTS trg_organizations_slug_history ON organizations;
CREATE TRIGGER trg_organizations_slug_history
AFTER UPDATE OF slug ON organizations
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('organization');

DROP TRIGGER IF EXISTS trg_products_slug_history ON products;
CREATE TRIGGER trg_products_slug_history
AFTER UPDATE OF slug ON products
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('product');

DROP TRIGGER IF EXISTS trg_roadmap_items_slug_history ON roadmap_items;
CREATE TRIGGER trg_roadmap_items_slug_history
AFTER UPDATE OF slug ON roadmap_items
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('roadmap_item');

DROP TRIGGER IF EXISTS trg_roadmap_releases_slug_history ON roadmap_releases;
CREATE TRIGGER trg_roadmap_releases_slug_history
AFTER UPDATE OF slug ON roadmap_releases
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('roadmap_release');

DROP TRIGGER IF EXISTS trg_intel_sources_slug_history ON intel_sources;
CREATE TRIGGER trg_intel_sources_slug_history
AFTER UPDATE OF slug ON intel_sources
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('intel_source');

DROP TRIGGER IF EXISTS trg_academy_tracks_slug_history ON academy_tracks;
CREATE TRIGGER trg_academy_tracks_slug_history
AFTER UPDATE OF slug ON academy_tracks
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('academy_track');

DROP TRIGGER IF EXISTS trg_academy_modules_slug_history ON academy_modules;
CREATE TRIGGER trg_academy_modules_slug_history
AFTER UPDATE OF slug ON academy_modules
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('academy_module');

DROP TRIGGER IF EXISTS trg_academy_lessons_slug_history ON academy_lessons;
CREATE TRIGGER trg_academy_lessons_slug_history
AFTER UPDATE OF slug ON academy_lessons
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('academy_lesson');

DROP TRIGGER IF EXISTS trg_wiki_pages_slug_history ON wiki_pages;
CREATE TRIGGER trg_wiki_pages_slug_history
AFTER UPDATE OF slug ON wiki_pages
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('wiki_page');

DROP TRIGGER IF EXISTS trg_university_course_catalog_slug_history ON university_course_catalog;
CREATE TRIGGER trg_university_course_catalog_slug_history
AFTER UPDATE OF slug ON university_course_catalog
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('university_course');

DROP TRIGGER IF EXISTS trg_university_course_offerings_slug_history ON university_course_offerings;
CREATE TRIGGER trg_university_course_offerings_slug_history
AFTER UPDATE OF slug ON university_course_offerings
FOR EACH ROW EXECUTE FUNCTION record_public_slug_history('university_course_offering');

COMMIT;
