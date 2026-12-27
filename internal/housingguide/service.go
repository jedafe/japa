// Package housingguide — service.go orchestrates housing guide listing,
// retrieval, admin CRUD, Content Agent draft generation, and HITL
// approval. Feature-flagged via housing_guide.enabled system_setting
// (§96, ADR-104).
// // Ref: japaconnect-engineering/sections/96-housing-guide.md
// //	japaconnect-engineering/adr/ADR-104-housing-guide.md
package housingguide

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/config"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/intelligence/promoter"
)

// GuideDTO is the API response shape for a single housing guide.
type GuideDTO struct {
	ID                   string          `json:"id"`
	DestinationSpaceID   string          `json:"destination_space_id"`
	CitySpaceID          string          `json:"city_space_id,omitempty"`
	AccommodationType    string          `json:"accommodation_type,omitempty"`
	SearchPlatforms      json.RawMessage `json:"search_platforms,omitempty"`
	LandlordRequirements string          `json:"landlord_requirements,omitempty"`
	RentRanges           json.RawMessage `json:"rent_ranges,omitempty"`
	ScamCategories       []string        `json:"scam_categories,omitempty"`
	Tips                 string          `json:"tips,omitempty"`
	Status               string          `json:"status"`
	IsActive             bool            `json:"is_active"`
	AIGenerated          bool            `json:"ai_generated"`
	AIModel              string          `json:"ai_model,omitempty"`
	AIPromptHash         string          `json:"ai_prompt_hash,omitempty"`
	HITLReviewedBy       string          `json:"hitl_reviewed_by,omitempty"`
	HITLReviewedAt       string          `json:"hitl_reviewed_at,omitempty"`
	HITLReviewNotes      string          `json:"hitl_review_notes,omitempty"`
	LastVerifiedAt       string          `json:"last_verified_at,omitempty"`
	IsJapabotIndexed     bool            `json:"is_japabot_indexed"`
	CreatedAt            string          `json:"created_at"`
	UpdatedAt            string          `json:"updated_at"`
	DestSpaceName        string          `json:"destination_space_name,omitempty"`
	DestSpaceCode        string          `json:"destination_space_code,omitempty"`
	CitySpaceName        string          `json:"city_space_name,omitempty"`
	CitySpaceCode        string          `json:"city_space_code,omitempty"`
	ReviewerName         string          `json:"reviewer_name,omitempty"`
	// Detail payload only (§96 editorial integration) — slug of the
	// published accommodation-category guide that claims this row.
	GuideSlug string `json:"guide_slug,omitempty"`
}

// CreateGuideRequest is the request body for POST /admin/housing-guides.
type CreateGuideRequest struct {
	DestinationSpaceID   string          `json:"destination_space_id"`
	CitySpaceID          string          `json:"city_space_id"`
	AccommodationType    string          `json:"accommodation_type"`
	SearchPlatforms      json.RawMessage `json:"search_platforms"`
	LandlordRequirements string          `json:"landlord_requirements"`
	RentRanges           json.RawMessage `json:"rent_ranges"`
	ScamCategories       []string        `json:"scam_categories"`
	Tips                 string          `json:"tips"`
	Status               string          `json:"status"`
	IsActive             *bool           `json:"is_active"`
	AIModel              string          `json:"ai_model"`
	AIPromptHash         string          `json:"ai_prompt_hash"`
}

// UpdateGuideRequest is the request body for PATCH /admin/housing-guides/:id.
// All fields are optional; only provided fields are applied.
type UpdateGuideRequest struct {
	DestinationSpaceID *string `json:"destination_space_id"`
	// city_space_id uses the same clear semantics as last_verified_at:
	// absent = untouched, "" = demote to a country-level row (NULL),
	// a UUID = retarget the city.
	CitySpaceID          *string         `json:"city_space_id"`
	AccommodationType    *string         `json:"accommodation_type"`
	SearchPlatforms      json.RawMessage `json:"search_platforms"`
	LandlordRequirements *string         `json:"landlord_requirements"`
	RentRanges           json.RawMessage `json:"rent_ranges"`
	ScamCategories       []string        `json:"scam_categories"`
	Tips                 *string         `json:"tips"`
	Status               *string         `json:"status"`
	IsActive             *bool           `json:"is_active"`
	AIModel              *string         `json:"ai_model"`
	AIPromptHash         *string         `json:"ai_prompt_hash"`
	// YYYY-MM-DD; parsed leniently — an unparseable value is a 400, an
	// absent field leaves the existing verification date untouched.
	LastVerifiedAt *string `json:"last_verified_at"`
	// is_japabot_indexed is deliberately absent — it is a GENERATED column
	// (status × is_active), so accepting it here would 500 the UPDATE.
}

// ApproveGuideRequest is the request body for PATCH
// /admin/housing-guides/:id/approve.
type ApproveGuideRequest struct {
	Notes *string `json:"notes"`
}

