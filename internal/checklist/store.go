// Package checklist implements the Visa Document Checklist Generator
// (Section 70, ADR-070). Checklist items are extracted from the
// required_documents custom field on published visa guides — no parallel
// document data store. Per-user progress is persisted in checklist_progress.
// // Ref: japaconnect-engineering/sections/70-visa-checklist.md
// //	japaconnect-engineering/adr/ADR-070-visa-document-checklist-generator.md
package checklist

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Store wraps the sqlc-generated Queries for checklist_progress operations
// and provides direct pgx queries against contents + custom_field_values for
// the visa-guide selector and item extraction. It is the data-access layer —
// no business logic here.
type Store struct {
	queries      *gen.Queries
	writeQueries *gen.Queries
	pool         *db.DB
}

// NewStore creates a checklist store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{
		queries:      gen.New(database.Reader),
		writeQueries: gen.New(database.Writer),
		pool:         database,
	}
}

// VisaGuideField holds a single field value extracted from a published visa
// guide's custom_field_values row.
type VisaGuideField struct {
	GuideID   pgtype.UUID
	FieldKey  string
	ValueText string
	ValueJSON []byte
}

// ListPublishedVisaGuideFields queries published visa guides and their
// custom_field_values for the requested field keys (e.g.
// destination_country, visa_type, required_documents). The query joins
// contents with custom_field_values + custom_fields so platform scoping is enforced
// transitively via custom_fields. (BUG-014 pattern).
func (s *Store) ListPublishedVisaGuideFields(ctx context.Context, fieldKeys []string) ([]VisaGuideField, error) {
	if len(fieldKeys) == 0 {
		return nil, nil
	}

	rows, err := gen.New(s.pool.Reader).ListPublishedVisaGuideFields(ctx, fieldKeys)
	if err != nil {
		return nil, fmt.Errorf("checklist: list visa guide fields: %w", err)
	}

	out := make([]VisaGuideField, 0, len(rows))
	for _, row := range rows {
		var f VisaGuideField
		f.GuideID = row.ID
		f.FieldKey = row.Key
		if row.ValueText != nil {
			f.ValueText = *row.ValueText
		}
		f.ValueJSON = row.ValueJson
		out = append(out, f)
	}

	return out, nil
}

// CountrySpace is a country-level Geo Space (§05) used as an origin selector
// option. Only the fields needed by the selector are returned — GeoCode
// (ISO) lets clients scope item filtering against origins lists authored
// with codes rather than slugs.
type CountrySpace struct {
	ID      pgtype.UUID
	Name    string
	Slug    string
	GeoCode string
}

// ListCountrySpaces returns all country-level Geo Spaces for the platform,
// ordered by name. Used to populate the origin selector (§70 step 1).
func (s *Store) ListCountrySpaces(ctx context.Context) ([]CountrySpace, error) {
	rows, err := gen.New(s.pool.Reader).ListChecklistCountrySpaces(ctx)
	if err != nil {
		return nil, fmt.Errorf("checklist: list country spaces: %w", err)
	}

	out := make([]CountrySpace, 0, len(rows))
	for _, row := range rows {
		out = append(out, CountrySpace{ID: row.ID, Name: row.Name, Slug: row.Slug, GeoCode: row.GeoCode})
	}

	return out, nil
}

// GetVisaGuideFields returns the requested field values for a specific
// guide (required_documents + destination_country + visa_type in one round
// trip). Missing field keys simply produce no row — the caller defaults.
func (s *Store) GetVisaGuideFields(ctx context.Context, guideID pgtype.UUID, fieldKeys []string) ([]VisaGuideField, error) {
	if len(fieldKeys) == 0 {
		return nil, nil
	}

	rows, err := gen.New(s.pool.Reader).GetChecklistVisaGuideFields(ctx, gen.GetChecklistVisaGuideFieldsParams{
		GuideID:   guideID,
		FieldKeys: fieldKeys,
	})
	if err != nil {
		return nil, fmt.Errorf("checklist: get visa guide fields: %w", err)
	}

	out := make([]VisaGuideField, 0, len(rows))
	for _, row := range rows {
		var f VisaGuideField
		f.GuideID = row.ID
		f.FieldKey = row.Key
		if row.ValueText != nil {
			f.ValueText = *row.ValueText
		}
		f.ValueJSON = row.ValueJson
		out = append(out, f)
	}

	return out, nil
}

