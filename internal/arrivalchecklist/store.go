// Package arrivalchecklist implements the Arrival Checklist Generator
// (§92, ADR-100).
// // Arrival checklists are guides keyed by destination space + visa category
// + applicant type, each containing ordered items grouped by arrival
// phase (day_1_7, week_2_4, month_1_3, ongoing). Guides may be authored
// manually or generated as AI drafts by the Content Agent and reviewed
// via a human-in-the-loop approval step. The package provides public
// browse endpoints (selector + guide items) and admin CRUD/HITL
// endpoints. Platform scoping uses spaces(id); destination geo entities use
// spaces(id).
// // Ref: japaconnect-engineering/sections/92-arrival-checklist.md
// //	japaconnect-engineering/adr/ADR-100-arrival-checklist.md
package arrivalchecklist

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Applicant types (§92).
const (
	ApplicantIndividual = "individual"
	ApplicantCouple     = "couple"
	ApplicantFamily     = "family"
)

// Guide statuses (§92).
const (
	StatusDraft     = "draft"
	StatusAIDraft   = "ai_draft"
	StatusPending   = "pending"
	StatusPublished = "published"
	StatusRejected  = "rejected"
)

// Arrival phases (§92).
const (
	PhaseDay1To7   = "day_1_7"
	PhaseWeek2To4  = "week_2_4"
	PhaseMonth1To3 = "month_1_3"
	PhaseOngoing   = "ongoing"
)

// Store is the data-access layer for arrival_checklist_guides and
// arrival_checklist_items. It uses direct pgx queries because these are
// new tables without sqlc-generated queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates an arrival checklist store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// GetSpaceName returns the name of a space scoped by platform. It is used by
// the service to build human-readable, destination-specific web research
// queries. If the space is missing, not valid, or soft-deleted, it returns an
// empty string with no error.
func guideRowFromGen(id, destinationSpaceID pgtype.UUID, destSpaceName, destSpaceCode *string,
	visaCategory *string, applicantType string, version int32, status string, isActive, aiGenerated bool,
	aiModel, aiPromptHash *string, hitlReviewedBy pgtype.UUID, hitlReviewedName *string,
	hitlReviewedAt pgtype.Timestamptz, hitlReviewNotes *string, isJapabotIndexed bool,
	createdAt, updatedAt pgtype.Timestamptz) GuideRow {
	return GuideRow{
		ID: id, DestinationSpaceID: destinationSpaceID, DestSpaceName: destSpaceName,
		DestSpaceCode: destSpaceCode, VisaCategory: visaCategory, ApplicantType: applicantType,
		Version: version, Status: status, IsActive: isActive, AIGenerated: aiGenerated,
		AIModel: aiModel, AIPromptHash: aiPromptHash, HITLReviewedBy: hitlReviewedBy,
		HITLReviewedByName: hitlReviewedName, HITLReviewedAt: hitlReviewedAt, HITLReviewNotes: hitlReviewNotes,
		IsJapabotIndexed: isJapabotIndexed, CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
}

func (s *Store) GetSpaceName(ctx context.Context, spaceID pgtype.UUID) (string, error) {
	if !spaceID.Valid {
		return "", nil
	}

	name, err := gen.New(s.pool.Reader).ArrivalSpaceName(ctx, spaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}

		return "", fmt.Errorf("arrivalchecklist: space name: %w", err)
	}

	return name, nil
}

// GuideRow holds a single arrival_checklist_guides row, joined to spaces
// for the destination name and to users for the HITL reviewer name.
type GuideRow struct {
	ID                 pgtype.UUID
	DestinationSpaceID pgtype.UUID
	DestSpaceName      *string
	DestSpaceCode      *string
	VisaCategory       *string
	ApplicantType      string
	Version            int32
	Status             string
	IsActive           bool
	AIGenerated        bool
	AIModel            *string
	AIPromptHash       *string
	HITLReviewedBy     pgtype.UUID
	HITLReviewedByName *string
	HITLReviewedAt     pgtype.Timestamptz
	HITLReviewNotes    *string
	IsJapabotIndexed   bool
	CreatedAt          pgtype.Timestamptz
	UpdatedAt          pgtype.Timestamptz
}

