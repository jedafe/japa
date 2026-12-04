-- name: UpsertInstructorApplication :one
-- A user may re-submit while pending/rejected; approved/suspended are frozen
-- from the self-service path (admin manages those states).
INSERT INTO academy_instructor_profiles (user_id, display_name, headline, bio, social_links, tier, status, application_note) VALUES (@user_id, @display_name, sqlc.narg(headline), sqlc.narg(bio), sqlc.narg(social_links), 'standard', 'pending', sqlc.narg(application_note))

ON CONFLICT (user_id) DO UPDATE
SET display_name = EXCLUDED.display_name,
 headline = COALESCE(EXCLUDED.headline, academy_instructor_profiles.headline),
 bio = COALESCE(EXCLUDED.bio, academy_instructor_profiles.bio),
 social_links = COALESCE(EXCLUDED.social_links, academy_instructor_profiles.social_links),
 application_note = COALESCE(EXCLUDED.application_note, academy_instructor_profiles.application_note),
 status = CASE WHEN academy_instructor_profiles.status IN ('pending','rejected')
 THEN 'pending' ELSE academy_instructor_profiles.status END,
 updated_at = now()
RETURNING *;

-- name: GetInstructorProfileByUser :one
SELECT * FROM academy_instructor_profiles
WHERE user_id = @user_id;

-- name: GetInstructorProfileByID :one
SELECT * FROM academy_instructor_profiles
WHERE id = @id;

-- name: ListInstructorProfilesByStatus :many
-- Optional @space_id (ADR-063 admin per-university view): when set, restricts
-- to instructors who have at least one track targeted at that space.
SELECT * FROM academy_instructor_profiles ip
WHERE (@status::text = '' OR ip.status = @status)
 AND (@space_id::uuid IS NULL OR EXISTS (
 SELECT 1 FROM academy_tracks lt
 WHERE lt.instructor_id = ip.id
 AND lt.geo_space_id = @space_id))
ORDER BY ip.created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountInstructorProfilesByStatus :one
SELECT COUNT(*) FROM academy_instructor_profiles ip
WHERE (@status::text = '' OR ip.status = @status)
 AND (@space_id::uuid IS NULL OR EXISTS (
 SELECT 1 FROM academy_tracks lt
 WHERE lt.instructor_id = ip.id
 AND lt.geo_space_id = @space_id));

-- name: UpdateInstructorProfileSelf :one
-- Creator-editable fields only. tier/status/commission override are admin-only.
UPDATE academy_instructor_profiles
SET display_name = COALESCE(@display_name, display_name),
 headline = COALESCE(sqlc.narg(headline), headline),
 bio = COALESCE(sqlc.narg(bio), bio),
 social_links = COALESCE(sqlc.narg(social_links), social_links),
 payout_method = COALESCE(sqlc.narg(payout_method), payout_method),
 updated_at = now()
WHERE user_id = @user_id
 AND status IN ('pending','approved')
RETURNING *;

-- name: ApproveInstructorApplication :one
UPDATE academy_instructor_profiles
SET status = 'approved',
 reviewed_by = sqlc.narg(reviewed_by),
 reviewed_at = now(),
 tier = COALESCE(sqlc.narg(tier), tier),
 commission_pct_override = sqlc.narg(commission_pct_override),
 updated_at = now()
WHERE id = @id AND status = 'pending'
RETURNING *;

-- name: RejectInstructorApplication :one
UPDATE academy_instructor_profiles
SET status = 'rejected',
 reviewed_by = sqlc.narg(reviewed_by),
 reviewed_at = now(),
 updated_at = now()
WHERE id = @id AND status = 'pending'
RETURNING *;

-- name: SuspendInstructor :one
UPDATE academy_instructor_profiles
SET status = 'suspended',
 reviewed_by = sqlc.narg(reviewed_by),
 reviewed_at = now(),
 updated_at = now()
WHERE id = @id AND status = 'approved'
RETURNING *;

-- name: ReinstateInstructor :one
-- Reverse of suspend: an admin restores a suspended instructor to approved.
UPDATE academy_instructor_profiles
SET status = 'approved',
 reviewed_by = sqlc.narg(reviewed_by),
 reviewed_at = now(),
 updated_at = now()
WHERE id = @id AND status = 'suspended'
RETURNING *;

-- name: DeleteInstructorProfile :one
-- Admin hard-delete of an instructor's profile/application. Blocked while
-- status='approved' — reject or suspend first so an active creator's
-- identity cannot disappear out from under their live marketplace courses.
-- revenue_splits/academy_instructor_payouts.instructor_id are ON DELETE SET NULL
-- (migration 000181) so financial audit records survive the delete.
DELETE FROM academy_instructor_profiles
WHERE id = @id AND status != 'approved'
RETURNING id, user_id;

-- name: GetPublicInstructorProfile :one
-- Public marketplace view: only approved instructors, no payout_method/KYC.
SELECT id, user_id, display_name, headline, bio, social_links,
 tier, status, created_at, updated_at
