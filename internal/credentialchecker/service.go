// Package credentialchecker — service.go orchestrates credential pathway
// lookup, community note submission, and admin HITL review workflow for
// the Professional Credential Recognition Checker (§94, ADR-102). It
// manages credential_pathways and credential_community_notes via the
// local Store. Feature-flagged via credential_checker.enabled
// system_setting (§94).
// // Ref: japaconnect-engineering/sections/94-professional-credential-checker.md
// //	japaconnect-engineering/adr/ADR-102-credential-checker.md
package credentialchecker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/customfields"
	"github.com/jedafe/japa/internal/db"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/intelligence/promoter"
)

// ProfessionDTO is the API response shape for a single profession.
type ProfessionDTO struct {
	ID       string `json:"id"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Category string `json:"category,omitempty"`
}

// PathwayDTO is the API response shape for a single credential pathway.
type PathwayDTO struct {
	ID                   string          `json:"id"`
	ProfessionID         pgtype.UUID     `json:"profession_id"`
	ProfessionSlug       string          `json:"profession_slug"`
	ProfessionName       string          `json:"profession_name"`
	ProfessionCategory   string          `json:"profession_category,omitempty"`
	IssuingSpaceID       string          `json:"issuing_space_id"`
	IssuingSpaceName     string          `json:"issuing_space_name,omitempty"`
	IssuingSpaceCode     string          `json:"issuing_space_code,omitempty"`
	DestinationSpaceID   string          `json:"destination_space_id"`
	DestinationSpaceName string          `json:"destination_space_name,omitempty"`
	DestinationSpaceCode string          `json:"destination_space_code,omitempty"`
	RegulatoryBody       string          `json:"regulatory_body"`
	RegulatoryBodyURL    string          `json:"regulatory_body_url,omitempty"`
	PathwayType          string          `json:"pathway_type"`
	TimelineEstimate     string          `json:"timeline_estimate,omitempty"`
	CostEstimateUSD      string          `json:"cost_estimate_usd,omitempty"`
	PathwayDescription   string          `json:"pathway_description"`
	PathwaySteps         json.RawMessage `json:"pathway_steps,omitempty"`
	// FieldValues carries the schema-keyed CFV map for comparison/editorial
	// surfaces; pathway_steps inside it is the effective CFV-overlaid value.
	FieldValues            map[string]any `json:"field_values,omitempty"`
	OfficialApplicationURL string         `json:"official_application_url,omitempty"`
	SourceURLLastChecked   string         `json:"source_url_last_checked,omitempty"`
	Status                 string         `json:"status"`
	IsActive               bool           `json:"is_active"`
	AIGenerated            bool           `json:"ai_generated"`
	AIModel                string         `json:"ai_model,omitempty"`
	AIPromptHash           string         `json:"ai_prompt_hash,omitempty"`
	HITLReviewedBy         string         `json:"hitl_reviewed_by,omitempty"`
	HITLReviewedByName     string         `json:"hitl_reviewed_by_name,omitempty"`
	HITLReviewedAt         string         `json:"hitl_reviewed_at,omitempty"`
	HITLReviewNotes        string         `json:"hitl_review_notes,omitempty"`
	IsJapabotIndexed       bool           `json:"is_japabot_indexed"`
	// GuideSlug is populated on the detail payload only — the editorial
	// guide (guide_category='credential') that claims this pathway, so
	// the public page can link back (§94 editorial integration).
	GuideSlug string `json:"guide_slug,omitempty"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// CommunityNoteDTO is the API response shape for a single community note.
// ProfessionName/DestinationSpaceName are populated on the admin
// moderation list only.
type CommunityNoteDTO struct {
	ID                   string `json:"id"`
	PathwayID            string `json:"pathway_id"`
	UserID               string `json:"user_id,omitempty"`
	UserName             string `json:"user_name,omitempty"`
	UserVerified         bool   `json:"user_verified,omitempty"`
	UserVerificationType string `json:"user_verification_type,omitempty"`
	Note                 string `json:"note"`
	Upvotes              int32  `json:"upvotes"`
	Status               string `json:"status"`
	CreatedAt            string `json:"created_at"`
	ProfessionName       string `json:"profession_name,omitempty"`
	DestinationSpaceName string `json:"destination_space_name,omitempty"`
}

// PathwayDetailDTO is the response for GET /credentials/:id — a pathway
// plus its published community notes.
type PathwayDetailDTO struct {
	Pathway PathwayDTO         `json:"pathway"`
	Notes   []CommunityNoteDTO `json:"notes"`
}

// CreatePathwayRequest is the request body for POST /admin/credentials.
type CreatePathwayRequest struct {
	ProfessionID           pgtype.UUID     `json:"profession_id"`
	IssuingSpaceID         string          `json:"issuing_space_id"`
	DestinationSpaceID     string          `json:"destination_space_id"`
	RegulatoryBody         string          `json:"regulatory_body"`
	RegulatoryBodyURL      string          `json:"regulatory_body_url"`
	PathwayType            string          `json:"pathway_type"`
	TimelineEstimate       string          `json:"timeline_estimate"`
	CostEstimateUSD        string          `json:"cost_estimate_usd"`
	PathwayDescription     string          `json:"pathway_description"`
	PathwaySteps           json.RawMessage `json:"pathway_steps"`
	OfficialApplicationURL string          `json:"official_application_url"`
	SourceURLLastChecked   string          `json:"source_url_last_checked"`
	Status                 string          `json:"status"`
	IsActive               *bool           `json:"is_active"`
	AIGenerated            *bool           `json:"ai_generated"`
	AIModel                string          `json:"ai_model"`
	AIPromptHash           string          `json:"ai_prompt_hash"`
}

// UpdatePathwayRequest is the request body for PATCH /admin/credentials/:id.
// All fields are optional (pointer); only provided fields are updated.
// is_japabot_indexed is intentionally absent — it is a GENERATED ALWAYS AS
// column computed from status + is_active and cannot be updated directly.
type UpdatePathwayRequest struct {
	ProfessionID           *pgtype.UUID     `json:"profession_id"`
	IssuingSpaceID         json.RawMessage  `json:"issuing_space_id"`
	DestinationSpaceID     *string          `json:"destination_space_id"`
	RegulatoryBody         *string          `json:"regulatory_body"`
	RegulatoryBodyURL      *string          `json:"regulatory_body_url"`
	PathwayType            *string          `json:"pathway_type"`
	TimelineEstimate       *string          `json:"timeline_estimate"`
	CostEstimateUSD        *string          `json:"cost_estimate_usd"`
	PathwayDescription     *string          `json:"pathway_description"`
	PathwaySteps           *json.RawMessage `json:"pathway_steps"`
	OfficialApplicationURL *string          `json:"official_application_url"`
	SourceURLLastChecked   *string          `json:"source_url_last_checked"`
	Status                 *string          `json:"status"`
	IsActive               *bool            `json:"is_active"`
}

// CreateNoteRequest is the request body for POST /credentials/:id/notes.
type CreateNoteRequest struct {
	Note string `json:"note"`
}

// ApprovePathwayRequest is the optional body for PATCH
// /admin/credentials/:id/approve.
type ApprovePathwayRequest struct {
	ReviewNotes *string `json:"review_notes"`
}

// maxReviewNotesLen bounds hitl_review_notes — audit-trail text stored and
// re-echoed in admin views, so it gets a real bound like note bodies.
const maxReviewNotesLen = 2000

func reviewNotesTooLong(notes *string) bool {
	return notes != nil && len(*notes) > maxReviewNotesLen
}

// ModerateNoteRequest is the body for PATCH /admin/credentials/notes/:id.
type ModerateNoteRequest struct {
	Status string `json:"status"` // published|rejected
}

// GeneratePathwayRequest is the request body for POST
// /admin/credentials/generate — queued via tool:generate_draft.
type GeneratePathwayRequest struct {
	ProfessionID       pgtype.UUID `json:"profession_id"`
	IssuingSpaceID     string      `json:"issuing_space_id"`
	DestinationSpaceID string      `json:"destination_space_id"`
}

// GeneratePathwayResponse is the response for the Content Agent draft
// generation endpoint. Returns the created pathway ID so the admin can
// navigate to the draft for HITL review.
type GeneratePathwayResponse struct {
	Status             string      `json:"status"`
	Message            string      `json:"message"`
	PathwayID          string      `json:"pathway_id,omitempty"`
	ProfessionID       pgtype.UUID `json:"profession_id,omitempty"`
	IssuingSpaceID     string      `json:"issuing_space_id,omitempty"`
	DestinationSpaceID string      `json:"destination_space_id,omitempty"`
}

// TaskEnqueuer is the Asynq seam used to queue search:index_entity after
// HITL approval and tool:generate_draft for Content Agent drafts. The
// server wires the concrete enqueuer after NewService (same pattern as
// ecaguide.Service).
type TaskEnqueuer interface {
	Enqueue(taskType string, payload []byte, opts ...interface{}) error
}

// Service holds the business logic for the Credential Checker.
type Service struct {
	store        *Store
	settings     *config.Settings
	aiDispatcher AIDispatcher
	enqueuer     TaskEnqueuer
	checker      FeatureChecker
	// topicResearcher is the shared search-then-fetch research pipeline
	// (spec 2026-12-23 §5). Credential recognition pathways are high-stakes
	// factual content — regulatory bodies, fees, timelines — and must not
	// write from training memory when research is available; nil retains
	// the legacy memory-only behavior for tests and offline environments.
	topicResearcher *promoter.TopicResearcher
}

// FeatureChecker is the feature_flags reachability read (§42) — the
// single source of truth for whether the tool is enabled. system_settings
// is consulted only as a fallback when no checker is injected.
type FeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// SetFeatureChecker injects the feature flag checker so Enabled reads
// the feature_flags table instead of drifting against system_settings.
func (s *Service) SetFeatureChecker(c FeatureChecker) { s.checker = c }

// Enabled reads the credential_checker.enabled flag (§94). The publish
// hook consults this so a flagged-off tool doesn't accumulate provisioned
// rows (attestation editorial precedent).
func (s *Service) Enabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "credential_checker.enabled")
	}

	if s.settings == nil {
		return false
	}

	return s.settings.GetBoolOr(ctx, "credential_checker.enabled", false)
}