// ItemRow holds a single arrival_checklist_items row.
type ItemRow struct {
	ID                    pgtype.UUID
	GuideID               pgtype.UUID
	Phase                 string
	Title                 string
	Description           *string
	OfficialLink          *string
	OriginCountryModifier []byte // JSONB
	SortOrder             int32
	IsFlagged             bool
	CreatedAt             pgtype.Timestamptz
}

// SelectorRow is a distinct destination_space_id + visa_category
// combination returned by ListSelectors. Includes GuideID — the first
// published guide for the combo — so the frontend can fetch items without
// a separate list-guides call.
type SelectorRow struct {
	DestinationSpaceID pgtype.UUID
	DestSpaceName      *string
	DestSpaceCode      *string
	VisaCategory       *string
	GuideCount         int64
	GuideID            pgtype.UUID
}

// ListGuidesFilter holds the filter parameters for listing guides.
type ListGuidesFilter struct {
	DestinationSpaceID pgtype.UUID // optional
	VisaCategory       string      // optional; "_all" sentinel handled by caller
	ApplicantType      string      // optional
	Status             string      // optional; empty = no status filter (admin sees all).
	// PublicOnly, when true, forces status='published' regardless of Status.
	// Used by the public selector/guide endpoints; the admin list sets it
	// false so the HITL queue can see draft/ai_draft/pending/rejected rows.
	PublicOnly  bool
	IsActive    *bool  // optional
	AIGenerated *bool  // optional
	Q           string // optional search on destination name
	Sort        string // optional: created_at|updated_at|status|destination (default updated_at)
	Order       string // optional: asc|desc (default desc)
	Limit       int32
	Offset      int32
}

// allowedSortColumns maps the frontend sort keys to qualified SQL columns.
var allowedSortColumns = map[string]string{
	"created_at":  "g.created_at",
	"updated_at":  "g.updated_at",
	"status":      "g.status",
	"destination": "sp.name",
	"version":     "g.version",
}

// ListGuides returns a paginated, filtered list of arrival checklist
// guides. The query joins spaces (destination) and users (HITL reviewer).
func (s *Store) ListGuides(ctx context.Context, f ListGuidesFilter) ([]GuideRow, int64, error) {
	// Sort resolution exactly as the original: whitelist keys pass through,
	// unknown keys fall back to updated_at; direction clamps to desc unless
	// explicitly asc.
	armKey := "updated_at"
	if _, ok := allowedSortColumns[f.Sort]; ok {
		armKey = f.Sort
	}

	sortDir := "desc"
	if strings.EqualFold(f.Order, "asc") {
		sortDir = "asc"
	}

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

	activeSet := f.IsActive != nil
	activeValue := false
	if activeSet {
		activeValue = *f.IsActive
	}
	aiSet := f.AIGenerated != nil
	aiValue := false
	if aiSet {
		aiValue = *f.AIGenerated
	}

	q := ""
	if f.Q != "" {
		q = "%" + f.Q + "%"
	}

	params := gen.ListArrivalGuidesParams{
		Status:        f.Status,
		PublicOnly:    f.PublicOnly,
		DestSpace:     f.DestinationSpaceID,
		VisaCategory:  f.VisaCategory,
		ApplicantType: f.ApplicantType,
		ActiveSet:     activeSet,
		ActiveValue:   activeValue,
		AiSet:         aiSet,
		AiValue:       aiValue,
		Q:             q,
		SortKey:       armKey,
		SortDir:       sortDir,
		LimitRows:     limit,
		OffsetRows:    offset,
	}

	rows, err := gen.New(s.pool.Reader).ListArrivalGuides(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("arrivalchecklist: list guides: %w", err)
	}

	out := make([]GuideRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, guideRowFromGen(row.ID, row.DestinationSpaceID, row.DestSpaceName, row.DestSpaceCode,
			row.VisaCategory, row.ApplicantType, row.Version, row.Status, row.IsActive,
			row.AiGenerated, row.AiModel, row.AiPromptHash, row.HitlReviewedBy, row.HitlReviewedName,
			row.HitlReviewedAt, row.HitlReviewNotes, row.IsJapabotIndexed, row.CreatedAt, row.UpdatedAt))
	}

	total, err := gen.New(s.pool.Reader).CountArrivalGuides(ctx, gen.CountArrivalGuidesParams{
		Status:        params.Status,
		PublicOnly:    params.PublicOnly,
		DestSpace:     params.DestSpace,
		VisaCategory:  params.VisaCategory,
		ApplicantType: params.ApplicantType,
		ActiveSet:     params.ActiveSet,
		ActiveValue:   params.ActiveValue,
		AiSet:         params.AiSet,
		AiValue:       params.AiValue,
		Q:             params.Q,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("arrivalchecklist: count guides: %w", err)
	}

	return out, total, nil
}

