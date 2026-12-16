-- 001349_systemone_relevance_model_override.up.sql
-- ADR-145 follow-up: System One model IDs are not interchangeable with the
-- legacy generative classifier's chat model IDs. Seed a typed-backend-specific
-- override; intel.relevance.classifier_model remains generative-only.

BEGIN;

INSERT INTO system_settings (key, value) VALUES
    ('intel.relevance.systemone_model', to_jsonb(''::text))
ON CONFLICT (key) DO NOTHING;

COMMIT;
