-- Jobs board — finder, detail, org lists, applications (§63)

-- name: IsOrgMemberWithRoles :one
SELECT EXISTS (
    SELECT 1 FROM organization_members
    WHERE user_id = @user_id AND organization_id = @organization_id
      AND role = ANY(@roles::text[])
);

-- name: ListJobFieldSelectOptions :many
SELECT cf.key, cf.options
FROM custom_fields cf
JOIN custom_field_groups g ON g.id = cf.group_id
WHERE g.slug = 'job_listing_fields' AND cf.field_type = 'select';

-- name: JobBelongsToOrg :one
SELECT EXISTS (
    SELECT 1 FROM contents
    WHERE id = @id AND organization_id = @organization_id
      AND content_type = 'job_listing' AND deleted_at IS NULL
);

-- name: CountFindJobs :one
-- The pre-conversion dynamic WHERE is fully static here: every optional
-- arm keys off empty/nil-disable, matching the builder's truth table
-- exactly. ILIKE wildcarding wraps in SQL (unescaped, as before).
SELECT COUNT(*) FROM contents c
WHERE c.content_type = 'job_listing'
  AND c.status = 'published'
  AND c.deleted_at IS NULL
  AND (@include_expired::bool OR NOT EXISTS (
        SELECT 1 FROM custom_field_values cfv
        JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
        WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
          AND cf.key = 'application_deadline'
          AND (
            cfv.value_date < now()
            OR CASE WHEN cfv.value_text ~ '^\d{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])'
                    THEN cfv.value_text::timestamptz END < now()
          )
      ))
  AND (@q::text = '' OR (c.title ILIKE '%' || @q || '%' OR c.body ILIKE '%' || @q || '%'))
  AND (@country::text = '' OR EXISTS (
        SELECT 1 FROM custom_field_values cfv
        JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
        WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
          AND cf.key = 'country'
          AND cfv.value_text = @country
      ))
  AND (@job_type::text = '' OR EXISTS (
        SELECT 1 FROM custom_field_values cfv
        JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
        WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
          AND cf.key = 'job_type'
          AND cfv.value_text = @job_type
      ))
  AND (@location_type::text = '' OR EXISTS (
        SELECT 1 FROM custom_field_values cfv
        JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
        WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
          AND cf.key = 'location_type'
          AND cfv.value_text = @location_type
      ))
  AND (sqlc.narg(visa_sponsorship)::bool IS NULL OR EXISTS (
        SELECT 1 FROM custom_field_values cfv
        JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
        WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
          AND cf.key = 'visa_sponsorship'
          AND cfv.value_bool = sqlc.narg(visa_sponsorship)::bool
      ));

-- name: FindJobs :many
-- Sort as CASE arms over lazily-evaluated correlated subqueries: the
-- firing arm matches the pre-conversion conditional LATERAL join's sort
-- key exactly (including explicit NULLS placement — salary DESC keeps
-- NULLS LAST, not the postgres DESC default).
SELECT
    c.id, c.title, c.slug, c.intel_record_id, substring(c.body from 1 for 300)::text AS body_excerpt,
    COALESCE(
        (SELECT json_object_agg(cf.key,
            CASE
                WHEN cfv.value_text IS NOT NULL THEN cfv.value_text
                WHEN cfv.value_number IS NOT NULL THEN cfv.value_number::text
                WHEN cfv.value_bool IS NOT NULL THEN cfv.value_bool::text
                ELSE ''
            END
        ) FROM custom_field_values cfv
          JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
          WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
        ),
        '{}'::json
    )::jsonb AS field_values,
    c.published_at,
    (SELECT COUNT(*) FROM job_applications ja
        WHERE ja.job_id = c.id AND ja.status <> 'withdrawn') AS applicant_count,
    c.organization_id, o.slug AS org_slug, o.name AS org_name, o.verified AS org_verified, o.website_url AS org_website,
    om.storage_bucket AS logo_bucket, om.storage_path AS logo_path,
    c.author_id, u.username, up.display_name, up.avatar_url
