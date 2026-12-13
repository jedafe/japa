-- Scam alerts — community reports, subscriptions, moderation (§81)

-- name: CreateScamReport :one
INSERT INTO scam_reports (
    reporter_id, scam_type, destination_space_id,
    origin_space_id, origin_community, platform_used,
    approximate_date, amount_range, description, reported_to_authorities,
    subject_type, subject_id, subject_label, platform_ref,
    ai_generated, ai_model, ai_generated_at,
    status
) VALUES (@reporter_id, @scam_type, @destination_space_id,
    @origin_space_id, @origin_community, @platform_used,
    @approximate_date, @amount_range, @description, @reported_to_authorities,
    @subject_type, @subject_id, @subject_label, @platform_ref,
    @ai_generated, @ai_model, @ai_generated_at,
    'under_review')
RETURNING id;

-- name: GetConfirmedScamReport :one
SELECT sr.id, sr.reporter_id, sr.scam_type,
       sr.destination_space_id, sr.origin_space_id, sr.origin_community,
       sr.platform_used, sr.approximate_date, sr.amount_range, sr.description,
       sr.reported_to_authorities, sr.status, sr.moderator_note,
       sr.is_pinned, sr.pinned_space_id, sr.reviewed_by, sr.reviewed_at,
       sr.subject_type, sr.subject_id, sr.subject_label, sr.platform_ref, sr.duplicate_of_report_id,
       sr.ai_generated, sr.ai_model, sr.ai_generated_at,
       sr.hitl_reviewed_by, sr.hitl_reviewed_at,
       sr.created_at, sr.updated_at, sr.deleted_at,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       os.name AS origin_space_name, os.geo_code AS origin_space_code,
       u.username AS reporter_name
FROM scam_reports sr
LEFT JOIN spaces ds ON ds.id = sr.destination_space_id
LEFT JOIN spaces os ON os.id = sr.origin_space_id
LEFT JOIN users u ON u.id = sr.reporter_id
WHERE sr.id = @id
  AND sr.status = 'confirmed' AND sr.deleted_at IS NULL
LIMIT 1;

-- name: GetScamReportAnyStatus :one
SELECT sr.id, sr.reporter_id, sr.scam_type,
       sr.destination_space_id, sr.origin_space_id, sr.origin_community,
       sr.platform_used, sr.approximate_date, sr.amount_range, sr.description,
       sr.reported_to_authorities, sr.status, sr.moderator_note,
       sr.is_pinned, sr.pinned_space_id, sr.reviewed_by, sr.reviewed_at,
       sr.subject_type, sr.subject_id, sr.subject_label, sr.platform_ref, sr.duplicate_of_report_id,
       sr.ai_generated, sr.ai_model, sr.ai_generated_at,
       sr.hitl_reviewed_by, sr.hitl_reviewed_at,
       sr.created_at, sr.updated_at, sr.deleted_at,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       os.name AS origin_space_name, os.geo_code AS origin_space_code,
       u.username AS reporter_name
FROM scam_reports sr
LEFT JOIN spaces ds ON ds.id = sr.destination_space_id
LEFT JOIN spaces os ON os.id = sr.origin_space_id
LEFT JOIN users u ON u.id = sr.reporter_id
WHERE sr.id = @id AND sr.deleted_at IS NULL
LIMIT 1;

-- name: UpdateScamReport :execrows
UPDATE scam_reports
SET scam_type = @scam_type,
    destination_space_id = @destination_space_id,
    origin_space_id = @origin_space_id,
    origin_community = @origin_community,
    platform_used = @platform_used,
    approximate_date = @approximate_date,
    amount_range = @amount_range,
    description = @description,
    reported_to_authorities = @reported_to_authorities,
    updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: ListConfirmedScamReports :many
SELECT sr.id, sr.reporter_id, sr.scam_type,
       sr.destination_space_id, sr.origin_space_id, sr.origin_community,
       sr.platform_used, sr.approximate_date, sr.amount_range, sr.description,
       sr.reported_to_authorities, sr.status, sr.moderator_note,
       sr.is_pinned, sr.pinned_space_id, sr.reviewed_by, sr.reviewed_at,
       sr.subject_type, sr.subject_id, sr.subject_label, sr.platform_ref, sr.duplicate_of_report_id,
       sr.ai_generated, sr.ai_model, sr.ai_generated_at,
       sr.hitl_reviewed_by, sr.hitl_reviewed_at,
       sr.created_at, sr.updated_at, sr.deleted_at,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       os.name AS origin_space_name, os.geo_code AS origin_space_code,
       u.username AS reporter_name
