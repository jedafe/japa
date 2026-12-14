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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extriple"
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
func (s *Store) ApplyExternalExtraction(ctx context.Context, recordID, actorUserID pgtype.UUID, submitted extriple.Extraction, extractorIdentity string) (gen.IntelRecord, error) {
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
		status := record.Status
		if status == "review_required" && extriple.IsEmptyExtraction(record.Extracted) && extriple.HasNonNullValue(merged) {
			status = "extracted"
		}

		if err := tx.queries.UpdateIntelRecordExternalExtraction(ctx, gen.UpdateIntelRecordExternalExtractionParams{
			ID:                recordID,
			Extracted:         merged,
			ConfidenceOverall: extriple.MeanConfidence(merged),
			Status:            status,
		}); err != nil {
			return fmt.Errorf("stores: write merged extraction: %w", err)
		}

		identity := extractorIdentity
		if identity == "" {
			identity = "unknown"
		}

		note := "external extraction (" + identity + ")"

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
