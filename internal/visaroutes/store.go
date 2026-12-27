// Package visaroutes implements the Visa Route Comparison Tool (§90,
// ADR-098).
//
// Visa routes are records in the visa_routes table. Each route describes
// a visa category for a destination space (country), with eligibility
// summary, requirements (JSON), typical fee, path-to-PR, renewal terms,
// restrictions, and a government source URL. The package provides public
// listing, comparison (up to 4 routes), detail, and admin CRUD with
// HITL approval. AI attribution columns (ai_generated, ai_model,
// ai_prompt_hash) and HITL review columns (hitl_reviewed_by,
// hitl_reviewed_at, hitl_review_notes) follow ADR-088.
//
// Ref: japaconnect-engineering/sections/90-visa-route-comparison.md
//
//	japaconnect-engineering/adr/ADR-098-visa-route-comparison.md
package visaroutes

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/customfields"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Route statuses (§90).
const (
	StatusDraft     = "draft"
	StatusAIDraft   = "ai_draft"
	StatusPending   = "pending"
	StatusPublished = "published"
	StatusRejected  = "rejected"
)

// ErrDuplicateSlug is returned when a create/update violates the
// (destination_space_id, slug) unique constraint — mapped to a 409
// conflict envelope by the handler (Rule 5).
var ErrDuplicateSlug = errors.New("visa route slug already exists for this destination")

// ErrInvalidStatus is returned when a create/update supplies a status
// outside the §90 lifecycle enum, or 'published' through a write path
// that bypasses the HITL approve endpoint (ADR-088).
var ErrInvalidStatus = errors.New("invalid status")

// ErrInvalidDestination is returned when a destination value doesn't
// resolve to a country space (UUID, geo_code, or slug).
var ErrInvalidDestination = errors.New("invalid destination")

// IsValidStatus reports whether s is a lifecycle status in §90.
func IsValidStatus(s string) bool {
	switch s {
	case StatusDraft, StatusAIDraft, StatusPending, StatusPublished, StatusRejected:
		return true
	}

	return false
}

// isDuplicateKey reports whether err wraps a PG unique-constraint
// violation (SQLSTATE 23505).
func isDuplicateKey(err error) bool {
	var pge *pgconn.PgError
	return errors.As(err, &pge) && pge.Code == "23505"
}

// Store is the data-access layer for visa_routes. It uses direct pgx
// queries because visa_routes is a new table without sqlc-generated
// queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a visa routes store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// GetSpaceName resolves a space UUID to its display name for research query
// construction. Missing rows return an empty string — the caller falls back
// to the raw ID rather than failing generation over a cosmetic lookup.
func (s *Store) GetSpaceName(ctx context.Context, spaceID pgtype.UUID) (string, error) {
	if !spaceID.Valid {
		return "", nil
	}

	name, err := gen.New(s.pool.Reader).ArrivalSpaceName(ctx, spaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}

		return "", err
	}

	return name, nil
}

// ListFieldValuesByRouteIDs returns community field values keyed by route ID
// (entity_type='visa_route') in one batched custom_field_values read — the
// canonical source for the §80 Tool Surface Hydration merge.
func (s *Store) ListFieldValuesByRouteIDs(ctx context.Context, ids []pgtype.UUID) map[pgtype.UUID]map[string]any {
	return customfields.EntityFieldValuesForEntities(ctx, gen.New(s.pool.Reader), "visa_route", ids)
}

