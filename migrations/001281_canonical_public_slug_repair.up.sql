-- Repair legacy noncanonical public slugs and add case-insensitive uniqueness.

BEGIN;

CREATE EXTENSION IF NOT EXISTS unaccent;

CREATE TABLE IF NOT EXISTS slug_repair_backup_001281 (
	entity_type text NOT NULL,
	entity_id uuid NOT NULL,
	old_slug text NOT NULL,
	new_slug text NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (entity_type, entity_id)
);

CREATE FUNCTION pg_temp.slug_normalize_001281(input text) RETURNS text
LANGUAGE plpgsql AS $fn$
DECLARE
	s text;
BEGIN
	s := lower(trim(coalesce(input, '')));
	s := replace(replace(replace(replace(s, chr(39), ''), '’', ''), '‘', ''), '`', '');
	s := replace(replace(replace(replace(replace(replace(replace(replace(replace(replace(replace(replace(replace(replace(replace(s,
		'ı','i'), 'đ','d'), 'ø','o'), 'ð','d'), 'þ','th'), 'ł','l'), 'æ','ae'), 'œ','oe'), 'ß','ss'), 'ŋ','n'), 'ħ','h'), 'ə','e'), 'ș','s'), 'ț','t'), 'ŭ','u');
	s := public.unaccent(s);
	s := regexp_replace(s, '[^a-z0-9-]+', '-', 'g');
	s := regexp_replace(s, '-{2,}', '-', 'g');
	s := trim(both '-' from s);
	IF length(s) > 80 THEN
		s := trim(both '-' from left(s, 80));
	END IF;
	RETURN s;
END;
$fn$;

CREATE FUNCTION pg_temp.slug_suffix_001281(base text, n integer) RETURNS text
LANGUAGE sql IMMUTABLE AS $fn$
	SELECT CASE WHEN length(base)+length(n::text)+1 <= 80 THEN base||'-'||n::text
	ELSE trim(both '-' from left(base,79-length(n::text)))||'-'||n::text END
$fn$;

-- contents
DO $$
DECLARE
	rec record; base_slug text; candidate text; suffix integer;
BEGIN
	FOR rec IN
		SELECT t.id,t.slug,
			coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.title,t.slug) END),''),'untitled') AS normalized
		FROM contents t
		WHERE t.slug <> coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.title,t.slug) END),''),'untitled')
		AND t.deleted_at IS NULL
		ORDER BY t.created_at,t.id
	LOOP
		base_slug:=rec.normalized; candidate:=base_slug; suffix:=2;
		WHILE EXISTS (SELECT 1 FROM contents x WHERE x.id<>rec.id AND lower(x.slug)=lower(candidate) AND x.deleted_at IS NULL) LOOP
			candidate:=pg_temp.slug_suffix_001281(base_slug,suffix); suffix:=suffix+1;
		END LOOP;
		INSERT INTO slug_history(entity_type,entity_id,old_slug,new_slug) VALUES('content',rec.id,rec.slug,candidate);
		INSERT INTO slug_repair_backup_001281(entity_type,entity_id,old_slug,new_slug) VALUES('content',rec.id,rec.slug,candidate) ON CONFLICT DO NOTHING;
		EXECUTE format('UPDATE %I SET slug=$1 WHERE id=$2','contents') USING candidate,rec.id;
	END LOOP;
END $$;

-- spaces
DO $$
DECLARE
	rec record; base_slug text; candidate text; suffix integer;
BEGIN
	FOR rec IN
		SELECT t.id,t.slug,
			coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.name,t.slug) END),''),'untitled') AS normalized
		FROM spaces t
		WHERE t.slug <> coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.name,t.slug) END),''),'untitled')
		AND t.deleted_at IS NULL
		ORDER BY t.created_at,t.id
	LOOP
		base_slug:=rec.normalized; candidate:=base_slug; suffix:=2;
		WHILE EXISTS (SELECT 1 FROM spaces x WHERE x.id<>rec.id AND lower(x.slug)=lower(candidate) AND x.deleted_at IS NULL) LOOP
			candidate:=pg_temp.slug_suffix_001281(base_slug,suffix); suffix:=suffix+1;
		END LOOP;
		INSERT INTO slug_history(entity_type,entity_id,old_slug,new_slug) VALUES('space',rec.id,rec.slug,candidate);
		INSERT INTO slug_repair_backup_001281(entity_type,entity_id,old_slug,new_slug) VALUES('space',rec.id,rec.slug,candidate) ON CONFLICT DO NOTHING;
		EXECUTE format('UPDATE %I SET slug=$1 WHERE id=$2','spaces') USING candidate,rec.id;
	END LOOP;