FROM academy_instructor_profiles
WHERE id = @id AND status = 'approved';

-- =====================================================================
-- Marketplace tracks (academy_tracks extensions)
-- =====================================================================

-- name: ListAcademyCatalog :many
-- Marketplace catalog with optional search (q), difficulty (level),
-- category, language, is_free, sort (popular|newest|rating), and space_id
-- filters. q does a case-insensitive ILIKE on title; level maps to the
-- difficulty column (the frontend uses "level" per ADR-060 TrackSummary
-- contract). space_id filters to tracks whose geo_space_id matches the
-- given space (used by the University page Courses tab, ADR-063).
SELECT lt.id, lt.title, lt.slug, lt.description,
 lt.difficulty, lt.cover_media_id, lt.instructor_id, lt.price_kobo,
 lt.currency, lt.category, lt.language, lt.geo_space_id, lt.total_enrolled, lt.subscription_eligible,
 lt.created_at, lt.updated_at,
 m.storage_bucket AS thumbnail_storage_bucket, m.storage_path AS thumbnail_storage_path,
 ip.display_name AS instructor_name,
 COALESCE(ra.average_rating, 0) AS avg_rating,
 COALESCE(ra.review_count, 0) AS review_count
FROM academy_tracks lt
LEFT JOIN media m ON m.id = lt.cover_media_id
LEFT JOIN academy_instructor_profiles ip ON ip.id = lt.instructor_id
LEFT JOIN review_aggregates ra ON ra.entity_type = 'academy_track'
 AND ra.entity_id = lt.id
WHERE lt.is_published_to_academy = true
 AND (@category::text = '' OR lt.category = @category)
 AND (@language::text = '' OR lt.language = @language)
 AND (@is_free::bool = false OR lt.price_kobo IS NULL OR lt.price_kobo = 0)
 AND (@level::text = '' OR lt.difficulty = @level)
 AND (@q::text = '' OR lt.title ILIKE '%' || @q || '%')
 AND (@space_id::uuid IS NULL OR lt.geo_space_id = @space_id)
ORDER BY
 lt.academy_featured DESC,
 CASE WHEN @sort::text = 'newest' THEN lt.created_at END DESC,
 CASE WHEN @sort::text = 'rating' THEN COALESCE(ra.average_rating, 0) END DESC,
 lt.total_enrolled DESC, lt.created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountAcademyCatalog :one
SELECT COUNT(*) FROM academy_tracks lt
LEFT JOIN review_aggregates ra ON ra.entity_type = 'academy_track'
 AND ra.entity_id = lt.id
WHERE lt.is_published_to_academy = true
 AND (@category::text = '' OR lt.category = @category)
 AND (@language::text = '' OR lt.language = @language)
 AND (@is_free::bool = false OR lt.price_kobo IS NULL OR lt.price_kobo = 0)
 AND (@level::text = '' OR lt.difficulty = @level)
 AND (@q::text = '' OR lt.title ILIKE '%' || @q || '%')
 AND (@space_id::uuid IS NULL OR lt.geo_space_id = @space_id);

-- name: ListAcademyCatalogLanguages :many
-- Distinct languages present in the live marketplace catalog — the language
-- filter dropdown is driven by this so options reflect real data (Rule 16).
SELECT DISTINCT lt.language
FROM academy_tracks lt
WHERE lt.is_published_to_academy = true
ORDER BY lt.language;

-- name: GetInstructorTrackBySlug :one
SELECT lt.id, lt.title, lt.slug, lt.description,
 lt.difficulty, lt.cover_media_id, lt.instructor_id, lt.price_kobo,
 lt.currency, lt.category, lt.language, lt.geo_space_id, lt.total_enrolled, lt.subscription_eligible,
 lt.is_published, lt.is_published_to_academy,
 lt.created_at, lt.updated_at,
 ip.display_name AS instructor_name,
 ip.headline AS instructor_headline,
 ip.tier AS instructor_tier,
 COALESCE(ra.average_rating, 0) AS avg_rating,
 COALESCE(ra.review_count, 0) AS review_count
FROM academy_tracks lt
LEFT JOIN academy_instructor_profiles ip ON ip.id = lt.instructor_id
LEFT JOIN review_aggregates ra ON ra.entity_type = 'academy_track'
 AND ra.entity_id = lt.id
WHERE LOWER(lt.slug) = LOWER(@slug)
 AND lt.is_published_to_academy = true;

-- name: CreateInstructorTrack :one
INSERT INTO academy_tracks (title, slug, description, difficulty, cover_media_id, is_published, sort_order, instructor_id, price_kobo, currency, is_published_to_academy, category, language, geo_space_id, subscription_eligible) VALUES (@title, @slug, sqlc.narg(description), @difficulty, sqlc.narg(cover_media_id), false, 0, sqlc.narg(instructor_id), sqlc.narg(price_kobo), COALESCE(sqlc.narg(currency), 'NGN'), false, sqlc.narg(category), COALESCE(sqlc.narg(language), 'en'), sqlc.narg(geo_space_id), COALESCE(sqlc.narg(subscription_eligible), false))

