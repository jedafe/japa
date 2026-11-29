package communitylocator

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
)

func syncTestDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping DB integration test")
	}
	d, err := db.New(context.Background(), dsn)
	if err != nil {
		t.Skipf("cannot connect to test DB: %v", err)
	}
	t.Cleanup(func() { d.Writer.Close(); d.Reader.Close() })
	return d
}

// Verifies the ADR-141 phase-1 sync contract against real PostgreSQL:
// upsert creates locator rows with federation bookkeeping, refreshes preserve
// claim state, reconcile archives after threshold misses without deleting,
// and push intake verifies bearer credentials with receipts persisted either
// way.
func TestOGA9SyncContract(t *testing.T) {
	d := syncTestDB(t)
	ctx := context.Background()

	var destID pgtype.UUID
	if err := d.Writer.QueryRow(ctx, `
SELECT s.id FROM spaces s
JOIN space_types st ON st.id = s.space_type_id AND st.slug = 'country'
WHERE s.deleted_at IS NULL AND s.geo_code IS NOT NULL
LIMIT 1`).Scan(&destID); err != nil {
		t.Skip("no country space with geo_code — schema not fully seeded")
	}
	var geoCode string
	if err := d.Writer.QueryRow(ctx, `SELECT geo_code FROM spaces WHERE id = $1`, destID).Scan(&geoCode); err != nil {
		t.Fatalf("geo code read: %v", err)
	}

	store := NewStore(d)
	// Hermetic sweep: prior failed runs leave collision seeds and synced rows
	// whose residue changes slug-derivation behavior across runs.
	for _, stmt := range []string{
		`DELETE FROM community_organisations WHERE oga9_slug IN ('test-association') OR slug LIKE 'test-association%' OR slug LIKE 'collision%' OR name IN ('Native Coincidence', 'Collision Test')`,
	} {
		if _, err := d.Writer.Exec(ctx, stmt); err != nil {
			t.Fatalf("hermetic sweep: %v", err)
		}
	}

	oga9ID := parseUUID("11111111-2222-3333-4444-555555555555")
	write := syncedOrgWrite{
		Oga9OrgID: oga9ID,
		Name:      "Test Association",
		Slug:      "test-association-oga9",
		OrgType:   OrgTypeCulturalAssociation,
		DestID:    destID,
		Oga9Slug:  "test-association",
		SyncMeta:  []byte(`{"oga9_org_type":"association","member_count":42}`),
	}

	// 1. Upsert creates the row with federation bookkeeping.
	if err := store.upsertSyncedOrg(ctx, write); err != nil {
		t.Fatalf("upsert insert: %v", err)
	}
	var rowID pgtype.UUID
	t.Cleanup(func() {
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM oga9_sync_receipts WHERE paired_org_id = $1`, rowID)
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM community_organisations WHERE oga9_org_id = $1`, oga9ID)
	})
	var status, syncSource, slug string
	var originNullable *string
	var missing int
	if err := d.Writer.QueryRow(ctx, `
SELECT id, status, sync_source, slug, origin_community, sync_missing_count
FROM community_organisations WHERE oga9_org_id = $1`, oga9ID).
		Scan(&rowID, &status, &syncSource, &slug, &originNullable, &missing); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if status != StatusPublished || syncSource != SyncSourceOGA9 {
		t.Errorf("got status=%q source=%q, want published/oga9", status, syncSource)
	}
	if slug != "test-association-oga9" {
		t.Errorf("slug %q missing -oga9 suffix", slug)
	}
	if originNullable != nil {
		t.Errorf("origin_community = %v, want NULL (OGA9 carries no origin concept)", *originNullable)
	}

	// 2. Refresh preserves claim state and resets the missing count.
	if _, err := d.Writer.Exec(ctx, `
UPDATE community_organisations SET claim_status = 'claimed', sync_missing_count = 2
WHERE oga9_org_id = $1`, oga9ID); err != nil {
		t.Fatalf("claim seeding: %v", err)
	}
	write.Name = "Test Association Renamed"
	if err := store.upsertSyncedOrg(ctx, write); err != nil {
		t.Fatalf("upsert refresh: %v", err)
	}
	var claim string
	if err := d.Writer.QueryRow(ctx, `
SELECT claim_status, sync_missing_count FROM community_organisations WHERE oga9_org_id = $1`, oga9ID).
		Scan(&claim, &missing); err != nil {
		t.Fatalf("post-refresh read: %v", err)
	}
	if claim != "claimed" {
		t.Errorf("refresh clobbered claim state: %q", claim)
	}
	if missing != 0 {
		t.Errorf("missing count not reset: %d", missing)
	}
	var name string
	_ = d.Writer.QueryRow(ctx, `SELECT name FROM community_organisations WHERE oga9_org_id = $1`, oga9ID).Scan(&name)
	if name != "Test Association Renamed" {
		t.Errorf("refresh did not update name: %q", name)
	}

	// 3. Reconcile: misses accumulate, archive at threshold — never delete.
	if _, err := store.incrementMissingCount(ctx, rowID); err != nil {
		t.Fatalf("increment: %v", err)
	}
	if err := store.archiveSyncedOrg(ctx, rowID); err != nil {
		t.Fatalf("archive: %v", err)
	}
	var archived string
	var stillThere bool
	if err := d.Writer.QueryRow(ctx, `
SELECT status, true FROM community_organisations WHERE id = $1`, rowID).Scan(&archived, &stillThere); err != nil {
		t.Fatalf("post-archive read: %v", err)
	}
	if archived != StatusArchived || !stillThere {
		t.Errorf("archive contract broken: status=%q present=%v", archived, stillThere)
	}

	// 4. Intake: unknown org rejected, correct bearer accepted, receipt durable.
	t.Setenv("OGA9_TEST_PAIR", "correct-secret")
	if _, err := d.Writer.Exec(ctx, `
UPDATE community_organisations SET pairing_credential_ref = 'env:OGA9_TEST_PAIR' WHERE id = $1`, rowID); err != nil {
		t.Fatalf("pairing seed: %v", err)
	}
	svc := NewSyncService(store, nil, EnvSecretResolver(), nil, nil)

	bad := svc.HandlePush(ctx, "wrong-secret", []byte(`{"org_id":"11111111-2222-3333-4444-555555555555","trigger":"OrganizationPublished"}`))
	if bad.Accepted {
		t.Error("wrong bearer must reject")
	}
	good := svc.HandlePush(ctx, "correct-secret", []byte(`{"org_id":"11111111-2222-3333-4444-555555555555","trigger":"OrganizationPublished"}`))
	if !good.Accepted {
		t.Errorf("correct bearer must accept, got %q", good.Reason)
	}
	unknown := svc.HandlePush(ctx, "correct-secret", []byte(`{"org_id":"99999999-9999-9999-9999-999999999999","trigger":"OrganizationPublished"}`))
	if unknown.Accepted || unknown.Reason != "unknown_org" {
		t.Errorf("unknown org must reject as unknown_org, got %+v", unknown)
	}

	var receipts, okReceipts int
	if err := d.Writer.QueryRow(ctx, `
SELECT count(*), count(*) FILTER (WHERE bearer_ok) FROM oga9_sync_receipts WHERE paired_org_id = $1`, rowID).
		Scan(&receipts, &okReceipts); err != nil {
		t.Fatalf("receipt count: %v", err)
	}
	if receipts < 2 || okReceipts != 1 {
		t.Errorf("receipts: total=%d ok=%d, want >=2 total, 1 ok", receipts, okReceipts)
	}

	// 5. Pairing ceremony (ADR-141 phase 2): generation stores ciphertext,
	// never plaintext; the generated credential verifies; the first verified
	// push stamps the round-trip proof.
	// The platform crypto idiom requires JC_ENCRYPTION_KEY; the dev fallback
	// is explicitly sanctioned for test env.
	t.Setenv("JC_ENV", "test")
	ceremonySvc := NewSyncService(store, nil, PairingSecretResolver(), nil, nil)
	credential, err := ceremonySvc.GeneratePairing(ctx, rowID)
	if err != nil {
		t.Fatalf("GeneratePairing: %v", err)
	}
	if credential == "" {
		t.Fatal("empty credential")
	}
	var storedRef string
	if err := d.Writer.QueryRow(ctx, `
SELECT pairing_credential_ref FROM community_organisations WHERE id = $1`, rowID).Scan(&storedRef); err != nil {
		t.Fatalf("ref read: %v", err)
	}
	if storedRef == credential {
		t.Error("database must never hold the raw credential")
	}
	if len(storedRef) < 3 || storedRef[:3] != "v1:" {
		t.Errorf("stored ref %q is not platform-crypto ciphertext", storedRef)
	}
	verified := ceremonySvc.HandlePush(ctx, credential, []byte(`{"org_id":"11111111-2222-3333-4444-555555555555","trigger":"test"}`))
	if !verified.Accepted {
		t.Errorf("ceremony credential must verify, got %q", verified.Reason)
	}
	var verifiedAt *string
	if err := d.Writer.QueryRow(ctx, `
SELECT pairing_verified_at::text FROM community_organisations WHERE id = $1`, rowID).Scan(&verifiedAt); err != nil {
		t.Fatalf("verified read: %v", err)
	}
	if verifiedAt == nil {
		t.Error("first verified push must stamp pairing_verified_at — round-trip proof")
	}

	// 4b. Scan wiring: GetBySlug must populate federation provenance fields —
	// a column-order mistake compiles fine but corrupts every scan. The
	// reconcile section archived the row, so republish first — the scan test
	// is about column wiring, not lifecycle.
	if _, err := d.Writer.Exec(ctx, `
UPDATE community_organisations SET status = 'published' WHERE id = $1`, rowID); err != nil {
		t.Fatalf("republish for scan test: %v", err)
	}
	scanRow, err := store.GetBySlug(ctx, "test-association-oga9", pgtype.UUID{})
	if err != nil {
		t.Fatalf("GetBySlug scan: %v", err)
	}
	if scanRow.SyncSource == nil || *scanRow.SyncSource != SyncSourceOGA9 {
		t.Errorf("scanned sync_source = %v, want oga9", scanRow.SyncSource)
	}
	if scanRow.Name != "Test Association Renamed" {
		t.Errorf("scanned name %q — column order suspect", scanRow.Name)
	}

	// 5a. Slug-collision self-healing (F5): a native row coincidentally holding
	// the derived slug must not block the sync — the upsert falls back to a
	// deterministic id-suffixed slug and converges across sweeps. A separate
	// OGA9 org exercises this — the first org legitimately owns its own slug.
	nativeSlug := "collision-target-oga9" // exactly what the second sync would derive
	if _, err := d.Writer.Exec(ctx, `
INSERT INTO community_organisations (name, slug, org_type, origin_community, destination_space_id, status, sync_source)
VALUES ('Native Coincidence', $1, 'other', 'native-test', $2, 'published', 'native')`, nativeSlug, destID); err != nil {
		t.Fatalf("native collision seed: %v", err)
	}
	t.Cleanup(func() {
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM community_organisations WHERE slug = $1 AND sync_source = 'native'`, nativeSlug)
	})
	oga9ID2 := parseUUID("22222222-3333-4444-5555-666666666666")
	collWrite := syncedOrgWrite{
		Oga9OrgID: oga9ID2,
		Name:      "Collision Test",
		Slug:      nativeSlug,
		OrgType:   OrgTypeCulturalAssociation,
		DestID:    destID,
		Oga9Slug:  "collision-target",
		SyncMeta:  []byte(`{}`),
	}
	t.Cleanup(func() {
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM community_organisations WHERE oga9_org_id = $1`, oga9ID2)
	})
	if err := store.upsertSyncedOrg(ctx, collWrite); err != nil {
		t.Fatalf("collided upsert must self-heal: %v", err)
	}
	var healedSlug string
	if err := d.Writer.QueryRow(ctx, `SELECT slug FROM community_organisations WHERE oga9_org_id = $1`, oga9ID2).Scan(&healedSlug); err != nil {
		t.Fatalf("healed read: %v", err)
	}
	if healedSlug == nativeSlug {
		t.Error("collision resolution failed — synced row took the native row's slug")
	}
	if len(healedSlug) <= len(nativeSlug) {
		t.Errorf("fallback slug %q missing id suffix", healedSlug)
	}
	// Convergence: a second sweep must land the same fallback — never error,
	// never accumulate suffixes.
	if err := store.upsertSyncedOrg(ctx, collWrite); err != nil {
		t.Fatalf("second sweep must converge: %v", err)
	}
	var again string
	_ = d.Writer.QueryRow(ctx, `SELECT slug FROM community_organisations WHERE oga9_org_id = $1`, oga9ID2).Scan(&again)
	if again != healedSlug {
		t.Errorf("non-convergent fallback: %q then %q", healedSlug, again)
	}
	var nativeStillThere bool
	_ = d.Writer.QueryRow(ctx, `SELECT true FROM community_organisations WHERE slug = $1 AND sync_source = 'native'`, nativeSlug).Scan(&nativeStillThere)
	if !nativeStillThere {
		t.Error("self-healing must never touch the native row")
	}

	// 5b. City resolution (review finding F3 — regression coverage): the
	// closure-table join must actually resolve a city nested under the
	// destination country. Skips cleanly where no city space exists under it.
	// Resolve against whichever country actually parents a city — picking an
	// arbitrary country makes coverage seed-dependent.
	var cityID, cityParentID pgtype.UUID
	var cityName string
	err2 := d.Writer.QueryRow(ctx, `
SELECT s.id, spp.parent_space_id, s.name FROM spaces s
JOIN space_types st ON st.id = s.space_type_id AND st.slug = 'city'
JOIN space_parent_spaces spp ON spp.space_id = s.id
WHERE s.deleted_at IS NULL LIMIT 1`).Scan(&cityID, &cityParentID, &cityName)
	if err2 == nil && cityID.Valid {
		got, err := store.citySpaceByName(ctx, cityParentID, cityName)
		if err != nil {
			t.Fatalf("citySpaceByName returned error — best-effort must not propagate: %v", err)
		}
		if !got.Valid || got != cityID {
			t.Errorf("city resolution broken: got %v want %v", got, cityID)
		}
		// Case-insensitivity is part of the contract.
		if lower, _ := store.citySpaceByName(ctx, cityParentID, strings.ToLower(cityName)); !lower.Valid {
			t.Error("case-insensitive city match failed")
		}
	} else {
		t.Log("no city space under destination — closure-join coverage skipped")
	}

	// 6. Re-pairing resets the round-trip proof — a fresh credential must
	// re-prove itself.
	if _, err := ceremonySvc.GeneratePairing(ctx, rowID); err != nil {
		t.Fatalf("re-pair: %v", err)
	}
	if err := d.Writer.QueryRow(ctx, `
SELECT pairing_verified_at::text FROM community_organisations WHERE id = $1`, rowID).Scan(&verifiedAt); err != nil {
		t.Fatalf("re-pair read: %v", err)
	}
	if verifiedAt != nil {
		t.Error("re-pairing must clear pairing_verified_at")
	}
}
