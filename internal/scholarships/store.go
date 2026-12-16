// Package scholarships implements the Scholarship Finder surface
// (Section 73, ADR-073). Filterable scholarship finder built on the
// `scholarship` guide category, with a per-user saved scholarships tracker
// and deadline reminder pipeline.
// // Ref: japaconnect-engineering/sections/73-scholarship-finder.md
// //	japaconnect-engineering/adr/ADR-073-scholarship-finder.md
package scholarships

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	slugpkg "github.com/jedafe/japa/internal/slug"
	"github.com/jedafe/japa/internal/worker"
)

// Store wraps the sqlc-generated Queries for the scholarship finder.
type Store struct {
	queries *gen.Queries
	pool    *db.DB
}

// NewStore creates a scholarships store backed by the given database. The
// queries field uses database.Writer (the primary) because the store performs
// both reads and writes — admin CRUD handlers call CreateScholarship,
// UpdateScholarship, and DeleteScholarship directly through s.queries.
func NewStore(database *db.DB) *Store {
	return &Store{
		queries: gen.New(database.Writer),
		pool:    database,
	}
}

// GetScholarship returns a scholarship projection row by its canonical id.
func (s *Store) GetScholarship(ctx context.Context, id pgtype.UUID) (gen.Scholarship, error) {
	row, err := s.queries.GetScholarship(ctx, id)
	if err != nil {
		return gen.Scholarship{}, fmt.Errorf("scholarships: get projection: %w", err)
	}

	return row, nil
}

// GetScholarshipByGuide returns the scholarship projection row linked to an
// editorial contents guide id.
func (s *Store) GetScholarshipByGuide(ctx context.Context, guideID pgtype.UUID) (gen.Scholarship, error) {
	row, err := s.queries.GetScholarshipByGuide(ctx, guideID)
	if err != nil {
		return gen.Scholarship{}, fmt.Errorf("scholarships: get projection by guide: %w", err)
	}

	return row, nil
}

// ListScholarshipDetailsByIDs batch-fetches projection detail rows keyed by
// canonical scholarship id. The generated query intentionally left-joins the
// optional editorial contents row, but only exposes public published guide
// metadata so draft editorial data cannot leak through the tracker.
func (s *Store) ListScholarshipDetailsByIDs(ctx context.Context, ids []pgtype.UUID) ([]gen.ListScholarshipDetailsByIDsRow, error) {
	rows, err := s.queries.ListScholarshipDetailsByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("scholarships: list projection details: %w", err)
	}

	return rows, nil
}

// SaveScholarship persists a user's saved-scholarship record.
func (s *Store) SaveScholarship(ctx context.Context, arg gen.SaveScholarshipParams) (gen.SavedScholarship, error) {
	row, err := s.queries.SaveScholarship(ctx, arg)
	if err != nil {
		return gen.SavedScholarship{}, fmt.Errorf("scholarships: save: %w", err)
	}

	return row, nil
}

// UpdateSavedScholarship updates an existing saved-scholarship record.
func (s *Store) UpdateSavedScholarship(ctx context.Context, arg gen.UpdateSavedScholarshipParams) (gen.SavedScholarship, error) {
	row, err := s.queries.UpdateSavedScholarship(ctx, arg)
	if err != nil {
		return gen.SavedScholarship{}, fmt.Errorf("scholarships: update saved: %w", err)
	}

	return row, nil
}

// DeleteSavedScholarship removes a user's saved-scholarship record.
func (s *Store) DeleteSavedScholarship(ctx context.Context, arg gen.DeleteSavedScholarshipParams) error {
	if err := s.queries.DeleteSavedScholarship(ctx, arg); err != nil {
		return fmt.Errorf("scholarships: delete saved: %w", err)
	}

	return nil
}