// GenerateDraftResponse is the response from Content Agent draft generation.
type GenerateDraftResponse struct {
	Status             string `json:"status"`
	Message            string `json:"message"`
	GuideID            string `json:"guide_id"`
	DestinationSpaceID string `json:"destination_space_id"`
}

// GenerateGuideRequest is the request body for POST
// /admin/housing-guides/generate (Content Agent draft placeholder).
type GenerateGuideRequest struct {
	DestinationSpaceID string `json:"destination_space_id"`
	CitySpaceID        string `json:"city_space_id"`
	AccommodationType  string `json:"accommodation_type"`
}

// Enqueuer — Service holds the business logic for the Housing & Accommodation Finder
// Guide.
// Enqueuer is the subset of worker.Enqueuer that housingguide needs for
// fire-and-forget task dispatch (Rule 8).
type Enqueuer interface {
	Enqueue(taskType string, payload []byte, opts ...interface{}) error
}

// AIDispatcher is the subset of the AI Gateway the housing guide service
// needs to generate draft guides (content_generation category). *ai.Dispatcher
// satisfies this.
type AIDispatcher interface {
	Dispatch(ctx context.Context, category string, req ai.Request) (ai.Response, error)
}

// Researcher runs grounded web research for a destination/city and returns
// a formatted research section plus a list of citation URLs. *Service
// implements this interface, but it can be swapped in tests.
type Researcher interface {
	Research(ctx context.Context, destSpaceID, citySpaceID pgtype.UUID, accommodationType string) (string, []string, error)
}

// Service is an exported type.
type Service struct {
	store      *Store
	settings   *config.Settings
	enqueuer   Enqueuer       // nil = no task dispatch
	dispatcher AIDispatcher   // nil = no AI generation
	httpClient *http.Client   // nil = http.DefaultClient
	researcher Researcher     // nil = use s.Research
	checker    FeatureChecker // nil = read system_settings
	// topicResearcher is the shared search-then-fetch research pipeline
	// (spec 2026-12-23 §5); nil retains the legacy snippet path.
	topicResearcher *promoter.TopicResearcher
}

// NewService creates a housing guide service.
func NewService(store *Store, settings *config.Settings) *Service {
	s := &Service{
		store:    store,
		settings: settings,
	}
	s.researcher = s

	return s
}

// SetEnqueuer injects the Asynq task enqueuer for fire-and-forget dispatch
// (Rule 8). Optional — when nil, task dispatch is skipped.
func (s *Service) SetEnqueuer(e Enqueuer) { s.enqueuer = e }

// SetDispatcher injects the AI Gateway dispatcher for draft generation.
func (s *Service) SetDispatcher(d AIDispatcher) { s.dispatcher = d }

// SetTopicResearcher injects the shared search-then-fetch research pipeline.
func (s *Service) SetTopicResearcher(r *promoter.TopicResearcher) { s.topicResearcher = r }

// SetHTTPClient sets the HTTP client used for external web research. When
// nil, http.DefaultClient is used.
func (s *Service) SetHTTPClient(c *http.Client) { s.httpClient = c }

// FeatureChecker resolves feature flag state from the feature_flags table —
// the single source of truth for reachability (Ref: internal/features/features.go).
// system_settings is consulted only as a fallback when no checker is injected.
type FeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// SetFeatureChecker injects the feature flag checker so Enabled reads the
// feature_flags table instead of drifting against system_settings.
func (s *Service) SetFeatureChecker(c FeatureChecker) { s.checker = c }

// Enabled reads the housing_guide.enabled flag (§96). Prefers the injected
// FeatureChecker; falls back to system_settings for backward compatibility.
func (s *Service) Enabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "housing_guide.enabled")
	}

	if s.settings == nil {
		return false
	}

	return s.settings.GetBoolOr(ctx, "housing_guide.enabled", false)
}

// Research runs grounded web research for the given destination, optional
// city, and accommodation type. It returns a formatted "GROUNDED RESEARCH"
// section and a list of unique source URLs to append to the generation
// prompt. Errors are returned so the caller can log and fall back.
func (s *Service) Research(ctx context.Context, destSpaceID, citySpaceID pgtype.UUID, accommodationType string) (string, []string, error) {
	client := s.httpClient
	if client == nil {
		client = http.DefaultClient
	}

	destName, err := s.store.GetSpaceName(ctx, destSpaceID)
	if err != nil {
		return "", nil, err
	}

	dest := destName
	if dest == "" {
		dest = destSpaceID.String()
	}

	city := ""

	if citySpaceID.Valid {
		cityName, err := s.store.GetSpaceName(ctx, citySpaceID)
		if err != nil {
			return "", nil, err
		}

		city = cityName
	}

	accom := accommodationType
	if accom == "" {
		accom = "housing"
	} else {
		accom = strings.ReplaceAll(accom, "_", " ")
	}

	rentLoc := dest
	if city != "" {
		rentLoc = city + " " + dest
	}

	queries := []string{
		fmt.Sprintf("current rent ranges for %s in %s 2026", accom, rentLoc),
		fmt.Sprintf("common housing scams in %s 2026", dest),
	}

	return s.runWebResearch(ctx, client, queries)
}

