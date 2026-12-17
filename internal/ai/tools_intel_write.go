// Package ai — tools_intel_write.go implements intel.extract_external, the
// write half of the external-extraction contract: an operator/agent session
// performs extraction outside the server-side AI pipeline and submits the
// structured result onto the intel record.
//
// The handler orchestrates; it does not transact. Validation is a pure
// function of the record's entity_type (extriple.ValidateExternal — strict,
// because the submitting agent can read the errors and resubmit). The merge,
// status contract, confidence recompute, and audit write run inside one
// transaction in the stores layer. Idempotency is the executor-level
// mechanism — client_operation_id is an optional schema property that
// callers should send, so keyed calls are retry-safe with no per-tool logic.
//
// The tool never approves or promotes: extraction fills the record, the
// human review queue remains the gate.
//
// Ref: .jeos/specs/2026-12-14-external-intel-extraction.md
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	gen "github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/extriple"
	"github.com/jedafe/japa/internal/intelligence/pipeline"
	intelstores "github.com/jedafe/japa/internal/intelligence/stores"
)

// intelExtractExternalMaxFields bounds one submission — the largest entity
// schema is well under 100 fields, so this only trips on malformed payloads.
const intelExtractExternalMaxFields = 200

// intelExtractExternalMaxExtractorLen bounds the extractor-identity string
// that rides the audit note.
const intelExtractExternalMaxExtractorLen = 128

type intelExtractExternalArgs struct {
	RecordID          string          `json:"record_id"`
	Extracted         json.RawMessage `json:"extracted"`
	ExternalExtractor string          `json:"external_extractor,omitempty"`
}

// IntelExtractExternalHandler returns a ToolHandler that merges externally
// produced extraction onto an intel record under validation, audit, and the
// status contract.
func IntelExtractExternalHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.IntelExtractionWriter == nil || deps.IntelQuerier == nil {
			return errorToolResultWriteFree("intel_unavailable", "intel extraction store is not configured"), nil
		}

		var a intelExtractExternalArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.RecordID == "" {
			return errorToolResultWriteFree("missing_record_id", "record_id is required"), nil
		}

		recordID, err := scanUUID(a.RecordID)
		if err != nil {
			return errorToolResultWriteFree("invalid_record_id", "record_id is not a valid UUID"), nil
		}

		if len(a.Extracted) == 0 {
			return errorToolResultWriteFree("missing_extracted", "extracted is required and must be a non-empty object of {field: {value, confidence, evidence}} triples"), nil
		}

		identity := strings.TrimSpace(a.ExternalExtractor)
		if len(identity) > intelExtractExternalMaxExtractorLen {
			return errorToolResultWriteFree("invalid_external_extractor", fmt.Sprintf("external_extractor must be at most %d characters", intelExtractExternalMaxExtractorLen)), nil
		}

		// Parse strict — flat non-triple shapes reject here with guidance.
		submitted, err := extriple.ParseExternal(a.Extracted)
		if err != nil {
			return validationFailedResult([]extriple.ValidationError{{Field: "", Message: err.Error()}}), nil
		}

		if len(submitted) > intelExtractExternalMaxFields {
			return errorToolResultWriteFree("extraction_validation_failed", fmt.Sprintf("extracted carries %d fields; the maximum is %d", len(submitted), intelExtractExternalMaxFields)), nil
		}

		// Load the record for its entity_type — validation is a pure function
		// of it. The transactional write re-locks the row; entity_type is
		// immutable in practice so the validated schema cannot drift
		// between this read and the write.
		record, err := deps.IntelQuerier.GetIntelRecord(ctx, recordID)
		if err != nil {
			return errorToolResultWriteFree("intel_record_not_found", "intel record not found"), nil
		}

		schema, ok := schemas.ForEntityType(record.EntityType)
		if !ok {
			return errorToolResultWriteFree("extraction_schema_not_found", fmt.Sprintf("no extraction schema registered for entity type %q — unvalidated extraction is never persisted", record.EntityType)), nil
		}

		cleaned, validationErrs := extriple.ValidateExternal(submitted, schema)
		if len(validationErrs) > 0 {
			return validationFailedResult(validationErrs), nil
		}

		// System One extraction assist (specs/2026-12-16-intel-systemone-extraction-assist.md
		// — "External extraction lane"). Shape validation is not semantic
		// verification: the submitting agent is outside platform control, so the
		// same hallucination pressure the worker lane guards against applies
		// here. The lane is fail-open — assessment errors and missing raw
		// documents degrade to the baseline validated write, never to a blocked
		// submission.
		assessment, mergeInput := assessExternalSubmission(ctx, deps, record, schema, cleaned)

		var verdict *intelstores.IntelExternalExtractionAssist

		if assessment != nil && assessment.Assessed {
			mergeInput = assessment.Extraction
			verdict = &intelstores.IntelExternalExtractionAssist{
				RequiresReview: assessment.RequiresReview,
				ReviewReasons:  assessment.ReviewReasons,
				ConfidenceBlob: assessment.ConfidenceBlob,
				EvidenceBlob:   assessment.EvidenceBlob,
			}
		}

		updated, err := deps.IntelExtractionWriter.ApplyExternalExtraction(ctx, recordID, userID, mergeInput, identity, verdict)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errorToolResultWriteFree("intel_record_not_found", "intel record not found"), nil
			}

			if errors.Is(err, intelstores.ErrIntelRecordTerminal) {
				return errorToolResultWriteFree("intel_record_terminal", fmt.Sprintf("extraction is pre-review data — the record status %q is outside the pre-review set; only review_required, extracted, and deduped records are valid targets", record.Status)), nil
			}

			return errorToolResultWriteFree("extraction_write_failed", fmt.Sprintf("failed to apply extraction: %v", err)), nil
		}

		// Low-latency relay hint. The durable outbox row and minutely sweep are
		// the correctness mechanism; failure here must not fail the already-
		// committed extraction write.
		if deps.TaskEnqueuer != nil {
			_ = deps.TaskEnqueuer.Enqueue(pipeline.TaskPipelineOutbox, []byte(`{}`))
		}

		return successToolResult(map[string]any{
			"id":                 uuidString(updated.ID),
			"source_id":          uuidString(updated.SourceID),
			"raw_document_id":    uuidString(updated.RawDocumentID),
			"entity_type":        updated.EntityType,
			"external_key":       updated.ExternalKey,
			"status":             updated.Status,
			"confidence_overall": updated.ConfidenceOverall,
			"freshness_score":    updated.FreshnessScore,
			"extracted":          rawOrNil(updated.Extracted),
			"extracted_at":       tsOrNil(updated.ExtractedAt),
			"last_verified_at":   tsOrNil(updated.LastVerifiedAt),
			"merged_fields":      len(cleaned),
			"review_note":        "extraction merged — records still in review require human approval; approval is never performed by this tool",
			"assist":             assistSummaryPayload(assessment),
		}), nil
	}
}

