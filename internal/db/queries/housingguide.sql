-- Housing guide tool store (§96, ADR-088, ADR-104, guide-tool-binding)

-- name: HousingSpaceName :one
SELECT name FROM spaces
WHERE id = @id AND deleted_at IS NULL
LIMIT 1;

-- name: ListHousingGuides :many
SELECT hg.id, hg.destination_space_id, hg.city_space_id,
       hg.accommodation_type, hg.search_platforms, hg.landlord_requirements,
       hg.rent_ranges, hg.scam_categories, hg.tips, hg.status, hg.is_active,
       hg.ai_generated, hg.ai_model, hg.ai_prompt_hash,
       hg.hitl_reviewed_by, hg.hitl_reviewed_at, hg.hitl_review_notes,
       hg.last_verified_at, hg.is_japabot_indexed,
       hg.created_at, hg.updated_at,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       cs.name AS city_space_name, cs.geo_code AS city_space_code,
       u.username AS reviewer_name
FROM housing_guides hg
LEFT JOIN spaces ds ON ds.id = hg.destination_space_id
LEFT JOIN spaces cs ON cs.id = hg.city_space_id
LEFT JOIN users u ON u.id = hg.hitl_reviewed_by
WHERE (@status::text <> '' AND hg.status = @status OR @status::text = '' AND hg.status = 'published')
  AND hg.is_active = @active
  AND (@dest_space::uuid IS NULL OR hg.destination_space_id = @dest_space)
  AND (@city_space::uuid IS NULL OR hg.city_space_id = @city_space)
  AND (@accommodation_type::text = '' OR hg.accommodation_type = @accommodation_type)
ORDER BY hg.updated_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountHousingGuides :one
SELECT COUNT(*) FROM housing_guides hg
WHERE (@status::text <> '' AND hg.status = @status OR @status::text = '' AND hg.status = 'published')
  AND hg.is_active = @active
  AND (@dest_space::uuid IS NULL OR hg.destination_space_id = @dest_space)
  AND (@city_space::uuid IS NULL OR hg.city_space_id = @city_space)
  AND (@accommodation_type::text = '' OR hg.accommodation_type = @accommodation_type);

-- name: GetHousingGuideByID :one
SELECT hg.id, hg.destination_space_id, hg.city_space_id,
       hg.accommodation_type, hg.search_platforms, hg.landlord_requirements,
       hg.rent_ranges, hg.scam_categories, hg.tips, hg.status, hg.is_active,
       hg.ai_generated, hg.ai_model, hg.ai_prompt_hash,
       hg.hitl_reviewed_by, hg.hitl_reviewed_at, hg.hitl_review_notes,
       hg.last_verified_at, hg.is_japabot_indexed,
       hg.created_at, hg.updated_at,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       cs.name AS city_space_name, cs.geo_code AS city_space_code,
       u.username AS reviewer_name
FROM housing_guides hg
LEFT JOIN spaces ds ON ds.id = hg.destination_space_id
LEFT JOIN spaces cs ON cs.id = hg.city_space_id
LEFT JOIN users u ON u.id = hg.hitl_reviewed_by
WHERE hg.id = @id
LIMIT 1;

-- name: GetPublishedHousingGuideByID :one
SELECT hg.id, hg.destination_space_id, hg.city_space_id,
       hg.accommodation_type, hg.search_platforms, hg.landlord_requirements,
       hg.rent_ranges, hg.scam_categories, hg.tips, hg.status, hg.is_active,
       hg.ai_generated, hg.ai_model, hg.ai_prompt_hash,
       hg.hitl_reviewed_by, hg.hitl_reviewed_at, hg.hitl_review_notes,
       hg.last_verified_at, hg.is_japabot_indexed,
       hg.created_at, hg.updated_at,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       cs.name AS city_space_name, cs.geo_code AS city_space_code,
       u.username AS reviewer_name
FROM housing_guides hg
LEFT JOIN spaces ds ON ds.id = hg.destination_space_id
LEFT JOIN spaces cs ON cs.id = hg.city_space_id
LEFT JOIN users u ON u.id = hg.hitl_reviewed_by
WHERE hg.id = @id AND hg.status = 'published' AND hg.is_active = true
LIMIT 1;