// GetSavedScholarship returns a single saved-scholarship record.
func (s *Store) GetSavedScholarship(ctx context.Context, arg gen.GetSavedScholarshipParams) (gen.SavedScholarship, error) {
	row, err := s.queries.GetSavedScholarship(ctx, arg)
	if err != nil {
		return gen.SavedScholarship{}, fmt.Errorf("scholarships: get saved: %w", err)
	}

	return row, nil
}

// ListSavedScholarships returns a user's saved scholarships with pagination.
func (s *Store) ListSavedScholarships(ctx context.Context, arg gen.ListSavedScholarshipsParams) ([]gen.ListSavedScholarshipsRow, error) {
	rows, err := s.queries.ListSavedScholarships(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("scholarships: list saved: %w", err)
	}

	return rows, nil
}

// CountSavedScholarships returns the number of scholarships a user has saved.
func (s *Store) CountSavedScholarships(ctx context.Context, arg gen.CountSavedScholarshipsParams) (int64, error) {
	count, err := s.queries.CountSavedScholarships(ctx, arg)
	if err != nil {
		return 0, fmt.Errorf("scholarships: count saved: %w", err)
	}

	return count, nil
}

// GetSourceByRecordID returns source attribution for a single intel record.
func (s *Store) GetSourceByRecordID(ctx context.Context, recordID pgtype.UUID) (gen.ListSourcesByRecordIDsRow, error) {
	rows, err := s.queries.ListSourcesByRecordIDs(ctx, []pgtype.UUID{recordID})
	if err != nil {
		return gen.ListSourcesByRecordIDsRow{}, fmt.Errorf("scholarships: get source by record id: %w", err)
	}

	if len(rows) == 0 {
		return gen.ListSourcesByRecordIDsRow{}, errors.New("scholarships: source not found")
	}

	return rows[0], nil
}

// MapSourcesByRecordIDs returns a map of source attribution keyed by intel record ID.
func (s *Store) MapSourcesByRecordIDs(ctx context.Context, recordIDs []pgtype.UUID) (map[string]gen.ListSourcesByRecordIDsRow, error) {
	rows, err := s.queries.ListSourcesByRecordIDs(ctx, recordIDs)
	if err != nil {
		return nil, fmt.Errorf("scholarships: map sources by record ids: %w", err)
	}

	m := make(map[string]gen.ListSourcesByRecordIDsRow, len(rows))
	for _, r := range rows {
		m[r.RecordID.String()] = r
	}

	return m, nil
}

// CountUpcomingDeadlines returns the COUNT(*) of saved scholarships whose
// canonical projection target has a non-null structured deadline (admin aggregate).
func (s *Store) CountUpcomingDeadlines(ctx context.Context) (int64, error) {
	n, err := gen.New(s.pool.Reader).CountUpcomingScholarshipDeadlines(ctx)
	if err != nil {
		return 0, fmt.Errorf("scholarships: count upcoming deadlines: %w", err)
	}

	return n, nil
}

// CountReminderLog returns the COUNT(*) of saved scholarships that have had
// a reminder sent (admin aggregate).
func (s *Store) CountReminderLog(ctx context.Context) (int64, error) {
	n, err := gen.New(s.pool.Reader).CountScholarshipReminderLog(ctx)
	if err != nil {
		return 0, fmt.Errorf("scholarships: count reminder log: %w", err)
	}

	return n, nil
}

// CountUniqueSaverUsers returns the COUNT(DISTINCT user_id) of tracker
// owners (admin aggregate).
func (s *Store) CountUniqueSaverUsers(ctx context.Context) (int64, error) {
	n, err := gen.New(s.pool.Reader).CountUniqueScholarshipSavers(ctx)
	if err != nil {
		return 0, fmt.Errorf("scholarships: count unique users: %w", err)
	}

	return n, nil
}

// AdminStatusDistribution returns per-status scholarship counts for the admin dashboard.
func (s *Store) AdminStatusDistribution(ctx context.Context) ([]gen.AdminScholarshipStatusDistributionRow, error) {
	rows, err := s.queries.AdminScholarshipStatusDistribution(ctx)
	if err != nil {
		return nil, fmt.Errorf("scholarships: admin status distribution: %w", err)
	}

	return rows, nil
}

