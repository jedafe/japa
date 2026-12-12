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
func (s *Store) ListProfessions(ctx context.Context) ([]ProfessionRow, error) {
	const q = `
SELECT id, slug, name, category
FROM credential_professions
ORDER BY name ASC
`

	rows, err := s.pool.Reader.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("credentialchecker: list professions: %w", err)
	}

	defer rows.Close()

	var out []ProfessionRow

	for rows.Next() {
		var r ProfessionRow
		if err := rows.Scan(&r.ID, &r.Slug, &r.Name, &r.Category); err != nil {
			return nil, fmt.Errorf("credentialchecker: scan profession row: %w", err)
		}

		out = append(out, r)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("credentialchecker: iterate profession rows: %w", err)
	}

	return out, nil
}

// GetProfessionByID returns a single profession by ID. Used by
// GeneratePathwayDraft to build the AI generation prompt.
func (s *Store) GetProfessionByID(ctx context.Context, id pgtype.UUID) (ProfessionRow, error) {
	const q = `
SELECT id, slug, name, category
FROM credential_professions
WHERE id = $1
`

	var r ProfessionRow

	err := s.pool.Reader.QueryRow(ctx, q, id).Scan(&r.ID, &r.Slug, &r.Name, &r.Category)
	if err != nil {
		return ProfessionRow{}, fmt.Errorf("credentialchecker: get profession by id: %w", err)
	}

	return r, nil
}

