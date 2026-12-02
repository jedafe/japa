-- 001273_comparison_value_rating_precision.down.sql
-- Restore the original precision only when every stored value still fits.
-- Rows written after the widening may legitimately exceed numeric(3,2);
-- rolling back in that state would silently require data loss, so fail
-- explicitly instead.

DO $$
BEGIN
  IF EXISTS (
    SELECT 1
    FROM comparison_values
    WHERE value_rating IS NOT NULL
      AND (value_rating > 9.99 OR value_rating < -9.99)
  ) THEN
    RAISE EXCEPTION 'comparison_values.value_rating contains values that do not fit numeric(3,2); rollback would lose data';
  END IF;

  ALTER TABLE comparison_values
    ALTER COLUMN value_rating TYPE numeric(3,2);
END $$;
