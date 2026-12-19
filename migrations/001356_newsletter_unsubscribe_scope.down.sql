-- 001356 down: revert scope-aware unsubscribe tokens.
--
-- Scoped redemptions already persisted their effects as subscriber-flag
-- state on newsletter_subscribers — dropping the column loses no data
-- beyond in-flight token scope (which degrades to the pre-change global
-- unsubscribe semantic, the safe direction).

ALTER TABLE newsletter_unsubscribe_tokens DROP CONSTRAINT IF EXISTS newsletter_unsubscribe_tokens_scope_check;
ALTER TABLE newsletter_unsubscribe_tokens DROP COLUMN IF EXISTS scope;

-- End of migration.
