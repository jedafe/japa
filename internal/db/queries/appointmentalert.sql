-- Appointment alert tool (§91) — monitored embassies + user alerts

-- name: ListMonitoredEmbassies :many
SELECT e.id, e.destination_space_id, sp.name AS dest_space_name,
       e.slug, e.name, e.booking_url, e.poll_interval_seconds, e.is_active,
       e.last_polled_at, e.created_at, e.updated_at
FROM monitored_embassies e
LEFT JOIN spaces sp ON sp.id = e.destination_space_id
WHERE (@dest_space::uuid IS NULL OR e.destination_space_id = @dest_space)
  AND (NOT CAST(@active_only AS bool) OR e.is_active = true)
  AND (@search::text = '' OR e.name ILIKE @search OR e.slug ILIKE @search)
ORDER BY
  CASE WHEN @sort_key::text = 'slug' AND @sort_dir::text = 'asc' THEN e.slug END ASC,
  CASE WHEN @sort_key::text = 'slug' AND @sort_dir::text <> 'asc' THEN e.slug END DESC,
  CASE WHEN @sort_key::text = 'last_polled_at' AND @sort_dir::text = 'asc' THEN e.last_polled_at END ASC,
  CASE WHEN @sort_key::text = 'last_polled_at' AND @sort_dir::text <> 'asc' THEN e.last_polled_at END DESC,
  CASE WHEN @sort_key::text = 'created_at' AND @sort_dir::text = 'asc' THEN e.created_at END ASC,
  CASE WHEN @sort_key::text = 'created_at' AND @sort_dir::text <> 'asc' THEN e.created_at END DESC,
  CASE WHEN (@sort_key::text = 'name' OR @sort_key::text = '') AND @sort_dir::text = 'asc' THEN e.name END ASC,
  CASE WHEN (@sort_key::text = 'name' OR @sort_key::text = '') AND @sort_dir::text <> 'asc' THEN e.name END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountMonitoredEmbassies :one
SELECT COUNT(*) FROM monitored_embassies e
WHERE (@dest_space::uuid IS NULL OR e.destination_space_id = @dest_space)
  AND (NOT CAST(@active_only AS bool) OR e.is_active = true)
  AND (@search::text = '' OR e.name ILIKE @search OR e.slug ILIKE @search);

-- name: GetEmbassyBySlug :one
SELECT e.id, e.destination_space_id, sp.name AS dest_space_name,
       e.slug, e.name, e.booking_url, e.poll_interval_seconds, e.is_active,
       e.last_polled_at, e.created_at, e.updated_at
FROM monitored_embassies e
LEFT JOIN spaces sp ON sp.id = e.destination_space_id
WHERE e.slug = @slug
LIMIT 1;

-- name: GetEmbassyByID :one
SELECT e.id, e.destination_space_id, sp.name AS dest_space_name,
       e.slug, e.name, e.booking_url, e.poll_interval_seconds, e.is_active,
       e.last_polled_at, e.created_at, e.updated_at
FROM monitored_embassies e
LEFT JOIN spaces sp ON sp.id = e.destination_space_id
WHERE e.id = @id
LIMIT 1;

-- name: CreateMonitoredEmbassy :one
INSERT INTO monitored_embassies (
    destination_space_id, slug, name, booking_url,
    poll_interval_seconds, is_active
) VALUES (@destination_space_id, @slug, @name, @booking_url,
    @poll_interval_seconds, @is_active)
RETURNING id, destination_space_id, slug, name, booking_url,
          poll_interval_seconds, is_active, last_polled_at, created_at, updated_at;

-- name: UpdateMonitoredEmbassy :one
UPDATE monitored_embassies
SET name = COALESCE(sqlc.narg(name), name),
    booking_url = COALESCE(sqlc.narg(booking_url), booking_url),
    poll_interval_seconds = COALESCE(sqlc.narg(poll_interval_seconds), poll_interval_seconds),
    is_active = COALESCE(sqlc.narg(is_active), is_active),
    updated_at = now()
WHERE id = @id
RETURNING id, destination_space_id, slug, name, booking_url,
          poll_interval_seconds, is_active, last_polled_at, created_at, updated_at;

-- name: MarkEmbassyPolled :execrows
UPDATE monitored_embassies
SET last_polled_at = now(), updated_at = now()
WHERE id = @id;

-- name: ListUserAppointmentAlerts :many
SELECT a.id, a.user_id, a.destination_space_id, sp.name AS dest_space_name,
       a.embassy_slug, a.visa_category, a.date_range_start, a.date_range_end,
       a.status, a.last_checked_at, a.fired_at, a.expires_at,
       a.notification_channels, a.created_at, a.updated_at, a.deleted_at
FROM appointment_alerts a
LEFT JOIN spaces sp ON sp.id = a.destination_space_id
WHERE a.user_id = @user_id
  AND (@status::text = '' OR a.status = @status)
  AND a.deleted_at IS NULL
ORDER BY a.created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountUserAppointmentAlerts :one
SELECT COUNT(*) FROM appointment_alerts a
WHERE a.user_id = @user_id
  AND (@status::text = '' OR a.status = @status)
  AND a.deleted_at IS NULL;

