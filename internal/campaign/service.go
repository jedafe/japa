// Package campaign — service.go implements the campaign business logic.
//
// Service handles campaign creation, AI planning, persona auto-provisioning,
// Studio batch dispatch, and status transitions. It enforces the hard persona
// uniqueness rule and validates all AI plan output before persisting it.
package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/personas"
	"github.com/jedafe/japa/internal/studio"
)

// ErrPersonaPoolTooSmall is returned when the available active persona pool is
// smaller than the requested campaign count and auto-provision is disabled or
// the caller lacks permission.
var ErrPersonaPoolTooSmall = errors.New("persona_pool_too_small")

// ErrInvalidContentType is returned when a pinned campaign content_type is
// not a type the Studio generation pipeline can produce (§104 content_type
// amendment, 2026-12-12). The token doubles as the machine-readable error
// code on both the REST and agent-tool surfaces.
var ErrInvalidContentType = errors.New("invalid_content_type")

// ErrDisabled is returned when the campaign.enabled feature flag is off →
// 404 campaign_disabled (ADR-042).
var ErrDisabled = errors.New("campaign: feature is disabled")

// ErrInvalidExecutionMode is returned when a Studio-only operation is attempted
// on an external campaign (or the reverse).
var ErrInvalidExecutionMode = errors.New("invalid_execution_mode")

// ErrDuplicatePersona is returned when an imported external plan assigns the
// same persona to more than one item.
var ErrDuplicatePersona = errors.New("duplicate_persona")

// ErrInvalidPersona is returned when an imported external plan references a
// missing or inactive persona.
var ErrInvalidPersona = errors.New("invalid_persona")

// ErrInvalidTargetSpace is returned when a campaign or item target space does
// not exist.
var ErrInvalidTargetSpace = errors.New("invalid_target_space")

// ErrInvalidTargetTable is returned when an external outcome uses a malformed
// polymorphic target-table token.
var ErrInvalidTargetTable = errors.New("invalid_target_table")

// ErrCampaignReviewMismatch is returned when a supplied HITL review does not
// exist or does not match the attached target/item/status.
var ErrCampaignReviewMismatch = errors.New("campaign_review_mismatch")

// ErrCampaignTargetMismatch is returned when a contents target does not match
// the item type, persona authorship, or claimed state.
var ErrCampaignTargetMismatch = errors.New("campaign_target_mismatch")

// storer is the storage interface required by the service. The concrete
// *Store satisfies it; tests can provide a fake implementation.
type storer interface {
	CreateCampaign(ctx context.Context, userID pgtype.UUID, in CreateCampaignInput) (gen.ContentCampaign, error)
	CreateExternalCampaign(ctx context.Context, userID pgtype.UUID, in CreateExternalCampaignInput, plan CampaignPlanResult) (CampaignRows, error)
	CreateCampaignItemsAndFinalize(ctx context.Context, campaign gen.ContentCampaign, items []CampaignItemPlan, plan CampaignPlanResult) ([]gen.ContentCampaignItem, error)
	UpdateCampaignStatus(ctx context.Context, id pgtype.UUID, status string, planJSON []byte) (gen.ContentCampaign, error)
	TransitionCampaignStatus(ctx context.Context, id pgtype.UUID, expectedStatus, newStatus string) (gen.ContentCampaign, error)
	GetCampaign(ctx context.Context, id pgtype.UUID) (gen.ContentCampaign, error)
	GetCampaignStrong(ctx context.Context, id pgtype.UUID) (gen.ContentCampaign, error)
	ListCampaigns(ctx context.Context, f CampaignListFilter) ([]gen.ContentCampaign, int64, error)
	ListCampaignItemsByCampaign(ctx context.Context, campaignID pgtype.UUID) ([]gen.ContentCampaignItem, error)
	ListCampaignItemsByCampaignStrong(ctx context.Context, campaignID pgtype.UUID) ([]gen.ContentCampaignItem, error)
	GetCampaignItem(ctx context.Context, id pgtype.UUID) (gen.ContentCampaignItem, error)
	GetCampaignItemByStudioJob(ctx context.Context, studioJobID pgtype.UUID) (gen.ContentCampaignItem, error)
	GetCampaignItemByReviewID(ctx context.Context, reviewID pgtype.UUID) (gen.ContentCampaignItem, error)
	GetHITLReview(ctx context.Context, reviewID pgtype.UUID) (gen.GetHITLReviewRow, error)
	GetAIPersona(ctx context.Context, personaID pgtype.UUID) (gen.GetAIPersonaByIDRow, error)
	GetContentsTarget(ctx context.Context, contentID pgtype.UUID) (gen.GetCampaignContentsTargetRow, error)
	UpdateCampaignItem(ctx context.Context, params gen.UpdateContentCampaignItemParams) (gen.ContentCampaignItem, error)
	UpdateCampaignItemExternal(ctx context.Context, params gen.UpdateContentCampaignItemExternalParams) (gen.ContentCampaignItem, error)
	UpdateCampaignItemFromReview(ctx context.Context, params gen.UpdateContentCampaignItemFromReviewParams) (gen.ContentCampaignItem, error)
	DecideHITLReviewAndSync(ctx context.Context, reviewID, reviewerID pgtype.UUID, decision string, reason *string) error
	SyncItemFromGeneration(ctx context.Context, params gen.SyncContentCampaignItemFromGenerationParams) (bool, error)
	LinkCampaignItemsToStudioJobs(ctx context.Context, links []ItemJobLink) error
	ListActivePersonas(ctx context.Context) ([]gen.ListContentCampaignActivePersonasRow, error)
	ListActivePersonasStrong(ctx context.Context) ([]gen.ListContentCampaignActivePersonasRow, error)
	ListActivePersonasByIDs(ctx context.Context, ids []pgtype.UUID) ([]gen.ListContentCampaignActivePersonasByIDsRow, error)
	SpaceStatus(ctx context.Context, id pgtype.UUID) (status string, found bool, err error)
}

// personaProvisioner is the subset of the personas service the campaign layer
// uses to auto-provision missing personas.
type personaProvisioner interface {
	ProvisionPersonas(ctx context.Context, adminUserID pgtype.UUID, inputs []personas.PersonaInput) ([]personas.ProvisionResult, error)
}

// studioService is the subset of the studio service the campaign layer uses to
// create batches, retry jobs, and cancel jobs.
type studioService interface {
	CreateBatch(ctx context.Context, createdBy pgtype.UUID, in studio.CreateBatchInput) (studio.Batch, []studio.Job, error)
	RetryJob(ctx context.Context, id pgtype.UUID) error
	CancelJob(ctx context.Context, id pgtype.UUID) error
	ListContentTypes(ctx context.Context) studio.ContentTypeResponse
}

// permissionChecker is the RBAC resolver subset used to gate auto-provision.
type permissionChecker interface {
	HasPermission(ctx context.Context, userID pgtype.UUID, permKey string) bool
}

// settingsReader is the system settings subset the service needs.
type settingsReader interface {
	GetIntOr(ctx context.Context, key string, fallback int) int
	GetBoolOr(ctx context.Context, key string, fallback bool) bool
	GetStringOr(ctx context.Context, key, fallback string) string
}

// FeatureChecker resolves feature flag state from the feature_flags table —
// the single source of truth for feature reachability.
type FeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// Service implements the content campaign business logic.
type Service struct {
	store    storer
	planner  Planner
	personas personaProvisioner
	studio   studioService
	perms    permissionChecker
	settings settingsReader
	checker  FeatureChecker
}

// NewService creates a campaign service backed by the given dependencies.
func NewService(store storer, planner Planner, personas personaProvisioner, studio studioService, perms permissionChecker, settings settingsReader) *Service {
	return &Service{
		store:    store,
		planner:  planner,
		personas: personas,
		studio:   studio,
		perms:    perms,
		settings: settings,
	}
}

