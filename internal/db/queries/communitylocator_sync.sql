-- Community locator OGA9 federation sync (ADR-141)

-- name: CountrySpaceIDByGeoCode :one
SELECT s.id FROM spaces s
JOIN space_types st ON st.id = s.space_type_id AND st.slug = 'country'
WHERE upper(s.geo_code) = @geo_code AND s.deleted_at IS NULL
LIMIT 1;

-- name: CitySpaceIDByName :one
SELECT s.id FROM spaces s
JOIN space_types st ON st.id = s.space_type_id AND st.slug = 'city'
JOIN space_parent_spaces spp ON spp.space_id = s.id AND spp.parent_space_id = @parent_space_id
WHERE lower(s.name) = lower(@name) AND s.deleted_at IS NULL
LIMIT 1;

-- name: UpsertSyncedOga9Org :exec
INSERT INTO community_organisations (
    name, slug, org_type, origin_community, destination_space_id, city_space_id,
    claim_status, is_verified, is_active, is_community_submitted, status,
    sync_source, oga9_org_id, oga9_slug, sync_meta, last_synced_at, sync_missing_count
) VALUES (
    @name, @slug, @org_type, NULL, @destination_space_id, @city_space_id,
    'unclaimed', false, true, false, 'published',
    'oga9', @oga9_org_id, @oga9_slug, @sync_meta, now(), 0
)
ON CONFLICT (oga9_org_id) WHERE oga9_org_id IS NOT NULL DO UPDATE SET
    name              = EXCLUDED.name,
    slug              = EXCLUDED.slug,
    org_type          = EXCLUDED.org_type,
    destination_space_id = EXCLUDED.destination_space_id,
    city_space_id     = EXCLUDED.city_space_id,
    oga9_slug         = EXCLUDED.oga9_slug,
    sync_meta         = EXCLUDED.sync_meta,
    last_synced_at    = now(),
    sync_missing_count = 0,
    updated_at        = now();

-- name: ListSyncedOga9Orgs :many
SELECT id, oga9_org_id, status, sync_missing_count
FROM community_organisations
WHERE sync_source = 'oga9' AND deleted_at IS NULL;

-- name: IncrementOga9OrgMissingCount :one
UPDATE community_organisations
SET sync_missing_count = sync_missing_count + 1, updated_at = now()
WHERE id = @id
RETURNING sync_missing_count;

-- name: ResetOga9OrgMissingCount :exec
UPDATE community_organisations
SET sync_missing_count = 0, updated_at = now()
WHERE id = @id;

-- name: ArchiveSyncedOga9Org :exec
UPDATE community_organisations
SET status = 'archived', updated_at = now()
WHERE id = @id;

-- name: GetSyncedOrgByOga9ID :one
SELECT id, oga9_org_id, COALESCE(oga9_slug, '') AS oga9_slug, status, sync_missing_count, COALESCE(pairing_credential_ref, '') AS pairing_credential_ref
FROM community_organisations
WHERE oga9_org_id = @oga9_org_id AND deleted_at IS NULL;

-- name: GetSyncedOrgByID :one
SELECT id, oga9_org_id, COALESCE(oga9_slug, '') AS oga9_slug, status, sync_missing_count, COALESCE(pairing_credential_ref, '') AS pairing_credential_ref
FROM community_organisations
WHERE id = @id AND sync_source = 'oga9' AND deleted_at IS NULL;

-- name: InsertOga9SyncReceipt :exec
INSERT INTO oga9_sync_receipts (oga9_org_id, paired_org_id, raw, bearer_ok)
VALUES (@oga9_org_id, @paired_org_id, @raw, @bearer_ok);

-- name: SetOga9PairingCredential :exec
UPDATE community_organisations
SET pairing_credential_ref = @pairing_credential_ref, pairing_verified_at = NULL, updated_at = now()
WHERE id = @id;

-- name: StampOga9PairingVerified :exec
UPDATE community_organisations
SET pairing_verified_at = now()
WHERE id = @id AND pairing_verified_at IS NULL;
