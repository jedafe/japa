-- name: CreateCommunityOrg :one
INSERT INTO community_organisations (
    name, slug, org_type, origin_community,
    destination_space_id, city_space_id, address, latitude, longitude,
    website_url, meeting_frequency, contact_info,
    japaconnect_space_id, japaconnect_org_id,
    is_community_submitted, submitted_by, status, claim_status,
    ai_generated, ai_model, ai_prompt_hash
) VALUES (
    @name, @slug, @org_type, @origin_community,
    @destination_space_id, @city_space_id, @address, @latitude, @longitude,
    @website_url, @meeting_frequency, @contact_info,
    @japaconnect_space_id, @japaconnect_org_id,
    @is_community_submitted, @submitted_by, @status, 'unclaimed',
    @ai_generated, @ai_model, @ai_prompt_hash
)
RETURNING id;

-- name: UpdateCommunityOrg :execrows
UPDATE community_organisations
SET name = COALESCE(sqlc.narg(name), name),
    slug = COALESCE(sqlc.narg(slug), slug),
    org_type = COALESCE(sqlc.narg(org_type), org_type),
    origin_community = COALESCE(sqlc.narg(origin_community), origin_community),
    destination_space_id = COALESCE(sqlc.narg(destination_space_id), destination_space_id),
    city_space_id = COALESCE(sqlc.narg(city_space_id), city_space_id),
    address = COALESCE(sqlc.narg(address), address),
    latitude = COALESCE(sqlc.narg(latitude), latitude),
    longitude = COALESCE(sqlc.narg(longitude), longitude),
    website_url = COALESCE(sqlc.narg(website_url), website_url),
    meeting_frequency = COALESCE(sqlc.narg(meeting_frequency), meeting_frequency),
    contact_info = COALESCE(sqlc.narg(contact_info), contact_info),
    japaconnect_space_id = COALESCE(sqlc.narg(japaconnect_space_id), japaconnect_space_id),
    japaconnect_org_id = COALESCE(sqlc.narg(japaconnect_org_id), japaconnect_org_id),
    claim_status = COALESCE(sqlc.narg(claim_status), claim_status),
    is_verified = COALESCE(sqlc.narg(is_verified), is_verified),
    is_active = COALESCE(sqlc.narg(is_active), is_active),
    is_community_submitted = COALESCE(sqlc.narg(is_community_submitted), is_community_submitted),
    status = COALESCE(sqlc.narg(status), status),
    submitted_by = COALESCE(sqlc.narg(submitted_by), submitted_by),
    reviewed_by = COALESCE(sqlc.narg(reviewed_by), reviewed_by),
    reviewed_at = COALESCE(sqlc.narg(reviewed_at), reviewed_at),
    ai_generated = COALESCE(sqlc.narg(ai_generated), ai_generated),
    ai_model = COALESCE(sqlc.narg(ai_model), ai_model),
    ai_prompt_hash = COALESCE(sqlc.narg(ai_prompt_hash), ai_prompt_hash),
    hitl_reviewed_by = COALESCE(sqlc.narg(hitl_reviewed_by), hitl_reviewed_by),
    hitl_reviewed_at = COALESCE(sqlc.narg(hitl_reviewed_at), hitl_reviewed_at),
    hitl_review_notes = COALESCE(sqlc.narg(hitl_review_notes), hitl_review_notes),
    updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: ListCommunityOrgs :many
SELECT co.id, co.name, co.slug, co.org_type, co.origin_community,
       co.destination_space_id, ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       co.city_space_id, cs.name AS city_space_name, cs.geo_code AS city_space_code,
       co.address, co.latitude, co.longitude, co.website_url, co.meeting_frequency,
       co.contact_info, co.japaconnect_space_id, co.japaconnect_org_id,
       js.slug AS japaconnect_space_slug,
       co.claim_status, co.is_verified, co.is_active, co.is_community_submitted,
       co.status, co.submitted_by, u.username AS submitter_name,
       co.reviewed_by, co.reviewed_at,
       co.ai_generated, co.ai_model, co.ai_prompt_hash,
       co.hitl_reviewed_by, co.hitl_reviewed_at, co.hitl_review_notes,
       co.is_japabot_indexed,
       co.created_at, co.updated_at,
       co.claimed_by_user_id, co.claim_rejected_at,
       co.deleted_at,
       co.sync_source, co.pairing_verified_at