// GetGuideByID returns a single guide by its id, scoped to .
// Returns guides of ANY status — use only from admin contexts. For
// public/user-facing endpoints use GetPublishedGuideByID instead.
func (s *Store) GetGuideByID(ctx context.Context, id pgtype.UUID) (GuideRow, error) {
	return getGuideRowQ(ctx, gen.New(s.pool.Reader), id)
}

// getGuideRowQ loads the guide through any querier so write paths can
// reload inside the write transaction — a post-commit reload can error
// (or miss the row under replica lag) after the write committed.
func getGuideRowQ(ctx context.Context, q *gen.Queries, id pgtype.UUID) (GuideRow, error) {
	row, err := q.GetArrivalGuideByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return GuideRow{}, pgx.ErrNoRows
		}

		return GuideRow{}, fmt.Errorf("arrivalchecklist: get guide by id: %w", err)
	}

	return guideRowFromGen(row.ID, row.DestinationSpaceID, row.DestSpaceName, row.DestSpaceCode,
		row.VisaCategory, row.ApplicantType, row.Version, row.Status, row.IsActive,
		row.AiGenerated, row.AiModel, row.AiPromptHash, row.HitlReviewedBy, row.HitlReviewedName,
		row.HitlReviewedAt, row.HitlReviewNotes, row.IsJapabotIndexed, row.CreatedAt, row.UpdatedAt), nil
}

// GetPublishedGuideByID returns a single published, active guide by its id,
// scoped to . Use this for all public/user-facing endpoints —
// draft/ai_draft/pending/rejected guides must never be visible to
// non-admin callers (§92, ADR-088 HITL gate).
func (s *Store) GetPublishedGuideByID(ctx context.Context, id pgtype.UUID) (GuideRow, error) {
	row, err := gen.New(s.pool.Reader).GetPublishedArrivalGuideByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return GuideRow{}, pgx.ErrNoRows
		}

		return GuideRow{}, fmt.Errorf("arrivalchecklist: get guide by id: %w", err)
	}

	return guideRowFromGen(row.ID, row.DestinationSpaceID, row.DestSpaceName, row.DestSpaceCode,
		row.VisaCategory, row.ApplicantType, row.Version, row.Status, row.IsActive,
		row.AiGenerated, row.AiModel, row.AiPromptHash, row.HitlReviewedBy, row.HitlReviewedName,
		row.HitlReviewedAt, row.HitlReviewNotes, row.IsJapabotIndexed, row.CreatedAt, row.UpdatedAt), nil
}

