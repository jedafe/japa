-- Visa route comparison (§90, ADR-098)

-- name: VisaGuideExistsForRoute :one
SELECT EXISTS (
  SELECT 1 FROM contents
  WHERE id = @id
    AND content_type = 'guide'
    AND guide_category = 'visa'
    AND deleted_at IS NULL
    AND status != 'archived'
) AS exists;

-- name: ListVisaRoutes :many
SELECT vr.id, vr.destination_space_id,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       vr.visa_category, vr.name, vr.slug, vr.eligibility_summary,
       vr.requirements_json, vr.typical_fee_usd, vr.path_to_pr,
       vr.renewal_terms, vr.restrictions, vr.gov_source_url,
       vr.source_url_last_checked, vr.status, vr.is_active,
       vr.ai_generated, vr.ai_model, vr.ai_prompt_hash,
       vr.hitl_reviewed_by, vr.hitl_reviewed_at, vr.hitl_review_notes,
       vr.is_japabot_indexed, vr.guide_id, cg.title AS guide_title,
       cg.deleted_at AS guide_deleted_at, cg.status AS guide_raw_status,
       CAST(CASE WHEN cg.content_type = 'guide'
             AND cg.guide_category = 'visa'
             AND cg.status = 'published'
             AND cg.deleted_at IS NULL
            THEN cg.id
       END AS uuid) AS checklist_guide_id,
       vps.median_days, vps.sample_count, vps.period_start,
       rev.username AS hitl_reviewer_username,
       vr.created_at, vr.updated_at
