-- 001327_ingest_mime_policy_description.down.sql

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(config, '{description}', '"Fetch a remote media URL into the caller''s media library."'::jsonb, false),
    description = 'Ingest a remote media URL into the caller''s library through the SSRF-guarded fetch path: MIME sniffed from content, size-capped, non-media rejected, virus-scan enqueued, auto-confirmed. Optional source attribution persists into the provenance columns; alt_text/caption apply post-insert.',
    updated_at = now()
WHERE name = 'media.ingest_url';

COMMIT;
