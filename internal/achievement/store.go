// Package achievement implements the Community Achievement Feed (§89, ADR-097).
// // Achievements are records in the contents table with
// content_type = 'achievement', extended by the achievement_meta companion
// table for structured fields (milestone type, destination/origin space,
// anonymity flag). The package provides CRUD, filtered listing, a Space
// widget, and admin moderation — inheriting reactions, comments, bookmarks,
// space filing, and analytics from the Content Type System (§14).
// // Ref: japaconnect-engineering/sections/89-community-achievement-feed.md
// //	japaconnect-engineering/adr/ADR-097-community-achievement-feed.md
package achievement

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Store is the data-access layer for achievement_meta and achievement listing
// queries. It uses direct pgx queries because achievement_meta is a new table
// without sqlc-generated queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates an achievement store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// AchievementMeta holds the structured fields for a single achievement.
// //nolint:revive // exported: stutter naming is intentional.
type AchievementMeta struct {
	ID pgtype.UUID

	ContentID          pgtype.UUID
	MilestoneType      *string
	DestinationSpaceID pgtype.UUID
	OriginSpaceID      pgtype.UUID
	IsAnonymous        bool
	CreatedAt          pgtype.Timestamptz
}

// AchievementRow is the joined result of contents + achievement_meta + spaces
// + users, returned by list and get-by-slug queries.
// //nolint:revive // exported: stutter naming is intentional.
type AchievementRow struct {
	ID pgtype.UUID

	AuthorID               pgtype.UUID
	Title                  string
	Slug                   string
	Body                   string
	BodyHTML               string
	Status                 string
	Visibility             string
	ViewCount              int32
	CommentCount           int32
	ReactionCount          int32
	SeoIndexable           bool
	PublishedAt            pgtype.Timestamptz
	CreatedAt              pgtype.Timestamptz
	UpdatedAt              pgtype.Timestamptz
	MilestoneType          *string
	OriginSpaceID          pgtype.UUID
	OriginSpaceName        *string
	OriginSpaceCode        *string
	DestSpaceID            pgtype.UUID
	DestSpaceName          *string
	DestSpaceCode          *string
	IsAnonymous            bool
	AuthorName             *string
	AuthorAvatar           *string
	AuthorVerified         *bool
	AuthorVerificationType *string
}

// GetSpaceLevel returns the level ('country', 'state', 'city', etc.) of the
// space identified by id, or pgx.ErrNoRows if not found. Used by the service
// to validate that destination_space_id is a country-level space (§89).
func (s *Store) GetSpaceLevel(ctx context.Context, id pgtype.UUID) (string, error) {
	level, err := gen.New(s.pool.Reader).GetAchievementSpaceLevel(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", pgx.ErrNoRows
		}

		return "", fmt.Errorf("achievement: get space level: %w", err)
	}

	return level, nil
}

// CreateMeta inserts a new achievement_meta row linked to a contents row.
func (s *Store) CreateMeta(ctx context.Context, meta AchievementMeta) error {
	if err := gen.New(s.pool.Writer).CreateAchievementMeta(ctx, gen.CreateAchievementMetaParams{
		ContentID:          meta.ContentID,
		MilestoneType:      meta.MilestoneType,
		DestinationSpaceID: meta.DestinationSpaceID,
		OriginSpaceID:      meta.OriginSpaceID,
		IsAnonymous:        meta.IsAnonymous,
	}); err != nil {
		return fmt.Errorf("achievement: create achievement_meta: %w", err)
	}

	return nil
}

// GetMeta retrieves the achievement_meta row for a given content_id.
func (s *Store) GetMeta(ctx context.Context, contentID pgtype.UUID) (AchievementMeta, error) {
	row, err := gen.New(s.pool.Reader).GetAchievementMeta(ctx, contentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AchievementMeta{}, pgx.ErrNoRows
		}

		return AchievementMeta{}, fmt.Errorf("achievement: get achievement_meta: %w", err)
	}

	return AchievementMeta{
		ID: row.ID, ContentID: row.ContentID, MilestoneType: strPtr(row.MilestoneType),
		DestinationSpaceID: row.DestinationSpaceID, OriginSpaceID: row.OriginSpaceID,
		IsAnonymous: row.IsAnonymous, CreatedAt: row.CreatedAt,
	}, nil
}