// GetGuideItems returns all items for a published guide, ordered by
// sort_order. Only published+active guides expose items publicly (§92).
func (s *Store) GetGuideItems(ctx context.Context, guideID pgtype.UUID) ([]ItemRow, error) {
	rows, err := gen.New(s.pool.Reader).GetArrivalGuideItems(ctx, guideID)
	if err != nil {
		return nil, fmt.Errorf("arrivalchecklist: get guide items: %w", err)
	}

	out := make([]ItemRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, ItemRow{
			ID: row.ID, GuideID: row.GuideID, Phase: row.Phase, Title: row.Title,
			Description: row.Description, OfficialLink: row.OfficialLink,
			OriginCountryModifier: row.OriginCountryModifier, SortOrder: row.SortOrder,
			IsFlagged: row.IsFlagged, CreatedAt: row.CreatedAt,
		})
	}

	return out, nil
}

// CreateGuideInput is the set of fields for inserting a new guide.
type CreateGuideInput struct {
	DestinationSpaceID pgtype.UUID
	VisaCategory       *string
	ApplicantType      string
	Version            int32
	Status             string
	IsActive           bool
	AIGenerated        bool
	AIModel            *string
	AIPromptHash       *string
	IsJapabotIndexed   bool
}

// CreateGuide inserts a new arrival_checklist_guides row and returns the
// created row.
func (s *Store) CreateGuide(ctx context.Context, in CreateGuideInput) (GuideRow, error) {
	if in.ApplicantType == "" {
		in.ApplicantType = ApplicantIndividual
	}
	if in.Version <= 0 {
		in.Version = 1
	}
	if in.Status == "" {
		in.Status = StatusPublished
	}

	var guide GuideRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		row, err := q.CreateArrivalGuide(ctx, gen.CreateArrivalGuideParams{
			DestinationSpaceID: in.DestinationSpaceID,
			VisaCategory:       in.VisaCategory,
			ApplicantType:      in.ApplicantType,
			Version:            in.Version,
			Status:             in.Status,
			IsActive:           in.IsActive,
			AiGenerated:        in.AIGenerated,
			AiModel:            in.AIModel,
			AiPromptHash:       in.AIPromptHash,
			IsJapabotIndexed:   in.IsJapabotIndexed,
		})
		if err != nil {
			return fmt.Errorf("arrivalchecklist: create guide: %w", err)
		}

		guide, err = getGuideRowQ(ctx, q, row.ID)
		return err
	})
	if err != nil {
		return GuideRow{}, err
	}

	return guide, nil
}

// CreateItemInput holds the fields for a single arrival_checklist_items row.
type CreateItemInput struct {
	GuideID               pgtype.UUID
	Phase                 string
	Title                 string
	Description           *string
	OfficialLink          *string
	OriginCountryModifier []byte // JSONB
	SortOrder             int32
	IsFlagged             bool
}

// CreateItems batch-inserts arrival_checklist_items rows for a guide.
// Called after GenerateGuide creates the parent guide row with AI-generated
// checklist items parsed from the AI Gateway response.
func (s *Store) CreateItems(ctx context.Context, items []CreateItemInput) error {
	if len(items) == 0 {
		return nil
	}

	for i, item := range items {
		if err := gen.New(s.pool.Writer).CreateArrivalGuideItem(ctx, gen.CreateArrivalGuideItemParams{
			GuideID:               item.GuideID,
			Phase:                 item.Phase,
			Title:                 item.Title,
			Description:           item.Description,
			OfficialLink:          item.OfficialLink,
			OriginCountryModifier: item.OriginCountryModifier,
			SortOrder:             item.SortOrder,
			IsFlagged:             item.IsFlagged,
		}); err != nil {
			return fmt.Errorf("arrivalchecklist: create item %d: %w", i, err)
		}
	}

	return nil
}

// UpdateGuideInput holds the mutable fields for a guide update. Only
// non-nil fields are applied.
type UpdateGuideInput struct {
	DestinationSpaceID *pgtype.UUID
	VisaCategory       *string
	ApplicantType      *string
	Version            *int32
	Status             *string
	IsActive           *bool
	IsJapabotIndexed   *bool
	HITLReviewNotes    *string
}