// RouteRow is the full row shape returned by list, get-by-id, and
// admin-list queries. Joins spaces (destination) for the destination
// name/geo_code, visa_processing_stats (latest bucket) for the §83
// "typical processing time" column, and users for the HITL reviewer
// handle on admin views.
type RouteRow struct {
	ID                   pgtype.UUID
	DestinationSpaceID   pgtype.UUID
	DestSpaceName        *string
	DestSpaceCode        *string
	VisaCategory         string
	Name                 string
	Slug                 string
	EligibilitySummary   *string
	RequirementsJSON     []byte
	TypicalFeeUSD        *float64
	PathToPR             *string
	RenewalTerms         *string
	Restrictions         *string
	GovSourceURL         string
	SourceURLLastChecked pgtype.Date
	Status               string
	IsActive             bool
	AIGenerated          bool
	AIModel              *string
	AIPromptHash         *string
	HITLReviewedBy       pgtype.UUID
	HITLReviewedAt       pgtype.Timestamptz
	HITLReviewNotes      *string
	IsJapabotIndexed     bool
	GuideID              pgtype.UUID
	GuideTitle           *string
	GuideStatus          *string
	ChecklistGuideID     pgtype.UUID
	ProcessingMedianDays pgtype.Numeric
	ProcessingSampleCnt  pgtype.Int4
	ProcessingPeriod     pgtype.Date
	HITLReviewerUsername *string
	CreatedAt            pgtype.Timestamptz
	UpdatedAt            pgtype.Timestamptz
}

// ListFilter holds the filter parameters for public listing.
type ListFilter struct {
	DestinationSpaceID pgtype.UUID // optional
	Profession         string      // optional: requirements_json.profession_groups match
	Education          string      // optional: requirements_json.min_education ordinal match
	ExperienceYears    int32       // optional: requirements_json.experience_years
	Age                int32       // optional: requirements_json.age_range {min,max}
	OriginTerms        []string    // optional: geo_code/name for eligible_* list match
	Limit              int32
	Offset             int32
}

// VisaGuideExists reports whether id is a live visa guide — the write-side
// contract for guide_id (§70). Any status except 'archived' qualifies:
// draft/in_review/scheduled can still publish (the read-side
// checklist_guide_id gate hides the link until then), but an archived
// guide is retired — linking it would park a permanently-pending CTA.
func (s *Store) VisaGuideExists(ctx context.Context, id pgtype.UUID) (bool, error) {
	ok, err := gen.New(s.pool.Reader).VisaGuideExistsForRoute(ctx, id)
	if err != nil {
		return false, fmt.Errorf("visaroutes: guide exists: %w", err)
	}

	return ok, nil
}

// floatPtrToNumeric binds the write direction — nil encodes NULL through
// the COALESCE arms exactly like an omitted SET clause.
func floatPtrToNumeric(v *float64) pgtype.Numeric {
	if v == nil {
		return pgtype.Numeric{}
	}
	var n pgtype.Numeric
	_ = n.Scan(*v)
	return n
}

// numericToFloatPtr converts a nullable numeric into the domain's *float64 —
// the hand-written scans let pgx bridge numeric→float directly.
func numericToFloatPtr(v pgtype.Numeric) *float64 {
	if !v.Valid {
		return nil
	}
	f, err := v.Float64Value()
	if err != nil {
		return nil
	}
	out := f.Float64
	return &out
}

// numericToInt4 converts the lateral-carried sample_count (selected as
// numeric for scan NULL-safety — sqlc cannot propagate join nullability
// through LATERAL) back into the domain's pgtype.Int4.
func numericToInt4(v pgtype.Numeric) pgtype.Int4 {
	if !v.Valid {
		return pgtype.Int4{}
	}
	i64, err := v.Int64Value()
	if err != nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: int32(i64.Int64), Valid: true}
}

// guideStatusCase recomputes the original SQL CASE — a deleted guide reports
// 'deleted' regardless of status — from the decomposed nullable columns.
func guideStatusCase(deletedAt pgtype.Timestamptz, rawStatus *string) *string {
	if deletedAt.Valid {
		deleted := "deleted"
		return &deleted
	}
	return rawStatus
}