FROM community_organisations co
LEFT JOIN spaces ds ON ds.id = co.destination_space_id
LEFT JOIN spaces cs ON cs.id = co.city_space_id
LEFT JOIN spaces js ON js.id = co.japaconnect_space_id
LEFT JOIN users u ON u.id = co.submitted_by
WHERE co.status = CASE WHEN @status::text = '' THEN 'published' ELSE @status END
  AND co.is_active = true
  AND co.deleted_at IS NULL
  AND (@destination_space_id::uuid IS NULL OR co.destination_space_id = @destination_space_id)
  AND (@city_space_id::uuid IS NULL OR co.city_space_id = @city_space_id)
  AND (@origin_community::text = '' OR co.origin_community = @origin_community)
  AND (@org_type::text = '' OR co.org_type = @org_type)
  AND (NOT @has_proximity::boolean OR (
       co.latitude IS NOT NULL AND co.longitude IS NOT NULL
       AND (point(co.longitude, co.latitude) <-> point(sqlc.narg(lng)::float8, sqlc.narg(lat)::float8))::float8 <= sqlc.narg(radius_deg)::float8))
ORDER BY
  CASE WHEN @has_proximity::boolean THEN (point(co.longitude, co.latitude) <-> point(sqlc.narg(lng)::float8, sqlc.narg(lat)::float8))::float8 END ASC,
  CASE WHEN NOT @has_proximity::boolean THEN co.created_at END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountCommunityOrgs :one
SELECT COUNT(*) FROM community_organisations co
WHERE co.status = CASE WHEN @status::text = '' THEN 'published' ELSE @status END
  AND co.is_active = true
  AND co.deleted_at IS NULL
  AND (@destination_space_id::uuid IS NULL OR co.destination_space_id = @destination_space_id)
  AND (@city_space_id::uuid IS NULL OR co.city_space_id = @city_space_id)
  AND (@origin_community::text = '' OR co.origin_community = @origin_community)
  AND (@org_type::text = '' OR co.org_type = @org_type)
  AND (NOT @has_proximity::boolean OR (
       co.latitude IS NOT NULL AND co.longitude IS NOT NULL
       AND (point(co.longitude, co.latitude) <-> point(sqlc.narg(lng)::float8, sqlc.narg(lat)::float8))::float8 <= sqlc.narg(radius_deg)::float8));

-- name: GetCommunityOrgBySlug :one
SELECT co.id, co.name, co.slug, co.org_type, co.origin_community,
       co.destination_space_id, ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       co.city_space_id, cs.name AS city_space_name, cs.geo_code AS city_space_code,
       co.address, co.latitude, co.longitude, co.website_url, co.meeting_frequency,
       co.contact_info, co.japaconnect_space_id, co.japaconnect_org_id,
       js.slug AS japaconnect_space_slug,
       co.claim_status, co.is_verified, co.is_active, co.is_community_submitted,
       co.status, co.submitted_by, u.username AS submitter_name,
       co.reviewed_by, co.reviewed_at,
       co.ai_generated, co.ai_model, co.ai_prompt_hash,
       co.hitl_reviewed_by, co.hitl_reviewed_at, co.hitl_review_notes,
       co.is_japabot_indexed,
       co.created_at, co.updated_at,
       co.claimed_by_user_id, co.claim_rejected_at,
       co.deleted_at,
       co.sync_source, co.pairing_verified_at
FROM community_organisations co
LEFT JOIN spaces ds ON ds.id = co.destination_space_id
LEFT JOIN spaces cs ON cs.id = co.city_space_id
LEFT JOIN spaces js ON js.id = co.japaconnect_space_id
LEFT JOIN users u ON u.id = co.submitted_by
WHERE co.slug = @slug
  AND (
    co.submitted_by = @viewer_id
    OR (co.deleted_at IS NULL AND co.status = 'published' AND co.is_active = true)
  )