// UpdateGuide updates mutable fields on a guide, scoped to .
func (s *Store) UpdateGuide(ctx context.Context, id pgtype.UUID, in UpdateGuideInput) (GuideRow, error) {
	if in.DestinationSpaceID == nil && in.VisaCategory == nil && in.ApplicantType == nil &&
		in.Version == nil && in.Status == nil && in.IsActive == nil &&
		in.IsJapabotIndexed == nil && in.HITLReviewNotes == nil {
		return s.GetGuideByID(ctx, id)
	}

	var destSpace pgtype.UUID
	if in.DestinationSpaceID != nil {
		destSpace = *in.DestinationSpaceID
	}

	var guide GuideRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		cmd, err := q.UpdateArrivalGuide(ctx, gen.UpdateArrivalGuideParams{
			DestinationSpaceID: destSpace,
			VisaCategory:       in.VisaCategory,
			ApplicantType:      in.ApplicantType,
			Version:            in.Version,
			Status:             in.Status,
			IsActive:           in.IsActive,
			IsJapabotIndexed:   in.IsJapabotIndexed,
			HitlReviewNotes:    in.HITLReviewNotes,
			ID:                 id,
		})
		if err != nil {
			return fmt.Errorf("arrivalchecklist: update guide: %w", err)
		}

		if cmd == 0 {
			return pgx.ErrNoRows
		}

		guide, err = getGuideRowQ(ctx, q, id)
		return err
	})
	if err != nil {
		return GuideRow{}, err
	}

	return guide, nil
}

// DeleteGuide deletes an arrival_checklist_guides row and its associated
// items (ON DELETE CASCADE) by id, scoped to .
func (s *Store) DeleteGuide(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).DeleteArrivalGuide(ctx, id)
	if err != nil {
		return fmt.Errorf("arrivalchecklist: delete guide: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ApproveGuide performs the human-in-the-loop approval: sets
// hitl_reviewed_by, hitl_reviewed_at = now(), status = 'published', and
// optionally records review notes. Scoped to .
func (s *Store) ApproveGuide(ctx context.Context, id, reviewerID pgtype.UUID, notes *string) (GuideRow, error) {
	var guide GuideRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		cmd, err := q.ApproveArrivalGuide(ctx, gen.ApproveArrivalGuideParams{
			Reviewer: reviewerID,
			Notes:    notes,
			ID:       id,
		})
		if err != nil {
			return fmt.Errorf("arrivalchecklist: approve guide: %w", err)
		}

		if cmd == 0 {
			return pgx.ErrNoRows
		}

		guide, err = getGuideRowQ(ctx, q, id)
		return err
	})
	if err != nil {
		return GuideRow{}, err
	}

	return guide, nil
}

// UserChecklistRow is a user's saved arrival checklist with progress summary.
// Returned by ListUserChecklists for GET /me/arrival-checklists.
type UserChecklistRow struct {
	GuideID         pgtype.UUID
	DestSpaceName   *string
	DestSpaceCode   *string
	VisaCategory    *string
	ApplicantType   string
	TotalItems      int64
	CompletedItems  int64
	FirstProgressAt pgtype.Timestamptz
	LastProgressAt  pgtype.Timestamptz
}

// ListUserChecklists returns the distinct arrival checklist guides a user has
// progress on, with item counts and completion counts. Uses checklist_progress
// with list_type = 'arrival' (migration 000381).
func (s *Store) ListUserChecklists(ctx context.Context, userID pgtype.UUID) ([]UserChecklistRow, error) {
	rows, err := gen.New(s.pool.Reader).ListArrivalUserChecklists(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("arrivalchecklist: list user checklists: %w", err)
	}

	out := make([]UserChecklistRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, UserChecklistRow{
			GuideID: row.ID, DestSpaceName: row.DestSpaceName, DestSpaceCode: row.DestSpaceCode,
			VisaCategory: row.VisaCategory, ApplicantType: row.ApplicantType,
			TotalItems: row.TotalItems, CompletedItems: row.CompletedItems,
			FirstProgressAt: row.FirstProgressAt, LastProgressAt: row.LastProgressAt,
		})
	}

	return out, nil
}

