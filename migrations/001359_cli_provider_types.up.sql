-- 001359_cli_provider_types.up.sql
-- Ref: .jeos/specs/2026-12-21-cli-agent-provider-multi.md
--
-- Widen ai_providers.provider_type CHECK for the three CLI-agent provider
-- types. 001358 introduced the capability but missed this constraint —
-- row creation failed at INSERT. The types are the per-kind namespace
-- (claudecli/codexcli/devincli); the interim unified "clicli" never
-- deployed and is deliberately absent.

BEGIN;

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
        'typesafe'::text,
        'claudecli'::text,
        'codexcli'::text,
        'devincli'::text
    ]));

COMMIT;
