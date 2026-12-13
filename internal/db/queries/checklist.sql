-- checklist.sql — Visa Document Checklist queries (Section 70, ADR-070).
-- Covers per-user progress CRUD, selector data from published visa guides,
-- and admin progress/completion-stats queries.
-- Ref: japaconnect-engineering/sections/70-visa-checklist.md
-- japaconnect-engineering/adr/ADR-070-visa-document-checklist-generator.md

-- =====================================================================
-- Upsert a single checklist progress item (mark complete/incomplete + note).
-- The ON CONFLICT clause handles both insert and update in one statement.
-- =====================================================================

-- name: UpsertChecklistProgress :one
-- completed is NOT NULL (always provided by the service layer, which
-- resolves a nil completed from the PATCH body to the existing value before
-- calling). completed_at and notes are nullable so a toggle-only update
-- preserves the existing notes (COALESCE) and a note-only update preserves
-- the existing completed_at.
-- list_type is hardcoded to 'visa' — this query is the §70 visa checklist
-- upsert. The §92 arrival checklist has its own store-level upsert. The
-- ON CONFLICT target includes list_type to match the 5-column unique
-- constraint added in migration 000381.
INSERT INTO checklist_progress (user_id, guide_id, item_key, completed, completed_at, notes, list_type) VALUES (@user_id, @guide_id, @item_key, @completed, sqlc.narg(completed_at), sqlc.narg(notes), 'visa')

ON CONFLICT (user_id, guide_id, item_key, list_type)
DO UPDATE SET
 completed = EXCLUDED.completed,
 completed_at = COALESCE(EXCLUDED.completed_at, checklist_progress.completed_at),
 notes = COALESCE(EXCLUDED.notes, checklist_progress.notes),
 updated_at = now()
RETURNING *;

-- =====================================================================
-- Get all progress items for a user + guide.
-- =====================================================================

-- name: ListChecklistProgressByUserGuide :many
SELECT id, user_id, guide_id, item_key, completed, completed_at, notes, created_at, updated_at, list_type FROM checklist_progress
WHERE user_id = @user_id AND guide_id = @guide_id
 AND list_type = 'visa'
ORDER BY item_key;

-- =====================================================================
-- Get a single progress item for a user + guide + item_key. Used by the
-- service to resolve the existing completed state for a note-only PATCH.
-- =====================================================================

-- name: GetSingleChecklistProgress :one
SELECT id, user_id, guide_id, item_key, completed, completed_at, notes, created_at, updated_at, list_type FROM checklist_progress
WHERE user_id = @user_id AND guide_id = @guide_id
 AND item_key = @item_key AND list_type = 'visa'
LIMIT 1;

-- =====================================================================
-- Reset all progress for a user + guide (delete all items).
-- =====================================================================

-- name: DeleteChecklistProgressByUserGuide :exec
DELETE FROM checklist_progress
WHERE user_id = @user_id AND guide_id = @guide_id
 AND list_type = 'visa';

-- =====================================================================
-- Count completed items for a user + guide (for completion check).
-- =====================================================================

-- name: CountCompletedChecklistItems :one
SELECT COUNT(*) AS count
FROM checklist_progress
WHERE user_id = @user_id AND guide_id = @guide_id
 AND completed = true AND list_type = 'visa';

-- =====================================================================
-- Admin: list all users' progress for a guide (paginated).
-- =====================================================================

-- name: AdminListChecklistProgress :many
SELECT
 cp.id, cp.user_id, cp.guide_id, cp.item_key, cp.completed, cp.completed_at, cp.notes, cp.created_at, cp.updated_at, cp.list_type,
 u.username AS username
FROM checklist_progress cp
JOIN users u ON u.id = cp.user_id
WHERE cp.list_type = 'visa'
 AND (@guide_id::uuid IS NULL OR cp.guide_id = @guide_id)
 AND (@user_id::uuid IS NULL OR cp.user_id = @user_id)
ORDER BY cp.updated_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: AdminCountChecklistProgress :one
SELECT COUNT(*) AS count
FROM checklist_progress
WHERE list_type = 'visa'
 AND (@guide_id::uuid IS NULL OR guide_id = @guide_id)
 AND (@user_id::uuid IS NULL OR user_id = @user_id);

-- =====================================================================
-- Admin: completion stats by guide — for each guide with progress data,
-- returns total users, completed users (all items checked), and avg
-- completion percentage.
-- =====================================================================

-- name: AdminChecklistCompletionStats :many
SELECT
 cp.guide_id,
 COUNT(DISTINCT cp.user_id) AS total_users,
 COUNT(DISTINCT CASE WHEN cp.completed = true THEN cp.user_id END) AS users_with_any_completion
