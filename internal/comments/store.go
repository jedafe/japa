package comments

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/cdn"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/features"
	"github.com/jedafe/japa/internal/mentions"
	"github.com/jedafe/japa/internal/notifications"
	rssmodel "github.com/jedafe/japa/internal/rss/model"
	"github.com/jedafe/japa/internal/wallet"
)

// ---------------------------------------------------------------------------
// Comments CRUD
// ---------------------------------------------------------------------------

// CreateCommentInput holds the parameters for creating a new comment.
type CreateCommentInput struct {
	ContentID   pgtype.UUID
	ParentID    pgtype.UUID
	Body        []byte // TipTap JSON document (jsonb column)
	IsAnonymous bool
	// CreatedByUserID is the operator when the comment is attributed to a
	// persona via an author_id override (delegated-authorship spec). Zero
	// (invalid) for normal comments.
	CreatedByUserID pgtype.UUID
}

// CanViewComments reports whether the viewer may read or create comments on
// the given content (C-001/C-002). It mirrors the detail-page visibility
// predicate (IsContentVisibleToUser) plus the members-only-needs-auth nuance:
// the session list route serves anonymous guests, for whom 'members' content
// comments must stay hidden. Invisible or absent content must surface as 404
// (never 403) so callers cannot probe restricted content.
func (s *Service) CanViewComments(ctx context.Context, contentID, viewerID pgtype.UUID, authed bool) (bool, error) {
	visible, err := s.read.CanViewComments(ctx, gen.CanViewCommentsParams{
		ContentID: contentID,
		UserID:    viewerID,
		Authed:    authed,
	})
	if err != nil {
		return false, fmt.Errorf("checking comment visibility: %w", err)
	}
	if !visible {
		return false, nil
	}

	// §42: a feature-flagged-off parent type is unreachable — comments on
	// it are as invisible as the content itself, for list/get/create alike.
	if gated, err := s.parentFlagUnreachable(ctx, contentID); err != nil {
		return false, err
	} else if gated {
		return false, nil
	}

	return true, nil
}

// CreateComment creates a new comment or reply. The depth is computed from the
// parent comment's depth (0 for top-level). The comment insert and the
// denormalized counters (contents.comment_count, parent reply_count) commit
// in one transaction so a partial failure cannot drift the counts (C-010).
func (s *Service) CreateComment(ctx context.Context, userID pgtype.UUID, input CreateCommentInput) (gen.Comment, error) {
	// C-002: reject comments on content the author cannot see (drafts,
	// deleted, members-only for the wrong audience, private) and on
	// nonexistent content — 404, never 403.
	visible, err := s.CanViewComments(ctx, input.ContentID, userID, true)
	if err != nil {
		return gen.Comment{}, err
	}

	if !visible {
		return gen.Comment{}, fmt.Errorf("%w: content", errpkg.ErrNotFound)
	}

	// §41 (BLK-002): a user block in either direction forbids commenting on
	// the other party's content. The block is on the CONTENT's author —
	// a mutual block anywhere in the pair mutes the interaction.
	authorID, err := s.read.GetContentAuthorID(ctx, input.ContentID)
	if err != nil {
		return gen.Comment{}, fmt.Errorf("resolving content author: %w", err)
	}

	if authorID.Valid && authorID != userID {
		blocked, bErr := s.read.IsBlocked(ctx, gen.IsBlockedParams{
			BlockerID: userID,
			BlockedID: authorID,
		})
		if bErr != nil {
			return gen.Comment{}, fmt.Errorf("checking block status: %w", bErr)
		}

		if blocked {
			return gen.Comment{}, fmt.Errorf("%w: user_blocked", errpkg.ErrForbidden)
		}
	}

	var depth int32

	if input.ParentID.Valid {
		parent, err := s.read.GetComment(ctx,
			gen.GetCommentParams{ID: input.ParentID, ViewerID: pgtype.UUID{}},
		)
		if err != nil {
			return gen.Comment{}, fmt.Errorf("getting parent comment for depth: %w", err)
		}

		// C-005: the reply target must be a live comment on the SAME content
		// item — otherwise the reply attaches to a foreign thread and the
		// denormalized counters split across two contents.
		if parent.ContentID != input.ContentID ||
			parent.DeletedAt.Valid ||
			parent.Status != "published" {
			return gen.Comment{}, fmt.Errorf("%w: parent comment", errpkg.ErrNotFound)
		}

		// §41 (BLK-002): replying to someone's comment is the same class of
		// interaction as commenting on their content — a mutual block
		// between replier and parent author forbids it.
		if parent.AuthorUserID.Valid && parent.AuthorUserID != userID {
			blocked, bErr := s.read.IsBlocked(ctx, gen.IsBlockedParams{
				BlockerID: userID,
				BlockedID: parent.AuthorUserID,
			})
			if bErr != nil {
				return gen.Comment{}, fmt.Errorf("checking block status: %w", bErr)
			}

			if blocked {
				return gen.Comment{}, fmt.Errorf("%w: user_blocked", errpkg.ErrForbidden)
			}
		}

		depth = parent.Depth + 1
		if depth > 3 {
			return gen.Comment{}, fmt.Errorf("comment depth %d exceeds maximum 3: %w", depth, errpkg.ErrMaxDepth)
		}
	}

	var parentID pgtype.UUID
	if input.ParentID.Valid {
		parentID = input.ParentID
	}

	comment, err := db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (gen.Comment, error) {
		c, err := q.CreateComment(ctx, gen.CreateCommentParams{
			ContentID:       input.ContentID,
			AuthorUserID:    userID,
			ParentID:        parentID,
			Body:            input.Body,
			Depth:           depth,
			IsAnonymous:     input.IsAnonymous,
			CreatedByUserID: input.CreatedByUserID,
		})
		if err != nil {
			return gen.Comment{}, fmt.Errorf("creating comment: %w", err)
		}

		// Increment the denormalized comment_count on the content row so feed
		// cards (which read contents.comment_count) show accurate counts
		// immediately, without waiting for the async scoring pipeline.
		// Ref: Section 32, Guide §21.
		if err := q.IncrementContentCommentCount(ctx,
			input.ContentID,
		); err != nil {
			return gen.Comment{}, fmt.Errorf("incrementing content comment_count: %w", err)
		}

		// When the comment lands on a linked/anchored discussion thread,
		// bubble the count up to the parent content — its feed card shows
		// the conversation total (unified-discussion spec). No-op for
		// unlinked threads.
		if err := q.IncrementLinkedContentCommentCount(ctx,
			input.ContentID,
		); err != nil {
			return gen.Comment{}, fmt.Errorf("incrementing linked content comment_count: %w", err)
		}

		// Keep the parent comment's denormalized reply_count in sync
		// (Section 49, BUG-008).
		if input.ParentID.Valid {
			if err := q.IncrementCommentReplyCount(ctx,
				input.ParentID,
			); err != nil {
				return gen.Comment{}, fmt.Errorf("incrementing parent reply_count: %w", err)
			}
		}

		return c, nil
	})
	if err != nil {
		return gen.Comment{}, err
	}

	// §64: record the comment.created activity so badge/challenge triggers
	// (e.g. first_comment) can fire. Anonymous comments still carry
	// author_user_id — anonymity is a display concern, not attribution.
	s.emitActivity(ctx, userID, wallet.ActivityKeyCommentCreated, "comment:"+comment.ID.String(), map[string]interface{}{
		"content_id": input.ContentID.String(),
	})

	s.purgeCommentThread(ctx, input.ContentID)

	return comment, nil
}