FROM visa_routes vr
LEFT JOIN spaces ds ON ds.id = vr.destination_space_id
LEFT JOIN contents cg ON cg.id = vr.guide_id
LEFT JOIN LATERAL (
    SELECT median_days, sample_count::numeric AS sample_count, period_start
    FROM visa_processing_stats vps
    WHERE vps.destination_space_id = vr.destination_space_id
      AND vps.visa_category = vr.visa_category
    ORDER BY vps.period_start DESC, vps.sample_count DESC
    LIMIT 1
) vps ON true
LEFT JOIN users rev ON rev.id = vr.hitl_reviewed_by
WHERE vr.status = 'published'
  AND vr.is_active = true
  AND (@dest_space::uuid IS NULL OR vr.destination_space_id = @dest_space)
  AND (@profession::text = '' OR (
  (jsonb_typeof(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'profession_groups') = 'array'
   AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'profession_groups') AS pg
               WHERE pg ILIKE '%' || @profession::text || '%'))
  OR COALESCE(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->>'profession', '') ILIKE '%' || @profession::text || '%'
))
  AND (@education::text = '' OR (
  CASE lower(COALESCE(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->>'min_education', ''))
    WHEN 'none' THEN 0 WHEN 'high_school' THEN 1 WHEN 'secondary' THEN 1
    WHEN 'diploma' THEN 2 WHEN 'associate' THEN 2
    WHEN 'bachelor' THEN 3 WHEN 'degree' THEN 3 WHEN 'bachelors' THEN 3
    WHEN 'master' THEN 4 WHEN 'masters' THEN 4 WHEN 'mba' THEN 4
    WHEN 'phd' THEN 5 WHEN 'doctorate' THEN 5
    ELSE 0
END <= CASE lower(COALESCE(@education::text, ''))
    WHEN 'none' THEN 0 WHEN 'high_school' THEN 1 WHEN 'secondary' THEN 1
    WHEN 'diploma' THEN 2 WHEN 'associate' THEN 2
    WHEN 'bachelor' THEN 3 WHEN 'degree' THEN 3 WHEN 'bachelors' THEN 3
    WHEN 'master' THEN 4 WHEN 'masters' THEN 4 WHEN 'mba' THEN 4
    WHEN 'phd' THEN 5 WHEN 'doctorate' THEN 5
    ELSE 99
END
  OR COALESCE(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->>'education', '') ILIKE '%' || @education::text || '%'
  OR (jsonb_typeof(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'education_levels') = 'array'
      AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'education_levels') AS el
                  WHERE el ILIKE '%' || @education::text || '%'))
))
  AND (CAST(@experience_years AS int) = 0 OR (NOT CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END ? 'experience_years' OR COALESCE(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->>'experience_years', '') !~ '^\d+$' OR (CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->>'experience_years')::int <= CAST(@experience_years AS int)))
  AND (CAST(@age AS int) = 0 OR (NOT CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END ? 'age_range'
  OR (
    (CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'age_range'->>'min' IS NULL
     OR CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'age_range'->>'min' !~ '^\d+$'
     OR (CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'age_range'->>'min')::int <= CAST(@age AS int))
    AND
    (CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'age_range'->>'max' IS NULL
     OR CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'age_range'->>'max' !~ '^\d+$'
     OR (CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'age_range'->>'max')::int >= CAST(@age AS int))
  )))
  AND (NOT CAST(@has_origin AS bool) OR (NOT (CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END ?| '{eligible_countries,eligible_nationalities,origin_countries}'::text[])
  OR EXISTS (
    SELECT 1 FROM jsonb_each(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END) AS e(k, v)
    WHERE e.k = ANY('{eligible_countries,eligible_nationalities,origin_countries}'::text[])
      AND (
        (jsonb_typeof(e.v) = 'array' AND EXISTS (
           SELECT 1 FROM jsonb_array_elements_text(e.v) AS c
           WHERE lower(c) = lower(@origin_code::text) OR c ILIKE '%' || @origin_name::text || '%'))
        OR (jsonb_typeof(e.v) = 'string' AND (
           lower(e.v #>> '{}') = lower(@origin_code::text) OR e.v #>> '{}' ILIKE '%' || @origin_name::text || '%'))
      )
  )))
ORDER BY vr.name ASC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountVisaRoutes :one
SELECT COUNT(*) FROM visa_routes vr
WHERE vr.status = 'published'
  AND vr.is_active = true
  AND (@dest_space::uuid IS NULL OR vr.destination_space_id = @dest_space)
  AND (@profession::text = '' OR (
  (jsonb_typeof(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'profession_groups') = 'array'
   AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'profession_groups') AS pg
               WHERE pg ILIKE '%' || @profession::text || '%'))
  OR COALESCE(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->>'profession', '') ILIKE '%' || @profession::text || '%'
))
  AND (@education::text = '' OR (
  CASE lower(COALESCE(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->>'min_education', ''))
    WHEN 'none' THEN 0 WHEN 'high_school' THEN 1 WHEN 'secondary' THEN 1
    WHEN 'diploma' THEN 2 WHEN 'associate' THEN 2
    WHEN 'bachelor' THEN 3 WHEN 'degree' THEN 3 WHEN 'bachelors' THEN 3
    WHEN 'master' THEN 4 WHEN 'masters' THEN 4 WHEN 'mba' THEN 4
    WHEN 'phd' THEN 5 WHEN 'doctorate' THEN 5
    ELSE 0
END <= CASE lower(COALESCE(@education::text, ''))
    WHEN 'none' THEN 0 WHEN 'high_school' THEN 1 WHEN 'secondary' THEN 1
    WHEN 'diploma' THEN 2 WHEN 'associate' THEN 2
    WHEN 'bachelor' THEN 3 WHEN 'degree' THEN 3 WHEN 'bachelors' THEN 3
    WHEN 'master' THEN 4 WHEN 'masters' THEN 4 WHEN 'mba' THEN 4
    WHEN 'phd' THEN 5 WHEN 'doctorate' THEN 5
    ELSE 99
END
  OR COALESCE(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->>'education', '') ILIKE '%' || @education::text || '%'
  OR (jsonb_typeof(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'education_levels') = 'array'
      AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'education_levels') AS el
                  WHERE el ILIKE '%' || @education::text || '%'))
))
  AND (CAST(@experience_years AS int) = 0 OR (NOT CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END ? 'experience_years' OR COALESCE(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->>'experience_years', '') !~ '^\d+$' OR (CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->>'experience_years')::int <= CAST(@experience_years AS int)))
  AND (CAST(@age AS int) = 0 OR (NOT CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END ? 'age_range'
  OR (
    (CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'age_range'->>'min' IS NULL
     OR CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'age_range'->>'min' !~ '^\d+$'
     OR (CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'age_range'->>'min')::int <= CAST(@age AS int))
    AND
    (CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'age_range'->>'max' IS NULL
     OR CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'age_range'->>'max' !~ '^\d+$'
     OR (CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END->'age_range'->>'max')::int >= CAST(@age AS int))
  )))
  AND (NOT CAST(@has_origin AS bool) OR (NOT (CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END ?| '{eligible_countries,eligible_nationalities,origin_countries}'::text[])
  OR EXISTS (
    SELECT 1 FROM jsonb_each(CASE WHEN jsonb_typeof(requirements_json) = 'object' THEN requirements_json ELSE '{}'::jsonb END) AS e(k, v)
    WHERE e.k = ANY('{eligible_countries,eligible_nationalities,origin_countries}'::text[])
      AND (
        (jsonb_typeof(e.v) = 'array' AND EXISTS (
           SELECT 1 FROM jsonb_array_elements_text(e.v) AS c
           WHERE lower(c) = lower(@origin_code::text) OR c ILIKE '%' || @origin_name::text || '%'))
        OR (jsonb_typeof(e.v) = 'string' AND (
           lower(e.v #>> '{}') = lower(@origin_code::text) OR e.v #>> '{}' ILIKE '%' || @origin_name::text || '%'))
      )
  )));

-- name: GetVisaRouteByID :one
SELECT vr.id, vr.destination_space_id,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       vr.visa_category, vr.name, vr.slug, vr.eligibility_summary,
       vr.requirements_json, vr.typical_fee_usd, vr.path_to_pr,
       vr.renewal_terms, vr.restrictions, vr.gov_source_url,
       vr.source_url_last_checked, vr.status, vr.is_active,
       vr.ai_generated, vr.ai_model, vr.ai_prompt_hash,
       vr.hitl_reviewed_by, vr.hitl_reviewed_at, vr.hitl_review_notes,
       vr.is_japabot_indexed, vr.guide_id, cg.title AS guide_title,
       cg.deleted_at AS guide_deleted_at, cg.status AS guide_raw_status,
       CAST(CASE WHEN cg.content_type = 'guide'
             AND cg.guide_category = 'visa'
             AND cg.status = 'published'
             AND cg.deleted_at IS NULL
            THEN cg.id
       END AS uuid) AS checklist_guide_id,
       vps.median_days, vps.sample_count, vps.period_start,
       rev.username AS hitl_reviewer_username,
       vr.created_at, vr.updated_at
FROM visa_routes vr
LEFT JOIN spaces ds ON ds.id = vr.destination_space_id
LEFT JOIN contents cg ON cg.id = vr.guide_id
LEFT JOIN LATERAL (
    SELECT median_days, sample_count::numeric AS sample_count, period_start
    FROM visa_processing_stats vps
    WHERE vps.destination_space_id = vr.destination_space_id
      AND vps.visa_category = vr.visa_category
    ORDER BY vps.period_start DESC, vps.sample_count DESC
    LIMIT 1
) vps ON true
LEFT JOIN users rev ON rev.id = vr.hitl_reviewed_by
WHERE vr.id = @id
LIMIT 1;

-- name: GetVisaRouteBySlugDest :one
SELECT vr.id, vr.destination_space_id,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       vr.visa_category, vr.name, vr.slug, vr.eligibility_summary,
       vr.requirements_json, vr.typical_fee_usd, vr.path_to_pr,
       vr.renewal_terms, vr.restrictions, vr.gov_source_url,
       vr.source_url_last_checked, vr.status, vr.is_active,
       vr.ai_generated, vr.ai_model, vr.ai_prompt_hash,
       vr.hitl_reviewed_by, vr.hitl_reviewed_at, vr.hitl_review_notes,
       vr.is_japabot_indexed, vr.guide_id, cg.title AS guide_title,
       cg.deleted_at AS guide_deleted_at, cg.status AS guide_raw_status,
       CAST(CASE WHEN cg.content_type = 'guide'
             AND cg.guide_category = 'visa'
             AND cg.status = 'published'
             AND cg.deleted_at IS NULL
            THEN cg.id
       END AS uuid) AS checklist_guide_id,
       vps.median_days, vps.sample_count, vps.period_start,
       rev.username AS hitl_reviewer_username,
       vr.created_at, vr.updated_at
FROM visa_routes vr
LEFT JOIN spaces ds ON ds.id = vr.destination_space_id
LEFT JOIN contents cg ON cg.id = vr.guide_id
LEFT JOIN LATERAL (
    SELECT median_days, sample_count::numeric AS sample_count, period_start
    FROM visa_processing_stats vps
    WHERE vps.destination_space_id = vr.destination_space_id
      AND vps.visa_category = vr.visa_category
    ORDER BY vps.period_start DESC, vps.sample_count DESC
    LIMIT 1
) vps ON true
LEFT JOIN users rev ON rev.id = vr.hitl_reviewed_by
WHERE vr.slug = @slug AND vr.destination_space_id = @dest_space
LIMIT 1;

-- name: GetVisaRouteBySlugOnly :one
SELECT vr.id, vr.destination_space_id,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       vr.visa_category, vr.name, vr.slug, vr.eligibility_summary,
       vr.requirements_json, vr.typical_fee_usd, vr.path_to_pr,
       vr.renewal_terms, vr.restrictions, vr.gov_source_url,
       vr.source_url_last_checked, vr.status, vr.is_active,
       vr.ai_generated, vr.ai_model, vr.ai_prompt_hash,
       vr.hitl_reviewed_by, vr.hitl_reviewed_at, vr.hitl_review_notes,
       vr.is_japabot_indexed, vr.guide_id, cg.title AS guide_title,
       cg.deleted_at AS guide_deleted_at, cg.status AS guide_raw_status,
       CAST(CASE WHEN cg.content_type = 'guide'
             AND cg.guide_category = 'visa'
             AND cg.status = 'published'
             AND cg.deleted_at IS NULL
            THEN cg.id
       END AS uuid) AS checklist_guide_id,
       vps.median_days, vps.sample_count, vps.period_start,
       rev.username AS hitl_reviewer_username,
       vr.created_at, vr.updated_at
FROM visa_routes vr
LEFT JOIN spaces ds ON ds.id = vr.destination_space_id
LEFT JOIN contents cg ON cg.id = vr.guide_id
LEFT JOIN LATERAL (
    SELECT median_days, sample_count::numeric AS sample_count, period_start
    FROM visa_processing_stats vps
    WHERE vps.destination_space_id = vr.destination_space_id
      AND vps.visa_category = vr.visa_category
    ORDER BY vps.period_start DESC, vps.sample_count DESC
    LIMIT 1
) vps ON true
LEFT JOIN users rev ON rev.id = vr.hitl_reviewed_by
WHERE vr.slug = @slug
ORDER BY vr.created_at ASC
LIMIT 1;

-- name: GetVisaRoutesByIDs :many
SELECT vr.id, vr.destination_space_id,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       vr.visa_category, vr.name, vr.slug, vr.eligibility_summary,
       vr.requirements_json, vr.typical_fee_usd, vr.path_to_pr,
       vr.renewal_terms, vr.restrictions, vr.gov_source_url,
       vr.source_url_last_checked, vr.status, vr.is_active,
       vr.ai_generated, vr.ai_model, vr.ai_prompt_hash,
       vr.hitl_reviewed_by, vr.hitl_reviewed_at, vr.hitl_review_notes,
       vr.is_japabot_indexed, vr.guide_id, cg.title AS guide_title,
       cg.deleted_at AS guide_deleted_at, cg.status AS guide_raw_status,
       CAST(CASE WHEN cg.content_type = 'guide'
             AND cg.guide_category = 'visa'
             AND cg.status = 'published'
             AND cg.deleted_at IS NULL
            THEN cg.id
       END AS uuid) AS checklist_guide_id,
       vps.median_days, vps.sample_count, vps.period_start,
       rev.username AS hitl_reviewer_username,
       vr.created_at, vr.updated_at
FROM visa_routes vr
LEFT JOIN spaces ds ON ds.id = vr.destination_space_id
LEFT JOIN contents cg ON cg.id = vr.guide_id
LEFT JOIN LATERAL (
    SELECT median_days, sample_count::numeric AS sample_count, period_start
    FROM visa_processing_stats vps
    WHERE vps.destination_space_id = vr.destination_space_id
      AND vps.visa_category = vr.visa_category
    ORDER BY vps.period_start DESC, vps.sample_count DESC
    LIMIT 1
) vps ON true
LEFT JOIN users rev ON rev.id = vr.hitl_reviewed_by
WHERE vr.id = ANY(@ids::uuid[]);

-- name: AdminListVisaRoutes :many
SELECT vr.id, vr.destination_space_id,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       vr.visa_category, vr.name, vr.slug, vr.eligibility_summary,
       vr.requirements_json, vr.typical_fee_usd, vr.path_to_pr,
       vr.renewal_terms, vr.restrictions, vr.gov_source_url,
       vr.source_url_last_checked, vr.status, vr.is_active,
       vr.ai_generated, vr.ai_model, vr.ai_prompt_hash,
       vr.hitl_reviewed_by, vr.hitl_reviewed_at, vr.hitl_review_notes,
       vr.is_japabot_indexed, vr.guide_id, cg.title AS guide_title,
       cg.deleted_at AS guide_deleted_at, cg.status AS guide_raw_status,
       CAST(CASE WHEN cg.content_type = 'guide'
             AND cg.guide_category = 'visa'
             AND cg.status = 'published'
             AND cg.deleted_at IS NULL
            THEN cg.id
       END AS uuid) AS checklist_guide_id,
       vps.median_days, vps.sample_count, vps.period_start,
       rev.username AS hitl_reviewer_username,
       vr.created_at, vr.updated_at
FROM visa_routes vr
LEFT JOIN spaces ds ON ds.id = vr.destination_space_id
LEFT JOIN contents cg ON cg.id = vr.guide_id
LEFT JOIN LATERAL (
    SELECT median_days, sample_count::numeric AS sample_count, period_start
    FROM visa_processing_stats vps
    WHERE vps.destination_space_id = vr.destination_space_id
      AND vps.visa_category = vr.visa_category
    ORDER BY vps.period_start DESC, vps.sample_count DESC
    LIMIT 1
) vps ON true
LEFT JOIN users rev ON rev.id = vr.hitl_reviewed_by
WHERE (@dest_space::uuid IS NULL OR vr.destination_space_id = @dest_space)
  AND (@status::text = '' OR vr.status = @status)
  AND (NOT CAST(@active_set AS bool) OR vr.is_active = @active_value)
  AND (@visa_category::text = '' OR vr.visa_category = @visa_category)
  AND (@q::text = '' OR vr.name ILIKE @q)
ORDER BY
  CASE WHEN @sort_key::text = 'vr.name' AND @sort_dir::text = 'asc' THEN vr.name END ASC,
  CASE WHEN @sort_key::text = 'vr.name' AND @sort_dir::text <> 'asc' THEN vr.name END DESC,
  CASE WHEN @sort_key::text = 'vr.visa_category' AND @sort_dir::text = 'asc' THEN vr.visa_category END ASC,
  CASE WHEN @sort_key::text = 'vr.visa_category' AND @sort_dir::text <> 'asc' THEN vr.visa_category END DESC,
  CASE WHEN @sort_key::text = 'vr.status' AND @sort_dir::text = 'asc' THEN vr.status END ASC,
  CASE WHEN @sort_key::text = 'vr.status' AND @sort_dir::text <> 'asc' THEN vr.status END DESC,
  CASE WHEN @sort_key::text = 'ds.name' AND @sort_dir::text = 'asc' THEN ds.name END ASC,
  CASE WHEN @sort_key::text = 'ds.name' AND @sort_dir::text <> 'asc' THEN ds.name END DESC,
  CASE WHEN @sort_key::text = 'vr.updated_at' AND @sort_dir::text = 'asc' THEN vr.updated_at END ASC,
  CASE WHEN @sort_key::text = 'vr.updated_at' AND @sort_dir::text <> 'asc' THEN vr.updated_at END DESC,
  CASE WHEN (@sort_key = 'vr.created_at' OR @sort_key = '') AND @sort_dir::text = 'asc' THEN vr.created_at END ASC,
  CASE WHEN (@sort_key = 'vr.created_at' OR @sort_key = '') AND @sort_dir::text <> 'asc' THEN vr.created_at END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountAdminVisaRoutes :one
SELECT COUNT(*) FROM visa_routes vr
WHERE (@dest_space::uuid IS NULL OR vr.destination_space_id = @dest_space)
  AND (@status::text = '' OR vr.status = @status)
  AND (NOT CAST(@active_set AS bool) OR vr.is_active = @active_value)
  AND (@visa_category::text = '' OR vr.visa_category = @visa_category)
  AND (@q::text = '' OR vr.name ILIKE @q);

-- name: CreateVisaRoute :one
INSERT INTO visa_routes (
    destination_space_id, visa_category, name, slug,
    eligibility_summary, requirements_json, typical_fee_usd, path_to_pr,
    renewal_terms, restrictions, gov_source_url, source_url_last_checked,
    status, is_active, ai_generated, ai_model, ai_prompt_hash, guide_id
) VALUES (@destination_space_id, @visa_category, @name, @slug,
    @eligibility_summary, @requirements_json, @typical_fee_usd, @path_to_pr,
    @renewal_terms, @restrictions, @gov_source_url, @source_url_last_checked,
    @status, @is_active, @ai_generated, @ai_model, @ai_prompt_hash, @guide_id)
RETURNING id;

-- name: UpdateVisaRoute :execrows
UPDATE visa_routes
SET destination_space_id = COALESCE(sqlc.narg(destination_space_id), destination_space_id),
    visa_category = COALESCE(sqlc.narg(visa_category), visa_category),
    name = COALESCE(sqlc.narg(name), name),
    slug = COALESCE(sqlc.narg(slug), slug),
    eligibility_summary = COALESCE(sqlc.narg(eligibility_summary), eligibility_summary),
    requirements_json = COALESCE(sqlc.narg(requirements_json), requirements_json),
    typical_fee_usd = COALESCE(sqlc.narg(typical_fee_usd), typical_fee_usd),
    path_to_pr = COALESCE(sqlc.narg(path_to_pr), path_to_pr),
    renewal_terms = COALESCE(sqlc.narg(renewal_terms), renewal_terms),
    restrictions = COALESCE(sqlc.narg(restrictions), restrictions),
    gov_source_url = COALESCE(sqlc.narg(gov_source_url), gov_source_url),
    source_url_last_checked = COALESCE(sqlc.narg(source_url_last_checked), source_url_last_checked),
    status = COALESCE(sqlc.narg(status), status),
    is_active = COALESCE(sqlc.narg(is_active), is_active),
    ai_generated = COALESCE(sqlc.narg(ai_generated), ai_generated),
    ai_model = COALESCE(sqlc.narg(ai_model), ai_model),
    ai_prompt_hash = COALESCE(sqlc.narg(ai_prompt_hash), ai_prompt_hash),
    guide_id = CASE WHEN CAST(@clear_guide_id AS bool) THEN NULL ELSE COALESCE(sqlc.narg(guide_id), guide_id) END,
    updated_at = now()
WHERE id = @id;

-- name: ApproveVisaRoute :execrows
UPDATE visa_routes
SET hitl_reviewed_by = @reviewer,
    hitl_reviewed_at = now(),
    hitl_review_notes = @notes,
    status = 'published',
    is_active = true,
    updated_at = now()
WHERE id = @id;

-- name: DeactivateVisaRoute :execrows
UPDATE visa_routes
SET is_active = false, updated_at = now()
WHERE id = @id;

-- name: ResolveVisaSpaceID :one
SELECT id
FROM spaces
WHERE level = 'country'
  AND status = 'active'
  AND deleted_at IS NULL
  AND (upper(geo_code) = upper(@raw) OR slug = @raw)
ORDER BY created_at ASC
LIMIT 1;

-- name: VisaSpaceGeoAndName :one
SELECT geo_code, name FROM spaces WHERE id = @id;

-- name: VisaSpaceTermsByRaw :one
SELECT geo_code, name
FROM spaces
WHERE level = 'country'
  AND status = 'active'
  AND deleted_at IS NULL
  AND (upper(geo_code) = upper(@raw) OR slug = @raw OR name ILIKE @raw)
ORDER BY created_at ASC
LIMIT 1;
