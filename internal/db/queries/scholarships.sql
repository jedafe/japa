-- scholarships.sql — Scholarship Finder queries (Section 73, ADR-073).
-- Covers saved scholarship tracker CRUD, finder queries on published
-- scholarship guides, and admin stats/deadline reports.
-- Ref: japaconnect-engineering/sections/73-scholarship-finder.md
--      japaconnect-engineering/adr/ADR-073-scholarship-finder.md

-- =====================================================================
-- Save a scholarship (insert into tracker). scholarship_id is the canonical
-- target for new rows; guide_id is retained when the projection already has
-- its editorial contents row so legacy guide-keyed reads keep working.
-- =====================================================================

-- name: SaveScholarship :one
INSERT INTO saved_scholarships (user_id, guide_id, scholarship_id, status, remind_before_days)
VALUES (@user_id, @guide_id, @scholarship_id, 'saved', @remind_before_days)
ON CONFLICT DO NOTHING
RETURNING *;

-- =====================================================================
-- Update a saved scholarship's status/notes/reminder_days. The target
-- predicate accepts the canonical projection id and/or its linked legacy
-- guide id so old guide-keyed clients and new projection-keyed clients
-- converge on the same row.
-- =====================================================================

-- name: UpdateSavedScholarship :one
UPDATE saved_scholarships
SET
 status = COALESCE(sqlc.narg(status), status),
 notes = COALESCE(sqlc.narg(notes), notes),
 remind_before_days = COALESCE(sqlc.narg(remind_before_days), remind_before_days),
 updated_at = now()
WHERE user_id = @user_id
 AND (
   (@scholarship_id::uuid IS NOT NULL AND scholarship_id = @scholarship_id)
   OR (@guide_id::uuid IS NOT NULL AND guide_id = @guide_id)
 )
RETURNING *;

-- =====================================================================
-- Unsave (delete) a scholarship from the tracker.
-- =====================================================================

-- name: DeleteSavedScholarship :exec
DELETE FROM saved_scholarships
WHERE user_id = @user_id
 AND (
   (@scholarship_id::uuid IS NOT NULL AND scholarship_id = @scholarship_id)
   OR (@guide_id::uuid IS NOT NULL AND guide_id = @guide_id)
 );

-- =====================================================================
-- Get a single saved scholarship record.
-- =====================================================================

-- name: GetSavedScholarship :one
SELECT * FROM saved_scholarships
WHERE user_id = @user_id
 AND (
   (@scholarship_id::uuid IS NOT NULL AND scholarship_id = @scholarship_id)
   OR (@guide_id::uuid IS NOT NULL AND guide_id = @guide_id)
 );

-- =====================================================================
-- Batch projection details keyed by scholarships.id. The contents join is
-- deliberately LEFT: saved projection-only rows must remain visible before
-- Studio creates their optional editorial wrapper. Editorial fields are joined
-- only when public so draft/unpublished guide data is never exposed through
-- the private tracker.
-- =====================================================================

-- name: ListScholarshipDetailsByIDs :many
SELECT
 s.id,
 s.intel_record_id,
 CASE WHEN c.id IS NOT NULL THEN s.guide_id ELSE NULL::uuid END AS guide_id,
 s.title,
 s.slug,
 c.meta_description,
 s.country,
 s.country_space_id,
 s.degree_level,
 s.fields_of_study,
 s.deadline,
 s.application_url,
 s.university,
 s.eligible_countries,
 s.funding,
 s.description,
 (
   SELECT COALESCE(jsonb_object_agg(cf.key, cfv.value_text), '{}'::jsonb) || COALESCE(c.field_values, '{}'::jsonb)
   FROM custom_field_values cfv
   JOIN custom_fields cf ON cf.id = cfv.field_id
   WHERE cfv.entity_id = c.id AND cfv.entity_type = 'content'
     AND cf.key IN ('eligibility_criteria','how_to_apply','contact_email','award_amount_usd','is_renewable','provider_institution','countries_eligible','level_of_study','application_deadline','application_link','description')
 )::jsonb AS field_values
