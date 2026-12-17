package stores

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/pipeline"
)

// ApproveIntelRecordForPromotion atomically performs the human approval
// boundary: review_required → approved, the reviewer audit entry, and the
// durable intel:promote edge. The boolean is false when another transition
// won the race before this transaction, or when the extraction no longer
// semantically matches expectedExtracted. Returning an error means the whole
// approval rolled back, so the reviewer can retry without producing a second
// audit entry or losing the promotion edge in a crash window.
func (s *Store) ApproveIntelRecordForPromotion(ctx context.Context, recordID, reviewerID pgtype.UUID, expectedExtracted []byte, note string) (bool, error) {
	moved := false

	err := s.WithTx(ctx, func(tx *Store) error {
		// Lock the row before reading its ingestion generation. A concurrent
		// external extraction merge increments that generation; without
		// serialization the approval could commit an already-stale promote
		// payload.
		record, err := tx.GetIntelRecordForUpdate(ctx, recordID)
		if err != nil {
			return err
		}

		// Approval applies to the exact extraction the reviewer acted on. The
		// lock serializes this comparison against external extraction and
		// review edits; a semantic mismatch means another edit won first and
		// the caller must refresh rather than approve unseen data.
		if !pipeline.JSONEqual(record.Extracted, expectedExtracted) {
			return nil
		}

		payload, err := pipeline.MarshalRecordPayload(recordID.String(), "", reviewerID.String(), record.PipelineGeneration)
		if err != nil {
			return err
		}

		transitioned, err := tx.TransitionIntelRecordStatus(ctx, recordID, "review_required", "approved")
		if err != nil {
			return err
		}

		if !transitioned {
			return nil
		}

		moved = true

		if err := tx.CreateIntelReviewLog(ctx, gen.CreateIntelReviewLogParams{
			IntelRecordID: recordID,
			ActorUserID:   reviewerID,
			Action:        "approve",
			FieldChanges:  []byte(`[]`),
			Note:          &note,
		}); err != nil {
			return err
		}

		return tx.UpsertIntelPipelineOutbox(ctx, gen.UpsertIntelPipelineOutboxParams{
			DedupKey: pipeline.RecordEdgeKey(pipeline.TaskPromote, recordID.String()),
			TaskType: pipeline.TaskPromote,
			Payload:  payload,
		})
	})
	if err != nil {
		return false, fmt.Errorf("stores: approve intel record for promotion: %w", err)
	}

	return moved, nil
}

// RejectIntelRecord atomically performs the terminal human rejection boundary:
// review_required → rejected plus the reviewer audit entry. The boolean is
// false when another transition won first. Unlike approval there is no machine
// downstream edge; rejection is terminal for automation.
func (s *Store) RejectIntelRecord(ctx context.Context, recordID, reviewerID pgtype.UUID, note string) (bool, error) {
	moved := false

	err := s.WithTx(ctx, func(tx *Store) error {
		if _, err := tx.GetIntelRecordForUpdate(ctx, recordID); err != nil {
			return err
		}

		transitioned, err := tx.TransitionIntelRecordStatus(ctx, recordID, "review_required", "rejected")
		if err != nil {
			return err
		}

		if !transitioned {
			return nil
		}

		moved = true

		return tx.CreateIntelReviewLog(ctx, gen.CreateIntelReviewLogParams{
			IntelRecordID: recordID,
			ActorUserID:   reviewerID,
			Action:        "reject",
			FieldChanges:  []byte(`[]`),
			Note:          &note,
		})
	})
	if err != nil {
		return false, fmt.Errorf("stores: reject intel record: %w", err)
	}

	return moved, nil
}

// ErrIntelReviewEditTerminal is returned when a reviewer edit targets a
// terminal record state where extraction mutation has no downstream meaning.
var ErrIntelReviewEditTerminal = errors.New("stores: intel record status is terminal for review edit")

// IntelReviewEditResult carries the response metadata produced by the atomic
// review-edit transaction.
type IntelReviewEditResult struct {
	ScholarshipID  pgtype.UUID
	OverrideSource string
}

