-- Credential checker tool store (§95, ADR-088, guide-tool-binding)

-- name: ListCredentialProfessions :many
SELECT id, slug, name, category
FROM credential_professions
ORDER BY name ASC;

-- name: GetCredentialProfessionByID :one
SELECT id, slug, name, category
FROM credential_professions
WHERE id = @id;

-- name: ListCredentialPathways :many
SELECT p.id, p.profession_id,
       pr.slug AS profession_slug, pr.name AS profession_name, pr.category AS profession_category,
       p.issuing_space_id, iss.name AS issuing_space_name, iss.geo_code AS issuing_space_code,
       p.destination_space_id, dst.name AS destination_space_name, dst.geo_code AS destination_space_code,
       p.regulatory_body, p.regulatory_body_url, p.pathway_type,
       p.timeline_estimate, p.cost_estimate_usd, p.pathway_description,
       p.pathway_steps,
       p.official_application_url, p.source_url_last_checked,
       p.status, p.is_active, p.ai_generated, p.ai_model, p.ai_prompt_hash,
       p.hitl_reviewed_by, p.hitl_reviewed_at, p.hitl_review_notes,
       p.is_japabot_indexed, p.created_at, p.updated_at,
       rev.username AS hitl_reviewed_by_name
FROM credential_pathways p
JOIN credential_professions pr ON pr.id = p.profession_id
LEFT JOIN spaces iss ON iss.id = p.issuing_space_id
LEFT JOIN spaces dst ON dst.id = p.destination_space_id
LEFT JOIN users rev ON rev.id = p.hitl_reviewed_by
WHERE (@status::text <> '' AND p.status = @status
       OR @status::text = '' AND NOT CAST(@all_statuses AS bool) AND p.status = 'published'
       OR @status::text = '' AND CAST(@all_statuses AS bool))
  AND (sqlc.narg(is_active)::bool IS NOT NULL AND p.is_active = sqlc.narg(is_active)
       OR sqlc.narg(is_active)::bool IS NULL AND NOT CAST(@include_inactive AS bool) AND p.is_active = true
       OR sqlc.narg(is_active)::bool IS NULL AND CAST(@include_inactive AS bool))
  AND (@dest_space::uuid IS NULL OR p.destination_space_id = @dest_space)
  AND (@issuing_space::uuid IS NULL OR p.issuing_space_id = @issuing_space)
  AND (@profession::uuid IS NULL OR p.profession_id = @profession)
  AND (@q::text = '' OR (pr.name ILIKE '%' || @q || '%' OR p.regulatory_body ILIKE '%' || @q || '%'))
ORDER BY
    CASE WHEN @sort_key::text = 'profession_name'        AND @sort_dir::text = 'asc' THEN pr.name END ASC,
    CASE WHEN @sort_key::text = 'profession_name'        AND @sort_dir::text <> 'asc' THEN pr.name END DESC,
    CASE WHEN @sort_key::text = 'destination_space_name' AND @sort_dir::text = 'asc' THEN dst.name END ASC,
    CASE WHEN @sort_key::text = 'destination_space_name' AND @sort_dir::text <> 'asc' THEN dst.name END DESC,
    CASE WHEN @sort_key::text = 'issuing_space_name'     AND @sort_dir::text = 'asc' THEN iss.name END ASC,
    CASE WHEN @sort_key::text = 'issuing_space_name'     AND @sort_dir::text <> 'asc' THEN iss.name END DESC,
    CASE WHEN @sort_key::text = 'status'                 AND @sort_dir::text = 'asc' THEN p.status END ASC,
    CASE WHEN @sort_key::text = 'status'                 AND @sort_dir::text <> 'asc' THEN p.status END DESC,
    CASE WHEN @sort_key::text = 'created_at'             AND @sort_dir::text = 'asc' THEN p.created_at END ASC,
    CASE WHEN @sort_key::text = 'created_at'             AND @sort_dir::text <> 'asc' THEN p.created_at END DESC,
    -- updated_at is the default for empty/unknown keys; with an explicit
    -- key it must not emit a second ordering term.
    CASE WHEN (@sort_key::text IN ('updated_at','') OR @sort_key::text IS NULL) AND @sort_dir::text = 'asc' THEN p.updated_at END ASC,
    CASE WHEN (@sort_key::text IN ('updated_at','') OR @sort_key::text IS NULL) AND @sort_dir::text <> 'asc' THEN p.updated_at END DESC,
    p.id ASC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountCredentialPathways :one
