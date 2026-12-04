-- Remove dead system_settings rows: rename orphans, legacy feature-flag
-- residue, and never-implemented keys (audit reconciliation pass).
--
-- Group 1 — rename orphans (the semantic is live under a different key):
--   wallet.daily_withdrawal_limit      -> wallet.daily_withdrawal_cap_credits
--   wallet.withdrawal_default_currency -> wallet.default_currency
--   geoip.anonymous_ip_enabled         -> geoip.anonymous_ip
--   stablecoin.tip_fee_bps             -> tips.fee_percent / stablecoin.platform_share_bps
--
-- Group 2 — legacy feature-flag residue (feature_flags rows exist and are
-- the live mechanism; the system_settings extensions.* fallback is gone):
--   wallet.withdrawal_enabled          -> feature.withdraw
--   extensions.{affiliate,ai,blog,newsletter,webhooks}.enabled
--   feature.dm, feature.affiliate_program
--
-- Group 3 — never implemented (no consumer exists anywhere):
--   wallet.monthly_withdrawal_limit, appointment_alert.min_poll_seconds
--
-- The 8 per-tool *.subdomain / *.custom_domain rows (ADR-086 spec-first
-- seeds) are deliberately preserved per product decision.
DELETE FROM system_settings WHERE key IN (
    'wallet.daily_withdrawal_limit',
    'wallet.withdrawal_default_currency',
    'geoip.anonymous_ip_enabled',
    'stablecoin.tip_fee_bps',
    'wallet.withdrawal_enabled',
    'extensions.affiliate.enabled',
    'extensions.ai.enabled',
    'extensions.blog.enabled',
    'extensions.newsletter.enabled',
    'extensions.webhooks.enabled',
    'feature.dm',
    'feature.affiliate_program',
    'wallet.monthly_withdrawal_limit',
    'appointment_alert.min_poll_seconds'
);