// runWebResearch executes the provided queries through the configured
// external search provider and formats the results for the generation
// prompt. It returns the full grounded research section and a deduplicated
// list of citation URLs.
func (s *Service) runWebResearch(ctx context.Context, client *http.Client, queries []string) (string, []string, error) {
	if s.topicResearcher != nil {
		return s.topicResearcher.ResearchQueries(ctx, queries, "GROUNDED RESEARCH (use the fetched source passages below for factual, time-sensitive sub-fields such as rent ranges, scams, and landlord requirements; cite the source URLs when you include factual claims):\n\n")
	}

	var sections []string

	seenCitations := make(map[string]bool)

	var citations []string

	for _, q := range queries {
		provider, results, err := ai.SearchWeb(ctx, client, s.settings, q, 5)
		if err != nil {
			return "", nil, err
		}

		if len(results) == 0 {
			continue
		}

		section, sectionCitations := buildGroundedResearchSection(q, provider, results)
		sections = append(sections, section)

		for _, c := range sectionCitations {
			if !seenCitations[c] {
				seenCitations[c] = true

				citations = append(citations, c)
			}
		}
	}

	if len(sections) == 0 {
		return "", nil, nil
	}

	var sb strings.Builder

	sb.WriteString("GROUNDED RESEARCH (use the search results below for factual, time-sensitive sub-fields such as rent ranges, scams, and landlord requirements; cite the source URLs when you include factual claims):\n\n")

	for _, sec := range sections {
		sb.WriteString(sec)
		sb.WriteString("\n\n")
	}

	if len(citations) > 0 {
		sb.WriteString("Sources:\n")

		for _, c := range citations {
			sb.WriteString("- " + c + "\n")
		}
	}

	return sb.String(), citations, nil
}

// buildGroundedResearchSection formats a single query's results.
func buildGroundedResearchSection(query, provider string, results []ai.WebSearchResult) (string, []string) {
	if len(results) == 0 {
		return "", nil
	}

	var sb strings.Builder

	sb.WriteString(fmt.Sprintf("Query: %q (provider: %s)\n", query, provider))

	seen := make(map[string]bool)

	var citations []string

	for i, r := range results {
		sb.WriteString(fmt.Sprintf("\nResult %d:\n", i+1))
		sb.WriteString(fmt.Sprintf("Title: %s\n", r.Title))
		sb.WriteString(fmt.Sprintf("URL: %s\n", r.URL))
		sb.WriteString(fmt.Sprintf("Content: %s\n", r.Content))

		if len(r.Citations) > 0 {
			sb.WriteString(fmt.Sprintf("Citations: %s\n", strings.Join(r.Citations, ", ")))
		}

		for _, c := range append([]string{r.URL}, r.Citations...) {
			if c == "" {
				continue
			}

			if !seen[c] {
				seen[c] = true

				citations = append(citations, c)
			}
		}
	}

	return sb.String(), citations
}

// validGuideStatus gates the PATCH body — chk_housing_guides_status
// (001223) is the hard floor, but service-side validation turns a
// constraint hit into a friendly 400 rather than a 500 and keeps the
// lifecycle guards (publish/reject via endpoints) in one place.
func validGuideStatus(s string) bool {
	switch s {
	case StatusDraft, StatusAIDraft, StatusPending, StatusPublished, StatusRejected:
		return true
	}
	return false
}

// validAccommodationTypes is the §96 enum the column was normalized to in
// 001222 — 'all' is a real value (guide covers every type), NULL stays
// type-unscoped and is validated by the caller, not here.
var validAccommodationTypes = map[string]bool{
	"private_rental":    true,
	"flatshare":         true,
	"student":           true,
	"employer_provided": true,
	"all":               true,
}

func validAccommodationType(t string) bool { return validAccommodationTypes[t] }