SELECT COUNT(*)
FROM credential_pathways p
JOIN credential_professions pr ON pr.id = p.profession_id
WHERE (@status::text <> '' AND p.status = @status
       OR @status::text = '' AND NOT CAST(@all_statuses AS bool) AND p.status = 'published'
       OR @status::text = '' AND CAST(@all_statuses AS bool))
  AND (sqlc.narg(is_active)::bool IS NOT NULL AND p.is_active = sqlc.narg(is_active)
       OR sqlc.narg(is_active)::bool IS NULL AND NOT CAST(@include_inactive AS bool) AND p.is_active = true
       OR sqlc.narg(is_active)::bool IS NULL AND CAST(@include_inactive AS bool))
  AND (@dest_space::uuid IS NULL OR p.destination_space_id = @dest_space)
  AND (@issuing_space::uuid IS NULL OR p.issuing_space_id = @issuing_space)
  AND (@profession::uuid IS NULL OR p.profession_id = @profession)
  AND (@q::text = '' OR (pr.name ILIKE '%' || @q || '%' OR p.regulatory_body ILIKE '%' || @q || '%'));

-- name: GetCredentialPathwayByID :one
SELECT p.id, p.profession_id,
       pr.slug AS profession_slug, pr.name AS profession_name, pr.category AS profession_category,
       p.issuing_space_id, iss.name AS issuing_space_name, iss.geo_code AS issuing_space_code,
       p.destination_space_id, dst.name AS destination_space_name, dst.geo_code AS destination_space_code,
       p.regulatory_body, p.regulatory_body_url, p.pathway_type,
       p.timeline_estimate, p.cost_estimate_usd, p.pathway_description,
       p.pathway_steps,
       p.official_application_url, p.source_url_last_checked,
       p.status, p.is_active, p.ai_generated, p.ai_model, p.ai_prompt_hash,
       p.hitl_reviewed_by, p.hitl_reviewed_at, p.hitl_review_notes,
       p.is_japabot_indexed, p.created_at, p.updated_at,
       rev.username AS hitl_reviewed_by_name
FROM credential_pathways p
JOIN credential_professions pr ON pr.id = p.profession_id
LEFT JOIN spaces iss ON iss.id = p.issuing_space_id
LEFT JOIN spaces dst ON dst.id = p.destination_space_id
LEFT JOIN users rev ON rev.id = p.hitl_reviewed_by
WHERE p.id = @id
LIMIT 1;

-- name: GetCredentialPathwayNotes :many
SELECT n.id, n.pathway_id, n.user_id, u.username AS user_name,
       u.verified AS user_verified, u.verification_type AS user_verification_type,
       n.note, n.upvotes, n.status, n.created_at
FROM credential_community_notes n
JOIN credential_pathways p ON p.id = n.pathway_id
LEFT JOIN users u ON u.id = n.user_id
WHERE n.pathway_id = @pathway_id AND n.status = 'published' AND n.deleted_at IS NULL
ORDER BY n.upvotes DESC, n.created_at DESC
LIMIT 200;

-- name: CreateCredentialPathway :one
INSERT INTO credential_pathways (
    profession_id, issuing_space_id, destination_space_id,
    regulatory_body, regulatory_body_url, pathway_type,
    timeline_estimate, cost_estimate_usd, pathway_description,
    pathway_steps,
    official_application_url, source_url_last_checked,
    status, is_active, ai_generated, ai_model, ai_prompt_hash, guide_id
) VALUES (@profession_id, @issuing_space_id, @destination_space_id,
    @regulatory_body, @regulatory_body_url, @pathway_type,
    @timeline_estimate, @cost_estimate_usd, @pathway_description,
    @pathway_steps,
    @official_application_url, @source_url_last_checked,
    @status, @is_active, @ai_generated, @ai_model, @ai_prompt_hash, @guide_id)