FROM scholarships s
LEFT JOIN contents c ON c.id = s.guide_id
 AND c.status = 'published'
 AND c.deleted_at IS NULL
 AND c.guide_category = 'scholarship'
WHERE s.id = ANY(@ids::uuid[]);

-- =====================================================================
-- List a user's saved scholarships. Canonical projection rows are joined
-- directly; legacy guide-only rows fall back through scholarships.guide_id.
-- The contents join is deliberately LEFT: projection-only opportunities must
-- remain visible before the Studio creates their editorial wrapper.
-- =====================================================================

-- name: ListSavedScholarships :many
SELECT
 ss.*,
 COALESCE(s.id, legacy_s.id) AS projection_id,
 COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id) AS effective_guide_id,
 c.title AS guide_title,
 c.slug AS guide_slug
FROM saved_scholarships ss
LEFT JOIN scholarships s ON s.id = ss.scholarship_id
LEFT JOIN scholarships legacy_s ON ss.scholarship_id IS NULL AND legacy_s.guide_id = ss.guide_id
LEFT JOIN contents c ON c.id = COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id)
WHERE ss.user_id = @user_id
 AND (@status::text = '' OR ss.status = @status)
 AND (
   (@guide_id::uuid IS NULL AND @scholarship_id::uuid IS NULL)
   OR (@guide_id::uuid IS NOT NULL AND ss.guide_id = @guide_id)
   OR (@scholarship_id::uuid IS NOT NULL AND COALESCE(s.id, legacy_s.id) = @scholarship_id)
 )
ORDER BY ss.created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountSavedScholarships :one
-- Projection resolution mirrors ListSavedScholarships: a target id matches
-- either the canonical scholarships.id or the legacy guide-only link so the
-- count can never diverge from the list it paginates.
SELECT COUNT(*) AS count
FROM saved_scholarships ss
LEFT JOIN scholarships s ON s.id = ss.scholarship_id
LEFT JOIN scholarships legacy_s ON ss.scholarship_id IS NULL AND legacy_s.guide_id = ss.guide_id
WHERE ss.user_id = @user_id
 AND (@status::text = '' OR ss.status = @status)
 AND (
   (@guide_id::uuid IS NULL AND @scholarship_id::uuid IS NULL)
   OR (@guide_id::uuid IS NOT NULL AND ss.guide_id = @guide_id)
   OR (@scholarship_id::uuid IS NOT NULL AND COALESCE(s.id, legacy_s.id) = @scholarship_id)
 );

-- =====================================================================
-- Admin: save counts + status distribution.
-- =====================================================================

-- name: AdminScholarshipStatusDistribution :many
SELECT
 status,
 COUNT(*) AS count
FROM saved_scholarships

GROUP BY status
ORDER BY count DESC;

-- name: AdminScholarshipTopSaved :many
SELECT
 COALESCE(s.id, legacy_s.id) AS scholarship_id,
 COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id) AS guide_id,
 COALESCE(c.title, s.title, legacy_s.title, 'Untitled scholarship') AS guide_title,
 COUNT(*) AS save_count
FROM saved_scholarships ss
LEFT JOIN scholarships s ON s.id = ss.scholarship_id
LEFT JOIN scholarships legacy_s ON ss.scholarship_id IS NULL AND legacy_s.guide_id = ss.guide_id
LEFT JOIN contents c ON c.id = COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id)
GROUP BY 1, 2, 3
ORDER BY save_count DESC
LIMIT @page_limit OFFSET @page_offset;

-- =====================================================================
-- Admin: upcoming deadline report. Deadlines come from the canonical
-- structured scholarships projection, with the legacy application_deadline
-- custom field retained only for pre-migration guide-only rows. Projection-only
-- saves are included; title falls back to the projection title when no
-- editorial contents row exists yet.
-- =====================================================================

