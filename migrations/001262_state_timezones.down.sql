-- Revert state-level timezones to NULL (entries keep their stored zone —
-- resolution falls back to country-level, restoring 001261 behavior).
UPDATE spaces SET timezone = NULL WHERE level = 'state';
