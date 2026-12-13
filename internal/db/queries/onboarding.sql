-- name: GetOnboardingState :one
SELECT id, user_id, current_step, completed, step_data, tour_dismissed, tour_dismissals, created_at, updated_at
FROM onboarding_state
WHERE user_id = @user_id;

-- name: UpsertOnboardingState :exec
INSERT INTO onboarding_state (user_id, current_step, completed, step_data, tour_dismissed, tour_dismissals) VALUES (@user_id, @current_step, @completed, @step_data, @tour_dismissed, @tour_dismissals)

ON CONFLICT (user_id) DO UPDATE SET
 current_step = EXCLUDED.current_step,
 completed = EXCLUDED.completed,
 step_data = EXCLUDED.step_data,
 tour_dismissed = EXCLUDED.tour_dismissed,
 tour_dismissals = EXCLUDED.tour_dismissals,
 updated_at = now();

-- name: CompleteOnboarding :exec
UPDATE onboarding_state
SET completed = true, updated_at = now()
WHERE user_id = @user_id;

-- name: DismissTour :exec
-- Upserts so tour dismissal also works on surfaces (docs, academy) where the
-- user may never have run the main onboarding wizard and therefore has no
-- onboarding_state row yet. tour_dismissals is merged per-surface; the
-- legacy tour_dismissed flag is only set for the "main" surface.
INSERT INTO onboarding_state (user_id, tour_dismissed, tour_dismissals) VALUES (@user_id, @tour_dismissed, @tour_dismissals)

ON CONFLICT (user_id) DO UPDATE SET
 tour_dismissed = onboarding_state.tour_dismissed OR EXCLUDED.tour_dismissed,
 tour_dismissals = onboarding_state.tour_dismissals || EXCLUDED.tour_dismissals,
 updated_at = now();

-- name: AnonymizeOnboardingState :exec
-- GDPR erasure (ADR-014): clear step_data PII (name, current_location,
-- destination) during the anonymization phase. The row is retained (with
-- completed=true) until hard-delete cascade; only the PII jsonb is scrubbed.
UPDATE onboarding_state
SET step_data = '{}'::jsonb, completed = true, updated_at = now()
WHERE user_id = @user_id;

-- name: ListOnboardingTemplates :many
SELECT id, name, description, steps, is_active, is_system, created_at, updated_at
FROM onboarding_templates

ORDER BY created_at DESC;

-- name: GetOnboardingTemplate :one
SELECT id, name, description, steps, is_active, is_system, created_at, updated_at
FROM onboarding_templates
WHERE id = @id;

-- name: CreateOnboardingTemplate :one
INSERT INTO onboarding_templates (name, description, steps, is_active, is_system) VALUES (@name, @description, @steps, @is_active, @is_system)

RETURNING id, name, description, steps, is_active, is_system, created_at, updated_at;

-- name: UpdateOnboardingTemplate :exec
UPDATE onboarding_templates
SET name = @name, description = @description, steps = @steps, is_active = @is_active, updated_at = now()
WHERE id = @id;

-- name: DeleteOnboardingTemplate :exec
DELETE FROM onboarding_templates
WHERE id = @id;

-- name: ListOnboardingReminderCandidates :many
-- Active, non-completed onboarding users inside the reminder window who
-- haven't hit the send cap or the minimum interval, and who haven't opted
-- out of onboarding_reminder in-app notifications (§35 preferences).
-- The EXISTS gate respects the type's admin-facing enabled switch —
-- direct InsertNotification bypasses the dispatch path's own checks.
SELECT u.id
FROM users u
LEFT JOIN onboarding_state o ON o.user_id = u.id
WHERE u.status = 'active'
  AND EXISTS (
      SELECT 1 FROM notification_types nt
      WHERE nt.key = 'onboarding_reminder' AND nt.enabled
  )
  AND COALESCE(o.completed, false) = false
  AND u.created_at > now() - make_interval(days => @window_days::int)
  AND COALESCE(o.reminder_count, 0) < @max_count::int
  AND (o.last_reminder_at IS NULL
       OR o.last_reminder_at < now() - make_interval(hours => @min_interval_hours::int))
  AND NOT EXISTS (
      SELECT 1 FROM notification_preferences np
      WHERE np.user_id = u.id
        AND np.notification_type = 'onboarding_reminder'
        AND np.in_app = false
  )
ORDER BY u.created_at DESC
LIMIT @batch_limit::int;

-- name: MarkOnboardingReminded :execrows
-- Upserts so users with no onboarding_state row (never started the wizard)
-- are tracked too — same pattern as DismissTour. The WHERE guard on the
-- conflict path makes a concurrent/duplicate sweep a no-op: the interval
-- check is evaluated under the row lock, so overlapping sweep instances
-- can't double-mark (and therefore can't double-send).
INSERT INTO onboarding_state (user_id, reminder_count, last_reminder_at)
VALUES (@user_id, 1, now())
ON CONFLICT (user_id) DO UPDATE SET
    reminder_count = onboarding_state.reminder_count + 1,
    last_reminder_at = now(),
    updated_at = now()
WHERE onboarding_state.last_reminder_at IS NULL
   OR onboarding_state.last_reminder_at < now() - make_interval(hours => @min_interval_hours::int);

-- name: ListSpaceTypeSlugsByIDs :many
-- ADR-128: resolve the space_types.slug for a set of space IDs so the
-- onboarding recommendation assembly can demote types irrelevant to the
-- member's journey class (geo_personalization.intent_matrix
-- demote_space_types). One round-trip for the merged recommendation list.
SELECT s.id, COALESCE(st.slug, '')::text AS space_type_slug
FROM spaces s
LEFT JOIN space_types st ON st.id = s.space_type_id
WHERE s.id = ANY(@ids::uuid[]);

-- name: RecommendSpacesByTags :many
-- Each tag becomes a LIKE pattern matched against name or description —
-- logically identical to the per-tag parenthesized OR chain the dynamic
-- assembly emitted (unnest-EXISTS is the same disjunction). The empty-tags
-- case never reaches the query; the caller guards it.
SELECT s.id, s.name, s.slug, s.description
FROM spaces s
WHERE s.status = 'active'
  AND EXISTS (
      SELECT 1 FROM unnest(@patterns::text[]) AS p
      WHERE LOWER(s.name) LIKE p OR LOWER(s.description) LIKE p
  )
ORDER BY s.follower_count DESC
LIMIT 10;

-- name: ListPopularSpacesForOnboarding :many
SELECT s.id, s.name, s.slug
FROM spaces s
WHERE s.status = 'active'
ORDER BY s.follower_count DESC
LIMIT 6;

-- name: RecommendPopularUsers :many
SELECT u.id, u.username, up.display_name, up.avatar_url
FROM users u
LEFT JOIN user_profiles up ON up.user_id = u.id
LEFT JOIN user_privacy_settings ups ON ups.user_id = u.id
WHERE u.status = 'active'
  AND u.is_synthetic = false
  AND u.id <> @user_id
  AND COALESCE(ups.search_indexable, true) = true
ORDER BY u.follower_count DESC NULLS LAST, u.created_at DESC
LIMIT 8;
