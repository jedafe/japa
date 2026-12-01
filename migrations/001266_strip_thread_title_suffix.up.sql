-- 001266_strip_thread_title_suffix.up.sql
-- Anchor threads minted before the template change carry titles of the
-- form "{Entity} (A Thread)". The suffix is junk tokens in the indexed
-- <title> and is no longer minted; the drift heal strips it lazily on
-- resolve, but threads whose anchors are rarely re-resolved would keep
-- it indefinitely. Strip it eagerly here. Only rows still ending in the
-- exact generated suffix are touched — author-retitled rows never end
-- in it by construction, and slugs are deliberately left alone (URL
-- stability; the "-a-thread" slug form is harmless).
--
-- Ref: internal/comments/anchors.go anchorThreadTitle.

BEGIN;

UPDATE contents
SET title = left(title, length(title) - length(' (A Thread)')),
    updated_at = now()
WHERE content_type = 'discussion'
  AND title LIKE '% (A Thread)'
  AND deleted_at IS NULL;

COMMIT;
