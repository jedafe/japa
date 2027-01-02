-- 001375_generate_image_style_param.up.sql
-- media.generate_image gains the style parameter in its catalog schema
-- (spec 2026-12-31-content-imagery §7 amendment): "illustrative" (default)
-- or "photographic" — photorealistic atmosphere bounded by the §3.2
-- subject prohibitions. Catalog descriptions and parameter schemas are
-- the caller contract (§103), so the change ships as a migration.
--
-- Ref: .jeos/specs/2026-12-31-content-imagery.md

BEGIN;

UPDATE public.ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,style}',
        '{"type":"string","description":"illustrative (default) — flat/painterly conceptual editorial art; or photographic — photorealistic documentary-style atmosphere: cityscapes, street scenes, architecture, interiors, landscapes, objects, food, textures. Photographic never contains people and never depicts named real landmarks — it evokes place-types, it does not depict facts; use it for destination atmosphere heroes, never for anything evidentiary. Platform constraints are server-wrapped for both styles and cannot be overridden."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name = 'media.generate_image';

-- The description carries the style contract into the caller-facing
-- enumeration (spec §7: catalog descriptions are part of the contract).
UPDATE public.ai_tools
SET description = 'Generate metered editorial imagery in one of two styles — illustrative (default: flat/painterly conceptual art) or photographic (photorealistic atmosphere — cityscapes, architecture, interiors, objects, textures; never people, never named real landmarks, never anything evidentiary). Style constraints are wrapped server-side and cannot be overridden. Returns media_id, serve_url (the stable embed URL — use this in content bodies, never the display-time url), width, height, cost_usd per image.',
    updated_at = now()
WHERE name = 'media.generate_image';

COMMIT;