// routeRowFromFields assembles the 35-field joined row — one mapper shared
// by the public list, detail, comparison, and admin-list conversions.
func routeRowFromFields(id, destinationSpaceID pgtype.UUID, destSpaceName, destSpaceCode *string,
	visaCategory, name, slug string, eligibilitySummary *string, requirementsJSON []byte,
	typicalFeeUSD pgtype.Numeric, pathToPR, renewalTerms, restrictions *string, govSourceURL string,
	sourceURLLastChecked pgtype.Date, status string, isActive, aiGenerated bool,
	aiModel, aiPromptHash *string, hitlReviewedBy pgtype.UUID, hitlReviewedAt pgtype.Timestamptz,
	hitlReviewNotes *string, isJapabotIndexed *bool, guideID pgtype.UUID,
	guideTitle *string, guideDeletedAt pgtype.Timestamptz, guideRawStatus *string, checklistGuideID pgtype.UUID,
	medianDays, sampleCount pgtype.Numeric, periodStart pgtype.Date,
	hitlReviewerUsername *string, createdAt, updatedAt pgtype.Timestamptz) RouteRow {
	return RouteRow{
		ID: id, DestinationSpaceID: destinationSpaceID, DestSpaceName: destSpaceName,
		DestSpaceCode: destSpaceCode, VisaCategory: visaCategory, Name: name, Slug: slug,
		EligibilitySummary: eligibilitySummary, RequirementsJSON: requirementsJSON,
		TypicalFeeUSD: numericToFloatPtr(typicalFeeUSD), PathToPR: pathToPR,
		RenewalTerms: renewalTerms, Restrictions: restrictions, GovSourceURL: govSourceURL,
		SourceURLLastChecked: sourceURLLastChecked, Status: status, IsActive: isActive,
		AIGenerated: aiGenerated, AIModel: aiModel, AIPromptHash: aiPromptHash,
		HITLReviewedBy: hitlReviewedBy, HITLReviewedAt: hitlReviewedAt, HITLReviewNotes: hitlReviewNotes,
		IsJapabotIndexed: japabotIndexedOrDefault(isJapabotIndexed), GuideID: guideID,
		GuideTitle: guideTitle, GuideStatus: guideStatusCase(guideDeletedAt, guideRawStatus),
		ChecklistGuideID:     checklistGuideID,
		ProcessingMedianDays: medianDays, ProcessingSampleCnt: numericToInt4(sampleCount),
		ProcessingPeriod:     periodStart,
		HITLReviewerUsername: hitlReviewerUsername, CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
}

// japabotIndexedOrDefault normalizes the schema-nullable flag exactly as
// the hand-written bool scans did — NULL (never written, but legal) is false.
func japabotIndexedOrDefault(v *bool) bool {
	return v != nil && *v
}

// List returns published, active visa routes for the public listing,
// optionally filtered by destination space. Profile attributes are
// matched against the spec'd requirements_json shape
// {profession_groups, min_education, age_range, experience_years,
// eligible_countries/eligible_nationalities/origin_countries} — legacy
// flat keys ("profession"/"education") are honored as fallbacks.
func (s *Store) List(ctx context.Context, f ListFilter) ([]RouteRow, int64, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	// Origin terms (geo_code, display-name) — absent terms disable the arm
	// entirely, matching the original's missing condition. When only one
	// term resolves, both slots carry it (the original's single-term
	// fallback — a geo_code is matched by equality in either slot).
	hasOrigin := len(f.OriginTerms) > 0
	originCode, originName := "", ""
	if hasOrigin {
		originCode = f.OriginTerms[0]
		originName = f.OriginTerms[0]
		if len(f.OriginTerms) > 1 {
			originName = f.OriginTerms[1]
		}
	}

	params := gen.ListVisaRoutesParams{
		DestSpace:       f.DestinationSpaceID,
		Profession:      f.Profession,
		Education:       f.Education,
		ExperienceYears: f.ExperienceYears,
		Age:             f.Age,
		HasOrigin:       hasOrigin,
		OriginCode:      originCode,
		OriginName:      originName,
		LimitRows:       limit,
		OffsetRows:      offset,
	}

	rows, err := gen.New(s.pool.Reader).ListVisaRoutes(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("visaroutes: list: %w", err)
	}

	out := make([]RouteRow, 0, len(rows))
	for _, row := range rows {
		out = append(out,
			routeRowFromFields(row.ID, row.DestinationSpaceID, row.DestSpaceName, row.DestSpaceCode,
				row.VisaCategory, row.Name, row.Slug, row.EligibilitySummary, row.RequirementsJson,
				row.TypicalFeeUsd, row.PathToPr, row.RenewalTerms, row.Restrictions, row.GovSourceUrl,
				row.SourceUrlLastChecked, row.Status, row.IsActive, row.AiGenerated,
				row.AiModel, row.AiPromptHash, row.HitlReviewedBy, row.HitlReviewedAt,
				row.HitlReviewNotes, row.IsJapabotIndexed, row.GuideID,
				row.GuideTitle, row.GuideDeletedAt, row.GuideRawStatus, row.ChecklistGuideID,
				row.MedianDays, row.SampleCount, row.PeriodStart,
				row.HitlReviewerUsername, row.CreatedAt, row.UpdatedAt))
	}

	total, err := gen.New(s.pool.Reader).CountVisaRoutes(ctx, gen.CountVisaRoutesParams{
		DestSpace:       params.DestSpace,
		Profession:      params.Profession,
		Education:       params.Education,
		ExperienceYears: params.ExperienceYears,
		Age:             params.Age,
		HasOrigin:       params.HasOrigin,
		OriginCode:      params.OriginCode,
		OriginName:      params.OriginName,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("visaroutes: count: %w", err)
	}

	return out, total, nil
}

// GetByID returns a single visa route by its primary key. Public callers
// should filter to published+active; admin callers may fetch any row.
func (s *Store) GetByID(ctx context.Context, id pgtype.UUID) (RouteRow, error) {
	return getVisaRouteRow(ctx, gen.New(s.pool.Reader), id)
}

// getVisaRouteRow loads a route through any querier so write paths can
// reload inside the write transaction — a post-commit reload on the reader
// pool can lose the row to replica lag or error a write that committed.
func getVisaRouteRow(ctx context.Context, q *gen.Queries, id pgtype.UUID) (RouteRow, error) {
	row, err := q.GetVisaRouteByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RouteRow{}, pgx.ErrNoRows
		}

		return RouteRow{}, fmt.Errorf("visaroutes: get by id: %w", err)
	}

	return routeRowFromFields(row.ID, row.DestinationSpaceID, row.DestSpaceName, row.DestSpaceCode,
		row.VisaCategory, row.Name, row.Slug, row.EligibilitySummary, row.RequirementsJson,
		row.TypicalFeeUsd, row.PathToPr, row.RenewalTerms, row.Restrictions, row.GovSourceUrl,
		row.SourceUrlLastChecked, row.Status, row.IsActive, row.AiGenerated,
		row.AiModel, row.AiPromptHash, row.HitlReviewedBy, row.HitlReviewedAt,
		row.HitlReviewNotes, row.IsJapabotIndexed, row.GuideID,
		row.GuideTitle, row.GuideDeletedAt, row.GuideRawStatus, row.ChecklistGuideID,
		row.MedianDays, row.SampleCount, row.PeriodStart,
		row.HitlReviewerUsername, row.CreatedAt, row.UpdatedAt), nil
}

