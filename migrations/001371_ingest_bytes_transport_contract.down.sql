-- 001371 down — restore the pre-amendment ingest_bytes description.

BEGIN;

UPDATE public.ai_tools
SET description = 'Ingest image bytes into the caller''s media library — the terminal-lane path for host-generated images, host-captured screenshots, edited diagrams, or any asset whose bytes exist only on the agent host. The identical member ingestion pipeline as media.ingest_url applies: content-sniffed MIME validation, media.max_upload_mb size cap, raster optimization, virus-scan enqueue. Returns media_id, serve_url (the stable embed URL — use this in content bodies), mime_type, file_size_bytes.',
    updated_at = now()
WHERE name = 'media.ingest_bytes';

COMMIT;