END $$;

-- forms
DO $$
DECLARE
	rec record; base_slug text; candidate text; suffix integer;
BEGIN
	FOR rec IN
		SELECT t.id,t.slug,
			coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.name,t.slug) END),''),'untitled') AS normalized
		FROM forms t
		WHERE t.slug <> coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.name,t.slug) END),''),'untitled')

		ORDER BY t.created_at,t.id
	LOOP
		base_slug:=rec.normalized; candidate:=base_slug; suffix:=2;
		WHILE EXISTS (SELECT 1 FROM forms x WHERE x.id<>rec.id AND lower(x.slug)=lower(candidate) ) LOOP
			candidate:=pg_temp.slug_suffix_001281(base_slug,suffix); suffix:=suffix+1;
		END LOOP;
		INSERT INTO slug_history(entity_type,entity_id,old_slug,new_slug) VALUES('form',rec.id,rec.slug,candidate);
		INSERT INTO slug_repair_backup_001281(entity_type,entity_id,old_slug,new_slug) VALUES('form',rec.id,rec.slug,candidate) ON CONFLICT DO NOTHING;
		EXECUTE format('UPDATE %I SET slug=$1 WHERE id=$2','forms') USING candidate,rec.id;
	END LOOP;
END $$;

-- tags
DO $$
DECLARE
	rec record; base_slug text; candidate text; suffix integer;
BEGIN
	FOR rec IN
		SELECT t.id,t.slug,
			coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.name,t.slug) END),''),'untitled') AS normalized
		FROM tags t
		WHERE t.slug <> coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.name,t.slug) END),''),'untitled')

		ORDER BY t.created_at,t.id
	LOOP
		base_slug:=rec.normalized; candidate:=base_slug; suffix:=2;
		WHILE EXISTS (SELECT 1 FROM tags x WHERE x.id<>rec.id AND lower(x.slug)=lower(candidate) ) LOOP
			candidate:=pg_temp.slug_suffix_001281(base_slug,suffix); suffix:=suffix+1;
		END LOOP;
		INSERT INTO slug_history(entity_type,entity_id,old_slug,new_slug) VALUES('tag',rec.id,rec.slug,candidate);
		INSERT INTO slug_repair_backup_001281(entity_type,entity_id,old_slug,new_slug) VALUES('tag',rec.id,rec.slug,candidate) ON CONFLICT DO NOTHING;
		EXECUTE format('UPDATE %I SET slug=$1 WHERE id=$2','tags') USING candidate,rec.id;
	END LOOP;
END $$;

-- video_sources
DO $$
DECLARE
	rec record; base_slug text; candidate text; suffix integer;
BEGIN
	FOR rec IN
		SELECT t.id,t.slug,
			coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.title,t.slug) END),''),'untitled') AS normalized
		FROM video_sources t
		WHERE t.slug <> coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.title,t.slug) END),''),'untitled')

		ORDER BY t.created_at,t.id
	LOOP
		base_slug:=rec.normalized; candidate:=base_slug; suffix:=2;
		WHILE EXISTS (SELECT 1 FROM video_sources x WHERE x.id<>rec.id AND lower(x.slug)=lower(candidate) ) LOOP
			candidate:=pg_temp.slug_suffix_001281(base_slug,suffix); suffix:=suffix+1;
		END LOOP;
		INSERT INTO slug_history(entity_type,entity_id,old_slug,new_slug) VALUES('video_source',rec.id,rec.slug,candidate);
		INSERT INTO slug_repair_backup_001281(entity_type,entity_id,old_slug,new_slug) VALUES('video_source',rec.id,rec.slug,candidate) ON CONFLICT DO NOTHING;
		EXECUTE format('UPDATE %I SET slug=$1 WHERE id=$2','video_sources') USING candidate,rec.id;
	END LOOP;
END $$;

-- blog_series
DO $$
DECLARE
	rec record; base_slug text; candidate text; suffix integer;