// GetBySlug returns a single visa route by its slug. The slug is unique
// per (destination_space_id, slug) — when destSpaceID is provided the
// lookup is scoped to that destination; without one the oldest matching
// route wins deterministically (same slug across destinations otherwise
// resolves arbitrarily). Public callers should filter to
// published+active; admin callers may fetch any row.
func (s *Store) GetBySlug(ctx context.Context, slug string, destSpaceID pgtype.UUID) (RouteRow, error) {
	q := gen.New(s.pool.Reader)

	if destSpaceID.Valid {
		row, err := q.GetVisaRouteBySlugDest(ctx, gen.GetVisaRouteBySlugDestParams{Slug: slug, DestSpace: destSpaceID})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return RouteRow{}, pgx.ErrNoRows
			}

			return RouteRow{}, fmt.Errorf("visaroutes: get by slug: %w", err)
		}

		return routeRowFromFields(row.ID, row.DestinationSpaceID, row.DestSpaceName, row.DestSpaceCode,
			row.VisaCategory, row.Name, row.Slug, row.EligibilitySummary, row.RequirementsJson,
			row.TypicalFeeUsd, row.PathToPr, row.RenewalTerms, row.Restrictions, row.GovSourceUrl,
			row.SourceUrlLastChecked, row.Status, row.IsActive, row.AiGenerated,
			row.AiModel, row.AiPromptHash, row.HitlReviewedBy, row.HitlReviewedAt,
			row.HitlReviewNotes, row.IsJapabotIndexed, row.GuideID,
			row.GuideTitle, row.GuideDeletedAt, row.GuideRawStatus, row.ChecklistGuideID,
			row.MedianDays, row.SampleCount, row.PeriodStart,
			row.HitlReviewerUsername, row.CreatedAt, row.UpdatedAt), nil
	}

	row, err := q.GetVisaRouteBySlugOnly(ctx, slug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RouteRow{}, pgx.ErrNoRows
		}

		return RouteRow{}, fmt.Errorf("visaroutes: get by slug: %w", err)
	}

	return routeRowFromFields(row.ID, row.DestinationSpaceID, row.DestSpaceName, row.DestSpaceCode,
		row.VisaCategory, row.Name, row.Slug, row.EligibilitySummary, row.RequirementsJson,
		row.TypicalFeeUsd, row.PathToPr, row.RenewalTerms, row.Restrictions, row.GovSourceUrl,
		row.SourceUrlLastChecked, row.Status, row.IsActive, row.AiGenerated,
		row.AiModel, row.AiPromptHash, row.HitlReviewedBy, row.HitlReviewedAt,
		row.HitlReviewNotes, row.IsJapabotIndexed, row.GuideID,
		row.GuideTitle, row.GuideDeletedAt, row.GuideRawStatus, row.ChecklistGuideID,
		row.MedianDays, row.SampleCount, row.PeriodStart,
		row.HitlReviewerUsername, row.CreatedAt, row.UpdatedAt), nil
}

