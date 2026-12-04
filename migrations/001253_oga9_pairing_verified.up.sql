-- 001253_oga9_pairing_verified.up.sql
-- ADR-141 phase 2: pairing round-trip signal. pairing_verified_at is stamped
-- the first time a push verifies against the org's credential — proof the
-- admin completed the OGA9-side connector configuration (the ceremony's
-- round-trip requirement, §3).

BEGIN;

ALTER TABLE community_organisations
    ADD COLUMN pairing_verified_at timestamptz;

COMMIT;
