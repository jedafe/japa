// Package server — intel_external_assist.go is the server-side bridge between the agent-tool
// external-extraction lane and the System One extraction assessor. The ai
// tool package cannot import extractassist directly (the assessor's
// dispatcher interface references ai types — a direct dependency would be
// circular), so this adapter performs the conversion and the usage metering
// behind the lane-neutral ai.IntelExtractionAssessor interface.
//
// Ref: .jeos/specs/2026-12-16-intel-systemone-extraction-assist.md
// ("External extraction lane")
package server

import (
	"context"
	"fmt"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/intelligence/extractassist"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/extriple"
)

// intelExternalExtractionAssessor adapts the shared extraction assessor to
// the agent-tool lane. Metering mirrors the worker lane exactly: non-cached
// assessments record input tokens as the billable quantity under the
// lane-specific task type; cache hits are never metered.
type intelExternalExtractionAssessor struct {
	assist *extractassist.Assessor
	usage  *intelUsageRecorder
}

func (a *intelExternalExtractionAssessor) AssessExternalExtraction(ctx context.Context, schema schemas.EntitySchema, sourceURL, sourceText string, extraction extriple.Extraction) (*ai.IntelExtractionAssessment, error) {
	if a.assist == nil {
		return &ai.IntelExtractionAssessment{}, nil
	}

	outcome, err := a.assist.Assess(ctx, schema, sourceURL, sourceText, extraction)
	if err != nil {
		return nil, fmt.Errorf("extraction assist: %w", err)
	}

	if !outcome.Assessed {
		return &ai.IntelExtractionAssessment{}, nil
	}

	if outcome.Assessment != nil && !outcome.Assessment.CacheHit && a.usage != nil {
		usage := outcome.Assessment.Usage.TokenUsage()
		a.usage.recordTypeSafeSystemOne(ctx, "intel_extraction_assist_external", outcome.Assessment.Provider, outcome.Assessment.Model, outcome.Assessment.ProviderRef, usage)
	}

	confidenceBlob, evidenceBlob, blobErr := outcome.DiagnosticBlobs()
	if blobErr != nil {
		return nil, fmt.Errorf("extraction assist diagnostics: %w", blobErr)
	}

	result := &ai.IntelExtractionAssessment{
		Assessed:       true,
		Extraction:     outcome.Extraction,
		RequiresReview: outcome.RequiresReview,
		ReviewReasons:  outcome.ReviewReasons,
		ConfidenceBlob: confidenceBlob,
		EvidenceBlob:   evidenceBlob,
	}

	if outcome.Assessment != nil {
		result.CacheHit = outcome.Assessment.CacheHit
		result.Provider = outcome.Assessment.Provider
		result.Model = outcome.Assessment.Model
	}

	return result, nil
}
