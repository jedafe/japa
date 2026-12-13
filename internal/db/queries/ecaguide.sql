-- ECA Guide — providers, guides, community updates (tool entity, §96/§109)

-- The shared 24-column guide projection (the pre-conversion guideSelect
-- constant) repeated per query variant — sqlc generates a distinct row
-- type per query, mapped back onto the store's GuideRow in the store.

-- name: ListActiveECAProviders :many
-- Optional destination arm: providers having a published guide there.
SELECT id, slug, name, website, is_active FROM eca_providers
WHERE is_active
  AND (sqlc.narg(destination_space_id)::uuid IS NULL OR id IN (SELECT provider_id FROM eca_guides
        WHERE destination_space_id = sqlc.narg(destination_space_id) AND status = 'published' AND is_active))
ORDER BY name;

-- name: ListPublishedECAGuides :many
-- The provider filter is two independent optional arms: the caller
-- resolves uuid-vs-slug Go-side and sets exactly one — same truth table
-- as the pre-conversion dispatch.
SELECT g.id, g.destination_space_id, s.name AS destination_space_name,
       g.provider_id, p.slug AS provider_slug, p.name AS provider_name,
       g.purpose, g.pathway_steps, g.fee_estimate, g.currency,
       g.timeline_estimate, g.documents_required, g.accepted_for,
       g.official_url, g.source_url_last_checked, g.status, g.is_active,
       g.ai_generated, g.hitl_reviewed_at, g.is_japabot_indexed,
       g.created_at, g.updated_at, g.ai_model, g.ai_prompt_hash
FROM eca_guides g
LEFT JOIN spaces s ON s.id = g.destination_space_id
LEFT JOIN eca_providers p ON p.id = g.provider_id
WHERE g.status = 'published' AND g.is_active
  AND (sqlc.narg(destination_space_id)::uuid IS NULL OR g.destination_space_id = sqlc.narg(destination_space_id))
  AND (sqlc.narg(purpose)::text = '' OR g.purpose = sqlc.narg(purpose))
  AND (sqlc.narg(provider_id)::uuid IS NULL OR g.provider_id = sqlc.narg(provider_id))
  AND (sqlc.narg(provider_slug)::text = '' OR p.slug = sqlc.narg(provider_slug))
ORDER BY s.name, p.name;

-- name: GetPublishedECAGuide :many
SELECT g.id, g.destination_space_id, s.name AS destination_space_name,
       g.provider_id, p.slug AS provider_slug, p.name AS provider_name,
       g.purpose, g.pathway_steps, g.fee_estimate, g.currency,
       g.timeline_estimate, g.documents_required, g.accepted_for,
       g.official_url, g.source_url_last_checked, g.status, g.is_active,
       g.ai_generated, g.hitl_reviewed_at, g.is_japabot_indexed,
       g.created_at, g.updated_at, g.ai_model, g.ai_prompt_hash
FROM eca_guides g
LEFT JOIN spaces s ON s.id = g.destination_space_id
LEFT JOIN eca_providers p ON p.id = g.provider_id
WHERE g.id = @id AND g.status = 'published' AND g.is_active;

-- name: GetECAGuideAnyStatus :many
SELECT g.id, g.destination_space_id, s.name AS destination_space_name,
       g.provider_id, p.slug AS provider_slug, p.name AS provider_name,
       g.purpose, g.pathway_steps, g.fee_estimate, g.currency,
       g.timeline_estimate, g.documents_required, g.accepted_for,
       g.official_url, g.source_url_last_checked, g.status, g.is_active,
       g.ai_generated, g.hitl_reviewed_at, g.is_japabot_indexed,
       g.created_at, g.updated_at, g.ai_model, g.ai_prompt_hash
FROM eca_guides g
LEFT JOIN spaces s ON s.id = g.destination_space_id
LEFT JOIN eca_providers p ON p.id = g.provider_id
WHERE g.id = @id;

-- name: CompareECAGuides :many
SELECT g.id, g.destination_space_id, s.name AS destination_space_name,
       g.provider_id, p.slug AS provider_slug, p.name AS provider_name,
       g.purpose, g.pathway_steps, g.fee_estimate, g.currency,
       g.timeline_estimate, g.documents_required, g.accepted_for,
       g.official_url, g.source_url_last_checked, g.status, g.is_active,
       g.ai_generated, g.hitl_reviewed_at, g.is_japabot_indexed,
       g.created_at, g.updated_at, g.ai_model, g.ai_prompt_hash
