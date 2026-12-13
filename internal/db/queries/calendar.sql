-- Community Calendar queries (§86, ADR-094).
-- The previously-dynamic shapes (list filters, reminder day-marks,
-- whitelisted admin ordering) are expressed here as NULL-armed static
-- queries and CASE-ordering arms — the tz-local date arithmetic is
-- verbatim, with CAST-wrapped params because sqlc's rewrite phase
-- cannot reposition a bare parameter inside AT TIME ZONE.
-- Ref: japaconnect-engineering/sections/86-community-calendar.md

-- name: CalendarCreateEntry :one
INSERT INTO calendar_entries (title, description, category, destination_space_id, origin_space_id, occurs_at, ends_at, is_recurring, recurrence_pattern, source_url, status, submitted_by, staleness_check_due, timezone) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'pending', $11, $12, $13)
RETURNING id;

-- name: CalendarSetStalenessCheckDue :exec
UPDATE calendar_entries
SET staleness_check_due = CASE
 WHEN is_recurring THEN occurs_at - INTERVAL '60 days'
 ELSE NULL
END
WHERE id = $1;

-- name: CalendarFlagStaleEntries :execrows
UPDATE calendar_entries
SET status = 'unverified', updated_at = now()
WHERE staleness_check_due IS NOT NULL
 AND staleness_check_due <= now()
 AND status = 'published'
 AND deleted_at IS NULL;

-- name: CalendarGetEntry :one
SELECT id, title, description, category,
 destination_space_id, origin_space_id,
 occurs_at, ends_at, timezone, is_recurring, recurrence_pattern,
 source_url, status, submitted_by, reviewed_by, reviewed_at,
 staleness_check_due,
 ai_generated, ai_model, hitl_reviewed_by, ai_generated_at,
 ai_prompt_hash, hitl_reviewed_at, hitl_review_notes,
 created_at, updated_at, deleted_at
FROM calendar_entries
WHERE id = $1 AND status = 'published'
 AND deleted_at IS NULL
LIMIT 1;

-- name: CalendarGetEntryAnyStatus :one
-- Fetches an entry regardless of status; the service layer enforces
-- visibility (published|unverified are public; pending|archived are only
-- visible to the submitter and reviewers). ADR-094: unverified entries
-- display a warning rather than being removed.
SELECT id, title, description, category,
 destination_space_id, origin_space_id,
 occurs_at, ends_at, timezone, is_recurring, recurrence_pattern,
 source_url, status, submitted_by, reviewed_by, reviewed_at,
 staleness_check_due,
 ai_generated, ai_model, hitl_reviewed_by, ai_generated_at,
 ai_prompt_hash, hitl_reviewed_at, hitl_review_notes,
 created_at, updated_at, deleted_at
FROM calendar_entries
WHERE id = $1 AND deleted_at IS NULL
LIMIT 1;

-- name: CalendarSubscribersForEntry :many
-- DISTINCT: a user with overlapping subscriptions (e.g. all-categories plus
-- a specific category) must not receive duplicate reminder notifications.
SELECT DISTINCT user_id FROM calendar_subscriptions
WHERE destination_space_id = $1
 AND (category IS NULL OR category = $2 OR category = '');

-- name: CalendarSaveEntry :exec
INSERT INTO calendar_saves (user_id, entry_id, saved_at) VALUES ($1, $2, now())

ON CONFLICT (user_id, entry_id) DO NOTHING;

-- name: CalendarUnsaveEntry :exec
DELETE FROM calendar_saves
WHERE user_id = $1 AND entry_id = $2;

-- name: CalendarListSavedEntries :many
SELECT e.id, e.title, e.description, e.category,
 e.destination_space_id, e.origin_space_id,
 e.occurs_at, e.ends_at, e.timezone, e.is_recurring, e.recurrence_pattern,
 e.source_url, e.status, e.submitted_by, e.reviewed_by, e.reviewed_at,
 e.staleness_check_due,
 e.ai_generated, e.ai_model, e.hitl_reviewed_by, e.ai_generated_at,
 e.ai_prompt_hash, e.hitl_reviewed_at, e.hitl_review_notes,
 e.created_at, e.updated_at, e.deleted_at,
 COUNT(*) OVER() AS total_count
