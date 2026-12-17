// tools_intel_write_test.go — unit tests for intel.extract_external and the
// new intel read tools (specs/2026-12-14-external-intel-extraction.md).
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extriple"
	intelstores "github.com/jedafe/japa/internal/intelligence/stores"
)

// stubExtractionWriter records ApplyExternalExtraction calls and returns a
// configurable result.
type stubExtractionWriter struct {
	called       bool
	gotRecordID  pgtype.UUID
	gotActorID   pgtype.UUID
	gotSubmitted extriple.Extraction
	gotExtractor string
	returnRecord gen.IntelRecord
	returnErr    error
}

func (s *stubExtractionWriter) ApplyExternalExtraction(ctx context.Context, recordID, actorUserID pgtype.UUID, submitted extriple.Extraction, extractorIdentity string) (gen.IntelRecord, error) {
	s.called = true
	s.gotRecordID = recordID
	s.gotActorID = actorUserID
	s.gotSubmitted = submitted
	s.gotExtractor = extractorIdentity

	if s.returnErr != nil {
		return gen.IntelRecord{}, s.returnErr
	}

	return s.returnRecord, nil
}

func scanTestUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()

	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		t.Fatalf("scan uuid: %v", err)
	}

	return u
}

func intelWriteDeps(record gen.IntelRecord, writer *stubExtractionWriter) *ToolDeps {
	return &ToolDeps{
		IntelQuerier:          &stubIntelQuerier{record: record},
		IntelExtractionWriter: writer,
	}
}

const validExtractionArg = `"extracted":{"title":{"value":"Chevening Scholarship","confidence":0.95,"evidence":"Chevening applications open for 2027"},"deadline":{"value":"2026-11-01","confidence":0.9,"evidence":"deadline is 1 November 2026"}}`

func TestIntelExtractExternal_Success(t *testing.T) {
	t.Parallel()

	recordID := "11111111-1111-1111-1111-111111111111"
	record := gen.IntelRecord{
		EntityType: "scholarship",
		Status:     "review_required",
		Extracted:  []byte(`{}`),
	}
	record.ID.Scan(recordID)

	updated := record
	updated.Status = "extracted"
	updated.ConfidenceOverall = 0.925
	updated.Extracted = []byte(`{"title":{"value":"Chevening Scholarship","confidence":0.95,"evidence":"Chevening applications open for 2027"}}`)

	writer := &stubExtractionWriter{returnRecord: updated}
	deps := intelWriteDeps(record, writer)
	enq := &stubTaskEnqueuer{}
	deps.TaskEnqueuer = enq

	handler := IntelExtractExternalHandler(deps)
	actor := scanTestUUID(t, "22222222-2222-2222-2222-222222222222")

	tr, err := handler(t.Context(), json.RawMessage(`{"record_id":"`+recordID+`",`+validExtractionArg+`,"external_extractor":"test-suite/1.0"}`), actor)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if tr.Status != ToolCallStatusSuccess {
		t.Fatalf("status = %q, want success: %s", tr.Status, tr.Content)
	}

	if !writer.called {
		t.Fatal("writer was not called")
	}

	if writer.gotRecordID.String() != recordID {
		t.Fatalf("record id = %q, want %q", writer.gotRecordID.String(), recordID)
	}

	if writer.gotActorID.String() != actor.String() {
		t.Fatalf("actor = %q, want %q", writer.gotActorID.String(), actor.String())
	}

	if writer.gotExtractor != "test-suite/1.0" {
		t.Fatalf("extractor identity = %q", writer.gotExtractor)
	}

	// Coercion must have run: deadline passed through, title present.
	if len(writer.gotSubmitted) != 2 {
		t.Fatalf("submitted fields = %d, want 2", len(writer.gotSubmitted))
	}

	var out map[string]any
	if err := json.Unmarshal([]byte(tr.Content), &out); err != nil {
		t.Fatalf("output unparseable: %v", err)
	}

	if out["status"] != "extracted" {
		t.Fatalf("output status = %v, want extracted", out["status"])
	}

	if out["merged_fields"].(float64) != 2 {
		t.Fatalf("merged_fields = %v, want 2", out["merged_fields"])
	}

	if !enq.called || enq.taskType != "intel:pipeline_outbox" {
		t.Fatalf("enqueue called=%v type=%q, want intel:pipeline_outbox relay hint", enq.called, enq.taskType)
	}
}