FROM eca_guides g
LEFT JOIN spaces s ON s.id = g.destination_space_id
LEFT JOIN eca_providers p ON p.id = g.provider_id
WHERE g.destination_space_id = @destination_space_id AND g.provider_id = ANY(@provider_ids::uuid[])
  AND g.status = 'published' AND g.is_active
ORDER BY p.name, g.purpose;

-- name: ListApprovedECAUpdates :many
SELECT u.id, u.guide_id, u.user_id, up.display_name,
       usr.verified, usr.verification_type,
       u.step_index, u.step_id, u.fee_estimate, u.turnaround_days, u.note, u.status, u.created_at
FROM eca_community_updates u
LEFT JOIN user_profiles up ON up.user_id = u.user_id
LEFT JOIN users usr ON usr.id = u.user_id
WHERE u.guide_id = @guide_id AND u.status = 'approved' AND u.deleted_at IS NULL
ORDER BY u.created_at DESC
LIMIT 200;

-- name: CreateECACommunityUpdate :one
-- INSERT...SELECT with the EXISTS publication guard — no row when the
-- guide is not published, surfacing as pgx.ErrNoRows to the caller.
INSERT INTO eca_community_updates
  (guide_id, user_id, step_index, step_id, fee_estimate, turnaround_days, note)
SELECT @guide_id, @user_id, sqlc.narg(step_index), NULLIF(@step_id, ''), NULLIF(@fee_estimate, ''), sqlc.narg(turnaround_days), NULLIF(@note, '')
WHERE EXISTS (
    SELECT 1 FROM eca_guides g
    WHERE g.id = @guide_id AND g.status = 'published' AND g.is_active)
RETURNING id;

-- name: CountAdminECAGuides :one
SELECT count(*) FROM eca_guides g
LEFT JOIN eca_providers p ON p.id = g.provider_id
LEFT JOIN spaces s ON s.id = g.destination_space_id
WHERE true
  AND (sqlc.narg(destination_space_id)::uuid IS NULL OR g.destination_space_id = sqlc.narg(destination_space_id))
  AND (sqlc.narg(status)::text = '' OR g.status = sqlc.narg(status))
  AND (sqlc.narg(search)::text = '' OR (g.purpose ILIKE sqlc.narg(search) OR p.name ILIKE sqlc.narg(search) OR s.name ILIKE sqlc.narg(search)));

-- name: ListAdminECAGuides :many
-- Whitelisted dynamic ORDER BY as CASE arms: sort arrives canonicalized
-- as "key:dir" Go-side ('updated_at:desc' when absent/invalid) — every
-- permutation has exactly one firing arm, ties fall through identically
-- to the pre-conversion ordering. NULLS placement is the per-direction
-- postgres default in both forms.
SELECT g.id, g.destination_space_id, s.name AS destination_space_name,
       g.provider_id, p.slug AS provider_slug, p.name AS provider_name,
       g.purpose, g.pathway_steps, g.fee_estimate, g.currency,
       g.timeline_estimate, g.documents_required, g.accepted_for,
       g.official_url, g.source_url_last_checked, g.status, g.is_active,
       g.ai_generated, g.hitl_reviewed_at, g.is_japabot_indexed,
       g.created_at, g.updated_at, g.ai_model, g.ai_prompt_hash
FROM eca_guides g
LEFT JOIN spaces s ON s.id = g.destination_space_id
LEFT JOIN eca_providers p ON p.id = g.provider_id
WHERE true
  AND (sqlc.narg(destination_space_id)::uuid IS NULL OR g.destination_space_id = sqlc.narg(destination_space_id))
  AND (sqlc.narg(status)::text = '' OR g.status = sqlc.narg(status))
  AND (sqlc.narg(search)::text = '' OR (g.purpose ILIKE sqlc.narg(search) OR p.name ILIKE sqlc.narg(search) OR s.name ILIKE sqlc.narg(search)))
