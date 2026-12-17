// Package promoter maps intel_records to domain-specific tables.
//
// The promoter is the ONLY domain-specific step in the ingestion spine: it
// turns a validated, deduped intel_record into (or updates) a concrete
// projection row — for the scholarship domain, a scholarships row plus the
// contents guide entry that backs it.
//
// Its single most important invariant is editorial-override respect: on the
// update path, any field present in scholarships.editorial_overrides is
// skipped so a human edit always wins over a re-crawl. This is the regression
// guard that prevents the automation from silently reverting editorial work.
//
// Ref: docs/superpowers/specs/2026-08-12-japa-intelligence-system-design.md
package promoter

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
)

// Promoter maps an intel_record to a domain-specific row.
// Each domain (scholarship, …) implements its own create + update paths.
type Promoter interface {
	// Promote promotes the intel record identified by recordID, creating the
	// domain projection if it does not yet exist or updating it (respecting
	// editorial overrides) if it does.
	Promote(ctx context.Context, recordID uuid.UUID) (PromoteResult, error)
	// Entity returns the entity_type this promoter handles ("scholarship").
	Entity() string
}

// PromoteResult is the outcome of a Promote call.
type PromoteResult struct {
	// DomainID is the id of the created/updated domain projection row
	// (e.g. scholarships.id).
	DomainID uuid.UUID
	// ContentID is the id of the contents guide entry backing the projection,
	// or the zero uuid when the projection carries no guide row.
	ContentID uuid.UUID
	// Action is one of "created", "updated", or "verified".
	//   - "created": a new projection row was inserted.
	//   - "updated": an existing row was modified (auto_update logged).
	//   - "verified": the row was re-verified with no field changes; only
	//     last_verified_at + freshness_score were bumped.
	Action string
	// ChangedFields lists the domain column names that were modified on the
	// update path (empty for "created" and "verified").
	ChangedFields []string
}

// Action constants returned in PromoteResult.Action.
const (
	ActionCreated  = "created"
	ActionUpdated  = "updated"
	ActionVerified = "verified"
)

// ErrRouteToReview marks a promote failure as a *data* problem — the
// extraction is missing something the projection requires (e.g. a
// resolvable geo space for a NOT NULL FK). The promote worker catches it
// with errors.Is, flips the record to 'review_required' with a review-log
// note, and completes the task instead of burning retries on a failure no
// amount of retrying can fix. Wrap it with fmt.Errorf("...: %w",
// ErrRouteToReview) so the detail survives in the message.
var ErrRouteToReview = errors.New("route to review")

// Lifecycle/status constants shared by the domain promoters.
const (
	statusExtracted         = "extracted"
	statusDeduped           = "deduped"
	statusAutoPublished     = "auto_published"
	statusApproved          = "approved"
	statusPublished         = "published"
	statusStale             = "stale"
	statusReviewRequired    = "review_required"
	statusRejected          = "rejected"
	statusOffTopic          = "off_topic"
	overrideSourceEditorial = "editorial"
	overrideSourceIngestion = "ingestion"
	fieldTitle              = "title"
	noteAutoRecrawl         = "automatic re-crawl update"
)

// ensurePromotableIntelRecord repeats the worker's lifecycle admission check
// at the moment the promoter loads the row. The gap between those two reads
// is small but real; without this check a concurrent review_required or
// terminal transition could become the status snapshot used by the
// conditional write below and be overwritten by a stale promote delivery.
func ensurePromotableIntelRecord(record gen.IntelRecord) error {
	switch record.Status {
	case statusExtracted, statusDeduped, statusAutoPublished, statusApproved, statusPublished, statusStale:
		return nil
	default:
		return fmt.Errorf("%w: status %q is not promotable", errIntelPromoteStateChanged, record.Status)
	}
}

// intelPostProjectionStatus is the lifecycle status a projection-table
// promoter may write after a successful projection. Machine input states move
// to extracted — ADR-076's "projected, awaiting Studio editorial" state — but
// an already published or freshness-decayed publication must never be dragged
// backwards by automation. Stale verification converges back to published.
func intelPostProjectionStatus(status string) string {
	if status == statusPublished || status == statusStale {
		return statusPublished
	}

	return statusExtracted
}

// intelStatusTransitioner is the conditional status-transition surface every
// transactional promoter store must expose. It lets a promoter serialize its
// final lifecycle write against the record snapshot that admitted the promote
// task without depending on the concrete stores package.
type intelStatusTransitioner interface {
	TransitionIntelRecordStatus(ctx context.Context, id pgtype.UUID, from, to string) (bool, error)
}

// errIntelPromoteStateChanged means another lifecycle transition won while
// the promoter was writing. Returning it inside the promoter transaction
// rolls the projection write back rather than letting a stale delivery erase
// human review or terminal routing.
var errIntelPromoteStateChanged = errors.New("promoter: intel record state changed")

// transitionIntelRecordForPromotion moves the record snapshot that admitted
// this promote delivery into its post-projection status. A missed conditional
// transition is an error, not a silent no-op, because the promoter transaction
// must roll back rather than leave projection output coupled to a lifecycle
// state the row no longer owns.
func transitionIntelRecordForPromotion(ctx context.Context, tx intelStatusTransitioner, record gen.IntelRecord, target string) error {
	transitioned, err := tx.TransitionIntelRecordStatus(ctx, record.ID, record.Status, target)
	if err != nil {
		return err
	}

	if !transitioned {
		return fmt.Errorf("%w: status %q no longer %q", errIntelPromoteStateChanged, target, record.Status)
	}

	return nil
}

// intelPromotedTransitioner is the conditional promoted-marker surface used
// by content-backed promoters. Like the status transition above, a missed
// row must roll back the promoter transaction.
type intelPromotedTransitioner interface {
	TransitionIntelRecordPromoted(ctx context.Context, id, promotedRecordID pgtype.UUID, from string) (bool, error)
}

// transitionIntelRecordPromotedForPromotion atomically guards and writes the
// published promotion marker against the record snapshot that admitted this
// delivery. Unlike a guard followed by an unconditional write, the single
// conditional UPDATE both owns the row lock and performs the final state
// change, so no interleaving transition can be overwritten.
func transitionIntelRecordPromotedForPromotion(ctx context.Context, tx intelPromotedTransitioner, record gen.IntelRecord, promotedRecordID pgtype.UUID) error {
	transitioned, err := tx.TransitionIntelRecordPromoted(ctx, record.ID, promotedRecordID, record.Status)
	if err != nil {
		return err
	}

	if !transitioned {
		return fmt.Errorf("%w: published no longer %q", errIntelPromoteStateChanged, record.Status)
	}

	return nil
}
