-- 001347_systemone_relevance_integration.up.sql
-- ADR-145 System One relevance pilot settings. Code has safe fallbacks for
-- every key; the seeds make the rollout controls visible and editable in
-- Control → Settings without a deploy.
--
-- Ref: .jeos/specs/2026-12-16-intel-systemone-relevance.md
--      .jeos/adr/ADR-145-systemone-typed-judgments.md

BEGIN;

-- ai_providers.provider_type is database-constrained. Widen the enum-like
-- CHECK so Control Plane provider rows can use the ADR-145 typed-judgment
-- backend.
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

INSERT INTO system_settings (key, value) VALUES
    ('intel.relevance.classifier_backend',           to_jsonb('auto'::text)),
    ('intel.relevance.systemone_on_threshold',       to_jsonb(0.65)),
    ('intel.relevance.systemone_off_threshold',      to_jsonb(0.35)),
    ('intel.relevance.systemone_timeout_ms',         to_jsonb(8000)),
    ('ai.provider.typesafe.cost_per_1k_tokens_usd',  to_jsonb(0.000042))
ON CONFLICT (key) DO NOTHING;

COMMIT;
