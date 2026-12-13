-- Visa timeline user-data store + processing stats (§83, ADR-091)

-- name: CreateVisaTimeline :one
INSERT INTO visa_timelines (
    user_id, origin_space_id, destination_space_id,
    visa_category, consulate, application_method, outcome, is_shared
) VALUES (@user_id, @origin_space_id, @destination_space_id,
    @visa_category, @consulate, @application_method, @outcome, @is_shared)
RETURNING id, user_id, origin_space_id, destination_space_id,
    visa_category, consulate, application_method, outcome, is_shared,
    anonymised_at, created_at, updated_at, deleted_at;

-- name: GetVisaTimeline :one
SELECT id, user_id, origin_space_id, destination_space_id,
       visa_category, consulate, application_method, outcome, is_shared,
       anonymised_at, created_at, updated_at, deleted_at
FROM visa_timelines
WHERE id = @id AND deleted_at IS NULL;

-- name: ListUserVisaTimelines :many
SELECT t.id, t.user_id, t.origin_space_id, t.destination_space_id,
       t.visa_category, t.consulate, t.application_method, t.outcome, t.is_shared,
       t.anonymised_at, t.created_at, t.updated_at, t.deleted_at,
       COALESCE(ms.milestones, '[]'::json) AS milestones
FROM visa_timelines t
LEFT JOIN LATERAL (
    SELECT json_agg(json_build_object(
        'id', m.id,
        'timeline_id', m.timeline_id,
        'milestone_type', m.milestone_type,
        'occurred_at', m.occurred_at,
        'notes', m.notes,
        'created_at', m.created_at
    ) ORDER BY m.occurred_at ASC) AS milestones
    FROM visa_timeline_milestones m
    WHERE m.timeline_id = t.id
) ms ON TRUE
WHERE t.user_id = @user_id AND t.deleted_at IS NULL
ORDER BY t.created_at DESC;

-- name: UpdateVisaTimeline :execrows
-- anonymised_at stamps only when this write explicitly enables sharing —
-- the stamp_anonymised flag is computed in Go from the input pointer.
UPDATE visa_timelines
SET outcome = COALESCE(sqlc.narg(outcome), outcome),
    is_shared = COALESCE(sqlc.narg(is_shared), is_shared),
    anonymised_at = CASE WHEN CAST(@stamp_anonymised AS bool) THEN now() ELSE anonymised_at END,
    consulate = COALESCE(sqlc.narg(consulate), consulate),
    application_method = COALESCE(sqlc.narg(application_method), application_method),
    updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: DeleteVisaTimeline :execrows
UPDATE visa_timelines
SET deleted_at = now(), updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: HardDeleteVisaTimeline :execrows
DELETE FROM visa_timelines
WHERE id = @id;

-- name: AddVisaMilestone :one
INSERT INTO visa_timeline_milestones (timeline_id, milestone_type, occurred_at, notes)
VALUES (@timeline_id, @milestone_type, @occurred_at, @notes)
RETURNING id, timeline_id, milestone_type, occurred_at, notes, created_at;

-- name: UpdateVisaMilestone :execrows
UPDATE visa_timeline_milestones
SET milestone_type = COALESCE(sqlc.narg(milestone_type), milestone_type),
    occurred_at = COALESCE(sqlc.narg(occurred_at), occurred_at),
    notes = COALESCE(sqlc.narg(notes), notes)
WHERE id = @id;

-- name: ListVisaMilestones :many
SELECT id, timeline_id, milestone_type, occurred_at, notes, created_at
FROM visa_timeline_milestones
WHERE timeline_id = @timeline_id
ORDER BY occurred_at ASC;

-- name: ListVisaProcessingStats :many
SELECT id, origin_space_id, destination_space_id, visa_category,
       consulate, period_start, sample_count, avg_days, median_days,
       p10_days, p90_days, refreshed_at
FROM visa_processing_stats
WHERE (@origin_space::uuid IS NULL OR origin_space_id = @origin_space)
  AND (@dest_space::uuid IS NULL OR destination_space_id = @dest_space)
  AND (@visa_category::text = '' OR visa_category = @visa_category)
  AND (@consulate::text = '' OR consulate = @consulate)
  AND (CAST(@months AS int) = 0 OR period_start >= now() - make_interval(months => CAST(@months AS int4)))
ORDER BY period_start DESC;