FROM contents c
LEFT JOIN organizations o ON o.id = c.organization_id
LEFT JOIN media om ON om.id = o.logo_media_id AND om.deleted_at IS NULL
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
WHERE c.content_type = 'job_listing'
  AND c.status = 'published'
  AND c.deleted_at IS NULL
  AND (@include_expired::bool OR NOT EXISTS (
        SELECT 1 FROM custom_field_values cfv
        JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
        WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
          AND cf.key = 'application_deadline'
          AND (
            cfv.value_date < now()
            OR CASE WHEN cfv.value_text ~ '^\d{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])'
                    THEN cfv.value_text::timestamptz END < now()
          )
      ))
  AND (@q::text = '' OR (c.title ILIKE '%' || @q || '%' OR c.body ILIKE '%' || @q || '%'))
  AND (@country::text = '' OR EXISTS (
        SELECT 1 FROM custom_field_values cfv
        JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
        WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
          AND cf.key = 'country'
          AND cfv.value_text = @country
      ))
  AND (@job_type::text = '' OR EXISTS (
        SELECT 1 FROM custom_field_values cfv
        JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
        WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
          AND cf.key = 'job_type'
          AND cfv.value_text = @job_type
      ))
  AND (@location_type::text = '' OR EXISTS (
        SELECT 1 FROM custom_field_values cfv
        JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
        WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
          AND cf.key = 'location_type'
          AND cfv.value_text = @location_type
      ))
  AND (sqlc.narg(visa_sponsorship)::bool IS NULL OR EXISTS (
        SELECT 1 FROM custom_field_values cfv
        JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
        WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
          AND cf.key = 'visa_sponsorship'
          AND cfv.value_bool = sqlc.narg(visa_sponsorship)::bool
      ))
ORDER BY
  CASE WHEN @sort::text = 'deadline_asc' THEN (
        SELECT cfv.value_text
        FROM custom_field_values cfv
        JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
        WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
          AND cf.key = 'application_deadline'
        LIMIT 1
      ) END ASC NULLS LAST,
  CASE WHEN @sort::text = 'salary_desc' THEN (
        SELECT cfv.value_number
        FROM custom_field_values cfv
        JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
        WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
          AND cf.key = 'salary_max'
        LIMIT 1
      ) END DESC NULLS LAST,
  CASE WHEN @sort::text <> 'deadline_asc' AND @sort::text <> 'salary_desc' THEN c.published_at END DESC NULLS LAST
LIMIT @lim OFFSET @off;

-- name: CountOrgJobs :one
SELECT COUNT(*) FROM contents c
WHERE c.organization_id = @organization_id
  AND c.content_type = 'job_listing' AND c.status = 'published'
  AND c.deleted_at IS NULL;

-- name: ListOrgJobs :many
SELECT
    c.id, c.title, c.slug,
    COALESCE(
        (SELECT json_object_agg(cf.key,
            CASE
                WHEN cfv.value_text IS NOT NULL THEN cfv.value_text
                WHEN cfv.value_number IS NOT NULL THEN cfv.value_number::text
                WHEN cfv.value_bool IS NOT NULL THEN cfv.value_bool::text
                ELSE ''
            END
        ) FROM custom_field_values cfv
          JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
          WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
        ),
        '{}'::json
    )::jsonb AS field_values,
    c.published_at
FROM contents c
WHERE c.organization_id = @organization_id
  AND c.content_type = 'job_listing' AND c.status = 'published'
  AND c.deleted_at IS NULL
ORDER BY c.published_at DESC NULLS LAST
LIMIT @lim OFFSET @off;

-- name: InsertJobListingContent :one
INSERT INTO contents (organization_id, author_id, content_type, title, slug, body, content_hash, status, published_at)
VALUES (@organization_id, @author_id, 'job_listing', @title, @slug, @body, @content_hash, 'published',
        COALESCE(sqlc.narg(published_at)::timestamptz, now()))
RETURNING id;

-- name: GetOrgJobByID :one
SELECT
    c.id, c.title, c.slug, c.body,
    COALESCE(
        (SELECT json_object_agg(cf.key,
            CASE
                WHEN cfv.value_text IS NOT NULL THEN cfv.value_text
                WHEN cfv.value_number IS NOT NULL THEN cfv.value_number::text
                WHEN cfv.value_bool IS NOT NULL THEN cfv.value_bool::text
                ELSE ''
            END
        ) FROM custom_field_values cfv
          JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
          WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
        ),
        '{}'::json
    )::jsonb AS field_values,
    c.published_at
FROM contents c
WHERE c.organization_id = @organization_id
  AND c.id = @id
  AND c.content_type = 'job_listing'
  AND c.deleted_at IS NULL
LIMIT 1;

-- name: UpdateJobListingContent :execrows
-- published_at is a COALESCE arm: unset means keep existing — the
-- pre-conversion conditional SET clause.
UPDATE contents SET
  updated_at = now(),
  title = @title,
  slug = @slug,
  body = @body,
  content_hash = @content_hash,
  published_at = COALESCE(sqlc.narg(published_at), published_at)
WHERE id = @id AND organization_id = @organization_id
  AND content_type = 'job_listing' AND deleted_at IS NULL;

-- name: DeleteJobFieldValue :exec
DELETE FROM custom_field_values cfv
USING custom_fields cf
WHERE cf.id = cfv.field_id
  AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
  AND cf.key = @key
  AND cfv.entity_type = 'content' AND cfv.entity_id = @entity_id;

