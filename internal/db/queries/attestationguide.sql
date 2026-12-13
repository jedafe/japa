-- Attestation guide tool store (§97, ADR-088, guide-tool-binding)

-- name: AttestationSpaceName :one
SELECT name FROM spaces
WHERE id = @id AND deleted_at IS NULL
LIMIT 1;

-- name: AttestationSpaceNamesByIDs :many
SELECT id, name FROM spaces
WHERE id = ANY(@ids::uuid[]) AND deleted_at IS NULL;

-- name: ListAttestationPathways :many
SELECT p.id, p.document_type, p.issuing_space_id, p.destination_space_id,
       p.apostille_required, p.pathway_steps, p.community_last_verified, p.status,
       p.is_active, p.ai_generated, p.ai_model, p.ai_prompt_hash,
       p.hitl_reviewed_by, p.hitl_reviewed_at, p.hitl_review_notes,
       p.is_japabot_indexed, p.created_at, p.updated_at,
       iss.name AS issuing_space_name, iss.geo_code AS issuing_space_code,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code
FROM attestation_pathways p
LEFT JOIN spaces iss ON iss.id = p.issuing_space_id
LEFT JOIN spaces ds ON ds.id = p.destination_space_id
WHERE (@status::text <> '' AND p.status = @status OR @status::text = '' AND p.status = 'published')
  AND (sqlc.narg(is_active)::bool IS NOT NULL AND p.is_active = sqlc.narg(is_active) OR sqlc.narg(is_active)::bool IS NULL AND p.is_active = true)
  AND (@dest_space::uuid IS NULL OR p.destination_space_id = @dest_space)
  AND (NOT CAST(@has_doctype AS bool) OR lower(replace(p.document_type, '_', ' ')) = lower(replace(@document_type, '_', ' ')))
  AND (@issuing_space::uuid IS NULL OR p.issuing_space_id = @issuing_space)
ORDER BY p.updated_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountAttestationPathways :one
SELECT COUNT(*) FROM attestation_pathways p
WHERE (@status::text <> '' AND p.status = @status OR @status::text = '' AND p.status = 'published')
  AND (sqlc.narg(is_active)::bool IS NOT NULL AND p.is_active = sqlc.narg(is_active) OR sqlc.narg(is_active)::bool IS NULL AND p.is_active = true)
  AND (@dest_space::uuid IS NULL OR p.destination_space_id = @dest_space)
  AND (NOT CAST(@has_doctype AS bool) OR lower(replace(p.document_type, '_', ' ')) = lower(replace(@document_type, '_', ' ')))
  AND (@issuing_space::uuid IS NULL OR p.issuing_space_id = @issuing_space);

-- name: GetAttestationPathwayByID :one
SELECT p.id, p.document_type, p.issuing_space_id, p.destination_space_id,
       p.apostille_required, p.pathway_steps, p.community_last_verified, p.status,
       p.is_active, p.ai_generated, p.ai_model, p.ai_prompt_hash,
       p.hitl_reviewed_by, p.hitl_reviewed_at, p.hitl_review_notes,
       p.is_japabot_indexed, p.created_at, p.updated_at,
       iss.name AS issuing_space_name, iss.geo_code AS issuing_space_code,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code
FROM attestation_pathways p
LEFT JOIN spaces iss ON iss.id = p.issuing_space_id
LEFT JOIN spaces ds ON ds.id = p.destination_space_id
WHERE p.id = @id
LIMIT 1;

-- name: GetPublishedAttestationPathwayByID :one
SELECT p.id, p.document_type, p.issuing_space_id, p.destination_space_id,
       p.apostille_required, p.pathway_steps, p.community_last_verified, p.status,
       p.is_active, p.ai_generated, p.ai_model, p.ai_prompt_hash,
       p.hitl_reviewed_by, p.hitl_reviewed_at, p.hitl_review_notes,
       p.is_japabot_indexed, p.created_at, p.updated_at,
       iss.name AS issuing_space_name, iss.geo_code AS issuing_space_code,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code
FROM attestation_pathways p
LEFT JOIN spaces iss ON iss.id = p.issuing_space_id
LEFT JOIN spaces ds ON ds.id = p.destination_space_id
WHERE p.id = @id AND p.status = 'published' AND p.is_active = true
LIMIT 1;

