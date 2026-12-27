// Package visaroutes — service.go orchestrates public listing,
// comparison, detail, and admin CRUD with HITL approval for visa routes
// (§90). Feature-flagged via visa_routes.enabled system_setting.
// // Ref: japaconnect-engineering/sections/90-visa-route-comparison.md
// //	japaconnect-engineering/adr/ADR-098-visa-route-comparison.md
package visaroutes

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/promoter"
	"github.com/jedafe/japa/internal/slugredirect"
	"github.com/jedafe/japa/internal/timeparse"
	"github.com/jedafe/japa/internal/visaroutes/govurl"
)

// RouteDTO is the API response shape for a single visa route.
type RouteDTO struct {
	ID string `json:"id"`

	DestinationSpaceID   string `json:"destination_space_id"`
	DestinationSpaceName string `json:"destination_space_name,omitempty"`
	DestinationSpaceCode string `json:"destination_space_code,omitempty"`
	VisaCategory         string `json:"visa_category"`
	Name                 string `json:"name"`
	Slug                 string `json:"slug"`
	EligibilitySummary   string `json:"eligibility_summary,omitempty"`
	Requirements         any    `json:"requirements,omitempty"`
	TypicalFeeUSD        any    `json:"typical_fee_usd,omitempty"`
	PathToPR             string `json:"path_to_pr,omitempty"`
	RenewalTerms         string `json:"renewal_terms,omitempty"`
	Restrictions         string `json:"restrictions,omitempty"`
	GovSourceURL         string `json:"gov_source_url"`
	SourceURLLastChecked string `json:"source_url_last_checked,omitempty"`
	Status               string `json:"status"`
	IsActive             bool   `json:"is_active"`
	AIGenerated          bool   `json:"ai_generated"`
	AIModel              string `json:"ai_model,omitempty"`
	AIPromptHash         string `json:"ai_prompt_hash,omitempty"`
	HITLReviewedBy       string `json:"hitl_reviewed_by,omitempty"`
	HITLReviewedAt       string `json:"hitl_reviewed_at,omitempty"`
	HITLReviewNotes      string `json:"hitl_review_notes,omitempty"`
	IsJapabotIndexed     bool   `json:"is_japabot_indexed"`
	// GuideID is the stored §70 checklist link (a contents.id) — admin
	// surface only. The stored link may point at a guide that is still
	// a draft; PublicView strips it so anonymous callers only ever see
	// ChecklistGuideID, which resolves.
	GuideID    string `json:"guide_id,omitempty"`
	GuideTitle string `json:"guide_title,omitempty"`
	// GuideStatus is the linked guide's lifecycle — 'deleted' folds in
	// deleted_at. Admin-only (stripped by PublicView): operators use it
	// to tell a permanently-dead link (archived/deleted) from one that
	// activates on publish (draft/in_review/scheduled).
	GuideStatus string `json:"guide_status,omitempty"`
	// ChecklistGuideID is the effective public link — non-empty only
	// when the stored guide_id resolves to a published visa guide (the
	// §70 /checklist/{id} contract). The CTA built from it never 404s.
	ChecklistGuideID string `json:"checklist_guide_id,omitempty"`
	// TypicalProcessingDays / ProcessingSampleCount come from the latest
	// visa_processing_stats bucket for (destination, visa_category) —
	// the §83 "typical processing time" column (§90 Integration).
	TypicalProcessingDays float64 `json:"typical_processing_days,omitempty"`
	ProcessingSampleCount int32   `json:"processing_sample_count,omitempty"`
	ProcessingPeriod      string  `json:"processing_period,omitempty"`
	// HITLReviewerUsername resolves hitl_reviewed_by to a handle for
	// admin views (populated on all reads; PublicView strips it and the
	// other review fields before any anonymous-caller response).
	HITLReviewerUsername string `json:"hitl_reviewed_by_username,omitempty"`
	CreatedAt            string `json:"created_at"`
	UpdatedAt            string `json:"updated_at"`
}

// PublicView returns a copy of the DTO with internal review metadata
// stripped. The same DTO serves admin and public surfaces; anonymous
// callers must not see which reviewer approved a route, the review
// notes, or the AI prompt hash. Status/is_active stay — public callers
// only ever see 'published'+true anyway, and the fields are part of the
// documented record shape.
func (d RouteDTO) PublicView() RouteDTO {
	d.HITLReviewedBy = ""
	d.HITLReviewedAt = ""
	d.HITLReviewNotes = ""
	d.HITLReviewerUsername = ""
	d.AIPromptHash = ""
	// The raw guide link is admin metadata — a stored link may point at
	// a still-draft guide the §70 endpoint can't resolve, and the
	// public CTA must only ever expose the effective link.
	d.GuideID = ""
	d.GuideTitle = ""
	d.GuideStatus = ""

	return d
}

// CreateRouteInput is the request body for POST /admin/visa-routes.
type CreateRouteInput struct {
	DestinationSpaceID   string `json:"destination_space_id"`
	VisaCategory         string `json:"visa_category"`
	Name                 string `json:"name"`
	Slug                 string `json:"slug"`
	EligibilitySummary   string `json:"eligibility_summary"`
	Requirements         any    `json:"requirements"`
	TypicalFeeUSD        any    `json:"typical_fee_usd"`
	PathToPR             string `json:"path_to_pr"`
	RenewalTerms         string `json:"renewal_terms"`
	Restrictions         string `json:"restrictions"`
	GovSourceURL         string `json:"gov_source_url"`
	SourceURLLastChecked string `json:"source_url_last_checked"`
	Status               string `json:"status"`
	IsActive             *bool  `json:"is_active"`
	AIGenerated          *bool  `json:"ai_generated"`
	AIModel              string `json:"ai_model"`
	AIPromptHash         string `json:"ai_prompt_hash"`
	GuideID              string `json:"guide_id"`
}

