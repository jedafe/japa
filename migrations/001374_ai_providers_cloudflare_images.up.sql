-- 001374_ai_providers_cloudflare_images.up.sql
-- Ref: .jeos/specs/2026-12-31-content-imagery.md (§6.5)
--
-- Widen ai_providers.provider_type CHECK for 'cloudflare-images' — the
-- Cloudflare Workers AI backend (FLUX family) joining openai-images as
-- the second image-only provider type.

BEGIN;

ALTER TABLE ai_providers
    DROP CONSTRAINT ai_providers_provider_type_check;

ALTER TABLE ai_providers
    ADD CONSTRAINT ai_providers_provider_type_check
    CHECK (provider_type = ANY (ARRAY[
        'xiaomi'::text,
        'openai'::text,
        'openai-images'::text,
        'cloudflare-images'::text,
        'groq'::text,
        'ollama'::text,
        'anthropic'::text,
        'devin'::text,
        'cursor'::text,
        'perplexity'::text,
        'custom'::text,
        'typesafe'::text,
        'claudecli'::text,
        'codexcli'::text,
        'devincli'::text
    ]));

COMMIT;