// CreateCampaign validates the input, creates a campaign row, plans it, and
// optionally runs it immediately.
func (s *Service) CreateCampaign(ctx context.Context, userID pgtype.UUID, in CreateCampaignInput) (Campaign, []CampaignItem, error) {
	if !s.isEnabled(ctx) {
		return Campaign{}, nil, ErrDisabled
	}

	if err := s.validateCount(ctx, in.Count); err != nil {
		return Campaign{}, nil, err
	}

	if in.TargetSpaceID != "" {
		if err := s.validateTargetSpace(ctx, in.TargetSpaceID); err != nil {
			return Campaign{}, nil, err
		}
	}

	if err := s.validateContentType(ctx, in.ContentType); err != nil {
		return Campaign{}, nil, err
	}

	campaign, err := s.store.CreateCampaign(ctx, userID, in)
	if err != nil {
		return Campaign{}, nil, fmt.Errorf("campaign: create campaign: %w", err)
	}

	planned, items, err := s.PlanCampaign(ctx, userID, campaign.ID)
	if err != nil {
		return planned, nil, err
	}

	if in.RunImmediately {
		if s.perms == nil || !s.perms.HasPermission(ctx, userID, "campaign.run") {
			return planned, items, fmt.Errorf("campaign: %w: run immediately requires campaign.run permission", errpkg.ErrForbidden)
		}

		if _, _, err := s.RunCampaign(ctx, userID, campaign.ID); err != nil {
			// Run failure is logged but the campaign is still planned. The caller
			// can call /run again.
			slog.Warn("campaign: run immediately failed after plan", "campaign_id", campaign.ID, "error", err)
		}
		// Reload so the returned campaign and items reflect the latest state.
		// Writer-bound: the plan/run mutations committed moments ago and this
		// is the post-mutation confirmation read inside the mutation response.
		reloaded, reloadedItems, reloadErr := s.getCampaign(ctx, campaign.ID, true)
		if reloadErr != nil {
			slog.Warn("campaign: reload after run failed", "campaign_id", campaign.ID, "error", reloadErr)
		} else {
			planned, items = reloaded, reloadedItems
		}
	}

	return planned, items, nil
}

// CreateExternalCampaign validates and imports a complete host-produced
// campaign plan. Unlike CreateCampaign it performs no server-side planning,
// persona generation, or Studio dispatch: the external agent host is the
// cognitive worker, while the platform validates and persists the resulting
// first-class campaign rows (specs/2026-12-15-external-content-campaigns.md).
func (s *Service) CreateExternalCampaign(ctx context.Context, userID pgtype.UUID, in CreateExternalCampaignInput) (Campaign, []CampaignItem, error) {
	if !s.isEnabled(ctx) {
		return Campaign{}, nil, ErrDisabled
	}

	in.Prompt = strings.TrimSpace(in.Prompt)
	if in.Prompt == "" {
		return Campaign{}, nil, fmt.Errorf("campaign: %w: prompt is required", errpkg.ErrRequired)
	}

	if blankWhenPresent(in.Name) {
		return Campaign{}, nil, fmt.Errorf("campaign: %w: name cannot be whitespace-only", errpkg.ErrInvalid)
	}
	if blankWhenPresent(in.ContentType) {
		return Campaign{}, nil, fmt.Errorf("campaign: %w: content_type cannot be whitespace-only", errpkg.ErrInvalid)
	}
	if blankWhenPresent(in.ExternalExecutor) {
		return Campaign{}, nil, fmt.Errorf("campaign: %w: external_executor cannot be whitespace-only", errpkg.ErrInvalid)
	}
	if blankWhenPresent(in.TargetSpaceID) {
		return Campaign{}, nil, fmt.Errorf("campaign: %w: target_space_id cannot be whitespace-only", errpkg.ErrInvalid)
	}

	in.Name = strings.TrimSpace(in.Name)
	in.ContentType = strings.TrimSpace(in.ContentType)
	in.ExternalExecutor = strings.TrimSpace(in.ExternalExecutor)
	in.TargetSpaceID = strings.TrimSpace(in.TargetSpaceID)
	if len(in.ExternalExecutor) > 128 {
		return Campaign{}, nil, fmt.Errorf("campaign: %w: external_executor must be at most 128 characters", errpkg.ErrInvalid)
	}

	if err := s.validateCount(ctx, len(in.Items)); err != nil {
		return Campaign{}, nil, err
	}

	if in.TargetSpaceID != "" {
		if err := s.validateExternalTargetSpace(ctx, in.TargetSpaceID); err != nil {
			return Campaign{}, nil, err
		}
	}

	var err error
	in.TargetTags, err = normalizeExternalTags(in.TargetTags)
	if err != nil {
		return Campaign{}, nil, fmt.Errorf("campaign: %w: target_tags contain a blank entry", errpkg.ErrInvalid)
	}

	validTypes, validTypeList := s.externalContentTypes(ctx)
	if in.ContentType != "" && !validTypes[in.ContentType] {
		return Campaign{}, nil, fmt.Errorf("campaign: %w: %w: %q is not a valid external campaign content type (valid: %s)", errpkg.ErrInvalid, ErrInvalidContentType, in.ContentType, strings.Join(validTypeList, ", "))
	}

	normalized := make([]CampaignItemPlan, len(in.Items))
	personaIDs := make([]pgtype.UUID, 0, len(in.Items))
	seenPersonas := make(map[string]bool, len(in.Items))

	for i, raw := range in.Items {
		item := raw
		if blankWhenPresent(item.Title) {
			return Campaign{}, nil, fmt.Errorf("campaign: %w: item %d title cannot be whitespace-only", errpkg.ErrInvalid, i)
		}
		if blankWhenPresent(item.TargetSpaceID) {
			return Campaign{}, nil, fmt.Errorf("campaign: %w: item %d target_space_id cannot be whitespace-only", errpkg.ErrInvalid, i)
		}

		item.PersonaID = strings.TrimSpace(item.PersonaID)
		item.ContentType = strings.TrimSpace(item.ContentType)
		item.Title = strings.TrimSpace(item.Title)
		item.TopicPrompt = strings.TrimSpace(item.TopicPrompt)
		item.TargetSpaceID = strings.TrimSpace(item.TargetSpaceID)

		var personaID pgtype.UUID
		if err := personaID.Scan(item.PersonaID); err != nil {
			return Campaign{}, nil, fmt.Errorf("campaign: %w: item %d invalid persona_id %q", ErrInvalidPersona, i, item.PersonaID)
		}

		canonicalPersonaID := personaID.String()
		if seenPersonas[canonicalPersonaID] {
			return Campaign{}, nil, fmt.Errorf("campaign: %w: persona %s is assigned to more than one item", ErrDuplicatePersona, canonicalPersonaID)
		}
		seenPersonas[canonicalPersonaID] = true
		personaIDs = append(personaIDs, personaID)
		item.PersonaID = canonicalPersonaID

		if item.ContentType == "" {
			return Campaign{}, nil, fmt.Errorf("campaign: %w: item %d missing content_type", errpkg.ErrRequired, i)
		}
		if !validTypes[item.ContentType] {
			return Campaign{}, nil, fmt.Errorf("campaign: %w: %w: item %d content_type %q is not valid (valid: %s)", errpkg.ErrInvalid, ErrInvalidContentType, i, item.ContentType, strings.Join(validTypeList, ", "))
		}
		if in.ContentType != "" && item.ContentType != in.ContentType {
			return Campaign{}, nil, fmt.Errorf("campaign: %w: %w: item %d content_type %q does not match pinned campaign content_type %q", errpkg.ErrInvalid, ErrInvalidContentType, i, item.ContentType, in.ContentType)
		}
		if item.TopicPrompt == "" {
			return Campaign{}, nil, fmt.Errorf("campaign: %w: item %d missing topic_prompt", errpkg.ErrRequired, i)
		}

		item.TargetTags, err = normalizeExternalTags(item.TargetTags)
		if err != nil {
			return Campaign{}, nil, fmt.Errorf("campaign: %w: item %d target_tags contain a blank entry", errpkg.ErrInvalid, i)
		}

		if item.TargetSpaceID != "" {
			if err := s.validateExternalTargetSpace(ctx, item.TargetSpaceID); err != nil {
				return Campaign{}, nil, fmt.Errorf("campaign: item %d target space: %w", i, err)
			}
		}

		normalized[i] = item
	}

	personaRows, err := s.store.ListActivePersonasByIDs(ctx, personaIDs)
	if err != nil {
		return Campaign{}, nil, fmt.Errorf("campaign: validate external personas: %w", err)
	}
	if len(personaRows) != len(personaIDs) {
		return Campaign{}, nil, fmt.Errorf("campaign: %w: one or more personas are missing or inactive", ErrInvalidPersona)
	}

	personaNames := make(map[string]string, len(personaRows))
	for _, row := range personaRows {
		personaNames[row.ID.String()] = row.ProfileName
	}

	in.Items = normalized
	plan := CampaignPlanResult{Items: normalized, ExternalExecutor: in.ExternalExecutor}
	rows, err := s.store.CreateExternalCampaign(ctx, userID, in, plan)
	if err != nil {
		return Campaign{}, nil, err
	}

	itemDTOs := make([]CampaignItem, 0, len(rows.Items))
	for _, item := range rows.Items {
		itemDTOs = append(itemDTOs, campaignItemFromGen(item, personaNames))
	}

	return campaignFromGen(rows.Campaign), itemDTOs, nil
}