// UpdateMeta updates the mutable structured fields on an achievement_meta row.
// Called when the author edits their achievement.
func (s *Store) UpdateMeta(ctx context.Context, contentID pgtype.UUID, meta AchievementMeta) error {
	if err := gen.New(s.pool.Writer).UpdateAchievementMeta(ctx, gen.UpdateAchievementMetaParams{
		MilestoneType:      meta.MilestoneType,
		DestinationSpaceID: meta.DestinationSpaceID,
		OriginSpaceID:      meta.OriginSpaceID,
		IsAnonymous:        meta.IsAnonymous,
		ContentID:          contentID,
	}); err != nil {
		return fmt.Errorf("achievement: update achievement_meta: %w", err)
	}

	return nil
}

// ListAchievementsFilter holds the filter parameters for listing achievements.
type ListAchievementsFilter struct {
	DestSpaceID   pgtype.UUID // optional
	MilestoneType string      // optional
	Sort          string      // "top" | "latest" (default: latest)
	Status        string      // filter by status (default: published)
	Limit         int32
	Offset        int32
}

// ListAchievements returns a paginated, filtered list of published
// achievements. The query joins contents + achievement_meta + spaces
// (origin + destination) + users (author name/avatar). Sort "top" orders by
// view_count + reaction count; "latest" orders by published_at DESC.
func (s *Store) ListAchievements(ctx context.Context, f ListAchievementsFilter) ([]AchievementRow, int64, error) {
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

	sortKey := f.Sort
	if sortKey != "top" {
		sortKey = ""
	}

	params := gen.ListAchievementsParams{
		Status:        f.Status,
		DestSpaceID:   f.DestSpaceID,
		MilestoneType: f.MilestoneType,
		SortKey:       sortKey,
		LimitRows:     limit,
		OffsetRows:    offset,
	}

	rows, err := gen.New(s.pool.Reader).ListAchievements(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("achievement: list achievements: %w", err)
	}

	out := make([]AchievementRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, listAchievementRowFromGen(row))
	}

	total, err := gen.New(s.pool.Reader).CountAchievements(ctx, gen.CountAchievementsParams{
		Status:        params.Status,
		DestSpaceID:   params.DestSpaceID,
		MilestoneType: params.MilestoneType,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("achievement: count achievements: %w", err)
	}

	return out, total, nil
}


func strPtr(v string) *string {
	return &v
}

// achievementRowFromParts maps one generated row to the domain shape; the
// count subquery arrives as bigint exactly as pgx scanned it into int32.
func achievementRowFromParts(id, authorID pgtype.UUID, title, slug, body, bodyHTML,
	status, visibility string, viewCount, commentCount int32, reactionCount int64,
	publishedAt, createdAt, updatedAt pgtype.Timestamptz,
	milestoneType string, originSpaceID pgtype.UUID, originSpaceName, originSpaceCode *string,
	destSpaceID pgtype.UUID, destSpaceName string, destSpaceCode *string,
	isAnonymous bool, authorName, authorAvatar *string, authorVerified *bool,
	authorVerificationType *string, seoIndexable bool) AchievementRow {
	return AchievementRow{
		ID: id, AuthorID: authorID, Title: title, Slug: slug, Body: body, BodyHTML: bodyHTML,
		Status: status, Visibility: visibility, ViewCount: viewCount, CommentCount: commentCount,
		ReactionCount: int32(reactionCount), SeoIndexable: seoIndexable,
		PublishedAt: publishedAt, CreatedAt: createdAt, UpdatedAt: updatedAt,
		MilestoneType: strPtr(milestoneType), OriginSpaceID: originSpaceID,
		OriginSpaceName: originSpaceName, OriginSpaceCode: originSpaceCode,
		DestSpaceID: destSpaceID, DestSpaceName: strPtr(destSpaceName), DestSpaceCode: destSpaceCode,
		IsAnonymous: isAnonymous, AuthorName: authorName, AuthorAvatar: authorAvatar,
		AuthorVerified: authorVerified, AuthorVerificationType: authorVerificationType,
	}
}

