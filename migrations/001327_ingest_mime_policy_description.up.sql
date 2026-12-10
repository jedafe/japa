-- 001327_ingest_mime_policy_description.up.sql
-- media.ingest_url now enforces the admin-configured member upload policy
-- (media.allowed_video_types / content.allowed_upload_types) on top of the
-- storable-media family — §103 ingestion MIME policy. The catalog
-- descriptions must tell agents the policy exists so a rejection is not a
-- surprise and asset selection accounts for it up front.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(config, '{description}', '"Fetch a remote media URL into your media library. The platform member-upload policy applies — video types are limited and admins may restrict formats; a rejected type returns media_type_restricted, so pick a different asset rather than retrying."'::jsonb, false),
    description = 'Ingest a remote media URL into the caller''s library through the SSRF-guarded fetch path: MIME sniffed from content, size-capped, non-media rejected, virus-scan enqueued, auto-confirmed. Member-upload policy binds the user-directed fetch (media.allowed_video_types / content.allowed_upload_types — violations fail with media_type_restricted). Optional source attribution persists into the provenance columns; alt_text/caption apply post-insert.',
    updated_at = now()
WHERE name = 'media.ingest_url';

COMMIT;