// purgeCommentThread refreshes the edge-cached pages a comment write
// touches: the thread/content row itself (the SSR embeds the first
// comments page, and a discussion thread's indexable/canonical headers
// flip at seo.sitemap.discussion_min_comments) plus any linked parents
// whose denormalized comment_count just changed. Best-effort — a miss
// lets the TTL expire.
func (s *Service) purgeCommentThread(ctx context.Context, contentID pgtype.UUID) {
	if row, err := s.read.GetContentByID(ctx, contentID); err == nil {
		cdn.PurgeContentDetail(ctx, row.ID.String(), row.ContentType, row.Slug)
	}
	parents, err := s.read.ListLinkedParentContents(ctx, contentID)
	if err != nil {
		return
	}
	for _, p := range parents {
		cdn.PurgeContentDetail(ctx, p.ID.String(), p.ContentType, p.Slug)
	}
}

// DispatchCommentNotifications fires notifications for a newly created comment
// (Section 49 — comment:notify_author/parent/mention, consolidated into
// notification:dispatch_batch per Section 11). Fire-and-forget per Rule 8:
// errors are logged but never returned to the caller.
//
// Notifications dispatched:
//  1. content.comment — to the content author (if commenter ≠ author, top-level)
//  2. comment.reply — to the parent comment author (if reply and replier ≠ parent author)
//  3. mention.comment — to each @mentioned user (extracted from TipTap JSON body)
func (s *Service) DispatchCommentNotifications(ctx context.Context, comment gen.Comment, dispatcher NotificationDispatcher) {
	if dispatcher == nil {
		return
	}

	// C-003: anonymous comments never generate actor-attributed notifications.
	// The notification pipeline renders the real actor_id to recipients, which
	// would de-anonymize the commenter to the content/parent/mentioned authors.
	if comment.IsAnonymous {
		return
	}

	// Fetch the parent content once — needed for the author notify, the
	// private-space mention filter, AND the notification deep link
	// (subject_title/action_url so aggregated rows are clickable, BUG-009).
	var subjectTitle, subjectURL string
	var content gen.GetContentByIDRow

	content, contentErr := s.read.GetContentByID(ctx,
		comment.ContentID,
	)
	if contentErr != nil {
		slog.Warn("comments: failed to fetch content for notification context", "content_id", comment.ContentID.String(), "error", contentErr)
	} else {
		subjectTitle = content.Title
		subjectURL = commentContentURL(content.ContentType, content.Slug)
	}

	// 1. Notify content author (for top-level comments only).
	if !comment.ParentID.Valid && contentErr == nil &&
		content.AuthorID.Valid && content.AuthorID != comment.AuthorUserID {
		if err := dispatcher.DispatchNotification(
			ctx, content.AuthorID,
			notifications.TypeContentComment, subjectTitle,
			comment.AuthorUserID,
			"comment", comment.ID,
			subjectURL,
		); err != nil {
			slog.Warn("comments: failed to dispatch content.comment notification", "error", err)
		}
	}

	// 2. Notify parent comment author (for replies).
	if comment.ParentID.Valid {
		parent, err := s.read.GetComment(ctx,
			gen.GetCommentParams{ID: comment.ParentID, ViewerID: pgtype.UUID{}},
		)
		if err != nil {
			slog.Warn("comments: failed to fetch parent for reply notification", "parent_id", comment.ParentID.String(), "error", err)
		} else if parent.AuthorUserID.Valid && parent.AuthorUserID != comment.AuthorUserID {
			if err := dispatcher.DispatchNotification(
				ctx, parent.AuthorUserID,
				notifications.TypeCommentReply, subjectTitle,
				comment.AuthorUserID,
				"comment", comment.ID,
				subjectURL,
			); err != nil {
				slog.Warn("comments: failed to dispatch comment.reply notification", "error", err)
			}
		}
	}

	// 3. Notify @mentioned users (extracted from TipTap JSON body).
	// Apply privacy filtering when DB checkers are wired (BUG-004):
	// skip erased users (GDPR), blocked users (privacy), and non-members
	// of private spaces (visibility leak). Section 15 mention edge cases.
	mentionedUsers, err := mentions.ExtractMentions(comment.Body)
	if err != nil {
		// Body may not be valid TipTap JSON (e.g., plain text); skip mentions.
		return
	}

	if s.mentionCheckers != nil {
		// Reuse the already-fetched content row for private-space filtering.
		if contentErr != nil {
			slog.Warn("comments: failed to fetch content for mention filtering",
				"content_id", comment.ContentID.String(), "error", contentErr)
		} else {
			isPrivateSpace := false

			if content.SpaceID.Valid {
				space, err := s.read.GetSpaceByID(ctx,
					content.SpaceID,
				)
				if err == nil && space.Visibility != "public" {
					isPrivateSpace = true
				}
			}

			mentionedUsers, err = mentions.FilterMentions(
				ctx, mentionedUsers, comment.AuthorUserID, content.SpaceID, isPrivateSpace,
				s.mentionCheckers, s.mentionCheckers, s.mentionCheckers,
			)
			if err != nil {
				// FilterMentions logs individual checker errors internally and
				// never returns a fatal error. This branch is retained for
				// forward-compatibility but is not expected to fire.
				slog.Warn("comments: FilterMentions returned unexpected error",
					"comment_id", comment.ID.String(), "error", err)
			}
		}
	}

	for _, m := range mentionedUsers {
		if m.EntityType != "user" || !m.ID.Valid || m.ID == comment.AuthorUserID {
			continue
		}

		if err := dispatcher.DispatchNotification(
			ctx, m.ID,
			"mention.comment", subjectTitle,
			comment.AuthorUserID,
			"comment", comment.ID,
			subjectURL,
		); err != nil {
			slog.Warn("comments: failed to dispatch mention.comment notification", "user_id", m.ID.String(), "error", err)
		}
	}
}