-- name: GetAppointmentAlertByID :one
SELECT a.id, a.user_id, a.destination_space_id, sp.name AS dest_space_name,
       a.embassy_slug, a.visa_category, a.date_range_start, a.date_range_end,
       a.status, a.last_checked_at, a.fired_at, a.expires_at,
       a.notification_channels, a.created_at, a.updated_at, a.deleted_at
FROM appointment_alerts a
LEFT JOIN spaces sp ON sp.id = a.destination_space_id
WHERE a.id = @id AND a.deleted_at IS NULL
LIMIT 1;

-- name: CreateAppointmentAlert :one
INSERT INTO appointment_alerts (
    user_id, destination_space_id, embassy_slug, visa_category,
    date_range_start, date_range_end, status, expires_at, notification_channels
) VALUES (@user_id, @destination_space_id, @embassy_slug, @visa_category,
    @date_range_start, @date_range_end, @status, @expires_at, @notification_channels)
RETURNING id, user_id, destination_space_id, embassy_slug, visa_category,
          date_range_start, date_range_end, status, last_checked_at, fired_at,
          expires_at, notification_channels, created_at, updated_at, deleted_at;

-- name: UpdateAppointmentAlert :one
UPDATE appointment_alerts
SET status = COALESCE(sqlc.narg(status), status),
    visa_category = COALESCE(sqlc.narg(visa_category), visa_category),
    date_range_start = COALESCE(sqlc.narg(date_range_start), date_range_start),
    date_range_end = COALESCE(sqlc.narg(date_range_end), date_range_end),
    expires_at = COALESCE(sqlc.narg(expires_at), expires_at),
    notification_channels = COALESCE(sqlc.narg(notification_channels), notification_channels),
    updated_at = now()
WHERE id = @id
RETURNING id, user_id, destination_space_id, embassy_slug, visa_category,
          date_range_start, date_range_end, status, last_checked_at, fired_at,
          expires_at, notification_channels, created_at, updated_at, deleted_at;

-- name: DeleteAppointmentAlert :execrows
UPDATE appointment_alerts
SET deleted_at = now(), updated_at = now(), status = 'expired'
WHERE id = @id AND deleted_at IS NULL;

-- name: ExpireAppointmentAlerts :execrows
UPDATE appointment_alerts
SET status = 'expired', updated_at = now()
WHERE deleted_at IS NULL
  AND status = 'active'
  AND (
      (expires_at IS NOT NULL AND expires_at < CURRENT_DATE)
      OR
      (expires_at IS NULL AND date_range_end IS NOT NULL AND date_range_end < CURRENT_DATE)
  );

-- name: ListActiveAlertsByEmbassySlug :many
SELECT a.id, a.user_id, a.destination_space_id, sp.name AS dest_space_name,
       a.embassy_slug, a.visa_category, a.date_range_start, a.date_range_end,
       a.status, a.last_checked_at, a.fired_at, a.expires_at,
       a.notification_channels, a.created_at, a.updated_at, a.deleted_at
FROM appointment_alerts a
LEFT JOIN spaces sp ON sp.id = a.destination_space_id
WHERE a.embassy_slug = @embassy_slug
  AND a.status = 'active'
  AND a.deleted_at IS NULL
  AND CURRENT_DATE >= a.date_range_start
  AND CURRENT_DATE <= a.date_range_end
ORDER BY a.created_at ASC;

-- name: MarkAppointmentAlertFired :execrows
UPDATE appointment_alerts
SET fired_at = now(), status = 'fired', last_checked_at = now(), updated_at = now()
WHERE id = @id AND status = 'active' AND deleted_at IS NULL;

-- name: ListEmbassiesDueForPoll :many
WITH premium_embassies AS (
    SELECT DISTINCT a.embassy_slug
    FROM appointment_alerts a
    JOIN user_group_memberships m ON m.user_id = a.user_id
    JOIN user_groups ug ON ug.id = m.group_id
    JOIN group_roles gr ON gr.group_id = ug.id
    JOIN role_permissions rp ON rp.role_id = gr.role_id
    JOIN permissions p ON p.id = rp.permission_id
    WHERE a.status = 'active'
      AND a.deleted_at IS NULL
      AND p.key = 'appointment_alert.premium'
)
SELECT e.id, e.destination_space_id, sp.name AS dest_space_name,
       e.slug, e.name, e.booking_url, e.poll_interval_seconds, e.is_active,
       e.last_polled_at, e.created_at, e.updated_at
FROM monitored_embassies e
LEFT JOIN spaces sp ON sp.id = e.destination_space_id
WHERE e.is_active = true
  AND (
      e.last_polled_at IS NULL
      OR e.last_polled_at + (
          (CASE
              WHEN EXISTS (
                  SELECT 1 FROM premium_embassies pe
                  WHERE pe.embassy_slug = e.slug
              )
              THEN LEAST(e.poll_interval_seconds, CAST(@premium_interval AS int))
              ELSE e.poll_interval_seconds
          END) || ' seconds'
          )::interval <= now()
  )
ORDER BY e.last_polled_at ASC NULLS FIRST;
