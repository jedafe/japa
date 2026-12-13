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

	"github.com/jedafe/japa/internal/db/gen"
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
	id, err := gen.New(s.pool.Reader).CountrySpaceIDByGeoCode(ctx, &geoCode)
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
	id, err := gen.New(s.pool.Reader).CitySpaceIDByName(ctx, gen.CitySpaceIDByNameParams{
		ParentSpaceID: destID,
		Name:          cityName,
	})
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
	err := gen.New(s.pool.Writer).UpsertSyncedOga9Org(ctx, gen.UpsertSyncedOga9OrgParams{
		Name:               w.Name,
		Slug:               w.Slug,
		OrgType:            w.OrgType,
		DestinationSpaceID: w.DestID,
		CitySpaceID:        w.CityID,
		Oga9OrgID:          w.Oga9OrgID,
		Oga9Slug:           &w.Oga9Slug,
		SyncMeta:           w.SyncMeta,
	})
	if err != nil && isSlugUniqueViolation(err) {
		w.Slug = slugWithIDSuffix(w.Slug, w.Oga9OrgID)
		err = gen.New(s.pool.Writer).UpsertSyncedOga9Org(ctx, gen.UpsertSyncedOga9OrgParams{
			Name:               w.Name,
			Slug:               w.Slug,
			OrgType:            w.OrgType,
			DestinationSpaceID: w.DestID,
			CitySpaceID:        w.CityID,
			Oga9OrgID:          w.Oga9OrgID,
			Oga9Slug:           &w.Oga9Slug,
			SyncMeta:           w.SyncMeta,
		})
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
	rows, err := gen.New(s.pool.Reader).ListSyncedOga9Orgs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]syncedOrgRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, syncedOrgRow{
			ID:               row.ID,
			Oga9OrgID:        row.Oga9OrgID,
			Status:           row.Status,
			SyncMissingCount: int(row.SyncMissingCount),
		})
	}
	return out, nil
}

// incrementMissingCount bumps the sweep-miss counter, returning the new value.
func (s *Store) incrementMissingCount(ctx context.Context, id pgtype.UUID) (int, error) {
	n, err := gen.New(s.pool.Writer).IncrementOga9OrgMissingCount(ctx, id)
	return int(n), err
}

// resetMissingCount clears the counter when an org reappears in the directory.
func (s *Store) resetMissingCount(ctx context.Context, id pgtype.UUID) error {
	return gen.New(s.pool.Writer).ResetOga9OrgMissingCount(ctx, id)
}

// archiveSyncedOrg retires a vanished org — never delete (§101 contract).
func (s *Store) archiveSyncedOrg(ctx context.Context, id pgtype.UUID) error {
	return gen.New(s.pool.Writer).ArchiveSyncedOga9Org(ctx, id)
}

// syncedOrgByOga9ID reads the intake lookup row — the ping payload carries
// the OGA9 org id, never the locator row id.
func (s *Store) syncedOrgByOga9ID(ctx context.Context, oga9OrgID pgtype.UUID) (syncedOrgRow, error) {
	var r syncedOrgRow
	row, err := gen.New(s.pool.Reader).GetSyncedOrgByOga9ID(ctx, oga9OrgID)
	r = syncedOrgRow{
		ID:                   row.ID,
		Oga9OrgID:            row.Oga9OrgID,
		Oga9Slug:             row.Oga9Slug,
		Status:               row.Status,
		SyncMissingCount:     int(row.SyncMissingCount),
		PairingCredentialRef: row.PairingCredentialRef,
	}
	return r, err
}

// syncedOrgByID reads the same sync shape keyed on the locator row id — the
// join-link endpoint's lookup path (ADR-141 §4).
func (s *Store) syncedOrgByID(ctx context.Context, id pgtype.UUID) (syncedOrgRow, error) {
	var r syncedOrgRow
	row, err := gen.New(s.pool.Reader).GetSyncedOrgByID(ctx, id)
	r = syncedOrgRow{
		ID:                   row.ID,
		Oga9OrgID:            row.Oga9OrgID,
		Oga9Slug:             row.Oga9Slug,
		Status:               row.Status,
		SyncMissingCount:     int(row.SyncMissingCount),
		PairingCredentialRef: row.PairingCredentialRef,
	}
	return r, err
}

// insertReceipt persists one push receipt — verification outcome included,
// even for rejections (probing is visible, never silent).
func (s *Store) insertReceipt(ctx context.Context, claimed, paired pgtype.UUID, raw []byte, bearerOK bool) error {
	return gen.New(s.pool.Writer).InsertOga9SyncReceipt(ctx, gen.InsertOga9SyncReceiptParams{
		Oga9OrgID:   claimed,
		PairedOrgID: paired,
		Raw:         raw,
		BearerOk:    bearerOK,
	})
}

// setPairingCredential stores the encrypted credential and resets the
// round-trip verification — a fresh credential must re-prove itself.
func (s *Store) setPairingCredential(ctx context.Context, orgID pgtype.UUID, ciphertextRef string) error {
	return gen.New(s.pool.Writer).SetOga9PairingCredential(ctx, gen.SetOga9PairingCredentialParams{
		PairingCredentialRef: &ciphertextRef,
		ID:                   orgID,
	})
}

// stampPairingVerified records the first successful round-trip — the admin
// completed the OGA9-side connector configuration.
func (s *Store) stampPairingVerified(ctx context.Context, orgID pgtype.UUID) error {
	return gen.New(s.pool.Writer).StampOga9PairingVerified(ctx, orgID)
}
