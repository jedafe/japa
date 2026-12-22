// external_extraction.go — the transactional write path for externally
// produced intel extraction (specs/2026-12-14-external-intel-extraction.md).
//
// Everything runs inside one transaction: lock the record, enforce the
// status contract, merge the validated submission, recompute
// confidence_overall, update the row, and write the review-log audit entry.
// Validation of the submission itself is a pure function of the record's
// entity_type and happens in the caller (the agent tool handler) before
// this write — see extriple.ValidateExternal.
package stores

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/extriple"
	"github.com/jedafe/japa/internal/intelligence/pipeline"
)

// ErrIntelRecordTerminal is returned when external extraction targets a
// record whose status is outside the pre-review set — approved, published,
// auto_published, rejected, stale, or off_topic. Extraction is pre-review
// data; mutating it after the human review act or after promotion subverts
// the review contract. The agent layer maps this to 409
// intel_record_terminal.
var ErrIntelRecordTerminal = errors.New("stores: intel record status is terminal for extraction")

// externalExtractionTargetStatuses are the only statuses external extraction
// may write to — the pre-review pipeline stages.
var externalExtractionTargetStatuses = map[string]bool{
	"review_required": true,
	"extracted":       true,
	"deduped":         true,
}

// writeExternalExtractionPipelineEdgeTx commits the downstream edge for a
// materially changed machine-owned external extraction. Unprojected rows
// restart at dedup; projected rows re-enter the idempotent promoter. Rows
// still owned by review receive no machine edge.
func writeExternalExtractionPipelineEdgeTx(ctx context.Context, tx *Store, record gen.IntelRecord, merged []byte, status string) error {
	materiallyChanged := !pipeline.JSONEqual(record.Extracted, merged)
	if !materiallyChanged || status == "review_required" {
		return nil
	}

	// The row is locked for the whole merge/write/edge transaction, so the
	// generation written by UpdateIntelRecordExternalExtraction is exactly the
	// locked generation plus one.
	generation := record.PipelineGeneration + 1

	projected := false
	if _, err := tx.GetIntelProjectionLink(ctx, record.ID); err == nil {
		projected = true
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("stores: check projection link: %w", err)
	}

	edgeTask := pipeline.TaskDedup
	if projected {
		edgeTask = pipeline.TaskPromote
	}

	rawDoc, err := tx.GetIntelRawDocument(ctx, record.RawDocumentID)
	if err != nil {
		return fmt.Errorf("stores: load raw document for pipeline handoff: %w", err)
	}

	channelID := ""
	if rawDoc.ChannelID.Valid {
		channelID = rawDoc.ChannelID.String()
	}

	payload, err := pipeline.MarshalRecordPayload(record.ID.String(), channelID, "", generation)
	if err != nil {
		return err
	}

	if err := tx.UpsertIntelPipelineOutbox(ctx, gen.UpsertIntelPipelineOutboxParams{
		DedupKey: pipeline.RecordEdgeKey(edgeTask, record.ID.String()),
		TaskType: edgeTask,
		Payload:  payload,
	}); err != nil {
		return fmt.Errorf("stores: write pipeline handoff edge: %w", err)
	}

	return nil
}

// IntelExternalExtractionAssist carries the System One extraction-assist
// verdict for one submission into the merge write. It is the single owner of
// the verdict type: the agent-tool layer references it through this package
// because the reverse import would be circular. nil means the write is
// unassessed.
//
// Ref: specs/2026-12-16-intel-systemone-extraction-assist.md ("External
// extraction lane").
type IntelExternalExtractionAssist struct {
	RequiresReview bool
	ReviewReasons  []string
	ConfidenceBlob json.RawMessage
	EvidenceBlob   json.RawMessage
}