BEGIN
	FOR rec IN
		SELECT t.id,t.slug,
			coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.title,t.slug) END),''),'untitled') AS normalized
		FROM blog_series t
		WHERE t.slug <> coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.title,t.slug) END),''),'untitled')
		AND t.deleted_at IS NULL
		ORDER BY t.created_at,t.id
	LOOP
		base_slug:=rec.normalized; candidate:=base_slug; suffix:=2;
		WHILE EXISTS (SELECT 1 FROM blog_series x WHERE x.id<>rec.id AND lower(x.slug)=lower(candidate) AND x.deleted_at IS NULL) LOOP
			candidate:=pg_temp.slug_suffix_001281(base_slug,suffix); suffix:=suffix+1;
		END LOOP;
		INSERT INTO slug_history(entity_type,entity_id,old_slug,new_slug) VALUES('blog_series',rec.id,rec.slug,candidate);
		INSERT INTO slug_repair_backup_001281(entity_type,entity_id,old_slug,new_slug) VALUES('blog_series',rec.id,rec.slug,candidate) ON CONFLICT DO NOTHING;
		EXECUTE format('UPDATE %I SET slug=$1 WHERE id=$2','blog_series') USING candidate,rec.id;
	END LOOP;
END $$;

-- visa_routes, scoped by destination space
DO $$
DECLARE
	rec record; base_slug text; candidate text; suffix integer;
BEGIN
	FOR rec IN
		SELECT t.id,t.slug,t.destination_space_id,
			coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.name,t.slug) END),''),'untitled') AS normalized
		FROM visa_routes t
		WHERE t.slug <> coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.name,t.slug) END),''),'untitled')
		ORDER BY t.created_at,t.id
	LOOP
		base_slug:=rec.normalized; candidate:=base_slug; suffix:=2;
		WHILE EXISTS (SELECT 1 FROM visa_routes x WHERE x.id<>rec.id AND x.destination_space_id=rec.destination_space_id AND lower(x.slug)=lower(candidate)) LOOP
			candidate:=pg_temp.slug_suffix_001281(base_slug,suffix); suffix:=suffix+1;
		END LOOP;
		INSERT INTO slug_history(entity_type,entity_id,old_slug,new_slug) VALUES('visa_route',rec.id,rec.slug,candidate);
		INSERT INTO slug_repair_backup_001281(entity_type,entity_id,old_slug,new_slug) VALUES('visa_route',rec.id,rec.slug,candidate) ON CONFLICT DO NOTHING;
		UPDATE visa_routes SET slug=candidate,updated_at=now() WHERE id=rec.id;
	END LOOP;
END $$;

-- doc_pages, scoped by audience and language
DO $$
DECLARE
	rec record; base_slug text; candidate text; suffix integer;
BEGIN
	FOR rec IN
		SELECT t.id,t.slug,t.audience,t.lang_code,
			coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.title,t.slug) END),''),'untitled') AS normalized
		FROM doc_pages t
		WHERE t.slug <> coalesce(nullif(pg_temp.slug_normalize_001281(CASE WHEN nullif(pg_temp.slug_normalize_001281(t.slug),'') IS NOT NULL THEN t.slug ELSE coalesce(t.title,t.slug) END),''),'untitled')
		ORDER BY t.created_at,t.id
	LOOP
		base_slug:=rec.normalized; candidate:=base_slug; suffix:=2;
		WHILE EXISTS (SELECT 1 FROM doc_pages x WHERE x.id<>rec.id AND x.audience=rec.audience AND x.lang_code=rec.lang_code AND lower(x.slug)=lower(candidate)) LOOP
			candidate:=pg_temp.slug_suffix_001281(base_slug,suffix); suffix:=suffix+1;
		END LOOP;
		INSERT INTO slug_history(entity_type,entity_id,old_slug,new_slug) VALUES('doc_page',rec.id,rec.slug,candidate);
		INSERT INTO slug_repair_backup_001281(entity_type,entity_id,old_slug,new_slug) VALUES('doc_page',rec.id,rec.slug,candidate) ON CONFLICT DO NOTHING;
		UPDATE doc_pages SET slug=candidate,updated_at=now() WHERE id=rec.id;
	END LOOP;
END $$;

CREATE UNIQUE INDEX idx_spaces_slug_lower_unique ON spaces (lower(slug)) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX idx_forms_slug_lower_unique ON forms (lower(slug));
CREATE UNIQUE INDEX idx_video_sources_slug_lower_unique ON video_sources (lower(slug));
CREATE UNIQUE INDEX idx_visa_routes_space_slug_lower_unique ON visa_routes (destination_space_id, lower(slug));
CREATE UNIQUE INDEX idx_blog_series_slug_lower_unique ON blog_series (lower(slug)) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX idx_doc_pages_audience_slug_lang_lower_unique ON doc_pages (audience, lower(slug), lang_code);

COMMIT;
