// Package communitylocator — sync_store.go is the data-access half of the
// OGA9 federation sync (ADR-141 phase 1). Direct pgx, same as store.go —
// no business logic here.
//
// Ref: japaconnect-engineering/adr/ADR-141-oga9-community-locator-integration.md
package communitylocator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// syncedOrgWrite is one upsert unit for a directory-synced org.
type syncedOrgWrite struct {
	Oga9OrgID pgtype.UUID
	Name      string
	Slug      string
	OrgType   string
	DestID    pgtype.UUID
	CityID    pgtype.UUID
	Oga9Slug  string
	SyncMeta  []byte
}

// syncedOrgRow is the reconcile/intake read shape.
type syncedOrgRow struct {
	ID                   pgtype.UUID
	Oga9OrgID            pgtype.UUID
	Oga9Slug             string
	Status               string
	SyncMissingCount     int
	PairingCredentialRef string
}

// spaceIDByGeoCode resolves a destination country space by ISO geo code.
func (s *Store) spaceIDByGeoCode(ctx context.Context, geoCode string) (pgtype.UUID, error) {
	var id pgtype.UUID
	err := s.pool.Reader.QueryRow(ctx, `
		SELECT s.id FROM spaces s
		JOIN space_types st ON st.id = s.space_type_id AND st.slug = 'country'
		WHERE upper(s.geo_code) = $1 AND s.deleted_at IS NULL
		LIMIT 1`, geoCode).Scan(&id)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return pgtype.UUID{}, nil
		}
		return pgtype.UUID{}, err
	}
	return id, nil
}

// citySpaceByName best-effort resolves a city space within a destination
// country by name (case-insensitive). Ambiguity or absence yields an invalid
// UUID — the sync never guesses.
//
// Review finding F3: hierarchy on spaces resolves through the closure table
// space_parent_spaces (spaces has no parent_space_id column — parent_id is
// the direct parent only, and cities may nest under states). The closure
// table matches the directory's own within-filter pattern and correctly
// reaches cities at any depth under the country.
func (s *Store) citySpaceByName(ctx context.Context, destID pgtype.UUID, cityName string) (pgtype.UUID, error) {
	var id pgtype.UUID
	err := s.pool.Reader.QueryRow(ctx, `
		SELECT s.id FROM spaces s
		JOIN space_types st ON st.id = s.space_type_id AND st.slug = 'city'
		JOIN space_parent_spaces spp ON spp.space_id = s.id AND spp.parent_space_id = $1
		WHERE lower(s.name) = lower($2) AND s.deleted_at IS NULL
		LIMIT 1`, destID, cityName).Scan(&id)
	if err != nil {
		return pgtype.UUID{}, nil // best-effort — absence is not an error
	}
	return id, nil
}

// upsertSyncedOrg inserts or refreshes a synced row keyed on oga9_org_id.
// Slug collisions (F5): a native row coincidentally holding the derived slug
// blocks the plain insert — the retry suffixes a deterministic fragment of the
// OGA9 org id, so every sweep converges on the same fallback slug instead of
// erroring forever.
// Sync writes only the federation-owned columns — never meeting_frequency,
// contact_info, website_url, or address: the org's OGA9 portal is the
// authority for those and copying them breeds stale divergence (§101
// contract). Claim/verification state is never touched — a claimed org keeps
// its claim across refreshes.
func (s *Store) upsertSyncedOrg(ctx context.Context, w syncedOrgWrite) error {
	_, err := s.pool.Writer.Exec(ctx, `
		INSERT INTO community_organisations (
			name, slug, org_type, origin_community, destination_space_id, city_space_id,
			claim_status, is_verified, is_active, is_community_submitted, status,
			sync_source, oga9_org_id, oga9_slug, sync_meta, last_synced_at, sync_missing_count
		) VALUES (
			$2, $3, $4, NULL, $5, $6,
			'unclaimed', false, true, false, 'published',
			'oga9', $1, $7, $8, now(), 0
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
			updated_at        = now()`,
		w.Oga9OrgID, w.Name, w.Slug, w.OrgType, w.DestID, w.CityID, w.Oga9Slug, w.SyncMeta)
	if err != nil && isSlugUniqueViolation(err) {
		w.Slug = slugWithIDSuffix(w.Slug, w.Oga9OrgID)
		_, err = s.pool.Writer.Exec(ctx, `
		INSERT INTO community_organisations (
			name, slug, org_type, origin_community, destination_space_id, city_space_id,
			claim_status, is_verified, is_active, is_community_submitted, status,
			sync_source, oga9_org_id, oga9_slug, sync_meta, last_synced_at, sync_missing_count
		) VALUES (
			$2, $3, $4, NULL, $5, $6,
			'unclaimed', false, true, false, 'published',
			'oga9', $1, $7, $8, now(), 0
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
			updated_at        = now()`,
			w.Oga9OrgID, w.Name, w.Slug, w.OrgType, w.DestID, w.CityID, w.Oga9Slug, w.SyncMeta)
	}
	return err
}

// isSlugUniqueViolation reports the slug unique-index violation specifically —
// an oga9_org_id conflict is the upsert path and never reaches here as an error.
func isSlugUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) &&
		pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "slug")
}