// AdminTopSaved returns the most-saved scholarships for the admin report.
func (s *Store) AdminTopSaved(ctx context.Context, arg gen.AdminScholarshipTopSavedParams) ([]gen.AdminScholarshipTopSavedRow, error) {
	rows, err := s.queries.AdminScholarshipTopSaved(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("scholarships: admin top saved: %w", err)
	}

	return rows, nil
}

// AdminUpcomingDeadlines returns scholarships with upcoming deadlines for the admin report.
func (s *Store) AdminUpcomingDeadlines(ctx context.Context, arg gen.AdminScholarshipUpcomingDeadlinesParams) ([]gen.AdminScholarshipUpcomingDeadlinesRow, error) {
	rows, err := s.queries.AdminScholarshipUpcomingDeadlines(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("scholarships: admin upcoming deadlines: %w", err)
	}

	return rows, nil
}

// AdminReminderLog returns the reminder delivery history for the admin report.
func (s *Store) AdminReminderLog(ctx context.Context, arg gen.AdminScholarshipReminderLogParams) ([]gen.AdminScholarshipReminderLogRow, error) {
	rows, err := s.queries.AdminScholarshipReminderLog(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("scholarships: admin reminder log: %w", err)
	}

	return rows, nil
}

// FindNeedingReminders returns saved scholarships that are due for a reminder.
func (s *Store) FindNeedingReminders(ctx context.Context, batchLimit int32) ([]gen.FindScholarshipsNeedingRemindersRow, error) {
	rows, err := s.queries.FindScholarshipsNeedingReminders(ctx, batchLimit)
	if err != nil {
		return nil, fmt.Errorf("scholarships: find needing reminders: %w", err)
	}

	return rows, nil
}

// MarkReminderSent records that a reminder was sent for a saved scholarship.
func (s *Store) MarkReminderSent(ctx context.Context, id pgtype.UUID) error {
	if err := s.queries.MarkScholarshipReminderSent(ctx, id); err != nil {
		return fmt.Errorf("scholarships: mark reminder sent: %w", err)
	}

	return nil
}

// --- Admin CRUD methods ---

// AdminListScholarships returns a paginated, filtered list of scholarships for
// the admin management page. q is an optional case-insensitive search over
// title/university/country; status is an optional verification_status filter.
// The ID is stamped into the query params.
func (s *Store) AdminListScholarships(ctx context.Context, arg gen.AdminListScholarshipsParams) ([]gen.Scholarship, error) {
	rows, err := s.queries.AdminListScholarships(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("scholarships: admin list: %w", err)
	}

	return rows, nil
}

// AdminCountScholarships returns the total row count for the admin management
// list with the same q + status filter as AdminListScholarships, so the admin
// panel can compute total pages.
func (s *Store) AdminCountScholarships(ctx context.Context, arg gen.AdminCountScholarshipsParams) (int64, error) {
	count, err := s.queries.AdminCountScholarships(ctx, arg)
	if err != nil {
		return 0, fmt.Errorf("scholarships: admin count: %w", err)
	}

	return count, nil
}

// AdminGetScholarship returns a single scholarship by ID for the admin
// management page.
func (s *Store) AdminGetScholarship(ctx context.Context, id pgtype.UUID) (gen.Scholarship, error) {
	row, err := s.queries.GetScholarship(ctx,

		id,
	)
	if err != nil {
		return gen.Scholarship{}, fmt.Errorf("scholarships: admin get: %w", err)
	}

	return row, nil
}

// EnsureUniqueScholarshipSlug appends a numeric suffix (-2, -3, ...) to base
// until no scholarships row uses the candidate. Callers populate Slug before
// AdminCreateScholarship because scholarships.slug is NOT NULL + UNIQUE and
// the insert fails without it.
func (s *Store) EnsureUniqueScholarshipSlug(ctx context.Context, base string) (string, error) {
	return ensureUniqueScholarshipSlug(ctx, s.queries, base)
}