ORDER BY
  CASE WHEN @sort::text = 'destination_space_name:asc' THEN s.name END ASC,
  CASE WHEN @sort::text = 'destination_space_name:desc' THEN s.name END DESC,
  CASE WHEN @sort::text = 'provider_name:asc' THEN p.name END ASC,
  CASE WHEN @sort::text = 'provider_name:desc' THEN p.name END DESC,
  CASE WHEN @sort::text = 'purpose:asc' THEN g.purpose END ASC,
  CASE WHEN @sort::text = 'purpose:desc' THEN g.purpose END DESC,
  CASE WHEN @sort::text = 'status:asc' THEN g.status END ASC,
  CASE WHEN @sort::text = 'status:desc' THEN g.status END DESC,
  CASE WHEN @sort::text IN ('created_at:asc', '') THEN g.created_at END ASC,
  CASE WHEN @sort::text = 'created_at:desc' THEN g.created_at END DESC,
  CASE WHEN @sort::text = 'updated_at:asc' THEN g.updated_at END ASC,
  CASE WHEN @sort::text = 'updated_at:desc' THEN g.updated_at END DESC
LIMIT @lim OFFSET @off;

-- name: CreateECAGuide :one
INSERT INTO eca_guides
  (destination_space_id, provider_id, purpose, pathway_steps,
   fee_estimate, currency, timeline_estimate, documents_required,
   accepted_for, official_url, status, ai_generated, ai_model, ai_prompt_hash,
   guide_id)
VALUES (@destination_space_id, @provider_id, @purpose, @pathway_steps,
   @fee_estimate, @currency, @timeline_estimate, @documents_required,
   @accepted_for, NULLIF(@official_url, ''), @status, @ai_generated, @ai_model, @ai_prompt_hash,
   NULLIF(@guide_id_text, '')::uuid)
RETURNING id;

-- name: GetECAGuideScalarsForUpdate :one
SELECT fee_estimate, currency, timeline_estimate, official_url, documents_required, accepted_for
FROM eca_guides WHERE id = @id;

-- name: UpdateECAGuide :execrows
UPDATE eca_guides SET
  purpose = COALESCE(NULLIF(sqlc.narg(purpose)::text, ''), purpose),
  pathway_steps = COALESCE(sqlc.narg(pathway_steps), pathway_steps),
  fee_estimate = COALESCE(sqlc.narg(fee_estimate), fee_estimate),
  currency = COALESCE(sqlc.narg(currency), currency),
  timeline_estimate = COALESCE(sqlc.narg(timeline_estimate), timeline_estimate),
  documents_required = COALESCE(sqlc.narg(documents_required), documents_required),
  accepted_for = COALESCE(sqlc.narg(accepted_for), accepted_for),
  official_url = COALESCE(sqlc.narg(official_url), official_url),
  status = COALESCE(NULLIF(sqlc.narg(status)::text, ''), status),
  is_active = COALESCE(sqlc.narg(is_active), is_active),
  updated_at = now()
WHERE id = @id;

-- name: ApproveECAGuide :execrows
UPDATE eca_guides
SET status = 'published', hitl_reviewed_by = @reviewer_id, hitl_reviewed_at = now(),
    is_active = true,
    hitl_review_notes = NULLIF(@notes, ''), updated_at = now()
WHERE id = @id AND status IN ('draft','ai_draft','pending');

-- name: RejectECAGuide :execrows
UPDATE eca_guides
SET status = 'rejected', hitl_reviewed_by = @reviewer_id, hitl_reviewed_at = now(),
    is_active = false,
    hitl_review_notes = NULLIF(@notes, ''), updated_at = now()
WHERE id = @id AND status IN ('draft','ai_draft','pending');

-- name: DeleteECAGuide :execrows
DELETE FROM eca_guides
WHERE id = @id AND status IN ('draft','ai_draft','pending','rejected');

-- name: ModerateECAUpdate :execrows
UPDATE eca_community_updates
SET status = @status, reviewed_by = @reviewer_id
WHERE id = @id AND status = 'pending' AND deleted_at IS NULL;

-- name: GetECAGuideStepsFieldID :one
SELECT f.id
FROM custom_fields f
JOIN custom_field_groups g ON g.id = f.group_id
WHERE g.slug = 'guide_eca_fields'
  AND f.key = 'pathway_steps'
LIMIT 1;

-- name: UpsertECAGuideStepsCFV :exec
INSERT INTO custom_field_values (
    field_id, entity_type, entity_id, value_json, source, created_at, updated_at
) VALUES (@field_id, 'eca_guide', @entity_id, @value_json, NULLIF(@source, ''), now(), now())
ON CONFLICT (field_id, entity_type, entity_id) DO UPDATE
SET value_text = NULL,
    value_number = NULL,
    value_bool = NULL,
    value_date = NULL,
    value_json = EXCLUDED.value_json,
    source = EXCLUDED.source,
    updated_at = now();