LIMIT 1;

-- name: GetCommunityOrgByID :one
SELECT co.id, co.name, co.slug, co.org_type, co.origin_community,
       co.destination_space_id, ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       co.city_space_id, cs.name AS city_space_name, cs.geo_code AS city_space_code,
       co.address, co.latitude, co.longitude, co.website_url, co.meeting_frequency,
       co.contact_info, co.japaconnect_space_id, co.japaconnect_org_id,
       js.slug AS japaconnect_space_slug,
       co.claim_status, co.is_verified, co.is_active, co.is_community_submitted,
       co.status, co.submitted_by, u.username AS submitter_name,
       co.reviewed_by, co.reviewed_at,
       co.ai_generated, co.ai_model, co.ai_prompt_hash,
       co.hitl_reviewed_by, co.hitl_reviewed_at, co.hitl_review_notes,
       co.is_japabot_indexed,
       co.created_at, co.updated_at,
       co.claimed_by_user_id, co.claim_rejected_at,
       co.deleted_at,
       co.sync_source, co.pairing_verified_at
FROM community_organisations co
LEFT JOIN spaces ds ON ds.id = co.destination_space_id
LEFT JOIN spaces cs ON cs.id = co.city_space_id
LEFT JOIN spaces js ON js.id = co.japaconnect_space_id
LEFT JOIN users u ON u.id = co.submitted_by
WHERE co.id = @id AND co.deleted_at IS NULL
LIMIT 1;

-- name: InitiateCommunityOrgClaim :execrows
UPDATE community_organisations
SET claim_status = 'pending', claimed_by_user_id = @claimed_by_user_id,
    claim_rejected_at = NULL, updated_at = now()
WHERE id = @id AND deleted_at IS NULL
  AND status = 'published' AND claim_status = 'unclaimed';

-- name: AdminListCommunityOrgs :many
SELECT co.id, co.name, co.slug, co.org_type, co.origin_community,
       co.destination_space_id, ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       co.city_space_id, cs.name AS city_space_name, cs.geo_code AS city_space_code,
       co.address, co.latitude, co.longitude, co.website_url, co.meeting_frequency,
       co.contact_info, co.japaconnect_space_id, co.japaconnect_org_id,
       js.slug AS japaconnect_space_slug,
       co.claim_status, co.is_verified, co.is_active, co.is_community_submitted,
       co.status, co.submitted_by, u.username AS submitter_name,
       co.reviewed_by, co.reviewed_at,
       co.ai_generated, co.ai_model, co.ai_prompt_hash,
       co.hitl_reviewed_by, co.hitl_reviewed_at, co.hitl_review_notes,
       co.is_japabot_indexed,
       co.created_at, co.updated_at,
       co.claimed_by_user_id, co.claim_rejected_at,
       co.deleted_at,
       co.sync_source, co.pairing_verified_at
FROM community_organisations co
LEFT JOIN spaces ds ON ds.id = co.destination_space_id
LEFT JOIN spaces cs ON cs.id = co.city_space_id
LEFT JOIN spaces js ON js.id = co.japaconnect_space_id
LEFT JOIN users u ON u.id = co.submitted_by
WHERE co.deleted_at IS NULL
  AND (@status::text = '' OR co.status = @status)
  AND (@destination_space_id::uuid IS NULL OR co.destination_space_id = @destination_space_id)
  AND (@origin_community::text = '' OR co.origin_community = @origin_community)
  AND (@org_type::text = '' OR co.org_type = @org_type)
  AND (@q::text = '' OR co.name ILIKE '%' || @q || '%' OR co.slug ILIKE '%' || @q || '%' OR co.origin_community ILIKE '%' || @q || '%')