// mergeIntelReviewEditFields merges reviewer-submitted fields into an existing
// JSON object while preserving untouched keys. This deliberately mirrors the
// pre-existing endpoint semantics: the body values are stored verbatim, and
// projection-table editorial-overrides use the same object shape.
func mergeIntelReviewEditFields(existing []byte, newFields map[string]json.RawMessage) []byte {
	merged := make(map[string]json.RawMessage)
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &merged)
	}

	for key, value := range newFields {
		merged[key] = value
	}

	out, err := json.Marshal(merged)
	if err != nil {
		return []byte(`{}`)
	}

	return out
}

// writeReviewEditPipelineEdgeTx refreshes the durable downstream edge when a
// human edit materially changes a row whose lifecycle is still machine- or
// approval-actionable. Without this replacement edge the older generationed
// delivery would be skipped as stale and an approved row could strand even
// though the reviewer intentionally edited it before promotion.
func writeReviewEditPipelineEdgeTx(ctx context.Context, tx *Store, record gen.IntelRecord, merged []byte, reviewerID pgtype.UUID) error {
	if pipeline.JSONEqual(record.Extracted, merged) {
		return nil
	}

	projected, err := intelProjectionLinkExistsTx(ctx, tx, record.ID)
	if err != nil {
		return err
	}

	edgeTask, err := reviewEditEdgeTaskTx(ctx, tx, record, projected)
	if err != nil {
		return err
	}

	if edgeTask == "" {
		return nil
	}

	// Reviewer provenance rides the promote edge only when a human-owned
	// decision (approved/published) re-enters promotion; machine-state rows
	// re-enter the pipeline without it.
	reviewer := ""

	if record.Status == "approved" || record.Status == "published" {
		reviewer = reviewerID.String()
	}

	rawDoc, err := tx.GetIntelRawDocument(ctx, record.RawDocumentID)
	if err != nil {
		return fmt.Errorf("stores: load raw document for review-edit edge: %w", err)
	}

	channelID := ""
	if rawDoc.ChannelID.Valid {
		channelID = rawDoc.ChannelID.String()
	}

	// The row is locked through the extraction update, so the conditional
	// generation increment writes exactly locked generation + one.
	payload, err := pipeline.MarshalRecordPayload(record.ID.String(), channelID, reviewer, record.PipelineGeneration+1)
	if err != nil {
		return err
	}

	if err := tx.UpsertIntelPipelineOutbox(ctx, gen.UpsertIntelPipelineOutboxParams{
		DedupKey: pipeline.RecordEdgeKey(edgeTask, record.ID.String()),
		TaskType: edgeTask,
		Payload:  payload,
	}); err != nil {
		return fmt.Errorf("stores: write review-edit pipeline edge: %w", err)
	}

	return nil
}

// intelProjectionLinkExistsTx reports whether the record already has a
// projection link — the authoritative projected marker — inside the review
// edit transaction.
func intelProjectionLinkExistsTx(ctx context.Context, tx *Store, recordID pgtype.UUID) (bool, error) {
	if _, err := tx.GetIntelProjectionLink(ctx, recordID); err == nil {
		return true, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("stores: check projection link after review edit: %w", err)
	}

	return false, nil
}

// reviewEditEdgeTaskTx resolves which durable downstream edge (if any) a
// material review edit writes for the record's current lifecycle state,
// reopening an unprojected auto_published row back to extracted when the
// edit invalidates its machine approval. The empty task means the row stays
// human-owned and no machine edge is written; terminal statuses are rejected
// before this helper runs.
func reviewEditEdgeTaskTx(ctx context.Context, tx *Store, record gen.IntelRecord, projected bool) (string, error) {
	switch record.Status {
	case "approved", "published":
		// An approved row re-enters promotion directly; a published
		// scholarship correction must refresh the live projection, not
		// merely record override metadata. The value-bearing override is
		// applied by the scholarship promoter on this durable re-promotion
		// edge.
		return pipeline.TaskPromote, nil
	case "extracted", "deduped", "auto_published":
		if projected {
			return pipeline.TaskPromote, nil
		}

		// auto_published is approval for the pre-edit payload. A material
		// human edit invalidates that machine decision, so the row re-enters
		// at dedup as extracted rather than skipping the gate or becoming a
		// stranded dedup delivery (dedup only accepts extracted/deduped).
		if record.Status == "auto_published" {
			transitioned, err := tx.TransitionIntelRecordStatus(ctx, record.ID, "auto_published", "extracted")
			if err != nil {
				return "", err
			}

			if !transitioned {
				return "", fmt.Errorf("stores: review edit could not reopen auto_published record %s", record.ID.String())
			}
		}

		return pipeline.TaskDedup, nil
	default:
		// review_required remains human-owned and receives no machine edge.
		return "", nil
	}
}