-- name: GetECAUpdateByID :one
SELECT id, guide_id, user_id, step_index, step_id, fee_estimate,
       turnaround_days, note, status, created_at
FROM eca_community_updates
WHERE id = @id AND deleted_at IS NULL;

-- name: LoadECAGuideStepsForUpdate :one
SELECT pathway_steps FROM eca_guides WHERE id = @id FOR UPDATE;

-- name: LoadECAGuideStepsCFV :one
SELECT value_json
FROM custom_field_values
WHERE field_id = @field_id AND entity_type = 'eca_guide' AND entity_id = @entity_id;

-- name: UpdateECAGuidePathwaySteps :execrows
UPDATE eca_guides
SET pathway_steps = @pathway_steps,
    updated_at    = now()
WHERE id = @id;

-- name: CountAdminECAUpdates :one
SELECT count(*) FROM eca_community_updates u
LEFT JOIN user_profiles up ON up.user_id = u.user_id
LEFT JOIN users usr ON usr.id = u.user_id
LEFT JOIN eca_guides g ON g.id = u.guide_id
LEFT JOIN eca_providers p ON p.id = g.provider_id
LEFT JOIN spaces s ON s.id = g.destination_space_id
WHERE u.deleted_at IS NULL
  AND (sqlc.narg(status)::text = '' OR u.status = sqlc.narg(status))
  AND (sqlc.narg(search)::text = '' OR (u.note ILIKE sqlc.narg(search) OR u.fee_estimate ILIKE sqlc.narg(search)
        OR up.display_name ILIKE sqlc.narg(search) OR p.name ILIKE sqlc.narg(search) OR s.name ILIKE sqlc.narg(search)));

-- name: ListAdminECAUpdates :many
SELECT u.id, u.guide_id, u.user_id, up.display_name,
       usr.verified, usr.verification_type,
       u.step_index, u.step_id, u.fee_estimate, u.turnaround_days, u.note, u.status, u.created_at,
       s.name AS destination_space_name, p.name AS provider_name, g.purpose
FROM eca_community_updates u
LEFT JOIN user_profiles up ON up.user_id = u.user_id
LEFT JOIN users usr ON usr.id = u.user_id
LEFT JOIN eca_guides g ON g.id = u.guide_id
LEFT JOIN eca_providers p ON p.id = g.provider_id
LEFT JOIN spaces s ON s.id = g.destination_space_id
WHERE u.deleted_at IS NULL
  AND (sqlc.narg(status)::text = '' OR u.status = sqlc.narg(status))
  AND (sqlc.narg(search)::text = '' OR (u.note ILIKE sqlc.narg(search) OR u.fee_estimate ILIKE sqlc.narg(search)
        OR up.display_name ILIKE sqlc.narg(search) OR p.name ILIKE sqlc.narg(search) OR s.name ILIKE sqlc.narg(search)))
ORDER BY
  CASE WHEN @sort::text IN ('created_at:asc', '') THEN u.created_at END ASC,
  CASE WHEN @sort::text = 'created_at:desc' THEN u.created_at END DESC,
  CASE WHEN @sort::text = 'status:asc' THEN u.status END ASC,
  CASE WHEN @sort::text = 'status:desc' THEN u.status END DESC,
  CASE WHEN @sort::text = 'step_index:asc' THEN u.step_index END ASC,
  CASE WHEN @sort::text = 'step_index:desc' THEN u.step_index END DESC,
  CASE WHEN @sort::text = 'turnaround_days:asc' THEN u.turnaround_days END ASC,
  CASE WHEN @sort::text = 'turnaround_days:desc' THEN u.turnaround_days END DESC,
  CASE WHEN @sort::text = 'user_name:asc' THEN up.display_name END ASC,
  CASE WHEN @sort::text = 'user_name:desc' THEN up.display_name END DESC,
  CASE WHEN @sort::text = 'provider_name:asc' THEN p.name END ASC,
  CASE WHEN @sort::text = 'provider_name:desc' THEN p.name END DESC,
  CASE WHEN @sort::text = 'destination_space_name:asc' THEN s.name END ASC,
  CASE WHEN @sort::text = 'destination_space_name:desc' THEN s.name END DESC
LIMIT @lim OFFSET @off;

-- name: CreateECAProvider :one
INSERT INTO eca_providers (slug, name, website, is_active)
VALUES (@slug, @name, @website, COALESCE(sqlc.narg(is_active), true))
RETURNING id;

