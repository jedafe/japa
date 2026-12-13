-- Referral program singleton + referral rows (§ referral)

-- name: GetReferralProgram :one
SELECT id, referrer_reward_cents, referee_reward_cents,
       max_referrals, cookie_days, is_active, description, created_at, updated_at
FROM referral_programs;

-- name: SeedReferralProgram :one
INSERT INTO referral_programs DEFAULT VALUES
ON CONFLICT DO NOTHING
RETURNING id, referrer_reward_cents, referee_reward_cents,
          max_referrals, cookie_days, is_active, description, created_at, updated_at;

-- name: UpdateReferralProgram :one
UPDATE referral_programs
SET referrer_reward_cents = @referrer_reward_cents, referee_reward_cents = @referee_reward_cents,
    max_referrals = @max_referrals, cookie_days = @cookie_days, is_active = @is_active,
    description = @description, updated_at = now()
RETURNING id, referrer_reward_cents, referee_reward_cents,
          max_referrals, cookie_days, is_active, description, created_at, updated_at;

-- name: ListReferralsWithUsers :many
SELECT r.id, r.referrer_id, r.referee_id, r.referral_code, r.status, r.reward_paid_at, r.created_at,
       ru.username AS referrer_username, rp.display_name AS referrer_display_name,
       reu.username AS referee_username, rep.display_name AS referee_display_name
FROM referrals r
LEFT JOIN users ru ON ru.id = r.referrer_id
LEFT JOIN user_profiles rp ON rp.user_id = r.referrer_id
LEFT JOIN users reu ON reu.id = r.referee_id
LEFT JOIN user_profiles rep ON rep.user_id = r.referee_id
ORDER BY r.created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;


-- name: GetReferralRowByID :one
SELECT id, referrer_id, referee_id, referral_code, status, reward_paid_at, created_at
FROM referrals
WHERE id = @id;

-- name: RejectReferralByID :execrows
UPDATE referrals
SET status = 'rejected'
WHERE id = @id;
