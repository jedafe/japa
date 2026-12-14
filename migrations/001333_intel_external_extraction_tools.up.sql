-- 001333_intel_external_extraction_tools.up.sql
-- Seed the external-extraction agent tools (specs/2026-12-14-external-intel-extraction.md):
-- the read half (raw documents, canonical extraction schemas) and the write
-- half (intel.extract_external) of the operator-driven extraction loop that
-- runs in an external agent session instead of the server-side extraction
-- provider.
--
-- RBAC reuses existing nodes — no new permission keys are minted. The reads
-- gate on intel.review.view (the node that already exposes extractions and
-- evidence in the review UI); the write gates on intel.review.edit because
-- external extraction IS a review edit performed by machine. Lane scoping
-- per the ADR-144 amendment: intel.extract_external carries the new
-- agent.write.intel lane — unlike the full-write-only generation trio it
-- spends the operator's own agent-session budget, not server-side provider
-- budget.

BEGIN;

INSERT INTO public.ai_tools (id, name, description, category, config, is_enabled, required_permission, created_at, updated_at)
VALUES
    ('a3330001-0000-4000-8000-000000000001', 'intel.raw_document.get',
     'Read a single raw crawled intel document: body as base64, content hash/type, HTTP status, and fetch metadata. This is the extraction input for the external-extraction workflow — decode the body, extract in your session, and submit through intel.extract_external.',
     'agent_intelligence',
     '{"handler":"IntelRawDocumentGet","is_blocked":false,"parameters":{"type":"object","required":["id"],"properties":{"id":{"type":"string","description":"UUID of the raw document to read"}}},"description":"Read a single raw crawled intel document including its body as base64.","function_name":"intel.raw_document.get","requires_hitl":false,"reads_user_data":false,"writes_user_data":false,"mcp_annotations":{"read_only_hint":true,"destructive_hint":false,"idempotent_hint":true,"open_world_hint":false}}'::jsonb,
     true, 'intel.review.view', now(), now()),

    ('a3330001-0000-4000-8000-000000000002', 'intel.extraction_schema.get',
     'Read the canonical extraction schema for an intel entity type exactly as the backend extraction registry defines it: field names, types, required flags, enum values, plus the per-field {value, confidence, evidence} triple contract. Fetch this before extracting — never hardcode a schema copy.',
     'agent_intelligence',
     '{"handler":"IntelExtractionSchemaGet","is_blocked":false,"parameters":{"type":"object","required":["entity_type"],"properties":{"entity_type":{"type":"string","description":"The intel_records entity_type to look up (e.g. scholarship, job, visa, remittance)"}}},"description":"Read the canonical extraction schema for an intel entity type.","function_name":"intel.extraction_schema.get","requires_hitl":false,"reads_user_data":false,"writes_user_data":false,"mcp_annotations":{"read_only_hint":true,"destructive_hint":false,"idempotent_hint":true,"open_world_hint":false}}'::jsonb,
     true, 'intel.review.view', now(), now()),

    ('a3330001-0000-4000-8000-000000000003', 'intel.extract_external',
     'Submit externally produced extraction onto an intel record: merges per-field {value, confidence, evidence} triples into the record extracted payload after strict schema validation, writes the review-log audit entry, and advances review_required stubs to extracted. Every non-null value requires non-empty evidence (the hallucination guard, enforced). Only review_required/extracted/deduped records are valid targets. The record stays in the review queue — approval is a human act in the control panel; this tool never approves or promotes. Exact retries should carry the original client_operation_id so the executor replays the first response and never double-writes the review log.',
     'agent_intelligence',
     '{"handler":"IntelExtractExternal","is_blocked":false,"parameters":{"type":"object","required":["record_id","extracted"],"properties":{"record_id":{"type":"string","description":"UUID of the intel record to merge extraction onto"},"extracted":{"type":"object","description":"Non-empty object of {field: {value, confidence, evidence}} extraction triples validated against the canonical schema for the record entity_type (fetch intel.extraction_schema.get first). Flat field values are rejected — the triple shape is mandatory."},"external_extractor":{"type":"string","maxLength":128,"description":"Optional identity string recorded in the audit note, e.g. japa-publisher/0.3"},"client_operation_id":{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical extraction submission (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice — and never double-writes the review log. Never reuse a key with a different payload — the call fails with idempotency_key_reuse."}}},"description":"Merge externally produced extraction onto an intel record under schema validation, audit, and the pre-review status contract.","function_name":"intel.extract_external","requires_hitl":false,"reads_user_data":false,"writes_user_data":true,"mcp_annotations":{"read_only_hint":false,"destructive_hint":false,"idempotent_hint":false,"open_world_hint":false}}'::jsonb,
     true, 'intel.review.edit', now(), now())
ON CONFLICT (name) DO UPDATE SET description = EXCLUDED.description, category = EXCLUDED.category, config = EXCLUDED.config, is_enabled = EXCLUDED.is_enabled, required_permission = EXCLUDED.required_permission;

COMMIT;
