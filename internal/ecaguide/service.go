// Package ecaguide — service.go orchestrates ECA guide lookup, provider
// comparison, community updates, and admin HITL workflow for §109.
// // Ref: japaconnect-engineering/sections/109-eca-guide.md
// //	japaconnect-engineering/adr/ADR-120-eca-guide.md
package ecaguide

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/brand"
	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/customfields"
	"github.com/jedafe/japa/internal/db"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/repeater"
)

// ProviderDTO is the API shape for an ECA provider.
type ProviderDTO struct {
	ID       string `json:"id"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Website  string `json:"website,omitempty"`
	IsActive *bool  `json:"is_active,omitempty"`
}

// GuideDTO is the API shape for an ECA guide.
type GuideDTO struct {
	ID                   string          `json:"id"`
	DestinationSpaceID   string          `json:"destination_space_id"`
	DestinationSpaceName string          `json:"destination_space_name,omitempty"`
	ProviderID           string          `json:"provider_id"`
	ProviderSlug         string          `json:"provider_slug,omitempty"`
	ProviderName         string          `json:"provider_name,omitempty"`
	Purpose              string          `json:"purpose"`
	PathwaySteps         json.RawMessage `json:"pathway_steps"`
	// FieldValues carries the schema-keyed CFV map for comparison/edition
	// surfaces; pathway_steps inside it is the effective CFV-overlaid value.
	FieldValues          map[string]any  `json:"field_values,omitempty"`
	FeeEstimate          string          `json:"fee_estimate,omitempty"`
	Currency             string          `json:"currency,omitempty"`
	TimelineEstimate     string          `json:"timeline_estimate,omitempty"`
	DocumentsRequired    json.RawMessage `json:"documents_required,omitempty"`
	AcceptedFor          json.RawMessage `json:"accepted_for,omitempty"`
	OfficialURL          string          `json:"official_url,omitempty"`
	SourceURLLastChecked string          `json:"source_url_last_checked,omitempty"`
	Status               string          `json:"status"`
	IsActive             bool            `json:"is_active"`
	AIGenerated          bool            `json:"ai_generated"`
	AIModel              string          `json:"ai_model,omitempty"`
	AIPromptHash         string          `json:"ai_prompt_hash,omitempty"`
	IsJapabotIndexed     bool            `json:"is_japabot_indexed"`
	// GuideSlug is populated on the detail payload only — the editorial
	// guide (guide_category='eca') that claims this tool row, so the
	// public page can link back (§109 editorial integration).
	GuideSlug string `json:"guide_slug,omitempty"`
}

// UpdateDTO is the API shape for a community update.
// DestinationSpaceName/ProviderName/GuidePurpose are populated on the
// admin moderation list only.
type UpdateDTO struct {
	ID                   string `json:"id"`
	GuideID              string `json:"guide_id"`
	UserName             string `json:"user_name,omitempty"`
	UserVerified         bool   `json:"user_verified,omitempty"`
	UserVerificationType string `json:"user_verification_type,omitempty"`
	StepIndex            *int32 `json:"step_index,omitempty"`
	StepID               string `json:"step_id,omitempty"`
	FeeEstimate          string `json:"fee_estimate,omitempty"`
	TurnaroundDays       *int32 `json:"turnaround_days,omitempty"`
	Note                 string `json:"note,omitempty"`
	Status               string `json:"status"`
	CreatedAt            string `json:"created_at"`
	DestinationSpaceName string `json:"destination_space_name,omitempty"`
	ProviderName         string `json:"provider_name,omitempty"`
	GuidePurpose         string `json:"guide_purpose,omitempty"`
}

// GuideDetailDTO is GET /eca/guides/:id — guide + approved updates.
type GuideDetailDTO struct {
	Guide   GuideDTO    `json:"guide"`
	Updates []UpdateDTO `json:"updates"`
}

// GuideRequest is the admin create/update body.
type GuideRequest struct {
	DestinationSpaceID string           `json:"destination_space_id"`
	ProviderID         string           `json:"provider_id"`
	Purpose            string           `json:"purpose"`
	PathwaySteps       *json.RawMessage `json:"pathway_steps"`
	FeeEstimate        *string          `json:"fee_estimate"`
	Currency           *string          `json:"currency"`
	TimelineEstimate   *string          `json:"timeline_estimate"`
	DocumentsRequired  *json.RawMessage `json:"documents_required"`
	AcceptedFor        *json.RawMessage `json:"accepted_for"`
	OfficialURL        *string          `json:"official_url"`
	Status             string           `json:"status"`
	IsActive           *bool            `json:"is_active"`
	AIGenerated        *bool            `json:"ai_generated"`
}

// UpdateRequest is the community-update submission body.
type UpdateRequest struct {
	StepIndex *int32 `json:"step_index"`
	// StepID is the authoritative step locator (guide-tool-binding.md —
	// stable step identity). When present it wins over StepIndex, which
	// survives as display context for the moderation queue.
	StepID         string `json:"step_id"`
	FeeEstimate    string `json:"fee_estimate"`
	TurnaroundDays *int32 `json:"turnaround_days"`
	Note           string `json:"note"`
}

// ModerateRequest is the admin moderation body.
type ModerateRequest struct {
	Status string `json:"status"` // approved|rejected
}

// ProviderRequest is the admin create/update body for a provider.
type ProviderRequest struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Website  string `json:"website"`
	IsActive *bool  `json:"is_active"`
}

// AIDispatcher is the §20 AI Gateway seam for Content Agent drafts.
type AIDispatcher interface {
	Dispatch(ctx context.Context, category string, req AIRequest) (AIResponse, error)
}

// AIRequest / AIResponse are the provider-agnostic envelopes.
type AIRequest struct {
	SystemPrompt string
	UserPrompt   string
}

// AIResponse carries the generated text.
type AIResponse struct {
	Text  string
	Model string
}

// Service orchestrates the ECA guide.
type Service struct {
	store        *Store
	settings     *config.Settings
	enqueuer     TaskEnqueuer
	aiDispatcher AIDispatcher
	checker      FeatureChecker
}

// FeatureChecker is the feature_flags reachability read (§42) — the single
// source of truth for whether the tool is enabled. system_settings is
// consulted only as a fallback when no checker is injected (attestation
// guide precedent, ADR-120).
type FeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// SetFeatureChecker injects the feature flag checker so Enabled reads the
// feature_flags table instead of drifting against system_settings.
func (s *Service) SetFeatureChecker(c FeatureChecker) { s.checker = c }

// Enabled reads the eca_guide.enabled flag (§109). The publish hook
// consults this so a flagged-off tool doesn't accumulate provisioned
// rows (attestation editorial precedent).
func (s *Service) Enabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "eca_guide.enabled")
	}

	if s.settings == nil {
		return false
	}

	return s.settings.GetBoolOr(ctx, "eca_guide.enabled", false)
}

// NewService creates the service.
func NewService(store *Store, settings *config.Settings) *Service {
	return &Service{store: store, settings: settings}
}

// SetAIDispatcher injects the AI Gateway dispatcher for
// POST /admin/eca-guides/generate (tool:generate_draft task).
func (s *Service) SetAIDispatcher(d AIDispatcher) { s.aiDispatcher = d }

// EnqueueGenerate fires tool:generate_draft for an ECA guide draft
// (fire-and-forget — the admin polls the moderation queue for the
// ai_draft row). destination_space_id and provider_id are required.
func (s *Service) EnqueueGenerate(ctx context.Context, params map[string]string) error {
	if s.enqueuer == nil {
		return errors.New("ecaguide: task enqueuer not configured")
	}

	if params["destination_space_id"] == "" || params["provider_id"] == "" {
		return fmt.Errorf("%w: destination_space_id and provider_id are required", errpkg.ErrInvalid)
	}

	payload := map[string]string{"entity_type": "eca_guide"}
	for k, v := range params {
		payload[k] = v
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	return s.enqueuer.Enqueue("tool:generate_draft", raw)
}

// ListProviders returns active providers, optionally destination-scoped.
func (s *Service) ListProviders(ctx context.Context, destSpaceID pgtype.UUID) ([]ProviderDTO, error) {
	rows, err := s.store.ListProviders(ctx, destSpaceID)
	if err != nil {
		return nil, err
	}

	out := make([]ProviderDTO, 0, len(rows))
	for _, p := range rows {
		out = append(out, providerDTO(p))
	}

	return out, nil
}

// providerDTO maps a store row to the API shape.
func providerDTO(p ProviderRow) ProviderDTO {
	d := ProviderDTO{ID: uuidStr(p.ID), Slug: p.Slug, Name: p.Name}
	if p.Website != nil {
		d.Website = *p.Website
	}

	return d
}

// providerDTOAdmin includes is_active for the admin list.
func providerDTOAdmin(p ProviderRow) ProviderDTO {
	d := providerDTO(p)
	d.IsActive = &p.IsActive

	return d
}

// ListGuides returns published guides.
// guideCFV returns batched display-ready custom field values for tool
// entities. The read is best-effort: a CFV lookup failure never fails the
// underlying guide read (§80 Tool Surface Hydration).
func (s *Service) guideCFV(ctx context.Context, ids []pgtype.UUID) map[pgtype.UUID]map[string]any {
	if s == nil || s.store == nil || s.store.pool == nil || s.store.pool.Reader == nil || len(ids) == 0 {
		return nil
	}

	return customfields.EntityFieldValuesForEntities(ctx, db.NewQueries(s.store.pool.Reader), "eca_guide", ids)
}

// mergeGuideCFV projects CFV onto the public guide DTO. pathway_steps is
// field-shaped JSONB, so a valid CFV repeater value overlays the stored base;
// typed identity/lifecycle columns are never shadowed. The full CFV map is
// also exposed for comparison consumers that need schema-keyed values.
func mergeGuideCFV(dto *GuideDTO, cfv map[string]any) {
	if dto == nil || len(cfv) == 0 {
		return
	}

	values := make(map[string]any, len(cfv))
	for k, v := range cfv {
		values[k] = v
	}
	dto.FieldValues = values

	if steps, ok := cfv["pathway_steps"]; ok {
		if raw, err := json.Marshal(steps); err == nil && isJSONArray(raw) {
			dto.PathwaySteps = json.RawMessage(raw)
		}
	}
}

// guideIDs extracts row ids for batched CFV reads.
func guideIDs(rows []GuideRow) []pgtype.UUID {
	ids := make([]pgtype.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}

	return ids
}

func (s *Service) ListGuides(ctx context.Context, destSpaceID pgtype.UUID, purpose, provider string) ([]GuideDTO, error) {
	rows, err := s.store.ListGuides(ctx, destSpaceID, purpose, provider)
	if err != nil {
		return nil, err
	}

	cfvByID := s.guideCFV(ctx, guideIDs(rows))
	out := make([]GuideDTO, 0, len(rows))
	for _, r := range rows {
		d := guideDTO(r)
		mergeGuideCFV(&d, cfvByID[r.ID])
		out = append(out, d)
	}

	return out, nil
}

// GetGuide returns a guide detail plus approved community updates. The
// guide_slug field links back to the editorial guide that claims this
// row when one exists (§109 — tool→guide half of the cross-link).
func (s *Service) GetGuide(ctx context.Context, id pgtype.UUID) (*GuideDetailDTO, error) {
	g, err := s.store.GetGuide(ctx, id)
	if err != nil {
		return nil, err
	}

	updates, err := s.store.ListApprovedUpdates(ctx, id)
	if err != nil {
		return nil, err
	}

	dto := guideDTO(g)
	mergeGuideCFV(&dto, s.guideCFV(ctx, []pgtype.UUID{g.ID})[g.ID])
	// Slug resolution is best-effort — a lookup failure must not sink the
	// detail payload the way a missing slug silently skips the back-link.
	if slug, serr := s.store.GuideSlugForGuide(ctx, g); serr == nil {
		dto.GuideSlug = slug
	} else {
		slog.Warn("ecaguide: guide_slug resolution failed", "id", g.ID.String(), "error", serr)
	}

	return &GuideDetailDTO{Guide: dto, Updates: updateDTOs(updates)}, nil
}

// CompareGuides returns published guides side-by-side per provider.
func (s *Service) CompareGuides(ctx context.Context, destSpaceID pgtype.UUID, providerIDs []pgtype.UUID) ([]GuideDTO, error) {
	if len(providerIDs) == 0 {
		return nil, fmt.Errorf("%w: provider_ids is required", errpkg.ErrInvalid)
	}

	if len(providerIDs) > 8 {
		return nil, fmt.Errorf("%w: provider_ids: max 8 providers", errpkg.ErrInvalid)
	}

	rows, err := s.store.CompareGuides(ctx, destSpaceID, providerIDs)
	if err != nil {
		return nil, err
	}

	cfvByID := s.guideCFV(ctx, guideIDs(rows))
	out := make([]GuideDTO, 0, len(rows))
	for _, r := range rows {
		d := guideDTO(r)
		mergeGuideCFV(&d, cfvByID[r.ID])
		out = append(out, d)
	}

	return out, nil
}

// CreateCommunityUpdate queues a member-submitted fee/timeline report.
func (s *Service) CreateCommunityUpdate(ctx context.Context, guideID, userID pgtype.UUID, in UpdateRequest) (string, error) {
	if in.FeeEstimate == "" && in.TurnaroundDays == nil && in.Note == "" {
		return "", fmt.Errorf("%w: at least one of fee_estimate, turnaround_days or note is required", errpkg.ErrInvalid)
	}

	if in.StepIndex != nil && *in.StepIndex < 0 {
		return "", fmt.Errorf("%w: step_index must be >= 0", errpkg.ErrInvalid)
	}

	if in.TurnaroundDays != nil && *in.TurnaroundDays < 0 {
		return "", fmt.Errorf("%w: turnaround_days must be >= 0", errpkg.ErrInvalid)
	}

	if len(in.FeeEstimate) > 100 {
		return "", fmt.Errorf("%w: fee_estimate is too long (max 100 chars)", errpkg.ErrInvalid)
	}

	if len(in.Note) > 500 {
		return "", fmt.Errorf("%w: note is too long (max 500 chars)", errpkg.ErrInvalid)
	}

	// step_index must reference a real step in the target guide — bound it
	// against the published guide's pathway_steps length. step_id is the
	// authoritative locator when present — it must resolve in the current
	// steps, and the index bounds check is skipped (the index is display
	// context only).
	stepID := strings.TrimSpace(in.StepID)
	if stepID != "" || in.StepIndex != nil {
		guide, err := s.store.GetGuide(ctx, guideID)
		if err != nil {
			return "", err
		}

		// Validate against the effective public steps — CFV wins over the typed
		// compatibility projection, so a user-submitted step_id always comes
		// from the CFV-overlaid array.
		effectiveSteps := effectivePathwaySteps(guide.PathwaySteps, s.guideCFV(ctx, []pgtype.UUID{guideID})[guideID])

		if stepID != "" {
			if repeater.IndexOfID(effectiveSteps, stepID) < 0 {
				return "", fmt.Errorf("%w: step_id does not match any step in this guide", errpkg.ErrInvalid)
			}
		} else {
			var steps []json.RawMessage
			if len(effectiveSteps) > 0 {
				_ = json.Unmarshal(effectiveSteps, &steps)
			}

			if int(*in.StepIndex) >= len(steps) {
				return "", fmt.Errorf("%w: step_index out of range for this guide", errpkg.ErrInvalid)
			}
		}
	}

	id, err := s.store.CreateCommunityUpdate(ctx, guideID, userID, in.StepIndex, stepID, in.FeeEstimate, in.TurnaroundDays, in.Note)
	if err != nil {
		return "", err
	}

	return uuidStr(id), nil
}

// AdminListGuides returns guides in any status (admin).
func (s *Service) AdminListGuides(ctx context.Context, destSpaceID pgtype.UUID, status, sort, q string, page, limit int32) ([]GuideDTO, int64, error) {
	rows, total, err := s.store.AdminListGuides(ctx, destSpaceID, status, sort, q, page, limit)
	if err != nil {
		return nil, 0, err
	}

	return guideDTOs(rows), total, nil
}

// CreateGuide inserts a guide (admin).
func (s *Service) CreateGuide(ctx context.Context, in GuideRequest) (*GuideDTO, error) {
	if in.DestinationSpaceID == "" || in.ProviderID == "" || in.Purpose == "" || in.PathwaySteps == nil {
		return nil, fmt.Errorf("%w: destination_space_id, provider_id, purpose and pathway_steps are required", errpkg.ErrInvalid)
	}

	if !validPurpose(in.Purpose) {
		return nil, fmt.Errorf("%w: purpose must be one of %s", errpkg.ErrInvalid, purposeList())
	}

	if !isJSONArray(*in.PathwaySteps) {
		return nil, fmt.Errorf("%w: pathway_steps must be a JSON array", errpkg.ErrInvalid)
	}

	// Direct-publish on create would skip the HITL stamps and the search
	// index enqueue — publication must go through approve (ADR-088).
	if in.Status == StatusPublished {
		return nil, fmt.Errorf("%w: publishing requires the approve endpoint", errpkg.ErrInvalid)
	}

	if in.Status != "" && !validGuideStatus(in.Status) {
		return nil, fmt.Errorf("%w: status must be one of draft, ai_draft, pending, rejected", errpkg.ErrInvalid)
	}

	row := GuideRow{
		Purpose: in.Purpose,
		Status:  orDefault(in.Status, StatusDraft),
	}
	if err := row.DestinationSpaceID.Scan(in.DestinationSpaceID); err != nil {
		return nil, fmt.Errorf("%w: invalid destination_space_id", errpkg.ErrInvalid)
	}

	if err := row.ProviderID.Scan(in.ProviderID); err != nil {
		return nil, fmt.Errorf("%w: invalid provider_id", errpkg.ErrInvalid)
	}

	row.PathwaySteps = *in.PathwaySteps
	if in.DocumentsRequired != nil {
		row.DocumentsRequired = *in.DocumentsRequired
	}

	if in.AcceptedFor != nil {
		row.AcceptedFor = *in.AcceptedFor
	}

	row.FeeEstimate = in.FeeEstimate
	row.Currency = in.Currency
	row.TimelineEstimate = in.TimelineEstimate
	row.OfficialURL = in.OfficialURL
	if in.AIGenerated != nil {
		row.AIGenerated = *in.AIGenerated
	}

	id, err := s.store.CreateGuide(ctx, row)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, fmt.Errorf("%w: a guide already exists for this destination/provider/purpose", errpkg.ErrAlreadyExists)
		}

		return nil, err
	}

	dto := guideDTO(row)
	dto.ID = uuidStr(id)

	return &dto, nil
}

// UpdateGuide applies a partial update (admin).
// Publishing is rejected here — the approve endpoint stamps the
// hitl_reviewed_* columns and enqueues search indexing; a bare PATCH
// must not be able to bypass that lifecycle (ADR-088).
func (s *Service) UpdateGuide(ctx context.Context, id pgtype.UUID, in GuideRequest) error {
	if in.Status == StatusPublished {
		return fmt.Errorf("%w: publishing requires POST /admin/eca-guides/{id}/approve", errpkg.ErrInvalid)
	}

	if in.Status != "" && !validGuideStatus(in.Status) {
		return fmt.Errorf("%w: status must be one of draft, ai_draft, pending, rejected", errpkg.ErrInvalid)
	}

	if in.Purpose != "" && !validPurpose(in.Purpose) {
		return fmt.Errorf("%w: purpose must be one of %s", errpkg.ErrInvalid, purposeList())
	}

	if in.PathwaySteps != nil && !isJSONArray(*in.PathwaySteps) {
		return fmt.Errorf("%w: pathway_steps must be a JSON array", errpkg.ErrInvalid)
	}

	row := GuideRow{
		Purpose:          in.Purpose,
		FeeEstimate:      in.FeeEstimate,
		Currency:         in.Currency,
		TimelineEstimate: in.TimelineEstimate,
		OfficialURL:      in.OfficialURL,
		Status:           in.Status,
	}
	if in.PathwaySteps != nil {
		row.PathwaySteps = *in.PathwaySteps
	}

	if in.DocumentsRequired != nil {
		row.DocumentsRequired = *in.DocumentsRequired
	}

	if in.AcceptedFor != nil {
		row.AcceptedFor = *in.AcceptedFor
	}

	if in.IsActive != nil {
		row.IsActive = pgtype.Bool{Bool: *in.IsActive, Valid: true}
	}

	if err := s.store.UpdateGuide(ctx, id, row); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return fmt.Errorf("%w: a guide already exists for this destination/provider/purpose", errpkg.ErrAlreadyExists)
		}

		return err
	}

	// Re-sync the search doc — a published guide edited by an admin must
	// not go stale in Meilisearch; non-indexable rows are dropped by the
	// indexer's is_indexable check, so this is a no-op for drafts.
	s.enqueueIndex(id)

	return nil
}

// maxReviewNotesLen bounds hitl_review_notes — audit-trail text stored and
// re-echoed in admin views, so it gets a real bound like note bodies.
const maxReviewNotesLen = 2000

// ApproveGuide publishes a guide after HITL review and enqueues it for
// Meilisearch indexing.
func (s *Service) ApproveGuide(ctx context.Context, id, reviewerID pgtype.UUID, notes string) error {
	if len(notes) > maxReviewNotesLen {
		return fmt.Errorf("%w: review_notes is too long (max %d chars)", errpkg.ErrInvalid, maxReviewNotesLen)
	}

	if err := s.store.ApproveGuide(ctx, id, reviewerID, notes); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return s.guideTransitionErr(ctx, id)
		}
		return err
	}

	s.enqueueIndex(id)

	return nil
}

// AdminListUpdates returns community updates for moderation.
func (s *Service) AdminListUpdates(ctx context.Context, status, sort, q string, page, limit int32) ([]UpdateDTO, int64, error) {
	rows, total, err := s.store.AdminListUpdates(ctx, status, sort, q, page, limit)
	if err != nil {
		return nil, 0, err
	}

	return updateDTOs(rows), total, nil
}

// ModerateUpdate approves or rejects a community update.
func (s *Service) ModerateUpdate(ctx context.Context, id, reviewerID pgtype.UUID, status string) error {
	if status != StatusApproved && status != StatusRejected {
		return fmt.Errorf("%w: status must be approved or rejected", errpkg.ErrInvalid)
	}

	// Load the row first: only a pending update may transition — re-approving
	// would re-apply the patch, and rejecting an already-approved update
	// would mark it rejected while the patch stays applied to the guide.
	pending, err := s.store.GetUpdateByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("ecaguide: moderate update: preload: %w", err)
	}

	if pending.Status != StatusPending {
		return fmt.Errorf("%w: update is already %s", errpkg.ErrInvalid, pending.Status)
	}

	if status == StatusApproved {
		// Validate the step index is still in range BEFORE the apply — a
		// stale index must fail here or the guide gets a patch against the
		// wrong step list shape. Submissions carrying a step_id skip this
		// check: the store re-resolves the id against the locked patch base
		// at apply time, so a stale display-context index cannot block a
		// valid patch.
		if pending.StepIndex.Valid && !pending.StepID.Valid {
			g, err := s.store.GetGuideAnyStatus(ctx, pending.GuideID)
			if err != nil {
				return fmt.Errorf("ecaguide: moderate update: guide lookup: %w", err)
			}

			var steps []json.RawMessage
			if len(g.PathwaySteps) > 0 {
				_ = json.Unmarshal(g.PathwaySteps, &steps)
			}

			if pending.StepIndex.Int32 < 0 || int(pending.StepIndex.Int32) >= len(steps) {
				return fmt.Errorf("%w: step_index out of range (guide has %d steps)", errpkg.ErrInvalid, len(steps))
			}
		}

		// Apply BEFORE flipping the row to approved: if the apply fails the
		// row stays pending and the review can be retried. A status-write
		// failure instead leaves an applied-but-pending update that a retry
		// simply re-applies (the patch writes absolute values, so it is
		// idempotent).
		stepID := ""
		if pending.StepID.Valid {
			stepID = pending.StepID.String
		}
		if err := s.store.ApplyApprovedUpdateToGuide(ctx, pending.GuideID, stepID, pending.StepIndex, pending.FeeEstimate, pending.TurnaroundDays); err != nil {
			return fmt.Errorf("ecaguide: moderate update: apply: %w", err)
		}
	}

	if err := s.store.ModerateUpdate(ctx, id, reviewerID, status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// The WHERE's status='pending' predicate lost a concurrent
			// review race — the row exists but was already decided.
			return fmt.Errorf("%w: update was already reviewed", errpkg.ErrInvalid)
		}

		return err
	}

	return nil
}

// ---------------------------------------------------------------------
// DTO helpers
// ---------------------------------------------------------------------

func guideDTOs(rows []GuideRow) []GuideDTO {
	out := make([]GuideDTO, 0, len(rows))
	for _, g := range rows {
		out = append(out, guideDTO(g))
	}

	return out
}

func guideDTO(g GuideRow) GuideDTO {
	d := GuideDTO{
		ID:                 uuidStr(g.ID),
		DestinationSpaceID: uuidStr(g.DestinationSpaceID),
		ProviderID:         uuidStr(g.ProviderID),
		Purpose:            g.Purpose,
		PathwaySteps:       json.RawMessage(g.PathwaySteps),
		Status:             g.Status,
		IsActive:           g.IsActive.Bool,
		AIGenerated:        g.AIGenerated,
		IsJapabotIndexed:   g.IsJapabotIndexed,
	}
	if g.DestinationSpaceName != nil {
		d.DestinationSpaceName = *g.DestinationSpaceName
	}

	if g.ProviderSlug != nil {
		d.ProviderSlug = *g.ProviderSlug
	}

	if g.ProviderName != nil {
		d.ProviderName = *g.ProviderName
	}

	if g.FeeEstimate != nil {
		d.FeeEstimate = *g.FeeEstimate
	}

	if g.Currency != nil {
		d.Currency = *g.Currency
	}

	if g.TimelineEstimate != nil {
		d.TimelineEstimate = *g.TimelineEstimate
	}

	if len(g.DocumentsRequired) > 0 {
		d.DocumentsRequired = json.RawMessage(g.DocumentsRequired)
	}

	if len(g.AcceptedFor) > 0 {
		d.AcceptedFor = json.RawMessage(g.AcceptedFor)
	}

	if g.OfficialURL != nil {
		d.OfficialURL = *g.OfficialURL
	}

	if g.SourceURLLastChecked.Valid {
		d.SourceURLLastChecked = g.SourceURLLastChecked.Time.Format("2006-01-02")
	}

	if g.AIModel != nil {
		d.AIModel = *g.AIModel
	}

	if g.AIPromptHash != nil {
		d.AIPromptHash = *g.AIPromptHash
	}

	return d
}

func updateDTOs(rows []UpdateRow) []UpdateDTO {
	out := make([]UpdateDTO, 0, len(rows))

	for _, u := range rows {
		d := UpdateDTO{
			ID:      uuidStr(u.ID),
			GuideID: uuidStr(u.GuideID),
			Status:  u.Status,
		}
		if u.UserName != nil {
			d.UserName = *u.UserName
		}

		if u.UserVerified != nil {
			d.UserVerified = *u.UserVerified
		}

		if u.UserVerificationType != nil {
			d.UserVerificationType = *u.UserVerificationType
		}

		if u.StepIndex.Valid {
			v := u.StepIndex.Int32
			d.StepIndex = &v
		}
		if u.StepID.Valid {
			d.StepID = u.StepID.String
		}

		if u.FeeEstimate != nil {
			d.FeeEstimate = *u.FeeEstimate
		}

		if u.TurnaroundDays.Valid {
			v := u.TurnaroundDays.Int32
			d.TurnaroundDays = &v
		}

		if u.Note != nil {
			d.Note = *u.Note
		}

		if u.CreatedAt.Valid {
			d.CreatedAt = u.CreatedAt.Time.Format(time.RFC3339)
		}

		if u.DestinationSpaceName != nil {
			d.DestinationSpaceName = *u.DestinationSpaceName
		}

		if u.ProviderName != nil {
			d.ProviderName = *u.ProviderName
		}

		if u.GuidePurpose != nil {
			d.GuidePurpose = *u.GuidePurpose
		}

		out = append(out, d)
	}

	return out
}

// validPurposes is the §109 purpose enum — guides outside this set are
// unreachable via the public purpose filter and the admin form options.
var validPurposes = map[string]bool{
	"immigration":             true,
	"study":                   true,
	"scholarship":             true,
	"employment":              true,
	"professional_licensure":  true,
	"professional_membership": true,
	"pension_recognition":     true,
}

func validPurpose(p string) bool { return validPurposes[p] }

// validGuideStatus is the eca_guides.status enum minus 'published' —
// publication requires the approve endpoint (HITL stamps + index
// enqueue); the status column has no CHECK constraint so service-side
// validation is the only guard.
var validGuideStatuses = map[string]bool{
	StatusDraft:    true,
	StatusAIDraft:  true,
	StatusPending:  true,
	StatusRejected: true,
}

func validGuideStatus(s string) bool { return validGuideStatuses[s] }

// purposeList renders the enum for validation error messages and AI
// prompts — single source so a new value never drifts the strings.
func purposeList() string {
	keys := make([]string, 0, len(validPurposes))
	for k := range validPurposes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

// isJSONArray reports whether raw is a JSON array — pathway_steps drives
// the public step list and the step_index bound on community updates, so
// a non-array value would silently break both.
func isJSONArray(raw json.RawMessage) bool {
	var arr []json.RawMessage
	return json.Unmarshal(raw, &arr) == nil
}

// effectivePathwaySteps resolves the steps array a public reader — and
// therefore a submitting user — actually sees: the CFV repeater value when
// it marshals back to a valid array, the typed compatibility projection
// otherwise. Submission validation must run against this projection, never
// the raw typed column: legacy rows carried mismatched step locators across
// the two copies (reconciled in 001254), and CFV is canonical on reads.
func effectivePathwaySteps(typed json.RawMessage, cfv map[string]any) json.RawMessage {
	if steps, ok := cfv["pathway_steps"]; ok {
		if raw, err := json.Marshal(steps); err == nil && isJSONArray(raw) {
			return raw
		}
	}
	return typed
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}

	return v
}

func uuidStr(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}

	b := u.Bytes

	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// RejectGuide marks a pending/draft guide rejected (HITL reject from the
// unified moderation queue).
func (s *Service) RejectGuide(ctx context.Context, id, reviewerID pgtype.UUID, notes string) error {
	if len(notes) > maxReviewNotesLen {
		return fmt.Errorf("%w: review_notes is too long (max %d chars)", errpkg.ErrInvalid, maxReviewNotesLen)
	}

	if err := s.store.RejectGuide(ctx, id, reviewerID, notes); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return s.guideTransitionErr(ctx, id)
		}
		return err
	}

	return nil
}

// AdminListProviders returns providers including inactive, paginated
// (admin).
func (s *Service) AdminListProviders(ctx context.Context, sort, q string, page, limit int32) ([]ProviderDTO, int64, error) {
	if limit <= 0 {
		limit = 50
	}

	if page <= 0 {
		page = 1
	}

	rows, total, err := s.store.AdminListProviders(ctx, sort, q, page, limit)
	if err != nil {
		return nil, 0, err
	}

	out := make([]ProviderDTO, 0, len(rows))
	for _, p := range rows {
		out = append(out, providerDTOAdmin(p))
	}

	return out, total, nil
}

// CreateProvider inserts a provider (admin).
func (s *Service) CreateProvider(ctx context.Context, in ProviderRequest) (ProviderDTO, error) {
	in.Slug = strings.ToLower(strings.TrimSpace(in.Slug))
	in.Name = strings.TrimSpace(in.Name)
	if in.Slug == "" || in.Name == "" {
		return ProviderDTO{}, fmt.Errorf("%w: slug and name are required", errpkg.ErrInvalid)
	}

	var website *string
	if in.Website != "" {
		website = &in.Website
	}

	var active pgtype.Bool
	if in.IsActive != nil {
		active = pgtype.Bool{Bool: *in.IsActive, Valid: true}
	}

	id, err := s.store.CreateProvider(ctx, in.Slug, in.Name, website, active)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ProviderDTO{}, fmt.Errorf("%w: a provider with this slug already exists", errpkg.ErrAlreadyExists)
		}

		return ProviderDTO{}, err
	}

	row := ProviderRow{ID: id, Slug: in.Slug, Name: in.Name, Website: website, IsActive: true}
	if in.IsActive != nil {
		row.IsActive = *in.IsActive
	}

	return providerDTO(row), nil
}

// UpdateProvider applies a partial update (admin).
func (s *Service) UpdateProvider(ctx context.Context, id pgtype.UUID, in ProviderRequest) error {
	var website *string
	if in.Website != "" {
		website = &in.Website
	}

	var active pgtype.Bool
	if in.IsActive != nil {
		active = pgtype.Bool{Bool: *in.IsActive, Valid: true}
	}

	slug := strings.ToLower(strings.TrimSpace(in.Slug))
	if err := s.store.UpdateProvider(ctx, id, slug, strings.TrimSpace(in.Name), website, active); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return fmt.Errorf("%w: a provider with this slug already exists", errpkg.ErrAlreadyExists)
		}

		return err
	}

	return nil
}

// DeleteProvider removes a provider with no referencing guides.
func (s *Service) DeleteProvider(ctx context.Context, id pgtype.UUID) error {
	if err := s.store.DeleteProvider(ctx, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && (pgErr.Code == "23503" || pgErr.Code == "23001") {
			return fmt.Errorf("%w: provider is still referenced by guides", errpkg.ErrInUse)
		}

		return err
	}

	return nil
}

// DeleteGuide removes a non-published guide.
func (s *Service) DeleteGuide(ctx context.Context, id pgtype.UUID) error {
	if err := s.store.DeleteGuide(ctx, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// The status-guarded DELETE conflates missing with
			// published — distinguish so the admin sees the real reason.
			if _, gerr := s.store.GetGuideAnyStatus(ctx, id); gerr != nil {
				return pgx.ErrNoRows
			}
			return fmt.Errorf("%w: published guides cannot be deleted — deactivate instead", errpkg.ErrInvalidStatusTransition)
		}
		return err
	}

	return nil
}

// guideTransitionErr distinguishes a guarded-transition ErrNoRows: the
// row is genuinely missing vs. in a status the transition forbids (e.g.
// approve on a published row must not overwrite the original HITL
// stamps — the store only transitions draft/ai_draft/pending).
func (s *Service) guideTransitionErr(ctx context.Context, id pgtype.UUID) error {
	row, err := s.store.GetGuideAnyStatus(ctx, id)
	if err != nil {
		return pgx.ErrNoRows
	}

	return fmt.Errorf("%w: guide is '%s' — only draft, ai_draft or pending can be approved or rejected", errpkg.ErrInvalidStatusTransition, row.Status)
}

// TaskEnqueuer is the minimal interface for enqueueing Asynq tasks —
// used to fire search:index_entity on guide publish (ADR-088).
type TaskEnqueuer interface {
	Enqueue(taskType string, payload []byte, opts ...interface{}) error
}

// SetEnqueuer injects the Asynq task enqueuer for search indexing.
// Nil-safe: indexing becomes a graceful no-op.
func (s *Service) SetEnqueuer(e TaskEnqueuer) { s.enqueuer = e }

// GenerateGuideDraft implements the ECA branch of the
// tool:generate_draft worker task — the AI Gateway returns a guide JSON
// document which is validated and inserted as an ai_draft row for HITL
// review (ADR-088). destination_space_id and provider_id params are
// required (the row must join real entities).
func (s *Service) GenerateGuideDraft(ctx context.Context, params map[string]string) error {
	if s.aiDispatcher == nil {
		return errors.New("ecaguide: no AI dispatcher configured")
	}

	var dest, provider pgtype.UUID
	if err := dest.Scan(params["destination_space_id"]); err != nil {
		return errors.New("ecaguide: destination_space_id param is required")
	}

	if err := provider.Scan(params["provider_id"]); err != nil {
		return errors.New("ecaguide: provider_id param is required")
	}

	systemPrompt := "You are the " + brand.Get() + " Content Agent. Produce an ECA guide as " +
		"STRICT JSON (no markdown fences): " +
		`{"purpose":"` + strings.ReplaceAll(purposeList(), ", ", "|") + `",` +
		`"pathway_steps":[{"step":1,"title":"...","detail":"...","duration":"..."}],` +
		`"fee_estimate":"...","currency":"ISO-4217","timeline_estimate":"...",` +
		`"documents_required":["..."],"accepted_for":["..."],"official_url":"https://..."}. ` +
		"pathway_steps must cover account creation through report delivery."
	userPrompt := formatParams(params)

	// ai_prompt_hash = SHA256(prompt) for ADR-088 audit reproducibility.
	promptHash := sha256Hex(systemPrompt + "\n" + userPrompt)

	resp, err := s.aiDispatcher.Dispatch(ctx, "content_generation", AIRequest{
		SystemPrompt: systemPrompt,
		UserPrompt:   userPrompt,
	})
	if err != nil {
		return fmt.Errorf("ecaguide: generate draft: AI dispatch: %w", err)
	}

	var out struct {
		Purpose           string           `json:"purpose"`
		PathwaySteps      *json.RawMessage `json:"pathway_steps"`
		FeeEstimate       *string          `json:"fee_estimate"`
		Currency          *string          `json:"currency"`
		TimelineEstimate  *string          `json:"timeline_estimate"`
		DocumentsRequired *json.RawMessage `json:"documents_required"`
		AcceptedFor       *json.RawMessage `json:"accepted_for"`
		OfficialURL       *string          `json:"official_url"`
	}

	if err := json.Unmarshal(extractJSON(resp.Text), &out); err != nil {
		return fmt.Errorf("ecaguide: generate draft: unparseable AI output: %w", err)
	}

	if out.Purpose == "" || out.PathwaySteps == nil {
		return errors.New("ecaguide: generate draft: AI output missing required fields")
	}

	if !isJSONArray(*out.PathwaySteps) {
		return errors.New("ecaguide: generate draft: pathway_steps is not a JSON array")
	}

	// An explicit purpose param overrides the model's choice — admins use it
	// to target a specific (dest × provider × purpose) slot. Whichever source
	// wins, it must be a §109 purpose value or the guide lands in no filter.
	purpose := out.Purpose
	if params["purpose"] != "" {
		purpose = params["purpose"]
	}

	if !validPurpose(purpose) {
		return fmt.Errorf("ecaguide: generate draft: invalid purpose %q", purpose)
	}

	row := GuideRow{
		DestinationSpaceID: dest,
		ProviderID:         provider,
		Purpose:            purpose,
		PathwaySteps:       *out.PathwaySteps,
		FeeEstimate:        out.FeeEstimate,
		Currency:           out.Currency,
		TimelineEstimate:   out.TimelineEstimate,
		OfficialURL:        out.OfficialURL,
		Status:             StatusAIDraft,
		AIGenerated:        true,
		AIPromptHash:       &promptHash,
	}
	if resp.Model != "" {
		row.AIModel = &resp.Model
	}
	if out.DocumentsRequired != nil {
		row.DocumentsRequired = *out.DocumentsRequired
	}

	if out.AcceptedFor != nil {
		row.AcceptedFor = *out.AcceptedFor
	}

	_, err = s.store.CreateGuide(ctx, row)
	if err != nil {
		// (dest × provider × purpose) already exists — treat regeneration
		// as idempotent rather than a hard failure so retried
		// tool:generate_draft tasks succeed.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			slog.Info("ecaguide: draft skipped — guide already exists",
				"destination_space_id", dest.String(), "provider_id", provider.String(), "purpose", purpose)
			return nil
		}

		return err
	}

	return nil
}

// sha256Hex returns the hex-encoded SHA-256 of s (ADR-088 prompt hash).
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// extractJSON strips markdown fences around a model's JSON response.
func extractJSON(s string) []byte {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "```"); i >= 0 {
		s = s[i:]
		if j := strings.Index(s, "\n"); j >= 0 {
			s = s[j+1:]
		}

		if k := strings.LastIndex(s, "```"); k >= 0 {
			s = s[:k]
		}
	}

	start := strings.IndexAny(s, "{[")
	if start < 0 {
		return []byte(s)
	}

	return []byte(s[start:])
}

// formatParams renders admin form hints for the prompt.
func formatParams(params map[string]string) string {
	if len(params) == 0 {
		return "Generate the guide."
	}

	var b strings.Builder

	b.WriteString("Generate an ECA guide with these hints:\n")

	for k, v := range params {
		fmt.Fprintf(&b, "- %s: %s\n", k, v)
	}

	return b.String()
}

// enqueueIndex fires search:index_entity for a guide (fire-and-forget,
// Rule 8).
func (s *Service) enqueueIndex(id pgtype.UUID) {
	if s.enqueuer == nil {
		return
	}

	payload, err := json.Marshal(map[string]string{
		"entity_type": "eca_guide",
		"entity_id":   id.String(),
	})
	if err != nil {
		slog.Error("ecaguide: marshal index payload", "error", err)
		return
	}

	if err := s.enqueuer.Enqueue("search:index_entity", payload); err != nil {
		slog.Error("ecaguide: enqueue index task", "id", id.String(), "error", err)
	}
}
