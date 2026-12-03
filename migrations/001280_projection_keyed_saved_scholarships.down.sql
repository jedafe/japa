-- Reverse 001280. Projection-only saves cannot be represented by the old
-- guide-keyed schema, so rows that cannot be mapped back to a guide are
-- removed before restoring the NOT NULL constraint.
BEGIN;

ALTER TABLE saved_scholarships
    DROP CONSTRAINT IF EXISTS saved_scholarships_target_present;

ALTER TABLE saved_scholarships
    DROP CONSTRAINT IF EXISTS saved_scholarships_scholarship_id_fkey;

DROP INDEX IF EXISTS idx_saved_scholarships_user_scholarship;
DROP INDEX IF EXISTS idx_saved_scholarships_scholarship;

UPDATE saved_scholarships ss
SET guide_id = s.guide_id
FROM scholarships s
WHERE ss.guide_id IS NULL
  AND ss.scholarship_id = s.id
  AND s.guide_id IS NOT NULL;

DELETE FROM saved_scholarships
WHERE guide_id IS NULL;

ALTER TABLE saved_scholarships
    ALTER COLUMN guide_id SET NOT NULL;

ALTER TABLE saved_scholarships
    DROP COLUMN IF EXISTS scholarship_id;

COMMIT;
