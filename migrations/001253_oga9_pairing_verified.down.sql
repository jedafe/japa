BEGIN;
ALTER TABLE community_organisations DROP COLUMN pairing_verified_at;
COMMIT;