// GetProfessionBySlug returns a single profession by slug. Used by the
// Studio routing adapter to resolve a profession from the job's
// guide_category or topic_prompt.
func (s *Store) GetProfessionBySlug(ctx context.Context, slug string) (ProfessionRow, error) {
	const q = `
SELECT id, slug, name, category
FROM credential_professions
WHERE slug = $1
`

	var r ProfessionRow

	err := s.pool.Reader.QueryRow(ctx, q, slug).Scan(&r.ID, &r.Slug, &r.Name, &r.Category)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProfessionRow{}, pgx.ErrNoRows
		}

		return ProfessionRow{}, fmt.Errorf("credentialchecker: get profession by slug: %w", err)
	}

	return r, nil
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
	const q = `
SELECT id, name FROM spaces WHERE id = ANY($1)
`

	ids := []pgtype.UUID{issuingSpaceID, destSpaceID}

	rows, err := s.pool.Reader.Query(ctx, q, ids)
	if err != nil {
		return "", "", fmt.Errorf("credentialchecker: get space names: %w", err)
	}

	defer rows.Close()

	for rows.Next() {
		var r SpaceNameRow
		if err := rows.Scan(&r.ID, &r.Name); err != nil {
			return "", "", fmt.Errorf("credentialchecker: scan space name: %w", err)
		}

		if r.ID == issuingSpaceID {
			issuingName = r.Name
		}

		if r.ID == destSpaceID {
			destName = r.Name
		}
	}

	if err := rows.Err(); err != nil {
		return "", "", fmt.Errorf("credentialchecker: iterate space names: %w", err)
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
	var (
		conditions []string
		args       []any
		argIdx     = 1
	)

	if f.Status != "" {
		conditions = append(conditions, fmt.Sprintf("p.status = $%d", argIdx))
		args = append(args, f.Status)
		argIdx++
	} else if !f.AllStatuses {
		conditions = append(conditions, "p.status = 'published'")
	}

	if f.IsActive != nil {
		conditions = append(conditions, fmt.Sprintf("p.is_active = $%d", argIdx))
		args = append(args, *f.IsActive)
		argIdx++
	} else if !f.IncludeInactive {
		conditions = append(conditions, "p.is_active = true")
	}

	if f.DestinationSpaceID.Valid {
		conditions = append(conditions, fmt.Sprintf("p.destination_space_id = $%d", argIdx))
		args = append(args, f.DestinationSpaceID)
		argIdx++
	}

	if f.IssuingSpaceID.Valid {
		conditions = append(conditions, fmt.Sprintf("p.issuing_space_id = $%d", argIdx))
		args = append(args, f.IssuingSpaceID)
		argIdx++
	}

	if f.ProfessionID.Valid {
		conditions = append(conditions, fmt.Sprintf("p.profession_id = $%d", argIdx))
		args = append(args, f.ProfessionID)
		argIdx++
	}

	if f.Q != "" {
		conditions = append(conditions, fmt.Sprintf("(pr.name ILIKE $%d OR p.regulatory_body ILIKE $%d)", argIdx, argIdx))
		args = append(args, "%"+f.Q+"%")
		argIdx++
	}

	whereClause := strings.Join(conditions, " AND ")
	if whereClause == "" {
		whereClause = "TRUE"
	}

	// id tiebreak keeps pagination stable: seed writes share one
	// transaction timestamp, and scan-style consumers page the whole corpus.
	orderBy := "p.updated_at DESC, p.id"
	if col, dir, ok := parsePathwaySort(f.Sort); ok {
		orderBy = col + " " + dir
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

	listQuery := fmt.Sprintf(`
SELECT p.id, p.profession_id,
       pr.slug AS profession_slug, pr.name AS profession_name, pr.category AS profession_category,
       p.issuing_space_id, iss.name AS issuing_space_name, iss.geo_code AS issuing_space_code,
       p.destination_space_id, dst.name AS destination_space_name, dst.geo_code AS destination_space_code,
       p.regulatory_body, p.regulatory_body_url, p.pathway_type,
       p.timeline_estimate, p.cost_estimate_usd, p.pathway_description,
       p.pathway_steps,
       p.official_application_url, p.source_url_last_checked,
       p.status, p.is_active, p.ai_generated, p.ai_model, p.ai_prompt_hash,
       p.hitl_reviewed_by, p.hitl_reviewed_at, p.hitl_review_notes,
       p.is_japabot_indexed, p.created_at, p.updated_at,
       rev.username AS hitl_reviewed_by_name
FROM credential_pathways p
JOIN credential_professions pr ON pr.id = p.profession_id
LEFT JOIN spaces iss ON iss.id = p.issuing_space_id
LEFT JOIN spaces dst ON dst.id = p.destination_space_id
LEFT JOIN users rev ON rev.id = p.hitl_reviewed_by
WHERE %s
ORDER BY %s
LIMIT $%d OFFSET $%d
`, whereClause, orderBy, argIdx, argIdx+1)

	args = append(args, limit, offset)

	rows, err := s.pool.Reader.Query(ctx, listQuery, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("credentialchecker: list pathways: %w", err)
	}
	defer rows.Close()

	var out []PathwayRow

	for rows.Next() {
		var r PathwayRow
		if err := rows.Scan(
			&r.ID, &r.ProfessionID,
			&r.ProfessionSlug, &r.ProfessionName, &r.ProfessionCategory,
			&r.IssuingSpaceID, &r.IssuingSpaceName, &r.IssuingSpaceCode,
			&r.DestinationSpaceID, &r.DestinationSpaceName, &r.DestinationSpaceCode,
			&r.RegulatoryBody, &r.RegulatoryBodyURL, &r.PathwayType,
			&r.TimelineEstimate, &r.CostEstimateUSD, &r.PathwayDescription,
			&r.PathwaySteps,
			&r.OfficialApplicationURL, &r.SourceURLLastChecked,
			&r.Status, &r.IsActive, &r.AIGenerated, &r.AIModel, &r.AIPromptHash,
			&r.HITLReviewedBy, &r.HITLReviewedAt, &r.HITLReviewNotes,
			&r.IsJapabotIndexed, &r.CreatedAt, &r.UpdatedAt,
			&r.HITLReviewedByName,
		); err != nil {
			return nil, 0, fmt.Errorf("credentialchecker: scan pathway row: %w", err)
		}

		out = append(out, r)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("credentialchecker: iterate pathway rows: %w", err)
	}

	// The professions join is only needed by the q filter — skip it in the
	// count when unused so the count stays cheap.
	countJoin := ""
	if f.Q != "" {
		countJoin = " JOIN credential_professions pr ON pr.id = p.profession_id"
	}

	countQuery := fmt.Sprintf(`
SELECT COUNT(*) FROM credential_pathways p%s
WHERE %s
`, countJoin, whereClause)
	countArgs := args[:len(args)-2]

	var total int64

	if err := s.pool.Reader.QueryRow(ctx, countQuery, countArgs...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("credentialchecker: count pathways: %w", err)
	}

	return out, total, nil
}

// GetPathwayByID returns a single credential pathway by its id, joining
// credential_professions + spaces (issuing + destination).
func (s *Store) GetPathwayByID(ctx context.Context, id pgtype.UUID) (PathwayRow, error) {
	const q = `
SELECT p.id, p.profession_id,
       pr.slug AS profession_slug, pr.name AS profession_name, pr.category AS profession_category,
       p.issuing_space_id, iss.name AS issuing_space_name, iss.geo_code AS issuing_space_code,
       p.destination_space_id, dst.name AS destination_space_name, dst.geo_code AS destination_space_code,
       p.regulatory_body, p.regulatory_body_url, p.pathway_type,
       p.timeline_estimate, p.cost_estimate_usd, p.pathway_description,
       p.pathway_steps,
       p.official_application_url, p.source_url_last_checked,
       p.status, p.is_active, p.ai_generated, p.ai_model, p.ai_prompt_hash,
       p.hitl_reviewed_by, p.hitl_reviewed_at, p.hitl_review_notes,
       p.is_japabot_indexed, p.created_at, p.updated_at,
       rev.username AS hitl_reviewed_by_name
FROM credential_pathways p
JOIN credential_professions pr ON pr.id = p.profession_id
LEFT JOIN spaces iss ON iss.id = p.issuing_space_id
LEFT JOIN spaces dst ON dst.id = p.destination_space_id
LEFT JOIN users rev ON rev.id = p.hitl_reviewed_by
WHERE p.id = $1
LIMIT 1
`

	var r PathwayRow

	err := s.pool.Reader.QueryRow(ctx, q, id).Scan(
		&r.ID, &r.ProfessionID,
		&r.ProfessionSlug, &r.ProfessionName, &r.ProfessionCategory,
		&r.IssuingSpaceID, &r.IssuingSpaceName, &r.IssuingSpaceCode,
		&r.DestinationSpaceID, &r.DestinationSpaceName, &r.DestinationSpaceCode,
		&r.RegulatoryBody, &r.RegulatoryBodyURL, &r.PathwayType,
		&r.TimelineEstimate, &r.CostEstimateUSD, &r.PathwayDescription,
		&r.PathwaySteps,
		&r.OfficialApplicationURL, &r.SourceURLLastChecked,
		&r.Status, &r.IsActive, &r.AIGenerated, &r.AIModel, &r.AIPromptHash,
		&r.HITLReviewedBy, &r.HITLReviewedAt, &r.HITLReviewNotes,
		&r.IsJapabotIndexed, &r.CreatedAt, &r.UpdatedAt,
		&r.HITLReviewedByName,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PathwayRow{}, pgx.ErrNoRows
		}

		return PathwayRow{}, fmt.Errorf("credentialchecker: get pathway by id: %w", err)
	}

	return r, nil
}