// NewService creates a credential checker service.
func NewService(store *Store, settings *config.Settings) *Service {
	return &Service{
		store:    store,
		settings: settings,
	}
}

// SetEnqueuer injects the Asynq enqueuer used to queue search:index_entity
// after HITL approval and tool:generate_draft for AI pathway drafts.
func (s *Service) SetEnqueuer(e TaskEnqueuer) { s.enqueuer = e }

// SetAIDispatcher injects the AI Gateway dispatcher used by
// GeneratePathwayDraft to call the Content Agent (§20, ADR-088).
// Called after NewService once the dispatcher is available.
func (s *Service) SetAIDispatcher(d AIDispatcher) { s.aiDispatcher = d }

// SetTopicResearcher injects the shared search-then-fetch research pipeline.
func (s *Service) SetTopicResearcher(r *promoter.TopicResearcher) { s.topicResearcher = r }

// AIDispatcher is the subset of *ai.Dispatcher the credential checker
// service calls to generate pathway drafts. Local interface to avoid
// importing internal/ai (which would create an import cycle).
// Ref: §20, ADR-088 — same pattern as cvformatter.AIDispatcher.
type AIDispatcher interface {
	Dispatch(ctx context.Context, category string, req AIRequest) (AIResponse, error)
	HasCategory(category string) bool
}

// AIRequest is the provider-agnostic request envelope passed to the AI
// dispatcher. The adapter in internal/server converts this to ai.Request.
type AIRequest struct {
	SystemPrompt string
	UserPrompt   string
}

// AIResponse is the provider-agnostic response envelope returned by the
// AI dispatcher.
type AIResponse struct {
	Text  string
	Model string
}

// ListProfessions returns all credential professions as DTOs.
func (s *Service) ListProfessions(ctx context.Context) ([]ProfessionDTO, error) {
	rows, err := s.store.ListProfessions(ctx)
	if err != nil {
		return nil, fmt.Errorf("credentialchecker: list professions: %w", err)
	}

	dtos := make([]ProfessionDTO, 0, len(rows))
	for _, r := range rows {
		dtos = append(dtos, professionRowToDTO(r))
	}

	return dtos, nil
}

// GetProfessionBySlug returns a single profession by slug. Used by the
// Studio routing adapter to resolve a profession from the job's
// guide_category or topic_prompt.
func (s *Service) GetProfessionBySlug(ctx context.Context, slug string) (ProfessionRow, error) {
	return s.store.GetProfessionBySlug(ctx, slug)
}

// validPathwayStatuses is the credential_pathways.status enum minus
// 'published' — publication requires the approve endpoint; the column
// has no CHECK constraint so service-side validation is the only guard.
var validPathwayStatuses = map[string]bool{
	StatusDraft:    true,
	StatusAIDraft:  true,
	StatusPending:  true,
	StatusRejected: true,
}

func validPathwayStatus(s string) bool { return validPathwayStatuses[s] }

