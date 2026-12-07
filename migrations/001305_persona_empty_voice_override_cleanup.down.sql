-- Data repair is irreversible: rows that were already NULL cannot be
-- distinguished from rows whose empty override was cleared by the up migration.
-- Intentionally no-op (same irreversible data-repair pattern as prior cleanup migrations).
SELECT 1;