// ApplyExternalExtraction merges externally produced extraction onto an
// intel record inside one transaction and returns the updated row.
//
//   - record locked FOR UPDATE — serializes against concurrent review edits
//   - status contract enforced (ErrIntelRecordTerminal)
//   - per-field merge: submitted fields overwrite, absent fields preserved
//   - review_required stubs advance to extracted only when the merged
//     payload carries real data (spec step 6)
//   - confidence_overall recomputed across the merged payload
//   - intel_review_log row written action='edit' — same action the human
//     review-edit path uses, because external extraction IS a review edit
//     performed by machine
//
// submitted must already be schema-validated and type-coerced by
// extriple.ValidateExternal. actorUserID is the authenticated key owner — a
// delegated-credential write IS the owner's act (intel_review_log has no
// actor-type column). extractorIdentity rides the audit note, e.g.
// "japa-publisher/0.3", defaulting to "unknown" when empty.
func (s *Store) ApplyExternalExtraction(ctx context.Context, recordID, actorUserID pgtype.UUID, submitted extriple.Extraction, extractorIdentity string, assist *IntelExternalExtractionAssist) (gen.IntelRecord, error) {
	var updated gen.IntelRecord

	err := s.WithTx(ctx, func(tx *Store) error {
		record, err := tx.queries.GetIntelRecordForUpdate(ctx, recordID)
		if err != nil {
			return fmt.Errorf("stores: lock intel record: %w", err)
		}

		if !externalExtractionTargetStatuses[record.Status] {
			return fmt.Errorf("%w: status %q", ErrIntelRecordTerminal, record.Status)
		}

		merged, err := extriple.MergeExtracted(record.Extracted, submitted)
		if err != nil {
			return fmt.Errorf("stores: merge extraction: %w", err)
		}

		// Spec step 6: advance review_required → extracted only for the
		// stub-repair case — the record's extraction was empty AND the merged
		// payload now carries real (non-null) data. A review_required record
		// with pre-existing extraction was routed to humans deliberately
		// (e.g. kicked back for correction); advancing it would subvert that
		// routing. An all-null submission is honest nothing-to-extract
		// signal, not data — the record keeps its place in the human queue.
		status := resolveExternalExtractionStatus(record, merged, assist)

		confidenceBlob, evidenceBlob := externalWriteDiagnostics(record, submitted, assist)

		confidenceOverall := extriple.MeanConfidence(merged)
		if schema, ok := schemas.ForEntityType(record.EntityType); ok {
			confidenceOverall = extriple.MeanSchemaConfidence(merged, schema)
		}

		if err := tx.queries.UpdateIntelRecordExternalExtraction(ctx, gen.UpdateIntelRecordExternalExtractionParams{
			ID:                recordID,
			Extracted:         merged,
			ConfidenceOverall: confidenceOverall,
			Status:            status,
			Confidence:        confidenceBlob,
			Evidence:          evidenceBlob,
		}); err != nil {
			return fmt.Errorf("stores: write merged extraction: %w", err)
		}

		identity := extractorIdentity
		if identity == "" {
			identity = "unknown"
		}

		note := externalExtractionAuditNote(identity, assist)

		submittedJSON, err := json.Marshal(submitted)
		if err != nil {
			return fmt.Errorf("stores: marshal audit fields: %w", err)
		}

		if err := tx.queries.CreateIntelReviewLog(ctx, gen.CreateIntelReviewLogParams{
			IntelRecordID: recordID,
			ActorUserID:   actorUserID,
			Action:        "edit",
			FieldChanges:  submittedJSON,
			Note:          &note,
		}); err != nil {
			return fmt.Errorf("stores: write review log: %w", err)
		}

		if err := writeExternalExtractionPipelineEdgeTx(ctx, tx, record, merged, status); err != nil {
			return err
		}

		updated, err = tx.queries.GetIntelRecord(ctx, recordID)
		if err != nil {
			return fmt.Errorf("stores: reload updated record: %w", err)
		}

		return nil
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.IntelRecord{}, pgx.ErrNoRows
		}

		return gen.IntelRecord{}, err
	}

	return updated, nil
}

// resolveExternalExtractionStatus computes the post-merge pipeline status.
// The stub-repair advance (review_required → extracted) applies only when
// the record's extraction was empty and the merged payload carries real
// data. Extraction-assist review routing pressure overrides the advance: a
// decisively suspect submission parks the row in the human queue even when
// it targets an extracted/deduped record. This is routing, not rejection —
// the human review act re-decides, and the generation increment invalidates
// in-flight automation edges.
func resolveExternalExtractionStatus(record gen.IntelRecord, merged json.RawMessage, assist *IntelExternalExtractionAssist) string {
	if assist != nil && assist.RequiresReview {
		return "review_required"
	}

	if record.Status == "review_required" && extriple.IsEmptyExtraction(record.Extracted) && extriple.HasNonNullValue(merged) {
		return "extracted"
	}

	return record.Status
}

