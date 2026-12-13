-- SOP Generator — templates, samples, drafts, field dictionary

-- name: ListPublishedSOPTemplates :many
-- Optional filters use the empty/zero-disable truth table of the
-- pre-conversion dynamic WHERE: NULL dest disables the destination arm,
-- '' purpose disables the purpose arm.
SELECT id, destination_space_id, purpose, title, structure, status, is_active,
       ai_generated, created_at, updated_at
FROM sop_templates
WHERE status = 'published' AND is_active
  AND (sqlc.narg(destination_space_id)::uuid IS NULL OR destination_space_id = sqlc.narg(destination_space_id) OR destination_space_id IS NULL)
  AND (sqlc.narg(purpose)::text = '' OR purpose = sqlc.narg(purpose))
ORDER BY title;

-- name: CountPublishedSOPSamples :one
SELECT count(*) FROM sop_samples p
WHERE p.status = 'published'
  AND (sqlc.narg(destination_space_id)::uuid IS NULL OR p.destination_space_id = sqlc.narg(destination_space_id))
  AND (sqlc.narg(program_level)::text = '' OR p.program_level = sqlc.narg(program_level))
  AND (sqlc.narg(field_of_study)::text = '' OR p.field_of_study = sqlc.narg(field_of_study));

-- name: ListPublishedSOPSamples :many
SELECT p.id, p.destination_space_id, s.name AS destination_name, p.program_level,
       p.field_of_study, p.title, p.body, p.word_count, p.status,
       p.ai_generated, p.is_japabot_indexed, p.created_at
FROM sop_samples p
LEFT JOIN spaces s ON s.id = p.destination_space_id
WHERE p.status = 'published'
  AND (sqlc.narg(destination_space_id)::uuid IS NULL OR p.destination_space_id = sqlc.narg(destination_space_id))
  AND (sqlc.narg(program_level)::text = '' OR p.program_level = sqlc.narg(program_level))
  AND (sqlc.narg(field_of_study)::text = '' OR p.field_of_study = sqlc.narg(field_of_study))
ORDER BY p.created_at DESC LIMIT @lim OFFSET @off;

-- name: GetPublishedSOPSample :one
SELECT p.id, p.destination_space_id, s.name AS destination_name, p.program_level,
       p.field_of_study, p.title, p.body, p.word_count, p.status,
       p.ai_generated, p.is_japabot_indexed, p.created_at
FROM sop_samples p
LEFT JOIN spaces s ON s.id = p.destination_space_id
WHERE p.id = @id AND p.status = 'published';

-- name: CreateSOPDraft :one
INSERT INTO sop_drafts
  (user_id, destination_space_id, purpose, program, institution, title, inputs, ai_prompt_hash, status)
VALUES (@user_id, @destination_space_id, @purpose, @program, @institution, @title, @inputs, @ai_prompt_hash, 'queued')
RETURNING id;

-- name: GetSOPDraft :one
SELECT id, user_id, destination_space_id, purpose, program, institution,
       title, inputs, generated_text, status, ai_model, ai_prompt_hash, version, created_at, updated_at
FROM sop_drafts
WHERE id = @id AND deleted_at IS NULL;

-- name: CountSOPDrafts :one
SELECT count(*) FROM sop_drafts WHERE user_id = @user_id AND deleted_at IS NULL;

-- name: ListSOPDrafts :many
SELECT id, user_id, destination_space_id, purpose, program, institution,
       title, inputs, generated_text, status, ai_model, version, created_at, updated_at
FROM sop_drafts
WHERE user_id = @user_id AND deleted_at IS NULL
ORDER BY created_at DESC
LIMIT @lim OFFSET @off;

-- name: UpdateSOPDraft :execrows
UPDATE sop_drafts SET
  title = COALESCE(sqlc.narg(title), title),
  program = COALESCE(sqlc.narg(program), program),
  institution = COALESCE(sqlc.narg(institution), institution),
  generated_text = COALESCE(sqlc.narg(generated_text), generated_text),
  version = version + 1,
  updated_at = now()
WHERE id = @id AND user_id = @user_id AND deleted_at IS NULL;

-- name: SoftDeleteSOPDraft :execrows
UPDATE sop_drafts SET deleted_at = now(), updated_at = now()
WHERE id = @id AND user_id = @user_id AND deleted_at IS NULL;

-- name: MarkSOPDraftGenerated :execrows
UPDATE sop_drafts
SET generated_text = @generated_text, ai_model = sqlc.narg(ai_model), status = 'generated', updated_at = now()
WHERE id = @id AND status = 'queued';

-- name: MarkSOPDraftFailed :exec
UPDATE sop_drafts SET status = 'failed', updated_at = now()
WHERE id = @id AND status = 'queued';

-- name: CountSOPDraftsThisMonth :one
SELECT count(*) FROM sop_drafts
WHERE user_id = @user_id AND deleted_at IS NULL
  AND created_at >= date_trunc('month', now());

-- name: ListAllSOPTemplates :many
SELECT id, destination_space_id, purpose, title, structure, status, is_active,
       ai_generated, created_at, updated_at
FROM sop_templates
ORDER BY updated_at DESC
LIMIT @lim OFFSET @off;

-- name: CreateSOPTemplate :one
INSERT INTO sop_templates
  (destination_space_id, purpose, title, structure, status, ai_generated)