// UpdateRouteInput is the request body for PATCH /admin/visa-routes/:id.
// All fields optional; only provided fields are updated.
type UpdateRouteInput struct {
	DestinationSpaceID   *string `json:"destination_space_id"`
	VisaCategory         *string `json:"visa_category"`
	Name                 *string `json:"name"`
	Slug                 *string `json:"slug"`
	EligibilitySummary   *string `json:"eligibility_summary"`
	Requirements         any     `json:"requirements"`
	TypicalFeeUSD        any     `json:"typical_fee_usd"`
	PathToPR             *string `json:"path_to_pr"`
	RenewalTerms         *string `json:"renewal_terms"`
	Restrictions         *string `json:"restrictions"`
	GovSourceURL         *string `json:"gov_source_url"`
	SourceURLLastChecked *string `json:"source_url_last_checked"`
	Status               *string `json:"status"`
	IsActive             *bool   `json:"is_active"`
	AIGenerated          *bool   `json:"ai_generated"`
	AIModel              *string `json:"ai_model"`
	AIPromptHash         *string `json:"ai_prompt_hash"`
	GuideID              *string `json:"guide_id"`
}

// ApproveInput is the request body for PATCH /admin/visa-routes/:id/approve.
type ApproveInput struct {
	Notes *string `json:"notes"`
}

// GenerateDraftResponse is the response from Content Agent draft generation.
type GenerateDraftResponse struct {
	Status             string `json:"status"`
	Message            string `json:"message"`
	RouteID            string `json:"route_id"`
	DestinationSpaceID string `json:"destination_space_id"`
	VisaCategory       string `json:"visa_category"`
}

// GenerateRouteRequest is the request body for POST
// /admin/visa-routes/generate (Content Agent draft placeholder, §90,
// ADR-088).
type GenerateRouteRequest struct {
	DestinationSpaceID string `json:"destination_space_id"`
	VisaCategory       string `json:"visa_category"`
	Prompt             string `json:"prompt"`
}

// AIDispatcher is the subset of the AI Gateway the visa routes service
// needs to generate draft routes (content_generation category).
type AIDispatcher interface {
	Dispatch(ctx context.Context, category string, req ai.Request) (ai.Response, error)
}

// Service holds the business logic for visa routes.
type Service struct {
	store      *Store
	settings   *config.Settings
	dispatcher AIDispatcher
	checker    FeatureChecker
	// topicResearcher is the shared search-then-fetch research pipeline
	// (spec 2026-12-23 §5). Visa route generation is high-stakes factual
	// content — fees, eligibility, PR pathways — and must not write from
	// training memory when research is available; nil retains the legacy
	// memory-only behavior for tests and offline environments.
	topicResearcher *promoter.TopicResearcher
}

// NewService creates a visa routes service.
func NewService(store *Store, settings *config.Settings) *Service {
	return &Service{store: store, settings: settings}
}

// SetDispatcher injects the AI Gateway dispatcher for draft generation.
func (s *Service) SetDispatcher(d AIDispatcher) { s.dispatcher = d }

// SetTopicResearcher injects the shared search-then-fetch research pipeline.
func (s *Service) SetTopicResearcher(r *promoter.TopicResearcher) { s.topicResearcher = r }

// FeatureChecker resolves feature flag state from the feature_flags table —
// the single source of truth for reachability (Ref: internal/features/features.go).
// system_settings is consulted only as a fallback when no checker is injected.
type FeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// SetFeatureChecker injects the feature flag checker so Enabled reads the
// feature_flags table instead of drifting against system_settings.
func (s *Service) SetFeatureChecker(c FeatureChecker) { s.checker = c }

// Enabled reads the visa_routes.enabled flag (§90). Prefers the injected
// FeatureChecker; falls back to system_settings for backward compatibility.
func (s *Service) Enabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "visa_routes.enabled")
	}

	if s.settings == nil {
		return false
	}

	return s.settings.GetBoolOr(ctx, "visa_routes.enabled", false)
}

// maxGeneratePromptLen bounds the admin's free-text Generate prompt —
// the AI Gateway call is per-request and an unbounded prompt bloats
// spend (same defensive cap as personas' voice_prompt).
const maxGeneratePromptLen = 5000

// ListQueryParams carries the public ?dest=/?profession=/?education=/
// ?experience_years=/?age=/?origin= filters plus pagination.
type ListQueryParams struct {
	DestSpaceID     pgtype.UUID
	Profession      string
	Education       string
	ExperienceYears int32
	Age             int32
	Origin          string // raw ?origin= value — resolved to geo_code/name
	Page            int32
	Limit           int32
}