// SelectorVersion returns a version string covering the visa-guide corpus
// (contents rows AND their custom_field_values timestamps — field edits do
// not bump contents.updated_at) plus the country spaces feeding the origin
// step — used to hash the jc:render selector cache key so corpus changes
// mint fresh keys.
func (s *Store) SelectorVersion(ctx context.Context) (string, error) {
	row, err := gen.New(s.pool.Reader).ChecklistSelectorVersion(ctx)
	if err != nil {
		return "", fmt.Errorf("checklist: selector version: %w", err)
	}

	return fmt.Sprintf("%d:%d:%d:%d:%d:%d", row.GuideCount, row.GuideMaxMs, row.FieldMaxMs, row.FieldCount, row.SpaceCount, row.SpaceMaxMs), nil
}

// GetVisaGuideMeta returns the title + effective version of a published visa
// guide: the greatest of contents.updated_at and the guide's
// custom_field_values.updated_at (field edits do not bump the content row),
// PLUS the cfv row count — MAX() alone misses row deletes, so the count is
// hashed into the cache version to catch removals. Feeds the jc:render
// cache key so any edit mints fresh keys.
func (s *Store) GetVisaGuideMeta(ctx context.Context, guideID pgtype.UUID) (string, pgtype.Timestamptz, int64, error) {
	row, err := gen.New(s.pool.Reader).GetChecklistVisaGuideMeta(ctx, guideID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", pgtype.Timestamptz{}, 0, pgx.ErrNoRows
		}

		return "", pgtype.Timestamptz{}, 0, fmt.Errorf("checklist: get visa guide meta: %w", err)
	}

	return row.Title, row.EffectiveUpdatedAt, row.CfvCount, nil
}

// ListChecklistProgress returns all progress rows for a user + guide.
func (s *Store) ListChecklistProgress(ctx context.Context, userID, guideID pgtype.UUID) ([]gen.ChecklistProgress, error) {
	return s.queries.ListChecklistProgressByUserGuide(ctx, gen.ListChecklistProgressByUserGuideParams{
		UserID:  userID,
		GuideID: guideID,
	})
}

// GetSingleProgress returns a single progress row for a user + guide +
// item_key (read pool — safe for display paths).
func (s *Store) GetSingleProgress(ctx context.Context, userID, guideID pgtype.UUID, itemKey string) (gen.ChecklistProgress, error) {
	return s.queries.GetSingleChecklistProgress(ctx, gen.GetSingleChecklistProgressParams{
		UserID:  userID,
		GuideID: guideID,
		ItemKey: itemKey,
	})
}

// GetSingleProgressWriter is the write-pool variant used inside the PATCH
// path so a note-only update reads its own writes under replica lag.
func (s *Store) GetSingleProgressWriter(ctx context.Context, userID, guideID pgtype.UUID, itemKey string) (gen.ChecklistProgress, error) {
	return s.writeQueries.GetSingleChecklistProgress(ctx, gen.GetSingleChecklistProgressParams{
		UserID:  userID,
		GuideID: guideID,
		ItemKey: itemKey,
	})
}

// ListChecklistProgressWriter is the write-pool variant used by the
// completion-award check — the upsert just landed on the Writer, so the
// count must not race a replica.
func (s *Store) ListChecklistProgressWriter(ctx context.Context, userID, guideID pgtype.UUID) ([]gen.ChecklistProgress, error) {
	return s.writeQueries.ListChecklistProgressByUserGuide(ctx, gen.ListChecklistProgressByUserGuideParams{
		UserID:  userID,
		GuideID: guideID,
	})
}

// UpsertChecklistProgress marks a single item complete/incomplete + note.
func (s *Store) UpsertChecklistProgress(ctx context.Context, arg gen.UpsertChecklistProgressParams) (gen.ChecklistProgress, error) {
	return s.writeQueries.UpsertChecklistProgress(ctx, arg)
}

// DeleteChecklistProgress resets all progress for a user + guide.
func (s *Store) DeleteChecklistProgress(ctx context.Context, userID, guideID pgtype.UUID) error {
	return s.writeQueries.DeleteChecklistProgressByUserGuide(ctx, gen.DeleteChecklistProgressByUserGuideParams{
		UserID:  userID,
		GuideID: guideID,
	})
}

