-- Restore the dead-but-deleted system_settings rows with their exact
-- pre-deletion values (jsonb literals preserved including type quirks).
INSERT INTO system_settings (key, value, is_public, updated_at) VALUES
    ('appointment_alert.min_poll_seconds', '300'::jsonb, false, NOW()),
    ('extensions.affiliate.enabled', 'true'::jsonb, false, NOW()),
    ('extensions.ai.enabled', 'true'::jsonb, false, NOW()),
    ('extensions.blog.enabled', 'true'::jsonb, false, NOW()),
    ('extensions.newsletter.enabled', 'true'::jsonb, false, NOW()),
    ('extensions.webhooks.enabled', 'true'::jsonb, false, NOW()),
    ('feature.affiliate_program', '"false"'::jsonb, false, NOW()),
    ('feature.dm', 'false'::jsonb, false, NOW()),
    ('geoip.anonymous_ip_enabled', '"true"'::jsonb, false, NOW()),
    ('stablecoin.tip_fee_bps', '500'::jsonb, false, NOW()),
    ('wallet.daily_withdrawal_limit', '100000'::jsonb, false, NOW()),
    ('wallet.monthly_withdrawal_limit', '1000000'::jsonb, false, NOW()),
    ('wallet.withdrawal_default_currency', '"USD"'::jsonb, false, NOW()),
    ('wallet.withdrawal_enabled', 'true'::jsonb, false, NOW())
ON CONFLICT (key) DO NOTHING;