// GetPathwayNotes returns published community notes for a pathway, joined
// with the submitting user's username. Ordered by upvotes DESC then
// created_at DESC.
func (s *Store) GetPathwayNotes(ctx context.Context, pathwayID pgtype.UUID) ([]CommunityNoteRow, error) {
	const q = `
SELECT n.id, n.pathway_id, n.user_id, u.username AS user_name,
       u.verified AS user_verified, u.verification_type AS user_verification_type,
       n.note, n.upvotes, n.status, n.created_at
FROM credential_community_notes n
JOIN credential_pathways p ON p.id = n.pathway_id
LEFT JOIN users u ON u.id = n.user_id
WHERE n.pathway_id = $1 AND n.status = 'published' AND n.deleted_at IS NULL
ORDER BY n.upvotes DESC, n.created_at DESC
LIMIT 200
`

	rows, err := s.pool.Reader.Query(ctx, q, pathwayID)
	if err != nil {
		return nil, fmt.Errorf("credentialchecker: get pathway notes: %w", err)
	}

	defer rows.Close()

	var out []CommunityNoteRow

	for rows.Next() {
		var r CommunityNoteRow
		if err := rows.Scan(
			&r.ID, &r.PathwayID, &r.UserID, &r.UserName,
			&r.UserVerified, &r.UserVerificationType,
			&r.Note, &r.Upvotes, &r.Status, &r.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("credentialchecker: scan note row: %w", err)
		}

		out = append(out, r)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("credentialchecker: iterate note rows: %w", err)
	}

	return out, nil
}

