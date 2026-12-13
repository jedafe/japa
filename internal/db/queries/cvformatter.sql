-- CV formatter queries (§95). Geo-aware per ADR-088: standards keyed by
-- destination space, sessions carry the AI provenance fields.

-- name: ListCVStandards :many
SELECT cs.id, cs.destination_space_id, sp.name AS dest_space_name,
       sp.geo_code AS dest_space_code, cs.recommended_length_pages,
       cs.photo_policy, cs.date_format, cs.recommended_sections,
       cs.tone_guidance, cs.common_pitfalls, cs.created_at, cs.updated_at
FROM cv_standards cs
JOIN spaces sp ON sp.id = cs.destination_space_id
ORDER BY sp.name;

-- name: GetCVStandardByDest :one
SELECT cs.id, cs.destination_space_id, sp.name AS dest_space_name,
       sp.geo_code AS dest_space_code, cs.recommended_length_pages,
       cs.photo_policy, cs.date_format, cs.recommended_sections,
       cs.tone_guidance, cs.common_pitfalls, cs.created_at, cs.updated_at
FROM cv_standards cs
JOIN spaces sp ON sp.id = cs.destination_space_id
WHERE cs.destination_space_id = @dest_space_id;

-- name: CreateCVStandard :one
INSERT INTO cv_standards (
    destination_space_id, recommended_length_pages, photo_policy,
    date_format, recommended_sections, tone_guidance, common_pitfalls
) VALUES (@destination_space_id, @recommended_length_pages, @photo_policy, @date_format, @recommended_sections, @tone_guidance, @common_pitfalls)
RETURNING id, destination_space_id, recommended_length_pages, photo_policy,
          date_format, recommended_sections, tone_guidance, common_pitfalls,
          created_at, updated_at;

-- name: UpdateCVStandard :execrows
UPDATE cv_standards
SET recommended_length_pages = @recommended_length_pages,
    photo_policy = @photo_policy,
    date_format = @date_format,
    recommended_sections = @recommended_sections,
    tone_guidance = @tone_guidance,
    common_pitfalls = @common_pitfalls,
    updated_at = now()
WHERE destination_space_id = @destination_space_id;

-- name: DeleteCVStandard :execrows
DELETE FROM cv_standards cs
USING spaces sp
WHERE cs.id = @id
  AND cs.destination_space_id = sp.id;

-- name: DeleteExpiredCVFormatSessions :execrows
DELETE FROM cv_format_sessions WHERE expires_at < now();

-- name: CountUserCVFormatSessionsThisMonth :one
SELECT COUNT(*)
FROM cv_format_sessions
WHERE user_id = @user_id
  AND date_trunc('month', created_at) = date_trunc('month', now());

-- name: CreateCVFormatSession :one
INSERT INTO cv_format_sessions (
    user_id, origin_space_id, destination_space_id,
    input_text, output_format, status, ai_model,
    ai_generated, ai_prompt_hash,
    original_filename, file_storage_path, file_mime_type, file_size_bytes
) VALUES (@user_id, @origin_space_id, @destination_space_id, @input_text, @output_format, 'pending', @ai_model, true, @ai_prompt_hash, @original_filename, @file_storage_path, @file_mime_type, @file_size_bytes)
RETURNING id, user_id, origin_space_id, destination_space_id,
          input_text, output_text, output_format, status, ai_model,
          tokens_used, created_at, expires_at,
          ai_generated, ai_prompt_hash, hitl_reviewed_by,
          hitl_reviewed_at, hitl_review_notes,
          original_filename, file_storage_path, file_mime_type, file_size_bytes;

-- name: GetCVFormatSessionByID :one
SELECT id, user_id, origin_space_id, destination_space_id,
       input_text, output_text, output_format, status, ai_model,
       tokens_used, created_at, expires_at,
       ai_generated, ai_prompt_hash, hitl_reviewed_by,
       hitl_reviewed_at, hitl_review_notes,
       original_filename, file_storage_path, file_mime_type, file_size_bytes
FROM cv_format_sessions
WHERE id = @id;

-- name: UpdateCVFormatSessionStatus :execrows
UPDATE cv_format_sessions
SET status = @status,
    output_text = @output_text,
    tokens_used = @tokens_used,
    ai_model = @ai_model
WHERE id = @id;