-- name: AdminScholarshipUpcomingDeadlines :many
SELECT
 ss.id,
 ss.user_id,
 COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id) AS guide_id,
 ss.scholarship_id,
 ss.status,
 ss.remind_before_days,
 ss.last_reminded_at,
 COALESCE(c.title, s.title, legacy_s.title, 'Untitled scholarship') AS guide_title,
 u.username AS username,
 COALESCE(s.deadline::text, legacy_s.deadline::text, legacy_deadline.deadline_date::text)::text AS deadline_value
FROM saved_scholarships ss
JOIN users u ON u.id = ss.user_id
LEFT JOIN scholarships s ON s.id = ss.scholarship_id
LEFT JOIN scholarships legacy_s ON ss.scholarship_id IS NULL AND legacy_s.guide_id = ss.guide_id
LEFT JOIN contents c ON c.id = COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id)
LEFT JOIN LATERAL (
 SELECT COALESCE(cfv.value_date::date,
   CASE WHEN cfv.value_text ~ '^\d{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])' THEN cfv.value_text::date END
 ) AS deadline_date
 FROM custom_field_values cfv
 JOIN custom_fields cf ON cf.id = cfv.field_id
 WHERE cfv.entity_type = 'content'
  AND cfv.entity_id = COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id)
  AND cf.key = 'application_deadline'
  AND (
   cfv.value_date IS NOT NULL
   OR cfv.value_text ~ '^\d{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])'
  )
 ORDER BY (cfv.value_date IS NULL), cfv.updated_at DESC
 LIMIT 1
) legacy_deadline ON true
WHERE COALESCE(s.deadline, legacy_s.deadline, legacy_deadline.deadline_date) IS NOT NULL
ORDER BY COALESCE(s.deadline, legacy_s.deadline, legacy_deadline.deadline_date) ASC
LIMIT @page_limit OFFSET @page_offset;

-- =====================================================================
-- Deadline check task: find saved scholarships needing reminders.
-- Returns records where the deadline is within remind_before_days and
-- no reminder has been sent yet (or was sent more than 1 day ago).
--
-- The deadline is read from the canonical structured `scholarships` target,
-- with the legacy guide join retained only for pre-migration guide-only rows.
-- =====================================================================

-- name: FindScholarshipsNeedingReminders :many
SELECT
 ss.id,
 ss.user_id,
 CASE WHEN c.id IS NOT NULL THEN COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id) ELSE NULL::uuid END AS guide_id,
 ss.scholarship_id,
 ss.remind_before_days,
 ss.last_reminded_at,
 COALESCE(s.deadline::text, legacy_s.deadline::text, legacy_deadline.deadline_date::text)::text AS deadline_value,
 COALESCE(c.title, s.title, legacy_s.title, 'Scholarship') AS guide_title,
 COALESCE(c.slug, '') AS guide_slug,
 COALESCE(s.slug, legacy_s.slug, '') AS projection_slug
FROM saved_scholarships ss
LEFT JOIN scholarships s ON s.id = ss.scholarship_id
LEFT JOIN scholarships legacy_s ON ss.scholarship_id IS NULL AND legacy_s.guide_id = ss.guide_id
LEFT JOIN contents c ON c.id = COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id)
 AND c.status = 'published'
 AND c.deleted_at IS NULL
 AND c.guide_category = 'scholarship'
