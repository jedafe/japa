-- 001328_agent_write_idempotency_schema.up.sql
-- Declare client_operation_id in the input schema of every write-classified
-- agent tool (§103 schema discoverability amendment, 2026-12-12).
--
-- The executor has extracted the key from raw arguments since migration
-- 001309, but no tool schema declared it — strict-validating MCP hosts could
-- strip the protection client-side, and agents could not discover the
-- contract from tools/list. Write-classified mirrors the MCP annotation
-- resolution: writes_user_data unless mcp_annotations.read_only_hint
-- overrides it. The server additionally runs a startup enrichment pass over
-- the same rule, so any future row that misses the declaration is patched in
-- memory at boot; this migration makes the stored catalog self-describing.
--
-- The UPDATEs are name-scoped (the catalog-replay contract test requires
-- it); the name sets are exactly the write-classified rows at this point in
-- the migration chain. Tools seeded later declare the property in their own
-- INSERT (see 001329 content.campaign.run).

BEGIN;

-- academy.* (9 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('academy.lessons.create', 'academy.lessons.reorder', 'academy.lessons.update', 'academy.modules.create', 'academy.modules.delete', 'academy.modules.reorder', 'academy.modules.update', 'academy.tracks.create', 'academy.tracks.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- appointment_alert.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('appointment_alert.assign_geo', 'appointment_alert.create', 'appointment_alert.delete', 'appointment_alert.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- arrival_checklist.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('arrival_checklist.assign_geo', 'arrival_checklist.create', 'arrival_checklist.delete', 'arrival_checklist.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- attestation_guide.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('attestation_guide.assign_geo', 'attestation_guide.create', 'attestation_guide.delete', 'attestation_guide.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- calendar_entry.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('calendar_entry.assign_geo', 'calendar_entry.create', 'calendar_entry.delete', 'calendar_entry.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- comments.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('comments.create', 'comments.delete', 'comments.update', 'comments.vote')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- community_organisation.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('community_organisation.assign_geo', 'community_organisation.create', 'community_organisation.delete', 'community_organisation.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- comparison.* (5 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('comparison.add_dimension', 'comparison.create', 'comparison.fill_values', 'comparison.promote', 'comparison.refresh')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- content.* (11 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('content.add_tags', 'content.bulk_create', 'content.bulk_publish', 'content.campaign.create', 'content.create', 'content.create_draft', 'content.delete', 'content.publish', 'content.regenerate_from_source', 'content.remove_tags', 'content.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- credential_pathway.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('credential_pathway.assign_geo', 'credential_pathway.create', 'credential_pathway.delete', 'credential_pathway.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- credential_profession.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('credential_profession.assign_geo', 'credential_profession.create', 'credential_profession.delete', 'credential_profession.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- cv_formatter.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('cv_formatter.assign_geo', 'cv_formatter.create', 'cv_formatter.delete', 'cv_formatter.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- digest_edition.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('digest_edition.assign_geo', 'digest_edition.create', 'digest_edition.delete', 'digest_edition.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- docs.* (6 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('docs.approve', 'docs.create', 'docs.delete', 'docs.organize', 'docs.publish', 'docs.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- eca_guide.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('eca_guide.assign_geo', 'eca_guide.create', 'eca_guide.delete', 'eca_guide.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- embassy.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('embassy.assign_geo', 'embassy.create', 'embassy.delete', 'embassy.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- forum.* (8 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('forum.replies.create', 'forum.replies.delete', 'forum.replies.update', 'forum.threads.create', 'forum.threads.delete', 'forum.threads.solve', 'forum.threads.update', 'forum.vote')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- housing_guide.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('housing_guide.assign_geo', 'housing_guide.create', 'housing_guide.delete', 'housing_guide.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- language_test.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('language_test.assign_geo', 'language_test.create', 'language_test.delete', 'language_test.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- language_test_requirement.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('language_test_requirement.assign_geo', 'language_test_requirement.create', 'language_test_requirement.delete', 'language_test_requirement.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- mentorship_connection.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('mentorship_connection.assign_geo', 'mentorship_connection.create', 'mentorship_connection.delete', 'mentorship_connection.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- mutual_aid.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('mutual_aid.assign_geo', 'mutual_aid.create', 'mutual_aid.delete', 'mutual_aid.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- planning_group.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('planning_group.assign_geo', 'planning_group.create', 'planning_group.delete', 'planning_group.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- pof_requirement.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('pof_requirement.assign_geo', 'pof_requirement.create', 'pof_requirement.delete', 'pof_requirement.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- processing_time.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('processing_time.assign_geo', 'processing_time.create', 'processing_time.delete', 'processing_time.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- readiness_assessment.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('readiness_assessment.assign_geo', 'readiness_assessment.create', 'readiness_assessment.delete', 'readiness_assessment.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- remittance_provider.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('remittance_provider.assign_geo', 'remittance_provider.create', 'remittance_provider.delete', 'remittance_provider.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- remittance_rate.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('remittance_rate.assign_geo', 'remittance_rate.create', 'remittance_rate.delete', 'remittance_rate.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- roadmap.* (8 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('roadmap.entries.ingest', 'roadmap.item.create', 'roadmap.item.set_status', 'roadmap.item.update', 'roadmap.release.attach_items', 'roadmap.release.create', 'roadmap.release.set_status', 'roadmap.release.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- scam_report.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('scam_report.assign_geo', 'scam_report.create', 'scam_report.delete', 'scam_report.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- scholarship.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('scholarship.assign_geo', 'scholarship.create', 'scholarship.delete', 'scholarship.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- sop_sample.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('sop_sample.assign_geo', 'sop_sample.create', 'sop_sample.delete', 'sop_sample.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- sop_template.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('sop_template.assign_geo', 'sop_template.create', 'sop_template.delete', 'sop_template.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- tax_obligation_guide.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('tax_obligation_guide.assign_geo', 'tax_obligation_guide.create', 'tax_obligation_guide.delete', 'tax_obligation_guide.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- tax_treaty_pair.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('tax_treaty_pair.assign_geo', 'tax_treaty_pair.create', 'tax_treaty_pair.delete', 'tax_treaty_pair.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- travel_provider.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('travel_provider.assign_geo', 'travel_provider.create', 'travel_provider.delete', 'travel_provider.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- visa_route.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('visa_route.assign_geo', 'visa_route.create', 'visa_route.delete', 'visa_route.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- visa_timeline.* (4 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('visa_timeline.assign_geo', 'visa_timeline.create', 'visa_timeline.delete', 'visa_timeline.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- wiki_page.* (6 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('wiki_page.assign_geo', 'wiki_page.create', 'wiki_page.delete', 'wiki_page.review_revision', 'wiki_page.submit_revision', 'wiki_page.update')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

-- misc.* (37 tools)
UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,client_operation_id}',
        '{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('crs.calculate', 'crs_draw.create', 'crs_draw.delete', 'crs_draw.update', 'crs_ruleset.create', 'crs_ruleset.delete', 'crs_ruleset.update', 'custom_field_groups.create', 'custom_field_values.bulk_set', 'custom_field_values.set', 'custom_fields.create', 'custom_fields.update', 'eca_provider.create', 'eca_provider.delete', 'eca_provider.update', 'media.delete', 'media.ingest_url', 'media.update', 'menu.create', 'menu.delete', 'menu.update', 'moderation.flag_content', 'personas.create', 'record.update_now', 'settings.set', 'sop_field.create', 'sop_field.delete', 'sop_field.update', 'source.crawl_now', 'source.discover', 'spaces.create', 'spaces.update', 'tools.assign_geo', 'tools.create', 'tools.update', 'user.update_profile', 'wiki.generate_draft')
  AND config->'parameters'->'properties' IS NOT NULL
  AND NOT (config->'parameters'->'properties' ? 'client_operation_id');

COMMIT;