func accommodationTypeList() string {
	keys := make([]string, 0, len(validAccommodationTypes))
	for k := range validAccommodationTypes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

// List returns a paginated, filtered list of published housing guides.
func (s *Service) List(ctx context.Context, destSpaceID, citySpaceID pgtype.UUID, accommodationType string, page, limit int32) ([]GuideDTO, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := (page - 1) * limit

	active := true

	rows, total, err := s.store.ListGuides(ctx, ListGuidesFilter{
		DestSpaceID:       destSpaceID,
		CitySpaceID:       citySpaceID,
		AccommodationType: accommodationType,
		Status:            StatusPublished,
		IsActive:          &active,
		Limit:             limit,
		Offset:            offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("housingguide: list: %w", err)
	}

	dtos := make([]GuideDTO, 0, len(rows))
	for _, r := range rows {
		dto := rowToDTO(r)
		dto.scrubInternal()
		dtos = append(dtos, dto)
	}

	s.mergeGuideFieldValues(ctx, dtos)

	return dtos, total, nil
}

// scrubInternal clears fields that are internal provenance/audit data —
// they must not leak through public reads (§97 precedent). The admin
// queue consumes the un-scrubbed DTO.
func (d *GuideDTO) scrubInternal() {
	d.HITLReviewedBy = ""
	d.HITLReviewedAt = ""
	d.HITLReviewNotes = ""
	d.AIPromptHash = ""
	d.ReviewerName = ""
}

// GetByID returns a single published, active housing guide by id —
// the public-detail read (§97 precedent: drafts/ai_drafts must not be
// publicly fetchable by id).
func (s *Service) GetByID(ctx context.Context, id pgtype.UUID) (GuideDTO, error) {
	row, err := s.store.GetPublishedGuideByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return GuideDTO{}, pgx.ErrNoRows
		}

		return GuideDTO{}, fmt.Errorf("housingguide: get by id: %w", err)
	}

	dto := s.mergeGuideFieldValue(ctx, rowToDTO(row))
	dto.scrubInternal()

	// §96 editorial cross-link — the slug of the published accommodation-
	// category guide that claims this row. A resolution error must not fail
	// the detail payload the way a missing slug silently skips the
	// back-link.
	if slug, serr := s.store.GuideSlugForGuide(ctx, row); serr == nil {
		dto.GuideSlug = slug
	} else {
		slog.Warn("housingguide: guide_slug resolution failed", "id", row.ID.String(), "error", serr)
	}

	return dto, nil
}

// mergeGuideFieldValues overlays each guide's community field values onto
// its rent_ranges bag — cfv wins per key — so approved wiki edits reach the
// tool surface on next read (§80 Tool Surface Hydration). Community values
// address the guide entity itself (entity_type='housing_guide'), matching
// the JCE resolver's (entity_type, entity_id) convention. One batched cfv
// read per call.
func (s *Service) mergeGuideFieldValues(ctx context.Context, dtos []GuideDTO) {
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

	cfvByID := s.store.ListFieldValuesByGuideIDs(ctx, ids)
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

		dtos[i].RentRanges = rentRangesWithCFV(dtos[i].RentRanges, cfv)
	}
}

// mergeGuideFieldValue applies the same overlay for a single-guide read.
func (s *Service) mergeGuideFieldValue(ctx context.Context, dto GuideDTO) GuideDTO {
	dtos := []GuideDTO{dto}
	s.mergeGuideFieldValues(ctx, dtos)

	return dtos[0]
}

// rentRangesWithCFV merges community field values over the rent_ranges JSON
// bag — cfv wins per key. Unparseable or absent rent_ranges still yields a
// valid JSON object holding the cfv values.
func rentRangesWithCFV(rentRanges json.RawMessage, cfv map[string]any) json.RawMessage {
	var ranges map[string]any
	if len(rentRanges) > 0 {
		if err := json.Unmarshal(rentRanges, &ranges); err != nil {
			ranges = nil
		}
	}

	if ranges == nil {
		ranges = make(map[string]any, len(cfv))
	}

	for k, v := range cfv {
		ranges[k] = v
	}

	merged, err := json.Marshal(ranges)
	if err != nil {
		return rentRanges
	}

	return merged
}