-- name: UpsertJobFieldValueBool :exec
INSERT INTO custom_field_values (field_id, entity_type, entity_id, value_bool, source)
SELECT cf.id, 'content', @entity_id, @value_bool, 'community'
FROM custom_fields cf
WHERE cf.key = @key
  AND EXISTS (
    SELECT 1 FROM contents c
    WHERE c.id = @entity_id AND c.content_type = 'job_listing'
  )
ON CONFLICT (field_id, entity_type, entity_id)
DO UPDATE SET value_bool = @value_bool, source = EXCLUDED.source, updated_at = now();

-- name: UpsertJobFieldValueNumber :exec
INSERT INTO custom_field_values (field_id, entity_type, entity_id, value_number, source)
SELECT cf.id, 'content', @entity_id, CAST(@value_text AS text)::numeric, 'community'
FROM custom_fields cf
WHERE cf.key = @key
  AND EXISTS (
    SELECT 1 FROM contents c
    WHERE c.id = @entity_id AND c.content_type = 'job_listing'
  )
ON CONFLICT (field_id, entity_type, entity_id)
DO UPDATE SET value_number = CAST(@value_text AS text)::numeric, source = EXCLUDED.source, updated_at = now();

-- name: UpsertJobFieldValueText :exec
INSERT INTO custom_field_values (field_id, entity_type, entity_id, value_text, source)
SELECT cf.id, 'content', @entity_id, @value_text, 'community'
FROM custom_fields cf
WHERE cf.key = @key
  AND EXISTS (
    SELECT 1 FROM contents c
    WHERE c.id = @entity_id AND c.content_type = 'job_listing'
  )
ON CONFLICT (field_id, entity_type, entity_id)
DO UPDATE SET value_text = @value_text, source = EXCLUDED.source, updated_at = now();

-- name: GetJobApplicationGate :one
SELECT c.status,
    EXISTS (
        SELECT 1 FROM custom_field_values cfv
        JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
        WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
          AND cf.key = 'application_deadline'
          AND (
            cfv.value_date < now()
            OR CASE WHEN cfv.value_text ~ '^\d{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])'
                    THEN cfv.value_text::timestamptz END < now()
          )
    ) AS deadline_hit
FROM contents c
WHERE c.id = @id AND c.content_type = 'job_listing' AND c.deleted_at IS NULL;

-- name: GetFormSubmissionOwner :one
SELECT user_id FROM form_submissions WHERE id = @id;

-- name: GetJobDetailBySlug :one
SELECT
    c.id, c.title, c.slug, c.body, c.organization_id, c.intel_record_id,
    COALESCE(
        (SELECT json_object_agg(cf.key,
            CASE
                WHEN cfv.value_text IS NOT NULL THEN cfv.value_text
                WHEN cfv.value_number IS NOT NULL THEN cfv.value_number::text
                WHEN cfv.value_bool IS NOT NULL THEN cfv.value_bool::text
                ELSE ''
            END
        ) FROM custom_field_values cfv
          JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
          WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
        ),
        '{}'::json
    )::jsonb AS field_values,
    c.published_at,
    c.seo_indexable, c.visibility,
    c.author_id,
    o.slug AS org_slug, o.name AS org_name, o.verified AS org_verified, o.website_url AS org_website,
    om.storage_bucket AS logo_bucket, om.storage_path AS logo_path,
    u.username, up.display_name, up.avatar_url,
    (SELECT COUNT(*) FROM job_applications ja
        WHERE ja.job_id = c.id AND ja.status <> 'withdrawn') AS applicant_count
FROM contents c
LEFT JOIN organizations o ON o.id = c.organization_id
LEFT JOIN media om ON om.id = o.logo_media_id AND om.deleted_at IS NULL
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
WHERE c.content_type = 'job_listing'
  AND c.status = 'published'
  AND c.deleted_at IS NULL
  AND c.slug = @slug
LIMIT 1;

-- name: FindJobApplication :one
SELECT id, job_id, applicant_id, submission_id, status, employer_notes, applied_at, status_updated_at
FROM job_applications
WHERE job_id = @job_id AND applicant_id = @applicant_id
LIMIT 1;

-- name: CountAdminJobs :one
SELECT COUNT(*) FROM contents c
WHERE c.content_type = 'job_listing' AND c.deleted_at IS NULL
  AND (@status::text = '' OR c.status = @status)
  AND (@q::text = '' OR c.title ILIKE '%' || @q || '%');

