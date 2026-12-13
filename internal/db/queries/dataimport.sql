-- Data-import row writes. The import pipeline constructed INSERTs as
-- query+args tuples executed a few lines later; the shapes are compile-time
-- constant per type, with the create/upsert mode fork unrolled into two
-- queries for users. Username/title resolution subselects and the
-- COALESCE(NULLIF(...)) default chains carry over verbatim.

-- name: ImportUserCreate :exec
INSERT INTO users (username, email, profile_type, status, password_hash)
VALUES (@username, @email, COALESCE(NULLIF(@profile_type::text, ''), 'regular'), COALESCE(NULLIF(@status::text, ''), 'active'), @password_hash)
ON CONFLICT DO NOTHING;

-- name: ImportUserUpsert :exec
INSERT INTO users (username, email, profile_type, status, password_hash)
VALUES (@username, @email, COALESCE(NULLIF(@profile_type::text, ''), 'regular'), COALESCE(NULLIF(@status::text, ''), 'active'), @password_hash)
ON CONFLICT (username) DO UPDATE SET email = EXCLUDED.email, profile_type = EXCLUDED.profile_type, status = EXCLUDED.status, updated_at = now();

-- name: ImportPost :exec
INSERT INTO contents (author_id, content_type, title, body, status, visibility, slug, canonical_url, content_hash)
SELECT u.id, COALESCE(NULLIF(@content_type::text, ''), 'blog_post'), @title, @body, COALESCE(NULLIF(@status::text, ''), 'draft'), COALESCE(NULLIF(@visibility::text, ''), 'public'), @slug, @canonical_url, @content_hash
FROM users u WHERE u.username = @author_username
ON CONFLICT DO NOTHING;

-- name: ImportComment :exec
INSERT INTO comments (content_id, author_user_id, body)
SELECT c.id, u.id, @body_doc::jsonb
FROM contents c, users u
WHERE c.title = @content_title AND u.username = @author_username
ON CONFLICT DO NOTHING;

-- name: ImportOrder :exec
INSERT INTO payments (user_id, provider, purpose_type, amount, currency, status)
SELECT u.id, COALESCE(NULLIF(@provider::text, ''), 'manual_transfer'), COALESCE(NULLIF(@purpose_type::text, ''), 'donation'), @amount, COALESCE(NULLIF(@currency::text, ''), 'NGN'), COALESCE(NULLIF(@status::text, ''), 'pending')
FROM users u WHERE u.username = @buyer_username
ON CONFLICT DO NOTHING;

-- name: ImportPlatformEvent :exec
INSERT INTO platform_events (event_type, entity_type, entity_id)
VALUES (@event_type, @entity_type, @entity_id)
ON CONFLICT DO NOTHING;

-- name: ImportModerationReport :exec
INSERT INTO content_reports (reporter_user_id, entity_type, entity_id, reason, status)
SELECT u.id, @entity_type, @entity_id, @reason, COALESCE(NULLIF(@status::text, ''), 'pending')
FROM users u WHERE u.username = @reporter_username
ON CONFLICT DO NOTHING;

-- name: ImportLookupUserID :one
SELECT id FROM users WHERE username = @username;

-- name: ImportWalletBalanceTail :one
SELECT resulting_balance FROM wallet_ledger WHERE user_id = @user_id AND ledger_type = 'points' ORDER BY seq DESC LIMIT 1;

-- name: ImportCreditsBalanceTail :one
SELECT resulting_balance FROM credits_ledger WHERE user_id = @user_id ORDER BY seq DESC LIMIT 1;

-- name: ImportCreditsLedgerRow :exec
INSERT INTO credits_ledger (user_id, operation, amount, resulting_balance, source, reason)
VALUES (@user_id, @operation, @amount, @resulting_balance, @source, @reason)
ON CONFLICT DO NOTHING;

-- name: ImportWalletLedgerRow :exec
INSERT INTO wallet_ledger (user_id, ledger_type, operation, amount, resulting_balance, source, reason)
VALUES (@user_id, 'points', @operation, @amount, @resulting_balance, @source, @reason)
ON CONFLICT DO NOTHING;