-- name: CreateAttestationPathway :one
INSERT INTO attestation_pathways (
    document_type, issuing_space_id, destination_space_id,
    apostille_required, pathway_steps, community_last_verified, status,
    is_active, ai_generated, ai_model, ai_prompt_hash,
    hitl_reviewed_by, hitl_reviewed_at, hitl_review_notes
) VALUES (@document_type, @issuing_space_id, @destination_space_id,
    @apostille_required, @pathway_steps, @community_last_verified, @status,
    @is_active, @ai_generated, @ai_model, @ai_prompt_hash,
    @hitl_reviewed_by, @hitl_reviewed_at, @hitl_review_notes)
RETURNING id, document_type, issuing_space_id, destination_space_id,
          apostille_required, pathway_steps, community_last_verified, status,
          is_active, ai_generated, ai_model, ai_prompt_hash,
          hitl_reviewed_by, hitl_reviewed_at, hitl_review_notes,
          is_japabot_indexed, created_at, updated_at;

-- name: GetAttestationPathwayForUpdate :one
SELECT id, document_type, issuing_space_id, destination_space_id,
       apostille_required, pathway_steps, community_last_verified, status,
       is_active, ai_generated, ai_model, ai_prompt_hash,
       hitl_reviewed_by, hitl_reviewed_at, hitl_review_notes,
       is_japabot_indexed, created_at, updated_at
FROM attestation_pathways
WHERE id = @id
FOR UPDATE;

-- name: UpdateAttestationPathway :execrows
UPDATE attestation_pathways
SET document_type        = @document_type,
    issuing_space_id     = @issuing_space_id,
    destination_space_id = @destination_space_id,
    apostille_required   = @apostille_required,
    pathway_steps        = @pathway_steps,
    community_last_verified = @community_last_verified,
    status               = @status,
    is_active            = @is_active,
    ai_generated         = @ai_generated,
    ai_model             = @ai_model,
    ai_prompt_hash       = @ai_prompt_hash,
    hitl_review_notes    = @hitl_review_notes,
    updated_at           = now()
WHERE id = @id;

-- name: ApproveAttestationPathway :execrows
-- status != 'published' closes the TOCTOU window — only the first of two
-- concurrent approvals lands.
UPDATE attestation_pathways
SET hitl_reviewed_by        = @reviewer,
    hitl_reviewed_at        = now(),
    hitl_review_notes       = @notes,
    status                  = 'published',
    is_active               = true,
    apostille_required      = @apostille_required,
    community_last_verified = COALESCE(community_last_verified, now()::date),
    updated_at              = now()
WHERE id = @id AND status != 'published';

-- name: CreateAttestationCommunityUpdate :one
INSERT INTO attestation_community_updates (
    pathway_id, user_id, step_index, step_id, fee_estimate, turnaround_days, note, status
) VALUES (@pathway_id, @user_id, @step_index, @step_id, @fee_estimate, @turnaround_days, @note, COALESCE(CAST(@status AS text), 'pending'))
RETURNING id, pathway_id, user_id, step_index, step_id, fee_estimate, turnaround_days,
          note, status, reviewed_by, created_at;

-- name: ReviewAttestationCommunityUpdate :execrows
UPDATE attestation_community_updates u
SET status      = @status,
    reviewed_by = @reviewer
FROM attestation_pathways p
WHERE u.id = @id
  AND u.pathway_id = p.id
  AND u.deleted_at IS NULL
  AND u.status = 'pending';

-- name: GetAttestationPathwayStepsFieldID :one
SELECT f.id
FROM custom_fields f
JOIN custom_field_groups g ON g.id = f.group_id
WHERE g.slug = 'guide_attestation_fields'
  AND f.key = 'pathway_steps'
LIMIT 1;

-- name: UpsertAttestationStepsCFV :exec
INSERT INTO custom_field_values (
    field_id, entity_type, entity_id, value_json, source, created_at, updated_at
) VALUES (@field_id, 'attestation_guide', @entity_id, @value_json, NULLIF(CAST(@source AS text), ''), now(), now())
ON CONFLICT (field_id, entity_type, entity_id) DO UPDATE
SET value_text = NULL,
    value_number = NULL,
    value_bool = NULL,
    value_date = NULL,
    value_json = EXCLUDED.value_json,
    source = EXCLUDED.source,
    updated_at = now();

-- name: LoadAttestationPathwayStepsForUpdate :one
SELECT pathway_steps FROM attestation_pathways WHERE id = @id FOR UPDATE;

-- name: LoadAttestationStepsCFV :one
SELECT value_json
FROM custom_field_values
WHERE field_id = @field_id AND entity_type = 'attestation_guide' AND entity_id = @entity_id;