RETURNING id, title, slug, description, difficulty, cover_media_id,
 is_published, sort_order, instructor_id, price_kobo, currency,
 is_published_to_academy, category, language, geo_space_id, total_enrolled,
 subscription_eligible,
 academy_submission_status, academy_submitted_at,
 academy_reviewed_at, academy_rejection_reason,
 created_at, updated_at;

-- name: UpdateInstructorTrack :one
-- Creator-editable fields. is_published_to_academy is controlled by the
-- submit/approve flow, not by this query.
UPDATE academy_tracks
SET title = COALESCE(sqlc.narg(title), title),
 description = COALESCE(sqlc.narg(description), description),
 difficulty = COALESCE(sqlc.narg(difficulty), difficulty),
 cover_media_id = COALESCE(sqlc.narg(cover_media_id), cover_media_id),
 price_kobo = COALESCE(sqlc.narg(price_kobo), price_kobo),
 currency = COALESCE(sqlc.narg(currency), currency),
 category = COALESCE(sqlc.narg(category), category),
 language = COALESCE(sqlc.narg(language), language),
 geo_space_id = COALESCE(sqlc.narg(geo_space_id), geo_space_id),
 subscription_eligible = COALESCE(sqlc.narg(subscription_eligible), subscription_eligible),
 updated_at = now()
WHERE id = @id AND instructor_id = @instructor_id
RETURNING id, title, slug, description, difficulty, cover_media_id,
 is_published, sort_order, instructor_id, price_kobo, currency,
 is_published_to_academy, category, language, geo_space_id, total_enrolled,
 subscription_eligible,
 academy_submission_status, academy_submitted_at,
 academy_reviewed_at, academy_rejection_reason,
 created_at, updated_at;

-- name: GetTrackSubmissionReadiness :one
-- Curriculum completeness check used before submit-for-review and before
-- admin approval. Counts modules, published lessons, and published quiz
-- lessons that have no questions — any of these being incomplete should
-- block the track from reaching the marketplace.
SELECT
  (SELECT count(*) FROM academy_modules m
    WHERE m.track_id = @track_id) AS module_count,
  (SELECT count(*) FROM academy_lessons l
    JOIN academy_modules m ON m.id = l.module_id
    WHERE m.track_id = @track_id AND l.is_published = true) AS published_lesson_count,
  (SELECT count(*) FROM academy_lessons l
    JOIN academy_modules m ON m.id = l.module_id
    WHERE m.track_id = @track_id AND l.is_published = true
      AND l.lesson_type = 'quiz'
      AND NOT EXISTS (SELECT 1 FROM academy_quizzes q WHERE q.lesson_id = l.id)
  ) AS quizless_quiz_count;

-- name: SubmitAcademyTrack :one
-- Creator submits a track for marketplace approval. Sets submission_status
-- to 'pending' and stamps submitted_at. A re-submit after a reject resets
-- the rejection_reason. is_published_to_academy stays false until
-- ApproveAcademyTrack sets it.
UPDATE academy_tracks
SET is_published_to_academy = false,
 academy_submission_status = 'pending',
 academy_submitted_at = now(),
 academy_rejection_reason = NULL,
 updated_at = now()
WHERE id = @id AND instructor_id = @instructor_id
 AND is_published_to_academy = false
 AND academy_submission_status IN ('draft','rejected')
RETURNING id, title, slug, description, difficulty, cover_media_id,
 is_published, sort_order, instructor_id, price_kobo, currency,
 is_published_to_academy, category, language, total_enrolled,
 academy_submission_status, academy_submitted_at,
 academy_reviewed_at, academy_rejection_reason,
 created_at, updated_at;

-- name: ListAcademyTracksByInstructor :many
SELECT lt.id, lt.title, lt.slug, lt.description, lt.difficulty,
 lt.cover_media_id, lt.is_published, lt.sort_order, lt.instructor_id,
 lt.price_kobo, lt.currency, lt.is_published_to_academy, lt.category,
 lt.language, lt.geo_space_id, lt.total_enrolled,
 lt.subscription_eligible,
 lt.academy_submission_status, lt.academy_submitted_at,
 lt.academy_reviewed_at, lt.academy_rejection_reason,
 lt.created_at, lt.updated_at,
 COALESCE(rs.total_revenue_kobo, 0)::bigint AS total_revenue_kobo,
 m.storage_bucket AS thumbnail_storage_bucket, m.storage_path AS thumbnail_storage_path
FROM academy_tracks lt
LEFT JOIN (
 SELECT track_id, SUM(creator_kobo)::bigint AS total_revenue_kobo
 FROM revenue_splits rs

 GROUP BY track_id
) rs ON rs.track_id = lt.id
LEFT JOIN media m ON m.id = lt.cover_media_id
WHERE lt.instructor_id = @instructor_id
ORDER BY lt.created_at DESC;