// validProfessionCategories mirrors the taxonomy the admin form and
// the seed use — anything else would land as an unfilterable
// free-text category (the column has no CHECK constraint).
var validProfessionCategories = map[string]bool{
	"medical":     true,
	"engineering": true,
	"legal":       true,
	"finance":     true,
	"education":   true,
	"other":       true,
}

func (s *Service) CreateProfession(ctx context.Context, input CreateProfessionInput) (ProfessionDTO, error) {
	input.Slug = strings.ToLower(strings.TrimSpace(input.Slug))
	input.Name = strings.TrimSpace(input.Name)
	cat := "other"
	if input.Category != nil {
		cat = strings.ToLower(strings.TrimSpace(*input.Category))
		if cat == "" {
			cat = "other"
		}
	}

	if input.Slug == "" {
		return ProfessionDTO{}, fmt.Errorf("%w: slug is required", errpkg.ErrInvalid)
	}

	if input.Name == "" {
		return ProfessionDTO{}, fmt.Errorf("%w: name is required", errpkg.ErrInvalid)
	}

	if !validProfessionCategories[cat] {
		return ProfessionDTO{}, fmt.Errorf("%w: category must be one of medical, engineering, legal, finance, education, other", errpkg.ErrInvalid)
	}
	input.Category = &cat

	row, err := s.store.CreateProfession(ctx, input)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ProfessionDTO{}, fmt.Errorf("%w: a profession with this slug already exists", errpkg.ErrAlreadyExists)
		}

		return ProfessionDTO{}, fmt.Errorf("credentialchecker: create profession: %w", err)
	}

	return professionRowToDTO(row), nil
}

// UpdateProfession updates a credential profession by id.
func (s *Service) UpdateProfession(ctx context.Context, id pgtype.UUID, input UpdateProfessionInput) (ProfessionDTO, error) {
	if input.Slug == nil && input.Name == nil && input.Category == nil {
		return ProfessionDTO{}, fmt.Errorf("%w: no fields to update", errpkg.ErrInvalid)
	}

	if input.Slug != nil {
		slug := strings.ToLower(strings.TrimSpace(*input.Slug))
		if slug == "" {
			return ProfessionDTO{}, fmt.Errorf("%w: slug must not be empty", errpkg.ErrInvalid)
		}
		input.Slug = &slug
	}

	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" {
			return ProfessionDTO{}, fmt.Errorf("%w: name must not be empty", errpkg.ErrInvalid)
		}
		input.Name = &name
	}

	if input.Category != nil {
		cat := strings.ToLower(strings.TrimSpace(*input.Category))
		if !validProfessionCategories[cat] {
			return ProfessionDTO{}, fmt.Errorf("%w: category must be one of medical, engineering, legal, finance, education, other", errpkg.ErrInvalid)
		}
		input.Category = &cat
	}

	row, err := s.store.UpdateProfession(ctx, id, input)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ProfessionDTO{}, fmt.Errorf("%w: a profession with this slug already exists", errpkg.ErrAlreadyExists)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return ProfessionDTO{}, err
		}

		return ProfessionDTO{}, fmt.Errorf("credentialchecker: update profession: %w", err)
	}

	return professionRowToDTO(row), nil
}

// DeleteProfession deletes a credential profession by id.
func (s *Service) DeleteProfession(ctx context.Context, id pgtype.UUID) error {
	if err := s.store.DeleteProfession(ctx, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && (pgErr.Code == "23503" || pgErr.Code == "23001") {
			return fmt.Errorf("%w: profession is still referenced by pathways", errpkg.ErrInUse)
		}

		return fmt.Errorf("credentialchecker: delete profession: %w", err)
	}

	return nil
}

// ListPathways returns a paginated, filtered list of published credential
// pathways. The destination/profession/issuing filters are optional.
// pathwayCFV returns batched display-ready custom field values for tool
// entities. The read is best-effort: a CFV lookup failure never fails the
// underlying pathway read (§80 Tool Surface Hydration).
func (s *Service) pathwayCFV(ctx context.Context, ids []pgtype.UUID) map[pgtype.UUID]map[string]any {
	if s == nil || s.store == nil || s.store.pool == nil || s.store.pool.Reader == nil || len(ids) == 0 {
		return nil
	}

	return customfields.EntityFieldValuesForEntities(ctx, db.NewQueries(s.store.pool.Reader), "credential_pathway", ids)
}

// mergePathwayCFV projects CFV onto the public pathway DTO. pathway_steps is
// field-shaped JSONB, so a valid CFV repeater value overlays the stored base;
// typed identity/lifecycle columns are never shadowed. The full CFV map is
// also exposed for comparison consumers that need schema-keyed values.
func mergePathwayCFV(dto *PathwayDTO, cfv map[string]any) {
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

// pathwayRowIDs extracts row ids for batched CFV reads.
func pathwayRowIDs(rows []PathwayRow) []pgtype.UUID {
	ids := make([]pgtype.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}

	return ids
}

func (s *Service) ListPathways(ctx context.Context, destSpaceID, issuingSpaceID, professionID pgtype.UUID, page, limit int32) ([]PathwayDTO, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := (page - 1) * limit

	rows, total, err := s.store.ListPathways(ctx, ListPathwaysFilter{
		DestinationSpaceID: destSpaceID,
		ProfessionID:       professionID,
		IssuingSpaceID:     issuingSpaceID,
		Status:             StatusPublished,
		Limit:              limit,
		Offset:             offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("credentialchecker: list pathways: %w", err)
	}

	cfvByID := s.pathwayCFV(ctx, pathwayRowIDs(rows))
	dtos := make([]PathwayDTO, 0, len(rows))
	for _, r := range rows {
		d := pathwayRowToDTO(r)
		mergePathwayCFV(&d, cfvByID[r.ID])
		dtos = append(dtos, d)
	}

	return dtos, total, nil
}

// GetPathway returns a single pathway by id plus its published community
// notes. Only published pathways are returned to public callers — draft,
// ai_draft, pending, and rejected pathways are hidden (ADR-088: ai_draft
// status is NEVER visible to end users).
func (s *Service) GetPathway(ctx context.Context, id pgtype.UUID) (PathwayDetailDTO, error) {
	row, err := s.store.GetPathwayByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PathwayDetailDTO{}, pgx.ErrNoRows
		}

		return PathwayDetailDTO{}, fmt.Errorf("credentialchecker: get pathway: %w", err)
	}

	if row.Status != StatusPublished || !row.IsActive {
		return PathwayDetailDTO{}, pgx.ErrNoRows
	}

	notes, err := s.store.GetPathwayNotes(ctx, id)
	if err != nil {
		slog.Error("credentialchecker: get pathway notes failed", "pathway_id", id, "error", err)

		notes = nil
	}

	noteDTOs := make([]CommunityNoteDTO, 0, len(notes))
	for _, n := range notes {
		d := noteRowToDTO(n)
		// Public readers get the display name only — the author's internal
		// user UUID must not leak on the public detail (GDPR minimization;
		// ECA's UpdateDTO already omits it).
		d.UserID = ""
		noteDTOs = append(noteDTOs, d)
	}

	dto := pathwayRowToDTO(row)
	mergePathwayCFV(&dto, s.pathwayCFV(ctx, []pgtype.UUID{row.ID})[row.ID])
	// Slug resolution is best-effort — a lookup failure must not sink the
	// detail payload the way a missing slug silently skips the back-link.
	if slug, serr := s.store.GuideSlugForPathway(ctx, row); serr == nil {
		dto.GuideSlug = slug
	}

	return PathwayDetailDTO{
		Pathway: dto,
		Notes:   noteDTOs,
	}, nil
}

