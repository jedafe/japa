// Package campaign — store.go wraps the sqlc-generated queries for content
// campaigns and campaign items.
//
// The Store follows the read/write pool split pattern and exposes high-level
// methods that wrap transactions internally so the service stays focused on
// business logic.
package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Store wraps the sqlc-generated queries for campaign persistence.
// All reads go through the read pool; all writes go through the write pool.
// Transactional methods use db.WithTx/WithTxResult internally.
type Store struct {
	read  *gen.Queries
	write *gen.Queries
	db    *db.DB
}

// NewStore creates a campaign store bound to the provided database pools.
func NewStore(database *db.DB) *Store {
	return &Store{
		read:  gen.New(database.Reader),
		write: gen.New(database.Writer),
		db:    database,
	}
}

// DB exposes the underlying pool for callers that need direct tx control.
func (s *Store) DB() *db.DB { return s.db }

// CreateCampaign inserts a new content_campaigns row in the 'planning' status.
func (s *Store) CreateCampaign(ctx context.Context, userID pgtype.UUID, in CreateCampaignInput) (gen.ContentCampaign, error) {
	var contentType *string
	if in.ContentType != "" {
		contentType = &in.ContentType
	}

	var targetSpaceID pgtype.UUID
	if in.TargetSpaceID != "" {
		if err := targetSpaceID.Scan(in.TargetSpaceID); err != nil {
			return gen.ContentCampaign{}, fmt.Errorf("campaign: invalid target_space_id: %w", err)
		}
	}

	var personaPool []pgtype.UUID
	if len(in.PersonaPool) > 0 {
		personaPool = make([]pgtype.UUID, 0, len(in.PersonaPool))

		for _, id := range in.PersonaPool {
			var pid pgtype.UUID
			if err := pid.Scan(id); err != nil {
				return gen.ContentCampaign{}, fmt.Errorf("campaign: invalid persona_pool id %q: %w", id, err)
			}

			personaPool = append(personaPool, pid)
		}
	}

	name := in.Name
	if name == "" {
		name = campaignNameFromPrompt(in.Prompt)
	}

	return s.write.CreateContentCampaign(ctx, gen.CreateContentCampaignParams{
		Name:                  name,
		Prompt:                in.Prompt,
		Status:                CampaignStatusPlanning,
		ContentType:           contentType,
		RequestedCount:        int32(in.Count), // #nosec
		PersonaPool:           personaPool,
		AutoProvisionPersonas: in.AutoProvisionPersonas,
		AutoAssign:            in.AutoAssign,
		TargetSpaceID:         targetSpaceID,
		TargetTags:            in.TargetTags,
		ExecutionMode:         ExecutionModeStudio,
		CreatedBy:             userID,
	})
}

// CampaignRows is the atomic campaign+items persistence result used when a
// complete external plan is imported in one transaction.
type CampaignRows struct {
	Campaign gen.ContentCampaign
	Items    []gen.ContentCampaignItem
}

// CreateExternalCampaign persists a complete host-produced campaign plan in a
// single transaction. The row starts in 'generating' because execution belongs
// to the external agent from this point forward; no Studio batch or server
// planner is involved (specs/2026-12-15-external-content-campaigns.md).
func (s *Store) CreateExternalCampaign(ctx context.Context, userID pgtype.UUID, in CreateExternalCampaignInput, plan CampaignPlanResult) (CampaignRows, error) {
	planJSON, err := json.Marshal(plan)
	if err != nil {
		return CampaignRows{}, fmt.Errorf("campaign: marshal external plan_json: %w", err)
	}

	var contentType *string
	if in.ContentType != "" {
		contentType = &in.ContentType
	}

	var targetSpaceID pgtype.UUID
	if in.TargetSpaceID != "" {
		if err := targetSpaceID.Scan(in.TargetSpaceID); err != nil {
			return CampaignRows{}, fmt.Errorf("campaign: invalid target_space_id: %w", err)
		}
	}

	personaPool := make([]pgtype.UUID, 0, len(in.Items))
	seenPersonas := make(map[string]bool, len(in.Items))
	for _, item := range in.Items {
		if seenPersonas[item.PersonaID] {
			continue
		}

		var personaID pgtype.UUID
		if err := personaID.Scan(item.PersonaID); err != nil {
			return CampaignRows{}, fmt.Errorf("campaign: invalid item persona_id %q: %w", item.PersonaID, err)
		}

		seenPersonas[item.PersonaID] = true
		personaPool = append(personaPool, personaID)
	}

	var executor *string
	if in.ExternalExecutor != "" {
		executor = &in.ExternalExecutor
	}

	name := in.Name
	if name == "" {
		name = campaignNameFromPrompt(in.Prompt)
	}

	return db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (CampaignRows, error) {
		campaign, err := q.CreateContentCampaign(ctx, gen.CreateContentCampaignParams{
			Name:                  name,
			Prompt:                in.Prompt,
			Status:                CampaignStatusGenerating,
			ContentType:           contentType,
			RequestedCount:        int32(len(in.Items)), // #nosec
			PersonaPool:           personaPool,
			AutoProvisionPersonas: false,
			AutoAssign:            false,
			TargetSpaceID:         targetSpaceID,
			TargetTags:            in.TargetTags,
			PlanJson:              planJSON,
			ExecutionMode:         ExecutionModeExternal,
			ExternalExecutor:      executor,
			CreatedBy:             userID,
		})
		if err != nil {
			return CampaignRows{}, fmt.Errorf("campaign: create external campaign: %w", err)
		}

		created := make([]gen.ContentCampaignItem, 0, len(in.Items))
		for i, item := range in.Items {
			params, perr := campaignItemParams(campaign, item, i)
			if perr != nil {
				return CampaignRows{}, perr
			}

			row, perr := q.CreateContentCampaignItem(ctx, params)
			if perr != nil {
				return CampaignRows{}, fmt.Errorf("campaign: create external campaign item: %w", perr)
			}

			created = append(created, row)
		}

		return CampaignRows{Campaign: campaign, Items: created}, nil
	})
}