-- name: ListPendingAcademyTracks :many
-- Tracks submitted for approval: a submitted track is one with an
-- instructor_id set, is_published_to_academy=false, and is_published=true
-- (the creator has published the underlying track content; the marketplace
-- gate is the only thing pending).
SELECT lt.id, lt.title, lt.slug, lt.description,
 lt.difficulty, lt.cover_media_id, lt.instructor_id, lt.price_kobo,
 lt.currency, lt.category, lt.language, lt.geo_space_id, lt.total_enrolled, lt.subscription_eligible,
 lt.is_published, lt.is_published_to_academy,
 lt.academy_submission_status, lt.academy_submitted_at,
 lt.academy_reviewed_at, lt.academy_rejection_reason,
 lt.created_at, lt.updated_at,
 ip.display_name AS instructor_name
FROM academy_tracks lt
JOIN academy_instructor_profiles ip ON ip.id = lt.instructor_id
WHERE lt.instructor_id IS NOT NULL
 AND lt.is_published_to_academy = false
 AND lt.is_published = true
 AND ip.status = 'approved'
 AND (@space_id::uuid IS NULL OR lt.geo_space_id = @space_id)
ORDER BY lt.updated_at ASC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountPendingAcademyTracks :one
-- Count of tracks awaiting marketplace approval (mirrors
-- ListPendingAcademyTracks WHERE clause). Used by the admin hub and
-- the pending-tracks list meta envelope.
SELECT COUNT(*) FROM academy_tracks lt
JOIN academy_instructor_profiles ip ON ip.id = lt.instructor_id
WHERE lt.instructor_id IS NOT NULL
 AND lt.is_published_to_academy = false
 AND lt.is_published = true
 AND ip.status = 'approved'
 AND (@space_id::uuid IS NULL OR lt.geo_space_id = @space_id);

-- name: ApproveAcademyTrack :one
-- Admin approves a submitted track to the marketplace. Sets submission_status
-- to 'approved', stamps reviewed_at, and publishes the track (Section 36:
-- "Admin approves the course → track goes live").
UPDATE academy_tracks
SET is_published_to_academy = true,
 is_published = true,
 academy_submission_status = 'approved',
 academy_reviewed_at = now(),
 academy_rejection_reason = NULL,
 updated_at = now()
WHERE id = @id
 AND instructor_id IS NOT NULL
 AND is_published_to_academy = false
 AND academy_submission_status = 'pending'
RETURNING id, title, slug, description, difficulty, cover_media_id,
 is_published, sort_order, instructor_id, price_kobo, currency,
 is_published_to_academy, category, language, geo_space_id, total_enrolled,
 academy_submission_status, academy_submitted_at,
 academy_reviewed_at, academy_rejection_reason,
 created_at, updated_at;

-- name: GetInstructorTrackByID :one
SELECT id, title, slug, description, difficulty, cover_media_id,
 is_published, sort_order, instructor_id, price_kobo, currency,
 is_published_to_academy, category, language, geo_space_id, total_enrolled,
 subscription_eligible,
 academy_submission_status, academy_submitted_at,
 academy_reviewed_at, academy_rejection_reason,
 created_at, updated_at
FROM academy_tracks
WHERE id = @id;

-- name: IncrementTrackTotalEnrolled :exec
UPDATE academy_tracks
SET total_enrolled = total_enrolled + 1,
 updated_at = now()
WHERE id = @id;

-- =====================================================================
-- Enrollments (paid + Pro-stream)
-- =====================================================================

-- name: UpsertEnrollmentWithPayment :one
-- Idempotent on (user_id, track_id): a re-process of the same payment does
-- not create a duplicate enrollment. payment_id is set only when provided.
INSERT INTO academy_enrollments (user_id, track_id, access_type, payment_id) VALUES (@user_id, @track_id, @access_type, sqlc.narg(payment_id))

ON CONFLICT (user_id, track_id) DO UPDATE
SET payment_id = COALESCE(EXCLUDED.payment_id, academy_enrollments.payment_id),
 access_type = CASE WHEN academy_enrollments.access_type = 'purchase' THEN academy_enrollments.access_type
 ELSE EXCLUDED.access_type END
RETURNING id, user_id, track_id, access_type, progress_pct,
 enrolled_at, completed_at, payment_id;

-- name: GetEnrollmentByID :one
SELECT id, user_id, track_id, access_type, progress_pct,
 enrolled_at, completed_at, payment_id
FROM academy_enrollments
WHERE id = @id;

-- name: HasEnrollmentForTrack :one
SELECT EXISTS (
 SELECT 1 FROM academy_enrollments
 WHERE user_id = @user_id AND track_id = @track_id
) AS has_enrollment;

-- =====================================================================
-- Revenue splits (immutable per-event ledger)
-- =====================================================================

-- name: InsertRevenueSplit :one
INSERT INTO revenue_splits (instructor_id, track_id, enrollment_id, payment_id, source, gross_kobo, creator_pct, platform_pct, creator_kobo, platform_kobo, currency) VALUES (@instructor_id, @track_id, sqlc.narg(enrollment_id), sqlc.narg(payment_id), @source, @gross_kobo, @creator_pct, @platform_pct, @creator_kobo, @platform_kobo, COALESCE(sqlc.narg(currency), 'NGN'))