// assessExternalSubmission runs the System One assist assessment for one
// cleaned submission when the lane is wired. It returns (nil, cleaned) —
// baseline behavior — whenever the assessor is absent, the raw document
// cannot be loaded, or the assessment itself fails: failure is never treated
// as evidence against the extraction.
func assessExternalSubmission(ctx context.Context, deps *ToolDeps, record gen.IntelRecord, schema schemas.EntitySchema, cleaned extriple.Extraction) (*IntelExtractionAssessment, extriple.Extraction) {
	if deps.IntelExtractionAssessor == nil {
		return nil, cleaned
	}

	rawDoc, err := deps.IntelQuerier.GetIntelRawDocument(ctx, record.RawDocumentID)
	if err != nil {
		slog.Warn("intel.extract_external: raw document unavailable for assist, using baseline write", "record_id", record.ID.String(), "error", err)
		return nil, cleaned
	}

	assessment, err := deps.IntelExtractionAssessor.AssessExternalExtraction(ctx, schema, rawDoc.Url, string(rawDoc.Body), cleaned)
	if err != nil {
		slog.Warn("intel.extract_external: extraction assist failed, using baseline write", "record_id", record.ID.String(), "error", err)
		return nil, cleaned
	}

	if !assessment.Assessed {
		return nil, cleaned
	}

	return assessment, cleaned
}

// assistSummaryPayload renders the telemetry object the submitting agent
// reads. It is deliberately informational only — approval remains
// exclusively human regardless of what the agent does with the summary.
func assistSummaryPayload(assessment *IntelExtractionAssessment) map[string]any {
	if assessment == nil || !assessment.Assessed {
		return map[string]any{"assessed": false}
	}

	reasons := assessment.ReviewReasons
	if reasons == nil {
		reasons = []string{}
	}

	return map[string]any{
		"assessed":                    true,
		"requires_review":             assessment.RequiresReview,
		"review_reasons":              reasons,
		"cache_hit":                   assessment.CacheHit,
		systemOneTelemetryKeyProvider: assessment.Provider,
		typeSafeResponseKeyModel:      assessment.Model,
	}
}

// validationFailedResult renders the 422-contract payload: per-field details
// the submitting agent reads to correct and resubmit.
func validationFailedResult(errs []extriple.ValidationError) *ToolResult {
	fields := make([]map[string]string, 0, len(errs))
	for _, e := range errs {
		fields = append(fields, map[string]string{"field": e.Field, "error": e.Message})
	}

	// Standard tool error shape ({"error","code"}) plus the per-field detail
	// the submitting agent reads to correct and resubmit.
	payload, _ := json.Marshal(map[string]any{
		"error":  "extraction failed schema validation — correct the fields and resubmit; the failure is write-free, so the operation key was released and a same-key retry re-executes",
		"code":   "extraction_validation_failed",
		"fields": fields,
	})

	return &ToolResult{
		Status:              ToolCallStatusError,
		Content:             string(payload),
		ReleaseOperationKey: true,
	}
}
