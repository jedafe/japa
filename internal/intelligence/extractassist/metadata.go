package extractassist

import (
	"encoding/json"
	"fmt"
	"time"
)

// DiagnosticBlobs renders the extraction-time confidence/evidence diagnostic
// envelopes persisted on assisted intel_records. It returns empty objects for
// an unassessed outcome so callers can preserve the existing column behavior.
// The blobs are deliberately diagnostics rather than canonical field truth:
// the canonical extraction remains intel_records.extracted.
func (o Outcome) DiagnosticBlobs() (confidence, evidence json.RawMessage, err error) {
	if !o.Assessed || o.Assessment == nil {
		return json.RawMessage(`{}`), json.RawMessage(`{}`), nil
	}

	confidenceFields := make(map[string]fieldConfidenceDiagnostic, len(o.Assessment.Fields))
	evidenceFields := make(map[string]fieldEvidenceDiagnostic, len(o.Assessment.Fields))

	for _, field := range o.Assessment.Fields {
		confidenceFields[field.Field] = fieldConfidenceDiagnostic{
			Original: field.OriginalConfidence,
			Adjusted: field.AdjustedConfidence,
		}

		evidenceFields[field.Field] = fieldEvidenceDiagnostic{
			EvidenceExcerpt:       field.EvidenceExcerpt,
			EvidenceInSource:      field.EvidenceInSource,
			SupportProbability:    field.SupportProbability,
			EnumChoice:            field.EnumChoice,
			EnumChoiceProbability: field.EnumChoiceProbability,
			Flags:                 nonNilStrings(field.Flags),
		}
	}

	confidencePayload := confidenceDiagnostic{
		Schema:          MetadataSchemaVersion,
		OriginalOverall: o.OriginalOverall,
		AdjustedOverall: o.ConfidenceOverall,
		RequiresReview:  o.RequiresReview,
		ReviewReasons:   nonNilStrings(o.ReviewReasons),
		Fields:          confidenceFields,
		SystemOne: systemOneDiagnostic{
			Provider:               o.Assessment.Provider,
			Model:                  o.Assessment.Model,
			ProviderRef:            o.Assessment.ProviderRef,
			CacheHit:               o.Assessment.CacheHit,
			AssessedAt:             o.Assessment.AssessedAt.UTC(),
			RecordTrustProbability: o.Assessment.RecordTrustProbability,
		},
	}

	evidencePayload := evidenceDiagnostic{
		Schema: MetadataSchemaVersion,
		Fields: evidenceFields,
	}

	confidenceRaw, err := json.Marshal(confidencePayload)
	if err != nil {
		return nil, nil, fmt.Errorf("extractassist: marshal confidence diagnostics: %w", err)
	}

	evidenceRaw, err := json.Marshal(evidencePayload)
	if err != nil {
		return nil, nil, fmt.Errorf("extractassist: marshal evidence diagnostics: %w", err)
	}

	return confidenceRaw, evidenceRaw, nil
}

type confidenceDiagnostic struct {
	Schema          string                               `json:"schema"`
	OriginalOverall float32                              `json:"original_overall"`
	AdjustedOverall float32                              `json:"adjusted_overall"`
	RequiresReview  bool                                 `json:"requires_review"`
	ReviewReasons   []string                             `json:"review_reasons"`
	Fields          map[string]fieldConfidenceDiagnostic `json:"fields"`
	SystemOne       systemOneDiagnostic                  `json:"systemone"`
}

type fieldConfidenceDiagnostic struct {
	Original float64 `json:"original"`
	Adjusted float64 `json:"adjusted"`
}

type systemOneDiagnostic struct {
	Provider               string    `json:"provider"`
	Model                  string    `json:"model"`
	ProviderRef            string    `json:"provider_ref,omitempty"`
	CacheHit               bool      `json:"cache_hit"`
	AssessedAt             time.Time `json:"assessed_at"`
	RecordTrustProbability *float64  `json:"record_trust_probability"`
}

type evidenceDiagnostic struct {
	Schema string                             `json:"schema"`
	Fields map[string]fieldEvidenceDiagnostic `json:"fields"`
}

type fieldEvidenceDiagnostic struct {
	EvidenceExcerpt       string   `json:"evidence_excerpt"`
	EvidenceInSource      bool     `json:"evidence_in_source"`
	SupportProbability    *float64 `json:"support_probability"`
	EnumChoice            *string  `json:"enum_choice"`
	EnumChoiceProbability *float64 `json:"enum_choice_probability"`
	Flags                 []string `json:"flags"`
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}

	return values
}
