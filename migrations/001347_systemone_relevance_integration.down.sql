-- Reverse 001347_systemone_relevance_integration: remove the seeded rollout
-- keys. Any operator customization of these keys is intentionally discarded
-- on rollback, matching the existing settings-seed migration convention.

-- The provider CHECK rollback deliberately does not delete or rewrite
-- operator-created provider rows. If a typesafe row exists, restoring the old
-- constraint fails closed and the operator must first remove or retype that
-- row, matching prior provider-type widening migrations.

BEGIN;

DELETE FROM system_settings
WHERE key IN (
    'intel.relevance.classifier_backend',
    'intel.relevance.systemone_on_threshold',
    'intel.relevance.systemone_off_threshold',
    'intel.relevance.systemone_timeout_ms',
    'ai.provider.typesafe.cost_per_1k_tokens_usd'
);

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
        'custom'::text
    ]));

COMMIT;
