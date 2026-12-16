// Package mutualaid implements the Mutual Aid Board (§85, ADR-093).
// // Members post needs, offers, and skill swaps scoped to a destination
// space (country) and optional city space. Posts expire after 30 days
// and can be renewed, marked fulfilled, or soft-deleted by the author.
// Admins moderate via the status field (active, expired, moderated,
// fulfilled).
// // Ref: japaconnect-engineering/sections/85-mutual-aid-board.md
// //	japaconnect-engineering/adr/ADR-093-mutual-aid-board.md
package mutualaid

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Store is the data-access layer for mutual_aid_posts. It uses direct pgx
// queries because mutual_aid_posts is a new table without sqlc-generated
// queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a mutual aid store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// Post types and statuses (mirrors the DB enum/check constraints).
const (
	PostTypeNeed      = "need"
	PostTypeOffer     = "offer"
	PostTypeSkillSwap = "skill_swap"

	StatusActive    = "active"
	StatusExpired   = "expired"
	StatusRemoved   = "removed"
	StatusFulfilled = "fulfilled"

	// Categories per §85 (mirrors the CHECK constraint added in 000410).
	CategoryHousing   = "housing"
	CategoryTransport = "transport"
	CategoryDocuments = "documents"
	CategoryJobSearch = "job_search"
	CategoryLanguage  = "language"
	CategorySocial    = "social"
	CategoryOther     = "other"
)

// validCategories is the set of categories allowed by §85 and enforced by
// the mutual_aid_posts_category_check constraint (migration 000410).
var validCategories = map[string]struct{}{
	CategoryHousing:   {},
	CategoryTransport: {},
	CategoryDocuments: {},
	CategoryJobSearch: {},
	CategoryLanguage:  {},
	CategorySocial:    {},
	CategoryOther:     {},
}

// IsValidCategory reports whether c is one of the §85 categories.
func IsValidCategory(c string) bool {
	_, ok := validCategories[c]
	return ok
}

// Post is a single mutual_aid_posts row.
type Post struct {
	ID pgtype.UUID

	UserID             pgtype.UUID
	PostType           string
	Category           *string
	Title              string
	Description        *string
	DestinationSpaceID pgtype.UUID
	CitySpaceID        pgtype.UUID
	ExpiresAt          pgtype.Timestamptz
	IsFulfilled        bool
	Status             string
	CreatedAt          pgtype.Timestamptz
	UpdatedAt          pgtype.Timestamptz
	DeletedAt          pgtype.Timestamptz
}

// PostRow is the joined result of mutual_aid_posts + spaces + users,
// returned by list and get queries.
type PostRow struct {
	Post
	AuthorName             *string
	AuthorAvatar           *string
	AuthorVerified         bool
	AuthorVerificationType *string
	DestSpaceName          *string
	DestSpaceCode          *string
	CitySpaceName          *string
	CitySpaceCode          *string
}

// CreatePostInput holds the fields for inserting a new post.
type CreatePostInput struct {
	UserID             pgtype.UUID
	PostType           string
	Category           *string
	Title              string
	Description        *string
	DestinationSpaceID pgtype.UUID
	CitySpaceID        pgtype.UUID
	ExpiresAt          pgtype.Timestamptz
}

// UpdatePostInput holds the mutable fields for updating an existing post.
// Only non-nil fields are applied.
type UpdatePostInput struct {
	Category    *string
	Title       *string
	Description *string
}

// ListPostsFilter holds the filter parameters for listing active posts.
type ListPostsFilter struct {
	PostType           string      // optional: need | offer | skill_swap
	Category           string      // optional
	DestinationSpaceID pgtype.UUID // optional
	CitySpaceID        pgtype.UUID // optional
	Limit              int32
	Offset             int32
}

// AdminListPostsFilter holds filter parameters for the admin moderation list.
type AdminListPostsFilter struct {
	PostType           string // optional
	Status             string // optional
	DestinationSpaceID pgtype.UUID
	CitySpaceID        pgtype.UUID
	Q                  string // optional: search title
	Limit              int32
	Offset             int32
}

// CreatePost inserts a new mutual_aid_posts row.
func strPtr(v string) *string {
	return &v
}

