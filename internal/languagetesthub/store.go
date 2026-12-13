// Package languagetesthub implements the Language Test Preparation Hub
// (§99, ADR-107).
// // The package manages four tables created by migration 000339:
// language_tests (the canonical list of tests: IELTS, OET, TOEFL, PTE,
// CELPIP, Goethe, DELF, other), language_test_requirements (per-platform
// minimum-score requirements keyed by destination space + visa category +
// test), language_test_resources (curated prep resources per test), and
// language_score_stories (user-submitted score stories). It uses direct
// pgx queries because these are new tables without sqlc-generated queries
// yet. Platform scoping uses spaces(id); geo entities use spaces(id) per ADR-053.
// // Ref: japaconnect-engineering/sections/99-language-test-hub.md
// //	japaconnect-engineering/adr/ADR-107-language-test-hub.md
package languagetesthub

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/customfields"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Requirement statuses (§99).
const (
	StatusDraft     = "draft"
	StatusAIDraft   = "ai_draft"
	StatusPending   = "pending"
	StatusPublished = "published"
	StatusRejected  = "rejected"
)

// Resource types (§99).
const (
	ResourceTypeFree      = "free"
	ResourceTypePaid      = "paid"
	ResourceTypeOfficial  = "official"
	ResourceTypeCommunity = "community"
)

// Store is the data-access layer for the Language Test Preparation Hub
// tables. It uses direct pgx queries because the tables are new and have
// no sqlc-generated queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a language test hub store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// ListFieldValuesByTestIDs returns community field values keyed by test ID
// (entity_type='languagetest') in one batched custom_field_values read — the
// canonical source for the §80 Tool Surface Hydration projection.
func (s *Store) ListFieldValuesByTestIDs(ctx context.Context, ids []pgtype.UUID) map[pgtype.UUID]map[string]any {
	return customfields.EntityFieldValuesForEntities(ctx, gen.New(s.pool.Reader), "languagetest", ids)
}

// TestRow holds a single language_tests row.
type TestRow struct {
	ID             pgtype.UUID
	Slug           string
	Name           string
	OfficialURL    *string
	ValidityMonths *int32
}

// RequirementRow holds a joined language_test_requirements +
// language_tests + spaces row, returned by list and admin-list queries.
type RequirementRow struct {
	ID pgtype.UUID

	DestinationSpaceID pgtype.UUID
	DestSpaceName      *string
	DestSpaceCode      *string
	VisaCategory       *string
	TestID             pgtype.UUID
	TestSlug           string
	TestName           string
	MinimumScore       string
	ScoreBreakdown     []byte // jsonb
	Notes              *string
	SourceURL          *string
	Status             string
	IsActive           bool
	AIGenerated        bool
	AIModel            *string
	AIPromptHash       *string
	HITLReviewedBy     pgtype.UUID
	HITLReviewedAt     pgtype.Timestamptz
	HITLReviewNotes    *string
	CreatedAt          pgtype.Timestamptz
	UpdatedAt          pgtype.Timestamptz
}

// ResourceRow holds a single language_test_resources row.
type ResourceRow struct {
	ID pgtype.UUID

	TestID          pgtype.UUID
	Title           string
	ResourceURL     string
	ResourceType    *string
	CommunityRating *string // numeric(3,2) scanned as text
	RatingCount     int32
	CreatedAt       pgtype.Timestamptz
}

// ScoreStoryRow holds a joined language_score_stories + users row.
type ScoreStoryRow struct {
	ID pgtype.UUID

	UserID                 pgtype.UUID
	TestID                 pgtype.UUID
	StartingLevel          *string
	FinalScore             string
	DestinationSpaceID     pgtype.UUID
	DestSpaceName          *string
	PrepDurationWeeks      *int32
	ResourcesUsed          []string
	Advice                 *string
	Status                 string
	CreatedAt              pgtype.Timestamptz
	AuthorName             *string
	AuthorVerified         *bool
	AuthorVerificationType *string
}