// CreateCampaignItemsAndFinalize inserts the planned campaign items and
// transitions the campaign to the 'planned' status in a single transaction.
func (s *Store) CreateCampaignItemsAndFinalize(ctx context.Context, campaign gen.ContentCampaign, items []CampaignItemPlan, plan CampaignPlanResult) ([]gen.ContentCampaignItem, error) {
	planJSON, err := json.Marshal(plan)
	if err != nil {
		return nil, fmt.Errorf("campaign: marshal plan_json: %w", err)
	}

	return db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) ([]gen.ContentCampaignItem, error) {
		created := make([]gen.ContentCampaignItem, 0, len(items))

		for i, it := range items {
			params, perr := campaignItemParams(campaign, it, i)
			if perr != nil {
				return nil, perr
			}

			row, perr := q.CreateContentCampaignItem(ctx, params)
			if perr != nil {
				return nil, fmt.Errorf("campaign: create campaign item: %w", perr)
			}

			created = append(created, row)
		}

		_, perr := q.UpdateContentCampaignStatus(ctx, gen.UpdateContentCampaignStatusParams{
			ID: campaign.ID,

			Status:   CampaignStatusPlanned,
			PlanJson: planJSON,
		})
		if perr != nil {
			return nil, fmt.Errorf("campaign: finalize campaign status: %w", perr)
		}

		return created, nil
	})
}

// ItemJobLink pairs a campaign item with the studio job generated for it.
type ItemJobLink struct {
	ItemID      pgtype.UUID
	StudioJobID pgtype.UUID
}

// SyncItemFromGeneration writes a generation outcome onto an item, guarded
// to the 'queued' state — legitimate sync only ever lands mid-generation
// (ADR-076 cancellation amendment). Returns false when the item had already
// left the generation cycle and the write was refused.
func (s *Store) SyncItemFromGeneration(ctx context.Context, params gen.SyncContentCampaignItemFromGenerationParams) (bool, error) {
	rows, err := gen.New(s.db.Writer).SyncContentCampaignItemFromGeneration(ctx, params)
	if err != nil {
		return false, err
	}

	return rows > 0, nil
}

// LinkCampaignItemsToStudioJobs marks every item queued and binds it to its
// studio job in a single transaction: either all links commit or none do.
// The pre-transactional per-item loop committed partial linkages on failure,
// leaving unlinked items stuck in 'planned' forever — the generation sync
// keys on studio_job_id, so an unlinked item never transitions and the
// campaign wedges in 'generating'.
func (s *Store) LinkCampaignItemsToStudioJobs(ctx context.Context, links []ItemJobLink) error {
	_, err := db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (struct{}, error) {
		for _, l := range links {
			_, uerr := q.UpdateContentCampaignItem(ctx, gen.UpdateContentCampaignItemParams{
				ID: l.ItemID,

				Status:      ItemStatusQueued,
				StudioJobID: l.StudioJobID,
			})
			if uerr != nil {
				return struct{}{}, fmt.Errorf("campaign: link item to studio job: %w", uerr)
			}
		}

		return struct{}{}, nil
	})

	return err
}