-- name: CreateHousingGuide :one
-- ON CONFLICT on the NULLS NOT DISTINCT natural-key index — a concurrent
-- insert of the same combination yields zero rows, surfacing ErrNoRows.
INSERT INTO housing_guides (
    destination_space_id, city_space_id, accommodation_type,
    search_platforms, landlord_requirements, rent_ranges, scam_categories,
    tips, status, is_active, ai_generated, ai_model, ai_prompt_hash,
    last_verified_at, guide_id, hitl_review_notes
) VALUES (@destination_space_id, @city_space_id, @accommodation_type,
    @search_platforms, @landlord_requirements, @rent_ranges, @scam_categories,
    @tips, @status, @is_active, @ai_generated, @ai_model, @ai_prompt_hash,
    @last_verified_at, NULLIF(CAST(@guide_text AS text), '')::uuid, @hitl_review_notes)
ON CONFLICT (destination_space_id, city_space_id, accommodation_type) DO NOTHING
RETURNING id;

-- name: UpdateHousingGuide :execrows
-- Validity-as-set for the pgtype fields (destination, city, last_verified);
-- nil-means-unchanged for the pointer fields; city and last_verified have
-- tri-state clear flags — city clear wins over set, last_verified set wins
-- over clear (matching the original builder's if/else-if ordering).
UPDATE housing_guides
SET destination_space_id = COALESCE(sqlc.narg(destination_space_id), destination_space_id),
    city_space_id = CASE WHEN CAST(@clear_city AS bool) THEN NULL ELSE COALESCE(sqlc.narg(city_space_id), city_space_id) END,
    accommodation_type = COALESCE(sqlc.narg(accommodation_type), accommodation_type),
    search_platforms = COALESCE(sqlc.narg(search_platforms), search_platforms),
    landlord_requirements = COALESCE(sqlc.narg(landlord_requirements), landlord_requirements),
    rent_ranges = COALESCE(sqlc.narg(rent_ranges), rent_ranges),
    scam_categories = COALESCE(sqlc.narg(scam_categories), scam_categories),
    tips = COALESCE(sqlc.narg(tips), tips),
    status = COALESCE(sqlc.narg(status), status),
    is_active = COALESCE(sqlc.narg(is_active), is_active),
    ai_model = COALESCE(sqlc.narg(ai_model), ai_model),
    ai_prompt_hash = COALESCE(sqlc.narg(ai_prompt_hash), ai_prompt_hash),
    last_verified_at = CASE WHEN sqlc.narg(last_verified_at)::date IS NOT NULL THEN sqlc.narg(last_verified_at)
                            WHEN CAST(@clear_verified AS bool) THEN NULL
                            ELSE last_verified_at END,
    updated_at = now()
WHERE id = @id;

-- name: ApproveHousingGuide :execrows
UPDATE housing_guides
SET hitl_reviewed_by = @reviewer,
    hitl_reviewed_at = now(),
    hitl_review_notes = @notes,
    status = 'published',
    is_active = true,
    last_verified_at = CURRENT_DATE,
    updated_at = now()
WHERE id = @id
  AND status != 'published';

-- name: RejectHousingGuide :execrows
UPDATE housing_guides
SET hitl_reviewed_by = @reviewer,
    hitl_reviewed_at = now(),
    hitl_review_notes = @notes,
    status = 'rejected',
    updated_at = now()
WHERE id = @id
  AND status IN ('draft', 'ai_draft', 'pending');

-- name: AdminListHousingGuides :many
SELECT hg.id, hg.destination_space_id, hg.city_space_id,
       hg.accommodation_type, hg.search_platforms, hg.landlord_requirements,
       hg.rent_ranges, hg.scam_categories, hg.tips, hg.status, hg.is_active,
       hg.ai_generated, hg.ai_model, hg.ai_prompt_hash,
       hg.hitl_reviewed_by, hg.hitl_reviewed_at, hg.hitl_review_notes,
       hg.last_verified_at, hg.is_japabot_indexed,
       hg.created_at, hg.updated_at,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       cs.name AS city_space_name, cs.geo_code AS city_space_code,
       u.username AS reviewer_name
FROM housing_guides hg
LEFT JOIN spaces ds ON ds.id = hg.destination_space_id
LEFT JOIN spaces cs ON cs.id = hg.city_space_id
LEFT JOIN users u ON u.id = hg.hitl_reviewed_by
WHERE (@status::text = '' OR hg.status = @status)
  AND (@accommodation_type::text = '' OR hg.accommodation_type = @accommodation_type)
  AND (@dest_space::uuid IS NULL OR hg.destination_space_id = @dest_space)
  AND (@city_space::uuid IS NULL OR hg.city_space_id = @city_space)
  AND (sqlc.narg(is_active)::bool IS NULL OR hg.is_active = sqlc.narg(is_active))
  AND (@q::text = '' OR (hg.tips ILIKE '%' || @q || '%' OR hg.landlord_requirements ILIKE '%' || @q || '%'))
ORDER BY hg.created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountAdminHousingGuides :one
SELECT COUNT(*) FROM housing_guides hg
WHERE (@status::text = '' OR hg.status = @status)
  AND (@accommodation_type::text = '' OR hg.accommodation_type = @accommodation_type)
  AND (@dest_space::uuid IS NULL OR hg.destination_space_id = @dest_space)
  AND (@city_space::uuid IS NULL OR hg.city_space_id = @city_space)
  AND (sqlc.narg(is_active)::bool IS NULL OR hg.is_active = sqlc.narg(is_active))
  AND (@q::text = '' OR (hg.tips ILIKE '%' || @q || '%' OR hg.landlord_requirements ILIKE '%' || @q || '%'));

-- name: HousingPublishedGuideIDForContent :one
SELECT id FROM housing_guides
WHERE guide_id = @content_id
  AND status = 'published'
  AND is_active = true
ORDER BY created_at, id
LIMIT 1;

-- name: HousingSpaceIDByCountryGeoCode :one
SELECT id FROM spaces
WHERE level = 'country'
  AND UPPER(geo_code) = UPPER(CAST(@geo_code AS text))
  AND deleted_at IS NULL
ORDER BY created_at, id
LIMIT 1;

-- name: HousingCitySpaceIDByName :one
SELECT c.id FROM spaces c
LEFT JOIN spaces p ON p.id = c.parent_id
WHERE c.level = 'city'
  AND LOWER(BTRIM(c.name)) = LOWER(BTRIM(CAST(@name AS text)))
  AND c.deleted_at IS NULL
  AND (c.parent_id = @dest_space OR p.parent_id = @dest_space)
ORDER BY c.created_at, c.id
LIMIT 1;

-- name: HousingGuideIDForCombination :one
SELECT id FROM housing_guides
WHERE destination_space_id = @dest_space
  AND city_space_id IS NOT DISTINCT FROM @city_space
  AND COALESCE(accommodation_type, '') = COALESCE(sqlc.narg(accommodation_type), '')
ORDER BY created_at, id
LIMIT 1;

-- name: LinkHousingGuideContentID :execrows
UPDATE housing_guides
SET guide_id = COALESCE(guide_id, @content_id), updated_at = now()
WHERE id = @guide_id;

-- name: BackfillHousingGuideContentMirror :exec
UPDATE contents
SET field_values = COALESCE(field_values, '{}'::jsonb) || jsonb_build_object('guide_id', @guide_text::text),
    updated_at = now()
WHERE id = @content_id
  AND content_type = 'guide'
  AND guide_category = 'accommodation'
  AND deleted_at IS NULL;

-- name: HousingSpaceGeoCode :one
SELECT geo_code FROM spaces WHERE id = @id;

-- name: HousingSpaceCityName :one
SELECT name FROM spaces WHERE id = @id;

-- name: HousingGuideSlugForGuide :one
SELECT c.slug FROM contents c
WHERE c.content_type = 'guide'
  AND c.guide_category = 'accommodation'
  AND c.status = 'published'
  AND c.deleted_at IS NULL
  AND (
      c.field_values->>'guide_id' = @guide_text::text
      OR c.id = (SELECT guide_id FROM housing_guides WHERE id = @guide_text::uuid)
      OR (
          COALESCE(BTRIM(c.field_values->>'guide_id'), '') = ''
          AND UPPER(c.field_values->>'destination_country') = UPPER(sqlc.narg(dest_geo)::text)
          AND LOWER(COALESCE(BTRIM(c.field_values->>'city'), '')) = LOWER(COALESCE(sqlc.narg(city_name)::text, ''))
          AND LOWER(COALESCE(BTRIM(c.field_values->>'accommodation_type'), '')) = LOWER(COALESCE(sqlc.narg(accommodation_type)::text, ''))
      )
  )
ORDER BY (c.id = (SELECT guide_id FROM housing_guides WHERE id = @guide_text::uuid)) DESC,
         (c.field_values->>'guide_id' = @guide_text::text) DESC,
         c.created_at, c.id
LIMIT 1;