// ListTests returns all language_tests rows ordered by id.
// numericFromString binds the domain's decimal-string minimum_score for the
// numeric column — the hand-written queries passed the text representation
// straight through and let PostgreSQL cast it.
// numericText reproduces PostgreSQL's canonical numeric::text rendering
// from the binary pgtype representation — trailing zeros within the column
// scale are preserved (8.50 stays "8.50"), exactly matching what the
// hand-written community_rating::text select produced. NULL rides as nil.
func numericText(n pgtype.Numeric) *string {
	if !n.Valid || n.NaN {
		return nil
	}

	digits := n.Int.String()
	neg := false

	if digits[0] == '-' {
		neg = true
		digits = digits[1:]
	}

	var out string

	switch {
	case n.Exp >= 0:
		out = digits + strings.Repeat("0", int(n.Exp))
	default:
		point := len(digits) + int(n.Exp)
		if point > 0 {
			out = digits[:point] + "." + digits[point:]
		} else {
			out = "0." + strings.Repeat("0", -point) + digits
		}
	}

	if neg {
		out = "-" + out
	}

	return &out
}

func numericFromString(v string) pgtype.Numeric {
	var n pgtype.Numeric
	if v == "" {
		return n
	}
	_ = n.Scan(v)
	return n
}

func numericFromStringPtr(v *string) pgtype.Numeric {
	if v == nil {
		return pgtype.Numeric{}
	}
	return numericFromString(*v)
}

func requirementRowFromGen(id, destinationSpaceID pgtype.UUID, destSpaceName, destSpaceCode, visaCategory *string,
	testID pgtype.UUID, testSlug, testName string, minimumScore string, scoreBreakdown []byte,
	notes, sourceUrl *string, status string, isActive bool, aiGenerated bool,
	aiModel, aiPromptHash *string, hitlReviewedBy pgtype.UUID, hitlReviewedAt pgtype.Timestamptz,
	hitlReviewNotes *string, createdAt, updatedAt pgtype.Timestamptz) RequirementRow {
	return RequirementRow{
		ID: id, DestinationSpaceID: destinationSpaceID, DestSpaceName: destSpaceName,
		DestSpaceCode: destSpaceCode, VisaCategory: visaCategory, TestID: testID,
		TestSlug: testSlug, TestName: testName, MinimumScore: minimumScore,
		ScoreBreakdown: scoreBreakdown, Notes: notes, SourceURL: sourceUrl, Status: status,
		IsActive: isActive, AIGenerated: aiGenerated, AIModel: aiModel, AIPromptHash: aiPromptHash,
		HITLReviewedBy: hitlReviewedBy, HITLReviewedAt: hitlReviewedAt, HITLReviewNotes: hitlReviewNotes,
		CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
}

func (s *Store) ListTests(ctx context.Context) ([]TestRow, error) {
	rows, err := gen.New(s.pool.Reader).ListLanguageTests(ctx)
	if err != nil {
		return nil, fmt.Errorf("languagetesthub: list tests: %w", err)
	}

	out := make([]TestRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, TestRow{ID: row.ID, Slug: row.Slug, Name: row.Name, OfficialURL: row.OfficialUrl, ValidityMonths: row.ValidityMonths})
	}

	return out, nil
}

// GetTestBySlug returns a single language_tests row by its slug.
func (s *Store) GetTestBySlug(ctx context.Context, slug string) (TestRow, error) {
	row, err := gen.New(s.pool.Reader).GetLanguageTestBySlug(ctx, slug)
	if err != nil {
		return TestRow{}, err
	}

	return TestRow{ID: row.ID, Slug: row.Slug, Name: row.Name, OfficialURL: row.OfficialUrl, ValidityMonths: row.ValidityMonths}, nil
}

// GetTestByID returns a single language_tests row by its id.
func (s *Store) GetTestByID(ctx context.Context, id pgtype.UUID) (TestRow, error) {
	row, err := gen.New(s.pool.Reader).GetLanguageTestByID(ctx, id)
	if err != nil {
		return TestRow{}, err
	}

	return TestRow{ID: row.ID, Slug: row.Slug, Name: row.Name, OfficialURL: row.OfficialUrl, ValidityMonths: row.ValidityMonths}, nil
}

// SearchTests searches language_tests by name or slug.
func (s *Store) SearchTests(ctx context.Context, query string, limit int32) ([]TestRow, error) {
	rows, err := gen.New(s.pool.Reader).SearchLanguageTests(ctx, gen.SearchLanguageTestsParams{
		Q:         "%" + query + "%",
		LimitRows: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("languagetesthub: search tests: %w", err)
	}

	out := make([]TestRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, TestRow{ID: row.ID, Slug: row.Slug, Name: row.Name, OfficialURL: row.OfficialUrl, ValidityMonths: row.ValidityMonths})
	}

	return out, nil
}

