-- Narrowing back is lossy for rows written while the column was wide, but
-- mirrors the pre-001277 contract.
ALTER TABLE comparison_values ALTER COLUMN value_rating TYPE numeric(12,2);