// PlanCampaign validates the persona pool, provisions missing personas if
// allowed, generates a content plan, and persists the items with the campaign
// in the 'planned' status.
func (s *Service) PlanCampaign(ctx context.Context, userID, campaignID pgtype.UUID) (Campaign, []CampaignItem, error) {
	campaign, err := s.store.GetCampaignStrong(ctx, campaignID)
	if err != nil {
		return Campaign{}, nil, fmt.Errorf("campaign: get campaign: %w", err)
	}

	if !s.isEnabled(ctx) {
		return Campaign{}, nil, ErrDisabled
	}

	// Build the target persona pool.
	pool, err := s.buildPersonaPool(ctx, campaign, userID)
	if err != nil {
		if errors.Is(err, ErrPersonaPoolTooSmall) || errors.Is(err, errpkg.ErrForbidden) {
			_ = s.failCampaign(ctx, campaign, err.Error())
		}

		return Campaign{}, nil, err
	}

	// Validate the requested count again against the final pool size.
	if err := s.validateCount(ctx, int(campaign.RequestedCount)); err != nil {
		return Campaign{}, nil, err
	}

	allowedTypes := s.allowedContentTypes(ctx, campaign.ContentType)

	provisionedCount := 0

	for _, p := range pool {
		if p.IsNew {
			provisionedCount++
		}
	}

	finalPool := make([]personaSummary, 0, len(pool))
	for _, p := range pool {
		finalPool = append(finalPool, personaSummary{ID: p.ID.String(), Name: p.Name, VoicePrompt: p.VoicePrompt})
	}

	targetSpace := ""
	if campaign.TargetSpaceID.Valid {
		targetSpace = campaign.TargetSpaceID.String()
	}

	targetTags := ""
	if len(campaign.TargetTags) > 0 {
		targetTags = encodeTags(campaign.TargetTags)
	}

	plan, err := s.planner.PlanContent(ctx, campaign.Prompt, allowedTypes, finalPool, int(campaign.RequestedCount), nil, targetSpace, targetTags)
	if err != nil {
		_ = s.failCampaign(ctx, campaign, err.Error())
		return Campaign{}, nil, fmt.Errorf("campaign: plan content failed: %w", err)
	}

	plan.NewPersonas = newPersonaSpecsFromPool(pool)

	if err := s.validatePlan(plan, campaign.RequestedCount, finalPool, allowedTypes); err != nil {
		_ = s.failCampaign(ctx, campaign, err.Error())
		return Campaign{}, nil, err
	}

	if err := s.validatePlanTargetSpaces(ctx, campaign, plan.Items); err != nil {
		_ = s.failCampaign(ctx, campaign, err.Error())
		return Campaign{}, nil, err
	}

	items, err := s.store.CreateCampaignItemsAndFinalize(ctx, campaign, plan.Items, plan)
	if err != nil {
		return Campaign{}, nil, fmt.Errorf("campaign: finalize campaign: %w", err)
	}

	updated, err := s.store.GetCampaignStrong(ctx, campaign.ID)
	if err != nil {
		return Campaign{}, nil, fmt.Errorf("campaign: reload campaign: %w", err)
	}

	poolNames := make(map[string]string, len(pool))
	for _, p := range pool {
		poolNames[p.ID.String()] = p.Name
	}

	campaignDTO := campaignFromGen(updated)
	campaignDTO.ProvisionedPersonas = provisionedCount

	itemDTOs := make([]CampaignItem, 0, len(items))
	for _, it := range items {
		itemDTOs = append(itemDTOs, campaignItemFromGen(it, poolNames))
	}

	return campaignDTO, itemDTOs, nil
}

// RunCampaign converts planned campaign items into a Studio batch and updates
// the campaign status to 'generating'.
//
// Concurrency (§104): the conditional status transition planned → generating
// is the run guard — a concurrent or repeated run affects zero rows and fails
// with ErrInvalidStatusTransition, so a double-invocation can never duplicate
// the Studio batch. If dispatch fails after the transition, the campaign
// reverts to 'planned' so the caller can retry.
func (s *Service) RunCampaign(ctx context.Context, userID, campaignID pgtype.UUID) (studio.Batch, []studio.Job, error) {
	campaign, err := s.store.GetCampaignStrong(ctx, campaignID)
	if err != nil {
		return studio.Batch{}, nil, fmt.Errorf("campaign: get campaign: %w", err)
	}

	// Feature reachability gate, matching CreateCampaign/PlanCampaign — a
	// disabled feature must not execute either. This predates the agent
	// tool surface: previously only the admin REST route reached RunCampaign
	// directly, and the gate gap meant campaigns stayed executable while the
	// feature was toggled off.
	if !s.isEnabled(ctx) {
		return studio.Batch{}, nil, ErrDisabled
	}

	if campaign.ExecutionMode == ExecutionModeExternal {
		return studio.Batch{}, nil, fmt.Errorf("campaign: %w: external campaigns are executed by their connected agent host and cannot be dispatched to Studio", ErrInvalidExecutionMode)
	}

	if _, err := s.store.TransitionCampaignStatus(ctx, campaignID, CampaignStatusPlanned, CampaignStatusGenerating); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return studio.Batch{}, nil, fmt.Errorf("campaign: %w: campaign must be planned to run (current: %s)", errpkg.ErrInvalidStatusTransition, campaign.Status)
		}

		return studio.Batch{}, nil, fmt.Errorf("campaign: transition to generating: %w", err)
	}

	// From here the campaign is 'generating'. Any failure before dispatch
	// completes reverts it to 'planned' — the conditional transition in the
	// reverse direction is a no-op when a concurrent status change (e.g.
	// cancel) legitimately claimed the row first. The revert runs on a
	// cancellation-free context: when the failure IS the caller disconnecting
	// mid-dispatch, reverting on the cancelled request context would itself
	// fail and strand the campaign in 'generating' with no batch behind it.
	// Batch creation is transactional (studio.CreateBatchWithJobs), so an
	// error means nothing committed and the revert never re-exposes the
	// campaign to a duplicate run.
	revertToPlanned := func() {
		revertCtx := context.WithoutCancel(ctx)
		if _, rerr := s.store.TransitionCampaignStatus(revertCtx, campaignID, CampaignStatusGenerating, CampaignStatusPlanned); rerr != nil && !errors.Is(rerr, pgx.ErrNoRows) {
			slog.Warn("campaign: revert to planned failed", "campaign_id", campaignID, "error", rerr)
		}
	}

	items, err := s.store.ListCampaignItemsByCampaignStrong(ctx, campaignID)
	if err != nil {
		revertToPlanned()

		return studio.Batch{}, nil, fmt.Errorf("campaign: list items: %w", err)
	}

	jobs := make([]studio.CreateJobInput, 0, len(items))

	for _, it := range items {
		topic := it.TopicPrompt
		if it.Title != nil && *it.Title != "" {
			topic = *it.Title + ": " + topic
		}

		jobs = append(jobs, studio.CreateJobInput{
			PersonaID:     it.PersonaID,
			ContentType:   it.ContentType,
			TopicPrompt:   topic,
			TargetSpaceID: it.TargetSpaceID,
			TargetTags:    it.TargetTags,
		})
	}

	var desc *string

	batch, createdJobs, err := s.studio.CreateBatch(ctx, userID, studio.CreateBatchInput{
		Name:        campaign.Name,
		Description: desc,
		Jobs:        jobs,
	})
	if err != nil {
		revertToPlanned()

		return studio.Batch{}, nil, fmt.Errorf("campaign: create studio batch: %w", err)
	}

	// Link items to their studio jobs transactionally — positional mapping
	// is sound because batch creation is transactional (all jobs commit in
	// input order or none do). The linkage itself must also be atomic: a
	// partially linked batch leaves unlinked items stuck in 'planned'
	// forever because generation sync keys on studio_job_id.
	links := make([]ItemJobLink, 0, len(items))
	for i, it := range items {
		if i >= len(createdJobs) {
			break
		}

		links = append(links, ItemJobLink{ItemID: it.ID, StudioJobID: createdJobs[i].ID})
	}

	if err := s.store.LinkCampaignItemsToStudioJobs(ctx, links); err != nil {
		// The batch committed but nothing links to it — compensate:
		// cancel every job (they are all still 'queued', hence cancellable)
		// so a retry does not duplicate generation, then revert the
		// campaign. A worker that claimed a job in the microsecond window
		// before cancellation generates unattributed output — wasted
		// spend, never incorrect state. Cancellation runs on a
		// cancellation-free context for the same reason the revert does.
		compCtx := context.WithoutCancel(ctx)
		for _, j := range createdJobs {
			if cerr := s.studio.CancelJob(compCtx, j.ID); cerr != nil && !errors.Is(cerr, studio.ErrJobNotCancellable) {
				slog.Warn("campaign: compensate unlinkable batch: cancel job failed", "job_id", j.ID, "error", cerr)
			}
		}

		revertToPlanned()

		return studio.Batch{}, nil, fmt.Errorf("campaign: link items to studio jobs: %w", err)
	}

	return batch, createdJobs, nil
}