// UserChecklistDetailRow is a single item in a user's saved arrival checklist,
// with the user's progress state merged in.
type UserChecklistDetailRow struct {
	ID           pgtype.UUID
	GuideID      pgtype.UUID
	Phase        string
	Title        string
	Description  *string
	OfficialLink *string
	SortOrder    int32
	IsFlagged    bool
	Completed    bool
	CompletedAt  pgtype.Timestamptz
	Notes        *string
}

// GetUserChecklistItems returns all items for a guide with the user's progress
// merged in (left join on checklist_progress with list_type = 'arrival').
func (s *Store) GetUserChecklistItems(ctx context.Context, userID, guideID pgtype.UUID) ([]UserChecklistDetailRow, error) {
	rows, err := gen.New(s.pool.Reader).GetArrivalUserChecklistItems(ctx, gen.GetArrivalUserChecklistItemsParams{
		UserID:  userID,
		GuideID: guideID,
	})
	if err != nil {
		return nil, fmt.Errorf("arrivalchecklist: get user checklist items: %w", err)
	}

	out := make([]UserChecklistDetailRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, UserChecklistDetailRow{
			ID: row.ID, GuideID: row.GuideID, Phase: row.Phase, Title: row.Title,
			Description: row.Description, OfficialLink: row.OfficialLink,
			SortOrder: row.SortOrder, IsFlagged: row.IsFlagged,
			Completed: row.Completed, CompletedAt: row.CompletedAt, Notes: row.Notes,
		})
	}

	return out, nil
}

// StartChecklist creates an initial progress row for a guide, marking the
// user as having "started" the checklist. Idempotent — if a progress row
// already exists for this user+guide (any item), it does nothing.
// Returns the guide DTO so the frontend can render items immediately.
func (s *Store) StartChecklist(ctx context.Context, userID, guideID pgtype.UUID) error {
	// Insert a progress row for the first item of the guide (if any items
	// exist), so the user's checklist appears in ListUserChecklists. Uses
	// ON CONFLICT DO NOTHING for idempotency.
	if err := gen.New(s.pool.Writer).StartArrivalChecklist(ctx, gen.StartArrivalChecklistParams{
		UserID:  userID,
		GuideID: guideID,
	}); err != nil {
		return fmt.Errorf("arrivalchecklist: start checklist: %w", err)
	}

	return nil
}

// TickItem marks a single arrival checklist item complete/incomplete with an
// optional note. Uses checklist_progress with list_type = 'arrival'. The
// item_key is the arrival_checklist_items.id (UUID as text).
func (s *Store) TickItem(ctx context.Context, userID, guideID pgtype.UUID, itemID string, completed bool, notes *string) error {
	var completedAt pgtype.Timestamptz
	if completed {
		completedAt = pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true}
	}

	if err := gen.New(s.pool.Writer).TickArrivalItem(ctx, gen.TickArrivalItemParams{
		UserID:      userID,
		GuideID:     guideID,
		ItemKey:     itemID,
		Completed:   completed,
		CompletedAt: completedAt,
		Notes:       notes,
	}); err != nil {
		return fmt.Errorf("arrivalchecklist: tick item: %w", err)
	}

	return nil
}

// ListSelectors returns distinct destination_space_id + visa_category
// combinations that have at least one active published guide, for the
// public selector endpoint.
func (s *Store) ListSelectors(ctx context.Context) ([]SelectorRow, error) {
	rows, err := gen.New(s.pool.Reader).ListArrivalSelectors(ctx)
	if err != nil {
		return nil, fmt.Errorf("arrivalchecklist: list selectors: %w", err)
	}

	out := make([]SelectorRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, SelectorRow{
			DestinationSpaceID: row.DestinationSpaceID, DestSpaceName: row.DestSpaceName,
			DestSpaceCode: row.DestSpaceCode, VisaCategory: row.VisaCategory,
			GuideCount: row.GuideCount, GuideID: row.GuideID,
		})
	}

	return out, nil
}
