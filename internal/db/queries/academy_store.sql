-- Academy store leftovers (§60, ADR-060)

-- name: SearchPublishedAcademyTracks :many
SELECT id, title, slug, description, difficulty, cover_media_id,
       is_published, sort_order, created_at, updated_at,
       instructor_id, price_kobo, currency, is_published_to_academy,
       category, language, total_enrolled, subscription_eligible
FROM academy_tracks
WHERE is_published = true
 AND (instructor_id IS NULL OR is_published_to_academy = true)
 AND (title ILIKE '%' || CAST(@query AS text) || '%' OR slug ILIKE '%' || CAST(@query AS text) || '%')
ORDER BY sort_order ASC, created_at DESC
LIMIT @limit_rows;

-- name: DeleteAcademyTrackRows :execrows
DELETE FROM academy_tracks WHERE id = @id;

-- name: SetAcademyTrackPublished :execrows
UPDATE academy_tracks
SET is_published = @is_published, updated_at = now()
WHERE id = @id;

-- name: DeleteAcademyModuleRows :execrows
DELETE FROM academy_modules WHERE id = @id;

-- name: DeleteAcademyLessonRows :execrows
DELETE FROM academy_lessons WHERE id = @id;

-- name: GetActiveSubscriptionPlan :one
SELECT plan FROM subscriptions
WHERE user_id = @user_id AND status = 'active' AND current_period_end > now()
ORDER BY created_at DESC LIMIT 1;

-- name: GetSubscriptionPlanIDBySlug :one
SELECT id FROM subscription_plans
WHERE slug = @slug;

-- name: CountAcademyPlanTracks :one
SELECT count(*) FROM academy_subscription_plan_tracks
WHERE plan_id = @plan_id;

-- name: IsTrackInSubscriptionPlan :one
SELECT 1 FROM academy_subscription_plan_tracks
WHERE plan_id = @plan_id AND track_id = @track_id
LIMIT 1;