// CreatePathway creates a new credential pathway. Admin-only
// (credential_checker.manage permission checked at route level).
func (s *Service) CreatePathway(ctx context.Context, req CreatePathwayRequest) (PathwayDTO, error) {
	if req.RegulatoryBody == "" {
		return PathwayDTO{}, fmt.Errorf("%w: regulatory_body is required", errpkg.ErrInvalid)
	}

	if req.PathwayDescription == "" {
		return PathwayDTO{}, fmt.Errorf("%w: pathway_description is required", errpkg.ErrInvalid)
	}

	if req.PathwayType == "" {
		return PathwayDTO{}, fmt.Errorf("%w: pathway_type is required", errpkg.ErrInvalid)
	}

	// pathway_type is unconstrained text — an out-of-enum value would
	// store fine but be unreachable via any filter (§94 enum).
	if !validPathwayTypes[strings.ToLower(strings.TrimSpace(req.PathwayType))] {
		return PathwayDTO{}, fmt.Errorf("%w: pathway_type must be one of direct, bridging_exam, supervised_practice, full_requalification", errpkg.ErrInvalid)
	}

	if len(req.PathwaySteps) > 0 && !isJSONArray(req.PathwaySteps) {
		return PathwayDTO{}, fmt.Errorf("%w: pathway_steps must be a JSON array", errpkg.ErrInvalid)
	}

	// Direct-publish on create would skip the HITL stamps and the search
	// index enqueue — publication must go through approve (ADR-088).
	if req.Status == StatusPublished {
		return PathwayDTO{}, fmt.Errorf("%w: publishing requires the approve endpoint", errpkg.ErrInvalid)
	}

	if req.Status != "" && !validPathwayStatus(req.Status) {
		return PathwayDTO{}, fmt.Errorf("%w: status must be one of draft, ai_draft, pending, rejected", errpkg.ErrInvalid)
	}

	var issuingSpaceID pgtype.UUID
	if err := issuingSpaceID.Scan(req.IssuingSpaceID); err != nil {
		return PathwayDTO{}, fmt.Errorf("%w: invalid issuing_space_id", errpkg.ErrInvalid)
	}

	var destSpaceID pgtype.UUID
	if err := destSpaceID.Scan(req.DestinationSpaceID); err != nil {
		return PathwayDTO{}, fmt.Errorf("%w: invalid destination_space_id", errpkg.ErrInvalid)
	}

	if issuingSpaceID == destSpaceID {
		return PathwayDTO{}, fmt.Errorf("%w: issuing and destination must differ", errpkg.ErrInvalid)
	}

	input := CreatePathwayInput{
		ProfessionID:       req.ProfessionID,
		IssuingSpaceID:     issuingSpaceID,
		DestinationSpaceID: destSpaceID,
		RegulatoryBody:     req.RegulatoryBody,
		PathwayType:        req.PathwayType,
		PathwayDescription: req.PathwayDescription,
		PathwaySteps:       req.PathwaySteps,
		Status:             req.Status,
		IsActive:           true,
	}
	if req.IsActive != nil {
		input.IsActive = *req.IsActive
	}

	if req.AIGenerated != nil {
		input.AIGenerated = *req.AIGenerated
	}

	if req.RegulatoryBodyURL != "" {
		input.RegulatoryBodyURL = &req.RegulatoryBodyURL
	}

	if req.TimelineEstimate != "" {
		input.TimelineEstimate = &req.TimelineEstimate
	}

	if req.CostEstimateUSD != "" {
		input.CostEstimateUSD = &req.CostEstimateUSD
	}

	if req.OfficialApplicationURL != "" {
		input.OfficialApplicationURL = &req.OfficialApplicationURL
	}

	if req.SourceURLLastChecked != "" {
		var d pgtype.Date
		if err := d.Scan(req.SourceURLLastChecked); err == nil {
			input.SourceURLLastChecked = d
		}
	}

	if req.AIModel != "" {
		input.AIModel = &req.AIModel
	}

	if req.AIPromptHash != "" {
		input.AIPromptHash = &req.AIPromptHash
	}

	row, err := s.store.CreatePathway(ctx, input)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return PathwayDTO{}, fmt.Errorf("%w: a pathway already exists for this profession/corridor", errpkg.ErrAlreadyExists)
		}

		return PathwayDTO{}, fmt.Errorf("credentialchecker: create pathway: %w", err)
	}

	return pathwayRowToDTO(row), nil
}