func postFromGen(row gen.MutualAidPost) Post {
	return Post{
		ID: row.ID, UserID: row.UserID, PostType: row.PostType, Category: strPtr(row.Category),
		Title: row.Title, Description: strPtr(row.Description), DestinationSpaceID: row.DestinationSpaceID,
		CitySpaceID: row.CitySpaceID, ExpiresAt: row.ExpiresAt, IsFulfilled: row.IsFulfilled,
		Status: row.Status, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, DeletedAt: row.DeletedAt,
	}
}

func postRowFromGen(id, userID pgtype.UUID, postType string, category string, title string,
	description string, destinationSpaceID, citySpaceID pgtype.UUID, expiresAt pgtype.Timestamptz,
	isFulfilled bool, status string, createdAt, updatedAt, deletedAt pgtype.Timestamptz,
	authorName, authorAvatar *string, authorVerified *bool, authorVerificationType *string,
	destSpaceName, destSpaceCode, citySpaceName, citySpaceCode *string) PostRow {
	verified := false
	if authorVerified != nil {
		verified = *authorVerified
	}
	return PostRow{
		Post: Post{
			ID: id, UserID: userID, PostType: postType, Category: strPtr(category),
			Title: title, Description: strPtr(description), DestinationSpaceID: destinationSpaceID,
			CitySpaceID: citySpaceID, ExpiresAt: expiresAt, IsFulfilled: isFulfilled,
			Status: status, CreatedAt: createdAt, UpdatedAt: updatedAt, DeletedAt: deletedAt,
		},
		AuthorName: authorName, AuthorAvatar: authorAvatar,
		AuthorVerified: verified, AuthorVerificationType: authorVerificationType,
		DestSpaceName: destSpaceName, DestSpaceCode: destSpaceCode,
		CitySpaceName: citySpaceName, CitySpaceCode: citySpaceCode,
	}
}

func getPostRowFromGen(row gen.GetMutualAidPostRow) PostRow {
	return postRowFromGen(row.ID, row.UserID, row.PostType, row.Category, row.Title, row.Description,
		row.DestinationSpaceID, row.CitySpaceID, row.ExpiresAt, row.IsFulfilled, row.Status,
		row.CreatedAt, row.UpdatedAt, row.DeletedAt, row.AuthorName, row.AuthorAvatar,
		row.AuthorVerified, row.AuthorVerificationType, row.DestSpaceName, row.DestSpaceCode,
		row.CitySpaceName, row.CitySpaceCode)
}

func viewerPostRowFromGen(row gen.GetMutualAidPostForViewerRow) PostRow {
	return postRowFromGen(row.ID, row.UserID, row.PostType, row.Category, row.Title, row.Description,
		row.DestinationSpaceID, row.CitySpaceID, row.ExpiresAt, row.IsFulfilled, row.Status,
		row.CreatedAt, row.UpdatedAt, row.DeletedAt, row.AuthorName, row.AuthorAvatar,
		row.AuthorVerified, row.AuthorVerificationType, row.DestSpaceName, row.DestSpaceCode,
		row.CitySpaceName, row.CitySpaceCode)
}

func listPostRowFromGen(row gen.ListMutualAidPostsRow) PostRow {
	return postRowFromGen(row.ID, row.UserID, row.PostType, row.Category, row.Title, row.Description,
		row.DestinationSpaceID, row.CitySpaceID, row.ExpiresAt, row.IsFulfilled, row.Status,
		row.CreatedAt, row.UpdatedAt, row.DeletedAt, row.AuthorName, row.AuthorAvatar,
		row.AuthorVerified, row.AuthorVerificationType, row.DestSpaceName, row.DestSpaceCode,
		row.CitySpaceName, row.CitySpaceCode)
}

func adminPostRowFromGen(row gen.AdminListMutualAidPostsRow) PostRow {
	return postRowFromGen(row.ID, row.UserID, row.PostType, row.Category, row.Title, row.Description,
		row.DestinationSpaceID, row.CitySpaceID, row.ExpiresAt, row.IsFulfilled, row.Status,
		row.CreatedAt, row.UpdatedAt, row.DeletedAt, row.AuthorName, row.AuthorAvatar,
		row.AuthorVerified, row.AuthorVerificationType, row.DestSpaceName, row.DestSpaceCode,
		row.CitySpaceName, row.CitySpaceCode)
}