// commentContentURL builds the frontend deep link for a comment's parent
// content via the shared route-prefix map (mirrors OverviewView.contentUrl).
func commentContentURL(contentType, slug string) string {
	if slug == "" {
		return ""
	}

	// LinkPathFor carries the full route-family map — the old local switch
	// dropped guide/jobs/etc. onto the /content redirect shim.
	return rssmodel.LinkPathFor(contentType) + slug
}

// DispatchMentionNotifications fires only @mention notifications for a comment
// edit (BL-006). Unlike DispatchCommentNotifications, this skips the
// content.comment and comment.reply notifications which are "new comment"
// events and should not fire on edit. The notification batch system
// deduplicates by (recipient, type, subject), so newly added mentions on edit
// are dispatched while pre-existing mentions are suppressed.
func (s *Service) DispatchMentionNotifications(ctx context.Context, comment gen.Comment, dispatcher NotificationDispatcher) {
	if dispatcher == nil {
		return
	}

	// C-003: anonymous comments never generate actor-attributed notifications.
	if comment.IsAnonymous {
		return
	}

	// Content fetch doubles as the notification deep-link context (BUG-009).
	var subjectTitle, subjectURL string
	var content gen.GetContentByIDRow

	content, contentErr := s.read.GetContentByID(ctx,
		comment.ContentID,
	)
	if contentErr != nil {
		slog.Warn("comments: failed to fetch content for mention notification context", "content_id", comment.ContentID.String(), "error", contentErr)
	} else {
		subjectTitle = content.Title
		subjectURL = commentContentURL(content.ContentType, content.Slug)
	}

	mentionedUsers, err := mentions.ExtractMentions(comment.Body)
	if err != nil {
		return
	}

	if s.mentionCheckers != nil {
		// Reuse the already-fetched content row for private-space filtering.
		if contentErr != nil {
			slog.Warn("comments: failed to fetch content for mention filtering",
				"content_id", comment.ContentID.String(), "error", contentErr)
		} else {
			isPrivateSpace := false

			if content.SpaceID.Valid {
				space, err := s.read.GetSpaceByID(ctx,
					content.SpaceID,
				)
				if err == nil && space.Visibility != "public" {
					isPrivateSpace = true
				}
			}

			mentionedUsers, err = mentions.FilterMentions(
				ctx, mentionedUsers, comment.AuthorUserID, content.SpaceID, isPrivateSpace,
				s.mentionCheckers, s.mentionCheckers, s.mentionCheckers,
			)
			if err != nil {
				slog.Warn("comments: FilterMentions returned unexpected error",
					"comment_id", comment.ID.String(), "error", err)
			}
		}
	}

	for _, m := range mentionedUsers {
		if m.EntityType != "user" || !m.ID.Valid || m.ID == comment.AuthorUserID {
			continue
		}

		if err := dispatcher.DispatchNotification(
			ctx, m.ID,
			"mention.comment", subjectTitle,
			comment.AuthorUserID,
			"comment", comment.ID,
			subjectURL,
		); err != nil {
			slog.Warn("comments: failed to dispatch mention.comment notification on edit", "user_id", m.ID.String(), "error", err)
		}
	}
}

// IsBotUser reports whether the user is a bot backing account — feeds the
// delegated-actor resolver for persona author_id/actor_id overrides
// (delegated-authorship spec §1.1).
func (s *Service) IsBotUser(ctx context.Context, userID pgtype.UUID) (bool, error) {
	return s.read.GetUserIsBot(ctx, userID)
}

// IsActivePersonaUser reports whether the user backs an active ai_personas
// row. The delegated-actor resolver uses this lifecycle check so paused or
// retired personas cannot be driven directly by user id (§68).
func (s *Service) IsActivePersonaUser(ctx context.Context, userID pgtype.UUID) (bool, error) {
	row, err := s.read.GetAIPersonaByUserID(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return row.Status == "active", nil
}

// DB exposes the database pools for fire-and-forget audit writes
// (personas.AuditAttribution) — same accessor pattern as personas.Store.DB.
func (s *Service) DB() *db.DB { return s.db }

// GetContentSpaceID returns the space_id of the content that a comment is
// posted on. Returns pgtype.UUID{} with Valid=false if the content has no
// space. Used by the handler to enforce the space's commenting_perm and
// replying_perm axes (Section 05 lines 145-154, BUG-002).
func (s *Service) GetContentSpaceID(ctx context.Context, contentID pgtype.UUID) (pgtype.UUID, error) {
	content, err := s.read.GetContentByID(ctx,
		contentID,
	)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("getting content for space_id: %w", err)
	}

	return content.SpaceID, nil
}

// GetCommentContentAuthorID returns the author_user_id of the parent content
// for the given comment. Used by PinComment to allow the content author to
// pin comments on their own content (Section 49, BL-003).
func (s *Service) GetCommentContentAuthorID(ctx context.Context, commentID pgtype.UUID) (pgtype.UUID, error) {
	comment, err := s.read.GetComment(ctx,
		gen.GetCommentParams{ID: commentID, ViewerID: pgtype.UUID{}},
	)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("getting comment for content author check: %w", err)
	}

	content, err := s.read.GetContentByID(ctx,
		comment.ContentID,
	)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("getting content for content author check: %w", err)
	}

	return content.AuthorID, nil
}

// GetComment is an exported method. viewerID scopes viewer_can_manage —
// author-or-creator per the delegated-authorship spec; internal callers and
// agent adapters pass a zero UUID.
func (s *Service) GetComment(ctx context.Context, commentID, viewerID pgtype.UUID) (gen.GetCommentRow, error) {
	comment, err := s.read.GetComment(ctx,
		gen.GetCommentParams{ID: commentID, ViewerID: viewerID},
	)
	if err != nil {
		return gen.GetCommentRow{}, fmt.Errorf("getting comment: %w", err)
	}

	return comment, nil
}