// UpdatePathway updates the mutable fields on a credential pathway.
// Admin-only (credential_checker.manage permission checked at route
// level). Only provided (non-nil) fields are updated.
// Publishing is rejected here — the approve endpoint stamps the
// hitl_reviewed_* columns and enqueues search indexing; a bare PATCH
// must not be able to bypass that lifecycle (ADR-088).
func (s *Service) UpdatePathway(ctx context.Context, id pgtype.UUID, req UpdatePathwayRequest) (PathwayDTO, error) {
	if req.Status != nil && *req.Status == StatusPublished {
		return PathwayDTO{}, fmt.Errorf("%w: publishing requires POST /admin/credentials/{id}/approve", errpkg.ErrInvalid)
	}

	if req.Status != nil && !validPathwayStatus(*req.Status) {
		return PathwayDTO{}, fmt.Errorf("%w: status must be one of draft, ai_draft, pending, rejected", errpkg.ErrInvalid)
	}

	if req.PathwaySteps != nil && !isJSONArray(*req.PathwaySteps) {
		return PathwayDTO{}, fmt.Errorf("%w: pathway_steps must be a JSON array", errpkg.ErrInvalid)
	}

	if req.PathwayType != nil && !validPathwayTypes[strings.ToLower(strings.TrimSpace(*req.PathwayType))] {
		return PathwayDTO{}, fmt.Errorf("%w: pathway_type must be one of direct, bridging_exam, supervised_practice, full_requalification", errpkg.ErrInvalid)
	}

	input := UpdatePathwayInput{
		ProfessionID:           req.ProfessionID,
		RegulatoryBody:         req.RegulatoryBody,
		RegulatoryBodyURL:      req.RegulatoryBodyURL,
		PathwayType:            req.PathwayType,
		TimelineEstimate:       req.TimelineEstimate,
		CostEstimateUSD:        req.CostEstimateUSD,
		PathwayDescription:     req.PathwayDescription,
		PathwaySteps:           req.PathwaySteps,
		OfficialApplicationURL: req.OfficialApplicationURL,
		Status:                 req.Status,
		IsActive:               req.IsActive,
	}

	// issuing_space_id is tri-state: key absent leaves the column unchanged,
	// explicit null/"" clears it to NULL, a UUID string sets it.
	if len(req.IssuingSpaceID) > 0 {
		raw := strings.TrimSpace(string(req.IssuingSpaceID))
		if raw == "null" || raw == `""` {
			input.ClearIssuingSpaceID = true
		} else {
			var uuidStr string
			if err := json.Unmarshal(req.IssuingSpaceID, &uuidStr); err != nil {
				return PathwayDTO{}, fmt.Errorf("%w: invalid issuing_space_id", errpkg.ErrInvalid)
			}

			var sid pgtype.UUID
			if err := sid.Scan(uuidStr); err != nil {
				return PathwayDTO{}, fmt.Errorf("%w: invalid issuing_space_id", errpkg.ErrInvalid)
			}

			input.IssuingSpaceID = &sid
		}
	}

	if req.DestinationSpaceID != nil && *req.DestinationSpaceID != "" {
		var sid pgtype.UUID
		if err := sid.Scan(*req.DestinationSpaceID); err != nil {
			return PathwayDTO{}, fmt.Errorf("%w: invalid destination_space_id", errpkg.ErrInvalid)
		}

		input.DestinationSpaceID = &sid
	}

	if req.SourceURLLastChecked != nil && *req.SourceURLLastChecked != "" {
		var d pgtype.Date
		if err := d.Scan(*req.SourceURLLastChecked); err != nil {
			return PathwayDTO{}, fmt.Errorf("%w: invalid source_url_last_checked", errpkg.ErrInvalid)
		}

		input.SourceURLLastChecked = &d
	}

	row, err := s.store.UpdatePathway(ctx, id, input)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PathwayDTO{}, pgx.ErrNoRows
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return PathwayDTO{}, fmt.Errorf("%w: a pathway already exists for this profession/corridor", errpkg.ErrAlreadyExists)
		}

		return PathwayDTO{}, fmt.Errorf("credentialchecker: update pathway: %w", err)
	}

	// Re-sync the search doc — a published pathway edited by an admin must
	// not go stale in Meilisearch; non-indexable rows are dropped by the
	// indexer's is_indexable check, so this is a no-op for drafts.
	s.enqueueIndex(id)

	return pathwayRowToDTO(row), nil
}

// RejectPathway marks a pathway rejected after HITL review. Mirrors
// ecaguide.RejectGuide — reviewers need a dispose path for bad drafts or
// the queue fills with unresolvable items.
func (s *Service) RejectPathway(ctx context.Context, id, reviewerID pgtype.UUID, notes *string) error {
	if reviewNotesTooLong(notes) {
		return fmt.Errorf("%w: review_notes is too long (max %d chars)", errpkg.ErrInvalid, maxReviewNotesLen)
	}

	if err := s.store.RejectPathway(ctx, id, reviewerID, notes); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return s.pathwayTransitionErr(ctx, id)
		}

		return fmt.Errorf("credentialchecker: reject pathway: %w", err)
	}

	return nil
}

// DeletePathway deletes a credential pathway by id for the platform.
func (s *Service) DeletePathway(ctx context.Context, id pgtype.UUID) error {
	if err := s.store.DeletePathway(ctx, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// The status-guarded DELETE conflates missing with
			// published — distinguish so the admin sees the real reason.
			if _, gerr := s.store.GetPathwayByID(ctx, id); gerr != nil {
				return pgx.ErrNoRows
			}
			return fmt.Errorf("%w: published pathways cannot be deleted — reject or deactivate first", errpkg.ErrInvalidStatusTransition)
		}
		return fmt.Errorf("credentialchecker: delete pathway: %w", err)
	}

	return nil
}

// pathwayTransitionErr distinguishes a guarded-transition ErrNoRows:
// the row is genuinely missing vs. in a status the transition forbids
// (approve on a published row must not overwrite the original HITL
// stamps — the store only transitions draft/ai_draft/pending).
func (s *Service) pathwayTransitionErr(ctx context.Context, id pgtype.UUID) error {
	row, err := s.store.GetPathwayByID(ctx, id)
	if err != nil {
		return pgx.ErrNoRows
	}

	return fmt.Errorf("%w: pathway is '%s' — only draft, ai_draft or pending can be approved or rejected", errpkg.ErrInvalidStatusTransition, row.Status)
}

// ApprovePathway marks a pathway as HITL-approved by the given reviewer.
// Admin-only (credential_checker.manage permission checked at route
// level). Sets hitl_reviewed_by, hitl_reviewed_at = now(), status =
// 'published'.
func (s *Service) ApprovePathway(ctx context.Context, id, reviewerID pgtype.UUID, notes *string) (PathwayDTO, error) {
	if reviewNotesTooLong(notes) {
		return PathwayDTO{}, fmt.Errorf("%w: review_notes is too long (max %d chars)", errpkg.ErrInvalid, maxReviewNotesLen)
	}

	if err := s.store.ApprovePathway(ctx, id, reviewerID, notes); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PathwayDTO{}, s.pathwayTransitionErr(ctx, id)
		}

		return PathwayDTO{}, fmt.Errorf("credentialchecker: approve pathway: %w", err)
	}

	row, err := s.store.GetPathwayByID(ctx, id)
	if err != nil {
		return PathwayDTO{}, fmt.Errorf("credentialchecker: fetch approved pathway: %w", err)
	}

	s.enqueueIndex(id)

	return pathwayRowToDTO(row), nil
}

// enqueueIndex fires search:index_entity so JapaBot/Meilisearch picks up
// the newly published pathway (§94 RAG, same pattern as ecaguide).
func (s *Service) enqueueIndex(id pgtype.UUID) {
	if s.enqueuer == nil {
		return
	}

	payload, _ := json.Marshal(map[string]string{
		"entity_type": "credential_pathway",
		"entity_id":   id.String(),
	})

	if err := s.enqueuer.Enqueue("search:index_entity", payload); err != nil {
		slog.Warn("credentialchecker: search:index_entity enqueue failed", "pathway_id", id.String(), "error", err)
	}
}

