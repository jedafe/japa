// Package credentialchecker implements the Professional Credential
// Recognition Checker (§94, ADR-102).
// // The package provides credential pathway lookup, community note
// submission, and admin HITL review workflow for professional credential
// recognition pathways between jurisdictions. Pathways describe how a
// credential earned in one space (issuing jurisdiction) maps to another
// (destination jurisdiction) for a given profession, including the
// regulatory body, pathway type (direct recognition, bridging exam,
// supervised practice, or full requalification), timeline and cost
// estimates, and official application URLs. Community notes let members
// share lived experience alongside the official pathway data.
// // Ref: japaconnect-engineering/sections/94-professional-credential-checker.md
// //	japaconnect-engineering/adr/ADR-102-credential-checker.md
package credentialchecker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/guideprop"
	"github.com/jedafe/japa/internal/repeater"
)

// Profession categories (§94).
const (
	CategoryMedical     = "medical"
	CategoryEngineering = "engineering"
	CategoryLegal       = "legal"
	CategoryFinance     = "finance"
	CategoryEducation   = "education"
	CategoryOther       = "other"
)

// Pathway types (§94).
const (
	PathwayDirect              = "direct"
	PathwayBridgingExam        = "bridging_exam"
	PathwaySupervisedPractice  = "supervised_practice"
	PathwayFullRequalification = "full_requalification"
)

// Pathway statuses.
const (
	StatusDraft     = "draft"
	StatusAIDraft   = "ai_draft"
	StatusPending   = "pending"
	StatusPublished = "published"
	StatusRejected  = "rejected"
)

// Store is the data-access layer for credential_professions,
// credential_pathways, and credential_community_notes. It uses direct
// pgx queries because these are new tables without sqlc-generated
// queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a credential checker store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// ProfessionRow is a single credential_professions row.
type ProfessionRow struct {
	ID       pgtype.UUID
	Slug     string
	Name     string
	Category *string
}

// PathwayRow is the joined result of credential_pathways +
// credential_professions + spaces (issuing + destination), returned by
// list and get-by-id queries.
type PathwayRow struct {
	ID pgtype.UUID

	ProfessionID           pgtype.UUID
	ProfessionSlug         string
	ProfessionName         string
	ProfessionCategory     *string
	IssuingSpaceID         pgtype.UUID
	IssuingSpaceName       *string
	IssuingSpaceCode       *string
	DestinationSpaceID     pgtype.UUID
	DestinationSpaceName   *string
	DestinationSpaceCode   *string
	RegulatoryBody         string
	RegulatoryBodyURL      *string
	PathwayType            string
	TimelineEstimate       *string
	CostEstimateUSD        *string
	PathwayDescription     string
	PathwaySteps           json.RawMessage
	OfficialApplicationURL *string
	SourceURLLastChecked   pgtype.Date
	Status                 string
	IsActive               bool
	AIGenerated            bool
	AIModel                *string
	AIPromptHash           *string
	HITLReviewedBy         pgtype.UUID
	HITLReviewedByName     *string
	HITLReviewedAt         pgtype.Timestamptz
	HITLReviewNotes        *string
	IsJapabotIndexed       bool
	CreatedAt              pgtype.Timestamptz
	UpdatedAt              pgtype.Timestamptz
}

// CommunityNoteRow is a single credential_community_notes row joined
// with the submitting user's display name.
// ProfessionName/DestinationSpaceName are populated only on the admin
// moderation list so reviewers see pathway context without a second query.
type CommunityNoteRow struct {
	ID                   pgtype.UUID
	PathwayID            pgtype.UUID
	UserID               pgtype.UUID
	UserName             *string
	UserVerified         *bool
	UserVerificationType *string
	Note                 string
	Upvotes              int32
	Status               string
	CreatedAt            pgtype.Timestamptz
	ProfessionName       *string
	DestinationSpaceName *string
}

// CreatePathwayInput holds the fields for inserting a new pathway.
type CreatePathwayInput struct {
	ProfessionID           pgtype.UUID
	IssuingSpaceID         pgtype.UUID
	DestinationSpaceID     pgtype.UUID
	RegulatoryBody         string
	RegulatoryBodyURL      *string
	PathwayType            string
	TimelineEstimate       *string
	CostEstimateUSD        *string
	PathwayDescription     string
	PathwaySteps           json.RawMessage
	OfficialApplicationURL *string
	SourceURLLastChecked   pgtype.Date
	Status                 string
	IsActive               bool
	AIGenerated            bool
	AIModel                *string
	AIPromptHash           *string
	// GuideID carries the editorial-guide cross-link (§94 — the contents
	// row that provisioned or claimed this pathway); NULL for tool-authored
	// rows.
	GuideID pgtype.UUID
}