-- name: WriteAttestationPatchedSteps :execrows
UPDATE attestation_pathways
SET pathway_steps = @steps,
    community_last_verified = now()::date,
    updated_at = now()
WHERE id = @id;

-- name: GetAttestationCommunityUpdateByID :one
SELECT u.id, u.pathway_id, u.user_id, u.step_index, u.step_id, u.fee_estimate,
       u.turnaround_days, u.note, u.status, u.reviewed_by, u.created_at,
       p.document_type, iss.name AS issuing_space_name, ds.name AS destination_space_name,
       COALESCE(up.display_name, usr.username) AS submitter_name,
       COALESCE(rp.display_name, rusr.username) AS reviewer_name
FROM attestation_community_updates u
JOIN attestation_pathways p ON p.id = u.pathway_id
LEFT JOIN spaces iss ON iss.id = p.issuing_space_id
LEFT JOIN spaces ds ON ds.id = p.destination_space_id
LEFT JOIN users usr ON usr.id = u.user_id
LEFT JOIN user_profiles up ON up.user_id = usr.id
LEFT JOIN users rusr ON rusr.id = u.reviewed_by
LEFT JOIN user_profiles rp ON rp.user_id = rusr.id
WHERE u.id = @id AND u.deleted_at IS NULL
LIMIT 1;

-- name: ListAttestationCommunityUpdates :many
SELECT u.id, u.pathway_id, u.user_id, u.step_index, u.step_id, u.fee_estimate,
       u.turnaround_days, u.note, u.status, u.reviewed_by, u.created_at,
       p.document_type, iss.name AS issuing_space_name, ds.name AS destination_space_name,
       COALESCE(up.display_name, usr.username) AS submitter_name,
       COALESCE(rp.display_name, rusr.username) AS reviewer_name
FROM attestation_community_updates u
JOIN attestation_pathways p ON p.id = u.pathway_id
LEFT JOIN spaces iss ON iss.id = p.issuing_space_id
LEFT JOIN spaces ds ON ds.id = p.destination_space_id
LEFT JOIN users usr ON usr.id = u.user_id
LEFT JOIN user_profiles up ON up.user_id = usr.id
LEFT JOIN users rusr ON rusr.id = u.reviewed_by
LEFT JOIN user_profiles rp ON rp.user_id = rusr.id
WHERE u.deleted_at IS NULL
  AND (@status::text = '' OR u.status = @status)
ORDER BY u.created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountAttestationCommunityUpdates :one
SELECT COUNT(*)
FROM attestation_community_updates u
WHERE u.deleted_at IS NULL
  AND (@status::text = '' OR u.status = @status);

-- name: AdminListAttestationPathways :many
SELECT p.id, p.document_type, p.issuing_space_id, p.destination_space_id,
       p.apostille_required, p.pathway_steps, p.community_last_verified, p.status,
       p.is_active, p.ai_generated, p.ai_model, p.ai_prompt_hash,
       p.hitl_reviewed_by, p.hitl_reviewed_at, p.hitl_review_notes,
       p.is_japabot_indexed, p.created_at, p.updated_at,
       iss.name AS issuing_space_name, iss.geo_code AS issuing_space_code,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code