ORDER BY
  CASE WHEN @sort_key::text = 'name' AND @sort_dir::text = 'asc' THEN co.name END ASC,
  CASE WHEN @sort_key::text = 'name' AND @sort_dir::text <> 'asc' THEN co.name END DESC,
  CASE WHEN @sort_key::text = 'updated_at' AND @sort_dir::text = 'asc' THEN co.updated_at END ASC,
  CASE WHEN @sort_key::text = 'updated_at' AND @sort_dir::text <> 'asc' THEN co.updated_at END DESC,
  CASE WHEN @sort_key::text = 'status' AND @sort_dir::text = 'asc' THEN co.status END ASC,
  CASE WHEN @sort_key::text = 'status' AND @sort_dir::text <> 'asc' THEN co.status END DESC,
  CASE WHEN @sort_key::text = 'org_type' AND @sort_dir::text = 'asc' THEN co.org_type END ASC,
  CASE WHEN @sort_key::text = 'org_type' AND @sort_dir::text <> 'asc' THEN co.org_type END DESC,
  CASE WHEN @sort_key::text = 'origin_community' AND @sort_dir::text = 'asc' THEN co.origin_community END ASC,
  CASE WHEN @sort_key::text = 'origin_community' AND @sort_dir::text <> 'asc' THEN co.origin_community END DESC,
  CASE WHEN @sort_key::text = 'destination_space_name' AND @sort_dir::text = 'asc' THEN ds.name END ASC,
  CASE WHEN @sort_key::text = 'destination_space_name' AND @sort_dir::text <> 'asc' THEN ds.name END DESC,
  CASE WHEN @sort_key::text = 'claim_status' AND @sort_dir::text = 'asc' THEN co.claim_status END ASC,
  CASE WHEN @sort_key::text = 'claim_status' AND @sort_dir::text <> 'asc' THEN co.claim_status END DESC,
  CASE WHEN @sort_key::text = 'is_verified' AND @sort_dir::text = 'asc' THEN co.is_verified END ASC,
  CASE WHEN @sort_key::text = 'is_verified' AND @sort_dir::text <> 'asc' THEN co.is_verified END DESC,
  CASE WHEN @sort_key::text = 'created_at' AND @sort_dir::text = 'asc' THEN co.created_at END ASC,
  CASE WHEN @sort_key::text = 'created_at' AND @sort_dir::text <> 'asc' THEN co.created_at END DESC,
  -- empty key signals the fallback: created_at DESC regardless of direction
  CASE WHEN @sort_key::text = '' THEN co.created_at END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: AdminCountCommunityOrgs :one
SELECT COUNT(*) FROM community_organisations co
WHERE co.deleted_at IS NULL
  AND (@status::text = '' OR co.status = @status)
  AND (@destination_space_id::uuid IS NULL OR co.destination_space_id = @destination_space_id)
  AND (@origin_community::text = '' OR co.origin_community = @origin_community)
  AND (@org_type::text = '' OR co.org_type = @org_type)
  AND (@q::text = '' OR co.name ILIKE '%' || @q || '%' OR co.slug ILIKE '%' || @q || '%' OR co.origin_community ILIKE '%' || @q || '%');

-- name: ApproveCommunityOrg :execrows
UPDATE community_organisations
SET status = 'published',
    reviewed_by = @reviewed_by,
    reviewed_at = now(),
    hitl_reviewed_by = CASE WHEN ai_generated = true THEN @reviewed_by ELSE hitl_reviewed_by END,
    hitl_reviewed_at = CASE WHEN ai_generated = true THEN now() ELSE hitl_reviewed_at END,
    updated_at = now()
WHERE id = @id AND deleted_at IS NULL AND status IN ('pending','ai_draft');

-- name: ArchiveCommunityOrg :execrows
UPDATE community_organisations
SET status = 'archived', is_active = false, updated_at = now()
WHERE id = @id AND deleted_at IS NULL AND status = 'published';

-- name: SoftDeleteCommunityOrg :execrows
UPDATE community_organisations
SET deleted_at = now(), is_active = false, updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: VerifyCommunityOrg :execrows
UPDATE community_organisations
SET is_verified = true, updated_at = now()
WHERE id = @id AND deleted_at IS NULL AND status = 'published';

-- name: ResolveCommunityOrgClaim :execrows
UPDATE community_organisations
SET claim_status = @claim_status,
    claim_rejected_at = CASE WHEN @claim_status = 'unclaimed' THEN now() ELSE NULL END,
    updated_at = now()
WHERE id = @id AND deleted_at IS NULL AND claim_status = 'pending';