// Create creates a new housing guide (admin). Returns the created guide.
func (s *Service) Create(ctx context.Context, input CreateGuideRequest) (GuideDTO, error) {
	if input.DestinationSpaceID == "" {
		return GuideDTO{}, fmt.Errorf("%w: destination_space_id is required", errpkg.ErrInvalid)
	}

	var destSpaceID pgtype.UUID
	if err := destSpaceID.Scan(input.DestinationSpaceID); err != nil {
		return GuideDTO{}, fmt.Errorf("%w: invalid destination_space_id", errpkg.ErrInvalid)
	}

	var citySpaceID pgtype.UUID
	if input.CitySpaceID != "" {
		if err := citySpaceID.Scan(input.CitySpaceID); err != nil {
			return GuideDTO{}, fmt.Errorf("%w: invalid city_space_id", errpkg.ErrInvalid)
		}
	}

	searchPlatforms, err := normalizeJSONB(input.SearchPlatforms, []byte("[]"))
	if err != nil {
		return GuideDTO{}, fmt.Errorf("%w: invalid search_platforms", errpkg.ErrInvalid)
	}

	rentRanges, err := normalizeJSONB(input.RentRanges, []byte("{}"))
	if err != nil {
		return GuideDTO{}, fmt.Errorf("%w: invalid rent_ranges", errpkg.ErrInvalid)
	}

	// Direct-publish on create would skip the HITL stamps and the
	// last_verified_at verification date — publication must go through
	// approve (ADR-088, ecaguide precedent).
	if input.Status == StatusPublished {
		return GuideDTO{}, fmt.Errorf("%w: publishing requires the approve endpoint", errpkg.ErrInvalid)
	}

	if input.Status != "" && !validGuideStatus(input.Status) {
		return GuideDTO{}, fmt.Errorf("%w: status must be one of draft, ai_draft, pending, published, rejected", errpkg.ErrInvalid)
	}

	if input.AccommodationType != "" && !validAccommodationType(input.AccommodationType) {
		return GuideDTO{}, fmt.Errorf("%w: accommodation_type must be one of %s", errpkg.ErrInvalid, accommodationTypeList())
	}

	storeInput := CreateGuideInput{
		DestinationSpaceID: destSpaceID,
		CitySpaceID:        citySpaceID,
		SearchPlatforms:    searchPlatforms,
		RentRanges:         rentRanges,
		ScamCategories:     input.ScamCategories,
		IsActive:           true,
	}
	if input.AccommodationType != "" {
		storeInput.AccommodationType = &input.AccommodationType
	}

	if input.LandlordRequirements != "" {
		storeInput.LandlordRequirements = &input.LandlordRequirements
	}

	if input.Tips != "" {
		storeInput.Tips = &input.Tips
	}

	if input.Status != "" {
		storeInput.Status = input.Status
	}

	// Default active like the auto-provisioned rows (editorial.go seeds
	// IsActive: true) — is_active means "not disabled", while status owns
	// visibility. A false default would land a hand-created draft in the
	// queue already disabled, inconsistent with provisioned rows.
	storeInput.IsActive = true
	if input.IsActive != nil {
		storeInput.IsActive = *input.IsActive
	}

	if input.AIModel != "" {
		storeInput.AIModel = &input.AIModel
	}

	if input.AIPromptHash != "" {
		storeInput.AIPromptHash = &input.AIPromptHash
	}

	row, err := s.store.CreateGuide(ctx, storeInput)
	if err != nil {
		// Natural-key conflict (ON CONFLICT DO NOTHING → no RETURNING
		// row): the destination × city × accommodation_type combination
		// already has a guide — report it instead of silently inserting
		// a duplicate.
		if errors.Is(err, pgx.ErrNoRows) {
			return GuideDTO{}, fmt.Errorf("%w: a housing guide already exists for this destination + city + accommodation_type", errpkg.ErrDuplicate)
		}

		// FK violation: destination_space_id/city_space_id doesn't
		// reference an existing space — client-correctable input.
		if errpkg.IsFKViolation(err) {
			return GuideDTO{}, fmt.Errorf("%w: destination_space_id or city_space_id does not reference an existing space", errpkg.ErrInvalid)
		}

		return GuideDTO{}, fmt.Errorf("housingguide: create: %w", err)
	}

	id := row.ID

	// The index gate makes this a no-op for drafts — the row only
	// reaches Meilisearch on approval or a later publish transition.
	s.enqueueIndex(id)

	return rowToDTO(row), nil
}

