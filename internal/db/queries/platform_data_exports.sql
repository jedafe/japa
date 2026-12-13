-- Platform Data Exports — Section 67
-- Admin-initiated exports of platform data (users, posts, comments, etc.)

-- name: CreatePlatformDataExport :one
INSERT INTO platform_data_exports (name, export_type, format, include_metadata, created_by) VALUES (@name, @export_type, @format, @include_metadata, @created_by)
RETURNING *;

-- name: GetPlatformDataExport :one
SELECT * FROM platform_data_exports
WHERE id = @id;

-- name: GetPlatformDataExportByID :one
-- Used by the Asynq worker, which does not have platform context.
SELECT * FROM platform_data_exports
WHERE id = @id;

-- name: ListPlatformDataExports :many
SELECT * FROM platform_data_exports
WHERE (@status = '' OR status = @status)
ORDER BY created_at DESC
LIMIT @limit_val OFFSET @offset_val;

-- name: CountPlatformDataExports :one
SELECT count(*) FROM platform_data_exports
WHERE (@status = '' OR status = @status);

-- name: UpdatePlatformDataExportStatus :one
UPDATE platform_data_exports
SET status = @status,
 file_url = @file_url,
 file_size = @file_size,
 error_message = @error_message,
 completed_at = @completed_at
WHERE id = @id
RETURNING *;

-- name: DeletePlatformDataExport :exec
DELETE FROM platform_data_exports
WHERE id = @id;

-- name: ListPendingPlatformDataExports :many
SELECT * FROM platform_data_exports
WHERE status = 'pending'
ORDER BY created_at ASC
LIMIT @limit_val;

-- name: ReassignPlatformDataExportCreatedBy :exec
-- Reassign created_by to a placeholder user during GDPR erasure so the
-- export audit trail survives when the admin who created the export is
-- erased (BUG-010, Section 67 / Section 15 compliance).
UPDATE platform_data_exports
SET created_by = @target_user_id
WHERE created_by = @user_id;

-- Export row projections — the include_metadata toggle no longer concatenates
-- columns into the SQL. Every query selects the full projection (business +
-- metadata) and collectData drops the metadata columns when the toggle is
-- off, reproducing the exact column order the concatenation produced.

-- name: DataExportUsers :many
SELECT u.username, u.email, u.profile_type, u.status,
	p.display_name, p.bio, u.id, u.created_at, u.updated_at
	FROM users u
	LEFT JOIN user_profiles p ON p.user_id = u.id
	 ORDER BY u.created_at DESC;

-- name: DataExportPosts :many
SELECT c.title, c.body, c.content_type, c.status, c.visibility,
	c.slug, c.canonical_url, c.id, c.created_at, c.updated_at, u.username AS author
	FROM contents c
	JOIN users u ON u.id = c.author_id
	WHERE c.deleted_at IS NULL
	ORDER BY c.created_at DESC;

-- name: DataExportComments :many
SELECT cm.body, cm.id, cm.created_at, cm.updated_at,
	u.username AS author, c.title AS content_title
	FROM comments cm
	JOIN users u ON u.id = cm.author_user_id
	JOIN contents c ON c.id = cm.content_id
	WHERE cm.deleted_at IS NULL
	ORDER BY cm.created_at DESC;

-- name: DataExportOrders :many
SELECT p.provider, p.purpose_type, p.status, p.amount, p.currency, p.id, p.created_at, p.updated_at,
	u.username AS buyer
	FROM payments p
	JOIN users u ON u.id = p.user_id
	ORDER BY p.created_at DESC;

-- name: DataExportTransactions :many
SELECT w.ledger_type, w.operation, w.amount, w.source, w.reason, w.id, w.created_at,
	u.username AS "user"
	FROM (
		SELECT wl.id, wl.user_id, wl.ledger_type, wl.operation, wl.amount, wl.source, wl.reason, wl.created_at
		FROM wallet_ledger wl
		WHERE wl.ledger_type = 'points'
		   OR NOT EXISTS (SELECT 1 FROM credits_ledger m WHERE m.id = wl.id)
		UNION ALL
		SELECT c.id, c.user_id, 'credits'::text, c.operation, c.amount, c.source, c.reason, c.created_at
		FROM credits_ledger c
	) w
	JOIN users u ON u.id = w.user_id
	ORDER BY w.created_at DESC;

-- name: DataExportAnalytics :many
SELECT event_type, entity_type, entity_id, count(*) AS event_count,
	cast(date_trunc('day', created_at) AS timestamptz) AS day,
	cast(min(id) AS uuid) AS id, cast(min(created_at) AS timestamptz) AS first_seen, cast(max(created_at) AS timestamptz) AS last_seen
	FROM platform_events
	GROUP BY event_type, entity_type, entity_id, day
	ORDER BY day DESC;

-- name: DataExportModeration :many
SELECT cr.entity_type, cr.reason, cr.status, cr.id, cr.created_at,
	u.username AS reporter
	FROM content_reports cr
	LEFT JOIN users u ON u.id = cr.reporter_user_id
	ORDER BY cr.created_at DESC;
