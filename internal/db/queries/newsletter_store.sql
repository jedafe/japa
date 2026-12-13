-- Newsletter service helpers (§62, ADR-080)

-- name: GetNewsletterSubscriberByID :one
SELECT id, email, user_id, status, digest_enabled, campaign_enabled,
       subscribed_at, unsubscribed_at, source, created_at
FROM newsletter_subscribers
WHERE id = @id;

-- name: DeleteNewsletterSubscriber :execrows
DELETE FROM newsletter_subscribers
WHERE id = @id;

-- name: GetNewsletterCampaignByID :one
SELECT id, name, subject, html, preview_text, body, segment, segment_id,
       status, scheduled_at, sent_at, recipient_count, open_count, click_count,
       created_by, created_at, updated_at
FROM newsletter_campaigns
WHERE id = @id;

-- name: DeleteNewsletterCampaign :execrows
-- Refuses in-flight sends — deleting mid-send would orphan the running
-- task and cascade-drop the send_state audit trail.
DELETE FROM newsletter_campaigns
WHERE id = @id AND status != 'sending';

-- name: ClearNewsletterCampaignSchedule :exec
UPDATE newsletter_campaigns SET scheduled_at = NULL WHERE id = @id;

-- name: GetNewsletterUserEmail :one
SELECT email FROM users WHERE id = @id;

-- name: LinkNewsletterSubscriberToUser :exec
UPDATE newsletter_subscribers SET user_id = @user_id WHERE id = @id AND user_id IS NULL;

-- name: AdminListNewsletterCampaigns :many
SELECT id, name, subject, html, status, sent_at, created_at, updated_at,
        preview_text, body, segment, segment_id, scheduled_at, recipient_count,
        open_count, click_count, created_by, send_id
FROM newsletter_campaigns
WHERE (@status::text = '' OR status = @status)
  AND (@search::text = '' OR name ILIKE '%' || @search || '%' OR subject ILIKE '%' || @search || '%')
ORDER BY created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: AdminCountNewsletterCampaigns :one
SELECT COUNT(*) FROM newsletter_campaigns
WHERE (@status::text = '' OR status = @status)
  AND (@search::text = '' OR name ILIKE '%' || @search || '%' OR subject ILIKE '%' || @search || '%');
