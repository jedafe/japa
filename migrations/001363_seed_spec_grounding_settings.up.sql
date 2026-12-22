-- 001363_seed_spec_grounding_settings.up.sql
-- Seeds the spec-grounded generation knobs so they are visible/administrable
-- in Control → Settings. The composer falls back to these same defaults when
-- unset; seeding makes the contract explicit. The master reachability toggle
-- (generation.spec_grounding) lives in feature_flags per the platform toggle
-- rule, not here.
--
-- Ref: japaconnect-engineering/specs/2026-12-22-spec-grounded-generation.md
-- Ref: japaconnect-engineering/conventions/system-settings-catalog.md

BEGIN;

INSERT INTO system_settings (key, value) VALUES
    ('generation.spec_grounding.topk', '6'),
    ('generation.spec_grounding.min_similarity', '0.35'),
    ('generation.spec_grounding.max_tokens', '2400')
ON CONFLICT (key) DO NOTHING;

COMMIT;
