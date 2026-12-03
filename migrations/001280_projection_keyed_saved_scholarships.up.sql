-- Projection-keyed saved scholarships (Section 73 amendment, ADR-076/112).
-- Intelligence can publish scholarship projection rows before the Studio has
-- created their optional editorial contents row. Make scholarships.id the
-- canonical saved-tracker target while retaining guide_id for legacy rows and
-- backward-compatible reads.

BEGIN;

ALTER TABLE saved_scholarships
    ADD COLUMN scholarship_id uuid;

-- Existing rows were guide-keyed. Backfill the canonical projection target
-- where the guide has one. Rows whose guide predates projection sync may
-- legitimately remain guide-only; the target-present CHECK below permits that
-- compatibility state.
UPDATE saved_scholarships ss
SET scholarship_id = s.id
FROM scholarships s
WHERE ss.scholarship_id IS NULL
  AND s.guide_id = ss.guide_id;

ALTER TABLE saved_scholarships
    ALTER COLUMN guide_id DROP NOT NULL;

ALTER TABLE saved_scholarships
    ADD CONSTRAINT saved_scholarships_scholarship_id_fkey
    FOREIGN KEY (scholarship_id) REFERENCES scholarships(id) ON DELETE CASCADE;

ALTER TABLE saved_scholarships
    ADD CONSTRAINT saved_scholarships_target_present
    CHECK (guide_id IS NOT NULL OR scholarship_id IS NOT NULL);

-- Postgres unique constraints treat NULLs as distinct, so the legacy
-- (user_id, guide_id) constraint cannot dedupe projection-only rows. This
-- partial unique index is the canonical dedupe guard for new writes.
CREATE UNIQUE INDEX idx_saved_scholarships_user_scholarship
    ON saved_scholarships (user_id, scholarship_id)
    WHERE scholarship_id IS NOT NULL;

CREATE INDEX idx_saved_scholarships_scholarship
    ON saved_scholarships (scholarship_id);

COMMIT;
