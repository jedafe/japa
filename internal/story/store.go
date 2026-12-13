// Package story implements the Community Story Wall (§79, ADR-087).
// // Stories are records in the contents table with content_type = 'story',
// extended by the story_meta companion table for structured fields (origin
// country, destination country, visa category, profession, relocation year,
// challenge/advice fields). The package provides CRUD, filtered listing,
// and admin verification — inheriting reactions, comments, bookmarks, space
// filing, and analytics from the Content Type System (§14).
// // Ref: japaconnect-engineering/sections/79-community-story-wall.md
// //	japaconnect-engineering/adr/ADR-087-community-story-wall.md
package story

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

// Store is the data-access layer for story_meta and story listing queries.
// It uses direct pgx queries because story_meta is a new table without
// sqlc-generated queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a story store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// StoryMeta holds the structured fields for a single story.
// //nolint:revive // exported: stutter naming is intentional.
type StoryMeta struct {
	ID pgtype.UUID

	ContentID          pgtype.UUID
	OriginSpaceID      pgtype.UUID
	DestinationSpaceID pgtype.UUID
	RelocationYear     pgtype.Int2
	VisaCategory       *string
	Profession         *string
	BiggestChallenge   *string
	MostUsefulResource *string
	BestAdvice         *string
	Verified           bool
	AiGenerated        bool
	AiModel            *string
	HitlReviewedBy     pgtype.UUID
	AiGeneratedAt      pgtype.Timestamptz
	HitlReviewedAt     pgtype.Timestamptz
	IsJapabotIndexed   bool
	CreatedAt          pgtype.Timestamptz
	UpdatedAt          pgtype.Timestamptz
}

// StoryRow is the joined result of contents + story_meta + space names,
// returned by list and get-by-slug queries.
// //nolint:revive // exported: stutter naming is intentional.
type StoryRow struct {
	ID pgtype.UUID

	AuthorID           pgtype.UUID
	Title              string
	Slug               string
	Body               string
	BodyHTML           string
	Status             string
	Visibility         string
	ViewCount          int32
	CommentCount       int32
	SeoIndexable       bool
	PublishedAt        pgtype.Timestamptz
	CreatedAt          pgtype.Timestamptz
	UpdatedAt          pgtype.Timestamptz
	OriginSpaceID      pgtype.UUID
	OriginSpaceName    *string
	OriginSpaceCode    *string
	DestSpaceID        pgtype.UUID
	DestSpaceName      *string
	DestSpaceCode      *string
	DestSpaceSlug      *string
	RelocationYear     pgtype.Int2
	VisaCategory       *string
	Profession         *string
	BiggestChallenge   *string
	MostUsefulResource *string
	BestAdvice         *string
	Verified           bool
	DeletedAt          pgtype.Timestamptz
	AuthorName         *string
	AuthorUsername     *string
	AuthorDisplayName  *string
	AuthorAvatar       *string
	// §79 inheritance — stories support reactions/bookmarks like any other
	// content type; wall cards render the engagement counts.
	ReactionCount          int32
	BookmarkCount          int32
	AuthorVerified         bool
	AuthorVerificationType *string
	// Series membership — stories may belong to a blog_series like any other
	// content type (series nav on the single page mirrors the blog layout).
	SeriesID    pgtype.UUID
	SeriesTitle *string
	SeriesSlug  *string
	SeriesPart  pgtype.Int4
	SeriesTotal int64
	// §34 cover media — resolved into signed URLs by the service layer.
	FeaturedImageID       pgtype.UUID
	FeaturedStorageBucket *string
	FeaturedStoragePath   *string
	HeaderImageID         pgtype.UUID
	HeaderStorageBucket   *string
	HeaderStoragePath     *string
}

// CreateStoryMeta inserts a new story_meta row linked to a contents row.
// Upserts on the (content_id, ) unique key — the generic contents
// pipeline's syncStoryMeta may already have created the row (e.g. a story
// created through /create before POST /stories completes its own insert).
// int2ToPtr adapts the nullable smallint relocation year to sqlc's *int16.
func int2Ptr(v pgtype.Int2) *int16 {
	if !v.Valid {
		return nil
	}
	return &v.Int16
}