// ListProgressGuideIDs returns the distinct guide_ids that carry visa-list
// progress rows — the sweep set for orphaned-row pruning.
func (s *Store) ListProgressGuideIDs(ctx context.Context) ([]pgtype.UUID, error) {
	rows, err := gen.New(s.pool.Reader).ListProgressGuideIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("checklist: progress guide ids: %w", err)
	}

	return rows, nil
}

// DeleteProgressExcept removes progress rows for one user+guide whose
// item_key is not in keepKeys — the orphaned rows left behind when a guide's
// required_documents changed or a guide was deleted. An empty/nil keepKeys
// removes every row for the pair.
func (s *Store) DeleteProgressExcept(ctx context.Context, userID, guideID pgtype.UUID, keepKeys []string) error {
	if keepKeys == nil {
		keepKeys = []string{}
	}

	if err := gen.New(s.pool.Writer).DeleteVisaProgressExcept(ctx, gen.DeleteVisaProgressExceptParams{
		UserID:   userID,
		GuideID:  guideID,
		KeepKeys: keepKeys,
	}); err != nil {
		return fmt.Errorf("checklist: prune progress: %w", err)
	}

	return nil
}

// DeleteGuideProgressExcept removes orphaned progress rows across all users
// of one guide — the admin sweep counterpart of DeleteProgressExcept.
func (s *Store) DeleteGuideProgressExcept(ctx context.Context, guideID pgtype.UUID, keepKeys []string) error {
	if keepKeys == nil {
		keepKeys = []string{}
	}

	if err := gen.New(s.pool.Writer).DeleteGuideVisaProgressExcept(ctx, gen.DeleteGuideVisaProgressExceptParams{
		GuideID:  guideID,
		KeepKeys: keepKeys,
	}); err != nil {
		return fmt.Errorf("checklist: prune guide progress: %w", err)
	}

	return nil
}

// ---------------------------------------------------------------------------
// Admin queries — dynamic WHERE/ORDER BY lives in pgx (sqlc can't emit
// whitelisted dynamic ordering); parameter values stay bound.
// ---------------------------------------------------------------------------

// AdminProgressParams carries the admin list filters. Q matches
// username/email/item_key/guide_title via ILIKE; Sort/Dir are whitelisted
// before reaching SQL.
type AdminProgressParams struct {
	GuideID    pgtype.UUID
	UserID     pgtype.UUID
	Q          string
	Sort       string
	Dir        string
	PageOffset int32
	PageLimit  int32
}

// adminProgressSorts maps the public sort key to a safe SQL column
// expression — user input can never reach ORDER BY directly.
var adminProgressSorts = map[string]string{
	"updated_at":   "cp.updated_at",
	"created_at":   "cp.created_at",
	"completed_at": "cp.completed_at",
	"username":     "u.username",
	"guide":        "COALESCE(c.title, '')",
	"item_key":     "cp.item_key",
	"completed":    "cp.completed",
}

// AdminProgressFilteredRow is one row of the admin progress listing.
type AdminProgressFilteredRow struct {
	ID          pgtype.UUID
	UserID      pgtype.UUID
	GuideID     pgtype.UUID
	GuideTitle  string
	ItemKey     string
	Completed   bool
	CompletedAt pgtype.Timestamptz
	Notes       *string
	UpdatedAt   pgtype.Timestamptz
	Username    string
}

// adminProgressWhere builds the shared WHERE clause + args for the admin
// list/count queries. Returns the clause (with leading ANDs) and the arg
// slice starting after $1=guideID $2=userID $3=q.
func adminProgressWhere(guideID, userID pgtype.UUID, q string) (string, []any) {
	args := []any{guideID, userID, q}
	clause := `
 AND ($1::uuid IS NULL OR cp.guide_id = $1)
 AND ($2::uuid IS NULL OR cp.user_id = $2)
 AND ($3 = '' OR u.username ILIKE '%' || $3 || '%'
      OR u.email ILIKE '%' || $3 || '%'
      OR cp.item_key ILIKE '%' || $3 || '%'
      OR c.title ILIKE '%' || $3 || '%')`

	return clause, args
}