// CreateNote submits a community note on a pathway. Auth required
// (credential_checker.note permission checked at route level). Notes may
// only be submitted on published pathways — draft/ai_draft/pending
// pathways are not publicly visible and should not accumulate notes.
func (s *Service) CreateNote(ctx context.Context, pathwayID, userID pgtype.UUID, note string) (CommunityNoteDTO, error) {
	if note == "" {
		return CommunityNoteDTO{}, errors.New("note is required")
	}

	if len(note) > 1000 {
		return CommunityNoteDTO{}, fmt.Errorf("%w: note is too long (max 1000 chars)", errpkg.ErrInvalid)
	}

	pathway, err := s.store.GetPathwayByID(ctx, pathwayID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CommunityNoteDTO{}, pgx.ErrNoRows
		}

		return CommunityNoteDTO{}, fmt.Errorf("credentialchecker: note: get pathway: %w", err)
	}

	if pathway.Status != StatusPublished || !pathway.IsActive {
		return CommunityNoteDTO{}, pgx.ErrNoRows
	}

	id, createdAt, err := s.store.CreateNote(ctx, pathwayID, userID, note, StatusPending)
	if err != nil {
		return CommunityNoteDTO{}, fmt.Errorf("credentialchecker: create note: %w", err)
	}

	return CommunityNoteDTO{
		ID:        id.String(),
		PathwayID: pathwayID.String(),
		UserID:    userID.String(),
		Note:      note,
		Upvotes:   0,
		Status:    StatusPending,
		CreatedAt: formatTs(createdAt),
	}, nil
}

// AdminListNotes returns community notes (any status) for the admin
// moderation queue. Admin-only (credential_checker.manage permission
// checked at route level).
func (s *Service) AdminListNotes(ctx context.Context, status string, page, limit int32) ([]CommunityNoteDTO, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	rows, total, err := s.store.AdminListNotes(ctx, status, limit, (page-1)*limit)
	if err != nil {
		return nil, 0, fmt.Errorf("credentialchecker: admin list notes: %w", err)
	}

	dtos := make([]CommunityNoteDTO, 0, len(rows))
	for _, r := range rows {
		dtos = append(dtos, noteRowToDTO(r))
	}

	return dtos, total, nil
}

// ModerateNote approves ('published') or rejects ('rejected') a community
// note. Admin-only (credential_checker.manage permission checked at route
// level).
func (s *Service) ModerateNote(ctx context.Context, id pgtype.UUID, status string) error {
	if status != StatusPublished && status != StatusRejected {
		return fmt.Errorf("%w: status must be 'published' or 'rejected'", errpkg.ErrInvalid)
	}

	return s.store.ModerateNote(ctx, id, status)
}

// GeneratePathwayDraft creates an AI-drafted credential pathway in
// 'ai_draft' status via the AI Gateway Content Agent (§20, ADR-088).
// The draft is marked ai_generated=true with ai_model and ai_prompt_hash
// set from the generation call. It requires HITL approval (ApprovePathway)
// before publication. Ref: §20, ADR-088, geo-aware-tool-pattern.md.
//
// The method fails rather than inventing placeholder content stamped
// ai_generated=true — a draft claiming content_agent provenance for text
// AI never produced would corrupt the ADR-088 provenance chain.
func (s *Service) GeneratePathwayDraft(ctx context.Context, req GeneratePathwayRequest) (GeneratePathwayResponse, error) {
	var issuingSpaceID pgtype.UUID
	if err := issuingSpaceID.Scan(req.IssuingSpaceID); err != nil {
		return GeneratePathwayResponse{}, fmt.Errorf("%w: invalid issuing_space_id", errpkg.ErrInvalid)
	}

	var destSpaceID pgtype.UUID
	if err := destSpaceID.Scan(req.DestinationSpaceID); err != nil {
		return GeneratePathwayResponse{}, fmt.Errorf("%w: invalid destination_space_id", errpkg.ErrInvalid)
	}

	if issuingSpaceID == destSpaceID {
		return GeneratePathwayResponse{}, fmt.Errorf("%w: issuing and destination space must differ", errpkg.ErrInvalid)
	}

	// Fetch profession and space names to build a rich prompt.
	prof, err := s.store.GetProfessionByID(ctx, req.ProfessionID)
	if err != nil {
		return GeneratePathwayResponse{}, fmt.Errorf("credentialchecker: generate draft: get profession: %w", err)
	}

	issuingName, destName, err := s.store.GetSpaceNames(ctx, issuingSpaceID, destSpaceID)
	if err != nil {
		return GeneratePathwayResponse{}, fmt.Errorf("credentialchecker: generate draft: get space names: %w", err)
	}

	// Build the prompt for the Content Agent (§20).
	systemPrompt := `You are a Content Agent for a professional credential recognition checker.
Generate a concise, factual pathway description for recognizing a professional credential
in the destination country. Include the regulatory body name, recognition pathway type,
timeline estimate, cost estimate, a step-by-step description, and an ordered steps array.
Respond with ONLY a JSON object (no markdown fences) in this format:
{"regulatory_body": "...", "pathway_type": "...", "pathway_description": "...", "pathway_steps": [{"step": 1, "title": "...", "detail": "...", "duration": "..."}], "timeline_estimate": "...", "cost_estimate_usd": "..."}`

	userPrompt := fmt.Sprintf(
		"Profession: %s\nIssuing country: %s\nDestination country: %s\n\nGenerate the credential recognition pathway.",
		prof.Name, issuingName, destName,
	)

	// Ground the pathway in fetched research before hashing — regulatory
	// bodies, recognition procedures, and fees are exactly the facts that
	// drift. Degradation is graceful: research failure logs and continues
	// with the unresearched prompt rather than failing generation.
	if s.topicResearcher != nil {
		queries := []string{
			fmt.Sprintf("%s credential recognition %s %s regulatory body", prof.Name, destName, issuingName),
			fmt.Sprintf("%s license recognition %s requirements fees process official", prof.Name, destName),
		}

		researchText, _, researchErr := s.topicResearcher.ResearchQueries(ctx, queries, "GROUNDED RESEARCH (use the fetched source passages below for the correct regulatory body, current process, fees, and timeline; prefer these facts over general knowledge and include source URLs in step details where they support a claim):\n\n")
		if researchErr != nil {
			slog.Warn("credentialchecker: research failed, continuing with unresearched prompt", "error", researchErr)
		} else if researchText != "" {
			userPrompt = userPrompt + "\n\n" + researchText
		}
	}

	// Compute ai_prompt_hash = SHA256(prompt) for audit reproducibility (ADR-088).
	promptForHash := systemPrompt + "\n" + userPrompt
	promptHash := computePromptHash(promptForHash)

	// Let the gateway report ErrNoProviders itself — the tool:generate_draft
	// adapter maps it to asynq.SkipRetry (permanent gap, not transient).
	if s.aiDispatcher == nil {
		return GeneratePathwayResponse{}, errors.New("credentialchecker: AI dispatcher not configured")
	}

	resp, err := s.aiDispatcher.Dispatch(ctx, "content_generation", AIRequest{
		SystemPrompt: systemPrompt,
		UserPrompt:   userPrompt,
	})
	if err != nil {
		return GeneratePathwayResponse{}, fmt.Errorf("credentialchecker: generate draft: AI dispatch: %w", err)
	}

	if strings.TrimSpace(resp.Text) == "" {
		return GeneratePathwayResponse{}, errors.New("credentialchecker: generate draft: empty AI response")
	}

	parsed, ok := parseAIPathwayResponse(resp.Text)
	if !ok || parsed.PathwayDescription == "" {
		return GeneratePathwayResponse{}, errors.New("credentialchecker: generate draft: unparseable AI output")
	}

	regulatoryBody := parsed.RegulatoryBody
	if regulatoryBody == "" {
		regulatoryBody = "Unknown — pending review"
	}

	pathwayType := PathwayDirect
	if t := strings.ToLower(strings.TrimSpace(parsed.PathwayType)); validPathwayTypes[t] {
		pathwayType = t
	}

	var aiModel *string
	if resp.Model != "" {
		aiModel = &resp.Model
	}

	input := CreatePathwayInput{
		ProfessionID:       req.ProfessionID,
		IssuingSpaceID:     issuingSpaceID,
		DestinationSpaceID: destSpaceID,
		RegulatoryBody:     regulatoryBody,
		PathwayType:        pathwayType,
		PathwayDescription: parsed.PathwayDescription,
		Status:             StatusAIDraft,
		IsActive:           false,
		AIGenerated:        true,
		AIModel:            aiModel,
		AIPromptHash:       &promptHash,
	}
	if len(parsed.PathwaySteps) > 0 && isJSONArray(parsed.PathwaySteps) {
		input.PathwaySteps = parsed.PathwaySteps
	}
	if parsed.TimelineEstimate != "" {
		input.TimelineEstimate = &parsed.TimelineEstimate
	}
	if parsed.CostEstimateUSD != "" {
		input.CostEstimateUSD = &parsed.CostEstimateUSD
	}

	id, err := s.store.CreatePathway(ctx, input)
	if err != nil {
		// A pathway already exists for this (profession, issuing, dest) —
		// treat regeneration as idempotent rather than a hard failure so
		// retried tool:generate_draft tasks succeed.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			slog.Info("credentialchecker: draft skipped — pathway already exists",
				"profession_id", req.ProfessionID, "issuing_space_id", issuingSpaceID.String(),
				"destination_space_id", destSpaceID.String())

			return GeneratePathwayResponse{
				Status:             "skipped",
				Message:            "A pathway already exists for this combination — no duplicate draft created.",
				ProfessionID:       req.ProfessionID,
				IssuingSpaceID:     req.IssuingSpaceID,
				DestinationSpaceID: req.DestinationSpaceID,
			}, nil
		}

		return GeneratePathwayResponse{}, fmt.Errorf("credentialchecker: generate draft: %w", err)
	}

	slog.Info("credentialchecker: content agent draft created", "pathway_id", id.ID.String(), "profession_id", req.ProfessionID)

	return GeneratePathwayResponse{
		Status:             "accepted",
		Message:            "Content Agent draft created in 'ai_draft' status. Review and approve to publish.",
		PathwayID:          id.ID.String(),
		ProfessionID:       req.ProfessionID,
		IssuingSpaceID:     req.IssuingSpaceID,
		DestinationSpaceID: req.DestinationSpaceID,
	}, nil
}