// UpdateCampaignStatus updates a campaign's status and optional plan_json.
func (s *Store) UpdateCampaignStatus(ctx context.Context, id pgtype.UUID, status string, planJSON []byte) (gen.ContentCampaign, error) {
	return s.write.UpdateContentCampaignStatus(ctx, gen.UpdateContentCampaignStatusParams{
		ID: id,

		Status:   status,
		PlanJson: planJSON,
	})
}

// TransitionCampaignStatus performs the atomic conditional status transition
// (§104 Concurrency): the update only lands when the row is still in
// expectedStatus. pgx.ErrNoRows means a concurrent or repeated transition
// already claimed the row.
func (s *Store) TransitionCampaignStatus(ctx context.Context, id pgtype.UUID, expectedStatus, newStatus string) (gen.ContentCampaign, error) {
	return s.write.TransitionContentCampaignStatus(ctx, gen.TransitionContentCampaignStatusParams{
		ID:             id,
		ExpectedStatus: expectedStatus,
		NewStatus:      newStatus,
	})
}

// GetCampaign returns a single campaign by ID.
func (s *Store) GetCampaign(ctx context.Context, id pgtype.UUID) (gen.ContentCampaign, error) {
	return s.read.GetContentCampaign(ctx, id)
}

// GetCampaignStrong reads the campaign through the writer pool. Validation
// reads that feed a mutation decision must observe the caller's own writes:
// agent workflows chain import → attach → completion within milliseconds,
// and a replica-lagged read produces false-negative validation failures that
// the executor idempotency layer then caches as deterministic (§103
// validation-read consistency amendment).
func (s *Store) GetCampaignStrong(ctx context.Context, id pgtype.UUID) (gen.ContentCampaign, error) {
	return s.write.GetContentCampaign(ctx, id)
}

// ListCampaigns returns a paginated list of campaigns for a platform.
func (s *Store) ListCampaigns(ctx context.Context, f CampaignListFilter) ([]gen.ContentCampaign, int64, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}

	if f.Limit > 100 {
		f.Limit = 100
	}

	if f.Offset < 0 {
		f.Offset = 0
	}

	items, err := s.read.ListContentCampaigns(ctx, gen.ListContentCampaignsParams{
		Status:     f.Status,
		PageLimit:  f.Limit,
		PageOffset: f.Offset,
	})
	if err != nil {
		return nil, 0, err
	}

	total, err := s.read.CountContentCampaigns(ctx,

		f.Status,
	)
	if err != nil {
		return nil, 0, err
	}

	return items, total, nil
}

// ListCampaignItemsByCampaign returns all items for a campaign.
func (s *Store) ListCampaignItemsByCampaign(ctx context.Context, campaignID pgtype.UUID) ([]gen.ContentCampaignItem, error) {
	return s.read.ListContentCampaignItemsByCampaign(ctx,
		campaignID,
	)
}

// ListCampaignItemsByCampaignStrong reads the items through the writer pool
// for mutation-decision paths — most importantly the post-attachment
// completion check, which runs milliseconds after the final item update
// committed and would otherwise race the replica (§103 validation-read
// consistency amendment).
func (s *Store) ListCampaignItemsByCampaignStrong(ctx context.Context, campaignID pgtype.UUID) ([]gen.ContentCampaignItem, error) {
	return s.write.ListContentCampaignItemsByCampaign(ctx,
		campaignID,
	)
}

// GetCampaignItem returns a single campaign item by ID. Every caller is a
// mutation-decision path (attach validation, retry, cancel), so the read is
// writer-bound: attachment chains import → attach within milliseconds and a
// replica-lagged miss would falsely report the just-imported item as absent.
func (s *Store) GetCampaignItem(ctx context.Context, id pgtype.UUID) (gen.ContentCampaignItem, error) {
	return s.write.GetContentCampaignItem(ctx, id)
}

// GetCampaignItemByStudioJob returns the campaign item linked to a Studio job.
func (s *Store) GetCampaignItemByStudioJob(ctx context.Context, studioJobID pgtype.UUID) (gen.ContentCampaignItem, error) {
	return s.read.GetContentCampaignItemByStudioJob(ctx, studioJobID)
}

// GetCampaignItemByReviewID returns the campaign item linked to a HITL review.
// Writer-bound: the review-outcome sync runs immediately after the review
// decision commits and feeds a conditional item mutation.
func (s *Store) GetCampaignItemByReviewID(ctx context.Context, reviewID pgtype.UUID) (gen.ContentCampaignItem, error) {
	return s.write.GetContentCampaignItemByReviewID(ctx, reviewID)
}

