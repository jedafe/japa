-- 001266_strip_thread_title_suffix.down.sql
-- Best-effort restore of the legacy suffix. Lossy by nature: rows minted
-- after the template change never carried the suffix and are
-- indistinguishable from stripped rows, so they would gain one here.
-- Skips rows already ending in the suffix to avoid doubling it.
BEGIN;

UPDATE contents
SET title = title || ' (A Thread)',
    updated_at = now()
WHERE content_type = 'discussion'
  AND title NOT LIKE '% (A Thread)'
  AND deleted_at IS NULL;

COMMIT;
