-- Security-scan probes — each feeds one scan result when its threshold
-- trips (settings-driven thresholds stay Go-side).

-- name: CountRecentFailedLogins :one
SELECT COUNT(*)
FROM audit_logs
WHERE action_type = 'auth.login_failed'
  AND created_at >= @since;

-- name: CountSLABreaches :one
SELECT COUNT(*)
FROM tickets
WHERE sla_breach_at IS NOT NULL
  AND sla_breach_at < now()
  AND status NOT IN ('resolved', 'closed');

-- name: CountStaleRefreshTokens :one
SELECT COUNT(*)
FROM refresh_tokens
WHERE created_at < now() - interval '30 days'
  AND revoked_at IS NULL;

-- name: CountUnverifiedUsers :one
SELECT COUNT(*)
FROM users
WHERE email_verified_at IS NULL
  AND created_at < now() - interval '7 days';

-- name: GetPasswordMinLengthSetting :one
SELECT CAST(COALESCE(
	(SELECT value::int FROM system_settings WHERE key = 'auth.password.min_length'),
	8
) AS int) AS min_length;

-- name: CountNeverExpiringAPIKeys :one
SELECT COUNT(*)
FROM api_keys
WHERE status = 'active'
  AND expires_at IS NULL;
