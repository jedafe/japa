-- 001371_ingest_bytes_transport_contract.up.sql
-- The media.ingest_bytes catalog description gains the MCP transport
-- ceiling contract (spec 2026-12-31-content-imagery §10.1) — catalog
-- descriptions are part of the caller contract (§103), and an agent
-- composing a payload needs the ceiling and the JPEG guidance BEFORE
-- the transport rejects it.
--
-- Ref: .jeos/specs/2026-12-31-content-imagery.md

BEGIN;

UPDATE public.ai_tools
SET description = 'Ingest image bytes into the caller''s media library — the terminal-lane path for host-generated images, host-captured screenshots, edited diagrams, or any asset whose bytes exist only on the agent host. The identical member ingestion pipeline as media.ingest_url applies: content-sniffed MIME validation, media.max_upload_mb size cap (checked honestly BEFORE decode), raster optimization, virus-scan enqueue. TRANSPORT CEILING: the MCP endpoint accepts at most 8 MiB per request — about 5 MiB of decoded bytes after base64 inflation. JPEG-encode large captures rather than PNG (photographic content inflates 5-10x at editorial quality); for beyond-ceiling assets use media.ingest_url with a host-reachable URL. Returns media_id, serve_url (the stable embed URL — use this in content bodies), mime_type, file_size_bytes.',
    updated_at = now()
WHERE name = 'media.ingest_bytes';

COMMIT;