RETURNING *;

-- name: HasRevenueSplitForPayment :one
-- Idempotency guard for academy:process_enrollment (AUDIT-BE-005).
SELECT EXISTS (
 SELECT 1 FROM revenue_splits
 WHERE payment_id = @payment_id
) AS has_split;

-- name: ListOpenRevenueSplitsByInstructor :many
SELECT * FROM revenue_splits
WHERE instructor_id = @instructor_id AND payout_id IS NULL
ORDER BY created_at ASC;

-- name: ListRevenueSplitsByInstructor :many
SELECT * FROM revenue_splits
WHERE instructor_id = @instructor_id
ORDER BY created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: SumOpenSplitsByInstructor :one
SELECT
 COALESCE(SUM(creator_kobo), 0)::bigint AS creator_kobo_total,
 COALESCE(SUM(platform_kobo), 0)::bigint AS platform_kobo_total,
 COALESCE(SUM(gross_kobo), 0)::bigint AS gross_kobo_total
FROM revenue_splits
WHERE instructor_id = @instructor_id AND payout_id IS NULL;

-- name: SumOpenSplitsByAllInstructors :many
SELECT
 instructor_id,
 COALESCE(SUM(creator_kobo), 0)::bigint AS creator_kobo_total,
 COALESCE(SUM(platform_kobo), 0)::bigint AS platform_kobo_total,
 COALESCE(SUM(gross_kobo), 0)::bigint AS gross_kobo_total
FROM revenue_splits
WHERE payout_id IS NULL
GROUP BY instructor_id;

-- name: StampRevenueSplitsWithPayout :execrows
UPDATE revenue_splits
SET payout_id = @payout_id
WHERE instructor_id = @instructor_id
 AND payout_id IS NULL
 AND created_at >= @period_start AND created_at < @period_end;

-- name: GetRevenueSplitByID :one
-- ADR-063 §9: admin audit viewer, single fetch, platform-scoped.
SELECT * FROM revenue_splits
WHERE id = @id;

-- name: ListRevenueSplits :many
-- ADR-063 §9: admin audit viewer, platform-wide paginated list with optional
-- filters. All filters are optional (empty string / NULL = no filter). The
-- date range is half-open [from, to). Ordered by created_at DESC so the most
-- recent revenue events appear first.
SELECT rs.*, ip.display_name AS instructor_name
FROM revenue_splits rs
LEFT JOIN academy_instructor_profiles ip ON ip.id = rs.instructor_id
WHERE (@instructor_id::uuid IS NULL OR rs.instructor_id = @instructor_id)
 AND (@track_id::uuid IS NULL OR rs.track_id = @track_id)
 AND (@source::text = '' OR rs.source = @source)
 AND (@payout_id::uuid IS NULL OR rs.payout_id = @payout_id)
 AND (@from_ts::timestamptz IS NULL OR rs.created_at >= @from_ts)
 AND (@to_ts::timestamptz IS NULL OR rs.created_at < @to_ts)
 AND (@space_id::uuid IS NULL OR EXISTS (
 SELECT 1 FROM academy_tracks lt
 WHERE lt.id = rs.track_id
 AND lt.geo_space_id = @space_id))
ORDER BY rs.created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountRevenueSplits :one
-- ADR-063 §9: total count for the same filter set as ListRevenueSplits, used
-- for the pagination meta envelope.
SELECT COUNT(*)::bigint AS total
FROM revenue_splits rs
WHERE (@instructor_id::uuid IS NULL OR rs.instructor_id = @instructor_id)
 AND (@track_id::uuid IS NULL OR rs.track_id = @track_id)
 AND (@source::text = '' OR rs.source = @source)
 AND (@payout_id::uuid IS NULL OR rs.payout_id = @payout_id)
 AND (@from_ts::timestamptz IS NULL OR rs.created_at >= @from_ts)
 AND (@to_ts::timestamptz IS NULL OR rs.created_at < @to_ts)
 AND (@space_id::uuid IS NULL OR EXISTS (
 SELECT 1 FROM academy_tracks lt
 WHERE lt.id = rs.track_id
 AND lt.geo_space_id = @space_id));

-- =====================================================================
-- Instructor payouts
-- =====================================================================

-- name: CreateInstructorPayout :one
INSERT INTO academy_instructor_payouts (instructor_id, period_start, period_end, gross_kobo, platform_commission_kobo, net_kobo, currency, status) VALUES (@instructor_id, @period_start, @period_end, @gross_kobo, @platform_commission_kobo, @net_kobo, COALESCE(sqlc.narg(currency), 'NGN'), 'pending')

ON CONFLICT (instructor_id, period_start, period_end) DO NOTHING
RETURNING *;

-- name: GetInstructorPayoutByID :one
SELECT * FROM academy_instructor_payouts
WHERE id = @id;