// ListRequirementsFilter holds the filter parameters for listing
// requirements. DestinationSpaceID and VisaCategory are optional filters
// used by the public requirements endpoint.
type ListRequirementsFilter struct {
	DestinationSpaceID pgtype.UUID // optional
	VisaCategory       string      // optional
	TestID             pgtype.UUID // optional (zero = no filter)
	Status             string      // default: published
	IsActive           *bool       // default: true
	Limit              int32
	Offset             int32
}

// ListRequirements returns published, active requirements for the public
// requirements endpoint, optionally filtered by destination space and
// visa category.
func (s *Store) ListRequirements(ctx context.Context, f ListRequirementsFilter) ([]RequirementRow, error) {
	// is_active is always filtered — default true unless the caller
	// explicitly passes false. Status empty → published-only.
	active := true
	if f.IsActive != nil {
		active = *f.IsActive
	}

	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	rows, err := gen.New(s.pool.Reader).ListLanguageTestRequirements(ctx, gen.ListLanguageTestRequirementsParams{
		Status:       f.Status,
		IsActive:     active,
		DestSpace:    f.DestinationSpaceID,
		VisaCategory: f.VisaCategory,
		TestID:       f.TestID,
		LimitRows:    limit,
		OffsetRows:   offset,
	})
	if err != nil {
		return nil, fmt.Errorf("languagetesthub: list requirements: %w", err)
	}

	out := make([]RequirementRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, requirementRowFromGen(row.ID, row.DestinationSpaceID, row.DestSpaceName, row.DestSpaceCode, row.VisaCategory,
			row.TestID, row.TestSlug, row.TestName, row.MinimumScore, row.ScoreBreakdown,
			row.Notes, row.SourceUrl, row.Status, row.IsActive, row.AiGenerated, row.AiModel, row.AiPromptHash,
			row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes, row.CreatedAt, row.UpdatedAt))
	}

	return out, nil
}

// AdminListRequirementsFilter — AdminListRequirements returns requirements (any status) for the admin
// moderation queue. Supports optional filters by status and destination.
type AdminListRequirementsFilter struct {
	Status             string // optional
	DestinationSpaceID pgtype.UUID
	Q                  string // optional search on test name / notes
	Limit              int32
	Offset             int32
}

