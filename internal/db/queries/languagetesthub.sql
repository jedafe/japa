-- Language test hub (§94)

-- name: ListLanguageTests :many
SELECT id, slug, name, official_url, validity_months
FROM language_tests
ORDER BY name;

-- name: GetLanguageTestBySlug :one
SELECT id, slug, name, official_url, validity_months
FROM language_tests
WHERE slug = @slug;

-- name: GetLanguageTestByID :one
SELECT id, slug, name, official_url, validity_months
FROM language_tests
WHERE id = @id;

-- name: SearchLanguageTests :many
SELECT id, slug, name, official_url, validity_months
FROM language_tests
WHERE (name ILIKE @q OR slug ILIKE @q)
ORDER BY name
LIMIT @limit_rows;

-- name: ListLanguageTestRequirements :many
-- status: empty → published-only (the original's else-branch); the is_active
-- arm is always present with the Go-resolved default.
SELECT r.id, r.destination_space_id, ds.name AS dest_space_name,
       ds.geo_code AS dest_space_code, r.visa_category, r.test_id,
       t.slug AS test_slug, t.name AS test_name, r.minimum_score::text AS minimum_score,
       r.score_breakdown, r.notes, r.source_url, r.status, r.is_active,
       r.ai_generated, r.ai_model, r.ai_prompt_hash, r.hitl_reviewed_by,
       r.hitl_reviewed_at, r.hitl_review_notes, r.created_at, r.updated_at
FROM language_test_requirements r
JOIN language_tests t ON t.id = r.test_id
LEFT JOIN spaces ds ON ds.id = r.destination_space_id
WHERE (@status::text = '' AND r.status = 'published' OR @status::text <> '' AND r.status = @status)
  AND r.is_active = @is_active
  AND (@dest_space::uuid IS NULL OR r.destination_space_id = @dest_space)
  AND (@visa_category::text = '' OR r.visa_category = @visa_category)
  AND (@test_id::uuid IS NULL OR r.test_id = @test_id)
ORDER BY r.destination_space_id, r.visa_category NULLS FIRST, r.test_id
LIMIT @limit_rows OFFSET @offset_rows;

-- name: AdminListLanguageRequirements :many
SELECT r.id, r.destination_space_id, ds.name AS dest_space_name,
       ds.geo_code AS dest_space_code, r.visa_category, r.test_id,
       t.slug AS test_slug, t.name AS test_name, r.minimum_score::text AS minimum_score,
       r.score_breakdown, r.notes, r.source_url, r.status, r.is_active,
       r.ai_generated, r.ai_model, r.ai_prompt_hash, r.hitl_reviewed_by,
       r.hitl_reviewed_at, r.hitl_review_notes, r.created_at, r.updated_at
FROM language_test_requirements r
JOIN language_tests t ON t.id = r.test_id
LEFT JOIN spaces ds ON ds.id = r.destination_space_id
WHERE (@status::text = '' OR r.status = @status)
  AND (@dest_space::uuid IS NULL OR r.destination_space_id = @dest_space)
  AND (@q::text = '' OR t.name ILIKE '%' || @q || '%' OR r.notes ILIKE '%' || @q || '%')
ORDER BY r.created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountAdminLanguageRequirements :one
SELECT COUNT(*) FROM language_test_requirements r
JOIN language_tests t ON t.id = r.test_id
WHERE (@status::text = '' OR r.status = @status)
  AND (@dest_space::uuid IS NULL OR r.destination_space_id = @dest_space)
  AND (@q::text = '' OR t.name ILIKE '%' || @q || '%' OR r.notes ILIKE '%' || @q || '%');

-- name: CreateLanguageRequirement :one
INSERT INTO language_test_requirements (
    destination_space_id, visa_category, test_id, minimum_score,
    score_breakdown, notes, source_url, status, is_active,
    ai_generated, ai_model, ai_prompt_hash
) VALUES (@destination_space_id, @visa_category, @test_id, CAST(@minimum_score AS numeric),
    CAST(@score_breakdown AS jsonb), @notes, @source_url, @status, @is_active,
    @ai_generated, @ai_model, @ai_prompt_hash)
RETURNING id, destination_space_id, visa_category, test_id,
          minimum_score::text AS minimum_score, score_breakdown, notes, source_url, status,
          is_active, ai_generated, ai_model, ai_prompt_hash,
          hitl_reviewed_by, hitl_reviewed_at, hitl_review_notes,
          created_at, updated_at;

-- name: GetLanguageRequirementByID :one
SELECT r.id, r.destination_space_id, ds.name AS dest_space_name,
       ds.geo_code AS dest_space_code, r.visa_category, r.test_id,
       t.slug AS test_slug, t.name AS test_name, r.minimum_score::text AS minimum_score,
       r.score_breakdown, r.notes, r.source_url, r.status, r.is_active,
       r.ai_generated, r.ai_model, r.ai_prompt_hash, r.hitl_reviewed_by,
       r.hitl_reviewed_at, r.hitl_review_notes, r.created_at, r.updated_at
FROM language_test_requirements r
JOIN language_tests t ON t.id = r.test_id
LEFT JOIN spaces ds ON ds.id = r.destination_space_id
WHERE r.id = @id;

-- name: UpdateLanguageRequirement :one
UPDATE language_test_requirements
SET destination_space_id = COALESCE(sqlc.narg(destination_space_id), destination_space_id),
    visa_category = COALESCE(sqlc.narg(visa_category), visa_category),
    test_id = COALESCE(sqlc.narg(test_id), test_id),
    minimum_score = COALESCE(sqlc.narg(minimum_score)::numeric, minimum_score),
    score_breakdown = COALESCE(sqlc.narg(score_breakdown), score_breakdown),
    notes = COALESCE(sqlc.narg(notes), notes),
    source_url = COALESCE(sqlc.narg(source_url), source_url),
    status = COALESCE(sqlc.narg(status), status),
    is_active = COALESCE(sqlc.narg(is_active), is_active),
    ai_generated = COALESCE(sqlc.narg(ai_generated), ai_generated),
    ai_model = COALESCE(sqlc.narg(ai_model), ai_model),
    ai_prompt_hash = COALESCE(sqlc.narg(ai_prompt_hash), ai_prompt_hash),
    updated_at = now()
WHERE id = @id
RETURNING id, destination_space_id, visa_category, test_id,
          minimum_score::text AS minimum_score, score_breakdown, notes, source_url, status,
          is_active, ai_generated, ai_model, ai_prompt_hash,
          hitl_reviewed_by, hitl_reviewed_at, hitl_review_notes,
          created_at, updated_at;

-- name: DeleteLanguageRequirement :execrows
DELETE FROM language_test_requirements
WHERE id = @id;

-- name: ApproveLanguageRequirement :execrows
UPDATE language_test_requirements
SET status = 'published',
    hitl_reviewed_by = @reviewer,
    hitl_reviewed_at = now(),
    hitl_review_notes = @notes,
    updated_at = now()
WHERE id = @id AND status != 'published';

-- name: ListLanguageTestResources :many
SELECT id, test_id, title, resource_url, resource_type,
       community_rating, rating_count, created_at
FROM language_test_resources
WHERE test_id = @test_id
ORDER BY community_rating DESC NULLS LAST, created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: ListLanguageScoreStories :many
SELECT s.id, s.user_id, s.test_id, s.starting_level,
       s.final_score, s.destination_space_id, ds.name AS dest_space_name,
       s.prep_duration_weeks, s.resources_used, s.advice, s.status,
       s.created_at, u.username AS author_name,
       u.verified AS author_verified, u.verification_type AS author_verification_type
FROM language_score_stories s
LEFT JOIN spaces ds ON ds.id = s.destination_space_id
LEFT JOIN users u ON u.id = s.user_id
WHERE s.test_id = @test_id
  AND s.status = 'published'
  AND s.deleted_at IS NULL
  AND (@dest_space::uuid IS NULL OR s.destination_space_id = @dest_space)
ORDER BY s.created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CreateLanguageScoreStory :one
INSERT INTO language_score_stories (
    user_id, test_id, starting_level, final_score,
    destination_space_id, prep_duration_weeks, resources_used, advice, status
) VALUES (@user_id, @test_id, @starting_level, @final_score,
    @destination_space_id, @prep_duration_weeks, @resources_used, @advice, @status)
RETURNING id, user_id, test_id, starting_level, final_score,
          destination_space_id, prep_duration_weeks, resources_used, advice,
          status, created_at;

-- name: GetLanguageStoryAuthor :one
SELECT username, verified, verification_type FROM users WHERE id = @id;

-- name: CreateLanguageTest :one
INSERT INTO language_tests (slug, name, official_url, validity_months)
VALUES (@slug, @name, @official_url, @validity_months)
RETURNING id, slug, name, official_url, validity_months;

-- name: UpdateLanguageTest :one
UPDATE language_tests
SET slug = COALESCE(sqlc.narg(slug), slug),
    name = COALESCE(sqlc.narg(name), name),
    official_url = COALESCE(sqlc.narg(official_url), official_url),
    validity_months = COALESCE(sqlc.narg(validity_months), validity_months)
WHERE id = @id
RETURNING id, slug, name, official_url, validity_months;

-- name: DeleteLanguageTestRow :execrows
DELETE FROM language_tests
WHERE id = @id;

-- name: GetLanguageRequirementJoins :one
SELECT t.slug, t.name, ds.name AS dest_space_name, ds.geo_code AS dest_space_code
FROM language_tests t
LEFT JOIN spaces ds ON ds.id = @dest_space
WHERE t.id = @test_id;