// Update updates an existing housing guide (admin). Only provided fields
// are applied.
func (s *Service) Update(ctx context.Context, id pgtype.UUID, input UpdateGuideRequest) (GuideDTO, error) {
	// Publishing via PATCH would bypass the HITL reviewer stamps and the
	// last_verified_at verification date that approve sets — force the
	// lifecycle through the approve endpoint (ADR-088, ecaguide precedent).
	// 'rejected' is gated for the same reason: RejectGuide stamps the
	// reviewer and notes; a bare PATCH would record a review outcome
	// with no reviewer.
	if input.Status != nil && *input.Status == StatusPublished {
		return GuideDTO{}, fmt.Errorf("%w: publishing requires PATCH /admin/housing-guides/{id}/approve", errpkg.ErrInvalid)
	}
	if input.Status != nil && *input.Status == StatusRejected {
		return GuideDTO{}, fmt.Errorf("%w: rejecting requires PATCH /admin/housing-guides/{id}/reject", errpkg.ErrInvalid)
	}

	if input.Status != nil && !validGuideStatus(*input.Status) {
		return GuideDTO{}, fmt.Errorf("%w: status must be one of draft, ai_draft, pending, published, rejected", errpkg.ErrInvalid)
	}

	if input.AccommodationType != nil && !validAccommodationType(*input.AccommodationType) {
		return GuideDTO{}, fmt.Errorf("%w: accommodation_type must be one of %s", errpkg.ErrInvalid, accommodationTypeList())
	}

	storeInput := UpdateGuideInput{
		AccommodationType:    input.AccommodationType,
		LandlordRequirements: input.LandlordRequirements,
		Tips:                 input.Tips,
		Status:               input.Status,
		IsActive:             input.IsActive,
		AIModel:              input.AIModel,
		AIPromptHash:         input.AIPromptHash,
		ScamCategories:       input.ScamCategories,
	}

	if input.DestinationSpaceID != nil {
		var destSpaceID pgtype.UUID
		if err := destSpaceID.Scan(*input.DestinationSpaceID); err != nil {
			return GuideDTO{}, fmt.Errorf("%w: invalid destination_space_id", errpkg.ErrInvalid)
		}
		storeInput.DestinationSpaceID = destSpaceID
	}

	if input.CitySpaceID != nil {
		v := strings.TrimSpace(*input.CitySpaceID)
		if v == "" {
			storeInput.ClearCitySpaceID = true
		} else {
			var citySpaceID pgtype.UUID
			if err := citySpaceID.Scan(v); err != nil {
				return GuideDTO{}, fmt.Errorf("%w: invalid city_space_id", errpkg.ErrInvalid)
			}
			storeInput.CitySpaceID = citySpaceID
		}
	}

	if input.LastVerifiedAt != nil {
		v := strings.TrimSpace(*input.LastVerifiedAt)
		if v == "" {
			// Explicit empty clears the verification date — the row
			// drops back to "not yet verified" rather than staying
			// frozen on a stale stamp.
			storeInput.LastVerifiedAt = pgtype.Date{Valid: false}
			storeInput.ClearLastVerified = true
		} else if t, err := time.Parse("2006-01-02", v); err == nil {
			storeInput.LastVerifiedAt = pgtype.Date{Time: t, Valid: true}
		} else {
			return GuideDTO{}, fmt.Errorf("%w: last_verified_at must be YYYY-MM-DD", errpkg.ErrInvalid)
		}
	}

	if input.SearchPlatforms != nil {
		sp, err := normalizeJSONB(input.SearchPlatforms, []byte("[]"))
		if err != nil {
			return GuideDTO{}, fmt.Errorf("%w: invalid search_platforms", errpkg.ErrInvalid)
		}

		storeInput.SearchPlatforms = sp
	}

	if input.RentRanges != nil {
		rr, err := normalizeJSONB(input.RentRanges, []byte("{}"))
		if err != nil {
			return GuideDTO{}, fmt.Errorf("%w: invalid rent_ranges", errpkg.ErrInvalid)
		}

		storeInput.RentRanges = rr
	}

	row, err := s.store.UpdateGuide(ctx, id, storeInput)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return GuideDTO{}, pgx.ErrNoRows
		}

		// Changing accommodation_type/destination/city can collide with
		// an existing natural key (destination × city × type is unique).
		if errpkg.IsUniqueViolation(err) {
			return GuideDTO{}, fmt.Errorf("%w: a housing guide already exists for this destination + city + accommodation_type", errpkg.ErrDuplicate)
		}

		if errpkg.IsFKViolation(err) {
			return GuideDTO{}, fmt.Errorf("%w: destination_space_id or city_space_id does not reference an existing space", errpkg.ErrInvalid)
		}

		return GuideDTO{}, fmt.Errorf("housingguide: update: %w", err)
	}

	// Re-sync the search doc — a published guide edited by an admin must
	// not go stale in Meilisearch, and a deactivation/unpublish removes
	// it (ecaguide precedent).
	s.enqueueIndex(id)

	return rowToDTO(row), nil
}

// Approve performs HITL approval on a housing guide (admin). Sets
// hitl_reviewed_by, hitl_reviewed_at=now(), status='published', and
// optional review notes.
func (s *Service) Approve(ctx context.Context, id, reviewerID pgtype.UUID, input ApproveGuideRequest) (GuideDTO, error) {
	if err := s.store.ApproveGuide(ctx, id, reviewerID, input.Notes); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return GuideDTO{}, pgx.ErrNoRows
		}

		return GuideDTO{}, fmt.Errorf("housingguide: approve: %w", err)
	}

	row, err := s.store.GetGuideByID(ctx, id)
	if err != nil {
		return GuideDTO{}, fmt.Errorf("housingguide: approve: fetch approved: %w", err)
	}

	s.enqueueIndex(id)

	return rowToDTO(row), nil
}

// enqueueIndex fires search:index_entity so JapaBot/Meilisearch picks up
// the newly published guide — or drops it when the row stopped being
// indexable (reject, deactivate, unpublish). The indexer's
// is_japabot_indexed gate makes this a no-op for non-published rows, so
// it is safe to call on every lifecycle transition. Fire-and-forget
// (Rule 8 — never block the request on fan-out).
func (s *Service) enqueueIndex(id pgtype.UUID) {
	if s.enqueuer == nil {
		return
	}

	payload, _ := json.Marshal(map[string]string{
		"entity_type": "housing_guide",
		"entity_id":   id.String(),
	})

	if err := s.enqueuer.Enqueue("search:index_entity", payload); err != nil {
		slog.Warn("housingguide: search:index_entity enqueue failed", "guide_id", id.String(), "error", err)
	}
}

// Reject rejects a pending housing guide (admin HITL). Sets status to
// 'rejected' and records the reviewer and review notes.
func (s *Service) Reject(ctx context.Context, id, reviewerID pgtype.UUID, reason string) (GuideDTO, error) {
	var notes *string
	if reason != "" {
		notes = &reason
	}

	if err := s.store.RejectGuide(ctx, id, reviewerID, notes); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return GuideDTO{}, pgx.ErrNoRows
		}

		return GuideDTO{}, fmt.Errorf("housingguide: reject: %w", err)
	}

	row, err := s.store.GetGuideByID(ctx, id)
	if err != nil {
		return GuideDTO{}, fmt.Errorf("housingguide: reject: fetch rejected: %w", err)
	}

	// Reject drops is_japabot_indexed → the indexer deletes the doc.
	s.enqueueIndex(id)

	return rowToDTO(row), nil
}