// AttachExternalItem validates and attaches one host-produced outcome to an
// external campaign item. It records only the outcome of writes that already
// happened through their surface-specific tools; it never creates, publishes,
// approves, or rejects the target itself.
func (s *Service) AttachExternalItem(ctx context.Context, _ pgtype.UUID, in AttachExternalItemInput) (CampaignItem, error) {
	if !s.isEnabled(ctx) {
		return CampaignItem{}, ErrDisabled
	}

	in.CampaignItemID = strings.TrimSpace(in.CampaignItemID)
	in.Status = strings.TrimSpace(in.Status)
	in.TargetTable = strings.TrimSpace(in.TargetTable)
	in.ContentID = strings.TrimSpace(in.ContentID)
	in.ReviewID = strings.TrimSpace(in.ReviewID)
	in.ErrorMessage = strings.TrimSpace(in.ErrorMessage)
	if len(in.ErrorMessage) > 2000 {
		return CampaignItem{}, fmt.Errorf("campaign: %w: error_message must be at most 2000 characters", errpkg.ErrInvalid)
	}

	var itemID pgtype.UUID
	if err := itemID.Scan(in.CampaignItemID); err != nil {
		return CampaignItem{}, fmt.Errorf("campaign: %w: campaign_item_id must be a UUID", errpkg.ErrInvalid)
	}

	item, err := s.store.GetCampaignItem(ctx, itemID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CampaignItem{}, fmt.Errorf("campaign: %w: campaign item not found", errpkg.ErrNotFound)
		}
		return CampaignItem{}, fmt.Errorf("campaign: get external item: %w", err)
	}

	camp, err := s.store.GetCampaignStrong(ctx, item.CampaignID)
	if err != nil {
		return CampaignItem{}, fmt.Errorf("campaign: get external campaign: %w", err)
	}
	if camp.ExecutionMode != ExecutionModeExternal {
		return CampaignItem{}, fmt.Errorf("campaign: %w: item belongs to a %s campaign", ErrInvalidExecutionMode, camp.ExecutionMode)
	}
	if camp.Status == CampaignStatusCancelled || camp.Status == CampaignStatusFailed {
		return CampaignItem{}, fmt.Errorf("campaign: %w: cannot attach to a campaign in status %s", errpkg.ErrInvalidStatusTransition, camp.Status)
	}

	switch in.Status {
	case ItemStatusDraftReady, ItemStatusInReview, ItemStatusPublished, ItemStatusRejected, ItemStatusFailed:
	default:
		return CampaignItem{}, fmt.Errorf("campaign: %w: status must be one of draft_ready, in_review, published, rejected, failed", errpkg.ErrInvalid)
	}

	contentID, err := scanExternalUUID(in.ContentID)
	if err != nil {
		return CampaignItem{}, fmt.Errorf("campaign: %w: content_id must be a UUID", errpkg.ErrInvalid)
	}
	reviewID, err := scanExternalUUID(in.ReviewID)
	if err != nil {
		return CampaignItem{}, fmt.Errorf("campaign: %w: review_id must be a UUID", errpkg.ErrInvalid)
	}

	if in.Status == ItemStatusFailed {
		in.TargetTable = ""
	} else if in.TargetTable == "" {
		in.TargetTable = "contents"
	}

	if in.TargetTable != "" && !externalTargetTablePattern.MatchString(in.TargetTable) {
		return CampaignItem{}, fmt.Errorf("campaign: %w: target_table must be a lowercase PostgreSQL-style identifier of at most 63 characters", ErrInvalidTargetTable)
	}

	if err := validateExternalOutcomeShape(in, contentID, reviewID); err != nil {
		return CampaignItem{}, err
	}

	if reviewID.Valid {
		if err := s.validateExternalReview(ctx, reviewID, contentID, in.TargetTable, item.ContentType, in.Status); err != nil {
			return CampaignItem{}, err
		}
	}

	if contentID.Valid && in.TargetTable == "contents" {
		if err := s.validateExternalContentsTarget(ctx, item, contentID, in.Status); err != nil {
			return CampaignItem{}, err
		}
	}

	if externalAttachmentEquivalent(item, in, contentID, reviewID) {
		return campaignItemFromGen(item, nil), nil
	}

	if err := validateExternalAttachmentTransition(item, in, contentID, reviewID); err != nil {
		return CampaignItem{}, err
	}

	var targetTable *string
	if in.TargetTable != "" {
		targetTable = &in.TargetTable
	}

	var errorMessage *string
	if in.ErrorMessage != "" {
		errorMessage = &in.ErrorMessage
	}

	updated, err := s.store.UpdateCampaignItemExternal(ctx, gen.UpdateContentCampaignItemExternalParams{
		ID:             item.ID,
		ExpectedStatus: item.Status,
		NewStatus:      in.Status,
		TargetTable:    targetTable,
		ContentID:      contentID,
		ReviewID:       reviewID,
		ErrorMessage:   errorMessage,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			current, rerr := s.store.GetCampaignItem(ctx, item.ID)
			if rerr == nil && externalAttachmentEquivalent(current, in, contentID, reviewID) {
				return campaignItemFromGen(current, nil), nil
			}
			return CampaignItem{}, fmt.Errorf("campaign: %w: item changed while attaching outcome", errpkg.ErrInvalidStatusTransition)
		}
		return CampaignItem{}, fmt.Errorf("campaign: attach external outcome: %w", err)
	}

	if err := s.maybeCompleteCampaign(ctx, item.CampaignID); err != nil {
		slog.Warn("campaign: check external completion failed", "campaign_id", item.CampaignID, "error", err)
	}

	return campaignItemFromGen(updated, nil), nil
}

// ListCampaigns returns a paginated list of campaigns for a platform.
func (s *Service) ListCampaigns(ctx context.Context, f CampaignListFilter) ([]Campaign, int64, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}

	if f.Limit > 100 {
		f.Limit = 100
	}

	rows, total, err := s.store.ListCampaigns(ctx, f)
	if err != nil {
		return nil, 0, fmt.Errorf("campaign: list: %w", err)
	}

	items := make([]Campaign, 0, len(rows))
	for _, r := range rows {
		items = append(items, campaignFromGen(r))
	}

	return items, total, nil
}

