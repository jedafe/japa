-- 001369_media_ai_provenance.up.sql
-- Content imagery provenance (spec 2026-12-31-content-imagery §4).
--
-- media.provenance carries machine provenance for non-stock imagery as a
-- jsonb bag keyed by kind:
--   screenshot — captured_url/final_url/captured_at/capture_service/
--                viewport/full_page
--   generated  — provider/model/prompt/revised_prompt/size/quality/
--                generated_at
-- Stock attribution stays in the existing source_* columns, which remain
-- authoritative there; provenance is empty for stock and for direct user
-- uploads. The column is operator/audit metadata — never serialized into
-- reader-facing copy — and erases with the row through the existing GDPR
-- media cleanup.
--
-- ai_usage_log.meta carries non-token usage parameters so per-image
-- generation rows (zero tokens, real cost_usd) stay auditable:
--   {size, quality, count} for task_type image_generation.
--
-- Both are constant-default jsonb additions — no table rewrite.
--
-- Ref: japaconnect-engineering/specs/2026-12-31-content-imagery.md

BEGIN;

ALTER TABLE media
    ADD COLUMN provenance jsonb NOT NULL DEFAULT '{}'::jsonb;

ALTER TABLE ai_usage_log
    ADD COLUMN meta jsonb NOT NULL DEFAULT '{}'::jsonb;

COMMIT;