// ensureUniqueScholarshipSlug is the querier-bound form — the admin
// create path runs it inside the transaction that also inserts the guide
// content + media refs, so a projection failure can't leave the guide
// orphaned.
func ensureUniqueScholarshipSlug(ctx context.Context, q *gen.Queries, base string) (string, error) {
	if base == "" {
		return "", fmt.Errorf("scholarships: cannot ensure unique empty slug")
	}

	for attempt := 1; attempt <= 100; attempt++ {
		candidate := base
		if attempt > 1 {
			candidate = slugpkg.WithSuffix(base, attempt)
		}

		exists, err := q.ScholarshipSlugExists(ctx, candidate)
		if err != nil {
			return "", fmt.Errorf("scholarships: check slug %q: %w", candidate, err)
		}

		if !exists {
			return candidate, nil
		}
	}

	return "", fmt.Errorf("scholarships: could not find unique slug after %d attempts", 100)
}

// AdminCreateScholarship creates a new scholarship record. The ID is
// stamped into the query params.
func (s *Store) AdminCreateScholarship(ctx context.Context, arg gen.CreateScholarshipParams) (gen.Scholarship, error) {
	row, err := s.queries.CreateScholarship(ctx, arg)
	if err != nil {
		return gen.Scholarship{}, fmt.Errorf("scholarships: admin create: %w", err)
	}

	worker.EnqueueSearchIndexSync(ctx, "scholarship", row.ID)
	return row, nil
}

// AdminUpdateScholarship updates an existing scholarship record. The
// ID is stamped into the query params.
func (s *Store) AdminUpdateScholarship(ctx context.Context, arg gen.UpdateScholarshipParams) error {
	if err := s.queries.UpdateScholarship(ctx, arg); err != nil {
		return fmt.Errorf("scholarships: admin update: %w", err)
	}

	worker.EnqueueSearchIndexSync(ctx, "scholarship", arg.ID)
	return nil
}

// AdminDeleteScholarship deletes a scholarship record and soft-deletes the
// guide content row it referenced (Rule 11 — user content is soft-deleted, never
// hard-deleted). The ID is stamped into the query params for platform
// isolation. The guide content row is soft-deleted so it stops appearing in the
// finder and content listings without losing audit history.
func (s *Store) AdminDeleteScholarship(ctx context.Context, id pgtype.UUID) error {
	sch, err := s.queries.GetScholarship(ctx,

		id,
	)
	if err != nil {
		return fmt.Errorf("scholarships: admin delete (get): %w", err)
	}

	if sch.GuideID.Valid {
		if err := s.queries.DeleteContent(ctx,
			sch.GuideID,
		); err != nil {
			return fmt.Errorf("scholarships: admin delete (soft-delete guide): %w", err)
		}
	}

	// Existence was verified by the get above — the rows-affected count
	// carries no additional information here.
	if _, err := s.queries.DeleteScholarship(ctx,

		id,
	); err != nil {
		return fmt.Errorf("scholarships: admin delete: %w", err)
	}

	worker.EnqueueSearchIndexSync(ctx, "scholarship", id)
	return nil
}