LEFT JOIN LATERAL (
 SELECT COALESCE(cfv.value_date::date,
   CASE WHEN cfv.value_text ~ '^\d{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])' THEN cfv.value_text::date END
 ) AS deadline_date
 FROM custom_field_values cfv
 JOIN custom_fields cf ON cf.id = cfv.field_id
 WHERE cfv.entity_type = 'content'
  AND cfv.entity_id = COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id)
  AND cf.key = 'application_deadline'
  AND (
   cfv.value_date IS NOT NULL
   OR cfv.value_text ~ '^\d{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])'
  )
 ORDER BY (cfv.value_date IS NULL), cfv.updated_at DESC
 LIMIT 1
) legacy_deadline ON true
WHERE COALESCE(s.deadline, legacy_s.deadline, legacy_deadline.deadline_date) IS NOT NULL
 AND COALESCE(s.deadline, legacy_s.deadline, legacy_deadline.deadline_date) >= CURRENT_DATE
 AND COALESCE(s.deadline, legacy_s.deadline, legacy_deadline.deadline_date) <= CURRENT_DATE + ss.remind_before_days
 AND (ss.last_reminded_at IS NULL OR ss.last_reminded_at < now() - interval '1 day')
LIMIT @batch_limit;

-- =====================================================================
-- Mark a reminder as sent (update last_reminded_at).
-- =====================================================================

-- name: MarkScholarshipReminderSent :exec
UPDATE saved_scholarships
SET last_reminded_at = now(),
 updated_at = now()
WHERE id = @id;

-- =====================================================================
-- Admin: reminder delivery history.
-- =====================================================================

-- name: AdminScholarshipReminderLog :many
SELECT
 ss.id,
 ss.user_id,
 COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id) AS guide_id,
 ss.scholarship_id,
 ss.last_reminded_at,
 ss.status,
 COALESCE(c.title, s.title, legacy_s.title, 'Untitled scholarship') AS guide_title,
 u.username AS username
FROM saved_scholarships ss
JOIN users u ON u.id = ss.user_id
LEFT JOIN scholarships s ON s.id = ss.scholarship_id
LEFT JOIN scholarships legacy_s ON ss.scholarship_id IS NULL AND legacy_s.guide_id = ss.guide_id
LEFT JOIN contents c ON c.id = COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id)
WHERE ss.last_reminded_at IS NOT NULL
ORDER BY ss.last_reminded_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- =====================================================================
-- Search indexing support (§13 / §73): single-row fetch for the Meilisearch
-- indexer and the id sweep backing ReindexAll.
-- =====================================================================

-- name: GetScholarshipIndexRow :one
SELECT id, title, slug, university, description, country, degree_level,
 eligible_countries, created_at
FROM scholarships
WHERE id = @id;

-- name: ListScholarshipIDs :many
SELECT id FROM scholarships
ORDER BY created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- =====================================================================
-- Guide-stub backfill (spec §73 stub invariant): rows missing their
-- editorial wrapper, and the link update once the stub exists.
-- =====================================================================

-- name: ListScholarshipsWithoutGuide :many
SELECT id, title, slug, description, country, country_space_id, university,
 degree_level, eligible_countries, funding, deadline, application_url,
 source_url, intel_record_id, created_at
FROM scholarships
WHERE guide_id IS NULL
ORDER BY created_at ASC
LIMIT @batch_limit;

-- name: SetScholarshipGuideID :exec
UPDATE scholarships
SET guide_id = @guide_id, updated_at = now()
WHERE id = @id AND guide_id IS NULL;

-- name: GetScholarshipDetail :one
SELECT s.id, s.intel_record_id,
       CASE WHEN c.id IS NOT NULL THEN s.guide_id ELSE NULL::uuid END AS guide_id,
       s.title, s.slug, c.slug AS guide_slug, c.meta_description,
       s.country, s.country_space_id, s.degree_level, s.fields_of_study, s.deadline, s.application_url,
       s.university, s.eligible_countries, s.funding, s.description,
       (
           SELECT CAST(COALESCE(jsonb_object_agg(cf.key, cfv.value_text), '{}'::jsonb) || COALESCE(c.field_values, '{}'::jsonb) AS jsonb)
           FROM custom_field_values cfv
           JOIN custom_fields cf ON cf.id = cfv.field_id
           WHERE cfv.entity_id = c.id AND cfv.entity_type = 'content'
             AND cf.key IN ('eligibility_criteria','how_to_apply','contact_email','award_amount_usd','is_renewable','provider_institution','countries_eligible','level_of_study','application_deadline','application_link','description')
       ) AS field_values