// CreatePathway inserts a new credential_pathways row and returns the
// inserted id.
func (s *Store) CreatePathway(ctx context.Context, input CreatePathwayInput) (pgtype.UUID, error) {
	// Empty status must land as draft, never published — publication is
	// an approve-endpoint decision with HITL stamps (ADR-088). The column
	// DEFAULT 'published' is a schema trap for raw inserts; every Go
	// caller sends an explicit status.
	status := input.Status
	if status == "" {
		status = StatusDraft
	}

	const q = `
INSERT INTO credential_pathways (
    profession_id, issuing_space_id, destination_space_id,
    regulatory_body, regulatory_body_url, pathway_type,
    timeline_estimate, cost_estimate_usd, pathway_description,
    pathway_steps,
    official_application_url, source_url_last_checked,
    status, is_active, ai_generated, ai_model, ai_prompt_hash, guide_id
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
RETURNING id
`

	steps := input.PathwaySteps
	if len(steps) == 0 {
		steps = json.RawMessage("[]")
	}
	// Stable step identity (guide-tool-binding.md) — creation is a write
	// chokepoint for every pipeline (admin, generation, provisioning).
	steps, _ = repeater.EnsureIDs(steps)

	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("credentialchecker: create pathway: begin tx: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	var id pgtype.UUID

	err = tx.QueryRow(
		ctx, q,
		input.ProfessionID, input.IssuingSpaceID, input.DestinationSpaceID,
		input.RegulatoryBody, input.RegulatoryBodyURL, input.PathwayType,
		input.TimelineEstimate, input.CostEstimateUSD, input.PathwayDescription,
		steps,
		input.OfficialApplicationURL, input.SourceURLLastChecked,
		status, input.IsActive, input.AIGenerated, input.AIModel, input.AIPromptHash,
		nullUUID(input.GuideID),
	).Scan(&id)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("credentialchecker: create pathway: %w", err)
	}

	// Seed the canonical CFV row in the same transaction (§94 CFV/surface
	// integration) so the editable value never diverges from the
	// admin-authored base at creation time.
	if err := syncPathwayStepsCFV(ctx, tx, id, steps, "seed"); err != nil {
		return pgtype.UUID{}, fmt.Errorf("credentialchecker: create pathway: seed pathway_steps cfv: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return pgtype.UUID{}, fmt.Errorf("credentialchecker: create pathway: commit: %w", err)
	}

	return id, nil
}

// UpdatePathway updates the mutable fields on a credential_pathways row.
// Only non-nil pointers in the input are applied. Returns pgx.ErrNoRows
// if the row does not exist for the given platform.
func (s *Store) UpdatePathway(ctx context.Context, id pgtype.UUID, input UpdatePathwayInput) error {
	// Stable step identity — new steps introduced by an admin replacement
	// gain ids here; existing ids are never rewritten. Normalizing before
	// the tx keeps the typed write and the CFV sync byte-identical.
	if input.PathwaySteps != nil {
		normalized, _ := repeater.EnsureIDs(*input.PathwaySteps)
		*input.PathwaySteps = normalized
	}

	var (
		sets   []string
		args   []any
		argIdx = 1
	)

	addSet := func(col string, val any) {
		sets = append(sets, fmt.Sprintf("%s = $%d", col, argIdx))
		args = append(args, val)
		argIdx++
	}

	if input.ProfessionID != nil {
		addSet("profession_id", *input.ProfessionID)
	}

	if input.ClearIssuingSpaceID {
		addSet("issuing_space_id", nil)
	} else if input.IssuingSpaceID != nil {
		addSet("issuing_space_id", *input.IssuingSpaceID)
	}

	if input.DestinationSpaceID != nil {
		addSet("destination_space_id", *input.DestinationSpaceID)
	}

	if input.RegulatoryBody != nil {
		addSet("regulatory_body", *input.RegulatoryBody)
	}

	if input.RegulatoryBodyURL != nil {
		addSet("regulatory_body_url", *input.RegulatoryBodyURL)
	}

	if input.PathwayType != nil {
		addSet("pathway_type", *input.PathwayType)
	}

	if input.TimelineEstimate != nil {
		addSet("timeline_estimate", *input.TimelineEstimate)
	}

	if input.CostEstimateUSD != nil {
		addSet("cost_estimate_usd", *input.CostEstimateUSD)
	}

	if input.PathwayDescription != nil {
		addSet("pathway_description", *input.PathwayDescription)
	}

	if input.PathwaySteps != nil {
		addSet("pathway_steps", *input.PathwaySteps)
	}

	if input.OfficialApplicationURL != nil {
		addSet("official_application_url", *input.OfficialApplicationURL)
	}

	if input.SourceURLLastChecked != nil {
		addSet("source_url_last_checked", *input.SourceURLLastChecked)
	}

	if input.Status != nil {
		addSet("status", *input.Status)
	}

	if input.IsActive != nil {
		addSet("is_active", *input.IsActive)
	}

	if len(sets) == 0 {
		return nil
	}

	sets = append(sets, "updated_at = now()")

	args = append(args, id)
	q := fmt.Sprintf(`
UPDATE credential_pathways
SET %s
WHERE id = $%d
`, strings.Join(sets, ", "), argIdx)

	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("credentialchecker: update pathway: begin tx: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	// Write convergence (guide-tool-binding.md rule 4): pre-update scalars
	// are read inside the tx so provenance mirrors only flip for values
	// this write actually changed.
	var prev struct {
		regBody, ptype, timeline, cost, officialURL *string
	}
	if err := tx.QueryRow(ctx,
		"SELECT regulatory_body, pathway_type, timeline_estimate, cost_estimate_usd, official_application_url FROM credential_pathways WHERE id = $1",
		id,
	).Scan(&prev.regBody, &prev.ptype, &prev.timeline, &prev.cost, &prev.officialURL); err != nil {
		return fmt.Errorf("credentialchecker: update pathway: pre-read: %w", err)
	}

	cmd, err := tx.Exec(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("credentialchecker: update pathway: %w", err)
	}

	if cmd.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}

	// A non-nil PathwaySteps is an intentional steps edit and replaces the
	// CFV row transactionally (§94 CFV/surface integration); a nil value is
	// a lifecycle/scalar patch that must not overwrite CFV with the older
	// typed base.
	if input.PathwaySteps != nil {
		if err := syncPathwayStepsCFV(ctx, tx, id, *input.PathwaySteps, "admin"); err != nil {
			return fmt.Errorf("credentialchecker: update pathway: sync pathway_steps cfv: %w", err)
		}
	}

	// Scalar provenance mirrors — only for values this write changed.
	mirrors := []struct {
		key  string
		in   *string
		prev *string
	}{
		{"regulatory_body", input.RegulatoryBody, prev.regBody},
		{"pathway_type", input.PathwayType, prev.ptype},
		{"timeline_estimate", input.TimelineEstimate, prev.timeline},
		{"cost_estimate", input.CostEstimateUSD, prev.cost},
		{"official_application_url", input.OfficialApplicationURL, prev.officialURL},
	}
	for _, m := range mirrors {
		if m.in == nil || !strPtrDiff(m.prev, m.in) {
			continue
		}
		if err := guideprop.MirrorScalar(ctx, tx, propagationSpec, id, m.key, *m.in, "admin"); err != nil {
			return fmt.Errorf("credentialchecker: update pathway: mirror %s: %w", m.key, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("credentialchecker: update pathway: commit: %w", err)
	}

	return nil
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
	const q = `
SELECT f.id
FROM custom_fields f
JOIN custom_field_groups g ON g.id = f.group_id
WHERE g.slug = 'guide_credential_fields'
  AND f.key = 'pathway_steps'
LIMIT 1
`

	var id pgtype.UUID
	if err := tx.QueryRow(ctx, q).Scan(&id); err != nil {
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
	const q = `
INSERT INTO custom_field_values (
    field_id, entity_type, entity_id, value_json, source, created_at, updated_at
) VALUES ($1, 'credential_pathway', $2, $3, NULLIF($4, ''), now(), now())
ON CONFLICT (field_id, entity_type, entity_id) DO UPDATE
SET value_text = NULL,
    value_number = NULL,
    value_bool = NULL,
    value_date = NULL,
    value_json = EXCLUDED.value_json,
    source = EXCLUDED.source,
    updated_at = now()
`

	if _, err := tx.Exec(ctx, q, fieldID, pathwayID, steps, source); err != nil {
		return fmt.Errorf("credentialchecker: upsert pathway_steps cfv: %w", err)
	}

	return nil
}

// DeletePathway removes a non-published pathway. Published pathways are
// protected — deactivate them instead (is_active=false), same guard as
// eca_guides: agent and admin callers can't hard-delete live content.
// Returns pgx.ErrNoRows if the row does not exist or is published.
func (s *Store) DeletePathway(ctx context.Context, id pgtype.UUID) error {
	const q = `
DELETE FROM credential_pathways
WHERE id = $1 AND status IN ('draft','ai_draft','pending','rejected')
`

	cmd, err := s.pool.Writer.Exec(ctx, q, id)
	if err != nil {
		return fmt.Errorf("credentialchecker: delete pathway: %w", err)
	}

	if cmd.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ApprovePathway marks a pathway as HITL-approved: sets hitl_reviewed_by,
// hitl_reviewed_at = now(), status = 'published', and optional review
// notes. Returns pgx.ErrNoRows if the row does not exist for the platform.
func (s *Store) ApprovePathway(ctx context.Context, id, reviewerID pgtype.UUID, notes *string) error {
	const q = `
UPDATE credential_pathways
SET hitl_reviewed_by = $2,
    hitl_reviewed_at = now(),
    hitl_review_notes = $3,
    status = 'published',
    is_active = true,
    updated_at = now()
WHERE id = $1 AND status IN ('draft','ai_draft','pending')
`

	cmd, err := s.pool.Writer.Exec(ctx, q, id, reviewerID, notes)
	if err != nil {
		return fmt.Errorf("credentialchecker: approve pathway: %w", err)
	}

	if cmd.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// RejectPathway marks a pathway rejected with HITL reviewer attribution.
// Mirrors ecaguide.RejectGuide — the reviewer who rejected is recorded so
// the queue keeps an audit trail (ADR-088).
func (s *Store) RejectPathway(ctx context.Context, id, reviewerID pgtype.UUID, notes *string) error {
	const q = `
UPDATE credential_pathways
SET hitl_reviewed_by = $2,
    hitl_reviewed_at = now(),
    hitl_review_notes = $3,
    status = 'rejected',
    is_active = false,
    updated_at = now()
WHERE id = $1 AND status IN ('draft','ai_draft','pending')
`

	cmd, err := s.pool.Writer.Exec(ctx, q, id, reviewerID, notes)
	if err != nil {
		return fmt.Errorf("credentialchecker: reject pathway: %w", err)
	}

	if cmd.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// CreateNote inserts a community note with an explicit status — new
// submissions are 'pending' so they only appear publicly after admin
// moderation flips them to 'published'.
func (s *Store) CreateNote(ctx context.Context, pathwayID, userID pgtype.UUID, note, status string) (pgtype.UUID, pgtype.Timestamptz, error) {
	const q = `
INSERT INTO credential_community_notes (pathway_id, user_id, note, status)
VALUES ($1, $2, $3, $4)
RETURNING id, created_at
`

	var id pgtype.UUID

	var createdAt pgtype.Timestamptz

	err := s.pool.Writer.QueryRow(ctx, q, pathwayID, userID, note, status).Scan(&id, &createdAt)
	if err != nil {
		return pgtype.UUID{}, pgtype.Timestamptz{}, fmt.Errorf("credentialchecker: create note: %w", err)
	}

	return id, createdAt, nil
}

// CreateProfessionInput holds the fields for inserting a profession.
type CreateProfessionInput struct {
	Slug     string  `json:"slug"`
	Name     string  `json:"name"`
	Category *string `json:"category,omitempty"`
}

// CreateProfession inserts a new credential_professions row.
func (s *Store) CreateProfession(ctx context.Context, in CreateProfessionInput) (ProfessionRow, error) {
	const q = `
INSERT INTO credential_professions (slug, name, category)
VALUES ($1, $2, $3)
RETURNING id, slug, name, category
`

	var r ProfessionRow

	err := s.pool.Writer.QueryRow(ctx, q, in.Slug, in.Name, in.Category).Scan(
		&r.ID, &r.Slug, &r.Name, &r.Category,
	)
	if err != nil {
		return ProfessionRow{}, fmt.Errorf("credentialchecker: create profession: %w", err)
	}

	return r, nil
}

// UpdateProfessionInput holds the mutable fields for a profession update.
type UpdateProfessionInput struct {
	Slug     *string `json:"slug,omitempty"`
	Name     *string `json:"name,omitempty"`
	Category *string `json:"category,omitempty"`
}

// UpdateProfession updates a credential_professions row by id.
func (s *Store) UpdateProfession(ctx context.Context, id pgtype.UUID, in UpdateProfessionInput) (ProfessionRow, error) {
	var (
		sets   []string
		args   []any
		argIdx = 1
	)

	if in.Slug != nil {
		sets = append(sets, fmt.Sprintf("slug = $%d", argIdx))
		args = append(args, *in.Slug)
		argIdx++
	}

	if in.Name != nil {
		sets = append(sets, fmt.Sprintf("name = $%d", argIdx))
		args = append(args, *in.Name)
		argIdx++
	}

	if in.Category != nil {
		sets = append(sets, fmt.Sprintf("category = $%d", argIdx))
		args = append(args, *in.Category)
		argIdx++
	}

	if len(sets) == 0 {
		return s.GetProfessionByID(ctx, id)
	}

	sets = append(sets, "updated_at = now()")
	args = append(args, id)

	q := fmt.Sprintf(
		"UPDATE credential_professions SET %s WHERE id = $%d RETURNING id, slug, name, category",
		strings.Join(sets, ", "),
		argIdx,
	)

	var r ProfessionRow

	err := s.pool.Writer.QueryRow(ctx, q, args...).Scan(
		&r.ID, &r.Slug, &r.Name, &r.Category,
	)
	if err != nil {
		return ProfessionRow{}, fmt.Errorf("credentialchecker: update profession: %w", err)
	}

	return r, nil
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

	col, ok := pathwaySortColumns[key]
	if !ok {
		return "", "", false
	}

	if dir != "asc" {
		dir = "desc"
	}

	return col, dir, true
}

// AdminListNotes returns community notes for the admin moderation queue,
// joined with the author username and pathway context (profession +
// destination) so reviewers can judge the note without a second query.
func (s *Store) AdminListNotes(ctx context.Context, status string, limit, offset int32) ([]CommunityNoteRow, int64, error) {
	var (
		conditions []string
		args       []any
		argIdx     = 1
	)

	conditions = append(conditions, "n.deleted_at IS NULL")

	if status != "" {
		conditions = append(conditions, fmt.Sprintf("n.status = $%d", argIdx))
		args = append(args, status)
		argIdx++
	}

	whereClause := strings.Join(conditions, " AND ")

	listQuery := fmt.Sprintf(`
SELECT n.id, n.pathway_id, n.user_id, u.username AS user_name,
       u.verified AS user_verified, u.verification_type AS user_verification_type,
       n.note, n.upvotes, n.status, n.created_at,
       pr.name AS profession_name, dst.name AS destination_space_name
FROM credential_community_notes n
JOIN credential_pathways p ON p.id = n.pathway_id
JOIN credential_professions pr ON pr.id = p.profession_id
LEFT JOIN spaces dst ON dst.id = p.destination_space_id
LEFT JOIN users u ON u.id = n.user_id
WHERE %s
ORDER BY n.created_at DESC
LIMIT $%d OFFSET $%d
`, whereClause, argIdx, argIdx+1)

	args = append(args, limit, offset)

	rows, err := s.pool.Reader.Query(ctx, listQuery, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("credentialchecker: admin list notes: %w", err)
	}
	defer rows.Close()

	var out []CommunityNoteRow

	for rows.Next() {
		var r CommunityNoteRow
		if err := rows.Scan(
			&r.ID, &r.PathwayID, &r.UserID, &r.UserName,
			&r.UserVerified, &r.UserVerificationType,
			&r.Note, &r.Upvotes, &r.Status, &r.CreatedAt,
			&r.ProfessionName, &r.DestinationSpaceName,
		); err != nil {
			return nil, 0, fmt.Errorf("credentialchecker: scan admin note row: %w", err)
		}

		out = append(out, r)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("credentialchecker: iterate admin note rows: %w", err)
	}

	var total int64

	countQuery := fmt.Sprintf(
		`SELECT COUNT(*) FROM credential_community_notes n WHERE %s`, whereClause)

	if err := s.pool.Reader.QueryRow(ctx, countQuery, args[:len(args)-2]...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("credentialchecker: count admin notes: %w", err)
	}

	return out, total, nil
}

// ModerateNote sets a community note's status ('published' to approve,
// 'rejected' to reject). Returns pgx.ErrNoRows when the note does not
// exist or is already deleted.
func (s *Store) ModerateNote(ctx context.Context, id pgtype.UUID, status string) error {
	cmd, err := s.pool.Writer.Exec(ctx, `
UPDATE credential_community_notes
SET status = $2
WHERE id = $1 AND deleted_at IS NULL
`, id, status)
	if err != nil {
		return fmt.Errorf("credentialchecker: moderate note: %w", err)
	}

	if cmd.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// nullUUID renders a pgtype.UUID for INSERT/UPDATE — an invalid value
// yields nil so the column lands NULL.
func nullUUID(id pgtype.UUID) any {
	if !id.Valid {
		return nil
	}

	return id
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
	const q = `
SELECT id FROM spaces
WHERE level = 'country'
  AND UPPER(geo_code) = UPPER($1)
  AND deleted_at IS NULL
ORDER BY created_at, id
LIMIT 1
`

	var id pgtype.UUID
	if err := s.pool.Reader.QueryRow(ctx, q, geoCode).Scan(&id); err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// PublishedPathwayIDForContent resolves the canonical editorial reverse
// link — the published, active pathway whose guide_id points at this
// content row (conventions/guide-tool-binding.md precedence step 1).
// Returns pgx.ErrNoRows when nothing is canonically bound.
func (s *Store) PublishedPathwayIDForContent(ctx context.Context, contentID pgtype.UUID) (pgtype.UUID, error) {
	const q = `
SELECT id FROM credential_pathways
WHERE guide_id = $1
  AND status = 'published'
  AND is_active = true
ORDER BY created_at, id
LIMIT 1
`

	var id pgtype.UUID
	if err := s.pool.Reader.QueryRow(ctx, q, contentID).Scan(&id); err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// ProfessionIDBySlug resolves a credential_professions row by slug
// (case-insensitive) — the profession field in editorial guides stores
// the slug, matching the ?profession= public filter convention.
func (s *Store) ProfessionIDBySlug(ctx context.Context, slug string) (pgtype.UUID, error) {
	const q = `
SELECT id FROM credential_professions
WHERE LOWER(slug) = LOWER($1)
ORDER BY created_at, id
LIMIT 1
`

	var id pgtype.UUID
	if err := s.pool.Reader.QueryRow(ctx, q, slug).Scan(&id); err != nil {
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
	const q = `
SELECT id FROM credential_pathways
WHERE profession_id = $1
  AND issuing_space_id = $2
  AND destination_space_id = $3
ORDER BY created_at, id
LIMIT 1
`

	var id pgtype.UUID
	if err := s.pool.Writer.QueryRow(ctx, q, professionID, issuingSpaceID, destinationSpaceID).Scan(&id); err != nil {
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

	if _, err := tx.Exec(ctx, `
		UPDATE contents
		SET field_values = COALESCE(field_values, '{}'::jsonb) || jsonb_build_object('pathway_id', $2::text),
		    updated_at = now()
		WHERE id = $1
		  AND content_type = 'guide'
		  AND guide_category = 'credential'
		  AND deleted_at IS NULL`, contentID, pathwayID.String()); err != nil {
		return fmt.Errorf("credentialchecker: backfill guide pathway_id: %w", err)
	}

	// Do not steal a pathway already canonically linked to another editorial
	// guide. COALESCE keeps repeated publication idempotent and preserves the
	// oldest claimed relationship; the new content still carries its explicit
	// mirror for fallback resolution.
	cmd, err := tx.Exec(ctx, `
		UPDATE credential_pathways
		SET guide_id = COALESCE(guide_id, $2), updated_at = now()
		WHERE id = $1`, pathwayID, contentID)
	if err != nil {
		return fmt.Errorf("credentialchecker: link pathway to content: %w", err)
	}
	if cmd.RowsAffected() == 0 {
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

	const q = `
SELECT c.slug FROM contents c
WHERE c.content_type = 'guide'
  AND c.guide_category = 'credential'
  AND c.status = 'published'
  AND c.deleted_at IS NULL
  AND (
      c.field_values->>'pathway_id' = $1
      OR c.id = (SELECT guide_id FROM credential_pathways WHERE id = $1::uuid)
      OR (
          COALESCE(BTRIM(c.field_values->>'pathway_id'), '') = ''
          AND LOWER(c.field_values->>'profession') = LOWER($2::text)
          AND UPPER(c.field_values->>'issuing_country') = UPPER($3::text)
          AND UPPER(c.field_values->>'destination_country') = UPPER($4::text)
      )
  )
ORDER BY (c.field_values->>'pathway_id' = $1) DESC, c.created_at, c.id
LIMIT 1
`

	var slug string
	err := s.pool.Reader.QueryRow(ctx, q, p.ID.String(), p.ProfessionSlug, issGeo, destGeo).Scan(&slug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}

		return "", fmt.Errorf("credentialchecker: guide slug for pathway: %w", err)
	}

	return slug, nil
}