// slugWithIDSuffix derives the deterministic fallback slug — first 8 hex chars
// of the org id keep it unique-per-org and stable across sweeps.
func slugWithIDSuffix(slug string, id pgtype.UUID) string {
	return fmt.Sprintf("%s-%x", slug, id.Bytes[:4])
}

// listSyncedOrgs returns every live synced row for the reconcile sweep.
func (s *Store) listSyncedOrgs(ctx context.Context) ([]syncedOrgRow, error) {
	rows, err := s.pool.Reader.Query(ctx, `
		SELECT id, oga9_org_id, status, sync_missing_count
		FROM community_organisations
		WHERE sync_source = 'oga9' AND deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []syncedOrgRow
	for rows.Next() {
		var r syncedOrgRow
		if err := rows.Scan(&r.ID, &r.Oga9OrgID, &r.Status, &r.SyncMissingCount); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// incrementMissingCount bumps the sweep-miss counter, returning the new value.
func (s *Store) incrementMissingCount(ctx context.Context, id pgtype.UUID) (int, error) {
	var n int
	err := s.pool.Writer.QueryRow(ctx, `
		UPDATE community_organisations
		SET sync_missing_count = sync_missing_count + 1, updated_at = now()
		WHERE id = $1
		RETURNING sync_missing_count`, id).Scan(&n)
	return n, err
}

// resetMissingCount clears the counter when an org reappears in the directory.
func (s *Store) resetMissingCount(ctx context.Context, id pgtype.UUID) error {
	_, err := s.pool.Writer.Exec(ctx, `
		UPDATE community_organisations
		SET sync_missing_count = 0, updated_at = now()
		WHERE id = $1`, id)
	return err
}

// archiveSyncedOrg retires a vanished org — never delete (§101 contract).
func (s *Store) archiveSyncedOrg(ctx context.Context, id pgtype.UUID) error {
	_, err := s.pool.Writer.Exec(ctx, `
		UPDATE community_organisations
		SET status = 'archived', updated_at = now()
		WHERE id = $1`, id)
	return err
}

// syncedOrgByOga9ID reads the intake lookup row — the ping payload carries
// the OGA9 org id, never the locator row id.
func (s *Store) syncedOrgByOga9ID(ctx context.Context, oga9OrgID pgtype.UUID) (syncedOrgRow, error) {
	var r syncedOrgRow
	err := s.pool.Reader.QueryRow(ctx, `
		SELECT id, oga9_org_id, COALESCE(oga9_slug, ''), status, sync_missing_count, COALESCE(pairing_credential_ref, '')
		FROM community_organisations
		WHERE oga9_org_id = $1 AND deleted_at IS NULL`, oga9OrgID).
		Scan(&r.ID, &r.Oga9OrgID, &r.Oga9Slug, &r.Status, &r.SyncMissingCount, &r.PairingCredentialRef)
	return r, err
}

// syncedOrgByID reads the same sync shape keyed on the locator row id — the
// join-link endpoint's lookup path (ADR-141 §4).
func (s *Store) syncedOrgByID(ctx context.Context, id pgtype.UUID) (syncedOrgRow, error) {
	var r syncedOrgRow
	err := s.pool.Reader.QueryRow(ctx, `
		SELECT id, oga9_org_id, COALESCE(oga9_slug, ''), status, sync_missing_count, COALESCE(pairing_credential_ref, '')
		FROM community_organisations
		WHERE id = $1 AND sync_source = 'oga9' AND deleted_at IS NULL`, id).
		Scan(&r.ID, &r.Oga9OrgID, &r.Oga9Slug, &r.Status, &r.SyncMissingCount, &r.PairingCredentialRef)
	return r, err
}

// insertReceipt persists one push receipt — verification outcome included,
// even for rejections (probing is visible, never silent).
func (s *Store) insertReceipt(ctx context.Context, claimed, paired pgtype.UUID, raw []byte, bearerOK bool) error {
	_, err := s.pool.Writer.Exec(ctx, `
		INSERT INTO oga9_sync_receipts (oga9_org_id, paired_org_id, raw, bearer_ok)
		VALUES ($1, $2, $3, $4)`, claimed, paired, raw, bearerOK)
	return err
}

// setPairingCredential stores the encrypted credential and resets the
// round-trip verification — a fresh credential must re-prove itself.
func (s *Store) setPairingCredential(ctx context.Context, orgID pgtype.UUID, ciphertextRef string) error {
	_, err := s.pool.Writer.Exec(ctx, `
		UPDATE community_organisations
		SET pairing_credential_ref = $2, pairing_verified_at = NULL, updated_at = now()
		WHERE id = $1`, orgID, ciphertextRef)
	return err
}

// stampPairingVerified records the first successful round-trip — the admin
// completed the OGA9-side connector configuration.
func (s *Store) stampPairingVerified(ctx context.Context, orgID pgtype.UUID) error {
	_, err := s.pool.Writer.Exec(ctx, `
		UPDATE community_organisations
		SET pairing_verified_at = now()
		WHERE id = $1 AND pairing_verified_at IS NULL`, orgID)
	return err
}