// UpdatePathwayInput holds the mutable fields for a pathway update. Only
// non-nil pointers are applied. is_japabot_indexed is intentionally absent
// — it is a GENERATED ALWAYS AS column computed from status + is_active.
type UpdatePathwayInput struct {
	ProfessionID           *pgtype.UUID
	IssuingSpaceID         *pgtype.UUID
	ClearIssuingSpaceID    bool
	DestinationSpaceID     *pgtype.UUID
	RegulatoryBody         *string
	RegulatoryBodyURL      *string
	PathwayType            *string
	TimelineEstimate       *string
	CostEstimateUSD        *string
	PathwayDescription     *string
	PathwaySteps           *json.RawMessage
	OfficialApplicationURL *string
	SourceURLLastChecked   *pgtype.Date
	Status                 *string
	IsActive               *bool
}

// ListProfessions returns all credential_professions rows ordered by name.
func isJapabotIndexed(v *bool) bool {
	return v != nil && *v
}

func pathwayRowFromGen(id, professionID pgtype.UUID, professionSlug, professionName string, professionCategory *string,
	issuingSpaceID pgtype.UUID, issuingSpaceName, issuingSpaceCode *string,
	destinationSpaceID pgtype.UUID, destinationSpaceName, destinationSpaceCode *string,
	regulatoryBody string, regulatoryBodyURL *string, pathwayType string,
	timelineEstimate, costEstimateUSD *string, pathwayDescription string, pathwaySteps json.RawMessage,
	officialApplicationURL *string, sourceURLLastChecked pgtype.Date,
	status string, isActive, aiGenerated bool, aiModel, aiPromptHash *string,
	hitlReviewedBy pgtype.UUID, hitlReviewedAt pgtype.Timestamptz, hitlReviewNotes *string,
	isJapabotIndexed bool, createdAt, updatedAt pgtype.Timestamptz, hitlReviewedByName *string) PathwayRow {
	return PathwayRow{
		ID: id, ProfessionID: professionID,
		ProfessionSlug: professionSlug, ProfessionName: professionName, ProfessionCategory: professionCategory,
		IssuingSpaceID: issuingSpaceID, IssuingSpaceName: issuingSpaceName, IssuingSpaceCode: issuingSpaceCode,
		DestinationSpaceID: destinationSpaceID, DestinationSpaceName: destinationSpaceName, DestinationSpaceCode: destinationSpaceCode,
		RegulatoryBody: regulatoryBody, RegulatoryBodyURL: regulatoryBodyURL, PathwayType: pathwayType,
		TimelineEstimate: timelineEstimate, CostEstimateUSD: costEstimateUSD, PathwayDescription: pathwayDescription,
		PathwaySteps:           pathwaySteps,
		OfficialApplicationURL: officialApplicationURL, SourceURLLastChecked: sourceURLLastChecked,
		Status: status, IsActive: isActive, AIGenerated: aiGenerated, AIModel: aiModel, AIPromptHash: aiPromptHash,
		HITLReviewedBy: hitlReviewedBy, HITLReviewedAt: hitlReviewedAt, HITLReviewNotes: hitlReviewNotes,
		IsJapabotIndexed: isJapabotIndexed, CreatedAt: createdAt, UpdatedAt: updatedAt,
		HITLReviewedByName: hitlReviewedByName,
	}
}

func noteRowFromGen(id, pathwayID, userID pgtype.UUID, userName *string, userVerified *bool,
	userVerificationType *string, note string, upvotes int32, status string,
	createdAt pgtype.Timestamptz, professionName, destinationSpaceName *string) CommunityNoteRow {
	return CommunityNoteRow{
		ID: id, PathwayID: pathwayID, UserID: userID, UserName: userName,
		UserVerified: userVerified, UserVerificationType: userVerificationType,
		Note: note, Upvotes: upvotes, Status: status, CreatedAt: createdAt,
		ProfessionName: professionName, DestinationSpaceName: destinationSpaceName,
	}
}

func (s *Store) ListProfessions(ctx context.Context) ([]ProfessionRow, error) {
	rows, err := gen.New(s.pool.Reader).ListCredentialProfessions(ctx)
	if err != nil {
		return nil, fmt.Errorf("credentialchecker: list professions: %w", err)
	}

	out := make([]ProfessionRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, ProfessionRow{ID: row.ID, Slug: row.Slug, Name: row.Name, Category: row.Category})
	}

	return out, nil
}

// GetProfessionByID returns a single profession by ID. Used by
// GeneratePathwayDraft to build the AI generation prompt.
func (s *Store) GetProfessionByID(ctx context.Context, id pgtype.UUID) (ProfessionRow, error) {
	row, err := gen.New(s.pool.Reader).GetCredentialProfessionByID(ctx, id)
	if err != nil {
		return ProfessionRow{}, fmt.Errorf("credentialchecker: get profession by id: %w", err)
	}

	return ProfessionRow{ID: row.ID, Slug: row.Slug, Name: row.Name, Category: row.Category}, nil
}

// GetProfessionBySlug returns a single profession by slug. Used by the
// Studio routing adapter to resolve a profession from the job's
// guide_category or topic_prompt.
func (s *Store) GetProfessionBySlug(ctx context.Context, slug string) (ProfessionRow, error) {
	row, err := gen.New(s.pool.Reader).GetCredentialProfessionBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProfessionRow{}, pgx.ErrNoRows
		}

		return ProfessionRow{}, fmt.Errorf("credentialchecker: get profession by slug: %w", err)
	}

	return ProfessionRow{ID: row.ID, Slug: row.Slug, Name: row.Name, Category: row.Category}, nil
}