// ListFiltered returns a paginated, profile-filtered list of
// published+active visa routes (§90 — "given a destination and user
// profile attributes, presents all eligible visa routes").
func (s *Service) ListFiltered(ctx context.Context, p ListQueryParams) ([]RouteDTO, int64, error) {
	limit := p.Limit
	if limit <= 0 {
		limit = 20
	}

	page := p.Page
	if page <= 0 {
		page = 1
	}

	offset := (page - 1) * limit

	var originTerms []string

	if p.Origin != "" {
		terms, err := s.store.OriginTerms(ctx, p.Origin)
		if err != nil {
			return nil, 0, fmt.Errorf("visaroutes: list: %w", err)
		}

		originTerms = terms
	}

	rows, total, err := s.store.List(ctx, ListFilter{
		DestinationSpaceID: p.DestSpaceID,
		Profession:         p.Profession,
		Education:          p.Education,
		ExperienceYears:    p.ExperienceYears,
		Age:                p.Age,
		OriginTerms:        originTerms,
		Limit:              limit,
		Offset:             offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("visaroutes: list: %w", err)
	}

	dtos := make([]RouteDTO, 0, len(rows))
	for _, r := range rows {
		dtos = append(dtos, rowToDTO(r).PublicView())
	}

	s.mergeRouteFieldValues(ctx, dtos)

	return dtos, total, nil
}

// CompareResult is the multi-status payload for the compare endpoint:
// the routes that resolved plus the requested IDs that did not.
type CompareResult struct {
	Routes     []RouteDTO
	MissingIDs []string
}

// CompareWithMissing returns up to 4 visa routes by ID for side-by-side
// comparison, preserving request order. IDs that do not resolve (unknown,
// unpublished, or inactive) are reported in MissingIDs so callers can
// render a 207 multi-status instead of silently dropping them.
func (s *Service) CompareWithMissing(ctx context.Context, ids []pgtype.UUID) (CompareResult, error) {
	if len(ids) == 0 {
		return CompareResult{Routes: []RouteDTO{}}, nil
	}

	if len(ids) > 4 {
		ids = ids[:4]
	}

	rows, err := s.store.GetByIDs(ctx, ids)
	if err != nil {
		return CompareResult{}, fmt.Errorf("visaroutes: compare: %w", err)
	}

	byID := make(map[string]RouteRow, len(rows))
	for _, r := range rows {
		byID[r.ID.String()] = r
	}

	dtos := make([]RouteDTO, 0, len(rows))

	var missing []string

	seen := make(map[string]bool, len(rows))

	for _, id := range ids {
		if r, ok := byID[id.String()]; ok {
			// A repeated id in ?ids=a,a returns the route once — a
			// self-comparison cell is never meaningful.
			if seen[r.ID.String()] {
				continue
			}

			seen[r.ID.String()] = true
			dtos = append(dtos, rowToDTO(r).PublicView())
		} else {
			missing = append(missing, id.String())
		}
	}

	s.mergeRouteFieldValues(ctx, dtos)

	return CompareResult{Routes: dtos, MissingIDs: missing}, nil
}

// Compare returns up to 4 visa routes by ID (request order preserved).
// It satisfies the public-api VisaRouteReader interface; the HTTP compare
// handler uses CompareWithMissing for the 207 multi-status payload.
func (s *Service) Compare(ctx context.Context, ids []pgtype.UUID) ([]RouteDTO, error) {
	res, err := s.CompareWithMissing(ctx, ids)
	if err != nil {
		return nil, err
	}

	return res.Routes, nil
}

// GetByID returns a single published+active visa route for public view.
func (s *Service) GetByID(ctx context.Context, id pgtype.UUID) (RouteDTO, error) {
	row, err := s.store.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RouteDTO{}, pgx.ErrNoRows
		}

		return RouteDTO{}, fmt.Errorf("visaroutes: get by id: %w", err)
	}

	if row.Status != StatusPublished || !row.IsActive {
		return RouteDTO{}, pgx.ErrNoRows
	}

	return s.mergeRouteFieldValue(ctx, rowToDTO(row).PublicView()), nil
}

// GetBySlug returns a single published, active visa route by its slug.
// destSpaceID optionally scopes the lookup (slugs are only unique per
// destination); pass an invalid UUID for unscoped deterministic lookup.
func (s *Service) GetBySlug(ctx context.Context, slug string, destSpaceID pgtype.UUID) (RouteDTO, error) {
	row, err := s.store.GetBySlug(ctx, slug, destSpaceID)
	if err != nil && errors.Is(err, pgx.ErrNoRows) {
		scopeKey := ""
		if destSpaceID.Valid {
			scopeKey = "destination_space=" + destSpaceID.String()
		}
		if renamed, ok := slugredirect.ResolveScoped(ctx, gen.New(s.store.pool.Reader), "visa_route", slug, scopeKey); ok {
			row, err = s.store.GetBySlug(ctx, renamed, destSpaceID)
		}
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RouteDTO{}, pgx.ErrNoRows
		}

		return RouteDTO{}, fmt.Errorf("visaroutes: get by slug: %w", err)
	}

	if row.Status != StatusPublished || !row.IsActive {
		return RouteDTO{}, pgx.ErrNoRows
	}

	return s.mergeRouteFieldValue(ctx, rowToDTO(row).PublicView()), nil
}

// ResolveSpaceID resolves a ?dest=/?origin= value (space UUID, country
// geo_code, or space slug) to a space ID. ErrNoRows when unmatched.
func (s *Service) ResolveSpaceID(ctx context.Context, raw string) (pgtype.UUID, error) {
	return s.store.ResolveSpaceID(ctx, raw)
}