-- name: ListInstructorPayoutsByInstructor :many
SELECT * FROM academy_instructor_payouts
WHERE instructor_id = @instructor_id
ORDER BY period_start DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: ListInstructorPayoutsByStatus :many
-- Optional @space_id (ADR-063 admin per-university view): when set, restricts
-- to payouts for instructors who have a track targeted at that space.
SELECT p.*, ip.display_name AS instructor_name
FROM academy_instructor_payouts p
LEFT JOIN academy_instructor_profiles ip ON ip.id = p.instructor_id
WHERE (@status::text = '' OR p.status = @status)
 AND (@space_id::uuid IS NULL OR EXISTS (
 SELECT 1 FROM academy_tracks lt
 WHERE lt.instructor_id = p.instructor_id
 AND lt.geo_space_id = @space_id))
ORDER BY p.created_at ASC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountInstructorPayoutsByStatus :one
-- Count of payouts matching the status/space filter (mirrors
-- ListInstructorPayoutsByStatus WHERE clause). Used by the admin hub
-- and the payout-queue list meta envelope.
SELECT COUNT(*) FROM academy_instructor_payouts p
LEFT JOIN academy_instructor_profiles ip ON ip.id = p.instructor_id
WHERE (@status::text = '' OR p.status = @status)
 AND (@space_id::uuid IS NULL OR EXISTS (
 SELECT 1 FROM academy_tracks lt
 WHERE lt.instructor_id = p.instructor_id
 AND lt.geo_space_id = @space_id));

-- name: UpdatePayoutStatus :one
UPDATE academy_instructor_payouts
SET status = @status,
 payout_reference = COALESCE(sqlc.narg(payout_reference), payout_reference),
 failure_reason = COALESCE(sqlc.narg(failure_reason), failure_reason),
 processed_at = CASE WHEN @status IN ('paid','failed') THEN now() ELSE processed_at END
WHERE id = @id
RETURNING *;

-- =====================================================================
-- Creator earnings summary (self)
-- =====================================================================

-- name: GetInstructorEarningsSummary :one
SELECT
 COALESCE(SUM(creator_kobo) FILTER (WHERE payout_id IS NULL), 0)::bigint AS open_kobo,
 COALESCE(SUM(creator_kobo) FILTER (WHERE payout_id IS NOT NULL), 0)::bigint AS paid_kobo,
 COUNT(*)::bigint AS total_splits
FROM revenue_splits
WHERE instructor_id = @instructor_id;

-- name: GetInstructorDashboardSummary :one
-- Aggregate stats for the instructor dashboard (BUG-003): total enrolled
-- across all tracks, total creator revenue, and course count.
SELECT
 COALESCE(SUM(lt.total_enrolled), 0)::int AS total_enrolled,
 COALESCE(SUM(rs.creator_kobo), 0)::bigint AS total_revenue_kobo,
 COUNT(DISTINCT lt.id)::int AS courses_count
FROM academy_tracks lt
LEFT JOIN revenue_splits rs ON rs.track_id = lt.id
WHERE lt.instructor_id = @instructor_id;

-- name: GetInstructorRevenueSeries :many
-- Daily creator revenue series for the earnings LayerChart (BUG-005).
-- Grouped by date (truncated to day), ordered ascending.
SELECT
 date_trunc('day', created_at)::date AS rev_date,
 SUM(creator_kobo)::bigint AS kobo
FROM revenue_splits
WHERE instructor_id = @instructor_id
GROUP BY rev_date
ORDER BY rev_date ASC;

-- name: GetTrackRevenueSeries :many
-- Daily creator revenue series for a single track (BUG-007).
SELECT
 date_trunc('day', created_at)::date AS rev_date,
 SUM(creator_kobo)::bigint AS kobo
FROM revenue_splits
WHERE track_id = @track_id
GROUP BY rev_date
ORDER BY rev_date ASC;

-- name: GetTrackEnrollmentSeries :many
-- Daily enrollment count series for a single track (BUG-007).
SELECT
 date_trunc('day', enrolled_at)::date AS enroll_date,
 COUNT(*)::int AS count
FROM academy_enrollments
WHERE track_id = @track_id
GROUP BY enroll_date
ORDER BY enroll_date ASC;

-- name: GetTrackCompletionRate :one
-- Percentage of academy_enrollments with completed_at set (BUG-007).
SELECT
 COUNT(*)::int AS total_enrolled,
 COUNT(completed_at)::int AS completed
FROM academy_enrollments
WHERE track_id = @track_id;

-- name: HasProStreamSplitForPeriod :one
-- Idempotency guard for pro_stream revenue splits (BUG-008). A pro_stream
-- split is identified by (instructor_id, track_id, user_id, source).
-- Since pro_stream has no payment_id, we guard on the enrollment_id instead.
SELECT EXISTS (
 SELECT 1 FROM revenue_splits rs
 JOIN academy_enrollments e ON e.id = rs.enrollment_id
 WHERE rs.instructor_id = @instructor_id
 AND rs.track_id = @track_id
 AND e.user_id = @user_id
 AND rs.source = 'pro_stream'
) AS has_split;

