-- 001356: Scope-aware one-click unsubscribe tokens (§62, email-audit E-23).
--
-- Adds a scope column to newsletter_unsubscribe_tokens stamped at minting
-- time from the stream that mailed the recipient — campaign sends mint
-- 'campaign', weekly digest and community digest editions mint 'digest'.
-- Redemption flips only that stream's flag instead of the global status;
-- the legacy 'all' default preserves pre-change semantics for in-flight
-- tokens (they age out within the 90-day token GC window).

ALTER TABLE newsletter_unsubscribe_tokens
    ADD COLUMN IF NOT EXISTS scope text NOT NULL DEFAULT 'all';
ALTER TABLE newsletter_unsubscribe_tokens DROP CONSTRAINT IF EXISTS newsletter_unsubscribe_tokens_scope_check;
ALTER TABLE newsletter_unsubscribe_tokens
    ADD CONSTRAINT newsletter_unsubscribe_tokens_scope_check
    CHECK (scope IN ('all','digest','campaign'));

-- End of migration.