// AdminList returns all housing guides (any status) for the admin
// management queue.
func (s *Service) AdminList(ctx context.Context, status, accommodationType, q string, destSpaceID, citySpaceID pgtype.UUID, isActive *bool, page, limit int32) ([]GuideDTO, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := (page - 1) * limit

	rows, total, err := s.store.AdminList(ctx, AdminListFilter{
		Status:            status,
		AccommodationType: accommodationType,
		DestSpaceID:       destSpaceID,
		CitySpaceID:       citySpaceID,
		Q:                 q,
		IsActive:          isActive,
		Limit:             limit,
		Offset:            offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("housingguide: admin list: %w", err)
	}

	// No cfv merge on the admin list: admins must see the stored
	// rent_ranges so an edit round-trip can't bake community values into
	// the typed bag (§80). The JCE resolver merges cfv itself.
	dtos := make([]GuideDTO, 0, len(rows))
	for _, r := range rows {
		dtos = append(dtos, rowToDTO(r))
	}

	return dtos, total, nil
}

// GenerateDraft creates a housing guide draft via the Content Agent
// (§96, ADR-088). The draft is inserted with status='ai_draft',
// ai_generated=true, ai_model='content_agent_v1', and
// ai_prompt_hash=SHA256(prompt). It requires HITL approval (ApproveGuide)
// before publication. Admin-only (housing_guide.manage permission).
// // When an AI dispatcher is wired (SetDispatcher), the method calls the AI
// Gateway via the "content_generation" category. If the dispatcher is nil
// or the call fails, the draft is still created with the prompt as tips so
// a reviewer can fill it manually (graceful degradation).
func (s *Service) GenerateDraft(ctx context.Context, input GenerateGuideRequest) (GenerateDraftResponse, error) {
	if input.DestinationSpaceID == "" {
		return GenerateDraftResponse{}, fmt.Errorf("%w: destination_space_id is required", errpkg.ErrInvalid)
	}

	var destSpaceID pgtype.UUID
	if err := destSpaceID.Scan(input.DestinationSpaceID); err != nil {
		return GenerateDraftResponse{}, fmt.Errorf("%w: invalid destination_space_id", errpkg.ErrInvalid)
	}

	var citySpaceID pgtype.UUID
	if input.CitySpaceID != "" {
		if err := citySpaceID.Scan(input.CitySpaceID); err != nil {
			return GenerateDraftResponse{}, fmt.Errorf("%w: invalid city_space_id", errpkg.ErrInvalid)
		}
	}

	if input.AccommodationType != "" && !validAccommodationType(input.AccommodationType) {
		return GenerateDraftResponse{}, fmt.Errorf("%w: accommodation_type must be one of %s", errpkg.ErrInvalid, accommodationTypeList())
	}

	// Look up the destination (and optional city) names so the prompt and
	// research queries are human-readable. Missing names are non-fatal; we
	// fall back to the supplied IDs.
	destName, _ := s.store.GetSpaceName(ctx, destSpaceID)
	cityName := ""

	if citySpaceID.Valid {
		cityName, _ = s.store.GetSpaceName(ctx, citySpaceID)
	}

	location := destName
	if location == "" {
		location = input.DestinationSpaceID
	}

	if cityName != "" {
		location = cityName + ", " + location
	}

	// Build the prompt sent to the Content Agent.
	prompt := fmt.Sprintf(
		"Generate a housing guide for destination %s (destination_space_id=%s), accommodation_type=%s. Include tips for finding housing, landlord requirements, common scams, and rent ranges.\n\n"+
			"Use the GROUNDED RESEARCH section below for current, factual sub-fields (rent ranges, scams, landlord requirements, official links). Cite the source URLs when you make factual claims. If no grounded research is available, use your training knowledge and clearly note that figures are estimates.",
		location, input.DestinationSpaceID, input.AccommodationType,
	)

	// Augment the prompt with grounded web research. If research fails, log
	// a warning and continue with the original prompt (graceful degradation).
	if s.researcher != nil {
		researchText, _, researchErr := s.researcher.Research(ctx, destSpaceID, citySpaceID, input.AccommodationType)
		if researchErr != nil {
			slog.Warn("housingguide: web research failed, continuing with original prompt", "error", researchErr)
		} else if researchText != "" {
			prompt = prompt + "\n\n" + researchText
		}
	}

	// ai_prompt_hash = SHA256(prompt) for audit traceability.
	sum := sha256.Sum256([]byte(prompt))
	promptHash := hex.EncodeToString(sum[:])

	// Call the AI Gateway when a dispatcher is wired.
	tips := prompt

	if s.dispatcher != nil {
		resp, aiErr := s.dispatcher.Dispatch(ctx, "content_generation", ai.Request{
			Category: "content_generation",
			Payload: map[string]any{
				"prompt": prompt,

				"guide_type": "housing_guide",
			},
		})
		if aiErr != nil {
			return GenerateDraftResponse{}, fmt.Errorf("housingguide: AI generation failed: %w", aiErr)
		}

		if text, ok := resp.Raw["text"].(string); ok {
			tips = text
		} else if text, ok := resp.Raw["content"].(string); ok {
			tips = text
		} else if text, ok := resp.Raw["output"].(string); ok {
			tips = text
		}

		slog.Info("housingguide: AI Gateway generated draft", "destination_space_id", input.DestinationSpaceID, "accommodation_type", input.AccommodationType, "prompt_hash", promptHash)
	}

	aiModel := "content_agent_v1"

	var accomTypePtr *string
	if input.AccommodationType != "" {
		accomTypePtr = &input.AccommodationType
	}

	tipsPtr := &tips

	draftRow, err := s.store.CreateGuide(ctx, CreateGuideInput{
		DestinationSpaceID: destSpaceID,
		CitySpaceID:        citySpaceID,
		AccommodationType:  accomTypePtr,
		Tips:               tipsPtr,
		Status:             StatusAIDraft,
		IsActive:           false,
		AIGenerated:        true,
		AIModel:            &aiModel,
		AIPromptHash:       &promptHash,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return GenerateDraftResponse{}, fmt.Errorf("%w: a housing guide already exists for this destination + city + accommodation_type — review it in the queue instead of regenerating", errpkg.ErrDuplicate)
		}

		if errpkg.IsFKViolation(err) {
			return GenerateDraftResponse{}, fmt.Errorf("%w: destination_space_id or city_space_id does not reference an existing space", errpkg.ErrInvalid)
		}

		return GenerateDraftResponse{}, fmt.Errorf("housingguide: generate draft: %w", err)
	}

	return GenerateDraftResponse{
		Status:             "accepted",
		Message:            "Content Agent draft created in 'ai_draft' status. Review and approve to publish.",
		GuideID:            draftRow.ID.String(),
		DestinationSpaceID: destSpaceID.String(),
	}, nil
}

// rowToDTO converts a GuideRow (joined query result) to a GuideDTO.
func rowToDTO(r GuideRow) GuideDTO {
	dto := GuideDTO{
		ID:                 r.ID.String(),
		DestinationSpaceID: r.DestinationSpaceID.String(),
		SearchPlatforms:    normalizeRawMessage(r.SearchPlatforms),
		RentRanges:         normalizeRawMessage(r.RentRanges),
		ScamCategories:     r.ScamCategories,
		Status:             r.Status,
		IsActive:           r.IsActive,
		AIGenerated:        r.AIGenerated,
		IsJapabotIndexed:   r.IsJapabotIndexed,
		CreatedAt:          formatTs(r.CreatedAt),
		UpdatedAt:          formatTs(r.UpdatedAt),
		HITLReviewedAt:     formatTs(r.HITLReviewedAt),
		LastVerifiedAt:     formatDate(r.LastVerifiedAt),
	}
	if r.CitySpaceID.Valid {
		dto.CitySpaceID = r.CitySpaceID.String()
	}

	if r.AccommodationType != nil {
		dto.AccommodationType = *r.AccommodationType
	}

	if r.LandlordRequirements != nil {
		dto.LandlordRequirements = *r.LandlordRequirements
	}

	if r.Tips != nil {
		dto.Tips = *r.Tips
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

	if r.HITLReviewNotes != nil {
		dto.HITLReviewNotes = *r.HITLReviewNotes
	}

	if r.DestSpaceName != nil {
		dto.DestSpaceName = *r.DestSpaceName
	}

	if r.DestSpaceCode != nil {
		dto.DestSpaceCode = *r.DestSpaceCode
	}

	if r.CitySpaceName != nil {
		dto.CitySpaceName = *r.CitySpaceName
	}

	if r.CitySpaceCode != nil {
		dto.CitySpaceCode = *r.CitySpaceCode
	}

	if r.ReviewerName != nil {
		dto.ReviewerName = *r.ReviewerName
	}

	return dto
}

// normalizeJSONB validates/normalizes a json.RawMessage input. If the
// input is empty, the fallback is returned. Invalid JSON returns an
// error.
func normalizeJSONB(in json.RawMessage, fallback []byte) ([]byte, error) {
	if len(in) == 0 {
		return fallback, nil
	}

	var v any
	if err := json.Unmarshal(in, &v); err != nil {
		return nil, err
	}

	return in, nil
}

// normalizeRawMessage returns the raw JSON bytes for the DTO, or nil if
// empty.
func normalizeRawMessage(b []byte) json.RawMessage {
	if len(b) == 0 {
		return nil
	}

	return b
}

// formatTs renders a pgtype.Timestamptz as RFC 3339 UTC, or "" if NULL.
func formatTs(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}

	return t.Time.UTC().Format(time.RFC3339)
}

// formatDate renders a pgtype.Date as YYYY-MM-DD, or "" if NULL.
func formatDate(d pgtype.Date) string {
	if !d.Valid {
		return ""
	}

	return d.Time.Format("2006-01-02")
}
