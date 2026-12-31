-- 001370_content_imagery_agent_tools.down.sql

BEGIN;

DELETE FROM public.ai_tools WHERE name IN ('media.capture_screenshot', 'media.generate_image', 'media.ingest_bytes');

DELETE FROM role_permissions
WHERE permission_id IN (SELECT id FROM permissions WHERE key = 'media.generate');

DELETE FROM permissions WHERE key = 'media.generate';

COMMIT;