FROM scam_reports sr
LEFT JOIN spaces ds ON ds.id = sr.destination_space_id
LEFT JOIN spaces os ON os.id = sr.origin_space_id
LEFT JOIN users u ON u.id = sr.reporter_id
WHERE sr.status = 'confirmed' AND sr.deleted_at IS NULL
  AND (sqlc.narg(destination_space_id)::uuid IS NULL OR sr.destination_space_id = sqlc.narg(destination_space_id))
  AND (@scam_type::text = '' OR sr.scam_type = @scam_type)
ORDER BY sr.is_pinned DESC, sr.created_at DESC
LIMIT @lim OFFSET @off;

-- name: CountConfirmedScamReports :one
SELECT COUNT(*) FROM scam_reports sr
WHERE sr.status = 'confirmed' AND sr.deleted_at IS NULL
  AND (sqlc.narg(destination_space_id)::uuid IS NULL OR sr.destination_space_id = sqlc.narg(destination_space_id))
  AND (@scam_type::text = '' OR sr.scam_type = @scam_type);

-- name: SubscribeScamAlert :exec
INSERT INTO scam_alert_subscriptions (user_id, destination_space_id) VALUES (@user_id, @destination_space_id)
ON CONFLICT (user_id, destination_space_id) DO NOTHING;

-- name: CountrySpaceExists :one
SELECT EXISTS (
    SELECT 1 FROM spaces
    WHERE id = @id AND level = 'country' AND deleted_at IS NULL
);

-- name: IsScamAlertSubscribed :one
SELECT EXISTS (
    SELECT 1 FROM scam_alert_subscriptions
    WHERE user_id = @user_id AND destination_space_id = @destination_space_id
);

-- name: UnsubscribeScamAlert :exec
DELETE FROM scam_alert_subscriptions
WHERE user_id = @user_id AND destination_space_id = @destination_space_id;

-- name: ListScamAlertSubscribers :many
SELECT user_id FROM scam_alert_subscriptions
WHERE destination_space_id = @destination_space_id;

-- name: GetScamReportForNotification :one
SELECT destination_space_id, reporter_id, scam_type, description, status
FROM scam_reports
WHERE id = @id AND deleted_at IS NULL;

-- name: AdminListScamReports :many
-- Whitelist-canonicalized sort key 'col:dir'; q wraps in SQL with user
-- wildcards live — identical to the pre-conversion '%'+q+'%' ILIKE.
SELECT sr.id, sr.reporter_id, sr.scam_type,
       sr.destination_space_id, sr.origin_space_id, sr.origin_community,
       sr.platform_used, sr.approximate_date, sr.amount_range, sr.description,
       sr.reported_to_authorities, sr.status, sr.moderator_note,
       sr.is_pinned, sr.pinned_space_id, sr.reviewed_by, sr.reviewed_at,
       sr.subject_type, sr.subject_id, sr.subject_label, sr.platform_ref, sr.duplicate_of_report_id,
       sr.ai_generated, sr.ai_model, sr.ai_generated_at,
       sr.hitl_reviewed_by, sr.hitl_reviewed_at,
       sr.created_at, sr.updated_at, sr.deleted_at,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       os.name AS origin_space_name, os.geo_code AS origin_space_code,
       u.username AS reporter_name
FROM scam_reports sr
LEFT JOIN spaces ds ON ds.id = sr.destination_space_id
LEFT JOIN spaces os ON os.id = sr.origin_space_id
LEFT JOIN users u ON u.id = sr.reporter_id
WHERE sr.deleted_at IS NULL
  AND (@status::text = '' OR sr.status = @status)
  AND (sqlc.narg(destination_space_id)::uuid IS NULL OR sr.destination_space_id = sqlc.narg(destination_space_id))
  AND (@scam_type::text = '' OR sr.scam_type = @scam_type)
  AND (@q::text = '' OR (sr.description ILIKE '%' || @q || '%' OR sr.origin_community ILIKE '%' || @q || '%' OR sr.scam_type ILIKE '%' || @q || '%'))
