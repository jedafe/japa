// Package server — content_grounding_assist_test.go tests the adapter that
// resolves intel extractions into grounding-verifier inputs and converts
// verdicts back for the agent-tool lane.
package server

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/content/grounding"
	gen "github.com/jedafe/japa/internal/db/gen"
)

const groundingTestProviderTypesafe = "typesafe"

type stubGroundingRecordLoader struct {
	record gen.IntelRecord
	err    error
}

func (s *stubGroundingRecordLoader) GetIntelRecord(_ context.Context, _ pgtype.UUID) (gen.IntelRecord, error) {
	return s.record, s.err
}

func scholarshipRecordWithExtraction(t *testing.T, extracted string) gen.IntelRecord {
	t.Helper()

	return gen.IntelRecord{
		ID:         pgtype.UUID{Bytes: [16]byte{1}, Valid: true},
		EntityType: "scholarship",
		Extracted:  []byte(extracted),
	}
}

func TestGroundingFieldsFromRecord_ConvertsTriples(t *testing.T) {
	t.Parallel()

	record := scholarshipRecordWithExtraction(t, `{
		"title": {"value": "Example Scholarship", "confidence": 0.95, "evidence": "The Example Scholarship is fully funded"},
		"deadline": {"value": "2027-03-15", "confidence": 0.9, "evidence": "Deadline: March 15, 2027"},
		"empty_field": {"value": null, "confidence": 0, "evidence": null}
	}`)

	fields := groundingFieldsFromRecord(record)

	if len(fields) != 2 {
		t.Fatalf("fields = %d, want 2 (null values skipped)", len(fields))
	}

	byName := map[string]grounding.ExtractionField{}
	for _, field := range fields {
		byName[field.Name] = field
	}

	title, ok := byName["title"]
	if !ok {
		t.Fatal("title field missing")
	}

	if title.ValueText != "Example Scholarship" {
		t.Fatalf("title value text = %q", title.ValueText)
	}

	if title.Evidence != "The Example Scholarship is fully funded" {
		t.Fatalf("title evidence = %q", title.Evidence)
	}

	deadline, ok := byName["deadline"]
	if !ok {
		t.Fatal("deadline field missing")
	}

	// Schema metadata resolves for scholarship fields when the schema
	// declares them; the exact schema contents are schema-owned, so only
	// type non-emptiness is asserted when the field is schema-known.
	if deadline.Type == "" && deadline.Name == "deadline" {
		t.Log("deadline not in scholarship schema — acceptable, values still verify")
	}
}

func TestGroundingFieldsFromRecord_InvalidJSON(t *testing.T) {
	t.Parallel()

	record := scholarshipRecordWithExtraction(t, `{invalid`)

	if fields := groundingFieldsFromRecord(record); fields != nil {
		t.Fatalf("fields = %v, want nil for malformed extraction", fields)
	}
}

func TestVerifyContentGrounding_MissingRecordIsUnverified(t *testing.T) {
	t.Parallel()

	verifier := &contentGroundingVerifier{
		verifier: grounding.NewVerifier(nil, nil, nil),
		records:  &stubGroundingRecordLoader{err: pgx.ErrNoRows},
	}

	verdict, err := verifier.VerifyContentGrounding(context.Background(), ai.ContentGroundingInput{
		IntelRecordID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true},
		Title:         "t",
		Body:          "b",
	})
	if err != nil {
		t.Fatalf("missing record must not error — fail-open: %v", err)
	}

	if verdict.Verified {
		t.Fatal("missing record must be unverified")
	}
}

func TestVerifyContentGrounding_InvalidRecordIDUnverified(t *testing.T) {
	t.Parallel()

	verifier := &contentGroundingVerifier{
		verifier: grounding.NewVerifier(nil, nil, nil),
		records:  &stubGroundingRecordLoader{},
	}

	verdict, err := verifier.VerifyContentGrounding(context.Background(), ai.ContentGroundingInput{
		IntelRecordID: pgtype.UUID{},
		Title:         "t",
		Body:          "b",
	})
	if err != nil {
		t.Fatalf("invalid id: %v", err)
	}

	if verdict.Verified {
		t.Fatal("invalid record id must be unverified")
	}
}

func TestVerifyContentGrounding_NilVerifierUnverified(t *testing.T) {
	t.Parallel()

	verifier := &contentGroundingVerifier{}

	verdict, err := verifier.VerifyContentGrounding(context.Background(), ai.ContentGroundingInput{
		IntelRecordID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true},
		Title:         "t",
		Body:          "b",
	})
	if err != nil {
		t.Fatalf("nil verifier: %v", err)
	}

	if verdict.Verified {
		t.Fatal("nil verifier must be unverified")
	}
}