-- name: AdminListJobs :many
-- Whitelist-validated sort canonicalized Go-side into 'col:dir' keys; the
-- CASE arms implement it without interpolation. Fallback arm: unknown keys
-- order by created_at DESC, matching the pre-conversion default — ties
-- broken by created_at as before.
SELECT
    c.id, c.title, c.slug, c.body, c.status,
    COALESCE(
        (SELECT cfv.value_bool
         FROM custom_field_values cfv
         JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
         WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id
           AND cf.key = 'is_featured'
         LIMIT 1),
        false
    )::bool AS is_featured,
    c.organization_id, c.author_id,
    COALESCE(
        (SELECT json_object_agg(cf.key,
            CASE
                WHEN cfv.value_text IS NOT NULL THEN cfv.value_text
                WHEN cfv.value_number IS NOT NULL THEN cfv.value_number::text
                WHEN cfv.value_bool IS NOT NULL THEN cfv.value_bool::text
                ELSE ''
            END
        ) FROM custom_field_values cfv
          JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
          WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id),
        '{}'::json
    )::jsonb AS field_values,
    c.published_at, c.created_at
FROM contents c
WHERE c.content_type = 'job_listing' AND c.deleted_at IS NULL
  AND (@status::text = '' OR c.status = @status)
  AND (@q::text = '' OR c.title ILIKE '%' || @q || '%')
ORDER BY
  CASE WHEN @sort_key::text = 'title:asc' THEN c.title END ASC,
  CASE WHEN @sort_key::text = 'title:desc' THEN c.title END DESC,
  CASE WHEN @sort_key::text = 'status:asc' THEN c.status END ASC,
  CASE WHEN @sort_key::text = 'status:desc' THEN c.status END DESC,
  CASE WHEN @sort_key::text = 'created_at:asc' THEN c.created_at END ASC,
  c.created_at DESC
LIMIT @lim OFFSET @off;

-- name: AdminJobStatusDistribution :many
SELECT status, COUNT(*) AS count
FROM contents
WHERE content_type = 'job_listing'
  AND deleted_at IS NULL
GROUP BY status
ORDER BY count DESC;

-- name: JobListingExistsLive :one
SELECT EXISTS (
    SELECT 1 FROM contents
    WHERE id = @id AND content_type = 'job_listing' AND deleted_at IS NULL
);

-- name: GetJobFeaturedValue :one
SELECT COALESCE(
    (SELECT cfv.value_bool
     FROM custom_field_values cfv
     JOIN custom_fields cf ON cf.id = cfv.field_id
          AND cf.group_id = (SELECT g.id FROM custom_field_groups g WHERE g.slug = 'job_listing_fields')
     JOIN contents c ON c.id = cfv.entity_id
     WHERE cfv.entity_type = 'content' AND cfv.entity_id = @entity_id
       AND c.content_type = 'job_listing'
       AND cf.key = 'is_featured'
     LIMIT 1),
    false
)::bool AS coalesce;

-- name: GetJobFeaturedFieldID :one
SELECT cf.id FROM custom_fields cf
JOIN custom_field_groups g ON g.id = cf.group_id
WHERE g.slug = 'job_listing_fields' AND cf.key = 'is_featured'
LIMIT 1;

-- name: UpsertJobFeaturedValue :exec
INSERT INTO custom_field_values (field_id, entity_type, entity_id, value_bool, source)
SELECT @field_id, 'content', @entity_id, @value_bool, 'admin'
WHERE EXISTS (
    SELECT 1 FROM contents c
    WHERE c.id = @entity_id AND c.content_type = 'job_listing'
)
ON CONFLICT (field_id, entity_type, entity_id)
DO UPDATE SET value_bool = @value_bool, source = EXCLUDED.source, updated_at = now();

-- name: GetJobSlugForPurge :one
SELECT slug FROM contents WHERE id = @id AND content_type = 'job_listing';

-- name: AdminUpdateJobContent :execrows
-- Each nil-able input is a COALESCE arm: nil means leave the column
-- untouched — the pre-conversion conditional SET parts. content_hash
-- recompute happens Go-side when body is provided (Rule 12); when body is
-- nil, both body and content_hash are untouched.
UPDATE contents SET
  updated_at = now(),
  title = COALESCE(sqlc.narg(title), title),
  body = COALESCE(sqlc.narg(body), body),
  content_hash = CASE WHEN sqlc.narg(body) IS NOT NULL THEN sqlc.narg(content_hash) ELSE content_hash END,
  status = COALESCE(sqlc.narg(status), status)
WHERE id = @id AND content_type = 'job_listing';

-- name: SoftDeleteJobListing :execrows
UPDATE contents SET deleted_at = now(), updated_at = now()
WHERE id = @id AND content_type = 'job_listing' AND deleted_at IS NULL;
