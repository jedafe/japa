-- studio.sql — AI Content Studio batch/job creation queries (§75).
-- Batch creation is transactional with its jobs: either the batch and every
-- job commit together or nothing does — partial batches previously caused
-- campaign items to link to the wrong studio jobs by positional index
-- (§104 Concurrency amendment, 2026-12-12).

-- name: CreateStudioBatch :one
INSERT INTO studio_batches (name, description, created_by) VALUES (@name, @description, @created_by)
RETURNING id, name, description, created_by, created_at;

-- name: CreateStudioJob :one
INSERT INTO studio_jobs (batch_id, persona_id, content_type, guide_category,
                         topic_prompt, target_space_id, target_tags, intel_record_id,
                         ai_model, voice_id, created_by)
VALUES (@batch_id, @persona_id, @content_type, @guide_category,
        @topic_prompt, @target_space_id, @target_tags, @intel_record_id,
        @ai_model, @voice_id, @created_by)
RETURNING id, batch_id, persona_id, content_type, guide_category,
          topic_prompt, target_space_id, target_tags, intel_record_id,
          ai_model, voice_id, status, draft_content_id,
          review_id, generated_at, reviewed_at, published_at, error_message,
          created_by, created_at;