// GetHITLReview reads a current ai_hitl_reviews row for external-outcome
// attachment validation. The generated query lives in ai_hitl.sql; wrapping
// it here keeps the campaign service behind the campaign store boundary.
// Writer-bound: hosts attach outcomes seconds after content.create_draft
// committed the review row, so a replica read can false-negative into a
// cached campaign_review_mismatch.
func (s *Store) GetHITLReview(ctx context.Context, reviewID pgtype.UUID) (gen.GetHITLReviewRow, error) {
	return s.write.GetHITLReview(ctx, reviewID)
}

// GetAIPersona reads one persona row for author-validation during external
// attachment. Writer-bound — same chained-mutation consistency rule.
func (s *Store) GetAIPersona(ctx context.Context, personaID pgtype.UUID) (gen.GetAIPersonaByIDRow, error) {
	return s.write.GetAIPersonaByID(ctx, personaID)
}

// GetContentsTarget reads the validation fields of a contents-table target.
// Writer-bound: the target draft is typically created moments before the
// attachment that validates it.
func (s *Store) GetContentsTarget(ctx context.Context, contentID pgtype.UUID) (gen.GetCampaignContentsTargetRow, error) {
	return s.write.GetCampaignContentsTarget(ctx, contentID)
}

// UpdateCampaignItemExternal conditionally attaches an external outcome.
func (s *Store) UpdateCampaignItemExternal(ctx context.Context, params gen.UpdateContentCampaignItemExternalParams) (gen.ContentCampaignItem, error) {
	return s.write.UpdateContentCampaignItemExternal(ctx, params)
}

// UpdateCampaignItemFromReview advances an item still waiting on its review.
func (s *Store) UpdateCampaignItemFromReview(ctx context.Context, params gen.UpdateContentCampaignItemFromReviewParams) (gen.ContentCampaignItem, error) {
	return s.write.UpdateContentCampaignItemFromReview(ctx, params)
}

// UpdateCampaignItem updates an item's status and optional related IDs.
func (s *Store) UpdateCampaignItem(ctx context.Context, params gen.UpdateContentCampaignItemParams) (gen.ContentCampaignItem, error) {
	return s.write.UpdateContentCampaignItem(ctx, params)
}

// ListActivePersonas returns all active personas for a platform with the
// information needed by the content planner. Replica-backed: used for
// display-only persona name mapping in read paths.
func (s *Store) ListActivePersonas(ctx context.Context) ([]gen.ListContentCampaignActivePersonasRow, error) {
	return s.read.ListContentCampaignActivePersonas(ctx)
}

// ListActivePersonasStrong reads the active persona catalog through the
// writer pool. Used by the studio default-pool build: a host that just
// provisioned personas through the governed lane must not have them missed
// by a replica-lagged read, or the deficit calculation over-provisions
// duplicates (§103 validation-read consistency).
func (s *Store) ListActivePersonasStrong(ctx context.Context) ([]gen.ListContentCampaignActivePersonasRow, error) {
	return s.write.ListContentCampaignActivePersonas(ctx)
}

// ListActivePersonasByIDs returns the active personas from a provided pool.
// Writer-bound: callers are mutation-validation paths — a host that just
// provisioned a persona and imports a campaign referencing it must not hit a
// replica-lagged false 'missing or inactive' validation failure.
func (s *Store) ListActivePersonasByIDs(ctx context.Context, ids []pgtype.UUID) ([]gen.ListContentCampaignActivePersonasByIDsRow, error) {
	return s.write.ListContentCampaignActivePersonasByIDs(ctx,

		ids,
	)
}

// SpaceStatus returns the lifecycle status of a space, or found=false when
// the space does not exist (or is soft-deleted). Writer-bound for
// chained-validation consistency: campaign import validates target spaces
// that may have been provisioned moments earlier.
func (s *Store) SpaceStatus(ctx context.Context, id pgtype.UUID) (status string, found bool, err error) {
	row, err := s.write.GetSpaceByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", false, nil
		}

		return "", false, err
	}

	return row.Status, true, nil
}

func campaignItemParams(campaign gen.ContentCampaign, it CampaignItemPlan, sortOrder int) (gen.CreateContentCampaignItemParams, error) {
	var personaID pgtype.UUID
	if err := personaID.Scan(it.PersonaID); err != nil {
		return gen.CreateContentCampaignItemParams{}, fmt.Errorf("campaign: invalid item persona_id %q: %w", it.PersonaID, err)
	}

	targetSpaceID := campaign.TargetSpaceID
	if it.TargetSpaceID != "" {
		if err := targetSpaceID.Scan(it.TargetSpaceID); err != nil {
			return gen.CreateContentCampaignItemParams{}, fmt.Errorf("campaign: invalid item target_space_id %q: %w", it.TargetSpaceID, err)
		}
	}

	targetTags := it.TargetTags
	if len(targetTags) == 0 && len(campaign.TargetTags) > 0 {
		targetTags = campaign.TargetTags
	}

	var title *string
	if it.Title != "" {
		title = &it.Title
	}

	return gen.CreateContentCampaignItemParams{
		CampaignID:    campaign.ID,
		SortOrder:     int32(sortOrder), // #nosec
		PersonaID:     personaID,
		ContentType:   it.ContentType,
		TopicPrompt:   it.TopicPrompt,
		Title:         title,
		TargetSpaceID: targetSpaceID,
		TargetTags:    targetTags,
	}, nil
}

