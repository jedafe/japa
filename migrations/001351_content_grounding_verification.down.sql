-- Reverse 001351_content_grounding_verification: remove the seeded rollout
-- keys. Operator customization of these keys is intentionally discarded on
-- rollback, matching the existing settings-seed migration convention.

BEGIN;

DELETE FROM system_settings
WHERE key IN (
    'content.grounding_verification_backend',
    'content.grounding_verification_model',
    'content.grounding_verification_timeout_ms',
    'content.grounding_verification_max_fields',
    'content.grounding_verification_max_prose_chars',
    'content.grounding_verification_contradict_threshold',
    'content.grounding_verification_fabrication_threshold'
);

COMMIT;