// ptrToInt2 is the read-side inverse — NULL rides as an invalid Int2 exactly
// as pgx scanned it.
func ptrToInt2(v *int16) pgtype.Int2 {
	if v == nil {
		return pgtype.Int2{}
	}
	return pgtype.Int2{Int16: *v, Valid: true}
}

func strPtr(v string) *string {
	return &v
}

// ptrToInt4 adapts the nullable series-position integer to the domain's
// pgtype.Int4 exactly as pgx scanned NULL.
func ptrToInt4(v *int32) pgtype.Int4 {
	if v == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: *v, Valid: true}
}

func listStoryRowFromGen(row gen.ListStoriesRow) StoryRow {
	return StoryRow{
		ID:                     row.ID,
		AuthorID:               row.AuthorID,
		Title:                  row.Title,
		Slug:                   row.Slug,
		Body:                   row.Body,
		BodyHTML:               row.BodyHtml,
		Status:                 row.Status,
		Visibility:             row.Visibility,
		ViewCount:              row.ViewCount,
		CommentCount:           row.CommentCount,
		PublishedAt:            row.PublishedAt,
		CreatedAt:              row.CreatedAt,
		UpdatedAt:              row.UpdatedAt,
		OriginSpaceID:          row.OriginSpaceID,
		OriginSpaceName:        row.OriginSpaceName,
		OriginSpaceCode:        row.OriginSpaceCode,
		DestSpaceID:            row.DestinationSpaceID,
		DestSpaceName:          strPtr(row.DestSpaceName),
		DestSpaceCode:          row.DestSpaceCode,
		DestSpaceSlug:          strPtr(row.DestSpaceSlug),
		RelocationYear:         ptrToInt2(row.RelocationYear),
		VisaCategory:           row.VisaCategory,
		Profession:             row.Profession,
		BiggestChallenge:       row.BiggestChallenge,
		MostUsefulResource:     row.MostUsefulResource,
		BestAdvice:             row.BestAdvice,
		Verified:               row.Verified,
		AuthorName:             strPtr(row.AuthorName),
		AuthorUsername:         row.AuthorUsername,
		AuthorDisplayName:      row.AuthorDisplayName,
		AuthorAvatar:           row.AuthorAvatar,
		ReactionCount:          row.ReactionCount,
		BookmarkCount:          row.BookmarkCount,
		AuthorVerified:         row.AuthorVerified,
		AuthorVerificationType: row.AuthorVerificationType,
	}
}

func adminStoryRowFromGen(row gen.AdminListStoriesRow) StoryRow {
	return StoryRow{
		ID:                     row.ID,
		AuthorID:               row.AuthorID,
		Title:                  row.Title,
		Slug:                   row.Slug,
		Body:                   row.Body,
		BodyHTML:               row.BodyHtml,
		Status:                 row.Status,
		Visibility:             row.Visibility,
		ViewCount:              row.ViewCount,
		CommentCount:           row.CommentCount,
		PublishedAt:            row.PublishedAt,
		CreatedAt:              row.CreatedAt,
		UpdatedAt:              row.UpdatedAt,
		OriginSpaceID:          row.OriginSpaceID,
		OriginSpaceName:        row.OriginSpaceName,
		OriginSpaceCode:        row.OriginSpaceCode,
		DestSpaceID:            row.DestinationSpaceID,
		DestSpaceName:          strPtr(row.DestSpaceName),
		DestSpaceCode:          row.DestSpaceCode,
		DestSpaceSlug:          strPtr(row.DestSpaceSlug),
		RelocationYear:         ptrToInt2(row.RelocationYear),
		VisaCategory:           row.VisaCategory,
		Profession:             row.Profession,
		BiggestChallenge:       row.BiggestChallenge,
		MostUsefulResource:     row.MostUsefulResource,
		BestAdvice:             row.BestAdvice,
		Verified:               row.Verified,
		AuthorName:             strPtr(row.AuthorName),
		AuthorUsername:         row.AuthorUsername,
		AuthorDisplayName:      row.AuthorDisplayName,
		AuthorAvatar:           row.AuthorAvatar,
		ReactionCount:          row.ReactionCount,
		BookmarkCount:          row.BookmarkCount,
		AuthorVerified:         row.AuthorVerified,
		AuthorVerificationType: row.AuthorVerificationType,
	}
}