func TestIntelExtractExternal_RejectsFlatShape(t *testing.T) {
	t.Parallel()

	record := gen.IntelRecord{EntityType: "scholarship", Status: "review_required"}
	writer := &stubExtractionWriter{}
	deps := intelWriteDeps(record, writer)

	handler := IntelExtractExternalHandler(deps)

	tr, _ := handler(t.Context(), json.RawMessage(`{"record_id":"11111111-1111-1111-1111-111111111111","extracted":{"title":"flat value"}}`), pgtype.UUID{})
	if tr.Status != ToolCallStatusError {
		t.Fatalf("status = %q, want error", tr.Status)
	}

	if !strings.Contains(tr.Content, "extraction_validation_failed") {
		t.Fatalf("expected extraction_validation_failed, got %s", tr.Content)
	}

	if !strings.Contains(tr.Content, "operation key was released") {
		t.Fatalf("validation failure must report the write-free key release, got %s", tr.Content)
	}

	if !tr.ReleaseOperationKey {
		t.Error("validation failure precedes any write — the operation key must be released for re-execution")
	}

	if writer.called {
		t.Error("writer must not be called on shape validation failure")
	}
}

func TestIntelExtractExternal_HallucinationGuardEnforced(t *testing.T) {
	t.Parallel()

	record := gen.IntelRecord{EntityType: "scholarship", Status: "review_required"}
	writer := &stubExtractionWriter{}
	deps := intelWriteDeps(record, writer)

	handler := IntelExtractExternalHandler(deps)

	tr, _ := handler(t.Context(), json.RawMessage(`{"record_id":"11111111-1111-1111-1111-111111111111","extracted":{"title":{"value":"Unsourced","confidence":0.9,"evidence":null}}}`), pgtype.UUID{})
	if tr.Status != ToolCallStatusError {
		t.Fatalf("status = %q, want error", tr.Status)
	}

	if !strings.Contains(tr.Content, "evidence") {
		t.Fatalf("expected evidence error, got %s", tr.Content)
	}

	if writer.called {
		t.Error("writer must not be called when the guard trips")
	}
}

func TestIntelExtractExternal_UnknownSchemaField(t *testing.T) {
	t.Parallel()

	record := gen.IntelRecord{EntityType: "scholarship", Status: "review_required"}
	writer := &stubExtractionWriter{}
	deps := intelWriteDeps(record, writer)

	handler := IntelExtractExternalHandler(deps)

	tr, _ := handler(t.Context(), json.RawMessage(`{"record_id":"11111111-1111-1111-1111-111111111111","extracted":{"not_a_field":{"value":"x","confidence":0.5,"evidence":"ev"}}}`), pgtype.UUID{})
	if !strings.Contains(tr.Content, "not in the entity schema") {
		t.Fatalf("expected unknown-field error, got %s", tr.Content)
	}
}

func TestIntelExtractExternal_UnregisteredEntityType(t *testing.T) {
	t.Parallel()

	record := gen.IntelRecord{EntityType: "no_such_type", Status: "review_required"}
	writer := &stubExtractionWriter{}
	deps := intelWriteDeps(record, writer)

	handler := IntelExtractExternalHandler(deps)

	tr, _ := handler(t.Context(), json.RawMessage(`{"record_id":"11111111-1111-1111-1111-111111111111",`+validExtractionArg+`}`), pgtype.UUID{})
	if !strings.Contains(tr.Content, "extraction_schema_not_found") {
		t.Fatalf("expected extraction_schema_not_found, got %s", tr.Content)
	}
}

func TestIntelExtractExternal_TerminalRecord(t *testing.T) {
	t.Parallel()

	record := gen.IntelRecord{EntityType: "scholarship", Status: "published"}
	writer := &stubExtractionWriter{returnErr: intelstores.ErrIntelRecordTerminal}
	deps := intelWriteDeps(record, writer)

	handler := IntelExtractExternalHandler(deps)

	tr, _ := handler(t.Context(), json.RawMessage(`{"record_id":"11111111-1111-1111-1111-111111111111",`+validExtractionArg+`}`), pgtype.UUID{})
	if !strings.Contains(tr.Content, "intel_record_terminal") {
		t.Fatalf("expected intel_record_terminal, got %s", tr.Content)
	}
}

func TestIntelExtractExternal_RecordNotFound(t *testing.T) {
	t.Parallel()

	writer := &stubExtractionWriter{}
	deps := &ToolDeps{
		IntelQuerier:          &stubIntelQuerier{err: pgx.ErrNoRows},
		IntelExtractionWriter: writer,
	}

	handler := IntelExtractExternalHandler(deps)

	tr, _ := handler(t.Context(), json.RawMessage(`{"record_id":"11111111-1111-1111-1111-111111111111",`+validExtractionArg+`}`), pgtype.UUID{})
	if !strings.Contains(tr.Content, "intel_record_not_found") {
		t.Fatalf("expected intel_record_not_found, got %s", tr.Content)
	}
}

