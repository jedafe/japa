-- 001372 down — remove the timeout_ms parameter property.

BEGIN;

UPDATE public.ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties}',
        (config->'parameters'->'properties') - 'timeout_ms'
    ),
    updated_at = now()
WHERE name = 'media.capture_screenshot';

-- Strip the scan_enqueued clauses the up-migration appended.
UPDATE public.ai_tools
SET description = replace(description, ', scan_enqueued (true only when the scan task was accepted — false means the nightly security sweep is the asset''s coverage).', '.'),
    updated_at = now()
WHERE name IN ('media.capture_screenshot', 'media.ingest_bytes');

UPDATE public.ai_tools
SET description = replace(description, ' scan_enqueued in the response is reportage — true only when the scan task was accepted; false means the nightly security sweep is the asset''s coverage.', ''),
    updated_at = now()
WHERE name = 'media.ingest_url';

COMMIT;