// ListCommentsByContent returns top-level comments for the given content,
// honoring the Section 49 ?sort=top|new|oldest query parameter. "top" (the
// default) orders by pin then vote score then recency; "new" by recency;
// "oldest" by ascending creation time. Pinned comments always surface first.
// actorID is the vote-state subject — when a persona delegate is selected on
// the client, user_vote reflects THEIR vote while viewerID stays the operator
// for block filtering and viewer_can_manage (delegated-authorship spec §1.4).
func (s *Service) ListCommentsByContent(ctx context.Context, contentID, viewerID, actorID pgtype.UUID, sort string, limit, offset int32) ([]gen.ListCommentsByContentRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	switch sort {
	case "new":
		rows, err := s.read.ListCommentsByContentNew(ctx, gen.ListCommentsByContentNewParams{
			ViewerID:    viewerID,
			VoteActorID: actorID,
			ContentID:   contentID,

			PageLimit:  limit,
			PageOffset: offset,
		})
		if err != nil {
			return nil, fmt.Errorf("listing comments (new): %w", err)
		}

		return s.coerceNewRows(rows), nil

	case "oldest":
		rows, err := s.read.ListCommentsByContentOldest(ctx, gen.ListCommentsByContentOldestParams{
			ViewerID:    viewerID,
			VoteActorID: actorID,
			ContentID:   contentID,

			PageLimit:  limit,
			PageOffset: offset,
		})
		if err != nil {
			return nil, fmt.Errorf("listing comments (oldest): %w", err)
		}

		return s.coerceOldestRows(rows), nil

	default: // "top" and any unrecognized value
		comments, err := s.read.ListCommentsByContent(ctx, gen.ListCommentsByContentParams{
			ViewerID:    viewerID,
			VoteActorID: actorID,
			ContentID:   contentID,

			PageLimit:  limit,
			PageOffset: offset,
		})
		if err != nil {
			return nil, fmt.Errorf("listing comments: %w", err)
		}

		return comments, nil
	}
}

// coerceNewRows / coerceOldestRows adapt the per-sort row types to the
// canonical ListCommentsByContentRow so callers (handler + frontend) see one
// shape regardless of sort. The field sets are identical by construction.
func (s *Service) coerceNewRows(rows []gen.ListCommentsByContentNewRow) []gen.ListCommentsByContentRow {
	out := make([]gen.ListCommentsByContentRow, len(rows))
	for i := range rows {
		out[i] = gen.ListCommentsByContentRow{
			ID: rows[i].ID,

			ContentID:              rows[i].ContentID,
			AuthorUserID:           rows[i].AuthorUserID,
			ParentID:               rows[i].ParentID,
			Body:                   rows[i].Body,
			Depth:                  rows[i].Depth,
			VoteScore:              rows[i].VoteScore,
			UpvoteCount:            rows[i].UpvoteCount,
			DownvoteCount:          rows[i].DownvoteCount,
			ViewCount:              rows[i].ViewCount,
			IsPinned:               rows[i].IsPinned,
			IsEdited:               rows[i].IsEdited,
			EditedAt:               rows[i].EditedAt,
			CreatedAt:              rows[i].CreatedAt,
			UpdatedAt:              rows[i].UpdatedAt,
			DeletedAt:              rows[i].DeletedAt,
			ReplyCount:             rows[i].ReplyCount,
			UserVote:               rows[i].UserVote,
			IsAnonymous:            rows[i].IsAnonymous,
			Username:               rows[i].Username,
			DisplayName:            rows[i].DisplayName,
			AvatarUrl:              rows[i].AvatarUrl,
			AuthorVerified:         rows[i].AuthorVerified,
			AuthorVerificationType: rows[i].AuthorVerificationType,

			ViewerCanManage: rows[i].ViewerCanManage,
		}
	}

	return out
}

func (s *Service) coerceOldestRows(rows []gen.ListCommentsByContentOldestRow) []gen.ListCommentsByContentRow {
	out := make([]gen.ListCommentsByContentRow, len(rows))
	for i := range rows {
		out[i] = gen.ListCommentsByContentRow{
			ID: rows[i].ID,

			ContentID:              rows[i].ContentID,
			AuthorUserID:           rows[i].AuthorUserID,
			ParentID:               rows[i].ParentID,
			Body:                   rows[i].Body,
			Depth:                  rows[i].Depth,
			VoteScore:              rows[i].VoteScore,
			UpvoteCount:            rows[i].UpvoteCount,
			DownvoteCount:          rows[i].DownvoteCount,
			ViewCount:              rows[i].ViewCount,
			IsPinned:               rows[i].IsPinned,
			IsEdited:               rows[i].IsEdited,
			EditedAt:               rows[i].EditedAt,
			CreatedAt:              rows[i].CreatedAt,
			UpdatedAt:              rows[i].UpdatedAt,
			DeletedAt:              rows[i].DeletedAt,
			ReplyCount:             rows[i].ReplyCount,
			UserVote:               rows[i].UserVote,
			IsAnonymous:            rows[i].IsAnonymous,
			Username:               rows[i].Username,
			DisplayName:            rows[i].DisplayName,
			AvatarUrl:              rows[i].AvatarUrl,
			AuthorVerified:         rows[i].AuthorVerified,
			AuthorVerificationType: rows[i].AuthorVerificationType,

			ViewerCanManage: rows[i].ViewerCanManage,
		}
	}

	return out
}

