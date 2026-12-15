-- Backfill is data repair, not schema: down is a no-op. Restoring jsonb
-- 'null' literals would only re-break the downstream consumers the up
-- migration fixed; the normalization is lossless either way.
SELECT 1;
