-- 001351_content_grounding_verification.up.sql
-- ADR-145 System One content-grounding verification rollout settings. The
-- backend defaults to off; enabling is an explicit Control Plane rollout
-- after evaluation. Code carries the same fallback values so behavior is
-- safe before/without the seeds.
--
-- Ref: .jeos/specs/2026-12-18-content-grounding-verification.md
--      .jeos/adr/ADR-145-systemone-typed-judgments.md

BEGIN;

INSERT INTO system_settings (key, value) VALUES
    ('content.grounding_verification_backend',               to_jsonb('off'::text)),
    ('content.grounding_verification_model',                 to_jsonb(''::text)),
    ('content.grounding_verification_timeout_ms',            to_jsonb(8000)),
    ('content.grounding_verification_max_fields',            to_jsonb(8)),
    ('content.grounding_verification_max_prose_chars',       to_jsonb(12000)),
    ('content.grounding_verification_contradict_threshold',  to_jsonb(0.6)),
    ('content.grounding_verification_fabrication_threshold', to_jsonb(0.5))
ON CONFLICT (key) DO NOTHING;

COMMIT;