// ListRepliesByParent returns replies for a given parent comment, scoped to
// the parent content (C-005 hardening — a parent_id from another content item
// returns an empty page rather than a foreign thread). Also returns the total
// for pagination meta.
// actorID is the vote-state subject (delegated-authorship spec §1.4) —
// viewerID stays the operator for block filtering and viewer_can_manage.
func (s *Service) ListRepliesByParent(ctx context.Context, contentID, parentID, viewerID, actorID pgtype.UUID, limit, offset int32) ([]gen.ListRepliesByParentRow, int32, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	replies, err := s.read.ListRepliesByParent(ctx, gen.ListRepliesByParentParams{
		ViewerID:    viewerID,
		VoteActorID: actorID,
		ParentID:    parentID,
		ContentID:   contentID,

		PageLimit:  limit,
		PageOffset: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("listing replies: %w", err)
	}

	total, err := s.read.CountRepliesByParent(ctx, gen.CountRepliesByParentParams{
		ParentID:  parentID,
		ContentID: contentID,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("counting replies: %w", err)
	}

	return replies, total, nil
}

// UpdateComment updates a comment's body. Only the author can edit (enforced
// by the sqlc WHERE clause). Section 49 Edit Window: edits are ALWAYS allowed
// — within the `comments.edit_window_minutes` grace period the edit is
// "clean" (is_edited not set); after the window the edit still succeeds but
// is_edited = true and edited_at are stamped (BL-001).
func (s *Service) UpdateComment(ctx context.Context, commentID, userID pgtype.UUID, body []byte) (gen.Comment, error) {
	// Edit-window threshold (BL-001 / Section 49). Fetch the comment first
	// to read created_at. GetComment joins users/user_profiles, so it returns
	// a GetCommentRow; we only need the CreatedAt field.
	existing, err := s.read.GetComment(ctx,
		gen.GetCommentParams{ID: commentID, ViewerID: pgtype.UUID{}},
	)
	if err != nil {
		return gen.Comment{}, fmt.Errorf("getting comment for edit-window check: %w", err)
	}

	// C-018: the comment is only editable while its parent content is
	// visible to the editor — consistent with vote/pin guards.
	visible, err := s.CanViewComments(ctx, existing.ContentID, userID, true)
	if err != nil {
		return gen.Comment{}, err
	}

	if !visible {
		return gen.Comment{}, fmt.Errorf("%w: comment", errpkg.ErrNotFound)
	}

	// Determine whether this edit falls within the grace period. The sqlc
	// queries already reject non-authors (no rows), so the author check is
	// belt-and-suspenders.
	withinWindow := true

	if existing.CreatedAt.Valid {
		windowMinutes := defaultEditWindowMinutes
		if s.settings != nil {
			windowMinutes = s.settings.GetIntOr(ctx, "comments.edit_window_minutes", defaultEditWindowMinutes)
		}

		if windowMinutes > 0 {
			deadline := existing.CreatedAt.Time.Add(time.Duration(windowMinutes) * time.Minute)
			withinWindow = time.Now().Before(deadline)
		}
	}

	// Within the window: clean edit (no is_edited mark).
	// After the window: edit still allowed, but is_edited + edited_at stamped.
	if withinWindow {
		comment, err := s.write.UpdateCommentUnmarked(ctx, gen.UpdateCommentUnmarkedParams{
			ID: commentID,

			AuthorUserID: userID,
			Body:         body,
		})
		if err != nil {
			return gen.Comment{}, fmt.Errorf("updating comment: %w", err)
		}

		s.purgeCommentThread(ctx, existing.ContentID)

		return comment, nil
	}

	comment, err := s.write.UpdateComment(ctx, gen.UpdateCommentParams{
		ID: commentID,

		AuthorUserID: userID,
		Body:         body,
	})
	if err != nil {
		return gen.Comment{}, fmt.Errorf("updating comment: %w", err)
	}

	s.purgeCommentThread(ctx, existing.ContentID)

	return comment, nil
}

// UpdateCommentModerate is the comments.edit_any path — any published
// comment regardless of author, no edit window. The comment must still be on
// content the moderator can see (C-018).
func (s *Service) UpdateCommentModerate(ctx context.Context, commentID, userID pgtype.UUID, body []byte) (gen.Comment, error) {
	if _, err := s.checkCommentVisible(ctx, commentID, userID); err != nil {
		return gen.Comment{}, err
	}

	comment, err := s.write.UpdateCommentByID(ctx, gen.UpdateCommentByIDParams{
		ID:   commentID,
		Body: body,
	})
	if err != nil {
		return gen.Comment{}, fmt.Errorf("moderator updating comment: %w", err)
	}

	s.purgeCommentThread(ctx, comment.ContentID)

	return comment, nil
}

// SoftDeleteComment soft-deletes a comment by setting deleted_at. This is the
// moderator path (comments.delete_any) — no author check. Authors must use
// SoftDeleteCommentByAuthor instead (Section 49, BUG-003).
func (s *Service) SoftDeleteComment(ctx context.Context, commentID pgtype.UUID) error {
	comment, err := s.read.GetComment(ctx,
		gen.GetCommentParams{ID: commentID, ViewerID: pgtype.UUID{}},
	)
	if err != nil {
		return fmt.Errorf("getting comment for delete: %w", err)
	}

	// Only decrement counters for currently-published, non-deleted comments.
	// Removed/flagged comments were already excluded from public counts.
	if comment.DeletedAt.Valid || comment.Status != "published" {
		return nil
	}

	// C-010: the soft-delete and the counter decrements commit atomically.
	if err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		if err := q.SoftDeleteComment(ctx,
			commentID,
		); err != nil {
			return fmt.Errorf("deleting comment: %w", err)
		}

		return decrementCommentCountersTx(ctx, q, comment)
	}); err != nil {
		return err
	}

	s.purgeCommentThread(ctx, comment.ContentID)

	return nil
}

// SoftDeleteCommentByAuthor soft-deletes a comment only when author_user_id
// matches. The author check is enforced atomically in the sqlc WHERE clause
// so a comments.delete_own holder cannot delete another author's comment
// (BUG-003). Returns errpkg.ErrNotFound when the comment does not exist or the
// user is not the author.
func (s *Service) SoftDeleteCommentByAuthor(ctx context.Context, commentID, userID pgtype.UUID) error {
	comment, err := s.read.GetComment(ctx,
		gen.GetCommentParams{ID: commentID, ViewerID: pgtype.UUID{}},
	)
	if err != nil {
		return fmt.Errorf("getting comment for delete: %w", err)
	}

	// Only decrement counters for currently-published, non-deleted comments.
	if comment.DeletedAt.Valid || comment.Status != "published" {
		return nil
	}

	// C-010: the soft-delete and the counter decrements commit atomically.
	if err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		if err := q.SoftDeleteCommentByAuthor(ctx, gen.SoftDeleteCommentByAuthorParams{
			ID: commentID,

			AuthorUserID: userID,
		}); err != nil {
			return fmt.Errorf("deleting own comment: %w", err)
		}

		return decrementCommentCountersTx(ctx, q, comment)
	}); err != nil {
		return err
	}

	s.purgeCommentThread(ctx, comment.ContentID)

	return nil
}

// RemoveComment marks a comment as removed by a moderator (Section 49 —
// status='removed' + removed_by + removed_reason). Unlike a soft-delete, the
// row remains visible for audit and is excluded from public queries by the
// status filter. The reason is optional (empty string → NULL). Used by the
// admin moderation surface (BUG-010).
func (s *Service) RemoveComment(ctx context.Context, commentID, moderatorID pgtype.UUID, reason string) error {
	comment, err := s.read.GetComment(ctx,
		gen.GetCommentParams{ID: commentID, ViewerID: pgtype.UUID{}},
	)
	if err != nil {
		return fmt.Errorf("getting comment for remove: %w", err)
	}

	if comment.DeletedAt.Valid || comment.Status != "published" {
		return nil
	}

	var reasonPtr *string
	if reason != "" {
		reasonPtr = &reason
	}

	// C-010: the removal and the counter decrements commit atomically.
	if err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		if err := q.RemoveComment(ctx, gen.RemoveCommentParams{
			ID: commentID,

			RemovedBy:     moderatorID,
			RemovedReason: reasonPtr,
		}); err != nil {
			return fmt.Errorf("removing comment: %w", err)
		}

		return decrementCommentCountersTx(ctx, q, comment)
	}); err != nil {
		return err
	}

	s.purgeCommentThread(ctx, comment.ContentID)

	return nil
}