func (s *Store) CreatePost(ctx context.Context, input CreatePostInput) (PostRow, error) {
	var row PostRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		created, err := q.CreateMutualAidPost(ctx, gen.CreateMutualAidPostParams{
			UserID:             input.UserID,
			PostType:           input.PostType,
			Category:           input.Category,
			Title:              input.Title,
			Description:        input.Description,
			DestinationSpaceID: input.DestinationSpaceID,
			CitySpaceID:        input.CitySpaceID,
			ExpiresAt:          input.ExpiresAt,
		})
		if err != nil {
			return fmt.Errorf("mutualaid: create post: %w", err)
		}

		row, err = getPostRowQ(ctx, q, created.ID)
		return err
	})
	if err != nil {
		return PostRow{}, err
	}

	return row, nil
}

// GetPost returns a single publicly-visible post by id. A post is publicly
// visible only when not soft-deleted AND not moderated/removed (BUG-009).
// Removed posts are reachable via the admin endpoints, not the public one.
func (s *Store) GetPost(ctx context.Context, id pgtype.UUID) (PostRow, error) {
	return getPostRowQ(ctx, gen.New(s.pool.Reader), id)
}

// getPostRowQ loads the joined post row through any querier so write
// paths can reload inside the write transaction — a post-commit reload
// can error (or miss the row under replica lag) after the write committed,
// reporting failure for a write that succeeded.
func getPostRowQ(ctx context.Context, q *gen.Queries, id pgtype.UUID) (PostRow, error) {
	row, err := q.GetMutualAidPost(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PostRow{}, pgx.ErrNoRows
		}

		return PostRow{}, fmt.Errorf("mutualaid: get post: %w", err)
	}

	return getPostRowFromGen(row), nil
}

// GetPostForViewer returns a post by id for a specific viewer. Same rules
// as GetPost, plus the author may fetch their own removed post — §22
// mutual_aid_post appeals mount on the detail page, so the removal must
// remain reachable by the appellant.
func (s *Store) GetPostForViewer(ctx context.Context, id, viewerID pgtype.UUID) (PostRow, error) {
	row, err := gen.New(s.pool.Reader).GetMutualAidPostForViewer(ctx, gen.GetMutualAidPostForViewerParams{
		ID:       id,
		ViewerID: viewerID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PostRow{}, pgx.ErrNoRows
		}

		return PostRow{}, fmt.Errorf("mutualaid: get post for viewer: %w", err)
	}

	return viewerPostRowFromGen(row), nil
}

// ListPosts returns a paginated, filtered list of active posts.
func (s *Store) ListPosts(ctx context.Context, f ListPostsFilter) ([]PostRow, int64, error) {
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

	params := gen.ListMutualAidPostsParams{
		PostType:           f.PostType,
		Category:           f.Category,
		DestinationSpaceID: f.DestinationSpaceID,
		CitySpaceID:        f.CitySpaceID,
		LimitRows:          limit,
		OffsetRows:         offset,
	}

	rows, err := gen.New(s.pool.Reader).ListMutualAidPosts(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("mutualaid: list posts: %w", err)
	}

	out := make([]PostRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, listPostRowFromGen(row))
	}

	total, err := gen.New(s.pool.Reader).CountMutualAidPosts(ctx, gen.CountMutualAidPostsParams{
		PostType:           params.PostType,
		Category:           params.Category,
		DestinationSpaceID: params.DestinationSpaceID,
		CitySpaceID:        params.CitySpaceID,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("mutualaid: count posts: %w", err)
	}

	return out, total, nil
}

// UpdatePost updates the mutable fields of the author's own post. Only
// non-nil fields in input are applied.
func (s *Store) UpdatePost(ctx context.Context, id pgtype.UUID, input UpdatePostInput) (PostRow, error) {
	var row PostRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		cmd, err := q.UpdateMutualAidPost(ctx, gen.UpdateMutualAidPostParams{
			Category:    input.Category,
			Title:       input.Title,
			Description: input.Description,
			ID:          id,
		})
		if err != nil {
			return fmt.Errorf("mutualaid: update post: %w", err)
		}

		if cmd == 0 {
			return pgx.ErrNoRows
		}

		row, err = getPostRowQ(ctx, q, id)
		return err
	})
	if err != nil {
		return PostRow{}, err
	}

	return row, nil
}