// externalWriteDiagnostics computes the merged per-field diagnostic blobs
// for the write. Submitted-but-unassessed fields always drop their stale
// entries — a diagnostic must never describe a replaced value — whether or
// not an assessment ran.
func externalWriteDiagnostics(record gen.IntelRecord, submitted extriple.Extraction, assist *IntelExternalExtractionAssist) (confidence, evidence json.RawMessage) {
	submittedFields := make([]string, 0, len(submitted))
	for field := range submitted {
		submittedFields = append(submittedFields, field)
	}

	var assistConfidence, assistEvidence json.RawMessage
	if assist != nil {
		assistConfidence = assist.ConfidenceBlob
		assistEvidence = assist.EvidenceBlob
	}

	return mergeAssistDiagnosticBlob(record.Confidence, assistConfidence, submittedFields),
		mergeAssistDiagnosticBlob(record.Evidence, assistEvidence, submittedFields)
}

// externalExtractionAuditNote renders the review-log note. Assessed writes
// name both lanes so a reviewer can distinguish verified submissions from
// unverified ones at a glance.
func externalExtractionAuditNote(identity string, assist *IntelExternalExtractionAssist) string {
	note := "external extraction (" + identity + ")"

	if assist == nil {
		return note
	}

	if len(assist.ReviewReasons) > 0 {
		return note + "; systemone assist: " + strings.Join(assist.ReviewReasons, ",")
	}

	return note + "; systemone assist: pass"
}

// mergeAssistDiagnosticBlob maintains the per-field diagnostic invariant:
// reviewer-facing diagnostics always describe the current extraction values,
// or are absent. The envelopes are keyed per extraction field; the merge
// overwrites entries for fields assessed in this submission, drops entries
// for overwritten-but-unassessed fields (a stale diagnostic must never
// describe a replaced value), and preserves entries for untouched fields.
// Top-level scalar keys track the most recent assessment when one ran.
func mergeAssistDiagnosticBlob(existing, verdict json.RawMessage, submittedFields []string) json.RawMessage {
	base := map[string]any{}
	if len(existing) > 0 {
		// A legacy/foreign shape degrades to key-level preservation: whatever
		// fails to parse as an object is replaced rather than crashing the
		// write path it decorates.
		_ = json.Unmarshal(existing, &base)
	}

	fields, _ := base["fields"].(map[string]any)
	if fields == nil {
		fields = map[string]any{}
	}

	verdictFields, verdictPresent := mergeAssistVerdictEnvelope(base, verdict)

	for _, field := range submittedFields {
		if verdictFields != nil {
			if entry, ok := verdictFields[field]; ok {
				fields[field] = entry
				continue
			}
		}

		delete(fields, field)
	}

	if len(fields) > 0 || verdictPresent {
		base["fields"] = fields
	} else {
		delete(base, "fields")
	}

	raw, err := json.Marshal(base)
	if err != nil {
		return json.RawMessage(`{}`)
	}

	return raw
}

// mergeAssistVerdictEnvelope folds the latest assessment envelope into base:
// non-fields top-level scalars track the most recent assessment, while the
// per-field entries are returned separately so the caller can apply the
// overwrite-or-drop invariant field by field. The second return value is
// false when no parseable verdict was supplied.
func mergeAssistVerdictEnvelope(base map[string]any, verdict json.RawMessage) (map[string]any, bool) {
	if len(verdict) == 0 {
		return nil, false
	}

	vb := map[string]any{}
	if err := json.Unmarshal(verdict, &vb); err != nil {
		return nil, false
	}

	var verdictFields map[string]any

	for k, v := range vb {
		if k == "fields" {
			if vf, ok := v.(map[string]any); ok {
				verdictFields = vf
			}

			continue
		}

		base[k] = v
	}

	return verdictFields, true
}