-- Exactly one arm fires per canonical key; ties break on id DESC as before
-- (no intermediate created_at key — the pre-conversion ordering was
-- '<col> <dir>, sr.id DESC' for every column including the default).
ORDER BY
  CASE WHEN @sort_key::text = 'scam_type:asc' THEN sr.scam_type END ASC,
  CASE WHEN @sort_key::text = 'scam_type:desc' THEN sr.scam_type END DESC,
  CASE WHEN @sort_key::text = 'status:asc' THEN sr.status END ASC,
  CASE WHEN @sort_key::text = 'status:desc' THEN sr.status END DESC,
  CASE WHEN @sort_key::text = 'destination_space_name:asc' THEN ds.name END ASC,
  CASE WHEN @sort_key::text = 'destination_space_name:desc' THEN ds.name END DESC,
  CASE WHEN @sort_key::text = 'updated_at:asc' THEN sr.updated_at END ASC,
  CASE WHEN @sort_key::text = 'updated_at:desc' THEN sr.updated_at END DESC,
  CASE WHEN @sort_key::text = 'created_at:asc' THEN sr.created_at END ASC,
  CASE WHEN @sort_key::text = 'created_at:desc' THEN sr.created_at END DESC,
  sr.id DESC
LIMIT @lim OFFSET @off;

-- name: AdminCountScamReports :one
SELECT COUNT(*) FROM scam_reports sr
WHERE sr.deleted_at IS NULL
  AND (@status::text = '' OR sr.status = @status)
  AND (sqlc.narg(destination_space_id)::uuid IS NULL OR sr.destination_space_id = sqlc.narg(destination_space_id))
  AND (@scam_type::text = '' OR sr.scam_type = @scam_type)
  AND (@q::text = '' OR (sr.description ILIKE '%' || @q || '%' OR sr.origin_community ILIKE '%' || @q || '%' OR sr.scam_type ILIKE '%' || @q || '%'));

-- name: UpdateScamReportStatus :execrows
UPDATE scam_reports
SET status = @status, moderator_note = @moderator_note, reviewed_by = @reviewed_by, reviewed_at = now(),
    duplicate_of_report_id = @duplicate_of_report_id,
    hitl_reviewed_by = CASE
        WHEN ai_generated AND hitl_reviewed_by IS NULL THEN @reviewed_by
        ELSE hitl_reviewed_by
    END,
    hitl_reviewed_at = CASE
        WHEN ai_generated AND hitl_reviewed_by IS NULL THEN now()
        ELSE hitl_reviewed_at
    END,
    updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: PinScamReport :execrows
UPDATE scam_reports
SET is_pinned = true, pinned_space_id = @pinned_space_id, updated_at = now()
WHERE id = @id AND status = 'confirmed' AND deleted_at IS NULL;

-- name: UnpinScamReport :execrows
UPDATE scam_reports
SET is_pinned = false, pinned_space_id = NULL, updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: ListScamReportsByReporter :many
SELECT sr.id, sr.reporter_id, sr.scam_type,
       sr.destination_space_id, sr.origin_space_id, sr.origin_community,
       sr.platform_used, sr.approximate_date, sr.amount_range, sr.description,
       sr.reported_to_authorities, sr.status, sr.moderator_note,
       sr.is_pinned, sr.pinned_space_id, sr.reviewed_by, sr.reviewed_at,
       sr.subject_type, sr.subject_id, sr.subject_label, sr.platform_ref, sr.duplicate_of_report_id,
       sr.ai_generated, sr.ai_model, sr.ai_generated_at,
       sr.hitl_reviewed_by, sr.hitl_reviewed_at,
       sr.created_at, sr.updated_at, sr.deleted_at,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       os.name AS origin_space_name, os.geo_code AS origin_space_code,
       u.username AS reporter_name
FROM scam_reports sr
LEFT JOIN spaces ds ON ds.id = sr.destination_space_id
LEFT JOIN spaces os ON os.id = sr.origin_space_id
LEFT JOIN users u ON u.id = sr.reporter_id
WHERE sr.reporter_id = @reporter_id AND sr.deleted_at IS NULL
ORDER BY sr.created_at DESC
LIMIT @lim OFFSET @off;

-- name: CountScamReportsByReporter :one
SELECT COUNT(*) FROM scam_reports WHERE reporter_id = @reporter_id AND deleted_at IS NULL;

-- name: ListScamAlertSubscriptionsByUser :many
SELECT s.destination_space_id, ds.name, ds.geo_code, s.created_at
FROM scam_alert_subscriptions s
LEFT JOIN spaces ds ON ds.id = s.destination_space_id
WHERE s.user_id = @user_id
ORDER BY s.created_at DESC;


-- name: ResetScamReportReview :exec
UPDATE scam_reports
SET status = 'under_review', reviewed_by = NULL, reviewed_at = NULL, updated_at = now()
WHERE id = @id AND deleted_at IS NULL;