// AdminList returns all visa routes (any status) for the admin view.
func (s *Service) AdminList(ctx context.Context, destSpaceID pgtype.UUID, status, visaCategory, q, sort, order string, isActive *bool, page, limit int32) ([]RouteDTO, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := (page - 1) * limit

	rows, total, err := s.store.AdminList(ctx, AdminListFilter{
		DestinationSpaceID: destSpaceID,
		Status:             status,
		IsActive:           isActive,
		VisaCategory:       visaCategory,
		Q:                  q,
		Sort:               sort,
		Order:              order,
		Limit:              limit,
		Offset:             offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("visaroutes: admin list: %w", err)
	}

	// No cfv merge on the admin list: admins must see the stored
	// requirements_json so an edit round-trip can't bake community values
	// into the typed bag (§80). The JCE resolver merges cfv itself.
	dtos := make([]RouteDTO, 0, len(rows))
	for _, r := range rows {
		dtos = append(dtos, rowToDTO(r))
	}

	return dtos, total, nil
}

// ErrInvalidGovSourceURL is returned when gov_source_url is not an
// absolute http(s) URL with a public host.
var ErrInvalidGovSourceURL = errors.New("gov_source_url must be an absolute http(s) URL")

// ErrInvalidInput is returned when a caller-supplied field fails
// validation (unparseable date, unmarshalable requirements) — the handler
// maps it to a 400 instead of the generic 500.
var ErrInvalidInput = errors.New("invalid input")

// ErrInvalidGuide is returned when guide_id does not reference a live
// (non-deleted) visa guide content row — the §70 write contract.
var ErrInvalidGuide = errors.New("guide_id must reference a visa guide")

// sanitizeVisaGovURL validates a government source URL. Only absolute
// http(s) URLs with a host are accepted — javascript:, data:,
// protocol-relative, and bare strings are rejected so the stored value is
// safe to render as an outbound link. Hosts written as literal IPs must
// be public (private/loopback/link-local ranges are rejected) so a stored
// URL can't aim the weekly check_links fetch at internal infrastructure;
// hostname-resolution checks happen at fetch time in the worker's
// SSRF-safe client (dial-time private-IP block).
func sanitizeVisaGovURL(raw string) (string, bool) {
	return govurl.Sanitize(raw)
}

// SanitizeGovSourceURL exposes the shared govurl validation for the
// non-admin write paths (wiki entity create) so every gov_source_url
// stored in the table meets the same validation the admin API enforces.
func SanitizeGovSourceURL(raw string) (string, bool) {
	return govurl.Sanitize(raw)
}

// resolveGuideID validates an admin-supplied guide_id against the §70
// contract: it must reference a non-deleted contents row with
// content_type='guide' and guide_category='visa'. Any status qualifies —
// the read-side checklist_guide_id gate keeps the CTA hidden until the
// guide publishes. Returns the invalid UUID for empty input (→ NULL).
func (s *Service) resolveGuideID(ctx context.Context, raw string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if strings.TrimSpace(raw) == "" {
		return id, nil
	}

	if err := id.Scan(raw); err != nil {
		return id, ErrInvalidGuide
	}

	ok, err := s.store.VisaGuideExists(ctx, id)
	if err != nil {
		return id, err
	}

	if !ok {
		return id, ErrInvalidGuide
	}

	return id, nil
}

// validatePatchStatus enforces the ADR-088 HITL gate on PATCH updates:
// 'published' is reserved for the approve endpoint — it stamps
// hitl_reviewed_by/at, the audit trail a direct PATCH would bypass.
// 'ai_draft' belongs to the generate endpoint — PATCHing it would fake
// AI provenance on a human-edited row. 'rejected' stays PATCH-able:
// the §90 lifecycle has no dedicated reject route.
func validatePatchStatus(status string) error {
	if !IsValidStatus(status) {
		return fmt.Errorf("%w: %q is not a visa route status", ErrInvalidStatus, status)
	}

	if status == StatusPublished {
		return fmt.Errorf("%w: use the approve endpoint to publish", ErrInvalidStatus)
	}

	if status == StatusAIDraft {
		return fmt.Errorf("%w: 'ai_draft' is set by the generate endpoint", ErrInvalidStatus)
	}

	return nil
}

// aiDraftSlug builds a unique, slug-safe slug for a generated draft. The
// prompt hash alone makes a repeat Generate of the same (dest, category,
// prompt) hit the unique index, so a random suffix keeps regeneration
// repeatable. The category is slug-ified: raw values like "intra company
// transfer" would otherwise land spaces in the slug.
func aiDraftSlug(visaCategory, promptHash string) string {
	var randBuf [4]byte
	_, _ = rand.Read(randBuf[:])
	catSlug := strings.Trim(strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, strings.ToLower(visaCategory)), "-")
	return fmt.Sprintf("ai-draft-%s-%s-%s", catSlug, promptHash[:min(6, len(promptHash))], hex.EncodeToString(randBuf[:]))
}