FROM checklist_progress cp
WHERE cp.list_type = 'visa'
GROUP BY cp.guide_id
ORDER BY total_users DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: ListPublishedVisaGuideFields :many
SELECT c.id, cf.key, cfv.value_text, cfv.value_json
FROM contents c
JOIN custom_field_values cfv
  ON cfv.entity_type = 'content' AND cfv.entity_id = c.id
JOIN custom_fields cf
  ON cf.id = cfv.field_id
WHERE c.content_type = 'guide'
  AND c.guide_category = 'visa'
  AND c.status = 'published'
  AND c.deleted_at IS NULL
  AND cf.key = ANY(@field_keys::text[])
ORDER BY c.id, cf.key;

-- name: ListChecklistCountrySpaces :many
SELECT id, name, slug, COALESCE(geo_code, '') AS geo_code
FROM spaces
WHERE level = 'country' AND deleted_at IS NULL
ORDER BY name ASC;

-- name: GetChecklistVisaGuideFields :many
SELECT c.id, cf.key, cfv.value_text, cfv.value_json
FROM contents c
JOIN custom_field_values cfv
  ON cfv.entity_type = 'content' AND cfv.entity_id = c.id
JOIN custom_fields cf
  ON cf.id = cfv.field_id
WHERE c.id = @guide_id
  AND c.content_type = 'guide'
  AND c.guide_category = 'visa'
  AND c.status = 'published'
  AND c.deleted_at IS NULL
  AND cf.key = ANY(@field_keys::text[]);

-- name: ChecklistSelectorVersion :one
SELECT
  (SELECT COUNT(*)::bigint FROM contents
    WHERE content_type = 'guide' AND guide_category = 'visa'
      AND status = 'published' AND deleted_at IS NULL) AS guide_count,
  CAST(COALESCE((EXTRACT(EPOCH FROM (SELECT MAX(updated_at) FROM contents
    WHERE content_type = 'guide' AND guide_category = 'visa'
      AND status = 'published' AND deleted_at IS NULL)) * 1000)::bigint, 0) AS bigint) AS guide_max_ms,
  CAST(COALESCE((EXTRACT(EPOCH FROM (SELECT MAX(cfv.updated_at)
    FROM custom_field_values cfv
    JOIN contents c ON c.id = cfv.entity_id AND cfv.entity_type = 'content'
    WHERE c.content_type = 'guide' AND c.guide_category = 'visa'
      AND c.status = 'published' AND c.deleted_at IS NULL)) * 1000)::bigint, 0) AS bigint) AS field_max_ms,
  (SELECT COUNT(*)::bigint FROM custom_field_values cfv
    JOIN contents c ON c.id = cfv.entity_id AND cfv.entity_type = 'content'
    WHERE c.content_type = 'guide' AND c.guide_category = 'visa'
      AND c.status = 'published' AND c.deleted_at IS NULL) AS field_count,
  (SELECT COUNT(*)::bigint FROM spaces
    WHERE level = 'country' AND deleted_at IS NULL) AS space_count,
  CAST(COALESCE((EXTRACT(EPOCH FROM (SELECT MAX(updated_at) FROM spaces
    WHERE level = 'country' AND deleted_at IS NULL)) * 1000)::bigint, 0) AS bigint) AS space_max_ms;

-- name: GetChecklistVisaGuideMeta :one
SELECT c.title,
       CAST(GREATEST(c.updated_at,
                COALESCE((SELECT MAX(cfv.updated_at)
                          FROM custom_field_values cfv
                          WHERE cfv.entity_type = 'content'
                            AND cfv.entity_id = c.id),
                         c.updated_at)) AS timestamptz) AS effective_updated_at,
       (SELECT COUNT(*) FROM custom_field_values cfv
        WHERE cfv.entity_type = 'content' AND cfv.entity_id = c.id) AS cfv_count
FROM contents c
WHERE c.id = @guide_id
  AND c.content_type = 'guide'
  AND c.guide_category = 'visa'
  AND c.status = 'published'
  AND c.deleted_at IS NULL
LIMIT 1;

-- name: ListProgressGuideIDs :many
SELECT DISTINCT guide_id FROM checklist_progress WHERE list_type = 'visa';

-- name: DeleteVisaProgressExcept :exec
DELETE FROM checklist_progress
WHERE list_type = 'visa' AND user_id = @user_id AND guide_id = @guide_id
  AND NOT (item_key = ANY(@keep_keys::text[]));

-- name: DeleteGuideVisaProgressExcept :exec
DELETE FROM checklist_progress
WHERE list_type = 'visa' AND guide_id = @guide_id
  AND NOT (item_key = ANY(@keep_keys::text[]));