FROM calendar_saves s
JOIN calendar_entries e ON e.id = s.entry_id
WHERE s.user_id = $1
 AND e.status IN ('published', 'unverified') AND e.deleted_at IS NULL
ORDER BY s.saved_at DESC
LIMIT $2 OFFSET $3;

-- name: CalendarSubscribe :exec
-- category is NULL for "all categories" and must remain SQL NULL, not an
-- empty string, so the unique constraint and matching work correctly.
INSERT INTO calendar_subscriptions (user_id, destination_space_id, category, created_at) VALUES ($1, $2, NULLIF($3, ''), now())

ON CONFLICT (user_id, destination_space_id, category) DO NOTHING;

-- name: CalendarUnsubscribe :exec
DELETE FROM calendar_subscriptions
WHERE user_id = $1 AND destination_space_id = $2
 AND (category = $3 OR (category IS NULL AND $3 IS NULL));

-- name: CalendarIsSaved :one
-- Returns true if the given user has saved the given entry.
SELECT EXISTS (
 SELECT 1 FROM calendar_saves
 WHERE user_id = $1 AND entry_id = $2
) AS exists;

-- name: CalendarGetEntryForReview :one
-- Fetches the fields needed for the ADR-088 HITL gate check before
-- publishing an AI-generated entry. Used by Service.AdminUpdate.
SELECT id, ai_generated, hitl_reviewed_by, hitl_review_notes, source_url, status
FROM calendar_entries
WHERE id = $1 AND deleted_at IS NULL
LIMIT 1;

-- name: CalendarAdminUpdateEntry :execrows
-- On publish, stamps hitl_reviewed_by / hitl_reviewed_at for AI-generated
-- entries (ADR-088 HITL gate). Non-AI entries leave hitl_* unchanged.
UPDATE calendar_entries
SET status = $2,
 reviewed_by = $3,
 reviewed_at = now(),
 updated_at = now(),
 hitl_reviewed_by = CASE
 WHEN $2 = 'published' AND ai_generated THEN $3
 ELSE hitl_reviewed_by
 END,
 hitl_reviewed_at = CASE
 WHEN $2 = 'published' AND ai_generated THEN now()
 ELSE hitl_reviewed_at
 END,
 hitl_review_notes = CASE
 WHEN $2 = 'published' AND ai_generated THEN COALESCE(NULLIF($4, ''), hitl_review_notes)
 WHEN $4 IS NOT NULL AND $4 <> '' THEN COALESCE(NULLIF($4, ''), hitl_review_notes)
 ELSE hitl_review_notes
 END
WHERE id = $1 AND deleted_at IS NULL;

-- name: CalendarAdminSoftDeleteEntry :execrows
UPDATE calendar_entries
SET deleted_at = now(), updated_at = now()
WHERE id = $1 AND deleted_at IS NULL;

-- name: CalendarEntryExistsAny :one
SELECT EXISTS(SELECT 1 FROM calendar_entries WHERE id = $1);

-- name: CalendarAdminHardDeleteEntry :execrows
-- Admin force-delete — only rows already soft-deleted are removed
-- (gated by admin.hard_delete via ?force=true).
DELETE FROM calendar_entries WHERE id = $1 AND deleted_at IS NOT NULL;

-- name: CalendarSavedEntryIDs :many
-- Batch "is saved" lookup for a list of entry ids — replaces the per-entry
-- EXISTS loop (N+1) in Service.List.
SELECT entry_id FROM calendar_saves
WHERE user_id = $1 AND entry_id = ANY(@entry_ids::uuid[]);

-- name: CalendarIsSubscribed :one
-- Exact-match subscription check for the (user, destination, category)
-- triple. NULL category = "all categories" subscription.
SELECT EXISTS (
 SELECT 1 FROM calendar_subscriptions
 WHERE user_id = $1 AND destination_space_id = $2
   AND category IS NOT DISTINCT FROM $3
) AS subscribed;

