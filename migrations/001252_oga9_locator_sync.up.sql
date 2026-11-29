-- 001252_oga9_locator_sync.up.sql
-- ADR-141 phase 1: OGA9 federation bookkeeping for the community locator.
-- Sync ownership columns on community_organisations (native rows untouched —
-- every new column is nullable or defaulted), the per-org pairing credential
-- reference (the secret itself lives in the platform secrets manager, never
-- in the database), and the push-receipt log mirroring the verify→persist→
-- enqueue intake shape. origin_community relaxes to nullable — OGA9 does not
-- model diaspora origin (§101 sync data-mapping contract, 2026-11-29).

BEGIN;

ALTER TABLE community_organisations
    ADD COLUMN sync_source text NOT NULL DEFAULT 'native'
        CHECK (sync_source IN ('native', 'oga9')),
    ADD COLUMN oga9_org_id uuid,
    ADD COLUMN oga9_slug text,
    ADD COLUMN sync_meta jsonb NOT NULL DEFAULT '{}',
    ADD COLUMN last_synced_at timestamptz,
    ADD COLUMN sync_missing_count int NOT NULL DEFAULT 0,
    ADD COLUMN pairing_credential_ref text;

-- Dedupe/upsert key — one locator row per OGA9 org, and the ping-side lookup
-- path (payload carries org_id, never the row id).
CREATE UNIQUE INDEX idx_community_orgs_oga9_org_id
    ON community_organisations (oga9_org_id)
    WHERE oga9_org_id IS NOT NULL;

-- The reconcile sweep's scan: synced rows still expected in the directory.
CREATE INDEX idx_community_orgs_sync_source
    ON community_organisations (sync_source, status)
    WHERE sync_source = 'oga9';

-- OGA9 carries no origin-community concept; synced rows stay NULL until/unless
-- the taxonomy question is revisited (§101 contract — never guess data).
ALTER TABLE community_organisations
    ALTER COLUMN origin_community DROP NOT NULL;

-- Push receipts — verify→persist→enqueue→200, same shape as payment/webhook
-- intake. bearer_ok records the verification outcome even for rejections
-- (bad actors probing the endpoint are visible, never silent).
CREATE TABLE oga9_sync_receipts (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    oga9_org_id     uuid,                -- payload-claimed org, unverified
    paired_org_id   uuid,                -- community_organisations row the bearer matched (NULL = rejected)
    raw             jsonb NOT NULL,
    bearer_ok       boolean NOT NULL,
    processed_at    timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now()
);

COMMIT;
