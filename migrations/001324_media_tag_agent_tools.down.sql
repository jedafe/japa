-- 001324_media_tag_agent_tools.down.sql

BEGIN;
DELETE FROM public.ai_tools WHERE name IN ('media.ingest_url', 'media.update', 'media.delete', 'media.list', 'media.get', 'content.add_tags', 'content.remove_tags', 'tags.list');
COMMIT;