// GetByIDs returns multiple visa routes by their primary keys (used by
// the compare endpoint). Missing IDs are silently omitted.
func (s *Store) GetByIDs(ctx context.Context, ids []pgtype.UUID) ([]RouteRow, error) {
	rows, err := gen.New(s.pool.Reader).GetVisaRoutesByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("visaroutes: get by ids: %w", err)
	}

	out := make([]RouteRow, 0, len(rows))
	for _, row := range rows {
		out = append(out,
			routeRowFromFields(row.ID, row.DestinationSpaceID, row.DestSpaceName, row.DestSpaceCode,
				row.VisaCategory, row.Name, row.Slug, row.EligibilitySummary, row.RequirementsJson,
				row.TypicalFeeUsd, row.PathToPr, row.RenewalTerms, row.Restrictions, row.GovSourceUrl,
				row.SourceUrlLastChecked, row.Status, row.IsActive, row.AiGenerated,
				row.AiModel, row.AiPromptHash, row.HitlReviewedBy, row.HitlReviewedAt,
				row.HitlReviewNotes, row.IsJapabotIndexed, row.GuideID,
				row.GuideTitle, row.GuideDeletedAt, row.GuideRawStatus, row.ChecklistGuideID,
				row.MedianDays, row.SampleCount, row.PeriodStart,
				row.HitlReviewerUsername, row.CreatedAt, row.UpdatedAt))
	}

	return out, nil
}

// AdminListFilter holds filter parameters for the admin list.
type AdminListFilter struct {
	DestinationSpaceID pgtype.UUID // optional
	Status             string      // optional
	IsActive           *bool       // optional
	VisaCategory       string      // optional
	Q                  string      // optional: search name
	Sort               string      // optional: sort column (name, visa_category, status, created_at, updated_at)
	Order              string      // optional: "asc" or "desc" (default desc)
	Limit              int32
	Offset             int32
}