-- =====================================================================
-- Admin: all university tracks (BUG-002)
-- =====================================================================

-- name: ListAllInstructorTracks :many
-- Admin view of all marketplace tracks (not just pending). Includes
-- instructor name and submission status.
SELECT lt.id, lt.title, lt.slug, lt.description,
 lt.difficulty, lt.cover_media_id, lt.instructor_id, lt.price_kobo,
 lt.currency, lt.category, lt.language, lt.geo_space_id, lt.total_enrolled, lt.subscription_eligible,
 lt.is_published, lt.is_published_to_academy,
 lt.academy_submission_status, lt.academy_submitted_at,
 lt.academy_reviewed_at, lt.academy_rejection_reason,
 lt.created_at, lt.updated_at,
 ip.display_name AS instructor_name
FROM academy_tracks lt
LEFT JOIN academy_instructor_profiles ip ON ip.id = lt.instructor_id
WHERE lt.instructor_id IS NOT NULL
 AND (@status::text = '' OR lt.academy_submission_status = @status)
 AND (@space_id::uuid IS NULL OR lt.geo_space_id = @space_id)
ORDER BY lt.created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountAllAcademyTracks :one
SELECT COUNT(*) FROM academy_tracks
WHERE instructor_id IS NOT NULL
 AND (@status::text = '' OR academy_submission_status = @status)
 AND (@space_id::uuid IS NULL OR geo_space_id = @space_id);

-- name: RejectAcademyTrack :one
-- Admin rejects a submitted track. Sets submission_status to 'rejected'
-- and records the rejection reason (BUG-002, BUG-004).
UPDATE academy_tracks
SET academy_submission_status = 'rejected',
 academy_reviewed_at = now(),
 academy_rejection_reason = sqlc.narg(rejection_reason),
 updated_at = now()
WHERE id = @id
 AND instructor_id IS NOT NULL
 AND is_published_to_academy = false
 AND academy_submission_status = 'pending'
RETURNING id, title, slug, description, difficulty, cover_media_id,
 is_published, sort_order, instructor_id, price_kobo, currency,
 is_published_to_academy, category, language, geo_space_id, total_enrolled,
 academy_submission_status, academy_submitted_at,
 academy_reviewed_at, academy_rejection_reason,
 created_at, updated_at;

-- name: UnpublishAcademyTrack :one
-- Admin takes a live instructor track off the marketplace: publishes flags
-- clear and the track reverts to draft. The creator must fix and re-submit
-- for review — same terminal state as ResetApprovedAcademyTrackToDraft.
UPDATE academy_tracks
SET is_published = false,
 is_published_to_academy = false,
 academy_submission_status = 'draft',
 academy_rejection_reason = NULL,
 updated_at = now()
WHERE id = @id
 AND instructor_id IS NOT NULL
 AND academy_submission_status = 'approved'
RETURNING id, title, slug, description, difficulty, cover_media_id,
 is_published, sort_order, instructor_id, price_kobo, currency,
 is_published_to_academy, category, language, geo_space_id, total_enrolled,
 academy_submission_status, academy_submitted_at,
 academy_reviewed_at, academy_rejection_reason,
 created_at, updated_at;

-- name: ResetApprovedAcademyTrackToDraft :execrows
-- Re-review policy: when a creator edits a live (approved) track, it drops
-- back to draft and leaves the marketplace until re-submitted and
-- re-approved — unreviewed content must not stay published. No-op for
-- non-approved or platform-authored tracks.
UPDATE academy_tracks
SET is_published = false,
 is_published_to_academy = false,
 academy_submission_status = 'draft',
 updated_at = now()
WHERE id = @id
 AND instructor_id IS NOT NULL
 AND academy_submission_status = 'approved';

-- name: UpdateInstructorProfileAdmin :one
-- Admin updates an instructor's tier and/or commission override (BUG-002).
-- Only applies to approved or suspended instructors.
UPDATE academy_instructor_profiles
SET tier = COALESCE(sqlc.narg(tier), tier),
 commission_pct_override = sqlc.narg(commission_pct_override),
 updated_at = now()
WHERE id = @id
 AND status IN ('approved','suspended')
RETURNING *;

-- name: SetAcademyTrackFeatured :one
-- Admin features/unfeatures a marketplace track (BUG-012: wires the
-- academy.course.feature RBAC node to a route).
UPDATE academy_tracks
SET academy_featured = @featured,
 updated_at = now()
WHERE id = @id
 AND is_published_to_academy = true
RETURNING id, title, slug, description, difficulty, cover_media_id,
 is_published, sort_order, instructor_id, price_kobo, currency,
 is_published_to_academy, category, language, geo_space_id, total_enrolled,
 academy_submission_status, academy_submitted_at,
 academy_reviewed_at, academy_rejection_reason,
 created_at, updated_at;