-- name: AdminListChecklistProgressFiltered :many
SELECT
 cp.id, cp.user_id, cp.guide_id, cp.item_key, cp.completed, cp.completed_at,
 cp.notes, cp.updated_at, u.username, COALESCE(c.title, '') AS guide_title
FROM checklist_progress cp
JOIN users u ON u.id = cp.user_id
LEFT JOIN contents c ON c.id = cp.guide_id
WHERE cp.list_type = 'visa'
 AND (@guide_id::uuid IS NULL OR cp.guide_id = @guide_id)
 AND (@user_id::uuid IS NULL OR cp.user_id = @user_id)
 AND (@q::text = '' OR u.username ILIKE '%' || @q || '%'
      OR u.email ILIKE '%' || @q || '%'
      OR cp.item_key ILIKE '%' || @q || '%'
      OR c.title ILIKE '%' || @q || '%')
ORDER BY
  CASE WHEN @sort_key::text = 'created_at' AND @sort_dir::text <> 'asc' THEN cp.created_at END DESC,
  CASE WHEN @sort_key::text = 'created_at' AND @sort_dir::text = 'asc' THEN cp.created_at END ASC,
  CASE WHEN @sort_key::text = 'completed_at' AND @sort_dir::text <> 'asc' THEN cp.completed_at END DESC,
  CASE WHEN @sort_key::text = 'completed_at' AND @sort_dir::text = 'asc' THEN cp.completed_at END ASC,
  CASE WHEN @sort_key::text = 'username' AND @sort_dir::text <> 'asc' THEN u.username END DESC,
  CASE WHEN @sort_key::text = 'username' AND @sort_dir::text = 'asc' THEN u.username END ASC,
  CASE WHEN @sort_key::text = 'guide' AND @sort_dir::text <> 'asc' THEN COALESCE(c.title, '') END DESC,
  CASE WHEN @sort_key::text = 'guide' AND @sort_dir::text = 'asc' THEN COALESCE(c.title, '') END ASC,
  CASE WHEN @sort_key::text = 'item_key' AND @sort_dir::text <> 'asc' THEN cp.item_key END DESC,
  CASE WHEN @sort_key::text = 'item_key' AND @sort_dir::text = 'asc' THEN cp.item_key END ASC,
  CASE WHEN @sort_key::text = 'completed' AND @sort_dir::text <> 'asc' THEN cp.completed END DESC,
  CASE WHEN @sort_key::text = 'completed' AND @sort_dir::text = 'asc' THEN cp.completed END ASC,
  CASE WHEN (@sort_key::text = 'updated_at' OR @sort_key::text = '') AND @sort_dir::text <> 'asc' THEN cp.updated_at END DESC,
  CASE WHEN (@sort_key::text = 'updated_at' OR @sort_key::text = '') AND @sort_dir::text = 'asc' THEN cp.updated_at END ASC,
  cp.id ASC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: AdminCountChecklistProgressFiltered :one
SELECT COUNT(*)
FROM checklist_progress cp
JOIN users u ON u.id = cp.user_id
LEFT JOIN contents c ON c.id = cp.guide_id
WHERE cp.list_type = 'visa'
 AND (@guide_id::uuid IS NULL OR cp.guide_id = @guide_id)
 AND (@user_id::uuid IS NULL OR cp.user_id = @user_id)
 AND (@q::text = '' OR u.username ILIKE '%' || @q || '%'
      OR u.email ILIKE '%' || @q || '%'
      OR cp.item_key ILIKE '%' || @q || '%'
      OR c.title ILIKE '%' || @q || '%');

-- name: AdminProgressGuideIDsPage :many
SELECT cp.guide_id
FROM checklist_progress cp
WHERE cp.list_type = 'visa'
GROUP BY cp.guide_id
ORDER BY COUNT(DISTINCT cp.user_id) DESC, cp.guide_id
LIMIT @limit_rows OFFSET @offset_rows;

-- name: AdminProgressGuideCount :one
SELECT COUNT(DISTINCT guide_id) FROM checklist_progress WHERE list_type = 'visa';

-- name: AdminProgressPairs :many
SELECT cp.guide_id, cp.user_id,
       COALESCE(ARRAY_AGG(cp.item_key) FILTER (WHERE cp.completed), '{}')::text[] AS done_keys
FROM checklist_progress cp
WHERE cp.list_type = 'visa' AND cp.guide_id = ANY(@guide_ids::uuid[])
GROUP BY cp.guide_id, cp.user_id;

-- name: ChecklistGuideTitles :many
SELECT c.id, c.title, CAST(c.deleted_at IS NOT NULL OR c.status <> 'published' AS boolean) AS deleted
FROM contents c
WHERE c.id = ANY(@guide_ids::uuid[]);