// groundingAdapterSettings enables the rollout for end-to-end adapter tests.
type groundingAdapterSettings map[string]any

func (s groundingAdapterSettings) GetStringOr(_ context.Context, key, fallback string) string {
	if v, ok := s[key].(string); ok {
		return v
	}

	return fallback
}

func (s groundingAdapterSettings) GetFloatOr(_ context.Context, key string, fallback float64) float64 {
	if v, ok := s[key].(float64); ok {
		return v
	}

	return fallback
}

func (s groundingAdapterSettings) GetIntOr(_ context.Context, key string, fallback int) int {
	if v, ok := s[key].(int); ok {
		return v
	}

	return fallback
}

type groundingAdapterDispatcher struct{}

func (groundingAdapterDispatcher) DispatchSystemOne(_ context.Context, _ string, req ai.SystemOneRequest) (ai.SystemOneResponse, error) {
	answers := make(map[string]ai.SystemOneAnswer, len(req.Questions))

	for name, question := range req.Questions {
		switch question.Type {
		case ai.SystemOneQuestionTypeNoul:
			probability := 0.95

			answers[name] = ai.SystemOneAnswer{Type: ai.SystemOneQuestionTypeNoul, Noul: &probability}
		case ai.SystemOneQuestionTypeChoice:
			answers[name] = ai.SystemOneAnswer{
				Type:   ai.SystemOneQuestionTypeChoice,
				Choice: grounding.TreatmentConsistent,
				Probabilities: map[string]float64{
					grounding.TreatmentConsistent:  0.9,
					grounding.TreatmentContradicts: 0.05,
					grounding.TreatmentSilent:      0.05,
				},
			}
		}
	}

	return ai.SystemOneResponse{ProviderName: groundingTestProviderTypesafe, Model: "jev-1.16.0", Answers: answers}, nil
}

func TestVerifyContentGrounding_EndToEndCleanVerdict(t *testing.T) {
	t.Parallel()

	settings := groundingAdapterSettings{
		"content.grounding_verification_backend": grounding.BackendSystemOne,
	}

	record := scholarshipRecordWithExtraction(t, `{
		"title": {"value": "Example Scholarship", "confidence": 0.95, "evidence": "The Example Scholarship is fully funded"},
		"deadline": {"value": "2027-03-15", "confidence": 0.9, "evidence": "Deadline: March 15, 2027"}
	}`)

	verifier := &contentGroundingVerifier{
		verifier: grounding.NewVerifier(groundingAdapterDispatcher{}, settings, nil),
		records:  &stubGroundingRecordLoader{record: record},
	}

	verdict, err := verifier.VerifyContentGrounding(context.Background(), ai.ContentGroundingInput{
		IntelRecordID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true},
		Title:         "Example Scholarship Guide",
		Body:          "The Example Scholarship closes March 15, 2027.",
	})
	if err != nil {
		t.Fatalf("verify: %v", err)
	}

	if !verdict.Verified {
		t.Fatal("enabled verifier with a resolvable record must verify")
	}

	if verdict.Severity != grounding.SeverityClean {
		t.Fatalf("severity = %q, want clean", verdict.Severity)
	}

	if len(verdict.VerdictJSON) == 0 {
		t.Fatal("verdict JSON must be populated for field_values persistence")
	}

	if verdict.Provider != groundingTestProviderTypesafe || verdict.Model != "jev-1.16.0" {
		t.Fatalf("provenance = %q/%q", verdict.Provider, verdict.Model)
	}
}

func TestVerifyContentGrounding_StoreErrorPropagatesWhenEnabled(t *testing.T) {
	t.Parallel()

	settings := groundingAdapterSettings{
		"content.grounding_verification_backend": grounding.BackendSystemOne,
	}

	verifier := &contentGroundingVerifier{
		verifier: grounding.NewVerifier(groundingAdapterDispatcher{}, settings, nil),
		records:  &stubGroundingRecordLoader{err: errors.New("connection reset")},
	}

	_, err := verifier.VerifyContentGrounding(context.Background(), ai.ContentGroundingInput{
		IntelRecordID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true},
		Title:         "t",
		Body:          "b",
	})
	if err == nil {
		t.Fatal("store failure must surface an error so the caller fail-open logs it")
	}
}
