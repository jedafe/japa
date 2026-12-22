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
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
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
	gotAssist    *intelstores.IntelExternalExtractionAssist
	returnRecord gen.IntelRecord
	returnErr    error
}

func (s *stubExtractionWriter) ApplyExternalExtraction(_ context.Context, recordID, actorUserID pgtype.UUID, submitted extriple.Extraction, extractorIdentity string, assist *intelstores.IntelExternalExtractionAssist) (gen.IntelRecord, error) {
	s.called = true
	s.gotRecordID = recordID
	s.gotActorID = actorUserID
	s.gotSubmitted = submitted
	s.gotExtractor = extractorIdentity
	s.gotAssist = assist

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

func TestIntelExtractExternal_AdditionalFactAccepted(t *testing.T) {
	t.Parallel()

	record := gen.IntelRecord{EntityType: "scholarship", Status: "review_required"}
	writer := &stubExtractionWriter{returnRecord: record}
	deps := intelWriteDeps(record, writer)

	handler := IntelExtractExternalHandler(deps)

	tr, _ := handler(t.Context(), json.RawMessage(`{"record_id":"11111111-1111-1111-1111-111111111111","extracted":{"dependents_policy":{"value":"Dependents are not covered","confidence":0.5,"evidence":"Dependents are not covered"}}}`), pgtype.UUID{})
	if tr.Status != ToolCallStatusSuccess {
		t.Fatalf("valid additional fact rejected: %s", tr.Content)
	}

	if !writer.called {
		t.Fatal("writer was not called for a valid additional fact")
	}

	if writer.gotSubmitted["dependents_policy"].Value != "Dependents are not covered" {
		t.Fatalf("additional fact lost in validation: %#v", writer.gotSubmitted)
	}
}

func TestIntelExtractExternal_MalformedAdditionalFactRejected(t *testing.T) {
	t.Parallel()

	record := gen.IntelRecord{EntityType: "scholarship", Status: "review_required"}
	writer := &stubExtractionWriter{}
	deps := intelWriteDeps(record, writer)

	handler := IntelExtractExternalHandler(deps)

	for _, extracted := range []string{
		`{"Not-Snake-Case":{"value":"x","confidence":0.5,"evidence":"ev"}}`,
		`{"_compose":{"value":"x","confidence":0.5,"evidence":"ev"}}`,
		`{"nested_fact":{"value":{"bad":"shape"},"confidence":0.5,"evidence":"ev"}}`,
		`{"unevidenced_fact":{"value":"x","confidence":0.5,"evidence":""}}`,
	} {
		tr, _ := handler(t.Context(), json.RawMessage(`{"record_id":"11111111-1111-1111-1111-111111111111","extracted":`+extracted+`}`), pgtype.UUID{})
		if !strings.Contains(tr.Content, "extraction_validation_failed") {
			t.Fatalf("malformed additional fact accepted: %s -> %s", extracted, tr.Content)
		}
	}

	if writer.called {
		t.Fatal("writer must not be called for malformed additional facts")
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

	var raw map[string]any
	if err := json.Unmarshal([]byte(tr.Content), &raw); err != nil {
		t.Fatalf("raw output unparseable: %v", err)
	}

	facts, ok := raw["additional_facts_contract"].(map[string]any)
	if !ok || facts["max_facts"] != float64(30) {
		t.Fatalf("additional facts contract missing/incorrect: %#v", raw["additional_facts_contract"])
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

// --- System One extraction-assist lane ------------------------------------
// Ref: specs/2026-12-16-intel-systemone-extraction-assist.md ("External
// extraction lane")

type stubExtractionAssessor struct {
	called        bool
	gotSchema     schemas.EntitySchema
	gotSourceURL  string
	gotSourceTxt  string
	gotExtraction extriple.Extraction
	outcome       *IntelExtractionAssessment
	returnErr     error
}

func (s *stubExtractionAssessor) AssessExternalExtraction(_ context.Context, schema schemas.EntitySchema, sourceURL, sourceText string, extraction extriple.Extraction) (*IntelExtractionAssessment, error) {
	s.called = true
	s.gotSchema = schema
	s.gotSourceURL = sourceURL
	s.gotSourceTxt = sourceText
	s.gotExtraction = extraction

	if s.returnErr != nil {
		return nil, s.returnErr
	}

	return s.outcome, nil
}

func extractArgsForHandler(t *testing.T, recordID string) json.RawMessage {
	t.Helper()
	return json.RawMessage(`{"record_id":"` + recordID + `",` + validExtractionArg + `,"external_extractor":"test-suite/1.0"}`)
}

func intelWriteRecordForID(recordID string) gen.IntelRecord {
	record := gen.IntelRecord{
		EntityType: "scholarship",
		Status:     "review_required",
		Extracted:  []byte(`{}`),
	}
	_ = record.ID.Scan(recordID)

	return record
}

func TestIntelExtractExternal_AssistVerdictReachesWriter(t *testing.T) {
	t.Parallel()

	recordID := "11111111-1111-1111-1111-111111111111"
	record := intelWriteRecordForID(recordID)
	writer := &stubExtractionWriter{returnRecord: record}
	deps := intelWriteDeps(record, writer)

	capped := extriple.Extraction{
		systemOneTestKeyTitle: {Value: "Chevening Scholarship", Confidence: 0.4, Evidence: ptrStr("Chevening applications open for 2027")},
	}
	assessor := &stubExtractionAssessor{
		outcome: &IntelExtractionAssessment{
			Assessed:       true,
			Extraction:     capped,
			RequiresReview: true,
			ReviewReasons:  []string{"support_contradicted"},
			ConfidenceBlob: json.RawMessage(`{"schema":"intel-extraction-assist/v1","fields":{"title":{"original":0.95,"adjusted":0.4}}}`),
			EvidenceBlob:   json.RawMessage(`{"schema":"intel-extraction-assist/v1","fields":{"title":{}}}`),
			Provider:       TypeSafeProviderType,
			Model:          "jev-1.16.0",
		},
	}
	deps.IntelExtractionAssessor = assessor

	handler := IntelExtractExternalHandler(deps)

	tr, err := handler(t.Context(), extractArgsForHandler(t, recordID), scanTestUUID(t, "22222222-2222-2222-2222-222222222222"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if tr.Status != ToolCallStatusSuccess {
		t.Fatalf("status = %q, want success: %s", tr.Status, tr.Content)
	}

	if !assessor.called {
		t.Fatal("assessor was not invoked")
	}

	if writer.gotAssist == nil {
		t.Fatal("writer received no assist verdict")
	}

	if !writer.gotAssist.RequiresReview {
		t.Error("verdict RequiresReview = false, want true")
	}

	// The merge input must be the capped extraction, not the submitted one:
	// confidence lowered, value/evidence untouched.
	merged, ok := writer.gotSubmitted[systemOneTestKeyTitle]
	if !ok {
		t.Fatal("merge input missing title")
	}

	if merged.Confidence != 0.4 {
		t.Errorf("merged confidence = %v, want 0.4 (capped)", merged.Confidence)
	}

	if merged.Value != "Chevening Scholarship" {
		t.Errorf("merged value rewritten to %v — values must never be rewritten", merged.Value)
	}

	if !strings.Contains(tr.Content, `"requires_review":true`) {
		t.Errorf("response payload missing assist summary: %s", tr.Content)
	}
}

func TestIntelExtractExternal_AssistFailureIsFailOpen(t *testing.T) {
	t.Parallel()

	recordID := "11111111-1111-1111-1111-111111111111"
	record := intelWriteRecordForID(recordID)
	writer := &stubExtractionWriter{returnRecord: record}
	deps := intelWriteDeps(record, writer)
	deps.IntelExtractionAssessor = &stubExtractionAssessor{returnErr: errors.New("typed provider unavailable")}

	handler := IntelExtractExternalHandler(deps)

	tr, err := handler(t.Context(), extractArgsForHandler(t, recordID), scanTestUUID(t, "22222222-2222-2222-2222-222222222222"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if tr.Status != ToolCallStatusSuccess {
		t.Fatalf("status = %q, want success — provider failure must never block a schema-valid submission: %s", tr.Status, tr.Content)
	}

	if writer.gotAssist != nil {
		t.Error("fail-open write must carry no verdict")
	}

	// Baseline write: the original submission confidence survives uncapped.
	merged := writer.gotSubmitted[systemOneTestKeyTitle]
	if merged.Confidence != 0.95 {
		t.Errorf("merged confidence = %v, want 0.95 (uncapped baseline)", merged.Confidence)
	}
}

func TestIntelExtractExternal_UnassessedOutcomeCarriesNoVerdict(t *testing.T) {
	t.Parallel()

	recordID := "11111111-1111-1111-1111-111111111111"
	record := intelWriteRecordForID(recordID)
	writer := &stubExtractionWriter{returnRecord: record}
	deps := intelWriteDeps(record, writer)
	deps.IntelExtractionAssessor = &stubExtractionAssessor{outcome: &IntelExtractionAssessment{Assessed: false}}

	handler := IntelExtractExternalHandler(deps)

	tr, err := handler(t.Context(), extractArgsForHandler(t, recordID), scanTestUUID(t, "22222222-2222-2222-2222-222222222222"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if tr.Status != ToolCallStatusSuccess {
		t.Fatalf("status = %q, want success: %s", tr.Status, tr.Content)
	}

	if writer.gotAssist != nil {
		t.Error("unassessed outcome must carry no verdict")
	}

	if !strings.Contains(tr.Content, `"assessed":false`) {
		t.Errorf("response payload should report the unassessed outcome: %s", tr.Content)
	}
}

func ptrStr(s string) *string { return &s }