// AdminListRequirements returns all requirements (any status) for the
// admin moderation queue.
func (s *Store) AdminListRequirements(ctx context.Context, f AdminListRequirementsFilter) ([]RequirementRow, int64, error) {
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

	rows, err := gen.New(s.pool.Reader).AdminListLanguageRequirements(ctx, gen.AdminListLanguageRequirementsParams{
		Status:     f.Status,
		DestSpace:  f.DestinationSpaceID,
		Q:          f.Q,
		LimitRows:  limit,
		OffsetRows: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("languagetesthub: admin list requirements: %w", err)
	}

	out := make([]RequirementRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, requirementRowFromGen(row.ID, row.DestinationSpaceID, row.DestSpaceName, row.DestSpaceCode, row.VisaCategory,
			row.TestID, row.TestSlug, row.TestName, row.MinimumScore, row.ScoreBreakdown,
			row.Notes, row.SourceUrl, row.Status, row.IsActive, row.AiGenerated, row.AiModel, row.AiPromptHash,
			row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes, row.CreatedAt, row.UpdatedAt))
	}

	total, err := gen.New(s.pool.Reader).CountAdminLanguageRequirements(ctx, gen.CountAdminLanguageRequirementsParams{
		Status:    f.Status,
		DestSpace: f.DestinationSpaceID,
		Q:         f.Q,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("languagetesthub: admin count requirements: %w", err)
	}

	return out, total, nil
}

// CreateRequirementInput holds the fields for inserting a new requirement.
type CreateRequirementInput struct {
	DestinationSpaceID pgtype.UUID
	VisaCategory       *string
	TestID             pgtype.UUID
	MinimumScore       string
	ScoreBreakdown     []byte // jsonb
	Notes              *string
	SourceURL          *string
	Status             string
	IsActive           bool
	AIGenerated        bool
	AIModel            *string
	AIPromptHash       *string
}

// CreateRequirement inserts a new language_test_requirements row and
// returns the inserted row.
func (s *Store) CreateRequirement(ctx context.Context, in CreateRequirementInput) (RequirementRow, error) {
	status := in.Status
	if status == "" {
		status = StatusPublished
	}
	scoreBreakdown := in.ScoreBreakdown
	if scoreBreakdown == nil {
		scoreBreakdown = []byte("null")
	}

	row, err := gen.New(s.pool.Writer).CreateLanguageRequirement(ctx, gen.CreateLanguageRequirementParams{
		DestinationSpaceID: in.DestinationSpaceID,
		VisaCategory:       in.VisaCategory,
		TestID:             in.TestID,
		MinimumScore:       numericFromString(in.MinimumScore),
		ScoreBreakdown:     scoreBreakdown,
		Notes:              in.Notes,
		SourceUrl:          in.SourceURL,
		Status:             status,
		IsActive:           in.IsActive,
		AiGenerated:        in.AIGenerated,
		AiModel:            in.AIModel,
		AiPromptHash:       in.AIPromptHash,
	})
	if err != nil {
		return RequirementRow{}, fmt.Errorf("languagetesthub: create requirement: %w", err)
	}

	r := requirementRowFromGen(row.ID, row.DestinationSpaceID, nil, nil, row.VisaCategory,
		row.TestID, "", "", row.MinimumScore, row.ScoreBreakdown,
		row.Notes, row.SourceUrl, row.Status, row.IsActive, row.AiGenerated, row.AiModel, row.AiPromptHash,
		row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes, row.CreatedAt, row.UpdatedAt)
	if err := s.populateRequirementJoins(ctx, &r); err != nil {
		return RequirementRow{}, err
	}

	return r, nil
}

// populateRequirementJoins fills in the joined test/space columns on a
// RequirementRow using the row's test_id and destination_space_id.
func (s *Store) populateRequirementJoins(ctx context.Context, r *RequirementRow) error {
	row, err := gen.New(s.pool.Reader).GetLanguageRequirementJoins(ctx, gen.GetLanguageRequirementJoinsParams{
		TestID:    r.TestID,
		DestSpace: r.DestinationSpaceID,
	})
	if err != nil {
		return fmt.Errorf("languagetesthub: populate requirement joins: %w", err)
	}

	r.TestSlug = row.Slug
	r.TestName = row.Name
	r.DestSpaceName = row.DestSpaceName
	r.DestSpaceCode = row.DestSpaceCode

	return nil
}

// UpdateRequirementInput holds the mutable fields for a partial update
// of a language_test_requirements row. Nil/zero pointer fields are ignored.
type UpdateRequirementInput struct {
	DestinationSpaceID pgtype.UUID
	VisaCategory       *string
	TestID             pgtype.UUID
	MinimumScore       *string
	ScoreBreakdown     []byte // jsonb
	Notes              *string
	SourceURL          *string
	Status             *string
	IsActive           *bool
	AIGenerated        *bool
	AIModel            *string
	AIPromptHash       *string
}

// GetRequirementByID returns a single language_test_requirements row
// by id, scoped to a platform, with test and destination-space joins.
func (s *Store) GetRequirementByID(ctx context.Context, id pgtype.UUID) (RequirementRow, error) {
	row, err := gen.New(s.pool.Reader).GetLanguageRequirementByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RequirementRow{}, pgx.ErrNoRows
		}

		return RequirementRow{}, fmt.Errorf("languagetesthub: get requirement by id: %w", err)
	}

	return requirementRowFromGen(row.ID, row.DestinationSpaceID, row.DestSpaceName, row.DestSpaceCode, row.VisaCategory,
		row.TestID, row.TestSlug, row.TestName, row.MinimumScore, row.ScoreBreakdown,
		row.Notes, row.SourceUrl, row.Status, row.IsActive, row.AiGenerated, row.AiModel, row.AiPromptHash,
		row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes, row.CreatedAt, row.UpdatedAt), nil
}

// UpdateRequirement applies a platform-scoped partial update to a
// language_test_requirements row. Only non-nil/valid fields in the input
// are changed. It returns the updated row.
func (s *Store) UpdateRequirement(ctx context.Context, id pgtype.UUID, in UpdateRequirementInput) (RequirementRow, error) {
	if !in.DestinationSpaceID.Valid && in.VisaCategory == nil && !in.TestID.Valid &&
		in.MinimumScore == nil && in.ScoreBreakdown == nil && in.Notes == nil &&
		in.SourceURL == nil && in.Status == nil && in.IsActive == nil &&
		in.AIGenerated == nil && in.AIModel == nil && in.AIPromptHash == nil {
		return s.GetRequirementByID(ctx, id)
	}

	row, err := gen.New(s.pool.Writer).UpdateLanguageRequirement(ctx, gen.UpdateLanguageRequirementParams{
		DestinationSpaceID: in.DestinationSpaceID,
		VisaCategory:       in.VisaCategory,
		TestID:             in.TestID,
		MinimumScore:       numericFromStringPtr(in.MinimumScore),
		ScoreBreakdown:     in.ScoreBreakdown,
		Notes:              in.Notes,
		SourceUrl:          in.SourceURL,
		Status:             in.Status,
		IsActive:           in.IsActive,
		AiGenerated:        in.AIGenerated,
		AiModel:            in.AIModel,
		AiPromptHash:       in.AIPromptHash,
		ID:                 id,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RequirementRow{}, pgx.ErrNoRows
		}

		return RequirementRow{}, fmt.Errorf("languagetesthub: update requirement: %w", err)
	}

	r := requirementRowFromGen(row.ID, row.DestinationSpaceID, nil, nil, row.VisaCategory,
		row.TestID, "", "", row.MinimumScore, row.ScoreBreakdown,
		row.Notes, row.SourceUrl, row.Status, row.IsActive, row.AiGenerated, row.AiModel, row.AiPromptHash,
		row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes, row.CreatedAt, row.UpdatedAt)
	if err := s.populateRequirementJoins(ctx, &r); err != nil {
		return RequirementRow{}, err
	}

	return r, nil
}