-- name: ListVisaProcessingTrend :many
SELECT period_start, sample_count, avg_days, median_days
FROM visa_processing_stats
WHERE (@dest_space::uuid IS NULL OR destination_space_id = @dest_space)
  AND (@visa_category::text = '' OR visa_category = @visa_category)
  AND (@consulate::text = '' OR consulate = @consulate)
  AND period_start >= now() - make_interval(months => CAST(@months AS int4))
ORDER BY period_start ASC;

-- name: AdminListVisaTimelines :many
SELECT t.id, t.user_id, t.origin_space_id, t.destination_space_id,
       t.visa_category, t.consulate, t.application_method, t.outcome, t.is_shared,
       t.anonymised_at, t.created_at, t.updated_at, t.deleted_at,
       COALESCE(ms.milestones, '[]'::json) AS milestones
FROM visa_timelines t
LEFT JOIN LATERAL (
    SELECT json_agg(json_build_object(
        'id', m.id,
        'timeline_id', m.timeline_id,
        'milestone_type', m.milestone_type,
        'occurred_at', m.occurred_at,
        'notes', m.notes,
        'created_at', m.created_at
    ) ORDER BY m.occurred_at ASC) AS milestones
    FROM visa_timeline_milestones m
    WHERE m.timeline_id = t.id
) ms ON TRUE
WHERE (@deleted_mode::text = 'only' AND t.deleted_at IS NOT NULL
       OR @deleted_mode::text = 'all'
       OR (@deleted_mode::text = '' OR @deleted_mode IS NULL) AND t.deleted_at IS NULL)
  AND (@user_id::uuid IS NULL OR t.user_id = @user_id)
  AND (@dest_space::uuid IS NULL OR t.destination_space_id = @dest_space)
  AND (@visa_category::text = '' OR t.visa_category = @visa_category)
  AND (@outcome::text = '' OR t.outcome = @outcome)
ORDER BY
  CASE WHEN @sort_key = 'created_at' AND @sort_dir = 'asc' THEN t.created_at END ASC,
  CASE WHEN @sort_key = 'created_at' AND @sort_dir <> 'asc' THEN t.created_at END DESC,
  CASE WHEN @sort_key = 'updated_at' AND @sort_dir = 'asc' THEN t.updated_at END ASC,
  CASE WHEN @sort_key = 'updated_at' AND @sort_dir <> 'asc' THEN t.updated_at END DESC,
  CASE WHEN @sort_key = 'visa_category' AND @sort_dir = 'asc' THEN t.visa_category END ASC,
  CASE WHEN @sort_key = 'visa_category' AND @sort_dir <> 'asc' THEN t.visa_category END DESC,
  CASE WHEN @sort_key = 'outcome' AND @sort_dir = 'asc' THEN t.outcome END ASC,
  CASE WHEN @sort_key = 'outcome' AND @sort_dir <> 'asc' THEN t.outcome END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountAdminVisaTimelines :one
SELECT COUNT(*) FROM visa_timelines t
WHERE (@deleted_mode::text = 'only' AND t.deleted_at IS NOT NULL
       OR @deleted_mode::text = 'all'
       OR (@deleted_mode::text = '' OR @deleted_mode IS NULL) AND t.deleted_at IS NULL)
  AND (@user_id::uuid IS NULL OR t.user_id = @user_id)
  AND (@dest_space::uuid IS NULL OR t.destination_space_id = @dest_space)
  AND (@visa_category::text = '' OR t.visa_category = @visa_category)
  AND (@outcome::text = '' OR t.outcome = @outcome);

-- name: RefreshVisaProcessingStats :execrows
WITH spans AS (
    SELECT
        t.origin_space_id,
        t.destination_space_id,
        t.visa_category,
        t.consulate,
        date_trunc('month', dec_m.occurred_at)::date AS period_start,
        (dec_m.occurred_at - first_m.first_occurred)::numeric AS days_span
    FROM visa_timelines t
    JOIN LATERAL (
        SELECT occurred_at AS first_occurred
        FROM visa_timeline_milestones m
        WHERE m.timeline_id = t.id
          AND m.milestone_type IN ('applied')
        ORDER BY occurred_at ASC
        LIMIT 1
    ) first_m ON TRUE
    JOIN LATERAL (
        SELECT occurred_at
        FROM visa_timeline_milestones m
        WHERE m.timeline_id = t.id
          AND m.milestone_type IN ('decision', 'visa_issued')
        ORDER BY occurred_at DESC
        LIMIT 1
    ) dec_m ON TRUE
    WHERE t.is_shared = TRUE
      AND t.deleted_at IS NULL
      AND t.outcome IN ('approved', 'refused', 'withdrawn')
),
buckets AS (
    SELECT
        origin_space_id,
        destination_space_id,
        visa_category,
        consulate,
        period_start,
        COUNT(*) AS sample_count,
        AVG(days_span)::numeric(6,1) AS avg_days,
        PERCENTILE_CONT(0.5)  WITHIN GROUP (ORDER BY days_span)::numeric(6,1) AS median_days,
        PERCENTILE_CONT(0.10) WITHIN GROUP (ORDER BY days_span)::numeric(6,1) AS p10_days,
        PERCENTILE_CONT(0.90) WITHIN GROUP (ORDER BY days_span)::numeric(6,1) AS p90_days
    FROM spans
GROUP BY  origin_space_id, destination_space_id, visa_category, consulate, period_start
)
INSERT INTO visa_processing_stats (
    origin_space_id, destination_space_id, visa_category,
    consulate, period_start, sample_count, avg_days, median_days,
    p10_days, p90_days, refreshed_at
)
SELECT
    origin_space_id, destination_space_id, visa_category,
    consulate, period_start, sample_count, avg_days, median_days,
    p10_days, p90_days, now()