// AdminList returns all visa routes (any status, active or inactive) for
// the admin management view.
func (s *Store) AdminList(ctx context.Context, f AdminListFilter) ([]RouteRow, int64, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	// Sort resolution exactly as the original whitelist: unknown keys fall
	// back to created_at DESC regardless of the requested direction.
	// IsActive nil means unfiltered — the tri-state rides the active_set
	// flag so filtering FOR is_active=false stays distinguishable.
	sortKey := "vr.created_at"
	sortDir := "desc"
	if col, ok := adminSortColumn(f.Sort); ok {
		sortKey = col
		if strings.EqualFold(f.Order, "asc") {
			sortDir = "asc"
		}
	}

	activeSet := f.IsActive != nil
	activeValue := false
	if activeSet {
		activeValue = *f.IsActive
	}

	q := f.Q
	if q != "" {
		q = "%" + q + "%"
	}

	params := gen.AdminListVisaRoutesParams{
		DestSpace:    f.DestinationSpaceID,
		Status:       f.Status,
		ActiveSet:    activeSet,
		ActiveValue:  activeValue,
		VisaCategory: f.VisaCategory,
		Q:            q,
		SortKey:      sortKey,
		SortDir:      sortDir,
		LimitRows:    limit,
		OffsetRows:   offset,
	}

	rows, err := gen.New(s.pool.Reader).AdminListVisaRoutes(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("visaroutes: admin list: %w", err)
	}

	out := make([]RouteRow, 0, len(rows))
	for _, row := range rows {
		out = append(out,
			routeRowFromFields(row.ID, row.DestinationSpaceID, row.DestSpaceName, row.DestSpaceCode,
				row.VisaCategory, row.Name, row.Slug, row.EligibilitySummary, row.RequirementsJson,
				row.TypicalFeeUsd, row.PathToPr, row.RenewalTerms, row.Restrictions, row.GovSourceUrl,
				row.SourceUrlLastChecked, row.Status, row.IsActive, row.AiGenerated,
				row.AiModel, row.AiPromptHash, row.HitlReviewedBy, row.HitlReviewedAt,
				row.HitlReviewNotes, row.IsJapabotIndexed, row.GuideID,
				row.GuideTitle, row.GuideDeletedAt, row.GuideRawStatus, row.ChecklistGuideID,
				row.MedianDays, row.SampleCount, row.PeriodStart,
				row.HitlReviewerUsername, row.CreatedAt, row.UpdatedAt))
	}

	countQ := f.Q
	if countQ != "" {
		countQ = "%" + countQ + "%"
	}

	total, err := gen.New(s.pool.Reader).CountAdminVisaRoutes(ctx, gen.CountAdminVisaRoutesParams{
		DestSpace:    params.DestSpace,
		Status:       params.Status,
		ActiveSet:    params.ActiveSet,
		ActiveValue:  params.ActiveValue,
		VisaCategory: params.VisaCategory,
		Q:            countQ,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("visaroutes: admin count: %w", err)
	}

	return out, total, nil
}

// CreateRoute holds the fields for inserting a new visa route.
type CreateRoute struct {
	DestinationSpaceID   pgtype.UUID
	VisaCategory         string
	Name                 string
	Slug                 string
	EligibilitySummary   *string
	RequirementsJSON     []byte
	TypicalFeeUSD        *float64
	PathToPR             *string
	RenewalTerms         *string
	Restrictions         *string
	GovSourceURL         string
	SourceURLLastChecked pgtype.Date
	Status               string
	IsActive             bool
	AIGenerated          bool
	AIModel              *string
	AIPromptHash         *string
	GuideID              pgtype.UUID // zero → NULL
}

// Create inserts a new visa route and returns the created row.
// V2: an omitted status defaults to draft (inactive) — publish is
// an explicit Approve transition, never a side effect of create.
func (s *Store) Create(ctx context.Context, input CreateRoute) (RouteRow, error) {
	status := input.Status
	if status == "" {
		status = StatusDraft
	}
	requirementsJSON := input.RequirementsJSON
	if requirementsJSON == nil {
		requirementsJSON = []byte("{}")
	}

	var row RouteRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		id, err := q.CreateVisaRoute(ctx, gen.CreateVisaRouteParams{
			DestinationSpaceID:   input.DestinationSpaceID,
			VisaCategory:         input.VisaCategory,
			Name:                 input.Name,
			Slug:                 input.Slug,
			EligibilitySummary:   input.EligibilitySummary,
			RequirementsJson:     requirementsJSON,
			TypicalFeeUsd:        floatPtrToNumeric(input.TypicalFeeUSD),
			PathToPr:             input.PathToPR,
			RenewalTerms:         input.RenewalTerms,
			Restrictions:         input.Restrictions,
			GovSourceUrl:         input.GovSourceURL,
			SourceUrlLastChecked: input.SourceURLLastChecked,
			Status:               status,
			IsActive:             input.IsActive,
			AiGenerated:          input.AIGenerated,
			AiModel:              input.AIModel,
			AiPromptHash:         input.AIPromptHash,
			GuideID:              input.GuideID,
		})
		if err != nil {
			if isDuplicateKey(err) {
				return ErrDuplicateSlug
			}

			return fmt.Errorf("visaroutes: create: %w", err)
		}

		row, err = getVisaRouteRow(ctx, q, id)
		return err
	})
	if err != nil {
		return RouteRow{}, err
	}

	return row, nil
}

