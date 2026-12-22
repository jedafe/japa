-- 001363_seed_spec_grounding_settings.down.sql

BEGIN;

DELETE FROM system_settings WHERE key IN (
    'generation.spec_grounding.topk',
    'generation.spec_grounding.min_similarity',
    'generation.spec_grounding.max_tokens'
);

COMMIT;