// GetCampaign returns a campaign and all its items.
func (s *Service) GetCampaign(ctx context.Context, campaignID pgtype.UUID) (Campaign, []CampaignItem, error) {
	return s.getCampaign(ctx, campaignID, false)
}

// getCampaign backs GetCampaign. strong=true switches the row reads to the
// writer pool — required for post-mutation confirmation reads inside a
// mutation response (the create-with-run-immediately reload), since the
// mutations committed moments earlier and a replica read can lag behind
// (§103 validation-read consistency / write-confirmation consistency).
func (s *Service) getCampaign(ctx context.Context, campaignID pgtype.UUID, strong bool) (Campaign, []CampaignItem, error) {
	var (
		campaign gen.ContentCampaign
		err      error
	)
	if strong {
		campaign, err = s.store.GetCampaignStrong(ctx, campaignID)
	} else {
		campaign, err = s.store.GetCampaign(ctx, campaignID)
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Campaign{}, nil, fmt.Errorf("campaign: %w: campaign not found", errpkg.ErrNotFound)
		}
		return Campaign{}, nil, fmt.Errorf("campaign: get campaign: %w", err)
	}

	var items []gen.ContentCampaignItem
	if strong {
		items, err = s.store.ListCampaignItemsByCampaignStrong(ctx, campaignID)
	} else {
		items, err = s.store.ListCampaignItemsByCampaign(ctx, campaignID)
	}
	if err != nil {
		return Campaign{}, nil, fmt.Errorf("campaign: list items: %w", err)
	}

	// Best-effort persona name map from current active personas.
	active, err := s.store.ListActivePersonas(ctx)
	personaNames := make(map[string]string)

	if err == nil {
		for _, p := range active {
			personaNames[p.ID.String()] = p.ProfileName
		}
	}

	itemDTOs := make([]CampaignItem, 0, len(items))
	for _, it := range items {
		itemDTOs = append(itemDTOs, campaignItemFromGen(it, personaNames))
	}

	return campaignFromGen(campaign), itemDTOs, nil
}

// RetryItem retries a failed campaign item by re-enqueueing its Studio job.
func (s *Service) RetryItem(ctx context.Context, userID, itemID pgtype.UUID) error {
	item, err := s.store.GetCampaignItem(ctx, itemID)
	if err != nil {
		return fmt.Errorf("campaign: get item: %w", err)
	}

	if item.Status != ItemStatusFailed {
		return fmt.Errorf("campaign: %w: only failed items can be retried (current: %s)", errpkg.ErrInvalidStatusTransition, item.Status)
	}

	campaign, err := s.store.GetCampaignStrong(ctx, item.CampaignID)
	if err != nil {
		return fmt.Errorf("campaign: get item campaign: %w", err)
	}
	if campaign.ExecutionMode == ExecutionModeExternal {
		return fmt.Errorf("campaign: %w: external items are retried through content.campaign.attach_external with retry:true", ErrInvalidExecutionMode)
	}

	if item.StudioJobID.Valid {
		if err := s.studio.RetryJob(ctx, item.StudioJobID); err != nil {
			return fmt.Errorf("campaign: retry studio job: %w", err)
		}
	}

	_, err = s.store.UpdateCampaignItem(ctx, gen.UpdateContentCampaignItemParams{
		ID: item.ID,

		Status:       ItemStatusQueued,
		ErrorMessage: nil,
	})

	return err
}

// CancelCampaign cancels a campaign and fails all non-final items.
func (s *Service) CancelCampaign(ctx context.Context, userID, campaignID pgtype.UUID) error {
	campaign, err := s.store.GetCampaignStrong(ctx, campaignID)
	if err != nil {
		return fmt.Errorf("campaign: get campaign: %w", err)
	}

	if campaign.Status == CampaignStatusCancelled || campaign.Status == CampaignStatusCompleted || campaign.Status == CampaignStatusFailed {
		return fmt.Errorf("campaign: %w: cannot cancel campaign in status %s", errpkg.ErrInvalidStatusTransition, campaign.Status)
	}

	items, err := s.store.ListCampaignItemsByCampaignStrong(ctx, campaignID)
	if err != nil {
		return fmt.Errorf("campaign: list items: %w", err)
	}

	finalStatuses := map[string]bool{ItemStatusPublished: true, ItemStatusApproved: true, ItemStatusRejected: true, ItemStatusFailed: true}
	for _, it := range items {
		if finalStatuses[it.Status] {
			continue
		}

		msg := "cancelled"

		if it.StudioJobID.Valid && it.Status == ItemStatusQueued {
			if cerr := s.studio.CancelJob(ctx, it.StudioJobID); cerr != nil && !errors.Is(cerr, studio.ErrJobNotCancellable) {
				slog.Warn("campaign: cancel studio job failed", "job_id", it.StudioJobID, "error", cerr)
			}
		}

		_, uerr := s.store.UpdateCampaignItem(ctx, gen.UpdateContentCampaignItemParams{
			ID: it.ID,

			Status:       ItemStatusFailed,
			ErrorMessage: &msg,
		})
		if uerr != nil {
			slog.Warn("campaign: cancel item failed", "item_id", it.ID, "error", uerr)
		}
	}

	_, err = s.store.UpdateCampaignStatus(ctx, campaign.ID, CampaignStatusCancelled, nil)

	return err
}

// SyncCampaignItemByStudioJob updates the campaign item linked to the given
// Studio job and, when every item has reached a terminal state, transitions the
// campaign to 'completed'. It is safe to call for jobs that do not belong to a
// campaign; in that case it returns nil without error.
func (s *Service) SyncCampaignItemByStudioJob(ctx context.Context, studioJobID pgtype.UUID, status string, contentID, reviewID pgtype.UUID, errMsg *string, targetTables ...string) error {
	item, err := s.store.GetCampaignItemByStudioJob(ctx, studioJobID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}

		return fmt.Errorf("campaign: find item by studio job: %w", err)
	}

	// Guarded write: the item must still be mid-generation ('queued'). A
	// refused write means the item already left the cycle — cancelled by the
	// operator, terminal, or superseded — and a late generation outcome must
	// NOT regress it (ADR-076 cancellation amendment). The completion check
	// is likewise skipped: the transition that actually terminated the item
	// already ran it.
	var targetTable *string
	if len(targetTables) > 0 && targetTables[0] != "" {
		targetTable = &targetTables[0]
	}

	synced, err := s.store.SyncItemFromGeneration(ctx, gen.SyncContentCampaignItemFromGenerationParams{
		ID: item.ID,

		Status:       status,
		TargetTable:  targetTable,
		ContentID:    contentID,
		ReviewID:     reviewID,
		ErrorMessage: errMsg,
	})
	if err != nil {
		return fmt.Errorf("campaign: sync item by studio job: %w", err)
	}

	if !synced {
		slog.Info("campaign: sync refused — item already left the generation cycle", "item_id", item.ID, "status", status)
		return nil
	}

	if err := s.maybeCompleteCampaign(ctx, item.CampaignID); err != nil {
		slog.Warn("campaign: check completion failed", "campaign_id", item.CampaignID, "error", err)
	}

	return nil
}

// OnStudioReviewApproved is called by the HITL review pipeline when a
// source='studio' review is approved. It marks the linked campaign item as
// 'published' and may complete the campaign.
func (s *Service) OnStudioReviewApproved(ctx context.Context, reviewID, reviewerID pgtype.UUID) error {
	return s.updateItemByReview(ctx, reviewID, ItemStatusPublished)
}

// OnStudioReviewRejected is called by the HITL review pipeline when a
// source='studio' review is rejected. It marks the linked campaign item as
// 'rejected' and may complete the campaign.
func (s *Service) OnStudioReviewRejected(ctx context.Context, reviewID, reviewerID pgtype.UUID) error {
	return s.updateItemByReview(ctx, reviewID, ItemStatusRejected)
}