FROM attestation_pathways p
LEFT JOIN spaces iss ON iss.id = p.issuing_space_id
LEFT JOIN spaces ds ON ds.id = p.destination_space_id
WHERE (@status::text = '' OR p.status = @status)
  AND (NOT CAST(@has_doctype AS bool) OR lower(replace(p.document_type, '_', ' ')) = lower(replace(@document_type, '_', ' ')))
  AND (@dest_space::uuid IS NULL OR p.destination_space_id = @dest_space)
  AND (sqlc.narg(is_active)::bool IS NULL OR p.is_active = sqlc.narg(is_active))
  AND (@search::text = '' OR p.document_type ILIKE '%' || @search || '%' ESCAPE '\')
ORDER BY
    CASE WHEN @sort_key::text = 'document_type'          AND @sort_dir::text = 'asc' THEN p.document_type END ASC,
    CASE WHEN @sort_key::text = 'document_type'          AND @sort_dir::text <> 'asc' THEN p.document_type END DESC,
    CASE WHEN @sort_key::text = 'issuing_space_name'     AND @sort_dir::text = 'asc' THEN iss.name END ASC,
    CASE WHEN @sort_key::text = 'issuing_space_name'     AND @sort_dir::text <> 'asc' THEN iss.name END DESC,
    CASE WHEN @sort_key::text = 'destination_space_name' AND @sort_dir::text = 'asc' THEN ds.name END ASC,
    CASE WHEN @sort_key::text = 'destination_space_name' AND @sort_dir::text <> 'asc' THEN ds.name END DESC,
    CASE WHEN @sort_key::text = 'status'                 AND @sort_dir::text = 'asc' THEN p.status END ASC,
    CASE WHEN @sort_key::text = 'status'                 AND @sort_dir::text <> 'asc' THEN p.status END DESC,
    CASE WHEN @sort_key::text = 'updated_at'             AND @sort_dir::text = 'asc' THEN p.updated_at END ASC,
    CASE WHEN @sort_key::text = 'updated_at'             AND @sort_dir::text <> 'asc' THEN p.updated_at END DESC,
    CASE WHEN (@sort_key::text IN ('created_at','') OR @sort_key::text IS NULL) AND @sort_dir::text = 'asc' THEN p.created_at END ASC,
    CASE WHEN (@sort_key::text IN ('created_at','') OR @sort_key::text IS NULL) AND @sort_dir::text <> 'asc' THEN p.created_at END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountAdminAttestationPathways :one
SELECT COUNT(*) FROM attestation_pathways p
WHERE (@status::text = '' OR p.status = @status)
  AND (NOT CAST(@has_doctype AS bool) OR lower(replace(p.document_type, '_', ' ')) = lower(replace(@document_type, '_', ' ')))
  AND (@dest_space::uuid IS NULL OR p.destination_space_id = @dest_space)
  AND (sqlc.narg(is_active)::bool IS NULL OR p.is_active = sqlc.narg(is_active))
  AND (@search::text = '' OR p.document_type ILIKE '%' || @search || '%' ESCAPE '\');

-- name: AttestationPublishedPathwayIDForContent :one
SELECT id FROM attestation_pathways
WHERE guide_content_id = @content_id
  AND status = 'published'
  AND is_active = true
ORDER BY created_at, id
LIMIT 1;

-- name: AttestationSpaceIDByCountryGeoCode :one
SELECT id FROM spaces
WHERE level = 'country'
  AND UPPER(geo_code) = UPPER(CAST(@geo_code AS text))
  AND deleted_at IS NULL
ORDER BY created_at, id
LIMIT 1;

-- name: AttestationPathwayIDForCombination :one
SELECT id FROM attestation_pathways
WHERE document_type = @document_type
  AND issuing_space_id = @issuing_space_id
  AND destination_space_id = @destination_space_id
ORDER BY created_at, id
LIMIT 1;

-- name: BackfillAttestationGuidePathwayID :exec
UPDATE contents
SET field_values = COALESCE(field_values, '{}'::jsonb) || jsonb_build_object('pathway_id', @pathway_text::text),
    updated_at = now()
WHERE id = @content_id
  AND content_type = 'guide'
  AND guide_category = 'attestation'
  AND deleted_at IS NULL;

-- name: LinkAttestationPathwayGuideID :execrows
UPDATE attestation_pathways
SET guide_content_id = COALESCE(guide_content_id, @content_id), updated_at = now()
WHERE id = @pathway_id;

-- name: AttestationCanonicalGuideSlug :one
SELECT c.slug
FROM attestation_pathways p
JOIN contents c ON c.id = p.guide_content_id
WHERE p.id = @pathway_id
  AND c.content_type = 'guide'
  AND c.guide_category = 'attestation'
  AND c.status = 'published'
  AND c.deleted_at IS NULL
LIMIT 1;

-- name: AttestationFallbackGuideSlug :one
-- Combination matching only claims guides without an explicit pathway_id —
-- a guide that names a different pathway must not also surface on this one.
SELECT slug FROM contents
WHERE content_type = 'guide'
  AND guide_category = 'attestation'
  AND status = 'published'
  AND deleted_at IS NULL
  AND (
      field_values->>'pathway_id' = @pathway_text::text
      OR (
          COALESCE(BTRIM(field_values->>'pathway_id'), '') = ''
          AND LOWER(field_values->>'document_type') = LOWER(@document_type::text)
          AND UPPER(field_values->>'issuing_country') = UPPER(sqlc.narg(issuing_geo)::text)
          AND UPPER(field_values->>'destination_country') = UPPER(sqlc.narg(dest_geo)::text)
      )
  )
ORDER BY (field_values->>'pathway_id' = @pathway_text::text) DESC, created_at, id
LIMIT 1;
