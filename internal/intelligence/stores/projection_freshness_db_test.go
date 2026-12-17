package stores

import (
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
)

const intelStoreTestStatusExtracted = "extracted"

//nolint:gocyclo // live-database lifecycle test keeps the sweep assertions explicit.
func TestIntelFreshnessSweepIncludesLinkedExtractedProjections(t *testing.T) {
	t.Parallel()

	database, store := extExtractDB(t)
	ctx := t.Context()

	linkedID, _ := extExtractFixture(t, database, intelStoreTestStatusExtracted, json.RawMessage(`{"amount":{"value":"10000","confidence":0.9,"evidence":"document states so"}}`))
	unlinkedID, _ := extExtractFixture(t, database, intelStoreTestStatusExtracted, json.RawMessage(`{"amount":{"value":"10000","confidence":0.9,"evidence":"document states so"}}`))
	publishedID, _ := extExtractFixture(t, database, "published", json.RawMessage(`{"amount":{"value":"10000","confidence":0.9,"evidence":"document states so"}}`))

	var domainID pgtype.UUID
	if err := domainID.Scan("00000000-0000-0000-0000-000000000002"); err != nil {
		t.Fatalf("scan domain id: %v", err)
	}

	if err := store.UpsertIntelProjectionLink(ctx, gen.UpsertIntelProjectionLinkParams{
		IntelRecordID: linkedID,
		EntityType:    "scholarship",
		DomainID:      domainID,
	}); err != nil {
		t.Fatalf("upsert projection link: %v", err)
	}

	for _, id := range []pgtype.UUID{linkedID, unlinkedID, publishedID} {
		if err := store.UpdateIntelRecordFreshness(ctx, gen.UpdateIntelRecordFreshnessParams{ID: id, FreshnessScore: 20}); err != nil {
			t.Fatalf("update freshness for %s: %v", id.String(), err)
		}
	}

	statusOf := func(id pgtype.UUID) string {
		t.Helper()

		var status string
		if err := database.Writer.QueryRow(ctx, `SELECT status FROM intel_records WHERE id = $1`, id).Scan(&status); err != nil {
			t.Fatalf("load status for %s: %v", id.String(), err)
		}

		return status
	}

	if got := statusOf(linkedID); got != intelStoreTestStatusExtracted {
		t.Errorf("linked extracted projection status = %q, want extracted (stale is reserved for published rows)", got)
	}

	if got := statusOf(unlinkedID); got != intelStoreTestStatusExtracted {
		t.Errorf("unlinked extracted status = %q, want extracted", got)
	}

	if got := statusOf(publishedID); got != "stale" {
		t.Errorf("published low-freshness status = %q, want stale", got)
	}

	rows, err := store.ListStaleIntelRecords(ctx, 500)
	if err != nil {
		t.Fatalf("ListStaleIntelRecords: %v", err)
	}

	included := make(map[pgtype.UUID]bool, len(rows))
	for _, row := range rows {
		included[row.ID] = true
	}

	if !included[linkedID] {
		t.Error("linked extracted projection missing from freshness re-verification set")
	}

	if included[unlinkedID] {
		t.Error("unlinked pre-projection extracted row unexpectedly present in freshness re-verification set")
	}

	if !included[publishedID] {
		t.Error("stale published row missing from freshness re-verification set")
	}
}