// decrementCommentCountersTx keeps the denormalized content.comment_count and
// the parent comment's reply_count in sync when a published comment is
// soft-deleted or removed. Runs inside the caller's transaction so the
// delete/remove and the counters commit or roll back together (C-010).
func decrementCommentCountersTx(ctx context.Context, q *gen.Queries, comment gen.GetCommentRow) error {
	if err := q.DecrementContentCommentCount(ctx,
		comment.ContentID,
	); err != nil {
		return fmt.Errorf("decrementing content comment_count: %w", err)
	}

	if err := q.DecrementLinkedContentCommentCount(ctx,
		comment.ContentID,
	); err != nil {
		return fmt.Errorf("decrementing linked content comment_count: %w", err)
	}

	if comment.ParentID.Valid {
		if err := q.DecrementCommentReplyCount(ctx,
			comment.ParentID,
		); err != nil {
			return fmt.Errorf("decrementing parent reply_count: %w", err)
		}
	}

	return nil
}

// PinComment pins a comment (only content author or moderator). The pin must
// only be possible on comments the pinner can actually see (C-018).
func (s *Service) PinComment(ctx context.Context, commentID, userID pgtype.UUID) error {
	comment, err := s.checkCommentVisible(ctx, commentID, userID)
	if err != nil {
		return err
	}

	if err := s.write.PinComment(ctx,
		commentID,
	); err != nil {
		return fmt.Errorf("pinning comment: %w", err)
	}

	s.purgeCommentThread(ctx, comment.ContentID)

	return nil
}

// UnpinComment unpins a comment.
func (s *Service) UnpinComment(ctx context.Context, commentID, userID pgtype.UUID) error {
	comment, err := s.checkCommentVisible(ctx, commentID, userID)
	if err != nil {
		return err
	}

	if err := s.write.UnpinComment(ctx,
		commentID,
	); err != nil {
		return fmt.Errorf("unpinning comment: %w", err)
	}

	s.purgeCommentThread(ctx, comment.ContentID)

	return nil
}

// checkCommentVisible resolves a comment's parent content and verifies the
// caller can see it — shared by pin/unpin/update-moderate guards. Returns
// the comment row so callers can reuse ContentID without a second read.
func (s *Service) checkCommentVisible(ctx context.Context, commentID, userID pgtype.UUID) (gen.GetCommentRow, error) {
	comment, err := s.read.GetComment(ctx, gen.GetCommentParams{ID: commentID, ViewerID: pgtype.UUID{}})
	if err != nil {
		return comment, fmt.Errorf("getting comment: %w", err)
	}

	visible, err := s.CanViewComments(ctx, comment.ContentID, userID, true)
	if err != nil {
		return comment, err
	}

	if !visible {
		return comment, fmt.Errorf("%w: comment", errpkg.ErrNotFound)
	}

	return comment, nil
}

// ---------------------------------------------------------------------------
// Comment Votes
// ---------------------------------------------------------------------------

// VoteComment upserts a vote on a comment and recalculates the vote score.
// The target must be a live published comment — votes on deleted, removed, or
// nonexistent comments are rejected (C-007). Returns the parent content ID
// and the net vote-score delta so the caller can feed the engagement
// counter (E-006).
func (s *Service) VoteComment(ctx context.Context, commentID, userID pgtype.UUID, value int16) (pgtype.UUID, int16, error) {
	if value != 1 && value != -1 {
		return pgtype.UUID{}, 0, fmt.Errorf("vote value must be 1 or -1: %w", errpkg.ErrInvalid)
	}

	target, err := s.read.GetComment(ctx,
		gen.GetCommentParams{ID: commentID, ViewerID: pgtype.UUID{}},
	)
	if err != nil {
		return pgtype.UUID{}, 0, fmt.Errorf("getting comment for vote: %w", err)
	}

	if target.DeletedAt.Valid || target.Status != "published" {
		return pgtype.UUID{}, 0, fmt.Errorf("%w: comment", errpkg.ErrNotFound)
	}

	// Self-votes are rejected — upvoting your own comment inflates the score
	// signal (same policy as forum votes).
	if target.AuthorUserID == userID {
		return pgtype.UUID{}, 0, fmt.Errorf("%w: cannot vote on your own comment", errpkg.ErrInvalid)
	}

	// §41 (BLK-002 parity): a mutual block between voter and comment author
	// forbids the vote — same class of interaction as CreateComment's check.
	if target.AuthorUserID.Valid && target.AuthorUserID != userID {
		blocked, bErr := s.read.IsBlocked(ctx, gen.IsBlockedParams{
			BlockerID: userID,
			BlockedID: target.AuthorUserID,
		})
		if bErr != nil {
			return pgtype.UUID{}, 0, fmt.Errorf("checking block status: %w", bErr)
		}
		if blocked {
			return pgtype.UUID{}, 0, fmt.Errorf("%w: user_blocked", errpkg.ErrForbidden)
		}
	}

	// C-014: votes only count on comments the voter can actually see — the
	// comment is only as visible as its parent content.
	visible, err := s.CanViewComments(ctx, target.ContentID, userID, true)
	if err != nil {
		return pgtype.UUID{}, 0, err
	}

	if !visible {
		return pgtype.UUID{}, 0, fmt.Errorf("%w: comment", errpkg.ErrNotFound)
	}

	// The vote upsert and the score recalculation commit atomically (C-010).
	// The previous vote is read inside the tx so the returned delta is the
	// true score change (new=+value, switch=±2, repeat=0).
	var delta int16
	var voteTsMicro int64
	if err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		prev, err := q.GetCommentVote(ctx, gen.GetCommentVoteParams{
			CommentID: commentID,
			UserID:    userID,
		})
		prevValue := int16(0)
		if err == nil {
			prevValue = prev.Value
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("getting previous comment vote: %w", err)
		}

		vote, err := q.UpsertCommentVote(ctx, gen.UpsertCommentVoteParams{
			CommentID: commentID,
			UserID:    userID,
			Value:     value,
		})
		if err != nil {
			return fmt.Errorf("voting on comment: %w", err)
		}
		voteTsMicro = vote.UpdatedAt.Time.UnixMicro()

		if err := q.RecalculateCommentVoteScore(ctx,
			commentID,
		); err != nil {
			return fmt.Errorf("recalculating comment vote score: %w", err)
		}

		delta = value - prevValue
		return nil
	}); err != nil {
		return pgtype.UUID{}, 0, err
	}

	// ADR-136: votes move the author's points — the current direction earns
	// reaction.added / deducts reaction.negative, and flipping or removing
	// a previous vote emits the matching revert so the balance converges
	// to the current vote value (monotonic seq references).
	if delta != 0 && target.AuthorUserID != userID {
		s.emitVoteEvents(ctx, "comment", commentID, userID, target.AuthorUserID, value, value-delta, voteTsMicro)
	}

	return target.ContentID, delta, nil
}