// ApproveHITLReviewAndSync commits a non-studio review approval and the
// linked campaign item advancement in one transaction (external campaigns
// spec §8.1 — transactional coupling). It replaces the post-commit
// best-effort synchronizer: a transient failure now aborts the decision
// itself, leaving the review pending for retry instead of stranding the
// item in in_review permanently.
func (s *Service) ApproveHITLReviewAndSync(ctx context.Context, reviewID, reviewerID pgtype.UUID) error {
	return s.store.DecideHITLReviewAndSync(ctx, reviewID, reviewerID, ReviewDecisionApproved, nil)
}

// RejectHITLReviewAndSync is the rejection counterpart of
// ApproveHITLReviewAndSync.
func (s *Service) RejectHITLReviewAndSync(ctx context.Context, reviewID, reviewerID pgtype.UUID, reason string) error {
	var reasonPtr *string
	if reason != "" {
		reasonPtr = &reason
	}

	return s.store.DecideHITLReviewAndSync(ctx, reviewID, reviewerID, ReviewDecisionRejected, reasonPtr)
}

func (s *Service) updateItemByReview(ctx context.Context, reviewID pgtype.UUID, status string) error {
	item, err := s.store.GetCampaignItemByReviewID(ctx, reviewID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}

		return fmt.Errorf("campaign: find item by review: %w", err)
	}

	// Guarded write: only an item still waiting on this review may advance. A
	// zero-row conditional update is a no-op, not an error — the item may have
	// been cancelled or deliberately retried while review was open, and a late
	// review decision must not regress the newer state.
	if _, err := s.store.UpdateCampaignItemFromReview(ctx, gen.UpdateContentCampaignItemFromReviewParams{
		ID:        item.ID,
		NewStatus: status,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("campaign: sync item by review: %w", err)
	}

	if err := s.maybeCompleteCampaign(ctx, item.CampaignID); err != nil {
		slog.Warn("campaign: check completion failed", "campaign_id", item.CampaignID, "error", err)
	}

	return nil
}

// terminalItemStatuses is the completion-check vocabulary shared by the
// post-attachment check and the transactional review-decision composition:
// a campaign completes only when every item has left the planning/generation
// states.
var terminalItemStatuses = map[string]bool{
	ItemStatusDraftReady: true,
	ItemStatusInReview:   true,
	ItemStatusApproved:   true,
	ItemStatusPublished:  true,
	ItemStatusRejected:   true,
	ItemStatusFailed:     true,
}

func (s *Service) maybeCompleteCampaign(ctx context.Context, campaignID pgtype.UUID) error {
	campaign, err := s.store.GetCampaignStrong(ctx, campaignID)
	if err != nil {
		return err
	}

	if campaign.Status != CampaignStatusGenerating {
		return nil
	}

	items, err := s.store.ListCampaignItemsByCampaignStrong(ctx, campaignID)
	if err != nil {
		return err
	}

	for _, it := range items {
		if !terminalItemStatuses[it.Status] {
			return nil
		}
	}

	// Atomic conditional transition: a concurrent cancel or failure that
	// legitimately claimed the row first must not be overwritten back to
	// 'completed' — the unconditional write raced exactly that way.
	_, err = s.store.TransitionCampaignStatus(ctx, campaignID, CampaignStatusGenerating, CampaignStatusCompleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}

	return err
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

// personaPoolEntry is the internal representation of a persona in the final
// pool during planning.
type personaPoolEntry struct {
	ID          pgtype.UUID
	Name        string
	VoicePrompt string
	IsNew       bool
	Spec        *PersonaSpec
}

func (s *Service) buildPersonaPool(ctx context.Context, campaign gen.ContentCampaign, userID pgtype.UUID) ([]personaPoolEntry, error) {
	pool := make([]personaPoolEntry, 0)

	if len(campaign.PersonaPool) > 0 {
		rows, err := s.store.ListActivePersonasByIDs(ctx, campaign.PersonaPool)
		if err != nil {
			return nil, fmt.Errorf("campaign: load persona pool: %w", err)
		}

		if len(rows) != len(campaign.PersonaPool) {
			return nil, fmt.Errorf("campaign: %w: one or more persona_pool ids are not active or do not belong to this platform", errpkg.ErrInvalid)
		}

		for _, r := range rows {
			pool = append(pool, personaPoolEntry{
				ID:          r.ID,
				Name:        r.ProfileName,
				VoicePrompt: r.VoicePrompt,
			})
		}
	} else {
		// Writer-bound (§103 validation-read consistency): the pool feeds the
		// auto-provision deficit calculation, and personas provisioned through
		// the governed lane moments earlier must be visible or the campaign
		// over-provisions duplicates.
		rows, err := s.store.ListActivePersonasStrong(ctx)
		if err != nil {
			return nil, fmt.Errorf("campaign: load active personas: %w", err)
		}

		for _, r := range rows {
			pool = append(pool, personaPoolEntry{
				ID:          r.ID,
				Name:        r.ProfileName,
				VoicePrompt: r.VoicePrompt,
			})
		}
	}

	deficit := int(campaign.RequestedCount) - len(pool)
	if deficit > 0 {
		if !campaign.AutoProvisionPersonas {
			return nil, fmt.Errorf("%w: need %d personas, have %d", ErrPersonaPoolTooSmall, campaign.RequestedCount, len(pool))
		}

		if s.perms == nil || !s.perms.HasPermission(ctx, userID, "persona.manage") {
			return nil, fmt.Errorf("campaign: %w: auto-provision requires persona.manage permission", errpkg.ErrForbidden)
		}

		specs, err := s.planner.PlanPersonas(ctx, campaign.Prompt, deficit, voiceDiversityHints(campaign.Prompt))
		if err != nil {
			return nil, fmt.Errorf("campaign: plan personas: %w", err)
		}

		inputs := make([]personas.PersonaInput, 0, len(specs))

		for i, sp := range specs {
			in, perr := toPersonaInput(sp, i)
			if perr != nil {
				return nil, perr
			}

			inputs = append(inputs, in)
		}

		results, err := s.personas.ProvisionPersonas(ctx, userID, inputs)
		if err != nil {
			return nil, fmt.Errorf("campaign: provision personas: %w", err)
		}

		for i, res := range results {
			if res.Error != "" {
				return nil, fmt.Errorf("campaign: persona provisioning failed for %q: %s", res.Input.Name, res.Error)
			}

			var pid pgtype.UUID
			if err := pid.Scan(res.ID); err != nil {
				return nil, fmt.Errorf("campaign: invalid provisioned persona id %q: %w", res.ID, err)
			}

			pool = append(pool, personaPoolEntry{
				ID:          pid,
				Name:        res.Input.Name,
				VoicePrompt: res.Input.VoicePrompt,
				IsNew:       true,
				Spec:        &specs[i],
			})
		}
	}

	if len(pool) < int(campaign.RequestedCount) {
		return nil, fmt.Errorf("%w: need %d personas, have %d", ErrPersonaPoolTooSmall, campaign.RequestedCount, len(pool))
	}

	return pool, nil
}

var externalTargetTablePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

func blankWhenPresent(value string) bool {
	return value != "" && strings.TrimSpace(value) == ""
}

func scanExternalUUID(raw string) (pgtype.UUID, error) {
	if raw == "" {
		return pgtype.UUID{}, nil
	}

	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

func validateExternalOutcomeShape(in AttachExternalItemInput, contentID, reviewID pgtype.UUID) error {
	if in.Status == ItemStatusFailed {
		if in.ErrorMessage == "" {
			return fmt.Errorf("campaign: %w: error_message is required for failed external items", errpkg.ErrRequired)
		}
		if contentID.Valid || reviewID.Valid {
			return fmt.Errorf("campaign: %w: failed external items cannot carry content_id or review_id", errpkg.ErrInvalid)
		}
		return nil
	}

	if in.ErrorMessage != "" {
		return fmt.Errorf("campaign: %w: error_message is only valid for failed external items", errpkg.ErrInvalid)
	}
	if !contentID.Valid {
		return fmt.Errorf("campaign: %w: content_id is required for target-bearing external outcomes", errpkg.ErrRequired)
	}

	switch in.Status {
	case ItemStatusDraftReady:
		if reviewID.Valid {
			return fmt.Errorf("campaign: %w: draft_ready cannot carry review_id; use in_review for a pending review", errpkg.ErrInvalid)
		}
	case ItemStatusInReview, ItemStatusRejected:
		if !reviewID.Valid {
			return fmt.Errorf("campaign: %w: review_id is required for %s", errpkg.ErrRequired, in.Status)
		}
	case ItemStatusPublished:
		// review_id is optional: direct-publish identities and surface-specific
		// publication paths can legitimately produce a live target without a
		// pending HITL row.
	}

	return nil
}

func (s *Service) validateExternalReview(ctx context.Context, reviewID, contentID pgtype.UUID, targetTable, contentType, status string) error {
	review, err := s.store.GetHITLReview(ctx, reviewID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("campaign: %w: review not found", ErrCampaignReviewMismatch)
		}
		return fmt.Errorf("campaign: load review for external attachment: %w", err)
	}

	if review.ContentID != contentID {
		return fmt.Errorf("campaign: %w: review target id does not match content_id", ErrCampaignReviewMismatch)
	}

	reviewTargetTable := review.TargetTable
	if reviewTargetTable == "" {
		reviewTargetTable = "contents"
	}
	if reviewTargetTable != targetTable {
		return fmt.Errorf("campaign: %w: review target_table %q does not match attachment target_table %q", ErrCampaignReviewMismatch, reviewTargetTable, targetTable)
	}
	if review.ContentType != contentType {
		return fmt.Errorf("campaign: %w: review content_type %q does not match item content_type %q", ErrCampaignReviewMismatch, review.ContentType, contentType)
	}

	wantReviewStatus := map[string]string{
		ItemStatusInReview:  "pending",
		ItemStatusPublished: "approved",
		ItemStatusRejected:  "rejected",
	}[status]
	if wantReviewStatus != "" && review.Status != wantReviewStatus {
		return fmt.Errorf("campaign: %w: review status %q does not support item status %q", ErrCampaignReviewMismatch, review.Status, status)
	}

	return nil
}

func (s *Service) validateExternalContentsTarget(ctx context.Context, item gen.ContentCampaignItem, contentID pgtype.UUID, status string) error {
	target, err := s.store.GetContentsTarget(ctx, contentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("campaign: %w: contents target not found", ErrCampaignTargetMismatch)
		}
		return fmt.Errorf("campaign: load contents target for external attachment: %w", err)
	}

	if target.DeletedAt.Valid {
		return fmt.Errorf("campaign: %w: contents target is deleted", ErrCampaignTargetMismatch)
	}
	if target.ContentType != item.ContentType {
		return fmt.Errorf("campaign: %w: contents target type %q does not match item type %q", ErrCampaignTargetMismatch, target.ContentType, item.ContentType)
	}

	persona, err := s.store.GetAIPersona(ctx, item.PersonaID)
	if err != nil {
		return fmt.Errorf("campaign: load item persona for external attachment: %w", err)
	}
	if target.AuthorID != persona.UserID {
		return fmt.Errorf("campaign: %w: contents target author is not the backing user of the item persona", ErrCampaignTargetMismatch)
	}

	if status == ItemStatusPublished {
		if target.Status != "published" {
			return fmt.Errorf("campaign: %w: contents target status %q does not support published outcome", ErrCampaignTargetMismatch, target.Status)
		}
		return nil
	}

	// Draft, pending-review, and rejected outcomes all leave the backing
	// contents row unpublished. The current review pipeline uses status='draft'
	// for those rows.
	if target.Status != "draft" {
		return fmt.Errorf("campaign: %w: contents target status %q does not support %s outcome", ErrCampaignTargetMismatch, target.Status, status)
	}

	return nil
}