// mirrorReviewEditToScholarshipTx mirrors value-bearing review edits into
// the scholarship projection's editorial overrides when that projection
// already exists, so the next re-crawl keeps treating the reviewer's values
// as authoritative. Non-scholarship rows and scholarship rows without a
// projection yet are no-ops.
func mirrorReviewEditToScholarshipTx(ctx context.Context, tx *Store, record gen.IntelRecord, fields map[string]json.RawMessage, result *IntelReviewEditResult) error {
	if record.EntityType != "scholarship" {
		return nil
	}

	scholarship, err := tx.GetScholarshipByIntelRecord(ctx, record.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}

	if err != nil {
		return err
	}

	mergedOverrides := mergeIntelReviewEditFields(scholarship.EditorialOverrides, fields)
	if err := tx.UpdateScholarshipEditorialOverrides(ctx, scholarship.ID, mergedOverrides); err != nil {
		return err
	}

	result.ScholarshipID = scholarship.ID

	result.OverrideSource = "editorial"
	if scholarship.OverrideSource == "editorial" || scholarship.OverrideSource == "mixed" {
		result.OverrideSource = "mixed"
	}

	return nil
}

// ApplyIntelReviewEdit atomically applies a human extraction edit, mirrors it
// into the scholarship projection override contract when that projection
// already exists, and writes the reviewer audit entry. Locking the intel row
// serializes the merge against re-crawls/external extraction, and the shared
// extraction update increments pipeline_generation only when the semantic
// extracted JSON actually changes. An error rolls back every write, so a
// reviewer never sees a successful extraction edit with its projection mirror
// or audit entry silently missing.
func (s *Store) ApplyIntelReviewEdit(ctx context.Context, recordID, reviewerID pgtype.UUID, fields map[string]json.RawMessage, note string) (IntelReviewEditResult, error) {
	var result IntelReviewEditResult

	err := s.WithTx(ctx, func(tx *Store) error {
		record, err := tx.GetIntelRecordForUpdate(ctx, recordID)
		if err != nil {
			return err
		}

		switch record.Status {
		case "rejected", "stale", "off_topic":
			return fmt.Errorf("%w: status %q", ErrIntelReviewEditTerminal, record.Status)
		}

		mergedExtracted := mergeIntelReviewEditFields(record.Extracted, fields)
		if err := tx.UpdateIntelRecordExtracted(ctx, gen.UpdateIntelRecordExtractedParams{
			ID:        recordID,
			Extracted: mergedExtracted,
		}); err != nil {
			return err
		}

		if err := writeReviewEditPipelineEdgeTx(ctx, tx, record, mergedExtracted, reviewerID); err != nil {
			return err
		}

		if err := mirrorReviewEditToScholarshipTx(ctx, tx, record, fields, &result); err != nil {
			return err
		}

		fieldChangesJSON, err := json.Marshal(fields)
		if err != nil {
			return fmt.Errorf("marshal review edit audit fields: %w", err)
		}

		return tx.CreateIntelReviewLog(ctx, gen.CreateIntelReviewLogParams{
			IntelRecordID: recordID,
			ActorUserID:   reviewerID,
			Action:        "edit",
			FieldChanges:  fieldChangesJSON,
			Note:          &note,
		})
	})
	if err != nil {
		return IntelReviewEditResult{}, fmt.Errorf("stores: apply intel review edit: %w", err)
	}

	return result, nil
}