// EnqueueGenerate validates the admin generate request and queues a
// tool:generate_draft Asynq task — the worker calls back into
// GeneratePathwayDraftFromParams. Same contract as ecaguide.EnqueueGenerate.
func (s *Service) EnqueueGenerate(ctx context.Context, params map[string]string) error {
	if s.enqueuer == nil {
		return errors.New("credentialchecker: task enqueuer not configured")
	}

	if params["profession_id"] == "" || params["issuing_space_id"] == "" || params["destination_space_id"] == "" {
		return fmt.Errorf("%w: profession_id, issuing_space_id and destination_space_id are required", errpkg.ErrInvalid)
	}

	payload := map[string]string{"entity_type": "credential_pathway"}
	for k, v := range params {
		payload[k] = v
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	return s.enqueuer.Enqueue("tool:generate_draft", raw)
}

// GeneratePathwayDraftFromParams is the tool:generate_draft worker branch —
// params carry profession_id / issuing_space_id / destination_space_id as
// strings, mirroring the admin request body.
func (s *Service) GeneratePathwayDraftFromParams(ctx context.Context, params map[string]string) error {
	var professionID pgtype.UUID
	if err := professionID.Scan(params["profession_id"]); err != nil {
		return fmt.Errorf("credentialchecker: invalid profession_id param: %w", err)
	}

	_, err := s.GeneratePathwayDraft(ctx, GeneratePathwayRequest{
		ProfessionID:       professionID,
		IssuingSpaceID:     params["issuing_space_id"],
		DestinationSpaceID: params["destination_space_id"],
	})

	return err
}

// computePromptHash returns the hex-encoded SHA-256 of the prompt string
// for audit reproducibility (ADR-088).
func computePromptHash(prompt string) string {
	sum := sha256.Sum256([]byte(prompt))
	return hex.EncodeToString(sum[:])
}

// aiPathwayResponse is the JSON shape the Content Agent is asked to return.
type aiPathwayResponse struct {
	RegulatoryBody     string          `json:"regulatory_body"`
	PathwayType        string          `json:"pathway_type"`
	PathwayDescription string          `json:"pathway_description"`
	PathwaySteps       json.RawMessage `json:"pathway_steps"`
	TimelineEstimate   string          `json:"timeline_estimate"`
	CostEstimateUSD    string          `json:"cost_estimate_usd"`
}

// parseAIPathwayResponse attempts to parse the AI response as JSON.
// Returns false if the response is not valid JSON (caller falls back
// to using the raw text as the pathway description).
func parseAIPathwayResponse(text string) (aiPathwayResponse, bool) {
	text = cleanJSONResponse(text)

	var r aiPathwayResponse

	if err := json.Unmarshal([]byte(text), &r); err != nil {
		return aiPathwayResponse{}, false
	}

	return r, true
}

// isJSONArray reports whether raw is a JSON array — pathway_steps drives
// the public step-by-step renderer, so non-array values are rejected.
func isJSONArray(raw json.RawMessage) bool {
	var arr []json.RawMessage
	return json.Unmarshal(raw, &arr) == nil
}

// cleanJSONResponse strips markdown code fences from an AI response
// so it can be parsed as JSON.
func cleanJSONResponse(text string) string {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "```json") {
		text = strings.TrimPrefix(text, "```json")
	} else if strings.HasPrefix(text, "```") {
		text = strings.TrimPrefix(text, "```")
	}

	if strings.HasSuffix(text, "```") {
		text = text[:len(text)-3]
	}

	return strings.TrimSpace(text)
}