-- name: GetSpaceNamesByIDs :many
SELECT id, name FROM spaces WHERE id = ANY(@ids::uuid[]);

-- name: GetCalendarSpaceTimezoneParent :one
SELECT parent_id, timezone FROM spaces WHERE id = @id;

-- name: FlagStaleCalendarEntries :many
UPDATE calendar_entries
SET status = 'unverified', updated_at = now()
WHERE staleness_check_due IS NOT NULL
  AND staleness_check_due <= now()
  AND status = 'published'
  AND deleted_at IS NULL
RETURNING id, title;

-- name: UpcomingCalendarEntriesForReminders :many
SELECT e.id, e.title, e.description, e.category,
       e.destination_space_id, e.origin_space_id,
       e.occurs_at, e.ends_at, e.timezone, e.is_recurring, e.recurrence_pattern,
       e.source_url, e.status, e.submitted_by, e.reviewed_by, e.reviewed_at,
       e.staleness_check_due,
       e.ai_generated, e.ai_model, e.hitl_reviewed_by, e.ai_generated_at,
       e.created_at, e.updated_at, e.deleted_at
FROM calendar_entries e
WHERE e.status = 'published'
  AND e.deleted_at IS NULL
  AND ((e.occurs_at AT TIME ZONE COALESCE(e.timezone, 'UTC'))::date - (now() AT TIME ZONE COALESCE(e.timezone, 'UTC'))::date) = ANY(CAST(@day_marks AS int[]))
ORDER BY e.occurs_at ASC;

-- name: GetCalendarEntryForUpdate :one
SELECT id, title, description, category,
       destination_space_id, origin_space_id,
       occurs_at, ends_at, timezone, is_recurring, recurrence_pattern,
       source_url, status, submitted_by, reviewed_by, reviewed_at,
       staleness_check_due,
       ai_generated, ai_model, hitl_reviewed_by, ai_generated_at,
       ai_prompt_hash, hitl_reviewed_at, hitl_review_notes,
       created_at, updated_at, deleted_at
FROM calendar_entries
WHERE id = @id AND deleted_at IS NULL
LIMIT 1;

-- name: UpdateCalendarEntry :execrows
UPDATE calendar_entries
SET title = @title,
    description = @description,
    category = @category,
    destination_space_id = @destination_space_id,
    origin_space_id = @origin_space_id,
    occurs_at = @occurs_at,
    ends_at = @ends_at,
    is_recurring = @is_recurring,
    recurrence_pattern = @recurrence_pattern,
    source_url = @source_url,
    staleness_check_due = @staleness_check_due,
    timezone = @timezone,
    updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: ResetCalendarEntryStatusToPending :execrows
UPDATE calendar_entries
SET status = 'pending', reviewed_by = NULL, reviewed_at = NULL, updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: ListCalendarEntries :many
SELECT id, title, description, category,
       destination_space_id, origin_space_id,
       occurs_at, ends_at, timezone, is_recurring, recurrence_pattern,
       source_url, status, submitted_by, reviewed_by, reviewed_at,
       staleness_check_due,
       ai_generated, ai_model, hitl_reviewed_by, ai_generated_at,
       created_at, updated_at, deleted_at,
       COUNT(*) OVER() AS total_count
FROM calendar_entries
WHERE status IN ('published', 'unverified')
  AND deleted_at IS NULL
  AND (@destination_space_id::uuid IS NULL OR destination_space_id = @destination_space_id)
  AND (@origin_space_id::uuid IS NULL OR origin_space_id = @origin_space_id)
  AND (@category::text = '' OR category = @category)
  AND (CAST(@from_ts AS timestamptz) IS NULL OR (occurs_at AT TIME ZONE COALESCE(timezone, 'UTC'))::date >= (CAST(@from_ts AS timestamptz) AT TIME ZONE 'UTC')::date)
  AND (CAST(@to_ts AS timestamptz) IS NULL OR (occurs_at AT TIME ZONE COALESCE(timezone, 'UTC'))::date <= (CAST(@to_ts AS timestamptz) AT TIME ZONE 'UTC')::date)