func slugStoryRowFromGen(row gen.GetStoryBySlugRow) StoryRow {
	return StoryRow{
		ID:                     row.ID,
		AuthorID:               row.AuthorID,
		Title:                  row.Title,
		Slug:                   row.Slug,
		Body:                   row.Body,
		BodyHTML:               row.BodyHtml,
		Status:                 row.Status,
		Visibility:             row.Visibility,
		ViewCount:              row.ViewCount,
		CommentCount:           row.CommentCount,
		PublishedAt:            row.PublishedAt,
		CreatedAt:              row.CreatedAt,
		UpdatedAt:              row.UpdatedAt,
		OriginSpaceID:          row.OriginSpaceID,
		OriginSpaceName:        row.OriginSpaceName,
		OriginSpaceCode:        row.OriginSpaceCode,
		DestSpaceID:            row.DestinationSpaceID,
		DestSpaceName:          row.DestSpaceName,
		DestSpaceCode:          row.DestSpaceCode,
		DestSpaceSlug:          row.DestSpaceSlug,
		RelocationYear:         ptrToInt2(row.RelocationYear),
		VisaCategory:           row.VisaCategory,
		Profession:             row.Profession,
		BiggestChallenge:       row.BiggestChallenge,
		MostUsefulResource:     row.MostUsefulResource,
		BestAdvice:             row.BestAdvice,
		Verified:               row.Verified,
		AuthorName:             strPtr(row.AuthorName),
		AuthorUsername:         row.AuthorUsername,
		AuthorDisplayName:      row.AuthorDisplayName,
		AuthorAvatar:           row.AuthorAvatar,
		ReactionCount:          row.ReactionCount,
		BookmarkCount:          row.BookmarkCount,
		AuthorVerified:         row.AuthorVerified,
		AuthorVerificationType: row.AuthorVerificationType,
		SeriesID:               row.SeriesID,
		SeriesTitle:            row.SeriesTitle,
		SeriesSlug:             row.SeriesSlug,
		SeriesPart:             ptrToInt4(row.SeriesPart),
		SeriesTotal:            row.SeriesTotal,
		FeaturedImageID:        row.FeaturedImageID,
		FeaturedStorageBucket:  row.FeaturedStorageBucket,
		FeaturedStoragePath:    row.FeaturedStoragePath,
		HeaderImageID:          row.HeaderImageID,
		HeaderStorageBucket:    row.HeaderStorageBucket,
		HeaderStoragePath:      row.HeaderStoragePath,
		SeoIndexable:           row.SeoIndexable,
	}
}

func idStoryRowFromGen(row gen.GetStoryByIDRow) StoryRow {
	return StoryRow{
		ID:                     row.ID,
		AuthorID:               row.AuthorID,
		Title:                  row.Title,
		Slug:                   row.Slug,
		Body:                   row.Body,
		BodyHTML:               row.BodyHtml,
		Status:                 row.Status,
		Visibility:             row.Visibility,
		ViewCount:              row.ViewCount,
		CommentCount:           row.CommentCount,
		PublishedAt:            row.PublishedAt,
		CreatedAt:              row.CreatedAt,
		UpdatedAt:              row.UpdatedAt,
		OriginSpaceID:          row.OriginSpaceID,
		OriginSpaceName:        row.OriginSpaceName,
		OriginSpaceCode:        row.OriginSpaceCode,
		DestSpaceID:            row.DestinationSpaceID,
		DestSpaceName:          row.DestSpaceName,
		DestSpaceCode:          row.DestSpaceCode,
		DestSpaceSlug:          row.DestSpaceSlug,
		RelocationYear:         ptrToInt2(row.RelocationYear),
		VisaCategory:           row.VisaCategory,
		Profession:             row.Profession,
		BiggestChallenge:       row.BiggestChallenge,
		MostUsefulResource:     row.MostUsefulResource,
		BestAdvice:             row.BestAdvice,
		Verified:               row.Verified,
		AuthorName:             strPtr(row.AuthorName),
		AuthorUsername:         row.AuthorUsername,
		AuthorDisplayName:      row.AuthorDisplayName,
		AuthorAvatar:           row.AuthorAvatar,
		ReactionCount:          row.ReactionCount,
		BookmarkCount:          row.BookmarkCount,
		AuthorVerified:         row.AuthorVerified,
		AuthorVerificationType: row.AuthorVerificationType,
		SeriesID:               row.SeriesID,
		SeriesTitle:            row.SeriesTitle,
		SeriesSlug:             row.SeriesSlug,
		SeriesPart:             ptrToInt4(row.SeriesPart),
		SeriesTotal:            row.SeriesTotal,
		FeaturedImageID:        row.FeaturedImageID,
		FeaturedStorageBucket:  row.FeaturedStorageBucket,
		FeaturedStoragePath:    row.FeaturedStoragePath,
		HeaderImageID:          row.HeaderImageID,
		HeaderStorageBucket:    row.HeaderStorageBucket,
		HeaderStoragePath:      row.HeaderStoragePath,
		SeoIndexable:           row.SeoIndexable,
	}
}