// UpdateScholarshipInput holds the mutable fields for a scholarship projection
// row update. Pointer/nil or invalid fields mean "leave unchanged"; non-nil
// slices and JSON fields are replaced, with empty JSONB values normalised to
// '{}' so they satisfy the NOT NULL constraint.
type UpdateScholarshipInput struct {
	ID pgtype.UUID `json:"id,omitempty"`

	IntelRecordID        pgtype.UUID     `json:"intel_record_id,omitempty"`
	GuideID              pgtype.UUID     `json:"guide_id,omitempty"`
	SourceURL            *string         `json:"source_url,omitempty"`
	SourceType           *string         `json:"source_type,omitempty"`
	TrustLevel           *int16          `json:"trust_level,omitempty"`
	Title                *string         `json:"title,omitempty"`
	Description          *string         `json:"description,omitempty"`
	Country              *string         `json:"country,omitempty"`
	CountrySpaceID       pgtype.UUID     `json:"country_space_id,omitempty"`
	University           *string         `json:"university,omitempty"`
	DegreeLevel          *string         `json:"degree_level,omitempty"`
	FieldsOfStudy        []string        `json:"fields_of_study,omitempty"`
	EligibleCountries    []string        `json:"eligible_countries,omitempty"`
	Funding              json.RawMessage `json:"funding,omitempty"`
	Deadline             pgtype.Date     `json:"deadline,omitempty"`
	ApplicationURL       *string         `json:"application_url,omitempty"`
	RequiredDocuments    []string        `json:"required_documents,omitempty"`
	MinimumGpa           *float64        `json:"minimum_gpa,omitempty"`
	LanguageRequirements json.RawMessage `json:"language_requirements,omitempty"`
	ConfidenceOverall    *float32        `json:"confidence_overall,omitempty"`
	VerificationStatus   *string         `json:"verification_status,omitempty"`
	FreshnessScore       *int32          `json:"freshness_score,omitempty"`
	OverrideSource       *string         `json:"override_source,omitempty"`
	EditorialOverrides   json.RawMessage `json:"editorial_overrides,omitempty"`
}

// float64ToNumeric converts a float64 to a pgtype.Numeric for the minimum_gpa
// column.
func float64ToNumeric(f float64) pgtype.Numeric {
	var n pgtype.Numeric
	if err := n.Scan(strconv.FormatFloat(f, 'f', -1, 64)); err != nil {
		return pgtype.Numeric{}
	}

	return n
}

// rawJSONB returns a []byte safe to store in a NOT NULL jsonb column. Nil and
// JSON null are normalised to '{}', the same default used by CreateScholarship.
func rawJSONB(r json.RawMessage) []byte {
	if r == nil || string(r) == "null" {
		return []byte("{}")
	}

	return []byte(r)
}

// UpdateScholarship applies a platform-scoped partial update to a scholarship
// projection row. Only non-nil/non-zero fields in the input are written. The
// updated row is returned.
// strPtrNonEmpty returns nil when p is nil or empty — the presence encoding
// strFieldNonEmpty carried into the nullable-parameter form.
func strPtrNonEmpty(p *string) *string {
	if p == nil || *p == "" {
		return nil
	}

	return p
}