func listAchievementRowFromGen(row gen.ListAchievementsRow) AchievementRow {
	return achievementRowFromParts(row.ID, row.AuthorID, row.Title, row.Slug, row.Body, row.BodyHtml,
		row.Status, row.Visibility, row.ViewCount, row.CommentCount, row.ReactionCount,
		row.PublishedAt, row.CreatedAt, row.UpdatedAt, row.MilestoneType, row.OriginSpaceID,
		row.OriginSpaceName, row.OriginSpaceCode, row.DestinationSpaceID, row.DestSpaceName,
		row.DestSpaceCode, row.IsAnonymous, row.AuthorName, row.AuthorAvatar, row.AuthorVerified,
		row.AuthorVerificationType, row.SeoIndexable)
}

func slugAchievementRowFromGen(row gen.GetAchievementBySlugRow) AchievementRow {
	return achievementRowFromParts(row.ID, row.AuthorID, row.Title, row.Slug, row.Body, row.BodyHtml,
		row.Status, row.Visibility, row.ViewCount, row.CommentCount, row.ReactionCount,
		row.PublishedAt, row.CreatedAt, row.UpdatedAt, row.MilestoneType, row.OriginSpaceID,
		row.OriginSpaceName, row.OriginSpaceCode, row.DestinationSpaceID, row.DestSpaceName,
		row.DestSpaceCode, row.IsAnonymous, row.AuthorName, row.AuthorAvatar, row.AuthorVerified,
		row.AuthorVerificationType, row.SeoIndexable)
}

func idAchievementRowFromGen(row gen.GetAchievementByIDRow) AchievementRow {
	return achievementRowFromParts(row.ID, row.AuthorID, row.Title, row.Slug, row.Body, row.BodyHtml,
		row.Status, row.Visibility, row.ViewCount, row.CommentCount, row.ReactionCount,
		row.PublishedAt, row.CreatedAt, row.UpdatedAt, row.MilestoneType, row.OriginSpaceID,
		row.OriginSpaceName, row.OriginSpaceCode, row.DestinationSpaceID, row.DestSpaceName,
		row.DestSpaceCode, row.IsAnonymous, row.AuthorName, row.AuthorAvatar, row.AuthorVerified,
		row.AuthorVerificationType, row.SeoIndexable)
}

func anyStatusAchievementRowFromGen(row gen.GetAchievementByIDAnyStatusRow) AchievementRow {
	return achievementRowFromParts(row.ID, row.AuthorID, row.Title, row.Slug, row.Body, row.BodyHtml,
		row.Status, row.Visibility, row.ViewCount, row.CommentCount, row.ReactionCount,
		row.PublishedAt, row.CreatedAt, row.UpdatedAt, row.MilestoneType, row.OriginSpaceID,
		row.OriginSpaceName, row.OriginSpaceCode, row.DestinationSpaceID, row.DestSpaceName,
		row.DestSpaceCode, row.IsAnonymous, row.AuthorName, row.AuthorAvatar, row.AuthorVerified,
		row.AuthorVerificationType, row.SeoIndexable)
}

func spaceAchievementRowFromGen(row gen.ListAchievementsBySpaceRow) AchievementRow {
	return achievementRowFromParts(row.ID, row.AuthorID, row.Title, row.Slug, row.Body, row.BodyHtml,
		row.Status, row.Visibility, row.ViewCount, row.CommentCount, row.ReactionCount,
		row.PublishedAt, row.CreatedAt, row.UpdatedAt, row.MilestoneType, row.OriginSpaceID,
		row.OriginSpaceName, row.OriginSpaceCode, row.DestinationSpaceID, row.DestSpaceName,
		row.DestSpaceCode, row.IsAnonymous, row.AuthorName, row.AuthorAvatar, row.AuthorVerified,
		row.AuthorVerificationType, row.SeoIndexable)
}

func adminAchievementRowFromGen(row gen.AdminListAchievementsRow) AchievementRow {
	return achievementRowFromParts(row.ID, row.AuthorID, row.Title, row.Slug, row.Body, row.BodyHtml,
		row.Status, row.Visibility, row.ViewCount, row.CommentCount, row.ReactionCount,
		row.PublishedAt, row.CreatedAt, row.UpdatedAt, row.MilestoneType, row.OriginSpaceID,
		row.OriginSpaceName, row.OriginSpaceCode, row.DestinationSpaceID, row.DestSpaceName,
		row.DestSpaceCode, row.IsAnonymous, row.AuthorName, row.AuthorAvatar, row.AuthorVerified,
		row.AuthorVerificationType, row.SeoIndexable)
}