func (s *Store) CreateStoryMeta(ctx context.Context, meta StoryMeta) error {
	if err := gen.New(s.pool.Writer).UpsertStoryMeta(ctx, gen.UpsertStoryMetaParams{
		ContentID:          meta.ContentID,
		OriginSpaceID:      meta.OriginSpaceID,
		DestinationSpaceID: meta.DestinationSpaceID,
		RelocationYear:     int2Ptr(meta.RelocationYear),
		VisaCategory:       meta.VisaCategory,
		Profession:         meta.Profession,
		BiggestChallenge:   meta.BiggestChallenge,
		MostUsefulResource: meta.MostUsefulResource,
		BestAdvice:         meta.BestAdvice,
		Verified:           meta.Verified,
		AiGenerated:        meta.AiGenerated,
		AiModel:            meta.AiModel,
		HitlReviewedBy:     meta.HitlReviewedBy,
		AiGeneratedAt:      meta.AiGeneratedAt,
		HitlReviewedAt:     meta.HitlReviewedAt,
		IsJapabotIndexed:   meta.IsJapabotIndexed,
	}); err != nil {
		return fmt.Errorf("story: create story_meta: %w", err)
	}

	return nil
}

// UpdateStoryMeta updates the mutable structured fields on a story_meta row.
// Called when a story is edited. Edits strip verification (verified=false and
// the ADR-088 HITL review trail is cleared) until an admin re-verifies — §79.
func (s *Store) UpdateStoryMeta(ctx context.Context, contentID pgtype.UUID, meta StoryMeta) error {
	if err := gen.New(s.pool.Writer).UpdateStoryMeta(ctx, gen.UpdateStoryMetaParams{
		OriginSpaceID:      meta.OriginSpaceID,
		DestinationSpaceID: meta.DestinationSpaceID,
		RelocationYear:     int2Ptr(meta.RelocationYear),
		VisaCategory:       meta.VisaCategory,
		Profession:         meta.Profession,
		BiggestChallenge:   meta.BiggestChallenge,
		MostUsefulResource: meta.MostUsefulResource,
		BestAdvice:         meta.BestAdvice,
		ContentID:          contentID,
	}); err != nil {
		return fmt.Errorf("story: update story_meta: %w", err)
	}

	return nil
}

// GetCountrySpaceGeoCode returns the geo_code of a country-level space —
// §79 origin/destination pickers only accept country spaces, so a space at
// any other level returns pgx.ErrNoRows (surfaced as a 400). The code keeps
// the content row's source_country/target_country in sync when a story's
// origin or destination changes through POST/PATCH /stories.
func (s *Store) GetCountrySpaceGeoCode(ctx context.Context, spaceID pgtype.UUID) (string, error) {
	code, err := gen.New(s.pool.Reader).GetCountrySpaceGeoCode(ctx, spaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", pgx.ErrNoRows
		}

		return "", fmt.Errorf("story: get space geo code: %w", err)
	}

	if code == nil {
		return "", nil
	}

	return *code, nil
}