RETURNING id;

-- name: GetCredentialPathwayWriteScalars :one
SELECT regulatory_body, pathway_type, timeline_estimate, cost_estimate_usd, official_application_url
FROM credential_pathways WHERE id = @id;

-- name: UpdateCredentialPathway :execrows
-- Nil-means-unchanged COALESCE arms; issuing_space_id additionally has a
-- tri-state clear flag (clear wins over set, matching the original
-- builder's if/else-if ordering).
UPDATE credential_pathways
SET profession_id = COALESCE(sqlc.narg(profession_id), profession_id),
    issuing_space_id = CASE WHEN CAST(@clear_issuing AS bool) THEN NULL ELSE COALESCE(sqlc.narg(issuing_space_id), issuing_space_id) END,
    destination_space_id = COALESCE(sqlc.narg(destination_space_id), destination_space_id),
    regulatory_body = COALESCE(sqlc.narg(regulatory_body), regulatory_body),
    regulatory_body_url = COALESCE(sqlc.narg(regulatory_body_url), regulatory_body_url),
    pathway_type = COALESCE(sqlc.narg(pathway_type), pathway_type),
    timeline_estimate = COALESCE(sqlc.narg(timeline_estimate), timeline_estimate),
    cost_estimate_usd = COALESCE(sqlc.narg(cost_estimate_usd), cost_estimate_usd),
    pathway_description = COALESCE(sqlc.narg(pathway_description), pathway_description),
    pathway_steps = COALESCE(sqlc.narg(pathway_steps), pathway_steps),
    official_application_url = COALESCE(sqlc.narg(official_application_url), official_application_url),
    source_url_last_checked = COALESCE(sqlc.narg(source_url_last_checked), source_url_last_checked),
    status = COALESCE(sqlc.narg(status), status),
    is_active = COALESCE(sqlc.narg(is_active), is_active),
    updated_at = now()
WHERE id = @id;

-- name: GetPathwayStepsFieldID :one
SELECT f.id
FROM custom_fields f
JOIN custom_field_groups g ON g.id = f.group_id
WHERE g.slug = 'guide_credential_fields'
  AND f.key = 'pathway_steps'
LIMIT 1;

-- name: UpsertPathwayStepsCFV :exec
INSERT INTO custom_field_values (
    field_id, entity_type, entity_id, value_json, source, created_at, updated_at
) VALUES (@field_id, 'credential_pathway', @entity_id, @value_json, NULLIF(CAST(@source AS text), ''), now(), now())
ON CONFLICT (field_id, entity_type, entity_id) DO UPDATE
SET value_text = NULL,
    value_number = NULL,
    value_bool = NULL,
    value_date = NULL,
    value_json = EXCLUDED.value_json,
    source = EXCLUDED.source,
    updated_at = now();

-- name: DeleteCredentialPathway :execrows
DELETE FROM credential_pathways
WHERE id = @id AND status IN ('draft','ai_draft','pending','rejected');

-- name: ApproveCredentialPathway :execrows
UPDATE credential_pathways
SET hitl_reviewed_by = @reviewer,
    hitl_reviewed_at = now(),
    hitl_review_notes = @notes,
    status = 'published',
    is_active = true,
    updated_at = now()
WHERE id = @id AND status IN ('draft','ai_draft','pending');

-- name: RejectCredentialPathway :execrows
UPDATE credential_pathways
SET hitl_reviewed_by = @reviewer,
    hitl_reviewed_at = now(),
    hitl_review_notes = @notes,
    status = 'rejected',
    is_active = false,
    updated_at = now()
WHERE id = @id AND status IN ('draft','ai_draft','pending');

-- name: CreateCredentialNote :one
INSERT INTO credential_community_notes (pathway_id, user_id, note, status)
VALUES (@pathway_id, @user_id, @note, @status)
RETURNING id, created_at;

-- name: CreateCredentialProfession :one
INSERT INTO credential_professions (slug, name, category)
VALUES (@slug, @name, @category)
RETURNING id, slug, name, category;

-- name: UpdateCredentialProfession :one
UPDATE credential_professions
SET slug = COALESCE(sqlc.narg(slug), slug),
    name = COALESCE(sqlc.narg(name), name),
    category = COALESCE(sqlc.narg(category), category),
    updated_at = now()
WHERE id = @id
RETURNING id, slug, name, category;

-- name: AdminListCredentialNotes :many
SELECT n.id, n.pathway_id, n.user_id, u.username AS user_name,
       u.verified AS user_verified, u.verification_type AS user_verification_type,
       n.note, n.upvotes, n.status, n.created_at,
       pr.name AS profession_name, dst.name AS destination_space_name
FROM credential_community_notes n
JOIN credential_pathways p ON p.id = n.pathway_id
JOIN credential_professions pr ON pr.id = p.profession_id
LEFT JOIN spaces dst ON dst.id = p.destination_space_id
LEFT JOIN users u ON u.id = n.user_id
WHERE n.deleted_at IS NULL
  AND (@status::text = '' OR n.status = @status)
ORDER BY n.created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountAdminCredentialNotes :one
SELECT COUNT(*) FROM credential_community_notes n
WHERE n.deleted_at IS NULL
  AND (@status::text = '' OR n.status = @status);

-- name: ModerateCredentialNote :execrows
UPDATE credential_community_notes
SET status = @status
WHERE id = @id AND deleted_at IS NULL;

-- name: CredentialSpaceIDByCountryGeoCode :one
SELECT id FROM spaces
WHERE level = 'country'
  AND UPPER(geo_code) = UPPER(CAST(@geo_code AS text))
  AND deleted_at IS NULL
ORDER BY created_at, id
LIMIT 1;

-- name: PublishedPathwayIDForContent :one
SELECT id FROM credential_pathways
WHERE guide_id = @content_id
  AND status = 'published'
  AND is_active = true
ORDER BY created_at, id
LIMIT 1;

-- name: CredentialProfessionIDBySlug :one
SELECT id FROM credential_professions
WHERE LOWER(slug) = LOWER(@slug)
ORDER BY created_at, id
LIMIT 1;

-- name: PathwayIDForCombination :one
SELECT id FROM credential_pathways
WHERE profession_id = @profession_id
  AND issuing_space_id = @issuing_space_id
  AND destination_space_id = @destination_space_id
ORDER BY created_at, id
LIMIT 1;

-- name: BackfillGuidePathwayID :exec
UPDATE contents
SET field_values = COALESCE(field_values, '{}'::jsonb) || jsonb_build_object('pathway_id', @pathway_text::text),
    updated_at = now()
WHERE id = @content_id
  AND content_type = 'guide'
  AND guide_category = 'credential'
  AND deleted_at IS NULL;

-- name: LinkPathwayGuideID :execrows
UPDATE credential_pathways
SET guide_id = COALESCE(guide_id, @content_id), updated_at = now()
WHERE id = @pathway_id;

-- name: GuideSlugForPathway :one
SELECT c.slug FROM contents c
WHERE c.content_type = 'guide'
  AND c.guide_category = 'credential'
  AND c.status = 'published'
  AND c.deleted_at IS NULL
  AND (
      c.field_values->>'pathway_id' = @pathway_text::text
      OR c.id = (SELECT guide_id FROM credential_pathways WHERE id = @pathway_text::uuid)
      OR (
          COALESCE(BTRIM(c.field_values->>'pathway_id'), '') = ''
          AND LOWER(c.field_values->>'profession') = LOWER(@profession_slug::text)
          AND UPPER(c.field_values->>'issuing_country') = UPPER(sqlc.narg(issuing_geo)::text)
          AND UPPER(c.field_values->>'destination_country') = UPPER(sqlc.narg(dest_geo)::text)
      )
  )
ORDER BY (c.field_values->>'pathway_id' = @pathway_text::text) DESC, c.created_at, c.id
LIMIT 1;
