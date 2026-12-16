-- 001348_systemone_extraction_assist.up.sql
-- ADR-145 System One extraction-assist rollout settings. The backend defaults
-- to off; enabling is an explicit Control Plane rollout after evaluation.
-- Code carries the same fallback values so behavior is safe before/without
-- the seeds.
--
-- Ref: .jeos/specs/2026-12-16-intel-systemone-extraction-assist.md
--      .jeos/adr/ADR-145-systemone-typed-judgments.md

BEGIN;

INSERT INTO system_settings (key, value) VALUES
    ('intel.extraction_assist_backend',              to_jsonb('off'::text)),
    ('intel.extraction_assist_model',                to_jsonb(''::text)),
    ('intel.extraction_assist_timeout_ms',           to_jsonb(8000)),
    ('intel.extraction_assist_max_records',          to_jsonb(3)),
    ('intel.extraction_assist_max_fields',           to_jsonb(8)),
    ('intel.extraction_assist_max_evidence_chars',   to_jsonb(1200)),
    ('intel.extraction_assist_support_threshold',    to_jsonb(0.65)),
    ('intel.extraction_assist_contradict_threshold', to_jsonb(0.35))
ON CONFLICT (key) DO NOTHING;

COMMIT;
