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
SELECT COUNT(*) AS count
FROM saved_scholarships
WHERE user_id = @user_id
 AND (@status::text = '' OR status = @status)
 AND (
   (@guide_id::uuid IS NULL AND @scholarship_id::uuid IS NULL)
   OR (@guide_id::uuid IS NOT NULL AND guide_id = @guide_id)
   OR (@scholarship_id::uuid IS NOT NULL AND scholarship_id = @scholarship_id)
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
-- Admin: upcoming deadline report. Deadlines come from the structured
-- scholarships projection (ADR-112), not custom_field_values. Projection-only
-- saves are included; title falls back to the projection title when no
-- editorial contents row exists yet.
-- =====================================================================

-- name: AdminScholarshipUpcomingDeadlines :many
SELECT
 ss.id,
 ss.user_id,
 ss.guide_id,
 ss.scholarship_id,
 ss.status,
 ss.remind_before_days,
 ss.last_reminded_at,
 COALESCE(c.title, s.title, legacy_s.title, 'Untitled scholarship') AS guide_title,
 u.username AS username,
 COALESCE(s.deadline, legacy_s.deadline)::text AS deadline_value
FROM saved_scholarships ss
JOIN users u ON u.id = ss.user_id
LEFT JOIN scholarships s ON s.id = ss.scholarship_id
LEFT JOIN scholarships legacy_s ON ss.scholarship_id IS NULL AND legacy_s.guide_id = ss.guide_id
LEFT JOIN contents c ON c.id = COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id)
WHERE COALESCE(s.deadline, legacy_s.deadline) IS NOT NULL
ORDER BY COALESCE(s.deadline, legacy_s.deadline) ASC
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
 ss.guide_id,
 ss.scholarship_id,
 ss.remind_before_days,
 ss.last_reminded_at,
 COALESCE(s.deadline, legacy_s.deadline)::text AS deadline_value,
 COALESCE(c.title, s.title, legacy_s.title, 'Scholarship') AS guide_title,
 COALESCE(c.slug, '') AS guide_slug
FROM saved_scholarships ss
LEFT JOIN scholarships s ON s.id = ss.scholarship_id
LEFT JOIN scholarships legacy_s ON ss.scholarship_id IS NULL AND legacy_s.guide_id = ss.guide_id
LEFT JOIN contents c ON c.id = COALESCE(s.guide_id, legacy_s.guide_id, ss.guide_id)
WHERE COALESCE(s.deadline, legacy_s.deadline) IS NOT NULL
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
 ss.guide_id,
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
