-- 001359_cli_provider_types.down.sql — restore the pre-cli constraint set.
-- Rows using cli types must be removed before rolling back.

BEGIN;

DELETE FROM ai_providers WHERE provider_type IN ('claudecli', 'codexcli', 'devincli');

ALTER TABLE ai_providers
    DROP CONSTRAINT ai_providers_provider_type_check;

ALTER TABLE ai_providers
    ADD CONSTRAINT ai_providers_provider_type_check
    CHECK (provider_type = ANY (ARRAY[
        'xiaomi'::text,
        'openai'::text,
        'groq'::text,
        'ollama'::text,
        'anthropic'::text,
        'devin'::text,
        'cursor'::text,
        'perplexity'::text,
        'custom'::text,
        'typesafe'::text
    ]));

COMMIT;
