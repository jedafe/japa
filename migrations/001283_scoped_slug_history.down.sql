-- Remove scoped slug-history resolution. Existing rows are retained; only
-- the scope metadata and index are dropped.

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

DROP INDEX IF EXISTS idx_slug_history_scoped_lookup;

ALTER TABLE slug_history DROP COLUMN IF EXISTS scope_key;

COMMIT;