FROM buckets
ON CONFLICT (origin_space_id, destination_space_id, visa_category, consulate, period_start)
DO UPDATE SET
    sample_count = EXCLUDED.sample_count,
    avg_days = EXCLUDED.avg_days,
    median_days = EXCLUDED.median_days,
    p10_days = EXCLUDED.p10_days,
    p90_days = EXCLUDED.p90_days,
    refreshed_at = EXCLUDED.refreshed_at;

-- name: InProgressVisaTimelineOwners :many
SELECT DISTINCT t.user_id
FROM visa_timelines t
WHERE t.deleted_at IS NULL
  AND t.user_id IS NOT NULL
  AND t.outcome = 'pending'
  AND t.updated_at < now() - interval '7 days'
  AND NOT EXISTS (
      SELECT 1 FROM visa_timeline_milestones m
      WHERE m.timeline_id = t.id
        AND m.milestone_type IN ('decision', 'visa_issued')
  );

-- name: VisaUserAccountAge :one
SELECT created_at FROM users WHERE id = @id;

-- name: InsertVisaSequenceAudit :exec
INSERT INTO audit_logs (actor_user_id, action_type, target_type, target_id, metadata) VALUES (@actor_user_id, @action_type, @target_type, @target_id, CAST(@metadata AS jsonb));

-- name: CreateVisaProcessingTime :one
INSERT INTO visa_processing_stats (
    origin_space_id, destination_space_id, visa_category,
    consulate, period_start, sample_count, avg_days, median_days,
    p10_days, p90_days, refreshed_at
) VALUES (@origin_space_id, @destination_space_id, @visa_category,
    @consulate, @period_start, @sample_count, @avg_days, @median_days,
    @p10_days, @p90_days, now())
RETURNING id, origin_space_id, destination_space_id, visa_category,
    consulate, period_start, sample_count, avg_days, median_days,
    p10_days, p90_days, refreshed_at;

-- name: UpdateVisaProcessingTime :one
UPDATE visa_processing_stats
SET origin_space_id = COALESCE(sqlc.narg(origin_space_id), origin_space_id),
    destination_space_id = COALESCE(sqlc.narg(destination_space_id), destination_space_id),
    visa_category = COALESCE(sqlc.narg(visa_category), visa_category),
    consulate = COALESCE(sqlc.narg(consulate), consulate),
    period_start = COALESCE(sqlc.narg(period_start), period_start),
    sample_count = COALESCE(sqlc.narg(sample_count), sample_count),
    avg_days = COALESCE(sqlc.narg(avg_days), avg_days),
    median_days = COALESCE(sqlc.narg(median_days), median_days),
    p10_days = COALESCE(sqlc.narg(p10_days), p10_days),
    p90_days = COALESCE(sqlc.narg(p90_days), p90_days),
    refreshed_at = now()
WHERE id = @id
RETURNING id, origin_space_id, destination_space_id, visa_category, consulate, period_start, sample_count, avg_days, median_days, p10_days, p90_days, refreshed_at;

-- name: GetVisaStatByID :one
SELECT id, origin_space_id, destination_space_id, visa_category,
       consulate, period_start, sample_count, avg_days, median_days,
       p10_days, p90_days, refreshed_at
FROM visa_processing_stats
WHERE id = @id;

-- name: DeleteVisaProcessingTime :execrows
DELETE FROM visa_processing_stats
WHERE id = @id;
