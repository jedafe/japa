-- 001373_ai_providers_openai_images.up.sql
-- Ref: .jeos/specs/2026-12-31-content-imagery.md (§6.1)
--
-- Widen ai_providers.provider_type CHECK for 'openai-images'. The imagery
-- spec defines the type and the provider factory implements it, but no
-- migration ever added it to the constraint — every INSERT of an image
-- generation provider failed at the schema layer in every environment.
-- Found by production end-to-end verification of media.generate_image.

BEGIN;

ALTER TABLE ai_providers
    DROP CONSTRAINT ai_providers_provider_type_check;

ALTER TABLE ai_providers
    ADD CONSTRAINT ai_providers_provider_type_check
    CHECK (provider_type = ANY (ARRAY[
        'xiaomi'::text,
        'openai'::text,
        'openai-images'::text,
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
