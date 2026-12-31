-- 001370_content_imagery_agent_tools.down.sql

BEGIN;

DELETE FROM public.ai_tools WHERE name IN ('media.capture_screenshot', 'media.generate_image', 'media.ingest_bytes');

DELETE FROM role_permissions
WHERE permission_id IN (SELECT id FROM permissions WHERE key = 'media.generate');

DELETE FROM permissions WHERE key = 'media.generate';

-- Restore the pre-existing tool descriptions the up-migration extended:
-- the appended serve_url sentence is a fixed suffix, so an exact strip
-- restores the original text byte-for-byte.
UPDATE public.ai_tools
SET description = replace(description, ' Responses include serve_url — the stable embed URL for content bodies; the url field is display-time only and must never be embedded.', '')
WHERE name IN ('media.ingest_url', 'media.list', 'media.get');

COMMIT;
