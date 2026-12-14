package stores

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/intelligence/extriple"
)

// extExtractFixture inserts the source → raw document → intel record chain
// the extraction write path needs, plus a real actor user (the review-log
// FK requires one). Cleanup deletes in reverse dependency order.
func extExtractFixture(t *testing.T, database *db.DB, status string, extracted json.RawMessage) (recordID, actorID pgtype.UUID) {
	t.Helper()
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())

	if err := database.Writer.QueryRow(ctx, `SELECT id FROM users LIMIT 1`).Scan(&actorID); err != nil {
		t.Skipf("no user row available for actor FK: %v", err)
	}

	var sourceID, rawDocID pgtype.UUID
	if err := database.Writer.QueryRow(ctx, `
		INSERT INTO intel_sources
			(name, slug, domain, source_url, category, source_type, trust_level,
			 crawl_method, crawl_frequency, source_kind, enabled, status)
		VALUES ($1, $2, $3, $4, 'announcement', 'web', 4, 'manual', 'manual', 'publisher', true, 'active')
		RETURNING id`,
		"extextract "+suffix, "extextract-"+suffix, "extextract-"+suffix+".example.test",
		"https://extextract-"+suffix+".example.test/").Scan(&sourceID); err != nil {
		t.Fatalf("insert source: %v", err)
	}

	if err := database.Writer.QueryRow(ctx, `
		INSERT INTO intel_raw_documents
			(source_id, url, http_status, content_type, body, content_hash)
		VALUES ($1, $2, 200, 'text/html', $3, $4)
		RETURNING id`,
		sourceID, "https://extextract-"+suffix+".example.test/item",
		[]byte("<html><body>raw</body></html>"), "hash-"+suffix).Scan(&rawDocID); err != nil {
		t.Fatalf("insert raw document: %v", err)
	}

	if extracted == nil {
		extracted = json.RawMessage(`{}`)
	}

	if err := database.Writer.QueryRow(ctx, `
		INSERT INTO intel_records
			(source_id, raw_document_id, entity_type, external_key,
			 extracted, confidence, evidence, confidence_overall, status)
		VALUES ($1, $2, 'scholarship', $3, $4, '{}', '{}', 0, $5)
		RETURNING id`,
		sourceID, rawDocID, "ext-key-"+suffix, extracted, status).Scan(&recordID); err != nil {
		t.Fatalf("insert intel record: %v", err)
	}

	t.Cleanup(func() {
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM intel_records WHERE id = $1`, recordID)
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM intel_raw_documents WHERE id = $1`, rawDocID)
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM intel_sources WHERE id = $1`, sourceID)
	})

	return recordID, actorID
}

func extExtractDB(t *testing.T) (*db.DB, *Store) {
	t.Helper()
	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping live Postgres test")
	}

	ctx := t.Context()
	database, err := db.New(ctx, dsn)
	if err != nil {
		t.Skipf("test database unreachable: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	return database, NewStore(database)
}

func tripleVal(v any, confidence float64) extriple.Triple {
	evidence := "document states so"
	return extriple.Triple{Value: v, Confidence: confidence, Evidence: &evidence}
}

func TestApplyExternalExtraction_AdvancesEmptyStubWithRealData(t *testing.T) {
	database, store := extExtractDB(t)
	ctx := t.Context()

	recordID, actorID := extExtractFixture(t, database, "review_required", json.RawMessage(`{}`))

	submitted := extriple.Extraction{
		"amount": tripleVal("10000", 0.9),
	}
	rec, err := store.ApplyExternalExtraction(ctx, recordID, actorID, submitted, "test-extractor")
	if err != nil {
		t.Fatalf("ApplyExternalExtraction: %v", err)
	}
	if rec.Status != "extracted" {
		t.Fatalf("status = %q, want extracted (empty stub + real data advances)", rec.Status)
	}
	if rec.ConfidenceOverall < 0.89 || rec.ConfidenceOverall > 0.91 {
		t.Fatalf("confidence_overall = %v, want ~0.9", rec.ConfidenceOverall)
	}
}

func TestApplyExternalExtraction_AllNullStaysReviewRequired(t *testing.T) {
	database, store := extExtractDB(t)
	ctx := t.Context()

	recordID, actorID := extExtractFixture(t, database, "review_required", json.RawMessage(`{}`))

	// An all-null submission is honest nothing-to-extract signal, not data —
	// the record must keep its place in the human queue.
	submitted := extriple.Extraction{
		"amount": {Value: nil, Confidence: 0, Evidence: nil},
	}
	rec, err := store.ApplyExternalExtraction(ctx, recordID, actorID, submitted, "test-extractor")
	if err != nil {
		t.Fatalf("ApplyExternalExtraction: %v", err)
	}
	if rec.Status != "review_required" {
		t.Fatalf("status = %q, want review_required (all-null is not data)", rec.Status)
	}
}

func TestApplyExternalExtraction_NonEmptyReviewRecordKeepsStatus(t *testing.T) {
	database, store := extExtractDB(t)
	ctx := t.Context()

	// A review_required record that already carries extraction was routed to
	// humans deliberately (e.g. kicked back) — external extraction must not
	// pull it back into the machine pipeline.
	preExisting := json.RawMessage(`{"amount":{"value":"5000","confidence":0.7,"evidence":"prior"}}`)
	recordID, actorID := extExtractFixture(t, database, "review_required", preExisting)

	submitted := extriple.Extraction{
		"deadline": tripleVal("2026-03-01", 0.9),
	}
	rec, err := store.ApplyExternalExtraction(ctx, recordID, actorID, submitted, "test-extractor")
	if err != nil {
		t.Fatalf("ApplyExternalExtraction: %v", err)
	}
	if rec.Status != "review_required" {
		t.Fatalf("status = %q, want review_required (human routing preserved)", rec.Status)
	}

	// Merge semantics: submitted key present, pre-existing key preserved.
	var merged map[string]json.RawMessage
	if err := json.Unmarshal(rec.Extracted, &merged); err != nil {
		t.Fatalf("unmarshal merged: %v", err)
	}
	if _, ok := merged["deadline"]; !ok {
		t.Fatalf("merged extraction missing submitted key: %s", rec.Extracted)
	}
	if _, ok := merged["amount"]; !ok {
		t.Fatalf("merged extraction lost pre-existing key: %s", rec.Extracted)
	}
}

func TestApplyExternalExtraction_MergeOverwritesSameKey(t *testing.T) {
	database, store := extExtractDB(t)
	ctx := t.Context()

	preExisting := json.RawMessage(`{"amount":{"value":"5000","confidence":0.7,"evidence":"prior"}}`)
	recordID, actorID := extExtractFixture(t, database, "extracted", preExisting)

	submitted := extriple.Extraction{
		"amount": tripleVal("10000", 0.95),
	}
	rec, err := store.ApplyExternalExtraction(ctx, recordID, actorID, submitted, "test-extractor")
	if err != nil {
		t.Fatalf("ApplyExternalExtraction: %v", err)
	}
	if rec.Status != "extracted" {
		t.Fatalf("status = %q, want extracted (unchanged)", rec.Status)
	}

	var merged map[string]extriple.Triple
	if err := json.Unmarshal(rec.Extracted, &merged); err != nil {
		t.Fatalf("unmarshal merged: %v", err)
	}
	if merged["amount"].Value != "10000" {
		t.Fatalf("amount = %v, want 10000 (submitted overwrites)", merged["amount"].Value)
	}
}

func TestApplyExternalExtraction_TerminalRejected(t *testing.T) {
	database, store := extExtractDB(t)
	ctx := t.Context()

	for _, status := range []string{"published", "rejected", "approved"} {
		recordID, actorID := extExtractFixture(t, database, status, json.RawMessage(`{}`))
		_, err := store.ApplyExternalExtraction(ctx, recordID, actorID, extriple.Extraction{
			"amount": tripleVal("1", 0.5),
		}, "test-extractor")
		if !errors.Is(err, ErrIntelRecordTerminal) {
			t.Fatalf("status %q: err = %v, want ErrIntelRecordTerminal", status, err)
		}
	}
}

func TestApplyExternalExtraction_NotFound(t *testing.T) {
	_, store := extExtractDB(t)
	ctx := t.Context()

	var missing, actor pgtype.UUID
	_ = missing.Scan("00000000-0000-0000-0000-000000000042")
	_ = actor.Scan("00000000-0000-0000-0000-000000000043")
	_, err := store.ApplyExternalExtraction(ctx, missing, actor, extriple.Extraction{
		"amount": tripleVal("1", 0.5),
	}, "test-extractor")
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("err = %v, want pgx.ErrNoRows", err)
	}
}

func TestApplyExternalExtraction_WritesReviewLog(t *testing.T) {
	database, store := extExtractDB(t)
	ctx := t.Context()

	recordID, actorID := extExtractFixture(t, database, "review_required", json.RawMessage(`{}`))

	_, err := store.ApplyExternalExtraction(ctx, recordID, actorID, extriple.Extraction{
		"amount": tripleVal("10000", 0.9),
	}, "japa-publisher/0.3")
	if err != nil {
		t.Fatalf("ApplyExternalExtraction: %v", err)
	}

	var action, note string
	var logActor pgtype.UUID
	err = database.Writer.QueryRow(ctx, `
		SELECT action, COALESCE(note, ''), actor_user_id
		FROM intel_review_log WHERE intel_record_id = $1
		ORDER BY created_at DESC LIMIT 1`, recordID).Scan(&action, &note, &logActor)
	if err != nil {
		t.Fatalf("read review log: %v", err)
	}
	if action != "edit" {
		t.Fatalf("log action = %q, want edit", action)
	}
	if note != "external extraction (japa-publisher/0.3)" {
		t.Fatalf("log note = %q, want extractor identity", note)
	}
	if logActor != actorID {
		t.Fatalf("log actor = %v, want key owner %v", logActor, actorID)
	}
}

func TestApplyExternalExtraction_ConvergentRemerge(t *testing.T) {
	database, store := extExtractDB(t)
	ctx := t.Context()

	recordID, actorID := extExtractFixture(t, database, "review_required", json.RawMessage(`{}`))

	submitted := extriple.Extraction{
		"amount": tripleVal("10000", 0.9),
	}
	first, err := store.ApplyExternalExtraction(ctx, recordID, actorID, submitted, "test-extractor")
	if err != nil {
		t.Fatalf("first apply: %v", err)
	}
	second, err := store.ApplyExternalExtraction(ctx, recordID, actorID, submitted, "test-extractor")
	if err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if string(first.Extracted) != string(second.Extracted) {
		t.Fatalf("remerge diverged:\nfirst:  %s\nsecond: %s", first.Extracted, second.Extracted)
	}
}
