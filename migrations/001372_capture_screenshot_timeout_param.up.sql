-- 001372_capture_screenshot_timeout_param.up.sql
-- media.capture_screenshot gains timeout_ms in its catalog parameters
-- (spec 2026-12-31-content-imagery §7 amendment) — the plumbing existed
-- end-to-end but the tool schema never exposed it. Catalog descriptions
-- and parameter schemas are the caller contract (§103), so the change
-- ships as a migration, not a code default.
--
-- Ref: .jeos/specs/2026-12-31-content-imagery.md

BEGIN;

UPDATE public.ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,timeout_ms}',
        '{"type":"integer","description":"Total capture budget in milliseconds — navigation, selector wait, settle, and rasterization share it (strictly enforced, no per-phase overrun). Default 30000, clamped to the service ceiling of 120000; budgets below 2000ms cannot cover a navigation plus rasterization and are rejected as invalid arguments. Raise it for slow government portals; lower it when composing many captures."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name = 'media.capture_screenshot';

-- scan_enqueued semantics join the returns enumeration of all three
-- ingestion tools (spec §10: reportage, not boilerplate) — true means the
-- scan task was accepted, false means the nightly sweep is the coverage.
UPDATE public.ai_tools
SET description = replace(description, 'captured_at.', 'captured_at, scan_enqueued (true only when the scan task was accepted — false means the nightly security sweep is the asset''s coverage).'),
    updated_at = now()
WHERE name = 'media.capture_screenshot' AND description LIKE '%captured_at.';

UPDATE public.ai_tools
SET description = replace(description, 'mime_type, file_size_bytes.', 'mime_type, file_size_bytes, scan_enqueued (true only when the scan task was accepted — false means the nightly security sweep is the asset''s coverage).'),
    updated_at = now()
WHERE name = 'media.ingest_bytes' AND description LIKE '%file_size_bytes.';

UPDATE public.ai_tools
SET description = description || ' scan_enqueued in the response is reportage — true only when the scan task was accepted; false means the nightly security sweep is the asset''s coverage.',
    updated_at = now()
WHERE name = 'media.ingest_url' AND description NOT LIKE '%scan_enqueued%';

COMMIT;
