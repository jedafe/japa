-- Reverse 001281 using the backup captured before rewriting.

BEGIN;

DROP INDEX IF EXISTS idx_doc_pages_audience_slug_lang_lower_unique;
DROP INDEX IF EXISTS idx_blog_series_slug_lower_unique;
DROP INDEX IF EXISTS idx_visa_routes_space_slug_lower_unique;
DROP INDEX IF EXISTS idx_video_sources_slug_lower_unique;
DROP INDEX IF EXISTS idx_forms_slug_lower_unique;
DROP INDEX IF EXISTS idx_spaces_slug_lower_unique;

DO $$
DECLARE rec record; table_name text;
BEGIN
	FOR rec IN SELECT * FROM slug_repair_backup_001281 ORDER BY created_at DESC,entity_type,entity_id LOOP
		table_name := CASE rec.entity_type WHEN 'content' THEN 'contents' WHEN 'space' THEN 'spaces' WHEN 'form' THEN 'forms' WHEN 'tag' THEN 'tags' WHEN 'video_source' THEN 'video_sources' WHEN 'blog_series' THEN 'blog_series' WHEN 'visa_route' THEN 'visa_routes' WHEN 'doc_page' THEN 'doc_pages' END;
		EXECUTE format('UPDATE %I SET slug=$1 WHERE id=$2',table_name) USING rec.old_slug,rec.entity_id;
	END LOOP;
END $$;

DROP TABLE slug_repair_backup_001281;

COMMIT;