func externalAttachmentEquivalent(item gen.ContentCampaignItem, in AttachExternalItemInput, contentID, reviewID pgtype.UUID) bool {
	if item.Status != in.Status || item.ContentID != contentID || item.ReviewID != reviewID {
		return false
	}

	currentTargetTable := ""
	if item.TargetTable != nil {
		currentTargetTable = *item.TargetTable
	}
	if currentTargetTable != in.TargetTable {
		return false
	}

	currentError := ""
	if item.ErrorMessage != nil {
		currentError = *item.ErrorMessage
	}

	return currentError == in.ErrorMessage
}

func validateExternalAttachmentTransition(item gen.ContentCampaignItem, in AttachExternalItemInput, contentID, reviewID pgtype.UUID) error {
	if item.Status == ItemStatusFailed && item.ErrorMessage != nil && *item.ErrorMessage == "cancelled" {
		return fmt.Errorf("campaign: %w: cancelled items cannot be resurrected", errpkg.ErrInvalidStatusTransition)
	}

	switch item.Status {
	case ItemStatusPlanned, ItemStatusGenerating, ItemStatusDraftReady:
		return nil
	case ItemStatusFailed, ItemStatusRejected:
		if !in.Retry {
			return fmt.Errorf("campaign: %w: replacing a %s external outcome requires retry:true", errpkg.ErrInvalidStatusTransition, item.Status)
		}
		return nil
	case ItemStatusInReview:
		// The one lawful post-review transition is publication/rejection of the
		// same linked review target. This also lets an operator reconcile a
		// review outcome if the best-effort lifecycle hook was unavailable.
		if (in.Status == ItemStatusPublished || in.Status == ItemStatusRejected) && item.ContentID == contentID && item.ReviewID == reviewID {
			return nil
		}
		return fmt.Errorf("campaign: %w: item is already in review", errpkg.ErrInvalidStatusTransition)
	case ItemStatusApproved, ItemStatusPublished:
		return fmt.Errorf("campaign: %w: item is already success-terminal", errpkg.ErrInvalidStatusTransition)
	default:
		return fmt.Errorf("campaign: %w: item status %s cannot accept an external outcome", errpkg.ErrInvalidStatusTransition, item.Status)
	}
}

// externalContentTypes is the external-plan type vocabulary: the universal
// contents types plus the Studio generation types. The union is deliberate —
// host-executed campaigns may target either contents rows or structured rows
// whose type already exists in the generation vocabulary.
func (s *Service) externalContentTypes(ctx context.Context) (map[string]bool, []string) {
	valid := make(map[string]bool)
	for _, typ := range content.ContentTypes() {
		valid[typ] = true
	}

	if s.studio != nil {
		resp := s.studio.ListContentTypes(ctx)
		for _, typ := range resp.Types {
			valid[typ.Type] = true
		}
	}

	list := make([]string, 0, len(valid))
	for typ := range valid {
		list = append(list, typ)
	}
	sort.Strings(list)

	return valid, list
}

func normalizeExternalTags(tags []string) ([]string, error) {
	if len(tags) == 0 {
		return nil, nil
	}

	out := make([]string, 0, len(tags))
	seen := make(map[string]bool, len(tags))
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			return nil, errors.New("blank tag")
		}
		if seen[tag] {
			continue
		}
		seen[tag] = true
		out = append(out, tag)
	}

	return out, nil
}

func (s *Service) validateExternalTargetSpace(ctx context.Context, id string) error {
	var sid pgtype.UUID
	if err := sid.Scan(strings.TrimSpace(id)); err != nil {
		return fmt.Errorf("campaign: %w: invalid target_space_id %q", ErrInvalidTargetSpace, id)
	}

	status, found, err := s.store.SpaceStatus(ctx, sid)
	if err != nil {
		return fmt.Errorf("campaign: validate target space: %w", err)
	}
	if !found {
		return fmt.Errorf("campaign: %w: target space %s does not exist", ErrInvalidTargetSpace, id)
	}
	if status != "active" {
		// Non-active spaces are offline for ordinary members (§47 BUG-006);
		// content produced into them is invisible, so a non-active target is
		// a planning error the import boundary must catch.
		return fmt.Errorf("campaign: %w: target space %s is not active (status: %s)", ErrInvalidTargetSpace, id, status)
	}

	return nil
}