// DeleteRequirement deletes a language_test_requirements row by id,
// scoped to a platform.
func (s *Store) DeleteRequirement(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).DeleteLanguageRequirement(ctx, id)
	if err != nil {
		return fmt.Errorf("languagetesthub: delete requirement: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ApproveRequirement marks a requirement as reviewed and published by an
// admin (HITL approve). Sets hitl_reviewed_by, hitl_reviewed_at=now(),
// status='published', and optional review notes.
func (s *Store) ApproveRequirement(ctx context.Context, id, reviewerID pgtype.UUID, reviewNotes *string) error {
	cmd, err := gen.New(s.pool.Writer).ApproveLanguageRequirement(ctx, gen.ApproveLanguageRequirementParams{
		Reviewer: reviewerID,
		Notes:    reviewNotes,
		ID:       id,
	})
	if err != nil {
		return fmt.Errorf("languagetesthub: approve requirement: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ListResources returns published resources for a test, ordered by
// community rating descending.
func (s *Store) ListResources(ctx context.Context, testID pgtype.UUID, limit, offset int32) ([]ResourceRow, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	rows, err := gen.New(s.pool.Reader).ListLanguageTestResources(ctx, gen.ListLanguageTestResourcesParams{
		TestID:     testID,
		LimitRows:  limit,
		OffsetRows: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("languagetesthub: list resources: %w", err)
	}

	out := make([]ResourceRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, ResourceRow{
			ID: row.ID, TestID: row.TestID, Title: row.Title, ResourceURL: row.ResourceUrl,
			ResourceType: row.ResourceType, CommunityRating: numericText(row.CommunityRating),
			RatingCount: row.RatingCount, CreatedAt: row.CreatedAt,
		})
	}

	return out, nil
}

// ListStories returns published score stories for a test, optionally
// filtered by destination space, ordered by created_at DESC.
func (s *Store) ListStories(ctx context.Context, testID, destSpaceID pgtype.UUID, limit, offset int32) ([]ScoreStoryRow, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	rows, err := gen.New(s.pool.Reader).ListLanguageScoreStories(ctx, gen.ListLanguageScoreStoriesParams{
		TestID:     testID,
		DestSpace:  destSpaceID,
		LimitRows:  limit,
		OffsetRows: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("languagetesthub: list stories: %w", err)
	}

	out := make([]ScoreStoryRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, ScoreStoryRow{
			ID: row.ID, UserID: row.UserID, TestID: row.TestID, StartingLevel: row.StartingLevel,
			FinalScore: row.FinalScore, DestinationSpaceID: row.DestinationSpaceID, DestSpaceName: row.DestSpaceName,
			PrepDurationWeeks: row.PrepDurationWeeks, ResourcesUsed: row.ResourcesUsed, Advice: row.Advice,
			Status: row.Status, CreatedAt: row.CreatedAt, AuthorName: row.AuthorName,
			AuthorVerified: row.AuthorVerified, AuthorVerificationType: row.AuthorVerificationType,
		})
	}

	return out, nil
}

// CreateStoryInput holds the fields for inserting a new score story.
type CreateStoryInput struct {
	UserID             pgtype.UUID
	TestID             pgtype.UUID
	StartingLevel      *string
	FinalScore         string
	DestinationSpaceID pgtype.UUID
	PrepDurationWeeks  *int32
	ResourcesUsed      []string
	Advice             *string
	Status             string
}

// CreateStory inserts a new language_score_stories row and returns the
// inserted row (with author name joined).
func (s *Store) CreateStory(ctx context.Context, in CreateStoryInput) (ScoreStoryRow, error) {
	status := in.Status
	if status == "" {
		status = StatusPublished
	}

	row, err := gen.New(s.pool.Writer).CreateLanguageScoreStory(ctx, gen.CreateLanguageScoreStoryParams{
		UserID:             in.UserID,
		TestID:             in.TestID,
		StartingLevel:      in.StartingLevel,
		FinalScore:         in.FinalScore,
		DestinationSpaceID: in.DestinationSpaceID,
		PrepDurationWeeks:  in.PrepDurationWeeks,
		ResourcesUsed:      in.ResourcesUsed,
		Advice:             in.Advice,
		Status:             status,
	})
	if err != nil {
		return ScoreStoryRow{}, fmt.Errorf("languagetesthub: create story: %w", err)
	}

	r := ScoreStoryRow{
		ID: row.ID, UserID: row.UserID, TestID: row.TestID, StartingLevel: row.StartingLevel,
		FinalScore: row.FinalScore, DestinationSpaceID: row.DestinationSpaceID,
		PrepDurationWeeks: row.PrepDurationWeeks, ResourcesUsed: row.ResourcesUsed,
		Advice: row.Advice, Status: row.Status, CreatedAt: row.CreatedAt,
	}

	// Populate author name + verification join.
	author, err := gen.New(s.pool.Reader).GetLanguageStoryAuthor(ctx, in.UserID)
	if err != nil {
		return ScoreStoryRow{}, fmt.Errorf("languagetesthub: create story: fetch author: %w", err)
	}

	r.AuthorName = &author.Username
	r.AuthorVerified = &author.Verified
	r.AuthorVerificationType = author.VerificationType

	return r, nil
}

// CreateLanguageTestInput holds the fields for inserting a new language test.
type CreateLanguageTestInput struct {
	Slug           string  `json:"slug"`
	Name           string  `json:"name"`
	OfficialURL    *string `json:"official_url,omitempty"`
	ValidityMonths *int32  `json:"validity_months,omitempty"`
}

// CreateLanguageTest inserts a new language_tests row and returns it.
func (s *Store) CreateLanguageTest(ctx context.Context, in CreateLanguageTestInput) (TestRow, error) {
	row, err := gen.New(s.pool.Writer).CreateLanguageTest(ctx, gen.CreateLanguageTestParams{
		Slug:           in.Slug,
		Name:           in.Name,
		OfficialUrl:    in.OfficialURL,
		ValidityMonths: in.ValidityMonths,
	})
	if err != nil {
		return TestRow{}, fmt.Errorf("languagetesthub: create language test: %w", err)
	}

	return TestRow{ID: row.ID, Slug: row.Slug, Name: row.Name, OfficialURL: row.OfficialUrl, ValidityMonths: row.ValidityMonths}, nil
}

// UpdateLanguageTestInput holds the mutable fields for a language test update.
type UpdateLanguageTestInput struct {
	Slug           *string `json:"slug,omitempty"`
	Name           *string `json:"name,omitempty"`
	OfficialURL    *string `json:"official_url,omitempty"`
	ValidityMonths *int32  `json:"validity_months,omitempty"`
}

// UpdateLanguageTest updates a language_tests row by id.
func (s *Store) UpdateLanguageTest(ctx context.Context, id pgtype.UUID, in UpdateLanguageTestInput) (TestRow, error) {
	if in.Slug == nil && in.Name == nil && in.OfficialURL == nil && in.ValidityMonths == nil {
		return s.GetTestByID(ctx, id)
	}

	row, err := gen.New(s.pool.Writer).UpdateLanguageTest(ctx, gen.UpdateLanguageTestParams{
		Slug:           in.Slug,
		Name:           in.Name,
		OfficialUrl:    in.OfficialURL,
		ValidityMonths: in.ValidityMonths,
		ID:             id,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return TestRow{}, pgx.ErrNoRows
		}

		return TestRow{}, fmt.Errorf("languagetesthub: update language test: %w", err)
	}

	return TestRow{ID: row.ID, Slug: row.Slug, Name: row.Name, OfficialURL: row.OfficialUrl, ValidityMonths: row.ValidityMonths}, nil
}

// DeleteLanguageTest deletes a language_tests row by id.
func (s *Store) DeleteLanguageTest(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).DeleteLanguageTestRow(ctx, id)
	if err != nil {
		return fmt.Errorf("languagetesthub: delete language test: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}