// AdminListPathways returns all pathways (any status) for the admin
// management view. Admin-only (credential_checker.manage permission
// checked at route level).
func (s *Service) AdminListPathways(ctx context.Context, destSpaceID, issuingSpaceID, professionID pgtype.UUID, status, sort, q string, page, limit int32) ([]PathwayDTO, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := (page - 1) * limit

	rows, total, err := s.store.ListPathways(ctx, ListPathwaysFilter{
		DestinationSpaceID: destSpaceID,
		ProfessionID:       professionID,
		IssuingSpaceID:     issuingSpaceID,
		Status:             status,
		Sort:               sort,
		Q:                  q,
		IncludeInactive:    true,
		AllStatuses:        true,
		Limit:              limit,
		Offset:             offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("credentialchecker: admin list pathways: %w", err)
	}

	dtos := make([]PathwayDTO, 0, len(rows))
	for _, r := range rows {
		dtos = append(dtos, pathwayRowToDTO(r))
	}

	return dtos, total, nil
}

// ---------------------------------------------------------------------------
// DTO conversion helpers
// ---------------------------------------------------------------------------

// professionRowToDTO converts a ProfessionRow to a ProfessionDTO.
func professionRowToDTO(r ProfessionRow) ProfessionDTO {
	dto := ProfessionDTO{
		ID:   r.ID.String(),
		Slug: r.Slug,
		Name: r.Name,
	}
	if r.Category != nil {
		dto.Category = *r.Category
	}

	return dto
}

// pathwayRowToDTO converts a PathwayRow to a PathwayDTO.
func pathwayRowToDTO(r PathwayRow) PathwayDTO {
	dto := PathwayDTO{
		ID:                 r.ID.String(),
		ProfessionID:       r.ProfessionID,
		ProfessionSlug:     r.ProfessionSlug,
		ProfessionName:     r.ProfessionName,
		IssuingSpaceID:     r.IssuingSpaceID.String(),
		DestinationSpaceID: r.DestinationSpaceID.String(),
		RegulatoryBody:     r.RegulatoryBody,
		PathwayType:        r.PathwayType,
		PathwayDescription: r.PathwayDescription,
		PathwaySteps:       r.PathwaySteps,
		Status:             r.Status,
		IsActive:           r.IsActive,
		AIGenerated:        r.AIGenerated,
		IsJapabotIndexed:   r.IsJapabotIndexed,
		CreatedAt:          formatTs(r.CreatedAt),
		UpdatedAt:          formatTs(r.UpdatedAt),
		HITLReviewedAt:     formatTs(r.HITLReviewedAt),
	}
	if r.ProfessionCategory != nil {
		dto.ProfessionCategory = *r.ProfessionCategory
	}

	if r.IssuingSpaceName != nil {
		dto.IssuingSpaceName = *r.IssuingSpaceName
	}

	if r.IssuingSpaceCode != nil {
		dto.IssuingSpaceCode = *r.IssuingSpaceCode
	}

	if r.DestinationSpaceName != nil {
		dto.DestinationSpaceName = *r.DestinationSpaceName
	}

	if r.DestinationSpaceCode != nil {
		dto.DestinationSpaceCode = *r.DestinationSpaceCode
	}

	if r.RegulatoryBodyURL != nil {
		dto.RegulatoryBodyURL = *r.RegulatoryBodyURL
	}

	if r.TimelineEstimate != nil {
		dto.TimelineEstimate = *r.TimelineEstimate
	}

	if r.CostEstimateUSD != nil {
		dto.CostEstimateUSD = *r.CostEstimateUSD
	}

	if r.OfficialApplicationURL != nil {
		dto.OfficialApplicationURL = *r.OfficialApplicationURL
	}

	if r.SourceURLLastChecked.Valid {
		dto.SourceURLLastChecked = r.SourceURLLastChecked.Time.Format("2006-01-02")
	}

	if r.AIModel != nil {
		dto.AIModel = *r.AIModel
	}

	if r.AIPromptHash != nil {
		dto.AIPromptHash = *r.AIPromptHash
	}

	if r.HITLReviewedBy.Valid {
		dto.HITLReviewedBy = r.HITLReviewedBy.String()
	}

	if r.HITLReviewedByName != nil {
		dto.HITLReviewedByName = *r.HITLReviewedByName
	}

	if r.HITLReviewNotes != nil {
		dto.HITLReviewNotes = *r.HITLReviewNotes
	}

	return dto
}

// noteRowToDTO converts a CommunityNoteRow to a CommunityNoteDTO.
func noteRowToDTO(r CommunityNoteRow) CommunityNoteDTO {
	dto := CommunityNoteDTO{
		ID:        r.ID.String(),
		PathwayID: r.PathwayID.String(),
		UserID:    r.UserID.String(),
		Note:      r.Note,
		Upvotes:   r.Upvotes,
		Status:    r.Status,
		CreatedAt: formatTs(r.CreatedAt),
	}
	if r.UserName != nil {
		dto.UserName = *r.UserName
	}

	if r.UserVerified != nil {
		dto.UserVerified = *r.UserVerified
	}

	if r.UserVerificationType != nil {
		dto.UserVerificationType = *r.UserVerificationType
	}

	if r.ProfessionName != nil {
		dto.ProfessionName = *r.ProfessionName
	}

	if r.DestinationSpaceName != nil {
		dto.DestinationSpaceName = *r.DestinationSpaceName
	}

	return dto
}

// formatTs renders a pgtype.Timestamptz as RFC 3339 UTC, or "" if NULL.
func formatTs(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}

	return t.Time.UTC().Format(time.RFC3339)
}

// parseProfessionID parses a profession_id query parameter string into
// a pgtype.UUID. Returns an invalid pgtype.UUID (no filter) if the
// string is empty or invalid.
func parseProfessionID(v string) pgtype.UUID {
	if v == "" {
		return pgtype.UUID{}
	}

	var id pgtype.UUID
	if err := id.Scan(v); err != nil {
		return pgtype.UUID{}
	}

	return id
}