// Create creates a new visa route (admin). New routes default to
// status=draft, is_active=false — they must be HITL-approved before the
// public surface serves them.
func (s *Service) Create(ctx context.Context, input CreateRouteInput) (RouteDTO, error) {
	if input.Name == "" {
		return RouteDTO{}, errors.New("name is required")
	}

	if input.VisaCategory == "" {
		return RouteDTO{}, errors.New("visa_category is required")
	}

	if input.GovSourceURL == "" {
		return RouteDTO{}, errors.New("gov_source_url is required")
	}

	// Store the sanitized (trimmed) value, not the raw input.
	govURL, ok := sanitizeVisaGovURL(input.GovSourceURL)
	if !ok {
		return RouteDTO{}, ErrInvalidGovSourceURL
	}

	// Resolve like ?dest= — UUID, country geo_code, or slug.
	destSpaceID, err := s.store.ResolveSpaceID(ctx, input.DestinationSpaceID)
	if err != nil || !destSpaceID.Valid {
		return RouteDTO{}, fmt.Errorf("%w: %q did not resolve to a destination country", ErrInvalidDestination, input.DestinationSpaceID)
	}

	requirementsJSON, err := marshalRequirements(input.Requirements)
	if err != nil {
		return RouteDTO{}, fmt.Errorf("%w: requirements: %v", ErrInvalidInput, err)
	}

	var typicalFee *float64

	if input.TypicalFeeUSD != nil {
		f, ok := toFloat64(input.TypicalFeeUSD)
		if !ok {
			return RouteDTO{}, fmt.Errorf("%w: typical_fee_usd: not a number", ErrInvalidInput)
		}

		typicalFee = &f
	}

	var eligibilitySummary *string
	if input.EligibilitySummary != "" {
		eligibilitySummary = &input.EligibilitySummary
	}

	var pathToPR *string
	if input.PathToPR != "" {
		pathToPR = &input.PathToPR
	}

	var renewalTerms *string
	if input.RenewalTerms != "" {
		renewalTerms = &input.RenewalTerms
	}

	var restrictions *string
	if input.Restrictions != "" {
		restrictions = &input.Restrictions
	}

	var aiModel *string
	if input.AIModel != "" {
		aiModel = &input.AIModel
	}

	var aiPromptHash *string
	if input.AIPromptHash != "" {
		aiPromptHash = &input.AIPromptHash
	}

	var sourceLastChecked pgtype.Date
	if input.SourceURLLastChecked != "" {
		d, err := timeparse.ParseDate(input.SourceURLLastChecked)
		if err != nil {
			return RouteDTO{}, fmt.Errorf("%w: source_url_last_checked: %v", ErrInvalidInput, err)
		}

		sourceLastChecked = d
	}

	isActive := false
	if input.IsActive != nil {
		isActive = *input.IsActive
	}

	// ADR-088 HITL gate: publishing is the Approve endpoint's job — a
	// create may only seed draft/pending (rejected stays reserved for the
	// review outcome; ai_draft is the generate path's marker).
	status := input.Status
	if status == "" {
		status = StatusDraft
	}

	if status != StatusDraft && status != StatusPending {
		return RouteDTO{}, fmt.Errorf("%w: create accepts only draft|pending — use the approve endpoint to publish", ErrInvalidStatus)
	}

	aiGenerated := false
	if input.AIGenerated != nil {
		aiGenerated = *input.AIGenerated
	}

	// Slug falls back to the name — the (destination_space_id, slug)
	// unique index treats '' as a real value, so an omitted slug would
	// collide on the second create instead of deriving naturally.
	// Provided values are slugified too: raw input like "a/b" or "My
	// Route!" would otherwise store a slug that can't be routed to.
	slug := strings.TrimSpace(input.Slug)
	if slug == "" {
		slug = input.Name
	}

	slug = content.Slugify(slug)

	guideID, err := s.resolveGuideID(ctx, input.GuideID)
	if err != nil {
		return RouteDTO{}, err
	}

	row, err := s.store.Create(ctx, CreateRoute{
		DestinationSpaceID:   destSpaceID,
		VisaCategory:         input.VisaCategory,
		Name:                 input.Name,
		Slug:                 slug,
		EligibilitySummary:   eligibilitySummary,
		RequirementsJSON:     requirementsJSON,
		TypicalFeeUSD:        typicalFee,
		PathToPR:             pathToPR,
		RenewalTerms:         renewalTerms,
		Restrictions:         restrictions,
		GovSourceURL:         govURL,
		SourceURLLastChecked: sourceLastChecked,
		Status:               status,
		IsActive:             isActive,
		AIGenerated:          aiGenerated,
		AIModel:              aiModel,
		AIPromptHash:         aiPromptHash,
		GuideID:              guideID,
	})
	if err != nil {
		return RouteDTO{}, fmt.Errorf("visaroutes: create: %w", err)
	}

	return rowToDTO(row), nil
}

