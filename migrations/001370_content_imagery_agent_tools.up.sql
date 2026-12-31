-- 001370_content_imagery_agent_tools.up.sql
-- Content imagery agent tools (spec 2026-12-31-content-imagery §10):
-- media.capture_screenshot, media.generate_image, media.ingest_bytes.
-- Seeds the media.generate RBAC node — generation spends inference budget
-- unlike ordinary upload, so it is independently revocable — granted to
-- the same default role set holding media.upload. Updates the existing
-- media tool catalog descriptions for the serve_url response contract.
--
-- Ref: .jeos/specs/2026-12-31-content-imagery.md

BEGIN;

-- media.generate is a dedicated node because generation spends money:
-- operators can revoke it from a group without touching ordinary upload.
INSERT INTO permissions (key, description) VALUES
    ('media.generate', 'Generate AI imagery into the media library (metered per image)')
ON CONFLICT (key) DO NOTHING;

-- Seed to the same default role set holding media.upload (spec §10).
INSERT INTO role_permissions (role_id, permission_id)
SELECT DISTINCT rp.role_id, p.id
FROM role_permissions rp
JOIN permissions src ON src.id = rp.permission_id AND src.key = 'media.upload'
JOIN permissions p ON p.key = 'media.generate'
ON CONFLICT DO NOTHING;

INSERT INTO public.ai_tools (id, name, description, category, config, is_enabled, required_permission, created_at, updated_at)
VALUES
    ('a3700001-0000-4000-8000-000000000001', 'media.capture_screenshot',
     'Capture a real web page through the platform render service and ingest the screenshot as caller-owned media. Editorial capture is anonymous and honest always: no stealth, no CAPTCHA solving, no proxies — a page that walls the capture is simply not captured (screenshot_target_walled); use host-side capture plus media.ingest_bytes for such pages. Returns media_id, serve_url (the stable embed URL — use this in content bodies, never the display-time url), width, height, final_url, captured_at.',
     'agent_media',
     '{"handler":"MediaCaptureScreenshot","is_blocked":false,"parameters":{"type":"object","required":["url","alt_text"],"properties":{"client_operation_id":{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload \u2014 the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."},"url":{"type":"string","description":"Page URL to capture (http/https only, SSRF-validated)"},"alt_text":{"type":"string","description":"REQUIRED accessibility alt text \u2014 describe what the capture shows, e.g. ''The IRCC study permit application page on canada.ca''"},"caption":{"type":"string","description":"Caption applied after ingest"},"full_page":{"type":"boolean","description":"Capture the full scrollable page (capped at 8000px tall) instead of the viewport"},"viewport_width":{"type":"integer","description":"Viewport width in px \u2014 default 1440"},"viewport_height":{"type":"integer","description":"Viewport height in px \u2014 default 900"},"wait_selector":{"type":"string","description":"CSS selector to wait for before capturing"},"format":{"type":"string","description":"png (default) or jpeg"}}},"description":"Capture a real web page as caller-owned media.","function_name":"media.capture_screenshot","requires_hitl":false,"reads_user_data":false,"writes_user_data":true,"mcp_annotations":{"read_only_hint":false,"destructive_hint":false,"idempotent_hint":false,"open_world_hint":true}}'::jsonb,
     true, 'media.upload', now(), now()),
    ('a3700001-0000-4000-8000-000000000002', 'media.generate_image',
     'Generate editorial illustration through the platform image generation chain, metered per image against the caller''s daily AI budget. Prompts are wrapped server-side with non-overridable editorial constraints: flat/painterly illustrative style only — never photorealistic people or faces, never documents/passports/forms, never fake screenshots or user interfaces. Generated imagery is decorative illustration for articles, never evidence. Returns per-image media_id, serve_url (the stable embed URL — use this in content bodies), width, height, plus total cost_usd.',
     'agent_media',
     '{"handler":"MediaGenerateImage","is_blocked":false,"parameters":{"type":"object","required":["prompt","alt_text"],"properties":{"client_operation_id":{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload \u2014 the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."},"prompt":{"type":"string","description":"Subject of the illustration \u2014 style constraints are applied server-side"},"alt_text":{"type":"string","description":"REQUIRED accessibility alt text \u2014 describe what the illustration shows"},"caption":{"type":"string","description":"Caption applied after ingest"},"size":{"type":"string","description":"1024x1024 (default), 1536x1024 (landscape), or 1024x1536 (portrait)"},"quality":{"type":"string","description":"low, medium (default), or high \u2014 cost scales with quality"},"count":{"type":"integer","description":"Images to generate \u2014 1 (default) to 4"}}},"description":"Generate metered editorial illustration.","function_name":"media.generate_image","requires_hitl":false,"reads_user_data":false,"writes_user_data":true,"mcp_annotations":{"read_only_hint":false,"destructive_hint":false,"idempotent_hint":false,"open_world_hint":true}}'::jsonb,
     true, 'media.generate', now(), now()),
    ('a3700001-0000-4000-8000-000000000003', 'media.ingest_bytes',
     'Ingest image bytes into the caller''s media library — the terminal-lane path for host-generated images, host-captured screenshots, edited diagrams, or any asset whose bytes exist only on the agent host. The identical member ingestion pipeline as media.ingest_url applies: content-sniffed MIME validation, media.max_upload_mb size cap, raster optimization, virus-scan enqueue. Returns media_id, serve_url (the stable embed URL — use this in content bodies), mime_type, file_size_bytes.',
     'agent_media',
     '{"handler":"MediaIngestBytes","is_blocked":false,"parameters":{"type":"object","required":["data_base64","filename"],"properties":{"client_operation_id":{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload \u2014 the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."},"data_base64":{"type":"string","description":"Base64-encoded image bytes \u2014 rejected when the decoded payload exceeds media.max_upload_mb"},"filename":{"type":"string","description":"Filename with extension \u2014 hints the container format when MIME sniffing is inconclusive"},"alt_text":{"type":"string","description":"Accessibility alt text applied after ingest"},"caption":{"type":"string","description":"Caption applied after ingest"}}},"description":"Ingest caller-supplied image bytes.","function_name":"media.ingest_bytes","requires_hitl":false,"reads_user_data":false,"writes_user_data":true,"mcp_annotations":{"read_only_hint":false,"destructive_hint":false,"idempotent_hint":false,"open_world_hint":false}}'::jsonb,
     true, 'media.upload', now(), now())
ON CONFLICT (name) DO UPDATE SET description = EXCLUDED.description, category = EXCLUDED.category, config = EXCLUDED.config, is_enabled = EXCLUDED.is_enabled, required_permission = EXCLUDED.required_permission;

-- serve_url response contract — existing media tools gain the stable
-- embed URL field; their catalog descriptions must say so explicitly
-- because descriptions are part of the caller contract (§103).
UPDATE public.ai_tools
SET description = description || ' Responses include serve_url — the stable embed URL for content bodies; the url field is display-time only and must never be embedded.'
WHERE name IN ('media.ingest_url', 'media.list', 'media.get')
  AND description NOT LIKE '%serve_url%';

COMMIT;