func campaignNameFromPrompt(prompt string) string {
	runes := []rune(prompt)
	if len(runes) <= 80 {
		return prompt
	}

	return string(runes[:80])
}

// Review decision vocabulary for DecideHITLReviewAndSync.
const (
	ReviewDecisionApproved = "approved"
	ReviewDecisionRejected = "rejected"
)

// DecideHITLReviewAndSync commits a non-studio HITL review decision and the
// linked campaign item advancement in a single database transaction (§104
// external campaigns spec §8.1 — transactional coupling). A transient failure
// anywhere in the composition aborts the decision itself: the review stays
// pending and the moderator can retry, so there is no window in which the
// review is decided but the item never advances. Reviews with no linked
// campaign item commit the decision alone — the item lookup no-ops.
func (s *Store) DecideHITLReviewAndSync(ctx context.Context, reviewID, reviewerID pgtype.UUID, decision string, reason *string) error {
	return db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		var rows int64
		var err error

		switch decision {
		case ReviewDecisionApproved:
			rows, err = q.ApproveHITLReview(ctx, gen.ApproveHITLReviewParams{
				ReviewerID: reviewerID,
				ID:         reviewID,
			})
		case ReviewDecisionRejected:
			rows, err = q.RejectHITLReview(ctx, gen.RejectHITLReviewParams{
				ReviewerID: reviewerID,
				Reason:     reason,
				ID:         reviewID,
			})
		default:
			return fmt.Errorf("campaign: unknown review decision %q", decision)
		}
		if err != nil {
			return fmt.Errorf("campaign: committing review decision: %w", err)
		}
		if rows == 0 {
			return fmt.Errorf("campaign: review not found or already processed: %w", pgx.ErrNoRows)
		}

		item, err := q.GetContentCampaignItemByReviewID(ctx, reviewID)
		if errors.Is(err, pgx.ErrNoRows) {
			// No campaign linkage — the decision alone is the transaction.
			return nil
		}
		if err != nil {
			return fmt.Errorf("campaign: find item by review: %w", err)
		}

		newStatus := ItemStatusPublished
		if decision == ReviewDecisionRejected {
			newStatus = ItemStatusRejected
		}

		// Guarded write: only an item still waiting on this review may
		// advance. Zero rows (ErrNoRows) is a no-op — the item may have been
		// cancelled or retried while the review was open, and a late decision
		// must not regress the newer state.
		if _, err := q.UpdateContentCampaignItemFromReview(ctx, gen.UpdateContentCampaignItemFromReviewParams{
			ID:        item.ID,
			NewStatus: newStatus,
		}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("campaign: sync item by review: %w", err)
		}

		return completeCampaignIfTerminalTx(ctx, q, item.CampaignID)
	})
}

// completeCampaignIfTerminalTx is the transaction-scoped campaign completion
// check: when every item has reached a terminal state the campaign
// transitions generating → completed atomically. The conditional transition
// protects against a concurrent cancel/failure having claimed the row first.
func completeCampaignIfTerminalTx(ctx context.Context, q *gen.Queries, campaignID pgtype.UUID) error {
	campaign, err := q.GetContentCampaign(ctx, campaignID)
	if err != nil {
		return fmt.Errorf("campaign: completion check read: %w", err)
	}

	if campaign.Status != CampaignStatusGenerating {
		return nil
	}

	items, err := q.ListContentCampaignItemsByCampaign(ctx, campaignID)
	if err != nil {
		return fmt.Errorf("campaign: completion check items: %w", err)
	}

	for _, it := range items {
		if !terminalItemStatuses[it.Status] {
			return nil
		}
	}

	if _, err := q.TransitionContentCampaignStatus(ctx, gen.TransitionContentCampaignStatusParams{
		ID:             campaignID,
		ExpectedStatus: CampaignStatusGenerating,
		NewStatus:      CampaignStatusCompleted,
	}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("campaign: complete transition: %w", err)
	}

	return nil
}