// SpaceNameRow holds the name of a single space, used by GeneratePathwayDraft
// to build the AI generation prompt.
type SpaceNameRow struct {
	ID   pgtype.UUID
	Name string
}

// GetSpaceNames returns the names of the issuing and destination spaces
// for the given IDs. Used by GeneratePathwayDraft to build the AI prompt.
func (s *Store) GetSpaceNames(ctx context.Context, issuingSpaceID, destSpaceID pgtype.UUID) (issuingName, destName string, err error) {
	ids := []pgtype.UUID{issuingSpaceID, destSpaceID}

	rows, err := gen.New(s.pool.Reader).GetSpaceNamesByIDs(ctx, ids)
	if err != nil {
		return "", "", fmt.Errorf("credentialchecker: get space names: %w", err)
	}

	for _, r := range rows {
		if r.ID == issuingSpaceID {
			issuingName = r.Name
		}

		if r.ID == destSpaceID {
			destName = r.Name
		}
	}

	return issuingName, destName, nil
}

// ListPathwaysFilter holds the filter parameters for listing pathways.
type ListPathwaysFilter struct {
	DestinationSpaceID pgtype.UUID // optional
	ProfessionID       pgtype.UUID // optional (Valid = false → no filter)
	IssuingSpaceID     pgtype.UUID // optional
	Status             string      // default: published
	IsActive           *bool       // default: true
	// IncludeInactive bypasses the is_active default for admin callers —
	// AI drafts are created with is_active=false and must stay visible in
	// the review queue.
	IncludeInactive bool
	// AllStatuses bypasses the status='published' default for admin
	// callers — the review queue must see drafts and pending rows.
	AllStatuses bool
	Q           string // optional ILIKE on profession name / regulatory body
	Sort        string // "key:dir" — admin list; whitelist only
	Limit       int32
	Offset      int32
}

// ListPathways returns a paginated, filtered list of credential pathways.
// The query joins credential_pathways + credential_professions + spaces
// (issuing + destination).
func (s *Store) ListPathways(ctx context.Context, f ListPathwaysFilter) ([]PathwayRow, int64, error) {
	// Sort whitelist: the key must exist in pathwaySortColumns — anything
	// else falls back to the default updated_at ordering inside the static
	// query (empty key hits the default CASE arm).
	sortKey, sortDir := "", ""
	if key, dir, ok := parsePathwaySort(f.Sort); ok {
		sortKey = key
		sortDir = dir
	}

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

	rows, err := gen.New(s.pool.Reader).ListCredentialPathways(ctx, gen.ListCredentialPathwaysParams{
		Status:          f.Status,
		AllStatuses:     f.AllStatuses,
		IsActive:        f.IsActive,
		IncludeInactive: f.IncludeInactive,
		DestSpace:       f.DestinationSpaceID,
		IssuingSpace:    f.IssuingSpaceID,
		Profession:      f.ProfessionID,
		Q:               f.Q,
		SortKey:         sortKey,
		SortDir:         sortDir,
		LimitRows:       limit,
		OffsetRows:      offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("credentialchecker: list pathways: %w", err)
	}

	out := make([]PathwayRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, pathwayRowFromGen(
			row.ID, row.ProfessionID, row.ProfessionSlug, row.ProfessionName, row.ProfessionCategory,
			row.IssuingSpaceID, row.IssuingSpaceName, row.IssuingSpaceCode,
			row.DestinationSpaceID, row.DestinationSpaceName, row.DestinationSpaceCode,
			row.RegulatoryBody, row.RegulatoryBodyUrl, row.PathwayType,
			row.TimelineEstimate, row.CostEstimateUsd, row.PathwayDescription, row.PathwaySteps,
			row.OfficialApplicationUrl, row.SourceUrlLastChecked,
			row.Status, row.IsActive, row.AiGenerated, row.AiModel, row.AiPromptHash,
			row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes,
			isJapabotIndexed(row.IsJapabotIndexed), row.CreatedAt, row.UpdatedAt, row.HitlReviewedByName,
		))
	}

	total, err := gen.New(s.pool.Reader).CountCredentialPathways(ctx, gen.CountCredentialPathwaysParams{
		Status:          f.Status,
		AllStatuses:     f.AllStatuses,
		IsActive:        f.IsActive,
		IncludeInactive: f.IncludeInactive,
		DestSpace:       f.DestinationSpaceID,
		IssuingSpace:    f.IssuingSpaceID,
		Profession:      f.ProfessionID,
		Q:               f.Q,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("credentialchecker: count pathways: %w", err)
	}

	return out, total, nil
}

// GetPathwayByID returns a single credential pathway by its id, joining
// credential_professions + spaces (issuing + destination).
func (s *Store) GetPathwayByID(ctx context.Context, id pgtype.UUID) (PathwayRow, error) {
	return getPathwayRowQ(ctx, gen.New(s.pool.Reader), id)
}

// getPathwayRowQ loads the pathway through any querier so write paths can
// reload inside the write transaction — a post-commit reload can error
// after the write committed, reporting failure for a write that succeeded.
func getPathwayRowQ(ctx context.Context, q *gen.Queries, id pgtype.UUID) (PathwayRow, error) {
	row, err := q.GetCredentialPathwayByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PathwayRow{}, pgx.ErrNoRows
		}

		return PathwayRow{}, fmt.Errorf("credentialchecker: get pathway by id: %w", err)
	}

	return pathwayRowFromGen(
		row.ID, row.ProfessionID, row.ProfessionSlug, row.ProfessionName, row.ProfessionCategory,
		row.IssuingSpaceID, row.IssuingSpaceName, row.IssuingSpaceCode,
		row.DestinationSpaceID, row.DestinationSpaceName, row.DestinationSpaceCode,
		row.RegulatoryBody, row.RegulatoryBodyUrl, row.PathwayType,
		row.TimelineEstimate, row.CostEstimateUsd, row.PathwayDescription, row.PathwaySteps,
		row.OfficialApplicationUrl, row.SourceUrlLastChecked,
		row.Status, row.IsActive, row.AiGenerated, row.AiModel, row.AiPromptHash,
		row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes,
		isJapabotIndexed(row.IsJapabotIndexed), row.CreatedAt, row.UpdatedAt, row.HitlReviewedByName,
	), nil
}