// AdminListProgressFiltered lists progress rows with the full filter/sort
// surface the admin UI sends (guide_id, user_id, q, sort, dir, page).
func (s *Store) AdminListProgressFiltered(ctx context.Context, p AdminProgressParams) ([]AdminProgressFilteredRow, error) {
	// Whitelist validation exactly as the original — unknown sorts fall
	// back to updated_at; dir clamps to DESC unless exactly 'asc'.
	sortKey := p.Sort
	if _, ok := adminProgressSorts[sortKey]; !ok {
		sortKey = "updated_at"
	}

	dir := "desc"
	if p.Dir == "asc" {
		dir = "asc"
	}

	rows, err := gen.New(s.pool.Reader).AdminListChecklistProgressFiltered(ctx, gen.AdminListChecklistProgressFilteredParams{
		GuideID:    p.GuideID,
		UserID:     p.UserID,
		Q:          strings.TrimSpace(p.Q),
		SortKey:    sortKey,
		SortDir:    dir,
		LimitRows:  p.PageLimit,
		OffsetRows: p.PageOffset,
	})
	if err != nil {
		return nil, fmt.Errorf("checklist: admin list progress: %w", err)
	}

	out := make([]AdminProgressFilteredRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, AdminProgressFilteredRow{
			ID: row.ID, UserID: row.UserID, GuideID: row.GuideID, GuideTitle: row.GuideTitle,
			ItemKey: row.ItemKey, Completed: row.Completed, CompletedAt: row.CompletedAt,
			Notes: row.Notes, UpdatedAt: row.UpdatedAt, Username: row.Username,
		})
	}

	return out, nil
}

// AdminCountProgressFiltered counts rows under the same filters.
func (s *Store) AdminCountProgressFiltered(ctx context.Context, guideID, userID pgtype.UUID, q string) (int64, error) {
	total, err := gen.New(s.pool.Reader).AdminCountChecklistProgressFiltered(ctx, gen.AdminCountChecklistProgressFilteredParams{
		GuideID: guideID,
		UserID:  userID,
		Q:       strings.TrimSpace(q),
	})
	if err != nil {
		return 0, fmt.Errorf("checklist: admin count progress: %w", err)
	}

	return total, nil
}

// AdminProgressGuideIDs returns one page of guide_ids that have progress
// rows (most-active first) plus the total distinct-guide count for
// pagination meta.
func (s *Store) AdminProgressGuideIDs(ctx context.Context, offset, limit int32) ([]pgtype.UUID, int64, error) {
	rows, err := gen.New(s.pool.Reader).AdminProgressGuideIDsPage(ctx, gen.AdminProgressGuideIDsPageParams{
		LimitRows:  limit,
		OffsetRows: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("checklist: admin stats guide ids: %w", err)
	}

	total, err := gen.New(s.pool.Reader).AdminProgressGuideCount(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("checklist: admin stats guide count: %w", err)
	}

	return rows, total, nil
}

// AdminPairRow is one user's completed item keys for a guide — the service
// intersects these with the guide's live item set to compute real
// completion rates.
type AdminPairRow struct {
	GuideID  pgtype.UUID
	UserID   pgtype.UUID
	DoneKeys []string
}

// AdminProgressPairs returns per-(guide,user) completed item keys for the
// given guides.
func (s *Store) AdminProgressPairs(ctx context.Context, guideIDs []pgtype.UUID) ([]AdminPairRow, error) {
	if len(guideIDs) == 0 {
		return nil, nil
	}

	rows, err := gen.New(s.pool.Reader).AdminProgressPairs(ctx, guideIDs)
	if err != nil {
		return nil, fmt.Errorf("checklist: admin stats pairs: %w", err)
	}

	out := make([]AdminPairRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, AdminPairRow{GuideID: row.GuideID, UserID: row.UserID, DoneKeys: row.DoneKeys})
	}

	return out, nil
}

// GuideTitles resolves titles + deletion state for a set of guide ids.
// Deleted or missing guides map to ("", true).
func (s *Store) GuideTitles(ctx context.Context, guideIDs []pgtype.UUID) (map[pgtype.UUID]struct {
	Title   string
	Deleted bool
}, error) {
	out := make(map[pgtype.UUID]struct {
		Title   string
		Deleted bool
	}, len(guideIDs))
	if len(guideIDs) == 0 {
		return out, nil
	}

	rows, err := gen.New(s.pool.Reader).ChecklistGuideTitles(ctx, guideIDs)
	if err != nil {
		return nil, fmt.Errorf("checklist: guide titles: %w", err)
	}

	for _, row := range rows {
		out[row.ID] = struct {
			Title   string
			Deleted bool
		}{Title: row.Title, Deleted: row.Deleted}
	}

	return out, nil
}