ORDER BY occurs_at ASC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: AdminListCalendarEntries :many
SELECT id, title, description, category,
       destination_space_id, origin_space_id,
       occurs_at, ends_at, timezone, is_recurring, recurrence_pattern,
       source_url, status, submitted_by, reviewed_by, reviewed_at,
       staleness_check_due,
       ai_generated, ai_model, hitl_reviewed_by, ai_generated_at,
       ai_prompt_hash, hitl_reviewed_at, hitl_review_notes,
       created_at, updated_at, deleted_at,
       COUNT(*) OVER() AS total_count
FROM calendar_entries
WHERE (@deleted::text = 'only' AND deleted_at IS NOT NULL
       OR @deleted::text = 'all'
       OR (@deleted::text <> 'only' AND @deleted::text <> 'all' AND deleted_at IS NULL))
  AND (@destination_space_id::uuid IS NULL OR destination_space_id = @destination_space_id)
  AND (@origin_space_id::uuid IS NULL OR origin_space_id = @origin_space_id)
  AND (@category::text = '' OR category = @category)
  AND (@status::text = '' OR status = @status)
  AND (CAST(@from_ts AS timestamptz) IS NULL OR (occurs_at AT TIME ZONE COALESCE(timezone, 'UTC'))::date >= (CAST(@from_ts AS timestamptz) AT TIME ZONE 'UTC')::date)
  AND (CAST(@to_ts AS timestamptz) IS NULL OR (occurs_at AT TIME ZONE COALESCE(timezone, 'UTC'))::date <= (CAST(@to_ts AS timestamptz) AT TIME ZONE 'UTC')::date)
  AND (@q::text = '' OR title ILIKE '%' || @q || '%')
ORDER BY
  CASE WHEN @sort_key::text = 'occurs_at' AND @sort_dir::text = 'asc' THEN occurs_at END ASC,
  CASE WHEN @sort_key::text = 'occurs_at' AND @sort_dir::text <> 'asc' THEN occurs_at END DESC,
  CASE WHEN @sort_key::text = 'ends_at' AND @sort_dir::text = 'asc' THEN ends_at END ASC,
  CASE WHEN @sort_key::text = 'ends_at' AND @sort_dir::text <> 'asc' THEN ends_at END DESC,
  CASE WHEN @sort_key::text = 'title' AND @sort_dir::text = 'asc' THEN title END ASC,
  CASE WHEN @sort_key::text = 'title' AND @sort_dir::text <> 'asc' THEN title END DESC,
  CASE WHEN @sort_key::text = 'status' AND @sort_dir::text = 'asc' THEN status END ASC,
  CASE WHEN @sort_key::text = 'status' AND @sort_dir::text <> 'asc' THEN status END DESC,
  CASE WHEN @sort_key::text = 'category' AND @sort_dir::text = 'asc' THEN category END ASC,
  CASE WHEN @sort_key::text = 'category' AND @sort_dir::text <> 'asc' THEN category END DESC,
  CASE WHEN @sort_key::text = 'updated_at' AND @sort_dir::text = 'asc' THEN updated_at END ASC,
  CASE WHEN @sort_key::text = 'updated_at' AND @sort_dir::text <> 'asc' THEN updated_at END DESC,
  CASE WHEN @sort_key::text = 'created_at' AND @sort_dir::text = 'asc' THEN created_at END ASC,
  CASE WHEN (@sort_key::text = 'created_at' OR @sort_key::text = '') AND @sort_dir::text <> 'asc' THEN created_at END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: MarkCalendarEntryAIGenerated :exec
UPDATE calendar_entries
SET ai_generated = true,
    ai_model = @ai_model,
    ai_generated_at = NOW(),
    ai_prompt_hash = @ai_prompt_hash
WHERE id = @id;