// PruneContentSpacesExcept removes content_spaces rows that do not match the
// given space. Stories file in exactly one space — their destination country
// (§79) — so on a destination change the previous filing must not linger as
// an "additional" space (the generic UpdateContentSpaces preserves additional
// rows, which is correct for multi-space content but not for stories).
func (s *Store) PruneContentSpacesExcept(ctx context.Context, contentID, keepSpaceID pgtype.UUID) error {
	// content_spaces has no column — the platform scope is enforced
	// by joining through contents.
	if err := gen.New(s.pool.Writer).PruneStoryContentSpacesExcept(ctx, gen.PruneStoryContentSpacesExceptParams{
		ContentID:   contentID,
		KeepSpaceID: keepSpaceID,
	}); err != nil {
		return fmt.Errorf("story: prune content_spaces: %w", err)
	}

	return nil
}

// GetStoryMeta retrieves the story_meta row for a given content_id.
func (s *Store) GetStoryMeta(ctx context.Context, contentID pgtype.UUID) (StoryMeta, error) {
	row, err := gen.New(s.pool.Reader).GetStoryMeta(ctx, contentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return StoryMeta{}, pgx.ErrNoRows
		}

		return StoryMeta{}, fmt.Errorf("story: get story_meta: %w", err)
	}

	return StoryMeta{
		ID: row.ID, ContentID: row.ContentID, OriginSpaceID: row.OriginSpaceID,
		DestinationSpaceID: row.DestinationSpaceID, RelocationYear: ptrToInt2(row.RelocationYear),
		VisaCategory: row.VisaCategory, Profession: row.Profession,
		BiggestChallenge: row.BiggestChallenge, MostUsefulResource: row.MostUsefulResource,
		BestAdvice: row.BestAdvice, Verified: row.Verified,
		AiGenerated: row.AiGenerated, AiModel: row.AiModel,
		HitlReviewedBy: row.HitlReviewedBy, AiGeneratedAt: row.AiGeneratedAt,
		HitlReviewedAt: row.HitlReviewedAt, IsJapabotIndexed: row.IsJapabotIndexed,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}, nil
}

// VerifyStory marks a story as verified by an admin. Sets hitl_reviewed_by
// and hitl_reviewed_at per ADR-088 HITL review audit trail.
func (s *Store) VerifyStory(ctx context.Context, contentID, adminUserID pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).VerifyStoryMeta(ctx, gen.VerifyStoryMetaParams{
		HitlReviewedBy: adminUserID,
		ContentID:      contentID,
	})
	if err != nil {
		return fmt.Errorf("story: verify story: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// UnverifyStory marks a story as unverified by an admin (story.verify
// permission). Clears the verified flag and the HITL review audit trail.
func (s *Store) UnverifyStory(ctx context.Context, contentID pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).UnverifyStoryMeta(ctx, contentID)
	if err != nil {
		return fmt.Errorf("story: unverify story: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ListStoriesFilter holds the filter parameters for listing stories.
type ListStoriesFilter struct {
	OriginSpaceID pgtype.UUID // optional
	DestSpaceID   pgtype.UUID // optional
	VisaCategory  string      // optional
	Profession    string      // optional
	Sort          string      // "top" | "latest" (default: latest)
	Status        string      // filter by status (default: published)
	// Visibility gating (§14): zero RequesterID = guest — only public stories.
	// Members-visible stories require CanSeeMembers; private ones require the
	// requester to be the author or a moderator (CanSeePrivate).
	RequesterID   pgtype.UUID
	CanSeeMembers bool
	CanSeePrivate bool
	Limit         int32
	Offset        int32
}

// ListStories returns a paginated, filtered list of published stories.
// The query joins contents + story_meta + spaces (origin + destination) +
// users (author name/avatar). Sort "top" orders by view_count + comment_count;
// "latest" orders by published_at DESC.
func (s *Store) ListStories(ctx context.Context, f ListStoriesFilter) ([]StoryRow, int64, error) {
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

	// Escape LIKE metacharacters — user input must match literally,
	// not act as a wildcard pattern. Wildcards wrap here exactly as the
	// dynamic builder wrapped them.
	profession := ""
	if f.Profession != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Profession)
		profession = "%" + escaped + "%"
	}

	sortKey := f.Sort
	if sortKey != "top" {
		sortKey = ""
	}

	params := gen.ListStoriesParams{
		Status:        f.Status,
		OriginSpaceID: f.OriginSpaceID,
		DestSpaceID:   f.DestSpaceID,
		VisaCategory:  f.VisaCategory,
		Profession:    profession,
		RequesterID:   f.RequesterID,
		CanSeeMembers: f.CanSeeMembers,
		CanSeePrivate: f.CanSeePrivate,
		SortKey:       sortKey,
		LimitRows:     limit,
		OffsetRows:    offset,
	}

	rows, err := gen.New(s.pool.Reader).ListStories(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("story: list stories: %w", err)
	}

	out := make([]StoryRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, listStoryRowFromGen(row))
	}

	total, err := gen.New(s.pool.Reader).CountStories(ctx, gen.CountStoriesParams{
		Status:        params.Status,
		OriginSpaceID: params.OriginSpaceID,
		DestSpaceID:   params.DestSpaceID,
		VisaCategory:  params.VisaCategory,
		Profession:    params.Profession,
		RequesterID:   params.RequesterID,
		CanSeeMembers: params.CanSeeMembers,
		CanSeePrivate: params.CanSeePrivate,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("story: count stories: %w", err)
	}

	return out, total, nil
}

// GetStoryBySlug returns a single story by its slug (any status), joining
// contents + story_meta + spaces + users. Status and visibility gating are
// enforced by the caller (HandleGetBySlug): published stories are gated by
// §14 visibility; non-published stories are author- or moderator-only (§79).
func (s *Store) GetStoryBySlug(ctx context.Context, slug string) (StoryRow, error) {
	row, err := gen.New(s.pool.Reader).GetStoryBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return StoryRow{}, pgx.ErrNoRows
		}

		return StoryRow{}, fmt.Errorf("story: get by slug: %w", err)
	}

	return slugStoryRowFromGen(row), nil
}

