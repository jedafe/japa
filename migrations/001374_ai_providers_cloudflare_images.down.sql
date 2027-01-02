-- 001374_ai_providers_cloudflare_images.down.sql — restore the pre-cloudflare
-- constraint set. Rows using the type must be removed before rolling back.

BEGIN;

DELETE FROM ai_providers WHERE provider_type IN ('cloudflare-images');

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