-- name: ListPublishedTracksByInstructor :many
-- Public instructor profile: only live marketplace tracks, filtered at the
-- DB level (BUG-017 — avoids in-memory filter).
SELECT lt.id, lt.title, lt.slug, lt.description, lt.difficulty,
 lt.cover_media_id, lt.is_published, lt.sort_order, lt.instructor_id,
 lt.price_kobo, lt.currency, lt.is_published_to_academy, lt.category,
 lt.language, lt.geo_space_id, lt.total_enrolled,
 lt.subscription_eligible,
 lt.academy_submission_status, lt.academy_submitted_at,
 lt.academy_reviewed_at, lt.academy_rejection_reason,
 lt.created_at, lt.updated_at,
 m.storage_bucket AS thumbnail_storage_bucket, m.storage_path AS thumbnail_storage_path
FROM academy_tracks lt
LEFT JOIN media m ON m.id = lt.cover_media_id
WHERE lt.instructor_id = @instructor_id
 AND lt.is_published_to_academy = true
ORDER BY lt.total_enrolled DESC, lt.created_at DESC;

-- =====================================================================
-- Geo personalization (ADR-064) — user override column
-- =====================================================================

-- name: GetUserContentCountryPreference :one
SELECT content_country_preference
FROM user_profiles
WHERE user_id = @user_id;

-- name: GetUserGeoProfileFields :one
-- ADR-064 + ADR-064a: fetch the custom-field signals the archetype resolver
-- needs (japa_status, destination_country, origin_country) in a single
-- round-trip. All live in custom_field_values (entity_type='user_profile',
-- entity_id=profile id). Returns empty strings when the user has not set a field.
SELECT
 COALESCE(MAX(CASE WHEN cf.key = 'japa_status' THEN cfv.value_text END), '')::text AS japa_status,
 COALESCE(MAX(CASE WHEN cf.key = 'destination_country' THEN cfv.value_text END), '')::text AS destination_country,
 COALESCE(MAX(CASE WHEN cf.key = 'origin_country' THEN cfv.value_text END), '')::text AS origin_country,
 COALESCE(MAX(CASE WHEN cf.key = 'visa_route' THEN cfv.value_text END), '')::text AS visa_route,
 COALESCE(MAX(CASE WHEN cf.key = 'purpose' THEN cfv.value_text END), '')::text AS purpose,
 COALESCE(MAX(CASE WHEN cf.key = 'planned_travel_date' THEN cfv.value_text END), '')::text AS planned_travel_date,
 COALESCE(MAX(up.japa_intent), '')::text AS japa_intent
FROM user_profiles up
LEFT JOIN custom_field_values cfv
 ON cfv.entity_type = 'user_profile' AND cfv.entity_id = up.id
LEFT JOIN custom_fields cf
 ON cf.id = cfv.field_id AND cf.key IN ('japa_status', 'destination_country', 'origin_country', 'visa_route', 'purpose', 'planned_travel_date')
WHERE up.user_id = @user_id;

-- name: SetUserContentCountryPreference :exec
UPDATE user_profiles
SET content_country_preference = sqlc.narg(content_country_preference),
 updated_at = now()
WHERE user_id = @user_id;

-- =====================================================================
-- University track categories (ADR-063 §9.1)
-- Ref: japaconnect-engineering/sections/36-academy-platform.md (Track categories)
-- =====================================================================

-- name: CreateAcademyTrackCategory :one
INSERT INTO academy_track_categories (slug, name, sort_order, is_active) VALUES (@slug, @name, @sort_order, @is_active)

RETURNING *;

-- name: GetAcademyTrackCategory :one
SELECT * FROM academy_track_categories
WHERE id = @id;

-- name: ListAcademyTrackCategories :many
SELECT * FROM academy_track_categories
WHERE (@active::text = '' OR is_active = (@active::text = 'true'))
 AND (@search::text = '' OR name ILIKE '%' || @search || '%' OR slug ILIKE '%' || @search || '%')
ORDER BY sort_order ASC, name ASC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountAcademyTrackCategories :one
SELECT count(*) FROM academy_track_categories
WHERE (@active::text = '' OR is_active = (@active::text = 'true'))
 AND (@search::text = '' OR name ILIKE '%' || @search || '%' OR slug ILIKE '%' || @search || '%');

-- name: ListActiveAcademyTrackCategories :many
-- Public catalog endpoint — no auth required, returns only active rows.
SELECT id, slug, name, sort_order
FROM academy_track_categories
WHERE is_active = true
ORDER BY sort_order ASC, name ASC;

-- name: UpdateAcademyTrackCategory :one
UPDATE academy_track_categories
SET name = COALESCE(sqlc.narg(name), name),
 slug = COALESCE(sqlc.narg(slug), slug),
 sort_order = COALESCE(sqlc.narg(sort_order), sort_order),
 is_active = COALESCE(sqlc.narg(is_active), is_active),
 updated_at = now()
WHERE id = @id
RETURNING *;

-- name: DeleteAcademyTrackCategory :exec
DELETE FROM academy_track_categories
WHERE id = @id;

-- name: CountTracksByCategory :one
-- Used by the delete handler to block removal when tracks still reference the slug.
SELECT count(*) FROM academy_tracks
WHERE category = @category;