// Update applies a partial update to a visa route (admin).
func (s *Service) Update(ctx context.Context, id pgtype.UUID, input UpdateRouteInput) (RouteDTO, error) {
	update := UpdateRoute{}

	if input.DestinationSpaceID != nil && *input.DestinationSpaceID != "" {
		dest, err := s.store.ResolveSpaceID(ctx, *input.DestinationSpaceID)
		if err != nil || !dest.Valid {
			return RouteDTO{}, fmt.Errorf("%w: %q did not resolve to a destination country", ErrInvalidDestination, *input.DestinationSpaceID)
		}

		update.DestinationSpaceID = &dest
	}

	if input.VisaCategory != nil {
		// NOT NULL column with no CHECK — an explicit "" would wipe the
		// stats-join key rather than clearing an optional field.
		if strings.TrimSpace(*input.VisaCategory) == "" {
			return RouteDTO{}, fmt.Errorf("%w: visa_category must not be empty", ErrInvalidInput)
		}

		update.VisaCategory = input.VisaCategory
	}

	if input.Name != nil {
		if strings.TrimSpace(*input.Name) == "" {
			return RouteDTO{}, fmt.Errorf("%w: name must not be empty", ErrInvalidInput)
		}

		update.Name = input.Name
	}

	if input.Slug != nil {
		// An explicitly blank slug would wipe the detail URL — reject it
		// rather than silently ignoring the field. Non-empty values are
		// slugified so path-breaking characters can't reach the URL.
		trimmed := strings.TrimSpace(*input.Slug)
		if trimmed == "" {
			return RouteDTO{}, fmt.Errorf("%w: slug must not be empty", ErrInvalidInput)
		}

		normalized := content.Slugify(trimmed)
		update.Slug = &normalized
	}

	if input.EligibilitySummary != nil {
		update.EligibilitySummary = input.EligibilitySummary
	}

	if input.Requirements != nil {
		rj, err := marshalRequirements(input.Requirements)
		if err != nil {
			return RouteDTO{}, fmt.Errorf("%w: requirements: %v", ErrInvalidInput, err)
		}

		update.RequirementsJSON = rj
	}

	if input.TypicalFeeUSD != nil {
		f, ok := toFloat64(input.TypicalFeeUSD)
		if !ok {
			return RouteDTO{}, fmt.Errorf("%w: typical_fee_usd: not a number", ErrInvalidInput)
		}

		update.TypicalFeeUSD = &f
	}

	if input.PathToPR != nil {
		update.PathToPR = input.PathToPR
	}

	if input.RenewalTerms != nil {
		update.RenewalTerms = input.RenewalTerms
	}

	if input.Restrictions != nil {
		update.Restrictions = input.Restrictions
	}

	if input.GovSourceURL != nil {
		v, ok := sanitizeVisaGovURL(*input.GovSourceURL)
		if !ok {
			return RouteDTO{}, ErrInvalidGovSourceURL
		}

		update.GovSourceURL = &v
	}

	if input.SourceURLLastChecked != nil && *input.SourceURLLastChecked != "" {
		d, err := timeparse.ParseDate(*input.SourceURLLastChecked)
		if err != nil {
			return RouteDTO{}, fmt.Errorf("%w: source_url_last_checked: %v", ErrInvalidInput, err)
		}

		update.SourceURLLastChecked = &d
	}

	if input.Status != nil {
		// ADR-088 HITL gate: 'published' is reserved for the approve
		// endpoint — it stamps hitl_reviewed_by/at, the audit trail a
		// direct PATCH would bypass. 'ai_draft' belongs to the generate
		// endpoint — PATCHing it would fake AI provenance on a
		// human-edited row. 'rejected' stays PATCH-able: the §90
		// lifecycle has no dedicated reject route.
		if err := validatePatchStatus(*input.Status); err != nil {
			return RouteDTO{}, err
		}

		update.Status = input.Status
	}

	if input.IsActive != nil {
		update.IsActive = input.IsActive
	}

	if input.AIGenerated != nil {
		update.AIGenerated = input.AIGenerated
	}

	if input.AIModel != nil {
		update.AIModel = input.AIModel
	}

	if input.AIPromptHash != nil {
		update.AIPromptHash = input.AIPromptHash
	}

	if input.GuideID != nil {
		// "" clears the link; a UUID is validated against the §70
		// contract so the stored value can never produce a dead CTA.
		guideID, err := s.resolveGuideID(ctx, *input.GuideID)
		if err != nil {
			return RouteDTO{}, err
		}

		update.GuideID = &guideID
	}

	row, err := s.store.Update(ctx, id, update)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RouteDTO{}, pgx.ErrNoRows
		}

		return RouteDTO{}, fmt.Errorf("visaroutes: update: %w", err)
	}
	return rowToDTO(row), nil
}

// Approve marks a visa route as HITL-reviewed and published (admin).
// Blocked until gov_source_url is a valid absolute http(s) URL —
// approving a route with a missing or unsafe source link would publish an
// unverifiable route to the public surface.
// Returns the updated route DTO per the ADR-088 HITL approve pattern.
func (s *Service) Approve(ctx context.Context, id, reviewerID pgtype.UUID, input ApproveInput) (RouteDTO, error) {
	current, err := s.store.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RouteDTO{}, pgx.ErrNoRows
		}

		return RouteDTO{}, fmt.Errorf("visaroutes: approve: read: %w", err)
	}

	if _, ok := sanitizeVisaGovURL(current.GovSourceURL); !ok {
		return RouteDTO{}, ErrInvalidGovSourceURL
	}

	row, err := s.store.Approve(ctx, id, reviewerID, input.Notes)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RouteDTO{}, pgx.ErrNoRows
		}

		return RouteDTO{}, fmt.Errorf("visaroutes: approve: %w", err)
	}

	return rowToDTO(row), nil
}

// Deactivate soft-deletes a visa route by setting is_active = false (admin).
func (s *Service) Deactivate(ctx context.Context, id pgtype.UUID) error {
	if err := s.store.Deactivate(ctx, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("visaroutes: deactivate: %w", err)
	}

	return nil
}