// UpdateRoute holds the mutable fields for a PATCH update. Only non-nil
// fields are applied.
type UpdateRoute struct {
	DestinationSpaceID   *pgtype.UUID
	VisaCategory         *string
	Name                 *string
	Slug                 *string
	EligibilitySummary   *string
	RequirementsJSON     []byte
	TypicalFeeUSD        *float64
	PathToPR             *string
	RenewalTerms         *string
	Restrictions         *string
	GovSourceURL         *string
	SourceURLLastChecked *pgtype.Date
	Status               *string
	IsActive             *bool
	AIGenerated          *bool
	AIModel              *string
	AIPromptHash         *string
	GuideID              *pgtype.UUID // nil → unchanged; invalid UUID → NULL
}

// Update applies a partial update to a visa route and returns the
// updated row.
func (s *Store) Update(ctx context.Context, id pgtype.UUID, input UpdateRoute) (RouteRow, error) {
	if input.DestinationSpaceID == nil && input.VisaCategory == nil && input.Name == nil &&
		input.Slug == nil && input.EligibilitySummary == nil && input.RequirementsJSON == nil &&
		input.TypicalFeeUSD == nil && input.PathToPR == nil && input.RenewalTerms == nil &&
		input.Restrictions == nil && input.GovSourceURL == nil && input.SourceURLLastChecked == nil &&
		input.Status == nil && input.IsActive == nil && input.AIGenerated == nil &&
		input.AIModel == nil && input.AIPromptHash == nil && input.GuideID == nil {
		return s.GetByID(ctx, id)
	}

	var destSpace pgtype.UUID
	if input.DestinationSpaceID != nil {
		destSpace = *input.DestinationSpaceID
	}

	var lastChecked pgtype.Date
	if input.SourceURLLastChecked != nil {
		lastChecked = *input.SourceURLLastChecked
	}

	// guide_id tri-state: nil pointer → unchanged; invalid UUID → NULL
	// (unlink); valid UUID → set. The clear wins because the COALESCE arm
	// cannot encode it — same asymmetry as the city clear in housing.
	var guideID pgtype.UUID
	clearGuide := false
	if input.GuideID != nil {
		guideID = *input.GuideID
		clearGuide = !input.GuideID.Valid
	}

	var row RouteRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		cmd, err := q.UpdateVisaRoute(ctx, gen.UpdateVisaRouteParams{
			DestinationSpaceID:   destSpace,
			VisaCategory:         input.VisaCategory,
			Name:                 input.Name,
			Slug:                 input.Slug,
			EligibilitySummary:   input.EligibilitySummary,
			RequirementsJson:     input.RequirementsJSON,
			TypicalFeeUsd:        floatPtrToNumeric(input.TypicalFeeUSD),
			PathToPr:             input.PathToPR,
			RenewalTerms:         input.RenewalTerms,
			Restrictions:         input.Restrictions,
			GovSourceUrl:         input.GovSourceURL,
			SourceUrlLastChecked: lastChecked,
			Status:               input.Status,
			IsActive:             input.IsActive,
			AiGenerated:          input.AIGenerated,
			AiModel:              input.AIModel,
			AiPromptHash:         input.AIPromptHash,
			ClearGuideID:         clearGuide,
			GuideID:              guideID,
			ID:                   id,
		})
		if err != nil {
			if isDuplicateKey(err) {
				return ErrDuplicateSlug
			}

			return fmt.Errorf("visaroutes: update: %w", err)
		}

		if cmd == 0 {
			return pgx.ErrNoRows
		}

		row, err = getVisaRouteRow(ctx, q, id)
		return err
	})
	if err != nil {
		return RouteRow{}, err
	}

	return row, nil
}

