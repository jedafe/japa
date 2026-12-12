-- campaigns.sql — Content Campaign queries (Section 104, ADR-104).
-- Covers campaign and campaign item CRUD, status transitions, and the
-- active persona pool lookups used during planning.
-- Ref: docs/superpowers/specs/2026-08-24-content-campaigns-design.md

-- =====================================================================
-- Campaigns
-- =====================================================================

-- name: CreateContentCampaign :one
INSERT INTO content_campaigns (name, prompt, status, content_type, requested_count, persona_pool, auto_provision_personas, auto_assign, target_space_id, target_tags, plan_json, created_by) VALUES (@name, @prompt, @status, sqlc.narg(content_type), @requested_count, sqlc.narg(persona_pool), @auto_provision_personas, @auto_assign, sqlc.narg(target_space_id), sqlc.narg(target_tags), sqlc.narg(plan_json), @created_by)
RETURNING *;

-- name: GetContentCampaign :one
SELECT * FROM content_campaigns
WHERE id = @id;

-- name: ListContentCampaigns :many
SELECT * FROM content_campaigns
WHERE (@status::text = '' OR status = @status)
ORDER BY created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountContentCampaigns :one
SELECT count(*) FROM content_campaigns
WHERE (@status::text = '' OR status = @status);

-- name: UpdateContentCampaignStatus :one
UPDATE content_campaigns
SET status = @status,
 plan_json = COALESCE(sqlc.narg(plan_json), plan_json),
 updated_at = now()
WHERE id = @id
RETURNING *;

-- name: TransitionContentCampaignStatus :one
-- Atomic conditional status transition (§104 Concurrency): updates the row
-- only when it is still in expected_status — zero rows (sqlc/pgx ErrNoRows)
-- means a concurrent or repeated transition already claimed it.
UPDATE content_campaigns
SET status = @new_status,
 updated_at = now()
WHERE id = @id
  AND status = @expected_status
RETURNING *;

-- =====================================================================
-- Campaign items
-- =====================================================================

-- name: CreateContentCampaignItem :one
INSERT INTO content_campaign_items (campaign_id, sort_order, persona_id, content_type, topic_prompt, title, target_space_id, target_tags, status) VALUES (@campaign_id, @sort_order, @persona_id, @content_type, @topic_prompt, sqlc.narg(title), sqlc.narg(target_space_id), sqlc.narg(target_tags), 'planned')
RETURNING *;

-- name: GetContentCampaignItem :one
SELECT * FROM content_campaign_items
WHERE id = @id;

-- name: GetContentCampaignItemByStudioJob :one
SELECT * FROM content_campaign_items
WHERE studio_job_id = @studio_job_id;

-- name: GetContentCampaignItemByReviewID :one
SELECT * FROM content_campaign_items
WHERE review_id = @review_id;

-- name: ListContentCampaignItemsByCampaign :many
SELECT * FROM content_campaign_items
WHERE campaign_id = @campaign_id
ORDER BY sort_order, created_at;

-- name: UpdateContentCampaignItem :one
UPDATE content_campaign_items
SET status = @status,
 studio_job_id = COALESCE(sqlc.narg(studio_job_id), studio_job_id),
 content_id = COALESCE(sqlc.narg(content_id), content_id),
 review_id = COALESCE(sqlc.narg(review_id), review_id),
 error_message = sqlc.narg(error_message)
WHERE id = @id
RETURNING *;

-- =====================================================================
-- Active persona pool used for planning and validation
-- =====================================================================

-- name: ListContentCampaignActivePersonas :many
SELECT ap.id, COALESCE(up.display_name, u.public_username, u.username, '') AS profile_name, COALESCE(ap.voice_prompt, pv.voice_prompt, '') AS voice_prompt
FROM ai_personas ap
JOIN users u ON u.id = ap.user_id
LEFT JOIN user_profiles up ON up.user_id = ap.user_id
LEFT JOIN persona_voices pv ON pv.id = ap.voice_id
WHERE ap.status = 'active'
ORDER BY COALESCE(up.display_name, u.username, '');

-- name: ListContentCampaignActivePersonasByIDs :many
SELECT ap.id, COALESCE(up.display_name, u.public_username, u.username, '') AS profile_name, COALESCE(ap.voice_prompt, pv.voice_prompt, '') AS voice_prompt
FROM ai_personas ap
JOIN users u ON u.id = ap.user_id
LEFT JOIN user_profiles up ON up.user_id = ap.user_id
LEFT JOIN persona_voices pv ON pv.id = ap.voice_id
WHERE ap.status = 'active'
 AND ap.id = ANY(@ids::uuid[])
ORDER BY COALESCE(up.display_name, u.username, '');

-- name: SyncContentCampaignItemFromGeneration :execrows
-- Generation-outcome sync (ADR-076 cancellation amendment). One generation
-- cycle legitimately syncs a SEQUENCE — queued → draft_ready → in_review
-- (or published) — so the guard cannot be status='queued'. What must never
-- happen is regression of a terminal or operator-cancelled item: cancel
-- marks items 'failed' while generation is mid-flight, and the in-flight
-- completion would otherwise overwrite the operator's decision (cancelled
-- content could even publish). Retry is unaffected — it resets the item to
-- 'queued' before regeneration, re-entering the writable states. 0 rows
-- means the item is terminal or cancelled and the write must not land.
UPDATE content_campaign_items
SET status = @status,
 content_id = COALESCE(sqlc.narg(content_id), content_id),
 review_id = COALESCE(sqlc.narg(review_id), review_id),
 error_message = sqlc.narg(error_message)
WHERE id = @id AND status NOT IN ('in_review', 'approved', 'published', 'rejected', 'failed');