// emitVoteEvents emits the direction award plus the revert for a flipped or
// removed previous vote. prevValue is the stored vote before this change
// (0 = none). Fire-and-forget; seq refs make every physical transition
// unique while replays of the same transition dedupe.
func (s *Service) emitVoteEvents(ctx context.Context, entityType string, entityID, voterID, authorID pgtype.UUID, value, prevValue int16, transitionMicro int64) {
	prefix := fmt.Sprintf("vote:%s:%s:%s:", entityType, entityID.String(), voterID.String())
	// The ref embeds the transition timestamp (clock_timestamp on the vote
	// row, wall time for removals) — unique per physical change without any
	// counting, and replay-safe since unchanged votes emit nothing.
	ref := fmt.Sprintf("%s%d:%d", prefix, value, transitionMicro)

	if value == 1 {
		s.emitActivity(ctx, authorID, wallet.ActivityKeyReactionAdded, ref, nil)
	} else if value == -1 {
		s.emitActivity(ctx, authorID, wallet.ActivityKeyReactionNegative, ref, nil)
	}

	// Revert is a compensation entry: it applies the exact negative of the
	// prior award's ledger amount (resolved at processing via undoes). No
	// prior award event → nothing to undo (pre-feature votes, etc.).
	var priorKey string
	if prevValue == 1 {
		priorKey = wallet.ActivityKeyReactionAdded
	} else if prevValue == -1 {
		priorKey = wallet.ActivityKeyReactionNegative
	}
	if priorKey == "" {
		return
	}
	priorRef, err := s.write.GetLatestActivityEventReferenceByPrefixAndKey(ctx,
		gen.GetLatestActivityEventReferenceByPrefixAndKeyParams{ActivityKey: priorKey, Prefix: prefix + "%"})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("emit vote events: prior award lookup failed", "prefix", prefix, "error", err)
		}
		return // nothing to undo
	}
	// The undo ref derives from the award (priorRef:undo), not this
	// transition — one compensation can ever fire per award, even if a
	// racing lookup picks a stale reference (ADR-136).
	undoes := map[string]interface{}{"undoes_key": priorKey, "undoes": priorRef}
	if prevValue == 1 {
		s.emitActivity(ctx, authorID, wallet.ActivityKeyReactionReverted, priorRef+":undo", undoes)
	} else {
		s.emitActivity(ctx, authorID, wallet.ActivityKeyReactionNegativeReverted, priorRef+":undo", undoes)
	}
}

// RemoveCommentVote removes a user's vote and recalculates the score.
// Platform-scoped per Guide §4.2/§9 (SEC-001). Returns the parent content
// ID and the net score delta (the negated previous vote, 0 when no vote
// existed) for the engagement counter (E-006). Idempotent: a missing
// comment is a no-op success, matching prior behavior.
func (s *Service) RemoveCommentVote(ctx context.Context, commentID, userID pgtype.UUID) (pgtype.UUID, int16, error) {
	target, err := s.read.GetComment(ctx, gen.GetCommentParams{ID: commentID, ViewerID: pgtype.UUID{}})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, 0, nil
		}
		return pgtype.UUID{}, 0, fmt.Errorf("getting comment for vote removal: %w", err)
	}

	var delta int16
	if err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		prev, err := q.GetCommentVote(ctx, gen.GetCommentVoteParams{
			CommentID: commentID,
			UserID:    userID,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // nothing to remove
			}
			return fmt.Errorf("getting previous comment vote: %w", err)
		}

		if err := q.DeleteCommentVote(ctx, gen.DeleteCommentVoteParams{
			CommentID: commentID,
			UserID:    userID,
		}); err != nil {
			return fmt.Errorf("removing comment vote: %w", err)
		}

		if err := q.RecalculateCommentVoteScore(ctx,
			commentID,
		); err != nil {
			return fmt.Errorf("recalculating comment vote score: %w", err)
		}

		delta = -prev.Value
		return nil
	}); err != nil {
		return pgtype.UUID{}, 0, err
	}

	// ADR-136: removing a vote reverts its award/penalty (value 0 = removed).
	if delta != 0 && target.AuthorUserID != userID {
		s.emitVoteEvents(ctx, "comment", commentID, userID, target.AuthorUserID, 0, -delta, time.Now().UTC().UnixMicro())
	}

	return target.ContentID, delta, nil
}

// ---------------------------------------------------------------------------
// Content Votes
// ---------------------------------------------------------------------------

// VoteContent upserts a vote on a contents row and recalculates the vote
// score. Mirrors VoteComment: the target must be a live published content
// the voter can actually see — votes on deleted, unpublished, or invisible
// content are rejected — and self-votes are denied. The upsert and the score
// recalculation commit atomically. Returns the new vote score so the caller
// can hand it to the VoteRail.
func (s *Service) VoteContent(ctx context.Context, contentID, userID pgtype.UUID, value int16) (int16, error) {
	if value != 1 && value != -1 {
		return 0, fmt.Errorf("vote value must be 1 or -1: %w", errpkg.ErrInvalid)
	}

	target, err := s.read.GetContentByID(ctx,
		contentID,
	)
	if err != nil {
		return 0, fmt.Errorf("getting content for vote: %w", err)
	}

	// GetContentByID already filters deleted_at IS NULL — only the
	// published check remains (deleted/unpublished both surface as 404).
	if target.Status != "published" {
		return 0, fmt.Errorf("%w: content", errpkg.ErrNotFound)
	}

	// Self-votes are rejected — upvoting your own content inflates the score
	// signal (same policy as comment/forum votes).
	if target.AuthorID == userID {
		return 0, fmt.Errorf("%w: cannot vote on your own content", errpkg.ErrInvalid)
	}

	// §41 parity: a mutual block between voter and content author forbids
	// the vote — same class of interaction as VoteComment/forum Vote.
	if target.AuthorID.Valid && target.AuthorID != userID {
		blocked, bErr := s.read.IsBlocked(ctx, gen.IsBlockedParams{
			BlockerID: userID,
			BlockedID: target.AuthorID,
		})
		if bErr != nil {
			return 0, fmt.Errorf("checking block status: %w", bErr)
		}
		if blocked {
			return 0, fmt.Errorf("%w: user_blocked", errpkg.ErrForbidden)
		}
	}

	// C-014 parity: votes only count on content the voter can actually see —
	// the same CanViewComments visibility predicate used by comment votes.
	visible, err := s.CanViewComments(ctx, contentID, userID, true)
	if err != nil {
		return 0, err
	}

	if !visible {
		return 0, fmt.Errorf("%w: content", errpkg.ErrNotFound)
	}

	// The vote upsert and the score recalculation commit atomically (C-010).
	// The previous vote is read inside the tx so the emitted revert matches
	// the true transition (new=+value, switch=±2, repeat=0).
	var delta int16
	var newScore int16
	var voteTsMicro int64
	if err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		prev, err := q.GetContentVote(ctx, gen.GetContentVoteParams{
			ContentID: contentID,
			UserID:    userID,
		})
		prevValue := int16(0)
		if err == nil {
			prevValue = prev.Value
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("getting previous content vote: %w", err)
		}

		vote, err := q.UpsertContentVote(ctx, gen.UpsertContentVoteParams{
			ContentID: contentID,
			UserID:    userID,
			Value:     value,
		})
		if err != nil {
			return fmt.Errorf("voting on content: %w", err)
		}
		voteTsMicro = vote.UpdatedAt.Time.UnixMicro()

		score, err := q.RecalculateContentVoteScore(ctx,
			contentID,
		)
		if err != nil {
			return fmt.Errorf("recalculating content vote score: %w", err)
		}
		// #nosec G115 // vote_score is bounded well below int16 in practice
		newScore = int16(score)

		delta = value - prevValue
		return nil
	}); err != nil {
		return 0, err
	}

	// ADR-136: votes move the author's points — same emit pattern as
	// VoteComment (entity type "content" keeps the ref namespace distinct).
	if delta != 0 && target.AuthorID != userID {
		s.emitVoteEvents(ctx, "content", contentID, userID, target.AuthorID, value, value-delta, voteTsMicro)
	}

	return newScore, nil
}