// UpdateScholarship applies a platform-scoped partial update to a scholarship
// projection row. Only non-nil/non-zero fields in the input are written. The
// updated row is returned.
func (s *Store) UpdateScholarship(ctx context.Context, id pgtype.UUID, in UpdateScholarshipInput) (gen.Scholarship, error) {
	// Field presence encodes as nullable parameters with COALESCE disarms
	// in the generated query — a NULL parameter leaves the column untouched,
	// exactly like the omitted SET clause. Non-empty-string fields null out
	// when empty; jsonb inputs pre-normalise through rawJSONB; minimum_gpa
	// carries the same numeric conversion the concatenated args did.
	params := gen.UpdateScholarshipFieldsParams{
		ID:                 id,
		SourceUrl:          strPtrNonEmpty(in.SourceURL),
		SourceType:         strPtrNonEmpty(in.SourceType),
		TrustLevel:         in.TrustLevel,
		Title:              in.Title,
		Description:        in.Description,
		Country:            in.Country,
		CountrySpaceID:     in.CountrySpaceID,
		University:         in.University,
		DegreeLevel:        in.DegreeLevel,
		FieldsOfStudy:      in.FieldsOfStudy,
		EligibleCountries:  in.EligibleCountries,
		Deadline:           in.Deadline,
		ApplicationUrl:     in.ApplicationURL,
		RequiredDocuments:  in.RequiredDocuments,
		ConfidenceOverall:  in.ConfidenceOverall,
		VerificationStatus: in.VerificationStatus,
		FreshnessScore:     in.FreshnessScore,
		OverrideSource:     in.OverrideSource,
		IntelRecordID:      in.IntelRecordID,
		GuideID:            in.GuideID,
	}
	if in.Funding != nil {
		params.Funding = json.RawMessage(rawJSONB(in.Funding))
	}
	if in.LanguageRequirements != nil {
		params.LanguageRequirements = json.RawMessage(rawJSONB(in.LanguageRequirements))
	}
	if in.EditorialOverrides != nil {
		params.EditorialOverrides = json.RawMessage(rawJSONB(in.EditorialOverrides))
	}
	if in.MinimumGpa != nil {
		params.MinimumGpa = float64ToNumeric(*in.MinimumGpa)
	}

	gr, err := s.queries.UpdateScholarshipFields(ctx, params)
	if err != nil {
		return gen.Scholarship{}, fmt.Errorf("scholarships: update: %w", err)
	}

	// The RETURNING projection matches the columns the raw scan filled —
	// unprojected model fields (slug et al) stay zero exactly as before.
	row := gen.Scholarship{
		ID:                   gr.ID,
		IntelRecordID:        gr.IntelRecordID,
		GuideID:              gr.GuideID,
		SourceUrl:            gr.SourceUrl,
		SourceType:           gr.SourceType,
		TrustLevel:           gr.TrustLevel,
		Title:                gr.Title,
		Description:          gr.Description,
		Country:              gr.Country,
		CountrySpaceID:       gr.CountrySpaceID,
		University:           gr.University,
		DegreeLevel:          gr.DegreeLevel,
		FieldsOfStudy:        gr.FieldsOfStudy,
		EligibleCountries:    gr.EligibleCountries,
		Funding:              gr.Funding,
		Deadline:             gr.Deadline,
		ApplicationUrl:       gr.ApplicationUrl,
		RequiredDocuments:    gr.RequiredDocuments,
		MinimumGpa:           gr.MinimumGpa,
		LanguageRequirements: gr.LanguageRequirements,
		ConfidenceOverall:    gr.ConfidenceOverall,
		VerificationStatus:   gr.VerificationStatus,
		FreshnessScore:       gr.FreshnessScore,
		OverrideSource:       gr.OverrideSource,
		EditorialOverrides:   gr.EditorialOverrides,
		LastVerifiedAt:       gr.LastVerifiedAt,
		CreatedAt:            gr.CreatedAt,
		UpdatedAt:            gr.UpdatedAt,
	}

	worker.EnqueueSearchIndexSync(ctx, "scholarship", row.ID)
	return row, nil
}

// DeleteScholarship removes a scholarship projection row and soft-deletes the
// linked guide content row for platform isolation.
func (s *Store) DeleteScholarship(ctx context.Context, id pgtype.UUID) error {
	// The companion-guide soft-delete and the scholarship delete must
	// commit together — otherwise a scholarship can vanish while its guide
	// stays live (or the reverse), and a retry duplicates neither.
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		sch, err := q.GetScholarship(ctx,
			id,
		)
		if err != nil {
			return fmt.Errorf("scholarships: delete (get): %w", err)
		}

		if sch.GuideID.Valid {
			if err := q.DeleteContent(ctx,
				sch.GuideID,
			); err != nil {
				return fmt.Errorf("scholarships: delete (soft-delete guide): %w", err)
			}
		}

		rows, err := q.DeleteScholarship(ctx, id)
		if err != nil {
			return fmt.Errorf("scholarships: delete: %w", err)
		}

		if rows == 0 {
			return errors.New("scholarships: delete: no rows affected")
		}

		return nil
	})
	if err != nil {
		return err
	}

	worker.EnqueueSearchIndexSync(ctx, "scholarship", id)
	return nil
}