FROM scholarships s
LEFT JOIN contents c ON c.id = s.guide_id
 AND c.status = 'published'
 AND c.deleted_at IS NULL
 AND c.guide_category = 'scholarship'
WHERE s.id = @id OR s.guide_id = @id OR (@slug::text <> '' AND s.slug = @slug)
ORDER BY (s.id = @id) DESC
LIMIT 1;

-- name: ListScholarshipLevelFieldOptions :one
SELECT cf.options
FROM custom_fields cf
JOIN custom_field_groups g ON g.id = cf.group_id
WHERE g.slug = 'guide_scholarship_fields' AND cf.key = 'level_of_study';

-- name: ListScholarshipDegreeLevels :many
SELECT DISTINCT s.degree_level
FROM scholarships s
JOIN contents c ON c.id = s.guide_id
WHERE c.status = 'published' AND c.deleted_at IS NULL
  AND c.guide_category = 'scholarship'
  AND s.degree_level IS NOT NULL AND s.degree_level <> ''
ORDER BY s.degree_level;

-- name: BatchScholarshipDetails :many
SELECT s.id, s.intel_record_id, s.guide_id, s.title, s.slug, c.slug AS guide_slug, c.meta_description,
       s.country, s.country_space_id, s.degree_level, s.fields_of_study, s.deadline, s.application_url,
       s.university, s.eligible_countries, s.funding, s.description,
       (
           SELECT CAST(COALESCE(jsonb_object_agg(cf.key, cfv.value_text), '{}'::jsonb) || COALESCE(c.field_values, '{}'::jsonb) AS jsonb)
           FROM custom_field_values cfv
           JOIN custom_fields cf ON cf.id = cfv.field_id
           WHERE cfv.entity_id = c.id AND cfv.entity_type = 'content'
             AND cf.key IN ('eligibility_criteria','how_to_apply','contact_email','award_amount_usd','is_renewable','provider_institution','countries_eligible','level_of_study','application_deadline','application_link','description')
       ) AS field_values
FROM scholarships s
JOIN contents c ON c.id = s.guide_id
WHERE s.guide_id = ANY(@guide_ids::uuid[])
  AND c.status = 'published' AND c.deleted_at IS NULL
  AND c.guide_category = 'scholarship';

-- name: FindScholarships :many
-- The finder's dynamic WHERE flattens into NULL-armed filters; the sort
-- arrives pre-resolved Go-side as exactly one token, and each CASE column
-- is all-NULL (ordering-neutral) unless its sort is active.
SELECT s.id, s.intel_record_id,
       CASE WHEN c.id IS NOT NULL THEN s.guide_id ELSE NULL::uuid END AS guide_id,
       s.title, s.slug, c.slug AS guide_slug, c.meta_description,
       s.country, s.country_space_id, s.degree_level, s.fields_of_study, s.deadline, s.application_url,
       s.university, s.eligible_countries, s.funding, s.description,
       (
           SELECT CAST(COALESCE(jsonb_object_agg(cf.key, cfv.value_text), '{}'::jsonb) || COALESCE(c.field_values, '{}'::jsonb) AS jsonb)
           FROM custom_field_values cfv
           JOIN custom_fields cf ON cf.id = cfv.field_id
           WHERE cfv.entity_id = c.id AND cfv.entity_type = 'content'
             AND cf.key IN ('eligibility_criteria','how_to_apply','contact_email','award_amount_usd','is_renewable','provider_institution','countries_eligible','level_of_study','application_deadline','application_link','description')
       ) AS field_values,
       COUNT(*) OVER() AS total_count