func (s *Service) validateCount(ctx context.Context, count int) error {
	if count <= 0 {
		return fmt.Errorf("campaign: %w: count must be greater than 0", errpkg.ErrInvalid)
	}

	maxCount := 100
	if s.settings != nil {
		maxCount = s.settings.GetIntOr(ctx, "campaign.max_count", 50)
	}

	if maxCount > 100 {
		maxCount = 100
	}

	if count > maxCount {
		return fmt.Errorf("campaign: %w: count %d exceeds campaign.max_count %d", errpkg.ErrInvalid, count, maxCount)
	}

	return nil
}

func (s *Service) allowedContentTypes(ctx context.Context, campaignContentType *string) []string {
	if campaignContentType != nil && *campaignContentType != "" {
		return []string{*campaignContentType}
	}

	resp := s.studio.ListContentTypes(ctx)
	types := make([]string, 0, len(resp.Types))

	for _, t := range resp.Types {
		types = append(types, t.Type)
	}

	sort.Strings(types)

	return types
}

func (s *Service) validatePlan(plan CampaignPlanResult, requestedCount int32, pool []personaSummary, allowedTypes []string) error {
	if len(plan.Items) != int(requestedCount) {
		return fmt.Errorf("campaign: %w: plan returned %d items, requested %d", errpkg.ErrInvalid, len(plan.Items), requestedCount)
	}

	allowed := make(map[string]bool, len(allowedTypes))
	for _, t := range allowedTypes {
		allowed[t] = true
	}

	poolIDs := make(map[string]bool, len(pool))
	for _, p := range pool {
		poolIDs[p.ID] = true
	}

	seen := make(map[string]bool, len(plan.Items))

	for i, it := range plan.Items {
		if it.PersonaID == "" {
			return fmt.Errorf("campaign: %w: item %d missing persona_id", errpkg.ErrInvalid, i)
		}

		if !poolIDs[it.PersonaID] {
			return fmt.Errorf("campaign: %w: item %d persona_id %s is not in the final pool", errpkg.ErrInvalid, i, it.PersonaID)
		}

		if seen[it.PersonaID] {
			return fmt.Errorf("campaign: %w: persona %s reused in plan (duplicate assignment)", errpkg.ErrDuplicate, it.PersonaID)
		}

		seen[it.PersonaID] = true

		if it.ContentType == "" {
			return fmt.Errorf("campaign: %w: item %d missing content_type", errpkg.ErrInvalid, i)
		}

		if !allowed[it.ContentType] {
			return fmt.Errorf("campaign: %w: item %d content_type %q is not allowed", errpkg.ErrInvalid, i, it.ContentType)
		}

		if it.TopicPrompt == "" {
			return fmt.Errorf("campaign: %w: item %d missing topic_prompt", errpkg.ErrInvalid, i)
		}
	}

	return nil
}

// validateContentType rejects a pinned campaign content type that the Studio
// generation pipeline cannot produce (§104 content_type amendment,
// 2026-12-12). An unknown type previously passed planning unchallenged and
// degraded inside generation; pinning is validated here, at creation, with
// the valid type list in the message so API and agent callers can
// self-correct. The empty type means mixed — the planner decides per item.
func (s *Service) validateContentType(ctx context.Context, contentType string) error {
	if contentType == "" || s.studio == nil {
		return nil
	}

	resp := s.studio.ListContentTypes(ctx)
	valid := make([]string, 0, len(resp.Types))

	for _, t := range resp.Types {
		if t.Type == contentType {
			return nil
		}

		valid = append(valid, t.Type)
	}

	sort.Strings(valid)

	return fmt.Errorf("campaign: %w: %w: %q is not a Studio content type (valid: %s)", errpkg.ErrInvalid, ErrInvalidContentType, contentType, strings.Join(valid, ", "))
}

func (s *Service) validateTargetSpace(ctx context.Context, id string) error {
	var sid pgtype.UUID
	if err := sid.Scan(id); err != nil {
		return fmt.Errorf("campaign: %w: invalid target_space_id %q", errpkg.ErrInvalid, id)
	}

	status, found, err := s.store.SpaceStatus(ctx, sid)
	if err != nil {
		return fmt.Errorf("campaign: validate target space: %w", err)
	}

	if !found {
		return fmt.Errorf("campaign: %w: target space %s does not exist or does not belong to this platform", errpkg.ErrInvalid, id)
	}

	if status != "active" {
		return fmt.Errorf("campaign: %w: target space %s is not active (status: %s)", errpkg.ErrInvalid, id, status)
	}

	return nil
}

func (s *Service) validatePlanTargetSpaces(ctx context.Context, campaign gen.ContentCampaign, items []CampaignItemPlan) error {
	seen := make(map[string]struct{})
	ids := make([]pgtype.UUID, 0, len(items)+1)

	if campaign.TargetSpaceID.Valid {
		ids = append(ids, campaign.TargetSpaceID)
		seen[campaign.TargetSpaceID.String()] = struct{}{}
	}

	for i, it := range items {
		if it.TargetSpaceID == "" {
			continue
		}

		if _, ok := seen[it.TargetSpaceID]; ok {
			continue
		}

		var sid pgtype.UUID
		if err := sid.Scan(it.TargetSpaceID); err != nil {
			return fmt.Errorf("campaign: %w: item %d has invalid target_space_id %q", errpkg.ErrInvalid, i, it.TargetSpaceID)
		}

		seen[it.TargetSpaceID] = struct{}{}

		ids = append(ids, sid)
	}

	for _, sid := range ids {
		status, found, err := s.store.SpaceStatus(ctx, sid)
		if err != nil {
			return fmt.Errorf("campaign: validate target space: %w", err)
		}

		if !found {
			return fmt.Errorf("campaign: %w: target space %s does not exist or does not belong to this platform", errpkg.ErrInvalid, sid)
		}

		if status != "active" {
			return fmt.Errorf("campaign: %w: target space %s is not active (status: %s)", errpkg.ErrInvalid, sid, status)
		}
	}

	return nil
}

func (s *Service) failCampaign(ctx context.Context, campaign gen.ContentCampaign, msg string) error {
	planJSON, _ := json.Marshal(map[string]string{"error": msg})
	_, err := s.store.UpdateCampaignStatus(ctx, campaign.ID, CampaignStatusFailed, planJSON)

	return err
}

// SetFeatureChecker injects the feature flag checker so isEnabled reads the
// feature_flags table instead of system_settings. Falls back to
// system_settings when nil.
func (s *Service) SetFeatureChecker(c FeatureChecker) { s.checker = c }

// isEnabled checks the campaign.enabled feature flag (feature_flags is the
// single source of truth; system_settings is the nil-checker fallback).
func (s *Service) isEnabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "campaign.enabled")
	}

	if s.settings == nil {
		return true
	}

	return s.settings.GetBoolOr(ctx, "campaign.enabled", true)
}

func toPersonaInput(sp PersonaSpec, index int) (personas.PersonaInput, error) {
	var ap personas.ActivityPolicy

	if len(sp.ActivityPolicy) > 0 {
		b, err := json.Marshal(sp.ActivityPolicy)
		if err != nil {
			return personas.PersonaInput{}, fmt.Errorf("campaign: marshal activity_policy for persona %d: %w", index, err)
		}

		if err := json.Unmarshal(b, &ap); err != nil {
			return personas.PersonaInput{}, fmt.Errorf("campaign: parse activity_policy for persona %d: %w", index, err)
		}
	}

	return personas.PersonaInput{
		Name:           sp.Name,
		Slug:           sp.Slug,
		Tagline:        sp.Tagline,
		VoicePrompt:    sp.VoicePrompt,
		ActivityPolicy: ap,
	}, nil
}

func newPersonaSpecsFromPool(pool []personaPoolEntry) []PersonaSpec {
	var out []PersonaSpec

	for _, p := range pool {
		if p.IsNew && p.Spec != nil {
			out = append(out, *p.Spec)
		}
	}

	return out
}

func voiceDiversityHints(prompt string) []string {
	// Simple, deterministic diversity hints derived from the brief.
	hints := []string{"expertise", "tone", "background", "region"}
	if len(prompt) > 0 {
		return append(hints, "brief-specific angles")
	}

	return hints
}

func encodeTags(tags []string) string {
	return strings.Join(tags, ", ")
}
