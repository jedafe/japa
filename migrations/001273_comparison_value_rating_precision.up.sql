-- 001273_comparison_value_rating_precision.up.sql
-- comparison_values.value_rating backs rating, number, and currency
-- dimensions. The original numeric(3,2) precision only fits values up to
-- 9.99, so real currency/number cells (tuition, rent, salaries, prices)
-- failed with numeric field overflow. §30 defines the slot as DECIMAL
-- without a rating-only bound; widen it for the numeric comparison types it
-- actually serves.

BEGIN;

ALTER TABLE comparison_values
  ALTER COLUMN value_rating TYPE numeric(12,2);

COMMIT;