FROM scholarships s
LEFT JOIN contents c ON c.id = s.guide_id
 AND c.status = 'published'
 AND c.deleted_at IS NULL
 AND c.guide_category = 'scholarship'
WHERE (sqlc.narg('country')::text IS NULL OR s.country ILIKE '%' || sqlc.narg('country') || '%')
  AND (sqlc.narg('eligible_country')::text IS NULL OR sqlc.narg('eligible_country') = ANY(s.eligible_countries))
  AND (sqlc.narg('funding_type')::text IS NULL OR s.funding->>'type' ILIKE '%' || sqlc.narg('funding_type') || '%'
       OR s.funding->>'funding_type' ILIKE '%' || sqlc.narg('funding_type') || '%'
       OR s.funding->>'coverage' ILIKE '%' || sqlc.narg('funding_type') || '%')
  AND (sqlc.narg('level')::text IS NULL OR s.degree_level ILIKE '%' || sqlc.narg('level') || '%')
  AND (@deadline_from::date IS NULL OR s.deadline >= @deadline_from::date)
  AND (@expiry_floor::date IS NULL OR s.deadline IS NULL OR s.deadline >= @expiry_floor::date)
  AND (@deadline_to::date IS NULL OR s.deadline <= @deadline_to::date)
  AND (@match_ids::uuid[] IS NULL OR s.id = ANY(@match_ids::uuid[]))
  AND (sqlc.narg('q')::text IS NULL OR @match_ids::uuid[] IS NOT NULL
       OR s.title ILIKE '%' || sqlc.narg('q') || '%' OR s.university ILIKE '%' || sqlc.narg('q') || '%' OR s.description ILIKE '%' || sqlc.narg('q') || '%')
  AND (@min_amount::numeric IS NULL OR
       (COALESCE(s.funding->>'award_amount_usd', c.field_values->>'award_amount_usd', '') ~ '^[0-9]+(\.[0-9]+)?$'
        AND (COALESCE(s.funding->>'award_amount_usd', c.field_values->>'award_amount_usd', ''))::numeric >= @min_amount::numeric))
  AND (@max_amount::numeric IS NULL OR
       (COALESCE(s.funding->>'award_amount_usd', c.field_values->>'award_amount_usd', '') ~ '^[0-9]+(\.[0-9]+)?$'
        AND (COALESCE(s.funding->>'award_amount_usd', c.field_values->>'award_amount_usd', ''))::numeric <= @max_amount::numeric))
  AND (sqlc.narg('renewable')::text IS NULL
       OR LOWER(COALESCE(s.renewable::text, s.funding->>'is_renewable', c.field_values->>'is_renewable', '')) = sqlc.narg('renewable')
       OR COALESCE(s.renewable::text, s.funding->>'is_renewable', c.field_values->>'is_renewable', '') =
          CASE WHEN sqlc.narg('renewable')::text = 'true' THEN '1' WHEN sqlc.narg('renewable')::text = 'false' THEN '0' ELSE '' END)
ORDER BY
  (CASE WHEN CAST(@sort AS text) = 'relevance' THEN array_position(@match_ids::uuid[], s.id) END) ASC,
  (CASE WHEN CAST(@sort AS text) = 'deadline_asc' THEN extract(epoch FROM s.deadline) END) ASC NULLS LAST,
  (CASE WHEN CAST(@sort AS text) = 'amount_desc' AND COALESCE(s.funding->>'award_amount_usd', c.field_values->>'award_amount_usd', '') ~ '^[0-9]+(\.[0-9]+)?$'
        THEN (COALESCE(s.funding->>'award_amount_usd', c.field_values->>'award_amount_usd', ''))::numeric END) DESC NULLS LAST,
  (CASE WHEN CAST(@sort AS text) = 'created_desc' THEN extract(epoch FROM s.created_at) END) DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountUpcomingScholarshipDeadlines :one
SELECT COUNT(*)
FROM saved_scholarships ss
LEFT JOIN scholarships s ON s.id = ss.scholarship_id
LEFT JOIN scholarships legacy_s ON ss.scholarship_id IS NULL AND legacy_s.guide_id = ss.guide_id
WHERE COALESCE(s.deadline, legacy_s.deadline) IS NOT NULL
   OR EXISTS (
     SELECT 1
     FROM custom_field_values cfv
     JOIN custom_fields cf ON cf.id = cfv.field_id
     WHERE cfv.entity_type = 'content'
       AND cfv.entity_id = COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id)
       AND cf.key = 'application_deadline'
       AND (
         cfv.value_date IS NOT NULL
         OR cfv.value_text ~ '^\d{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])'
       )
   );

-- name: CountScholarshipReminderLog :one
SELECT COUNT(*)
FROM saved_scholarships
WHERE last_reminded_at IS NOT NULL;

-- name: UpdateScholarshipFields :one
-- The platform-scoped partial update concatenated SET clauses per present
-- field. Presence now encodes as nullable parameters with COALESCE disarms —
-- a NULL parameter leaves the column untouched, exactly like the omitted
-- assignment. Non-empty-string fields arrive NULL when empty, jsonb fields
-- pre-normalised, minimum_gpa as numeric — the same values the concatenated
-- parameters carried. updated_at/last_verified_at stamp unconditionally
-- precisely as the always-appended fragments did.
UPDATE scholarships
SET source_url = COALESCE(sqlc.narg('source_url')::text, source_url),
    source_type = COALESCE(sqlc.narg('source_type')::text, source_type),
    trust_level = COALESCE(sqlc.narg('trust_level')::int2, trust_level),
    title = COALESCE(sqlc.narg('title')::text, title),
    description = COALESCE(sqlc.narg('description')::text, description),
    country = COALESCE(sqlc.narg('country')::text, country),
    country_space_id = COALESCE(sqlc.narg('country_space_id')::uuid, country_space_id),
    university = COALESCE(sqlc.narg('university')::text, university),
    degree_level = COALESCE(sqlc.narg('degree_level')::text, degree_level),
    fields_of_study = COALESCE(sqlc.narg('fields_of_study')::text[], fields_of_study),
    eligible_countries = COALESCE(sqlc.narg('eligible_countries')::text[], eligible_countries),
    funding = COALESCE(sqlc.narg('funding')::jsonb, funding),
    deadline = COALESCE(sqlc.narg('deadline')::date, deadline),
    application_url = COALESCE(sqlc.narg('application_url')::text, application_url),
    required_documents = COALESCE(sqlc.narg('required_documents')::text[], required_documents),
    minimum_gpa = COALESCE(sqlc.narg('minimum_gpa')::numeric, minimum_gpa),
    language_requirements = COALESCE(sqlc.narg('language_requirements')::jsonb, language_requirements),
    confidence_overall = COALESCE(sqlc.narg('confidence_overall')::float4, confidence_overall),
    verification_status = COALESCE(sqlc.narg('verification_status')::text, verification_status),
    freshness_score = COALESCE(sqlc.narg('freshness_score')::int4, freshness_score),
    override_source = COALESCE(sqlc.narg('override_source')::text, override_source),
    editorial_overrides = COALESCE(sqlc.narg('editorial_overrides')::jsonb, editorial_overrides),
    intel_record_id = COALESCE(sqlc.narg('intel_record_id')::uuid, intel_record_id),
    guide_id = COALESCE(sqlc.narg('guide_id')::uuid, guide_id),
    updated_at = now(),
    last_verified_at = now()
WHERE id = @id
RETURNING id, intel_record_id, guide_id, source_url, source_type, trust_level, title, description, country, country_space_id, university, degree_level, fields_of_study, eligible_countries, funding, deadline, application_url, required_documents, minimum_gpa, language_requirements, confidence_overall, verification_status, freshness_score, override_source, editorial_overrides, last_verified_at, created_at, updated_at;