func TestIntelExtractExternal_MissingRequired(t *testing.T) {
	t.Parallel()

	writer := &stubExtractionWriter{}
	deps := intelWriteDeps(gen.IntelRecord{EntityType: "scholarship"}, writer)

	handler := IntelExtractExternalHandler(deps)

	tr, _ := handler(t.Context(), json.RawMessage(`{"extracted":{"title":{"value":"X","confidence":0.9,"evidence":"ev"}}}`), pgtype.UUID{})
	if !strings.Contains(tr.Content, "missing_record_id") {
		t.Fatalf("expected missing_record_id, got %s", tr.Content)
	}

	tr, _ = handler(t.Context(), json.RawMessage(`{"record_id":"11111111-1111-1111-1111-111111111111"}`), pgtype.UUID{})
	if !strings.Contains(tr.Content, "missing_extracted") {
		t.Fatalf("expected missing_extracted, got %s", tr.Content)
	}
}

func TestIntelExtractExternal_Unconfigured(t *testing.T) {
	t.Parallel()

	handler := IntelExtractExternalHandler(&ToolDeps{})

	tr, _ := handler(t.Context(), json.RawMessage(`{"record_id":"11111111-1111-1111-1111-111111111111",`+validExtractionArg+`}`), pgtype.UUID{})
	if !strings.Contains(tr.Content, "intel_unavailable") {
		t.Fatalf("expected intel_unavailable, got %s", tr.Content)
	}
}

// ---------------------------------------------------------------------------
// intel.extraction_schema.get
// ---------------------------------------------------------------------------

func TestIntelExtractionSchemaGet_Scholarship(t *testing.T) {
	t.Parallel()

	handler := IntelExtractionSchemaGetHandler(&ToolDeps{})

	tr, err := handler(t.Context(), json.RawMessage(`{"entity_type":"scholarship"}`), pgtype.UUID{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var out struct {
		EntityType string `json:"entity_type"`
		CurateOnly bool   `json:"curate_only"`
		Fields     []struct {
			Name       string   `json:"name"`
			Type       string   `json:"type"`
			Required   bool     `json:"required"`
			EnumValues []string `json:"enum_values"`
		} `json:"fields"`
		TripleContract map[string]any `json:"triple_contract"`
	}
	if err := json.Unmarshal([]byte(tr.Content), &out); err != nil {
		t.Fatalf("output unparseable: %v", err)
	}

	if out.EntityType != "scholarship" {
		t.Fatalf("entity_type = %q", out.EntityType)
	}

	if len(out.Fields) == 0 {
		t.Fatal("no fields returned")
	}

	// The triple contract must be part of the payload — agents must not
	// hardcode the submission shape.
	if out.TripleContract["shape"] == nil {
		t.Fatal("triple_contract missing")
	}

	// degree_level carries its enum constraint.
	var degreeFound bool

	for _, f := range out.Fields {
		if f.Name == "degree_level" {
			degreeFound = true

			if len(f.EnumValues) == 0 {
				t.Fatal("degree_level enum values missing")
			}
		}
	}

	if !degreeFound {
		t.Fatal("degree_level field missing")
	}
}

func TestIntelExtractionSchemaGet_Unknown(t *testing.T) {
	t.Parallel()

	handler := IntelExtractionSchemaGetHandler(&ToolDeps{})

	tr, _ := handler(t.Context(), json.RawMessage(`{"entity_type":"no_such_type"}`), pgtype.UUID{})
	if !strings.Contains(tr.Content, "extraction_schema_not_found") {
		t.Fatalf("expected extraction_schema_not_found, got %s", tr.Content)
	}
}

// ---------------------------------------------------------------------------
// intel.raw_document.get
// ---------------------------------------------------------------------------

func TestIntelRawDocumentGet_NotFound(t *testing.T) {
	t.Parallel()

	deps := &ToolDeps{IntelQuerier: &stubIntelQuerier{err: errors.New("no rows")}}
	handler := IntelRawDocumentGetHandler(deps)

	tr, _ := handler(t.Context(), json.RawMessage(`{"id":"11111111-1111-1111-1111-111111111111"}`), pgtype.UUID{})
	if !strings.Contains(tr.Content, "raw_document_not_found") {
		t.Fatalf("expected raw_document_not_found, got %s", tr.Content)
	}
}

func TestIntelRawDocumentGet_InvalidID(t *testing.T) {
	t.Parallel()

	deps := &ToolDeps{IntelQuerier: &stubIntelQuerier{}}
	handler := IntelRawDocumentGetHandler(deps)

	tr, _ := handler(t.Context(), json.RawMessage(`{"id":"not-a-uuid"}`), pgtype.UUID{})
	if !strings.Contains(tr.Content, "invalid_id") {
		t.Fatalf("expected invalid_id, got %s", tr.Content)
	}
}