// GenerateDraft creates a visa route draft via the Content Agent (§90,
// ADR-088). The draft is inserted with status='ai_draft',
// ai_generated=true, ai_model='content_agent_v1', and
// ai_prompt_hash=SHA256(prompt). It requires HITL approval before
// publication. Admin-only (visa_routes.manage permission).
// // When an AI dispatcher is wired (SetDispatcher), the method calls the AI
// Gateway via the "content_generation" category. If the dispatcher is nil,
// the draft is still created with placeholder content so a reviewer can
// fill it manually (graceful degradation).
func (s *Service) GenerateDraft(ctx context.Context, input GenerateRouteRequest) (GenerateDraftResponse, error) {
	if input.DestinationSpaceID == "" {
		return GenerateDraftResponse{}, errors.New("destination_space_id is required")
	}

	// Resolve like ?dest= — UUID, country geo_code, or slug.
	destSpaceID, err := s.store.ResolveSpaceID(ctx, input.DestinationSpaceID)
	if err != nil {
		return GenerateDraftResponse{}, fmt.Errorf("%w: %q did not resolve to a destination country", ErrInvalidDestination, input.DestinationSpaceID)
	}

	if !destSpaceID.Valid {
		return GenerateDraftResponse{}, fmt.Errorf("%w: destination_space_id is required", ErrInvalidDestination)
	}

	visaCategory := input.VisaCategory
	if visaCategory == "" {
		visaCategory = "general"
	}

	// Build the prompt sent to the Content Agent. The free-text prompt is
	// bounded — an unbounded prompt bloats AI Gateway spend (same cap as
	// personas' voice_prompt guard).
	prompt := input.Prompt
	if len(prompt) > maxGeneratePromptLen {
		return GenerateDraftResponse{}, fmt.Errorf("%w: prompt exceeds %d characters", ErrInvalidInput, maxGeneratePromptLen)
	}

	if prompt == "" {
		prompt = fmt.Sprintf(
			"Generate a visa route guide for destination_space_id=%s, visa_category=%s. Include eligibility summary, requirements, typical fees, path to permanent residency, renewal terms, restrictions, and government source URL.",
			input.DestinationSpaceID, visaCategory,
		)
	}

	// Ground the generation in fetched research before hashing the prompt —
	// the hash must cover the exact payload the model sees, research
	// included. Degradation is graceful: research failure logs and continues
	// with the unresearched prompt rather than failing generation.
	if s.topicResearcher != nil {
		destName, _ := s.store.GetSpaceName(ctx, destSpaceID)
		if destName == "" {
			destName = input.DestinationSpaceID
		}

		visa := strings.ReplaceAll(visaCategory, "_", " ")
		queries := []string{
			fmt.Sprintf("%s %s visa requirements fees application 2026", destName, visa),
			fmt.Sprintf("%s %s visa pathway to permanent residency official", destName, visa),
		}

		researchText, _, researchErr := s.topicResearcher.ResearchQueries(ctx, queries, "GROUNDED RESEARCH (use the fetched source passages below for current fees, eligibility requirements, and pathway rules; cite the source URLs when you include factual claims):\n\n")
		if researchErr != nil {
			slog.Warn("visaroutes: research failed, continuing with unresearched prompt", "error", researchErr)
		} else if researchText != "" {
			prompt = prompt + "\n\n" + researchText
		}
	}

	// ai_prompt_hash = SHA256(prompt) for audit traceability.
	sum := sha256.Sum256([]byte(prompt))
	promptHash := hex.EncodeToString(sum[:])

	// Call the AI Gateway when a dispatcher is wired. ADR-098: AI output is
	// descriptive-only — it lands in path_to_pr (the "pathway summary"
	// field ADR-098 permits), never in eligibility_summary or
	// requirements_json, which carry rule-matched eligibility data.
	var pathToPR *string

	if s.dispatcher != nil {
		resp, aiErr := s.dispatcher.Dispatch(ctx, "content_generation", ai.Request{
			Category: "content_generation",
			Payload: map[string]any{
				"prompt": prompt,

				"guide_type": "visa_route",
			},
		})
		if aiErr != nil {
			return GenerateDraftResponse{}, fmt.Errorf("visaroutes: AI generation failed: %w", aiErr)
		}

		var generated string
		if text, ok := resp.Raw["text"].(string); ok {
			generated = text
		} else if text, ok := resp.Raw["content"].(string); ok {
			generated = text
		} else if text, ok := resp.Raw["output"].(string); ok {
			generated = text
		}

		if generated != "" {
			pathToPR = &generated
		}

		slog.Info("visaroutes: AI Gateway generated draft", "destination_space_id", input.DestinationSpaceID, "visa_category", visaCategory, "prompt_hash", promptHash)
	}

	aiModel := "content_agent_v1"
	aiGenerated := true
	routeName := fmt.Sprintf("AI Draft: %s (%s)", visaCategory, input.DestinationSpaceID)
	// The slug must be unique per destination — the prompt hash alone
	// makes a repeat Generate of the same (dest, category, prompt) hit the
	// unique index, so a random suffix keeps regeneration repeatable.
	// The category is slug-ified: raw values like "intra company transfer"
	// would otherwise land spaces in the slug.
	slug := aiDraftSlug(visaCategory, promptHash)
	isActive := false

	row, err := s.store.Create(ctx, CreateRoute{
		DestinationSpaceID: destSpaceID,
		VisaCategory:       visaCategory,
		Name:               routeName,
		Slug:               slug,
		PathToPR:           pathToPR,
		Status:             StatusAIDraft,
		IsActive:           isActive,
		AIGenerated:        aiGenerated,
		AIModel:            &aiModel,
		AIPromptHash:       &promptHash,
	})
	if err != nil {
		return GenerateDraftResponse{}, fmt.Errorf("visaroutes: generate draft: %w", err)
	}

	return GenerateDraftResponse{
		Status:             "accepted",
		Message:            "Content Agent draft created in 'ai_draft' status. Review and approve to publish.",
		RouteID:            row.ID.String(),
		DestinationSpaceID: destSpaceID.String(),
		VisaCategory:       visaCategory,
	}, nil
}