// GetPathwayNotes returns published community notes for a pathway, joined
// with the submitting user's username. Ordered by upvotes DESC then
// created_at DESC.
func (s *Store) GetPathwayNotes(ctx context.Context, pathwayID pgtype.UUID) ([]CommunityNoteRow, error) {
	rows, err := gen.New(s.pool.Reader).GetCredentialPathwayNotes(ctx, pathwayID)
	if err != nil {
		return nil, fmt.Errorf("credentialchecker: get pathway notes: %w", err)
	}

	out := make([]CommunityNoteRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, noteRowFromGen(row.ID, row.PathwayID, row.UserID, row.UserName,
			row.UserVerified, row.UserVerificationType, row.Note, row.Upvotes, row.Status,
			row.CreatedAt, nil, nil))
	}

	return out, nil
}

// CreatePathway inserts a new credential_pathways row and returns the
// inserted id.
func (s *Store) CreatePathway(ctx context.Context, input CreatePathwayInput) (PathwayRow, error) {
	// Empty status must land as draft, never published — publication is
	// an approve-endpoint decision with HITL stamps (ADR-088). The column
	// DEFAULT 'published' is a schema trap for raw inserts; every Go
	// caller sends an explicit status.
	status := input.Status
	if status == "" {
		status = StatusDraft
	}

	steps := input.PathwaySteps
	if len(steps) == 0 {
		steps = json.RawMessage("[]")
	}
	// Stable step identity (guide-tool-binding.md) — creation is a write
	// chokepoint for every pipeline (admin, generation, provisioning).
	steps, _ = repeater.EnsureIDs(steps)

	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return PathwayRow{}, fmt.Errorf("credentialchecker: create pathway: begin tx: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	var guideID pgtype.UUID
	if input.GuideID.Valid {
		guideID = input.GuideID
	}

	id, err := gen.New(tx).CreateCredentialPathway(ctx, gen.CreateCredentialPathwayParams{
		ProfessionID:           input.ProfessionID,
		IssuingSpaceID:         input.IssuingSpaceID,
		DestinationSpaceID:     input.DestinationSpaceID,
		RegulatoryBody:         input.RegulatoryBody,
		RegulatoryBodyUrl:      input.RegulatoryBodyURL,
		PathwayType:            input.PathwayType,
		TimelineEstimate:       input.TimelineEstimate,
		CostEstimateUsd:        input.CostEstimateUSD,
		PathwayDescription:     input.PathwayDescription,
		PathwaySteps:           steps,
		OfficialApplicationUrl: input.OfficialApplicationURL,
		SourceUrlLastChecked:   input.SourceURLLastChecked,
		Status:                 status,
		IsActive:               input.IsActive,
		AiGenerated:            input.AIGenerated,
		AiModel:                input.AIModel,
		AiPromptHash:           input.AIPromptHash,
		GuideID:                guideID,
	})
	if err != nil {
		return PathwayRow{}, fmt.Errorf("credentialchecker: create pathway: %w", err)
	}

	// Seed the canonical CFV row in the same transaction (§94 CFV/surface
	// integration) so the editable value never diverges from the
	// admin-authored base at creation time.
	if err := syncPathwayStepsCFV(ctx, tx, id, steps, "seed"); err != nil {
		return PathwayRow{}, fmt.Errorf("credentialchecker: create pathway: seed pathway_steps cfv: %w", err)
	}

	// Reload inside the transaction: the caller needs the joined row for
	// its response, and a post-commit reload failure must not error a
	// write that already committed.
	row, err := getPathwayRowQ(ctx, gen.New(tx), id)
	if err != nil {
		return PathwayRow{}, fmt.Errorf("credentialchecker: create pathway: reload: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return PathwayRow{}, fmt.Errorf("credentialchecker: create pathway: commit: %w", err)
	}

	return row, nil
}

// UpdatePathway updates the mutable fields on a credential_pathways row.
// Only non-nil pointers in the input are applied. Returns pgx.ErrNoRows
// if the row does not exist for the given platform.
func (s *Store) UpdatePathway(ctx context.Context, id pgtype.UUID, input UpdatePathwayInput) (PathwayRow, error) {
	// Stable step identity — new steps introduced by an admin replacement
	// gain ids here; existing ids are never rewritten. Normalizing before
	// the tx keeps the typed write and the CFV sync byte-identical.
	if input.PathwaySteps != nil {
		normalized, _ := repeater.EnsureIDs(*input.PathwaySteps)
		*input.PathwaySteps = normalized
	}

	// The original dynamic builder returned without writing when every
	// input was nil; the static form must preserve that no-op — otherwise
	// an empty patch would still bump updated_at and fire provenance work.
	if input.ProfessionID == nil && !input.ClearIssuingSpaceID && input.IssuingSpaceID == nil &&
		input.DestinationSpaceID == nil && input.RegulatoryBody == nil && input.RegulatoryBodyURL == nil &&
		input.PathwayType == nil && input.TimelineEstimate == nil && input.CostEstimateUSD == nil &&
		input.PathwayDescription == nil && input.PathwaySteps == nil && input.OfficialApplicationURL == nil &&
		input.SourceURLLastChecked == nil && input.Status == nil && input.IsActive == nil {
		return s.GetPathwayByID(ctx, id)
	}

	// Nil-means-unchanged adapters: pgtype zero values encode NULL and
	// ride the COALESCE arms exactly like an omitted SET clause.
	var professionID, issuingSpaceID, destinationSpaceID pgtype.UUID
	if input.ProfessionID != nil {
		professionID = *input.ProfessionID
	}
	if input.IssuingSpaceID != nil {
		issuingSpaceID = *input.IssuingSpaceID
	}
	if input.DestinationSpaceID != nil {
		destinationSpaceID = *input.DestinationSpaceID
	}

	var sourceURLLastChecked pgtype.Date
	if input.SourceURLLastChecked != nil {
		sourceURLLastChecked = *input.SourceURLLastChecked
	}

	var steps json.RawMessage
	if input.PathwaySteps != nil {
		steps = *input.PathwaySteps
	}

	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return PathwayRow{}, fmt.Errorf("credentialchecker: update pathway: begin tx: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	// Write convergence (guide-tool-binding.md rule 4): pre-update scalars
	// are read inside the tx so provenance mirrors only flip for values
	// this write actually changed.
	prevRow, err := gen.New(tx).GetCredentialPathwayWriteScalars(ctx, id)
	if err != nil {
		return PathwayRow{}, fmt.Errorf("credentialchecker: update pathway: pre-read: %w", err)
	}

	cmd, err := gen.New(tx).UpdateCredentialPathway(ctx, gen.UpdateCredentialPathwayParams{
		ProfessionID:           professionID,
		ClearIssuing:           input.ClearIssuingSpaceID,
		IssuingSpaceID:         issuingSpaceID,
		DestinationSpaceID:     destinationSpaceID,
		RegulatoryBody:         input.RegulatoryBody,
		RegulatoryBodyUrl:      input.RegulatoryBodyURL,
		PathwayType:            input.PathwayType,
		TimelineEstimate:       input.TimelineEstimate,
		CostEstimateUsd:        input.CostEstimateUSD,
		PathwayDescription:     input.PathwayDescription,
		PathwaySteps:           steps,
		OfficialApplicationUrl: input.OfficialApplicationURL,
		SourceUrlLastChecked:   sourceURLLastChecked,
		Status:                 input.Status,
		IsActive:               input.IsActive,
		ID:                     id,
	})
	if err != nil {
		return PathwayRow{}, fmt.Errorf("credentialchecker: update pathway: %w", err)
	}

	if cmd == 0 {
		return PathwayRow{}, pgx.ErrNoRows
	}

	// A non-nil PathwaySteps is an intentional steps edit and replaces the
	// CFV row transactionally (§94 CFV/surface integration); a nil value is
	// a lifecycle/scalar patch that must not overwrite CFV with the older
	// typed base.
	if input.PathwaySteps != nil {
		if err := syncPathwayStepsCFV(ctx, tx, id, *input.PathwaySteps, "admin"); err != nil {
			return PathwayRow{}, fmt.Errorf("credentialchecker: update pathway: sync pathway_steps cfv: %w", err)
		}
	}

	// Scalar provenance mirrors — only for values this write changed.
	mirrors := []struct {
		key  string
		in   *string
		prev *string
	}{
		{"regulatory_body", input.RegulatoryBody, &prevRow.RegulatoryBody},
		{"pathway_type", input.PathwayType, &prevRow.PathwayType},
		{"timeline_estimate", input.TimelineEstimate, prevRow.TimelineEstimate},
		{"cost_estimate", input.CostEstimateUSD, prevRow.CostEstimateUsd},
		{"official_application_url", input.OfficialApplicationURL, prevRow.OfficialApplicationUrl},
	}
	for _, m := range mirrors {
		if m.in == nil || !strPtrDiff(m.prev, m.in) {
			continue
		}
		if err := guideprop.MirrorScalar(ctx, tx, propagationSpec, id, m.key, *m.in, "admin"); err != nil {
			return PathwayRow{}, fmt.Errorf("credentialchecker: update pathway: mirror %s: %w", m.key, err)
		}
	}

	// Reload inside the transaction for the same reason as create — the
	// caller's response is built from this row.
	row, err := getPathwayRowQ(ctx, gen.New(tx), id)
	if err != nil {
		return PathwayRow{}, fmt.Errorf("credentialchecker: update pathway: reload: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return PathwayRow{}, fmt.Errorf("credentialchecker: update pathway: commit: %w", err)
	}

	return row, nil
}

// strPtrDiff reports whether two nullable strings differ.
func strPtrDiff(a, b *string) bool {
	if a == nil || b == nil {
		return (a == nil) != (b == nil)
	}
	return *a != *b
}

// pathwayStepsFieldID resolves the shared guide_credential_fields schema
// field used for the tool entity's pathway_steps CFV row.
func pathwayStepsFieldID(ctx context.Context, tx pgx.Tx) (pgtype.UUID, error) {
	id, err := gen.New(tx).GetPathwayStepsFieldID(ctx)
	if err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// syncPathwayStepsCFV mirrors the pathway steps into CFV when the shared
// schema is installed. A missing field definition means the custom-field
// surface is not configured; the typed base write still succeeds rather
// than making tool administration depend on removable seed data.
func syncPathwayStepsCFV(ctx context.Context, tx pgx.Tx, pathwayID pgtype.UUID, steps []byte, source string) error {
	fieldID, err := pathwayStepsFieldID(ctx, tx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}

	return upsertPathwayStepsCFV(ctx, tx, fieldID, pathwayID, steps, source)
}

// upsertPathwayStepsCFV writes the canonical tool-entity custom field value
// in the same transaction as the compatibility projection update. The insert
// leaves the typed value columns NULL; conflict updates clear them so a
// repeater value can never split across storage slots.
func upsertPathwayStepsCFV(ctx context.Context, tx pgx.Tx, fieldID, pathwayID pgtype.UUID, steps []byte, source string) error {
	if err := gen.New(tx).UpsertPathwayStepsCFV(ctx, gen.UpsertPathwayStepsCFVParams{
		FieldID:   fieldID,
		EntityID:  pathwayID,
		ValueJson: steps,
		Source:    source,
	}); err != nil {
		return fmt.Errorf("credentialchecker: upsert pathway_steps cfv: %w", err)
	}

	return nil
}

// DeletePathway removes a non-published pathway. Published pathways are
// protected — deactivate them instead (is_active=false), same guard as
// eca_guides: agent and admin callers can't hard-delete live content.
// Returns pgx.ErrNoRows if the row does not exist or is published.
func (s *Store) DeletePathway(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).DeleteCredentialPathway(ctx, id)
	if err != nil {
		return fmt.Errorf("credentialchecker: delete pathway: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ApprovePathway marks a pathway as HITL-approved: sets hitl_reviewed_by,
// hitl_reviewed_at = now(), status = 'published', and optional review
// notes. Returns pgx.ErrNoRows if the row does not exist for the platform.
func (s *Store) ApprovePathway(ctx context.Context, id, reviewerID pgtype.UUID, notes *string) error {
	cmd, err := gen.New(s.pool.Writer).ApproveCredentialPathway(ctx, gen.ApproveCredentialPathwayParams{
		Reviewer: reviewerID,
		Notes:    notes,
		ID:       id,
	})
	if err != nil {
		return fmt.Errorf("credentialchecker: approve pathway: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// RejectPathway marks a pathway rejected with HITL reviewer attribution.
// Mirrors ecaguide.RejectGuide — the reviewer who rejected is recorded so
// the queue keeps an audit trail (ADR-088).
func (s *Store) RejectPathway(ctx context.Context, id, reviewerID pgtype.UUID, notes *string) error {
	cmd, err := gen.New(s.pool.Writer).RejectCredentialPathway(ctx, gen.RejectCredentialPathwayParams{
		Reviewer: reviewerID,
		Notes:    notes,
		ID:       id,
	})
	if err != nil {
		return fmt.Errorf("credentialchecker: reject pathway: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// CreateNote inserts a community note with an explicit status — new
// submissions are 'pending' so they only appear publicly after admin
// moderation flips them to 'published'.
func (s *Store) CreateNote(ctx context.Context, pathwayID, userID pgtype.UUID, note, status string) (pgtype.UUID, pgtype.Timestamptz, error) {
	row, err := gen.New(s.pool.Writer).CreateCredentialNote(ctx, gen.CreateCredentialNoteParams{
		PathwayID: pathwayID,
		UserID:    userID,
		Note:      note,
		Status:    status,
	})
	if err != nil {
		return pgtype.UUID{}, pgtype.Timestamptz{}, fmt.Errorf("credentialchecker: create note: %w", err)
	}

	return row.ID, row.CreatedAt, nil
}

// CreateProfessionInput holds the fields for inserting a profession.
type CreateProfessionInput struct {
	Slug     string  `json:"slug"`
	Name     string  `json:"name"`
	Category *string `json:"category,omitempty"`
}

// CreateProfession inserts a new credential_professions row.
func (s *Store) CreateProfession(ctx context.Context, in CreateProfessionInput) (ProfessionRow, error) {
	row, err := gen.New(s.pool.Writer).CreateCredentialProfession(ctx, gen.CreateCredentialProfessionParams{
		Slug:     in.Slug,
		Name:     in.Name,
		Category: in.Category,
	})
	if err != nil {
		return ProfessionRow{}, fmt.Errorf("credentialchecker: create profession: %w", err)
	}

	return ProfessionRow{ID: row.ID, Slug: row.Slug, Name: row.Name, Category: row.Category}, nil
}

// UpdateProfessionInput holds the mutable fields for a profession update.
type UpdateProfessionInput struct {
	Slug     *string `json:"slug,omitempty"`
	Name     *string `json:"name,omitempty"`
	Category *string `json:"category,omitempty"`
}

// UpdateProfession updates a credential_professions row by id.
func (s *Store) UpdateProfession(ctx context.Context, id pgtype.UUID, in UpdateProfessionInput) (ProfessionRow, error) {
	// All-nil input is a no-op read in the original builder — preserved.
	if in.Slug == nil && in.Name == nil && in.Category == nil {
		return s.GetProfessionByID(ctx, id)
	}

	row, err := gen.New(s.pool.Writer).UpdateCredentialProfession(ctx, gen.UpdateCredentialProfessionParams{
		Slug:     in.Slug,
		Name:     in.Name,
		Category: in.Category,
		ID:       id,
	})
	if err != nil {
		return ProfessionRow{}, fmt.Errorf("credentialchecker: update profession: %w", err)
	}

	return ProfessionRow{ID: row.ID, Slug: row.Slug, Name: row.Name, Category: row.Category}, nil
}

// DeleteProfession deletes a credential_professions row by id.
func (s *Store) DeleteProfession(ctx context.Context, id pgtype.UUID) error {
	rows, err := gen.New(s.pool.Writer).DeleteCredentialProfession(ctx, id)
	if err != nil {
		return fmt.Errorf("credentialchecker: delete profession: %w", err)
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// pathwaySortColumns maps admin sortable column keys to safe SQL
// expressions — anything not in the map falls back to updated_at DESC so
// user input can never inject into ORDER BY.
var pathwaySortColumns = map[string]string{
	"profession_name":        "pr.name",
	"destination_space_name": "dst.name",
	"issuing_space_name":     "iss.name",
	"status":                 "p.status",
	"created_at":             "p.created_at",
	"updated_at":             "p.updated_at",
}

// parsePathwaySort parses the admin "key:dir" sort param (e.g.
// "profession_name:asc") into a whitelisted column + direction.
func parsePathwaySort(param string) (string, string, bool) {
	key, dir, _ := strings.Cut(param, ":")

	if _, ok := pathwaySortColumns[key]; !ok {
		return "", "", false
	}

	if dir != "asc" {
		dir = "desc"
	}

	return key, dir, true
}

// AdminListNotes returns community notes for the admin moderation queue,
// joined with the author username and pathway context (profession +
// destination) so reviewers can judge the note without a second query.
func (s *Store) AdminListNotes(ctx context.Context, status string, limit, offset int32) ([]CommunityNoteRow, int64, error) {
	rows, err := gen.New(s.pool.Reader).AdminListCredentialNotes(ctx, gen.AdminListCredentialNotesParams{
		Status:     status,
		LimitRows:  limit,
		OffsetRows: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("credentialchecker: admin list notes: %w", err)
	}

	out := make([]CommunityNoteRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, noteRowFromGen(row.ID, row.PathwayID, row.UserID, row.UserName,
			row.UserVerified, row.UserVerificationType, row.Note, row.Upvotes, row.Status,
			row.CreatedAt, &row.ProfessionName, row.DestinationSpaceName))
	}

	total, err := gen.New(s.pool.Reader).CountAdminCredentialNotes(ctx, status)
	if err != nil {
		return nil, 0, fmt.Errorf("credentialchecker: count admin notes: %w", err)
	}

	return out, total, nil
}

// ModerateNote sets a community note's status ('published' to approve,
// 'rejected' to reject). Returns pgx.ErrNoRows when the note does not
// exist or is already deleted.
func (s *Store) ModerateNote(ctx context.Context, id pgtype.UUID, status string) error {
	cmd, err := gen.New(s.pool.Writer).ModerateCredentialNote(ctx, gen.ModerateCredentialNoteParams{
		Status: status,
		ID:     id,
	})
	if err != nil {
		return fmt.Errorf("credentialchecker: moderate note: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ── Editorial integration helpers (§94 — /studio/create?type=guide) ────
// Mirror the §97 attestation pattern: guide→tool resolution runs on the
// (profession, issuing space, destination space) natural key; the
// tool→guide half resolves an explicit claim (contents.field_values.
// pathway_id or credential_pathways.guide_id) before falling back to the
// combination match.

// SpaceIDByCountryGeoCode resolves a country-level geo space by its
// geo_code (case-insensitive) — the reverse of the /geo/countries list
// the editorial guide fields are sourced from.
func (s *Store) SpaceIDByCountryGeoCode(ctx context.Context, geoCode string) (pgtype.UUID, error) {
	id, err := gen.New(s.pool.Reader).CredentialSpaceIDByCountryGeoCode(ctx, geoCode)
	if err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// PublishedPathwayIDForContent resolves the canonical editorial reverse
// link — the published, active pathway whose guide_id points at this
// content row (conventions/guide-tool-binding.md precedence step 1).
// Returns pgx.ErrNoRows when nothing is canonically bound.
func (s *Store) PublishedPathwayIDForContent(ctx context.Context, contentID pgtype.UUID) (pgtype.UUID, error) {
	id, err := gen.New(s.pool.Reader).PublishedPathwayIDForContent(ctx, contentID)
	if err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// ProfessionIDBySlug resolves a credential_professions row by slug
// (case-insensitive) — the profession field in editorial guides stores
// the slug, matching the ?profession= public filter convention.
func (s *Store) ProfessionIDBySlug(ctx context.Context, slug string) (pgtype.UUID, error) {
	id, err := gen.New(s.pool.Reader).CredentialProfessionIDBySlug(ctx, slug)
	if err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// PathwayIDForCombination returns the id of the pathway matching the
// (profession, issuing space, destination space) natural key, in any
// status — a draft still claims the corridor so the publish hook never
// duplicates it. Read off Writer: this feeds a write decision.
// Returns pgx.ErrNoRows when no pathway matches.
func (s *Store) PathwayIDForCombination(ctx context.Context, professionID, issuingSpaceID, destinationSpaceID pgtype.UUID) (pgtype.UUID, error) {
	id, err := gen.New(s.pool.Writer).PathwayIDForCombination(ctx, gen.PathwayIDForCombinationParams{
		ProfessionID:       professionID,
		IssuingSpaceID:     issuingSpaceID,
		DestinationSpaceID: destinationSpaceID,
	})
	if err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// LinkPathwayToContent stamps the bidirectional editorial link: the
// credential_pathways row's guide_id points at the guide content, and
// the guide's field_values.pathway_id is backfilled so the link becomes
// explicit rather than computed (§97 precedent). field_values is
// JSONB-merged, not rewritten — concurrent edits to other keys survive.
func (s *Store) LinkPathwayToContent(ctx context.Context, pathwayID, contentID pgtype.UUID) error {
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("credentialchecker: link pathway to content: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := gen.New(tx).BackfillGuidePathwayID(ctx, gen.BackfillGuidePathwayIDParams{
		PathwayText: pathwayID.String(),
		ContentID:   contentID,
	}); err != nil {
		return fmt.Errorf("credentialchecker: backfill guide pathway_id: %w", err)
	}

	// Do not steal a pathway already canonically linked to another editorial
	// guide. COALESCE keeps repeated publication idempotent and preserves the
	// oldest claimed relationship; the new content still carries its explicit
	// mirror for fallback resolution.
	cmd, err := gen.New(tx).LinkPathwayGuideID(ctx, gen.LinkPathwayGuideIDParams{
		ContentID: contentID,
		PathwayID: pathwayID,
	})
	if err != nil {
		return fmt.Errorf("credentialchecker: link pathway to content: %w", err)
	}
	if cmd == 0 {
		return pgx.ErrNoRows
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("credentialchecker: link pathway to content: commit: %w", err)
	}
	return nil
}

// GuideSlugForPathway returns the slug of the published editorial guide
// (guide_category='credential') linked to the given pathway — the
// tool→guide half of the cross-link. A guide claims the pathway either
// explicitly (field_values.pathway_id, or the row's guide_id column
// pointing at the content) or via the matching natural key (profession
// slug + issuing/destination geo codes). Explicit claims win over
// combination matches. Returns "" with nil error when unclaimed.
func (s *Store) GuideSlugForPathway(ctx context.Context, p PathwayRow) (string, error) {
	if !p.ID.Valid {
		return "", nil
	}

	var issGeo, destGeo *string
	if p.IssuingSpaceCode != nil && *p.IssuingSpaceCode != "" {
		issGeo = p.IssuingSpaceCode
	}
	if p.DestinationSpaceCode != nil && *p.DestinationSpaceCode != "" {
		destGeo = p.DestinationSpaceCode
	}

	slug, err := gen.New(s.pool.Reader).GuideSlugForPathway(ctx, gen.GuideSlugForPathwayParams{
		PathwayText:    p.ID.String(),
		ProfessionSlug: p.ProfessionSlug,
		IssuingGeo:     issGeo,
		DestGeo:        destGeo,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}

		return "", fmt.Errorf("credentialchecker: guide slug for pathway: %w", err)
	}

	return slug, nil
}
