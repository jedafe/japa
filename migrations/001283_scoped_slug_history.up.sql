-- Scope slug_history resolution for entities whose slugs are unique only
-- within a parent/audience scope, and keep anonymization rekeying from
-- preserving personal identifiers in redirect history.

BEGIN;

ALTER TABLE slug_history
	ADD COLUMN IF NOT EXISTS scope_key text NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_slug_history_scoped_lookup
	ON slug_history (entity_type, lower(old_slug), scope_key);

CREATE OR REPLACE FUNCTION record_public_slug_history() RETURNS trigger
LANGUAGE plpgsql AS $fn$
DECLARE
	new_record jsonb;
	resolved_scope text := '';
BEGIN
	IF OLD.slug IS NOT DISTINCT FROM NEW.slug
		OR COALESCE(OLD.slug, '') = ''
		OR COALESCE(NEW.slug, '') = '' THEN
		RETURN NEW;
	END IF;

	new_record := to_jsonb(NEW);

	-- A rename that leaves the row soft-deleted is an erasure/tombstone
	-- rekey, not a public redirect. Recording it would preserve exactly the
	-- identifier the scrub is meant to remove.
	IF COALESCE(new_record->>'deleted_at', '') <> '' THEN
		RETURN NEW;
	END IF;

	CASE TG_TABLE_NAME
		WHEN 'doc_pages' THEN
			resolved_scope := 'audience=' || COALESCE(new_record->>'audience', '') ||
				';lang=' || COALESCE(new_record->>'lang_code', '');
		WHEN 'visa_routes' THEN
			resolved_scope := 'destination_space=' || COALESCE(new_record->>'destination_space_id', '');
		WHEN 'wiki_pages' THEN
			resolved_scope := 'space=' || COALESCE(new_record->>'space_id', '');
		ELSE
			resolved_scope := '';
	END CASE;

	INSERT INTO slug_history (entity_type, entity_id, old_slug, new_slug, scope_key)
	VALUES (TG_ARGV[0], NEW.id, OLD.slug, NEW.slug, resolved_scope);
	RETURN NEW;
END;
$fn$;

-- Backfill scoped rows created before scope_key existed. These lookups are
-- entity-id based, so they remain correct even when the same slug exists in
-- several scopes.
UPDATE slug_history sh
SET scope_key = 'audience=' || COALESCE(d.audience, '') || ';lang=' || COALESCE(d.lang_code, '')
FROM doc_pages d
WHERE sh.entity_type = 'doc_page' AND sh.entity_id = d.id AND sh.scope_key = '';

UPDATE slug_history sh
SET scope_key = 'destination_space=' || v.destination_space_id::text
FROM visa_routes v
WHERE sh.entity_type = 'visa_route' AND sh.entity_id = v.id AND sh.scope_key = '';

UPDATE slug_history sh
SET scope_key = 'space=' || w.space_id::text
FROM wiki_pages w
WHERE sh.entity_type = 'wiki_page' AND sh.entity_id = w.id AND sh.scope_key = '';

COMMIT;