// Approve sets the HITL review fields: hitl_reviewed_by, hitl_reviewed_at
// = now(), status = 'published', is_active = true, and optional review
// notes. Activating on approve is what actually publishes the route to
// the public surface (list filters on status + is_active) and flips the
// generated is_japabot_indexed column. Returns the updated row so the
// caller can return the full record per ADR-088.
func (s *Store) Approve(ctx context.Context, id, reviewerID pgtype.UUID, notes *string) (RouteRow, error) {
	cmd, err := gen.New(s.pool.Writer).ApproveVisaRoute(ctx, gen.ApproveVisaRouteParams{
		Reviewer: reviewerID,
		Notes:    notes,
		ID:       id,
	})
	if err != nil {
		return RouteRow{}, fmt.Errorf("visaroutes: approve: %w", err)
	}

	if cmd == 0 {
		return RouteRow{}, pgx.ErrNoRows
	}

	return s.GetByID(ctx, id)
}

// Deactivate soft-deletes a visa route by setting is_active = false.
func (s *Store) Deactivate(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).DeactivateVisaRoute(ctx, id)
	if err != nil {
		return fmt.Errorf("visaroutes: deactivate: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ResolveSpaceID resolves a ?dest=/?origin= query value to a space ID.
// Accepts a space UUID, a country geo_code ("CA", "NG"), or a space slug
// ("canada") so public callers can address a destination without first
// resolving space internals (geo-aware pattern — destination is the
// primary axis). Returns an invalid pgtype.UUID when raw is empty.
// ErrNoRows when the value matches nothing.
func (s *Store) ResolveSpaceID(ctx context.Context, raw string) (pgtype.UUID, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return pgtype.UUID{}, nil
	}

	var id pgtype.UUID
	if err := id.Scan(raw); err == nil && id.Valid {
		return id, nil
	}

	id, err := gen.New(s.pool.Reader).ResolveVisaSpaceID(ctx, raw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, pgx.ErrNoRows
		}

		return pgtype.UUID{}, fmt.Errorf("visaroutes: resolve space: %w", err)
	}

	return id, nil
}

// OriginTerms resolves an ?origin= country value to the terms matched
// against requirements_json eligible_* lists: the space geo_code and
// display name. Returns nil when the origin doesn't resolve — callers
// should then ignore the filter rather than match nothing.
func (s *Store) OriginTerms(ctx context.Context, raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}

	var id pgtype.UUID
	if err := id.Scan(raw); err == nil && id.Valid {
		row, err := gen.New(s.pool.Reader).VisaSpaceGeoAndName(ctx, id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, nil
			}

			return nil, fmt.Errorf("visaroutes: resolve origin: %w", err)
		}

		name := row.Name
		return originTerms(row.GeoCode, &name), nil
	}

	row, err := gen.New(s.pool.Reader).VisaSpaceTermsByRaw(ctx, raw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return []string{raw}, nil // unmatched — match the raw term only
		}

		return nil, fmt.Errorf("visaroutes: resolve origin: %w", err)
	}

	name := row.Name
	return originTerms(row.GeoCode, &name), nil
}

func originTerms(code, name *string) []string {
	terms := make([]string, 0, 2)
	if code != nil && *code != "" {
		terms = append(terms, *code)
	}

	if name != nil && *name != "" {
		if len(terms) == 0 || !strings.EqualFold(terms[0], *name) {
			terms = append(terms, *name)
		}
	}

	return terms
}

// adminSortColumn maps a user-supplied sort key to a qualified column
// expression. Returns false for unknown columns to prevent SQL injection
// via the sort query param (geo-aware-tool-pattern.md admin list pattern).
func adminSortColumn(key string) (string, bool) {
	switch strings.ToLower(key) {
	case "name":
		return "vr.name", true
	case "visa_category", "visacategory":
		return "vr.visa_category", true
	case "status":
		return "vr.status", true
	case "created_at", "createdat":
		return "vr.created_at", true
	case "updated_at", "updatedat":
		return "vr.updated_at", true
	case "destination_space_name", "destination":
		return "ds.name", true
	}

	return "", false
}