// RemoveContentVote removes a user's vote on a contents row and recalculates
// the score. Mirrors RemoveCommentVote: idempotent — a missing content row
// or absent vote is a no-op success. Returns the new vote score.
func (s *Service) RemoveContentVote(ctx context.Context, contentID, userID pgtype.UUID) (int16, error) {
	target, err := s.read.GetContentByID(ctx, contentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("getting content for vote removal: %w", err)
	}

	var delta int16
	var newScore int16
	if err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		prev, err := q.GetContentVote(ctx, gen.GetContentVoteParams{
			ContentID: contentID,
			UserID:    userID,
		})
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("getting previous content vote: %w", err)
			}
		} else {
			if err := q.DeleteContentVote(ctx, gen.DeleteContentVoteParams{
				ContentID: contentID,
				UserID:    userID,
			}); err != nil {
				return fmt.Errorf("removing content vote: %w", err)
			}

			delta = -prev.Value
		}

		// Always recalculate — even with nothing removed it is a harmless
		// self-correcting write and returns the true current score.
		score, err := q.RecalculateContentVoteScore(ctx,
			contentID,
		)
		if err != nil {
			return fmt.Errorf("recalculating content vote score: %w", err)
		}
		// #nosec G115 // vote_score is bounded well below int16 in practice
		newScore = int16(score)

		return nil
	}); err != nil {
		return 0, err
	}

	// ADR-136: removing a vote reverts its award/penalty (value 0 = removed).
	if delta != 0 && target.AuthorID != userID {
		s.emitVoteEvents(ctx, "content", contentID, userID, target.AuthorID, 0, -delta, time.Now().UTC().UnixMicro())
	}

	return newScore, nil
}

// VoteTargetBlocked reports whether a mutual block exists between voterID
// and the author of a votable entity ("comment" or "content"). VoteComment/
// VoteContent check the voter themselves — this helper exists so handlers
// can additionally block-check the OPERATOR when a delegated actor_id
// votes (spec §1.4: either party being blocked denies). Vote retraction
// is exempt (same posture as forum RemoveVote).
func (s *Service) VoteTargetBlocked(ctx context.Context, entityType string, entityID, voterID pgtype.UUID) (bool, error) {
	var entityAuthor pgtype.UUID
	switch entityType {
	case "comment":
		c, err := s.read.GetComment(ctx,
			gen.GetCommentParams{ID: entityID, ViewerID: pgtype.UUID{}},
		)
		if err != nil {
			return false, err
		}
		entityAuthor = c.AuthorUserID
	case "content":
		t, err := s.read.GetContentByID(ctx,
			entityID,
		)
		if err != nil {
			return false, err
		}
		entityAuthor = t.AuthorID
	default:
		return false, fmt.Errorf("%w: entity type must be 'comment' or 'content'", errpkg.ErrInvalid)
	}
	if !entityAuthor.Valid || entityAuthor == voterID {
		return false, nil
	}
	return s.read.IsBlocked(ctx, gen.IsBlockedParams{
		BlockerID: voterID,
		BlockedID: entityAuthor,
	})
}

// ---------------------------------------------------------------------------
// Counts
// ---------------------------------------------------------------------------

// CountTopLevelCommentsByContent returns the total number of top-level
// comments for content (tombstones included, matching the list predicate) —
// used for the list endpoint's pagination meta (C-011).
func (s *Service) CountTopLevelCommentsByContent(ctx context.Context, contentID pgtype.UUID) (int32, error) {
	count, err := s.read.CountTopLevelCommentsByContent(ctx,
		contentID,
	)
	if err != nil {
		return 0, fmt.Errorf("counting top-level comments: %w", err)
	}

	return count, nil
}

// CountCommentsByContent returns the total comment count for content.
func (s *Service) CountCommentsByContent(ctx context.Context, contentID pgtype.UUID) (int32, error) {
	count, err := s.read.CountCommentsByContent(ctx,
		contentID,
	)
	if err != nil {
		return 0, fmt.Errorf("counting comments: %w", err)
	}

	return count, nil
}

// RecordCommentView records that a user viewed a comment (Section 49 —
// optional reply view tracking). Idempotent via the (comment_id, user_id)
// PK; the trg_comment_views_increment trigger bumps comments.view_count.
func (s *Service) RecordCommentView(ctx context.Context, commentID, userID pgtype.UUID) error {
	if err := s.write.InsertCommentView(ctx, gen.InsertCommentViewParams{
		CommentID:  commentID,
		UserID:     userID,
		GatedTypes: features.GatedContentTypes(ctx, s.flags),
	}); err != nil {
		return fmt.Errorf("recording comment view: %w", err)
	}

	return nil
}

// RecordCommentViews batch-records views for a set of comments (Guide §4.3 —
// one round trip per thread, not per comment). Same live-comment guard and
// idempotency as RecordCommentView.
func (s *Service) RecordCommentViews(ctx context.Context, commentIDs []pgtype.UUID, userID pgtype.UUID) error {
	if len(commentIDs) == 0 {
		return nil
	}

	if err := s.write.InsertCommentViews(ctx, gen.InsertCommentViewsParams{
		CommentIds: commentIDs,
		UserID:     userID,
		GatedTypes: features.GatedContentTypes(ctx, s.flags),
	}); err != nil {
		return fmt.Errorf("recording comment views: %w", err)
	}

	return nil
}