// GetBySlug returns a single achievement by its slug. Only published
// achievements are visible to the public; an unpublished (e.g. admin-
// moderated) achievement is only visible to its own author. Pass a zero
// (invalid) viewerID for anonymous access. Joins contents + achievement_meta
// + spaces + users.
func (s *Store) GetBySlug(ctx context.Context, slug string, viewerID pgtype.UUID) (AchievementRow, error) {
	row, err := gen.New(s.pool.Reader).GetAchievementBySlug(ctx, gen.GetAchievementBySlugParams{
		Slug:     slug,
		ViewerID: viewerID,
	})
	if err != nil {
		return AchievementRow{}, fmt.Errorf("achievement: get by slug: %w", err)
	}

	return slugAchievementRowFromGen(row), nil
}

// GetByID returns a single achievement by its content id, with the same
// published-or-author visibility rule as GetBySlug. Used by the
// submit/edit response paths so every mutation returns the complete DTO
// (reaction_count, space names, author info) instead of the partial
// metaToDTO shape.
func (s *Store) GetByID(ctx context.Context, contentID, viewerID pgtype.UUID) (AchievementRow, error) {
	row, err := gen.New(s.pool.Reader).GetAchievementByID(ctx, gen.GetAchievementByIDParams{
		ID:       contentID,
		ViewerID: viewerID,
	})
	if err != nil {
		return AchievementRow{}, fmt.Errorf("achievement: get by id: %w", err)
	}

	return idAchievementRowFromGen(row), nil
}

// GetByIDAnyStatus returns a single achievement by its content id regardless
// of publication status. For admin/moderation response paths only — the
// caller must hold the achievement.moderate permission (enforced at the
// route level).
func (s *Store) GetByIDAnyStatus(ctx context.Context, contentID pgtype.UUID) (AchievementRow, error) {
	row, err := gen.New(s.pool.Reader).GetAchievementByIDAnyStatus(ctx, contentID)
	if err != nil {
		return AchievementRow{}, fmt.Errorf("achievement: get by id (admin): %w", err)
	}

	return anyStatusAchievementRowFromGen(row), nil
}

// ListBySpace returns published achievements filed in the Space identified by
// its slug, for the Space widget. Ordered by published_at DESC.
func (s *Store) ListBySpace(ctx context.Context, spaceSlug string, limit int32) ([]AchievementRow, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}

	rows, err := gen.New(s.pool.Reader).ListAchievementsBySpace(ctx, gen.ListAchievementsBySpaceParams{
		Slug:      spaceSlug,
		LimitRows: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("achievement: list by space: %w", err)
	}

	out := make([]AchievementRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, spaceAchievementRowFromGen(row))
	}

	return out, nil
}

// AdminListFilter holds filter parameters for the admin moderation list.
type AdminListFilter struct {
	Status        string // optional: filter by content status
	MilestoneType string // optional: filter by milestone type
	Q             string // optional: search title
	Limit         int32
	Offset        int32
}

// AdminList returns all achievements (any status) for the moderation queue.
func (s *Store) AdminList(ctx context.Context, f AdminListFilter) ([]AchievementRow, int64, error) {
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

	params := gen.AdminListAchievementsParams{
		Status:        f.Status,
		MilestoneType: f.MilestoneType,
		Q:             f.Q,
		LimitRows:     limit,
		OffsetRows:    offset,
	}

	rows, err := gen.New(s.pool.Reader).AdminListAchievements(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("achievement: admin list: %w", err)
	}

	out := make([]AchievementRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, adminAchievementRowFromGen(row))
	}

	total, err := gen.New(s.pool.Reader).AdminCountAchievements(ctx, gen.AdminCountAchievementsParams{
		Status:        params.Status,
		MilestoneType: params.MilestoneType,
		Q:             params.Q,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("achievement: admin count achievements: %w", err)
	}

	return out, total, nil
}