// GetStoryByID returns a single story by its content_id (any status), joining
// contents + story_meta + spaces + users. Used by Submit/EditOwn to return a
// fully-populated DTO with origin/destination space names and author info.
func (s *Store) GetStoryByID(ctx context.Context, contentID pgtype.UUID) (StoryRow, error) {
	row, err := gen.New(s.pool.Reader).GetStoryByID(ctx, contentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return StoryRow{}, pgx.ErrNoRows
		}

		return StoryRow{}, fmt.Errorf("story: get by id: %w", err)
	}

	return idStoryRowFromGen(row), nil
}

// AdminListStoriesFilter holds filter parameters for the admin moderation list.
type AdminListStoriesFilter struct {
	Status      string      // optional: filter by content status
	Verified    *bool       // optional: filter by verified state
	Q           string      // optional: search title
	Sort        string      // "latest" (default), "oldest", "title"
	DestSpaceID pgtype.UUID // optional: filter by destination country
	Deleted     string      // "": live only, "only": deleted only, "all": both
	Limit       int32
	Offset      int32
}

// AdminListStories returns all stories (any status) for the moderation queue.
func (s *Store) AdminListStories(ctx context.Context, f AdminListStoriesFilter) ([]StoryRow, int64, error) {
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

	sortKey := f.Sort
	if sortKey != "oldest" && sortKey != "title" {
		sortKey = ""
	}

	params := gen.AdminListStoriesParams{
		Deleted:     f.Deleted,
		Status:      f.Status,
		Verified:    f.Verified,
		Q:           f.Q,
		DestSpaceID: f.DestSpaceID,
		SortKey:     sortKey,
		LimitRows:   limit,
		OffsetRows:  offset,
	}

	rows, err := gen.New(s.pool.Reader).AdminListStories(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("story: admin list stories: %w", err)
	}

	out := make([]StoryRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, adminStoryRowFromGen(row))
	}

	total, err := gen.New(s.pool.Reader).AdminCountStories(ctx, gen.AdminCountStoriesParams{
		Deleted:     params.Deleted,
		Status:      params.Status,
		Verified:    params.Verified,
		Q:           params.Q,
		DestSpaceID: params.DestSpaceID,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("story: admin count stories: %w", err)
	}

	return out, total, nil
}