-- name: UpdateECAProvider :execrows
UPDATE eca_providers SET
  slug = COALESCE(NULLIF(sqlc.narg(slug)::text, ''), slug),
  name = COALESCE(NULLIF(sqlc.narg(name)::text, ''), name),
  website = COALESCE(sqlc.narg(website), website),
  is_active = COALESCE(sqlc.narg(is_active), is_active),
  updated_at = now()
WHERE id = @id;

-- name: DeleteECAProvider :execrows
DELETE FROM eca_providers WHERE id = @id;

-- name: PublishedECAGuideIDForContent :one
SELECT id FROM eca_guides
WHERE guide_id = @content_id
  AND status = 'published'
  AND is_active = true
ORDER BY created_at, id
LIMIT 1;

-- name: SpaceIDByCountryGeoCode :one
SELECT id FROM spaces
WHERE level = 'country'
  AND UPPER(geo_code) = UPPER(@geo_code)
  AND deleted_at IS NULL
ORDER BY created_at, id
LIMIT 1;

-- name: ECAProviderIDBySlug :one
SELECT id FROM eca_providers
WHERE LOWER(slug) = LOWER(@slug) AND is_active
ORDER BY created_at, id
LIMIT 1;

-- name: ECAGuideIDForCombination :one
SELECT id FROM eca_guides
WHERE destination_space_id = @destination_space_id
  AND provider_id = @provider_id
  AND purpose = @purpose
ORDER BY created_at, id
LIMIT 1;

-- name: BackfillContentGuideID :exec
UPDATE contents
SET field_values = COALESCE(field_values, '{}'::jsonb) || jsonb_build_object('guide_id', @guide_id_text::text),
    updated_at = now()
WHERE id = @id
  AND content_type = 'guide'
  AND guide_category = 'eca'
  AND deleted_at IS NULL;

-- name: LinkECAGuideToContent :execrows
UPDATE eca_guides
SET guide_id = COALESCE(guide_id, @content_id), updated_at = now()
WHERE id = @id;

-- name: GetSpaceGeoCode :one
SELECT geo_code FROM spaces WHERE id = @id;

-- name: ECAGuideSlugForGuide :one
-- Explicit claims (field_values mirror or the row's own guide_id) win
-- over natural-key combination matches; the boolean DESC ordering is the
-- pre-conversion precedence encoded verbatim.
SELECT c.slug FROM contents c
WHERE c.content_type = 'guide'
  AND c.guide_category = 'eca'
  AND c.status = 'published'
  AND c.deleted_at IS NULL
  AND (
      c.field_values->>'guide_id' = @guide_id_text::text
      OR c.id = (SELECT guide_id FROM eca_guides WHERE id = @guide_id_text::uuid)
      OR (
          COALESCE(BTRIM(c.field_values->>'guide_id'), '') = ''
          AND UPPER(c.field_values->>'destination_country') = UPPER(sqlc.narg(dest_geo)::text)
          AND LOWER(c.field_values->>'provider') = LOWER(sqlc.narg(provider_slug)::text)
          AND LOWER(c.field_values->>'purpose') = LOWER(@purpose::text)
      )
  )
ORDER BY (c.field_values->>'guide_id' = @guide_id_text::text) DESC, c.created_at, c.id
LIMIT 1;

-- name: ListAdminECAProviders :many
SELECT id, slug, name, website, is_active
FROM eca_providers
WHERE true
  AND (sqlc.narg(search)::text = '' OR (name ILIKE sqlc.narg(search) OR slug ILIKE sqlc.narg(search) OR website ILIKE sqlc.narg(search)))
ORDER BY
  CASE WHEN @sort::text IN ('name:asc', '') THEN name END ASC,
  CASE WHEN @sort::text = 'name:desc' THEN name END DESC,
  CASE WHEN @sort::text = 'slug:asc' THEN slug END ASC,
  CASE WHEN @sort::text = 'slug:desc' THEN slug END DESC,
  CASE WHEN @sort::text = 'website:asc' THEN website END ASC,
  CASE WHEN @sort::text = 'website:desc' THEN website END DESC,
  CASE WHEN @sort::text = 'is_active:asc' THEN is_active END ASC,
  CASE WHEN @sort::text = 'is_active:desc' THEN is_active END DESC,
  CASE WHEN @sort::text = 'created_at:asc' THEN created_at END ASC,
  CASE WHEN @sort::text = 'created_at:desc' THEN created_at END DESC
LIMIT @lim OFFSET @off;