// mergeRouteFieldValues overlays each route's community field values onto
// its requirements bag — cfv wins per key — so approved wiki edits reach the
// tool surface on next read (§80 Tool Surface Hydration). Typed columns
// (typical_fee_usd etc.) are never shadowed. One batched cfv read per call.
func (s *Service) mergeRouteFieldValues(ctx context.Context, dtos []RouteDTO) {
	if len(dtos) == 0 {
		return
	}

	ids := make([]pgtype.UUID, 0, len(dtos))

	for _, d := range dtos {
		var id pgtype.UUID
		if err := id.Scan(d.ID); err == nil && id.Valid {
			ids = append(ids, id)
		}
	}

	cfvByID := s.store.ListFieldValuesByRouteIDs(ctx, ids)
	if len(cfvByID) == 0 {
		return
	}

	for i := range dtos {
		var id pgtype.UUID
		if err := id.Scan(dtos[i].ID); err != nil {
			continue
		}

		cfv := cfvByID[id]
		if len(cfv) == 0 {
			continue
		}

		dtos[i].Requirements = requirementsWithCFV(dtos[i].Requirements, cfv)
	}
}

// mergeRouteFieldValue applies the same overlay for a single-route read.
func (s *Service) mergeRouteFieldValue(ctx context.Context, dto RouteDTO) RouteDTO {
	dtos := []RouteDTO{dto}
	s.mergeRouteFieldValues(ctx, dtos)

	return dtos[0]
}

// requirementsWithCFV merges community field values over the requirements
// object — cfv wins per key. A non-map requirements value (e.g. a JSON array
// an admin stored) is preserved under "_raw" so the payload is never dropped.
func requirementsWithCFV(requirements any, cfv map[string]any) any {
	req, _ := requirements.(map[string]any)
	if req == nil {
		req = make(map[string]any, len(cfv)+1)
		if requirements != nil {
			req["_raw"] = requirements
		}
	}

	for k, v := range cfv {
		req[k] = v
	}

	return req
}

// rowToDTO converts a RouteRow to a RouteDTO.
func rowToDTO(r RouteRow) RouteDTO {
	dto := RouteDTO{
		ID:                 r.ID.String(),
		DestinationSpaceID: r.DestinationSpaceID.String(),
		VisaCategory:       r.VisaCategory,
		Name:               r.Name,
		Slug:               r.Slug,
		GovSourceURL:       r.GovSourceURL,
		Status:             r.Status,
		IsActive:           r.IsActive,
		AIGenerated:        r.AIGenerated,
		IsJapabotIndexed:   r.IsJapabotIndexed,
		CreatedAt:          formatTs(r.CreatedAt),
		UpdatedAt:          formatTs(r.UpdatedAt),
		Requirements:       parseRequirements(r.RequirementsJSON),
	}
	if r.DestSpaceName != nil {
		dto.DestinationSpaceName = *r.DestSpaceName
	}

	if r.DestSpaceCode != nil {
		dto.DestinationSpaceCode = *r.DestSpaceCode
	}

	if r.EligibilitySummary != nil {
		dto.EligibilitySummary = *r.EligibilitySummary
	}

	if r.TypicalFeeUSD != nil {
		dto.TypicalFeeUSD = *r.TypicalFeeUSD
	}

	if r.PathToPR != nil {
		dto.PathToPR = *r.PathToPR
	}

	if r.RenewalTerms != nil {
		dto.RenewalTerms = *r.RenewalTerms
	}

	if r.Restrictions != nil {
		dto.Restrictions = *r.Restrictions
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

	dto.HITLReviewedAt = formatTs(r.HITLReviewedAt)
	if r.HITLReviewNotes != nil {
		dto.HITLReviewNotes = *r.HITLReviewNotes
	}

	if r.GuideID.Valid {
		dto.GuideID = r.GuideID.String()
	}

	if r.GuideTitle != nil {
		dto.GuideTitle = *r.GuideTitle
	}

	if r.GuideStatus != nil {
		dto.GuideStatus = *r.GuideStatus
	}

	if r.ChecklistGuideID.Valid {
		dto.ChecklistGuideID = r.ChecklistGuideID.String()
	}

	if f, err := r.ProcessingMedianDays.Float64Value(); err == nil && f.Valid {
		dto.TypicalProcessingDays = f.Float64
	}

	if r.ProcessingSampleCnt.Valid {
		dto.ProcessingSampleCount = r.ProcessingSampleCnt.Int32
	}

	if r.ProcessingPeriod.Valid {
		dto.ProcessingPeriod = r.ProcessingPeriod.Time.Format("2006-01-02")
	}

	if r.HITLReviewerUsername != nil {
		dto.HITLReviewerUsername = *r.HITLReviewerUsername
	}

	return dto
}

// marshalRequirements converts the input (any) into a JSON []byte for
// storage. nil/empty values produce an empty JSON object.
func marshalRequirements(v any) ([]byte, error) {
	if v == nil {
		return []byte("{}"), nil
	}

	// Requirements must be a JSON object — the spec'd shape keys off
	// profession_groups/min_education/age_range/etc, and a stored scalar
	// or array would make the profile-filter -> accesses raise "cannot
	// extract field from a non-object" at query time.
	if _, ok := v.(map[string]any); !ok {
		return nil, fmt.Errorf("requirements must be a JSON object, got %T", v)
	}

	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}

	return b, nil
}

// parseRequirements decodes the JSON []byte into a generic value for the
// DTO. Invalid/empty payloads yield nil.
func parseRequirements(b []byte) any {
	if len(b) == 0 {
		return nil
	}

	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil
	}

	return v
}

// toFloat64 coerces a numeric any (float64, int, json.Number) to float64.
func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		if err != nil {
			return 0, false
		}

		return f, true
	}

	return 0, false
}

// formatTs renders a pgtype.Timestamptz as RFC 3339 UTC, or "" if NULL.
func formatTs(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}

	return t.Time.UTC().Format(time.RFC3339)
}