VALUES (@destination_space_id, @purpose, @title, @structure, @status, @ai_generated)
RETURNING id;

-- name: ApproveSOPSample :execrows
UPDATE sop_samples
SET status = 'published', hitl_reviewed_by = @reviewer_id, hitl_reviewed_at = now(),
    hitl_review_notes = NULLIF(@notes, ''), updated_at = now()
WHERE id = @id;

-- name: ApproveSOPTemplate :execrows
UPDATE sop_templates
SET status = 'published', hitl_reviewed_by = @reviewer_id, hitl_reviewed_at = now(),
    hitl_review_notes = NULLIF(@notes, ''), updated_at = now()
WHERE id = @id;

-- name: RejectSOPTemplate :execrows
UPDATE sop_templates SET status = 'rejected', updated_at = now()
WHERE id = @id;

-- name: RejectSOPSample :execrows
UPDATE sop_samples
SET status = 'rejected', hitl_reviewed_by = @reviewer_id, hitl_reviewed_at = now(),
    hitl_review_notes = NULLIF(@notes, ''), updated_at = now()
WHERE id = @id;

-- name: UpdateSOPTemplate :execrows
UPDATE sop_templates SET
  destination_space_id = COALESCE(sqlc.narg(destination_space_id), destination_space_id),
  purpose = COALESCE(NULLIF(sqlc.narg(purpose)::text, ''), purpose),
  title = COALESCE(NULLIF(sqlc.narg(title)::text, ''), title),
  structure = COALESCE(sqlc.narg(structure), structure),
  is_active = COALESCE(sqlc.narg(is_active), is_active),
  updated_at = now()
WHERE id = @id;

-- name: DeleteSOPTemplate :execrows
DELETE FROM sop_templates
WHERE id = @id AND status IN ('draft','ai_draft','pending','rejected');

-- name: CountAdminSOPSamples :one
SELECT count(*) FROM sop_samples s
WHERE true
  AND (sqlc.narg(destination_space_id)::uuid IS NULL OR s.destination_space_id = sqlc.narg(destination_space_id))
  AND (sqlc.narg(status)::text = '' OR s.status = sqlc.narg(status));

-- name: ListAdminSOPSamples :many
SELECT s.id, s.destination_space_id, sp.name AS destination_name, s.program_level,
       s.field_of_study, s.title, s.body, s.word_count, s.status,
       s.ai_generated, s.is_japabot_indexed, s.created_at
FROM sop_samples s
LEFT JOIN spaces sp ON sp.id = s.destination_space_id
WHERE true
  AND (sqlc.narg(destination_space_id)::uuid IS NULL OR s.destination_space_id = sqlc.narg(destination_space_id))
  AND (sqlc.narg(status)::text = '' OR s.status = sqlc.narg(status))
ORDER BY s.updated_at DESC LIMIT @lim OFFSET @off;

-- name: CreateSOPSample :one
INSERT INTO sop_samples
  (destination_space_id, program_level, field_of_study, title, body,
   word_count, status, ai_generated)
VALUES (@destination_space_id, @program_level, @field_of_study, @title, @body, @word_count, @status, @ai_generated)
RETURNING id;

-- name: UpdateSOPSample :execrows
UPDATE sop_samples SET
  destination_space_id = COALESCE(sqlc.narg(destination_space_id), destination_space_id),
  program_level = COALESCE(NULLIF(sqlc.narg(program_level)::text, ''), program_level),
  field_of_study = COALESCE(sqlc.narg(field_of_study), field_of_study),
  title = COALESCE(NULLIF(sqlc.narg(title)::text, ''), title),
  body = COALESCE(NULLIF(sqlc.narg(body), ''), body),
  word_count = COALESCE(sqlc.narg(word_count), word_count),
  updated_at = now()
WHERE id = @id;

-- name: DeleteSOPSample :execrows
DELETE FROM sop_samples
WHERE id = @id AND status IN ('draft','ai_draft','pending','rejected');

-- name: ListActiveSOPFields :many
SELECT id, name, is_active, sort_order, created_at, updated_at
FROM sop_fields
WHERE is_active
ORDER BY sort_order, lower(name);

-- name: CountAdminSOPFields :one
SELECT count(*) FROM sop_fields
WHERE true
  AND (sqlc.narg(name_search)::text = '' OR name ILIKE '%' || sqlc.narg(name_search) || '%');

-- name: ListAdminSOPFields :many
SELECT id, name, is_active, sort_order, created_at, updated_at
FROM sop_fields
WHERE true
  AND (sqlc.narg(name_search)::text = '' OR name ILIKE '%' || sqlc.narg(name_search) || '%')
ORDER BY sort_order, lower(name) LIMIT @lim OFFSET @off;

-- name: CreateSOPField :one
INSERT INTO sop_fields (name, is_active, sort_order)
VALUES (@name, @is_active, @sort_order)
RETURNING id;

-- name: UpdateSOPField :execrows
UPDATE sop_fields SET
  name = COALESCE(NULLIF(sqlc.narg(name)::text, ''), name),
  is_active = COALESCE(sqlc.narg(is_active), is_active),
  sort_order = COALESCE(sqlc.narg(sort_order), sort_order),
  updated_at = now()
WHERE id = @id;

-- name: EnsureSOPField :exec
INSERT INTO sop_fields (name)
VALUES (@name)
ON CONFLICT DO NOTHING;
