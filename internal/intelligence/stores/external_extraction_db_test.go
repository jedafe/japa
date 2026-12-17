package stores

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	gen "github.com/jedafe/japa/internal/db/gen"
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
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM intel_pipeline_outbox WHERE payload->>'record_id' = $1`, recordID.String())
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

func countOutboxEdges(t *testing.T, database *db.DB, recordID pgtype.UUID, taskType string) int {
	t.Helper()

	var n int
	if err := database.Writer.QueryRow(context.Background(), `
		SELECT count(*) FROM intel_pipeline_outbox
		WHERE task_type = $1 AND payload->>'record_id' = $2`, taskType, recordID.String()).Scan(&n); err != nil {
		t.Fatalf("count outbox edges: %v", err)
	}

	return n
}

func outboxPayloadGeneration(t *testing.T, database *db.DB, recordID pgtype.UUID, taskType string) int64 {
	t.Helper()

	var generation int64
	if err := database.Writer.QueryRow(context.Background(), `
		SELECT coalesce((payload->>'generation')::bigint, 0) FROM intel_pipeline_outbox
		WHERE task_type = $1 AND payload->>'record_id' = $2`, taskType, recordID.String()).Scan(&generation); err != nil {
		t.Fatalf("read outbox payload generation: %v", err)
	}

	return generation
}

func TestApplyExternalExtraction_AdvancesEmptyStubWithRealData(t *testing.T) {
	database, store := extExtractDB(t)
	ctx := t.Context()

	recordID, actorID := extExtractFixture(t, database, "review_required", json.RawMessage(`{}`))

	submitted := extriple.Extraction{
		"amount": tripleVal("10000", 0.9),
	}

	rec, err := store.ApplyExternalExtraction(ctx, recordID, actorID, submitted, "test-extractor", nil)
	if err != nil {
		t.Fatalf("ApplyExternalExtraction: %v", err)
	}

	if rec.Status != intelStoreTestStatusExtracted {
		t.Fatalf("status = %q, want extracted (empty stub + real data advances)", rec.Status)
	}
	if rec.ConfidenceOverall < 0.89 || rec.ConfidenceOverall > 0.91 {
		t.Fatalf("confidence_overall = %v, want ~0.9", rec.ConfidenceOverall)
	}

	if rec.PipelineGeneration != 2 {
		t.Fatalf("pipeline generation = %d, want 2 after material extraction change", rec.PipelineGeneration)
	}

	if n := countOutboxEdges(t, database, recordID, "intel:dedup"); n != 1 {
		t.Fatalf("dedup outbox edges = %d, want 1 committed with stub repair", n)
	}

	if generation := outboxPayloadGeneration(t, database, recordID, "intel:dedup"); generation != 2 {
		t.Fatalf("dedup edge generation = %d, want 2", generation)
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

	rec, err := store.ApplyExternalExtraction(ctx, recordID, actorID, submitted, "test-extractor", nil)
	if err != nil {
		t.Fatalf("ApplyExternalExtraction: %v", err)
	}
	if rec.Status != "review_required" {
		t.Fatalf("status = %q, want review_required (all-null is not data)", rec.Status)
	}

	if n := countOutboxEdges(t, database, recordID, "intel:dedup"); n != 0 {
		t.Fatalf("dedup outbox edges = %d, want 0 for human-owned all-null review row", n)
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

	rec, err := store.ApplyExternalExtraction(ctx, recordID, actorID, submitted, "test-extractor", nil)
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

	if n := countOutboxEdges(t, database, recordID, "intel:dedup"); n != 0 {
		t.Fatalf("dedup outbox edges = %d, want 0 while human review owns the row", n)
	}
}

func TestApplyExternalExtraction_MergeOverwritesSameKey(t *testing.T) {
	database, store := extExtractDB(t)
	ctx := t.Context()

	preExisting := json.RawMessage(`{"amount":{"value":"5000","confidence":0.7,"evidence":"prior"}}`)
	recordID, actorID := extExtractFixture(t, database, intelStoreTestStatusExtracted, preExisting)

	submitted := extriple.Extraction{
		"amount": tripleVal("10000", 0.95),
	}

	rec, err := store.ApplyExternalExtraction(ctx, recordID, actorID, submitted, "test-extractor", nil)
	if err != nil {
		t.Fatalf("ApplyExternalExtraction: %v", err)
	}

	if rec.Status != intelStoreTestStatusExtracted {
		t.Fatalf("status = %q, want extracted (unchanged)", rec.Status)
	}

	var merged map[string]extriple.Triple
	if err := json.Unmarshal(rec.Extracted, &merged); err != nil {
		t.Fatalf("unmarshal merged: %v", err)
	}
	if merged["amount"].Value != "10000" {
		t.Fatalf("amount = %v, want 10000 (submitted overwrites)", merged["amount"].Value)
	}

	if rec.PipelineGeneration != 2 {
		t.Fatalf("pipeline generation = %d, want 2 after overwrite", rec.PipelineGeneration)
	}

	if n := countOutboxEdges(t, database, recordID, "intel:dedup"); n != 1 {
		t.Fatalf("dedup outbox edges = %d, want 1 for changed unprojected extraction", n)
	}

	if generation := outboxPayloadGeneration(t, database, recordID, "intel:dedup"); generation != 2 {
		t.Fatalf("dedup edge generation = %d, want 2", generation)
	}
}

func TestApplyExternalExtraction_ProjectedRecordHandsOffToPromote(t *testing.T) {
	t.Parallel()

	database, store := extExtractDB(t)
	ctx := t.Context()

	preExisting := json.RawMessage(`{"amount":{"value":"5000","confidence":0.7,"evidence":"prior"}}`)
	recordID, actorID := extExtractFixture(t, database, intelStoreTestStatusExtracted, preExisting)

	var domainID pgtype.UUID
	if err := domainID.Scan("11111111-1111-4111-8111-111111111111"); err != nil {
		t.Fatalf("scan domain id: %v", err)
	}

	if err := store.UpsertIntelProjectionLink(ctx, gen.UpsertIntelProjectionLinkParams{IntelRecordID: recordID, EntityType: "scholarship", DomainID: domainID}); err != nil {
		t.Fatalf("upsert projection link: %v", err)
	}

	_, err := store.ApplyExternalExtraction(ctx, recordID, actorID, extriple.Extraction{
		"amount": tripleVal("10000", 0.95),
	}, "test-extractor", nil)
	if err != nil {
		t.Fatalf("ApplyExternalExtraction: %v", err)
	}

	if n := countOutboxEdges(t, database, recordID, "intel:promote"); n != 1 {
		t.Fatalf("promote outbox edges = %d, want 1 for changed projected extraction", n)
	}

	if n := countOutboxEdges(t, database, recordID, "intel:dedup"); n != 0 {
		t.Fatalf("dedup outbox edges = %d, want 0 for projected extraction", n)
	}
}

func TestApplyExternalExtraction_TerminalRejected(t *testing.T) {
	database, store := extExtractDB(t)
	ctx := t.Context()

	for _, status := range []string{"published", "rejected", "approved"} {
		recordID, actorID := extExtractFixture(t, database, status, json.RawMessage(`{}`))
		_, err := store.ApplyExternalExtraction(ctx, recordID, actorID, extriple.Extraction{
			"amount": tripleVal("1", 0.5),
		}, "test-extractor", nil)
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
	}, "test-extractor", nil)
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
	}, "japa-publisher/0.3", nil)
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

	first, err := store.ApplyExternalExtraction(ctx, recordID, actorID, submitted, "test-extractor", nil)
	if err != nil {
		t.Fatalf("first apply: %v", err)
	}

	second, err := store.ApplyExternalExtraction(ctx, recordID, actorID, submitted, "test-extractor", nil)
	if err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if string(first.Extracted) != string(second.Extracted) {
		t.Fatalf("remerge diverged:\nfirst:  %s\nsecond: %s", first.Extracted, second.Extracted)
	}

	if first.PipelineGeneration != 2 || second.PipelineGeneration != 2 {
		t.Fatalf("generations = %d then %d, want fixed point at 2", first.PipelineGeneration, second.PipelineGeneration)
	}

	if generation := outboxPayloadGeneration(t, database, recordID, "intel:dedup"); generation != 2 {
		t.Fatalf("dedup edge generation after remerge = %d, want unchanged 2", generation)
	}
}

// --- System One extraction-assist verdict integration ---------------------
// Ref: specs/2026-12-16-intel-systemone-extraction-assist.md ("External
// extraction lane")

func assistVerdict(requiresReview bool, reasons ...string) *IntelExternalExtractionAssist {
	return &IntelExternalExtractionAssist{
		RequiresReview: requiresReview,
		ReviewReasons:  reasons,
		ConfidenceBlob: json.RawMessage(`{"schema":"intel-extraction-assist/v1","requires_review":false,"review_reasons":[],"fields":{"amount":{"original":0.9,"adjusted":0.3}},"systemone":{"provider":"typesafe","model":"jev-1.16.0","cache_hit":false,"assessed_at":"2026-12-20T00:00:00Z"}}`),
		EvidenceBlob:   json.RawMessage(`{"schema":"intel-extraction-assist/v1","fields":{"amount":{"evidence_excerpt":"document states so","evidence_in_source":true,"flags":[]}}}`),
	}
}

func reviewLogNote(t *testing.T, database *db.DB, recordID pgtype.UUID) string {
	t.Helper()

	var note string
	if err := database.Writer.QueryRow(context.Background(), `
		SELECT COALESCE(note, '') FROM intel_review_log
		WHERE intel_record_id = $1 ORDER BY created_at DESC LIMIT 1`, recordID).Scan(&note); err != nil {
		t.Fatalf("read review log note: %v", err)
	}

	return note
}

func recordDiagnostics(t *testing.T, database *db.DB, recordID pgtype.UUID) (confidence, evidence, status string) {
	t.Helper()

	if err := database.Writer.QueryRow(context.Background(), `
		SELECT COALESCE(confidence::text, ''), COALESCE(evidence::text, ''), status
		FROM intel_records WHERE id = $1`, recordID).Scan(&confidence, &evidence, &status); err != nil {
		t.Fatalf("read record diagnostics: %v", err)
	}

	return confidence, evidence, status
}

func TestApplyExternalExtraction_AssistRequiresReviewForcesReviewRequired(t *testing.T) {
	t.Parallel()

	database, store := extExtractDB(t)
	ctx := t.Context()

	recordID, actorID := extExtractFixture(t, database, intelStoreTestStatusExtracted, json.RawMessage(`{"amount":{"value":"5000","confidence":0.8}}`))

	rec, err := store.ApplyExternalExtraction(ctx, recordID, actorID, extriple.Extraction{
		"amount": tripleVal("10000", 0.9),
	}, "japa-publisher/0.3", assistVerdict(true, "evidence_not_in_source", "support_contradicted"))
	if err != nil {
		t.Fatalf("ApplyExternalExtraction: %v", err)
	}

	if rec.Status != "review_required" {
		t.Errorf("status = %q, want review_required — decisively suspect submissions must park in the human queue", rec.Status)
	}

	if n := countOutboxEdges(t, database, recordID, "intel:dedup"); n != 0 {
		t.Errorf("dedup outbox edges = %d, want 0 — review-owned rows receive no machine edge", n)
	}

	note := reviewLogNote(t, database, recordID)
	if !strings.Contains(note, "systemone assist: evidence_not_in_source,support_contradicted") {
		t.Errorf("review note %q missing assist reasons", note)
	}
}

func TestApplyExternalExtraction_AssistOverridesStubAdvance(t *testing.T) {
	t.Parallel()

	database, store := extExtractDB(t)
	ctx := t.Context()

	recordID, actorID := extExtractFixture(t, database, "review_required", json.RawMessage(`{}`))

	rec, err := store.ApplyExternalExtraction(ctx, recordID, actorID, extriple.Extraction{
		"amount": tripleVal("10000", 0.9),
	}, "test-extractor", assistVerdict(true, "low_record_trust"))
	if err != nil {
		t.Fatalf("ApplyExternalExtraction: %v", err)
	}

	if rec.Status != "review_required" {
		t.Errorf("status = %q, want review_required — assist routing pressure overrides the stub-repair advance", rec.Status)
	}
}

func TestApplyExternalExtraction_AssistCleanAdvancesNormally(t *testing.T) {
	t.Parallel()

	database, store := extExtractDB(t)
	ctx := t.Context()

	recordID, actorID := extExtractFixture(t, database, "review_required", json.RawMessage(`{}`))

	rec, err := store.ApplyExternalExtraction(ctx, recordID, actorID, extriple.Extraction{
		"amount": tripleVal("10000", 0.9),
	}, "test-extractor", assistVerdict(false))
	if err != nil {
		t.Fatalf("ApplyExternalExtraction: %v", err)
	}

	if rec.Status != intelStoreTestStatusExtracted {
		t.Errorf("status = %q, want extracted — a clean assessment must not block the normal advance", rec.Status)
	}

	if n := countOutboxEdges(t, database, recordID, "intel:dedup"); n != 1 {
		t.Errorf("dedup outbox edges = %d, want 1", n)
	}

	if note := reviewLogNote(t, database, recordID); !strings.Contains(note, "systemone assist: pass") {
		t.Errorf("review note %q missing clean-assist marker", note)
	}
}

func TestApplyExternalExtraction_DiagnosticsMergeSemantics(t *testing.T) {
	t.Parallel()

	database, store := extExtractDB(t)
	ctx := t.Context()

	recordID, actorID := extExtractFixture(t, database, intelStoreTestStatusExtracted, json.RawMessage(`{"amount":{"value":"5000","confidence":0.8}}`))

	// Seed pre-existing diagnostics: one untouched field, one field the
	// submission overwrites WITH assessment, one overwritten WITHOUT it.
	_, err := database.Writer.Exec(ctx, `
		UPDATE intel_records SET
			confidence = '{"schema":"intel-extraction-assist/v1","requires_review":false,"fields":{"keep":{"original":0.8,"adjusted":0.8},"overwrite_assessed":{"original":0.7,"adjusted":0.7},"drop_me":{"original":0.6,"adjusted":0.6}}}',
			evidence = '{"schema":"intel-extraction-assist/v1","fields":{"keep":{"evidence_excerpt":"old","evidence_in_source":true},"overwrite_assessed":{"evidence_excerpt":"old","evidence_in_source":true},"drop_me":{"evidence_excerpt":"old","evidence_in_source":false}}}'
		WHERE id = $1`, recordID)
	if err != nil {
		t.Fatalf("seed diagnostics: %v", err)
	}

	verdict := assistVerdict(false)
	verdict.ConfidenceBlob = json.RawMessage(`{"schema":"intel-extraction-assist/v1","requires_review":false,"review_reasons":[],"fields":{"overwrite_assessed":{"original":0.9,"adjusted":0.4}},"systemone":{"provider":"typesafe","model":"jev-1.16.0","cache_hit":false,"assessed_at":"2026-12-20T00:00:00Z"}}`)
	verdict.EvidenceBlob = json.RawMessage(`{"schema":"intel-extraction-assist/v1","fields":{"overwrite_assessed":{"evidence_excerpt":"new","evidence_in_source":true,"flags":[]}}}`)

	_, err = store.ApplyExternalExtraction(ctx, recordID, actorID, extriple.Extraction{
		"overwrite_assessed": tripleVal("10000", 0.9),
		"drop_me":            tripleVal("999", 0.9),
	}, "test-extractor", verdict)
	if err != nil {
		t.Fatalf("ApplyExternalExtraction: %v", err)
	}

	confidenceRaw, _, _ := recordDiagnostics(t, database, recordID)

	var confidence struct {
		Fields map[string]json.RawMessage `json:"fields"`
	}
	if err := json.Unmarshal([]byte(confidenceRaw), &confidence); err != nil {
		t.Fatalf("parse confidence blob: %v", err)
	}

	if _, ok := confidence.Fields["keep"]; !ok {
		t.Errorf("untouched field diagnostic entry missing — untouched fields must be preserved")
	}

	if _, ok := confidence.Fields["drop_me"]; ok {
		t.Errorf("overwritten-but-unassessed field entry present — stale diagnostics must be dropped")
	}

	var assessedEntry struct {
		Adjusted float64 `json:"adjusted"`
	}
	if err := json.Unmarshal(confidence.Fields["overwrite_assessed"], &assessedEntry); err != nil {
		t.Fatalf("assessed entry missing or invalid: %v", err)
	}

	if assessedEntry.Adjusted != 0.4 {
		t.Errorf("assessed entry adjusted = %v, want 0.4 — verdict entries overwrite prior diagnostics", assessedEntry.Adjusted)
	}
}

func TestApplyExternalExtraction_UnassessedDropsStaleEntries(t *testing.T) {
	t.Parallel()

	database, store := extExtractDB(t)
	ctx := t.Context()

	recordID, actorID := extExtractFixture(t, database, intelStoreTestStatusExtracted, json.RawMessage(`{"amount":{"value":"5000","confidence":0.8}}`))

	_, err := database.Writer.Exec(ctx, `
		UPDATE intel_records SET
			confidence = '{"schema":"intel-extraction-assist/v1","requires_review":false,"fields":{"keep":{"original":0.8,"adjusted":0.8},"drop_me":{"original":0.6,"adjusted":0.6}}}'
		WHERE id = $1`, recordID)
	if err != nil {
		t.Fatalf("seed diagnostics: %v", err)
	}

	_, err = store.ApplyExternalExtraction(ctx, recordID, actorID, extriple.Extraction{
		"drop_me": tripleVal("999", 0.9),
	}, "test-extractor", nil)
	if err != nil {
		t.Fatalf("ApplyExternalExtraction: %v", err)
	}

	confidenceRaw, _, _ := recordDiagnostics(t, database, recordID)

	var confidence struct {
		Fields map[string]json.RawMessage `json:"fields"`
	}
	if err := json.Unmarshal([]byte(confidenceRaw), &confidence); err != nil {
		t.Fatalf("parse confidence blob: %v", err)
	}

	if _, ok := confidence.Fields["keep"]; !ok {
		t.Errorf("untouched field diagnostic entry missing on unassessed write")
	}

	if _, ok := confidence.Fields["drop_me"]; ok {
		t.Errorf("stale entry survived an unassessed overwrite — diagnostics must never describe replaced values")
	}
}