// DeletePost soft-deletes a post (sets deleted_at = now()).
func (s *Store) DeletePost(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).SoftDeleteMutualAidPost(ctx, id)
	if err != nil {
		return fmt.Errorf("mutualaid: delete post: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// MarkFulfilled sets is_fulfilled=true and status='fulfilled' on a post.
func (s *Store) MarkFulfilled(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).MarkMutualAidPostFulfilled(ctx, id)
	if err != nil {
		return fmt.Errorf("mutualaid: mark fulfilled: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// RenewPost extends expires_at by 30 days from newExpiry. The post is
// flipped back to status='active' if it had expired, but is_fulfilled
// is NOT reset (BUG-015: renewing should not un-fulfill a post).
func (s *Store) RenewPost(ctx context.Context, id pgtype.UUID, newExpiry pgtype.Timestamptz) (PostRow, error) {
	var row PostRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		cmd, err := q.RenewMutualAidPost(ctx, gen.RenewMutualAidPostParams{
			ExpiresAt: newExpiry,
			ID:        id,
		})
		if err != nil {
			return fmt.Errorf("mutualaid: renew post: %w", err)
		}

		if cmd == 0 {
			return pgx.ErrNoRows
		}

		row, err = getPostRowQ(ctx, q, id)
		return err
	})
	if err != nil {
		return PostRow{}, err
	}

	return row, nil
}

// AdminListPosts returns all posts (any status) for the moderation queue.
func (s *Store) AdminListPosts(ctx context.Context, f AdminListPostsFilter) ([]PostRow, int64, error) {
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

	params := gen.AdminListMutualAidPostsParams{
		PostType:           f.PostType,
		Status:             f.Status,
		DestinationSpaceID: f.DestinationSpaceID,
		CitySpaceID:        f.CitySpaceID,
		Q:                  f.Q,
		LimitRows:          limit,
		OffsetRows:         offset,
	}

	rows, err := gen.New(s.pool.Reader).AdminListMutualAidPosts(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("mutualaid: admin list posts: %w", err)
	}

	out := make([]PostRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, adminPostRowFromGen(row))
	}

	total, err := gen.New(s.pool.Reader).AdminCountMutualAidPosts(ctx, gen.AdminCountMutualAidPostsParams{
		PostType:           params.PostType,
		Status:             params.Status,
		DestinationSpaceID: params.DestinationSpaceID,
		CitySpaceID:        params.CitySpaceID,
		Q:                  params.Q,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("mutualaid: admin count posts: %w", err)
	}

	return out, total, nil
}

// AdminUpdateStatus sets the status of a post (moderation action).
func (s *Store) AdminUpdateStatus(ctx context.Context, id pgtype.UUID, status string) error {
	cmd, err := gen.New(s.pool.Writer).AdminUpdateMutualAidPostStatus(ctx, gen.AdminUpdateMutualAidPostStatusParams{
		Status: status,
		ID:     id,
	})
	if err != nil {
		return fmt.Errorf("mutualaid: admin update status: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ExpirePosts marks all active posts past their expires_at as 'expired'.
// Returns the number of posts expired. Called nightly by the
// mutual_aid:expire Asynq task (§85, ADR-093).
func (s *Store) ExpirePosts(ctx context.Context) ([]pgtype.UUID, error) {
	ids, err := gen.New(s.pool.Writer).ExpireMutualAidPosts(ctx)
	if err != nil {
		return nil, fmt.Errorf("mutualaid: expire posts: %w", err)
	}

	return ids, nil
}

// PostsExpiringSoon returns the IDs and owner IDs of active posts that
// will expire within the next 3 days. Used by the mutual_aid:expire task
// to send 3-day-prior notifications (§85).
func (s *Store) PostsExpiringSoon(ctx context.Context, withinHours int) ([]ExpiringPost, error) {
	rows, err := gen.New(s.pool.Reader).MutualAidPostsExpiringSoon(ctx, strconv.Itoa(withinHours))
	if err != nil {
		return nil, fmt.Errorf("mutualaid: expiring soon: %w", err)
	}

	out := make([]ExpiringPost, 0, len(rows))
	for _, row := range rows {
		out = append(out, ExpiringPost{ID: row.ID, UserID: row.UserID, Title: row.Title, ExpiresAt: row.ExpiresAt})
	}

	return out, nil
}

// ExpiringPost is a post that is about to expire (for notifications).
type ExpiringPost struct {
	ID pgtype.UUID

	UserID    pgtype.UUID
	Title     string
	ExpiresAt pgtype.Timestamptz
}
