-- Canonicalize live content slugs to lowercase and enforce case-insensitive
-- uniqueness. Slug reads now compare LOWER(slug), so legacy mixed-case rows
-- must be rewritten (with slug_history entries) rather than left ambiguous.
-- Case-variant collisions are resolved deterministically in created_at order:
-- the first row keeps the lowercase base and later rows receive -2, -3, ....

BEGIN;

DO $$
DECLARE
	rec record;
	base_slug text;
	candidate text;
	suffix integer;
BEGIN
	FOR rec IN
		SELECT c.id, c.slug
		FROM contents c
		WHERE c.deleted_at IS NULL
		  AND c.slug <> LOWER(c.slug)
		ORDER BY c.created_at, c.id
	LOOP
		base_slug := LOWER(rec.slug);
		candidate := base_slug;
		suffix := 2;

		WHILE EXISTS (
			SELECT 1
			FROM contents existing
			WHERE existing.deleted_at IS NULL
			  AND existing.id <> rec.id
			  AND LOWER(existing.slug) = LOWER(candidate)
		) LOOP
			candidate := base_slug || '-' || suffix;
			suffix := suffix + 1;
		END LOOP;

		IF candidate <> rec.slug THEN
			INSERT INTO slug_history (entity_type, entity_id, old_slug, new_slug)
			VALUES ('content', rec.id, rec.slug, candidate);

			UPDATE contents
			SET slug = candidate, updated_at = now()
			WHERE id = rec.id;
		END IF;
	END LOOP;
END $$;

-- DB-level invariant for the service's case-insensitive uniqueness checks.
-- The pre-existing exact unique index remains useful for canonical lookups;
-- this expression index additionally prevents Foo/foo pairs from being
-- introduced by any future write path.
CREATE UNIQUE INDEX idx_contents_slug_lower
	ON contents (LOWER(slug))
	WHERE deleted_at IS NULL;

-- Lookup indexes for the public slug predicates that now use LOWER().
-- These are non-unique because scoped ownership/uniqueness rules differ by
-- table; they exist to avoid sequential scans on the high-traffic read paths.
CREATE INDEX idx_spaces_slug_lower_lookup
	ON spaces (LOWER(slug))
	WHERE deleted_at IS NULL;

CREATE INDEX idx_blog_series_slug_lower_lookup
	ON blog_series (LOWER(slug))
	WHERE deleted_at IS NULL;

CREATE INDEX idx_forum_threads_slug_lower_lookup
	ON forum_threads (LOWER(slug))
	WHERE deleted_at IS NULL;

CREATE INDEX idx_organizations_slug_lower_lookup
	ON organizations (LOWER(slug))
	WHERE deleted_at IS NULL;

CREATE INDEX idx_doc_pages_audience_slug_lower_lookup
	ON doc_pages (audience, LOWER(slug))
	WHERE deleted_at IS NULL;

CREATE INDEX idx_wiki_pages_space_slug_lower_lookup
	ON wiki_pages (space_id, LOWER(slug))
	WHERE deleted_at IS NULL;

CREATE INDEX idx_academy_tracks_slug_lower_lookup
	ON academy_tracks (LOWER(slug));

CREATE INDEX idx_academy_modules_slug_lower_lookup
	ON academy_modules (LOWER(slug));

CREATE INDEX idx_academy_lessons_slug_lower_lookup
	ON academy_lessons (LOWER(slug));

CREATE INDEX idx_roadmap_items_slug_lower_lookup
	ON roadmap_items (LOWER(slug))
	WHERE deleted_at IS NULL;

CREATE INDEX idx_roadmap_releases_slug_lower_lookup
	ON roadmap_releases (LOWER(slug))
	WHERE deleted_at IS NULL;

CREATE INDEX idx_intel_sources_slug_lower_lookup
	ON intel_sources (LOWER(slug));

CREATE INDEX idx_coupons_slug_lower_lookup
	ON coupons (LOWER(slug));

CREATE INDEX idx_products_slug_lower_lookup
	ON products (LOWER(slug))
	WHERE deleted_at IS NULL;

CREATE INDEX idx_slug_history_entity_old_slug_lower_lookup
	ON slug_history (entity_type, LOWER(old_slug));

COMMIT;
