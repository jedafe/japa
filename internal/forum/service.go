package forum

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/wallet"
	"github.com/jedafe/japa/internal/worker"
)

// CreateThreadInput holds parameters for creating a new forum thread.
type CreateThreadInput struct {
	ContentID         pgtype.UUID
	SpaceID           pgtype.UUID
	ParentReplyID     pgtype.UUID
	Title             string
	Slug              string
	Body              []byte
	IsAnonymous       bool
	EditWindowMinutes int32
	// CreatedByUserID records the authenticated operator when the visible
	// author is a delegated persona (§68). Internal ownership only — never
	// serialized; grants the operator author-equivalent manage rights.
	CreatedByUserID pgtype.UUID
	// Poll, when provided, is created in the same transaction as the thread.
	Poll *PollInput
}

// forumSettingsReader is the subset of config.Settings the forum service reads
// for hot-reloadable limits. Local interface so forum does not import config.
type forumSettingsReader interface {
	GetIntOr(ctx context.Context, key string, fallback int) int
}

// SetSettings injects the hot-reloadable settings reader.
func (s *Service) SetSettings(r forumSettingsReader) {
	s.settings = r
}

// reservedForumSlugs are first-segment paths under /thread/ that route to
// endpoints other than GET /thread/{slug} — a thread carrying one of these
// slugs is unreachable because chi's static segment wins over the {slug}
// wildcard. Matches both the API routes registered in server.go and the
// frontend /thread/rss.xml feed route.
var reservedForumSlugs = map[string]struct{}{
	"ama":       {},
	"bookmarks": {},
	"polls":     {},
	"replies":   {},
	"tags":      {},
	"rss.xml":   {},
}

// deconflictForumSlug suffixes a reserved slug so the thread stays reachable.
func deconflictForumSlug(slug string) string {
	if _, reserved := reservedForumSlugs[strings.ToLower(slug)]; reserved {
		return slug + "-thread"
	}
	return slug
}

// Note on slugs: forum_threads.slug is globally unique (URL addressing). We
// intentionally do NOT auto-suffix — a collision means the title is taken and
// surfaces as ErrDuplicate (409), rather than minting -2/-3 threads that read
// as duplicate content. System-driven writes that legitimately need silent
// dedupe go through content.ensureUniqueSlugWithQueries instead.

// CreateThread creates a new forum thread and optionally a poll in a single
// transaction. The poll is only created when input.Poll is non-nil and has at
// least two options, so the thread and its poll are always committed (or
// rolled back) together.
func (s *Service) CreateThread(ctx context.Context, authorUserID pgtype.UUID, input CreateThreadInput) (gen.ForumThread, error) {
	if input.Title == "" {
		return gen.ForumThread{}, errors.New("title is required")
	}

	input.Slug = deconflictForumSlug(input.Slug)

	editWindow := input.EditWindowMinutes
	if editWindow <= 0 {
		// Hot-reloadable default (forum.edit_window_minutes); falls back to the
		// compiled-in default when unset or settings not injected. See AUDIT-BE-009.
		def := DefaultEditWindowMinutes
		if s.settings != nil {
			def = s.settings.GetIntOr(ctx, "forum.edit_window_minutes", DefaultEditWindowMinutes)
		}

		editWindow = int32(def) //nolint:gosec // G115: bounded
	}

	if input.Body == nil {
		input.Body = []byte("[]")
	}

	if input.Poll != nil {
		if err := validatePollInput(input.Poll); err != nil {
			return gen.ForumThread{}, err
		}
	}

	thread, err := db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (gen.ForumThread, error) {
		t, err := q.CreateForumThread(ctx, gen.CreateForumThreadParams{
			ContentID:         input.ContentID,
			SpaceID:           input.SpaceID,
			AuthorUserID:      authorUserID,
			ParentReplyID:     input.ParentReplyID,
			Title:             input.Title,
			Slug:              input.Slug,
			Body:              input.Body,
			IsAnonymous:       input.IsAnonymous,
			EditWindowMinutes: editWindow,
			CreatedByUserID:   input.CreatedByUserID,
		})
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return gen.ForumThread{}, ErrThreadSlugTaken
			}
			return gen.ForumThread{}, fmt.Errorf("creating forum thread: %w", err)
		}

		if input.Poll != nil {
			poll, err := q.CreateForumPoll(ctx, gen.CreateForumPollParams{
				ThreadID:      t.ID,
				Question:      input.Poll.Question,
				IsMultiSelect: input.Poll.IsMultiSelect,
				CloseAt:       input.Poll.CloseAt,
			})
			if err != nil {
				return gen.ForumThread{}, fmt.Errorf("creating forum poll: %w", err)
			}

			for i, opt := range input.Poll.Options {
				pos := opt.Position
				if pos == 0 {
					pos = int32(i) //nolint:gosec // options count is bounded by validatePollInput
				}

				if _, err := q.AddForumPollOption(ctx, gen.AddForumPollOptionParams{
					PollID:   poll.ID,
					Label:    opt.Label,
					Position: pos,
				}); err != nil {
					return gen.ForumThread{}, fmt.Errorf("adding poll option: %w", err)
				}
			}
		}

		return forumThreadFromCreateRow(t), nil
	})
	if err != nil {
		return gen.ForumThread{}, err
	}

	// Fire-and-forget forum.thread.created webhook (Section 12). Rule 8.
	s.emitWebhook(ctx, "forum.thread.created", map[string]any{
		"thread_id": thread.ID, "author_id": authorUserID, "slug": thread.Slug,
	})

	return thread, nil
}

// validatePollInput checks the minimum fields required for an embedded poll.
func validatePollInput(p *PollInput) error {
	if p.Question == "" {
		return errors.New("poll question is required")
	}

	if len(p.Options) < 2 {
		return errors.New("poll requires at least 2 options")
	}

	for i, opt := range p.Options {
		if opt.Label == "" {
			return fmt.Errorf("poll option %d label is required", i+1)
		}
	}

	return nil
}

// GetThread retrieves a forum thread by ID.
func (s *Service) GetThread(ctx context.Context, id pgtype.UUID) (gen.ForumThread, error) {
	return s.store.getThreadByID(ctx, id)
}

// GetThreadBySlug retrieves a forum thread by slug.
func (s *Service) GetThreadBySlug(ctx context.Context, slug string) (gen.ForumThread, error) {
	return s.store.getThreadBySlug(ctx, slug)
}

// ListThreadsBySpace returns paginated threads for a space.
func (s *Service) ListThreadsBySpace(ctx context.Context, spaceID pgtype.UUID, cursorCreatedAt pgtype.Timestamptz, cursorID pgtype.UUID, limit int32) ([]gen.ForumThread, error) {
	return s.store.listThreadsBySpace(ctx, spaceID, cursorCreatedAt, cursorID, limit)
}

// ListThreadsByAuthor returns paginated threads for an author.
func (s *Service) ListThreadsByAuthor(ctx context.Context, authorUserID pgtype.UUID, cursorCreatedAt pgtype.Timestamptz, cursorID pgtype.UUID, limit int32) ([]gen.ForumThread, error) {
	return s.store.listThreadsByAuthor(ctx, authorUserID, cursorCreatedAt, cursorID, limit)
}

// ListThreadsByPlatform returns all paginated threads for a platform (public listing).
func (s *Service) ListThreadsByPlatform(ctx context.Context, cursorCreatedAt pgtype.Timestamptz, cursorID pgtype.UUID, limit int32) ([]gen.ForumThread, error) {
	return s.store.listThreadsByPlatform(ctx, cursorCreatedAt, cursorID, limit)
}

// ListThreadsByTag returns paginated threads for a tag.
func (s *Service) ListThreadsByTag(ctx context.Context, tagID pgtype.UUID, cursorCreatedAt pgtype.Timestamptz, cursorID pgtype.UUID, limit int32) ([]gen.ForumThread, error) {
	return s.store.listThreadsByTag(ctx, tagID, cursorCreatedAt, cursorID, limit)
}

// UpdateThread updates a forum thread. The author can edit within
// edit_window_minutes; a moderator (or any holder of forum.thread.edit_any /
// super-admin wildcard) may edit at any time. Ref: Section 08 + §26 RBAC CRUD.
func (s *Service) UpdateThread(ctx context.Context, id, userID pgtype.UUID, title string, body []byte, isAnonymous bool) (gen.ForumThread, error) {
	thread, err := s.store.getThreadByID(ctx, id)
	if err != nil {
		return gen.ForumThread{}, fmt.Errorf("getting thread for update: %w", err)
	}

	if !s.canModerateThread(ctx, thread, userID, "forum.thread.edit_any") {
		return gen.ForumThread{}, errors.New("only the author or a moderator can edit this thread")
	}

	if !s.canModerateAny(ctx, thread.SpaceID, userID, "forum.thread.edit_any") &&
		(thread.AuthorUserID == userID || thread.CreatedByUserID == userID) {
		if expired := editWindowExpired(thread.EditWindowMinutes, thread.CreatedAt); expired {
			return gen.ForumThread{}, fmt.Errorf("%w: thread edit window has expired", ErrEditWindowExpired)
		}
	}

	if title == "" {
		title = thread.Title
	}

	if body == nil {
		body = thread.Body
	}

	updated, err := s.store.updateThread(ctx, gen.UpdateForumThreadParams{
		ID: id,

		Title:       title,
		Body:        body,
		IsAnonymous: isAnonymous,
	})
	if err != nil {
		return gen.ForumThread{}, err
	}

	s.emitWebhook(ctx, "forum.thread.updated", map[string]any{"thread_id": id, "actor_id": userID})

	return updated, nil
}

// DeleteThread soft-deletes a forum thread. The author or a moderator
// (forum.thread.delete_any / super-admin) may delete. Ref: Section 08 + §26.
func (s *Service) DeleteThread(ctx context.Context, id, userID pgtype.UUID) error {
	thread, err := s.store.getThreadByID(ctx, id)
	if err != nil {
		return fmt.Errorf("getting thread for delete: %w", err)
	}

	if !s.canModerateThread(ctx, thread, userID, "forum.thread.delete_any") {
		return errors.New("only the author or a moderator can delete this thread")
	}

	if err := s.store.softDeleteThread(ctx, id); err != nil {
		return err
	}

	s.emitWebhook(ctx, "forum.thread.deleted", map[string]any{"thread_id": id, "actor_id": userID})

	return nil
}

// SolveThread marks a thread as solved. Per Section 08, only the OP or a
// moderator (or a holder of forum.thread.solve / super-admin) may solve.
// When parentReplyID is not provided, the top-voted reply is used as the
// accepted answer (BL-012). Ref: Section 08 Solved flag.
func (s *Service) SolveThread(ctx context.Context, id, solverUserID, parentReplyID pgtype.UUID) error {
	thread, err := s.store.getThreadByID(ctx, id)
	if err != nil {
		return fmt.Errorf("getting thread for solve: %w", err)
	}

	if !s.canSolveThread(ctx, thread, solverUserID) {
		return errors.New("only the author or a moderator can solve this thread")
	}

	// If the caller did not pick an accepted reply, default to the top-voted
	// non-deleted reply so parent_reply_id is always populated.
	if !parentReplyID.Valid {
		if top, topErr := s.GetTopReplyForThread(ctx, id); topErr == nil {
			parentReplyID = top.ID
		} else if !errors.Is(topErr, pgx.ErrNoRows) {
			slog.Warn("forum: failed to fetch top reply when solving", "thread_id", id, "error", topErr)
		}
	}

	if err := s.store.solveThread(ctx, id, solverUserID, parentReplyID); err != nil {
		return err
	}

	s.emitWebhook(ctx, "forum.thread.solved", map[string]any{"thread_id": id, "solver_id": solverUserID, "parent_reply_id": parentReplyID})

	// ADR-136: the accepted-answer author earns forum.solution_marked points.
	if parentReplyID.Valid {
		if reply, rerr := s.store.getReplyByID(ctx, parentReplyID); rerr == nil && reply.AuthorUserID.Valid {
			s.emitActivity(ctx, reply.AuthorUserID, wallet.ActivityKeyForumSolutionMarked, "reply:"+parentReplyID.String(), nil)
		}
	}

	return nil
}

// UnsolveThread reverts the solved flag (DELETE /thread/{id}/solve).
// Ref: Section 08 Solved flag + api-routes-catalog L590.
func (s *Service) UnsolveThread(ctx context.Context, id, userID pgtype.UUID) error {
	thread, err := s.store.getThreadByID(ctx, id)
	if err != nil {
		return fmt.Errorf("getting thread for unsolve: %w", err)
	}

	if !s.canSolveThread(ctx, thread, userID) {
		return errors.New("only the author or a moderator can unsolve this thread")
	}

	return s.store.unsolveThread(ctx, id)
}

// canModerateThread reports whether the user may edit/delete the thread:
// the author, a space moderator of the thread's space, or a holder of the
// given _any node (super-admin satisfies this via the wildcard). Ref: §26.
func (s *Service) canModerateThread(ctx context.Context, thread gen.ForumThread, userID pgtype.UUID, anyNode string) bool {
	// The visible author OR the recorded operator of a delegated thread.
	if thread.AuthorUserID == userID || thread.CreatedByUserID == userID {
		return true
	}

	if s.store.isSpaceModerator(ctx, userID, thread.SpaceID) {
		return true
	}

	if s.rbac != nil && s.rbac.HasPermission(ctx, userID, anyNode) {
		return true
	}

	return false
}

// canModerateAny reports whether the user has a moderator-scope grant for the
// given permission node, without considering ownership. Used for reply edit/delete
// so a thread author who is not a moderator does not get other users' replies.
func (s *Service) canModerateAny(ctx context.Context, spaceID, userID pgtype.UUID, anyNode string) bool {
	if s.store.isSpaceModerator(ctx, userID, spaceID) {
		return true
	}

	if s.rbac != nil && s.rbac.HasPermission(ctx, userID, anyNode) {
		return true
	}

	return false
}

// canSolveThread reports whether the user may solve/unsolve the thread:
// the OP (including the recorded operator of a delegated thread), a space
// moderator, or a holder of forum.thread.solve (super-admin via wildcard).
// Ref: Section 08 "OP or moderator".
func (s *Service) canSolveThread(ctx context.Context, thread gen.ForumThread, userID pgtype.UUID) bool {
	if thread.AuthorUserID == userID || thread.CreatedByUserID == userID {
		return true
	}

	if s.store.isSpaceModerator(ctx, userID, thread.SpaceID) {
		return true
	}

	if s.rbac != nil && s.rbac.HasPermission(ctx, userID, "forum.thread.solve") {
		return true
	}

	return false
}

// ---------------------------------------------------------------------------
// Replies
// ---------------------------------------------------------------------------

// CreateReplyInput holds parameters for creating a new forum reply.
type CreateReplyInput struct {
	ParentReplyID pgtype.UUID
	Body          []byte
	IsAnonymous   bool
	// CreatedByUserID is the operator when the reply is attributed to a
	// persona via an author_id override (delegated-authorship spec). Zero
	// (invalid) for normal replies.
	CreatedByUserID pgtype.UUID
}

// CreateReply creates a new reply and increments the parent thread's reply_count.
// maxForumReplyDepth mirrors the §49 comment nesting cap — reply trees
// deeper than this are rejected at the service layer.
const maxForumReplyDepth = 3

func (s *Service) CreateReply(ctx context.Context, threadID, authorUserID pgtype.UUID, input CreateReplyInput) (gen.ForumReply, error) {
	if input.Body == nil {
		input.Body = []byte("[]")
	}

	// F-001: the thread must exist — forum_threads uses soft deletes, so the
	// FK alone would happily accept replies on deleted threads.
	thread, err := s.store.getThreadByID(ctx, threadID)
	if err != nil {
		return gen.ForumReply{}, fmt.Errorf("getting thread: %w", err)
	}

	// §41 strict: a blocked actor cannot reply on the thread author's thread.
	if blocked, bErr := s.IsBlocked(ctx, authorUserID, thread.AuthorUserID); bErr == nil && blocked {
		return gen.ForumReply{}, errpkg.ErrForbidden
	}

	// F-009: a viewer who can only see the title cannot reply to content
	// they cannot read (members-only/private spaces).
	if err := s.requireFullThreadAccess(ctx, threadID, authorUserID); err != nil {
		return gen.ForumReply{}, err
	}

	// F-001: the parent reply must belong to THIS thread, be live, and not
	// push the tree past maxForumReplyDepth.
	if input.ParentReplyID.Valid {
		if err := s.validateReplyParent(ctx, threadID, input.ParentReplyID); err != nil {
			return gen.ForumReply{}, err
		}
	}

	// F-003: the insert and the denormalized reply_count increment commit
	// atomically — the previous log-and-continue path drifted counters.
	reply, err := db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (gen.ForumReply, error) {
		r, err := q.CreateForumReply(ctx, gen.CreateForumReplyParams{
			ThreadID:        threadID,
			ParentReplyID:   input.ParentReplyID,
			AuthorUserID:    authorUserID,
			Body:            input.Body,
			IsAnonymous:     input.IsAnonymous,
			CreatedByUserID: input.CreatedByUserID,
		})
		if err != nil {
			return gen.ForumReply{}, fmt.Errorf("creating forum reply: %w", err)
		}

		if err := q.IncrementThreadReplyCount(ctx, gen.IncrementThreadReplyCountParams{
			ID:    threadID,
			Delta: 1,
		}); err != nil {
			return gen.ForumReply{}, fmt.Errorf("incrementing reply count: %w", err)
		}

		return r, nil
	})
	if err != nil {
		return gen.ForumReply{}, err
	}

	// §88 question_approval_required: if the parent thread is an AMA with
	// question_approval_required = true and the reply author is not the
	// host, mark the reply as pending host approval (BUG-003).
	amaPending := false

	if s.amaQuestions != nil && thread.AmaConfig != nil {
		if thread.AuthorUserID != authorUserID && amaRequiresApproval(thread.AmaConfig) {
			if markErr := s.amaQuestions.MarkReplyPending(ctx, reply.ID); markErr != nil {
				slog.Warn("ama: failed to mark reply pending", "reply_id", reply.ID, "error", markErr)
			} else {
				amaPending = true
				reply.AmaPending = true
			}
		}
	}

	s.emitWebhook(ctx, "forum.reply.created", map[string]any{
		"reply_id": reply.ID, "thread_id": threadID, "author_id": authorUserID,
	})

	// BUG-013: Notify the thread author about the reply (fire-and-forget, Rule 8).
	// Don't notify if the reply author is the thread author.
	// F-002 / C-003 parity: anonymous replies never attribute an actor —
	// the notification would de-anonymize the author in the recipient's feed.
	// An AMA-pending reply still notifies the host (it's a moderation queue
	// signal) but with a zeroed actor UUID.
	if s.notifier != nil && thread.AuthorUserID != authorUserID &&
		(!reply.IsAnonymous || amaPending) {
		notifyType := "forum_reply"
		if amaPending {
			// §88: host notified when questions queue up.
			notifyType = "ama_question_pending"
		}

		actorID := authorUserID
		if reply.IsAnonymous {
			actorID = pgtype.UUID{}
		}

		go func() { // #nosec G118 -- fire-and-forget: request ctx is cancelled on HTTP return (Rule 8)
			notifyCtx := context.Background()
			subjectTitle := thread.Title
			subjectType := "forum_thread"
			subjectID := threadID
			subjectURL := "/thread/" + thread.Slug
			_ = s.notifier.DispatchNotification(
				notifyCtx, thread.AuthorUserID,
				notifyType, subjectTitle,
				actorID,
				subjectType, subjectID,
				subjectURL,
			)
		}()
	}

	// BUG-011/012: Enqueue fan-out tasks for activity feed and search indexing
	// (fire-and-forget, Rule 8).
	if s.asynq != nil {
		go func() {
			payload, _ := json.Marshal(map[string]any{
				"entity_type": "forum_reply",
				"entity_id":   reply.ID.String(),
				"thread_id":   threadID.String(),
				"author_id":   authorUserID.String(),
			})
			_, _ = s.asynq.Enqueue(
				asynq.NewTask(
					worker.TypeContentFanOutToFeeds, payload,
					asynq.Queue(worker.QueueForTask(worker.TypeContentFanOutToFeeds)),
				),
				asynq.MaxRetry(3),
			)
			// §12 stale-index fix: re-index the parent thread (not the reply)
			// since there is no forum_reply index — the thread document's
			// excerpt/solved status may change when a reply is added.
			searchPayload, _ := json.Marshal(map[string]string{
				"entity_type": "forum_thread",
				"entity_id":   threadID.String(),

				"operation": "index",
			})
			_, _ = s.asynq.Enqueue(
				asynq.NewTask(
					worker.TypeSearchIndexSync, searchPayload,
					asynq.Queue(worker.QueueForTask(worker.TypeSearchIndexSync)),
				),
				asynq.MaxRetry(3),
			)
		}()
	}

	return reply, nil
}

// ThreadAccessLevel enumerates what a viewer may see on a forum thread,
// driven by the containing space's visibility (§05):
//   - 'public'  → ThreadAccessFull for everyone (also threads with no space)
//   - 'members' → ThreadAccessTitleOnly for non-members (title visible,
//     body + replies hidden — the space owner's default)
//   - 'private' → ThreadAccessNone for non-members (404 — the owner chose
//     to hide the space's forum content entirely)
//
// Members always get ThreadAccessFull.
type ThreadAccessLevel int

const (
	ThreadAccessNone ThreadAccessLevel = iota
	ThreadAccessTitleOnly
	ThreadAccessFull
)

// ErrMembersOnly is returned when a non-member tries to read or interact
// with members-only forum content (title_only → 403 members_only).
var ErrMembersOnly = errors.New("only space members can access this thread")

// ErrThreadSlugTaken is returned when a thread insert hits the unique
// forum_threads.slug index — the title is taken (→ 409 already_exists).
var ErrThreadSlugTaken = errors.New("a thread with this title already exists")

// ThreadAccessLevel resolves the viewer's access to a thread via its
// containing space (F-009).
func (s *Service) ThreadAccessLevel(ctx context.Context, threadID, viewerID pgtype.UUID) (ThreadAccessLevel, error) {
	row, err := s.store.read.GetForumThreadSpaceAccess(ctx, gen.GetForumThreadSpaceAccessParams{
		ThreadID: threadID,
		ViewerID: viewerID,
	})
	if err != nil {
		return ThreadAccessNone, err
	}

	return spaceAccessLevel(row.SpaceVisibility, row.IsMember), nil
}

// SpaceAccessLevel resolves the viewer's access to a space directly
// (space-scoped thread listings).
func (s *Service) SpaceAccessLevel(ctx context.Context, spaceID, viewerID pgtype.UUID) (ThreadAccessLevel, error) {
	row, err := s.store.read.GetSpaceAccess(ctx, gen.GetSpaceAccessParams{
		SpaceID:  spaceID,
		ViewerID: viewerID,
	})
	if err != nil {
		return ThreadAccessNone, err
	}

	return spaceAccessLevel(row.SpaceVisibility, row.IsMember), nil
}

func spaceAccessLevel(visibility string, isMember bool) ThreadAccessLevel {
	if isMember {
		return ThreadAccessFull
	}

	switch visibility {
	case "private":
		return ThreadAccessNone
	case "members":
		return ThreadAccessTitleOnly
	default:
		return ThreadAccessFull
	}
}

// requireFullThreadAccess gates reply/vote mutations — a viewer who can only
// see the title cannot interact with content they cannot read.
func (s *Service) requireFullThreadAccess(ctx context.Context, threadID, viewerID pgtype.UUID) error {
	level, err := s.ThreadAccessLevel(ctx, threadID, viewerID)
	if err != nil {
		return err
	}

	if level != ThreadAccessFull {
		return fmt.Errorf("%w: join the space to participate", ErrMembersOnly)
	}

	return nil
}

// validateReplyParent walks the parent chain of a proposed reply parent.
// The parent must exist (deleted replies fail the lookup), belong to the
// same thread, and the resulting tree must not exceed maxForumReplyDepth
// (F-001 / §49 parity).
func (s *Service) validateReplyParent(ctx context.Context, threadID, parentID pgtype.UUID) error {
	depth := 1 // the parent itself

	for {
		parent, err := s.store.getReplyByID(ctx, parentID)
		if err != nil {
			return fmt.Errorf("%w: parent reply", errpkg.ErrNotFound)
		}

		if parent.ThreadID != threadID {
			return fmt.Errorf("%w: parent reply belongs to a different thread", errpkg.ErrInvalid)
		}

		if !parent.ParentReplyID.Valid {
			break
		}

		depth++
		if depth >= maxForumReplyDepth {
			return fmt.Errorf("%w: reply depth exceeds %d", errpkg.ErrInvalid, maxForumReplyDepth)
		}

		parentID = parent.ParentReplyID
	}

	return nil
}

// GetReply retrieves a reply by ID.
func (s *Service) GetReply(ctx context.Context, id pgtype.UUID) (gen.ForumReply, error) {
	return s.store.getReplyByID(ctx, id)
}

// ListRepliesByThread returns all replies for a thread.
func (s *Service) ListRepliesByThread(ctx context.Context, threadID pgtype.UUID) ([]gen.ForumReply, error) {
	return s.store.listRepliesByThread(ctx, threadID)
}

// UpdateReply updates a reply's body. The author can edit within the parent
// thread's edit_window_minutes; a moderator (forum.reply.edit_any /
// super-admin) may edit at any time. Ref: §26 RBAC CRUD.
func (s *Service) UpdateReply(ctx context.Context, id, userID pgtype.UUID, body []byte) (gen.ForumReply, error) {
	reply, err := s.store.getReplyByID(ctx, id)
	if err != nil {
		return gen.ForumReply{}, fmt.Errorf("getting reply for update: %w", err)
	}

	// Delegated authorship: the operator recorded in created_by_user_id holds
	// the same owner rights as the persona author.
	isOwner := reply.AuthorUserID == userID || reply.CreatedByUserID == userID

	if !isOwner && !s.canModerateReply(ctx, reply, userID, "forum.reply.edit_any") {
		return gen.ForumReply{}, fmt.Errorf("%w: only the author or a moderator can edit this reply", errpkg.ErrForbidden)
	}

	if isOwner && !s.canModerateReply(ctx, reply, userID, "forum.reply.edit_any") {
		// F-009: an author removed from the space loses edit access too —
		// they can no longer read the content they're editing.
		if err := s.requireFullThreadAccess(ctx, reply.ThreadID, userID); err != nil {
			return gen.ForumReply{}, err
		}

		thread, terr := s.store.getThreadByID(ctx, reply.ThreadID)
		if terr == nil {
			if expired := editWindowExpired(thread.EditWindowMinutes, reply.CreatedAt); expired {
				return gen.ForumReply{}, fmt.Errorf("%w: reply edit window has expired", ErrEditWindowExpired)
			}
		}
	}

	if body == nil {
		body = reply.Body
	}

	updated, err := s.store.updateReply(ctx, gen.UpdateForumReplyParams{
		ID: id,

		Body: body,
	})
	if err != nil {
		return gen.ForumReply{}, err
	}

	s.emitWebhook(ctx, "forum.reply.updated", map[string]any{"reply_id": id, "actor_id": userID})

	// The reply may be the accepted answer; clear the thread's QAPage JSON-LD
	// cache so the next GET uses the updated body.
	s.deleteJSONLDCache(ctx, reply.ThreadID)

	return updated, nil
}

// DeleteReply soft-deletes a reply and decrements the thread reply count.
// The author or a moderator (forum.reply.delete_any / super-admin) may
// delete. Ref: §26 RBAC CRUD.
func (s *Service) DeleteReply(ctx context.Context, id, userID pgtype.UUID) error {
	reply, err := s.store.getReplyByID(ctx, id)
	if err != nil {
		return fmt.Errorf("getting reply for delete: %w", err)
	}

	// Delegated authorship: the operator recorded in created_by_user_id holds
	// the same owner rights as the persona author.
	isOwner := reply.AuthorUserID == userID || reply.CreatedByUserID == userID

	if !isOwner && !s.canModerateReply(ctx, reply, userID, "forum.reply.delete_any") {
		return fmt.Errorf("%w: only the author or a moderator can delete this reply", errpkg.ErrForbidden)
	}

	if isOwner && !s.canModerateReply(ctx, reply, userID, "forum.reply.delete_any") {
		// F-009: an author removed from the space loses delete access too.
		if err := s.requireFullThreadAccess(ctx, reply.ThreadID, userID); err != nil {
			return err
		}
	}

	// F-003: the delete and the reply_count decrement commit atomically.
	if err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		if err := q.SoftDeleteForumReply(ctx,
			id,
		); err != nil {
			return fmt.Errorf("deleting reply: %w", err)
		}

		return q.IncrementThreadReplyCount(ctx, gen.IncrementThreadReplyCountParams{
			ID:    reply.ThreadID,
			Delta: -1,
		})
	}); err != nil {
		return err
	}

	s.emitWebhook(ctx, "forum.reply.deleted", map[string]any{"reply_id": id, "actor_id": userID})

	// The reply may have been the accepted answer; clear QAPage JSON-LD cache.
	s.deleteJSONLDCache(ctx, reply.ThreadID)

	return nil
}

// canModerateReply reports whether the user may edit/delete the reply via a
// moderator-override node. Resolves the reply's thread to check space
// moderation. Ref: §26.
func (s *Service) canModerateReply(ctx context.Context, reply gen.ForumReply, userID pgtype.UUID, anyNode string) bool {
	if s.rbac != nil && s.rbac.HasPermission(ctx, userID, anyNode) {
		return true
	}
	// Resolve the thread to check space moderation.
	thread, err := s.store.getThreadByID(ctx, reply.ThreadID)
	if err != nil {
		return false
	}

	return s.store.isSpaceModerator(ctx, userID, thread.SpaceID)
}

// ---------------------------------------------------------------------------
// Votes
// ---------------------------------------------------------------------------

// VoteInput holds parameters for a vote operation.
type VoteInput struct {
	EntityType string
	EntityID   pgtype.UUID
	Value      int16
}

// Vote upserts a vote on a thread or reply and recalculates the entity's
// score. Returns the vote, the thread's backing content ID, and the net
// score delta so callers can feed content_scores.vote_score (E-006).
func (s *Service) Vote(ctx context.Context, userID pgtype.UUID, input VoteInput) (gen.ForumVote, pgtype.UUID, int16, error) {
	if input.Value != VoteDown && input.Value != VoteUp {
		return gen.ForumVote{}, pgtype.UUID{}, 0, fmt.Errorf("%w: vote value must be -1 or 1", errpkg.ErrInvalid)
	}

	if input.EntityType != EntityTypeThread && input.EntityType != EntityTypeReply {
		return gen.ForumVote{}, pgtype.UUID{}, 0, fmt.Errorf("%w: entity type must be 'thread' or 'reply'", errpkg.ErrInvalid)
	}

	// F-005 / C-007 parity: votes only count on live entities — a deleted
	// thread (or reply / reply on a deleted thread) rejects the vote.
	// F-009: votes also only count where the voter can read the content.
	var thread gen.ForumThread
	var entityAuthor pgtype.UUID

	switch input.EntityType {
	case EntityTypeThread:
		t, err := s.store.getThreadByID(ctx, input.EntityID)
		if err != nil {
			return gen.ForumVote{}, pgtype.UUID{}, 0, fmt.Errorf("%w: thread", errpkg.ErrNotFound)
		}
		if t.AuthorUserID == userID {
			return gen.ForumVote{}, pgtype.UUID{}, 0, fmt.Errorf("%w: cannot vote on your own thread", errpkg.ErrInvalid)
		}
		thread = t
		entityAuthor = t.AuthorUserID
	case EntityTypeReply:
		reply, err := s.store.getReplyByID(ctx, input.EntityID)
		if err != nil {
			return gen.ForumVote{}, pgtype.UUID{}, 0, fmt.Errorf("%w: reply", errpkg.ErrNotFound)
		}
		if reply.AuthorUserID == userID {
			return gen.ForumVote{}, pgtype.UUID{}, 0, fmt.Errorf("%w: cannot vote on your own reply", errpkg.ErrInvalid)
		}
		entityAuthor = reply.AuthorUserID

		t, err := s.store.getThreadByID(ctx, reply.ThreadID)
		if err != nil {
			return gen.ForumVote{}, pgtype.UUID{}, 0, fmt.Errorf("%w: thread", errpkg.ErrNotFound)
		}
		thread = t
	}

	// §41: a mutual block between voter and entity author forbids the vote
	// (same class of interaction as CreateReply's BLK-002 check).
	if entityAuthor.Valid && entityAuthor != userID {
		if blocked, bErr := s.IsBlocked(ctx, userID, entityAuthor); bErr == nil && blocked {
			return gen.ForumVote{}, pgtype.UUID{}, 0, errpkg.ErrForbidden
		}
	}

	if err := s.requireFullThreadAccess(ctx, thread.ID, userID); err != nil {
		return gen.ForumVote{}, pgtype.UUID{}, 0, err
	}

	// F-003: the vote upsert and the score recalculation commit atomically.
	// The previous vote is read inside the tx so the returned delta is the
	// true score change (new=+value, switch=±2, repeat=0).
	var vote gen.ForumVote
	var delta int16
	if err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		prev, err := q.GetForumVote(ctx, gen.GetForumVoteParams{
			UserID:     userID,
			EntityType: input.EntityType,
			EntityID:   input.EntityID,
		})
		prevValue := int16(0)
		if err == nil {
			prevValue = prev.Value
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("getting previous forum vote: %w", err)
		}

		v, err := q.UpsertForumVote(ctx, gen.UpsertForumVoteParams{
			UserID:     userID,
			EntityType: input.EntityType,
			EntityID:   input.EntityID,
			Value:      input.Value,
		})
		if err != nil {
			return fmt.Errorf("upserting vote: %w", err)
		}
		vote = v

		if input.EntityType == EntityTypeThread {
			if err := q.UpdateThreadVoteScore(ctx, input.EntityID); err != nil {
				return err
			}
		} else if err := q.UpdateReplyVoteScore(ctx, input.EntityID); err != nil {
			return err
		}

		delta = input.Value - prevValue
		return nil
	}); err != nil {
		return gen.ForumVote{}, pgtype.UUID{}, 0, err
	}

	s.emitWebhook(ctx, "forum.vote.cast", map[string]any{
		"entity_type": input.EntityType, "entity_id": input.EntityID,
		"user_id": userID, "value": input.Value,
	})

	// ADR-136: votes move the entity author's points — the current direction
	// earns reaction.added / deducts reaction.negative, and flipping or
	// removing a previous vote emits the matching revert so the balance
	// converges to the current vote value (monotonic seq references).
	if delta != 0 && entityAuthor.Valid && entityAuthor != userID {
		s.emitVoteEvents(ctx, input.EntityType, input.EntityID, userID, entityAuthor, input.Value, input.Value-delta, vote.UpdatedAt.Time.UnixMicro())
	}

	return vote, thread.ContentID, delta, nil
}

// emitVoteEvents emits the direction award plus the revert for a flipped or
// removed previous vote. prevValue is the stored vote before this change
// (0 = none). Fire-and-forget; seq refs make every physical transition
// unique while replays of the same transition dedupe.
func (s *Service) emitVoteEvents(ctx context.Context, entityType string, entityID, voterID, authorID pgtype.UUID, value, prevValue int16, transitionMicro int64) {
	prefix := fmt.Sprintf("vote:%s:%s:%s:", entityType, entityID.String(), voterID.String())
	// The ref embeds the transition timestamp — unique per physical change
	// without any counting, and replay-safe since unchanged votes emit
	// nothing (ADR-136).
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
	priorRef, err := s.store.write.GetLatestActivityEventReferenceByPrefixAndKey(ctx,
		gen.GetLatestActivityEventReferenceByPrefixAndKeyParams{ActivityKey: priorKey, Prefix: prefix + "%"})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("forum: prior award lookup failed", "prefix", prefix, "error", err)
		}
		return
	}
	// The undo ref derives from the award (priorRef:undo), not this
	// transition — one compensation can ever fire per award (ADR-136).
	undoes := map[string]interface{}{"undoes_key": priorKey, "undoes": priorRef}
	if prevValue == 1 {
		s.emitActivity(ctx, authorID, wallet.ActivityKeyReactionReverted, priorRef+":undo", undoes)
	} else {
		s.emitActivity(ctx, authorID, wallet.ActivityKeyReactionNegativeReverted, priorRef+":undo", undoes)
	}
}

// VoteTargetBlocked reports whether a block exists in either direction
// between voterID and the vote target's author (spec §1.4: a delegated vote
// is denied when EITHER the operator or the persona is blocked — the voter
// side is checked inside Vote; the operator side uses this helper).
func (s *Service) VoteTargetBlocked(ctx context.Context, entityType string, entityID, voterID pgtype.UUID) (bool, error) {
	var entityAuthor pgtype.UUID
	switch entityType {
	case EntityTypeThread:
		t, err := s.store.getThreadByID(ctx, entityID)
		if err != nil {
			return false, err
		}
		entityAuthor = t.AuthorUserID
	case EntityTypeReply:
		r, err := s.store.getReplyByID(ctx, entityID)
		if err != nil {
			return false, err
		}
		entityAuthor = r.AuthorUserID
	default:
		return false, fmt.Errorf("%w: entity type must be 'thread' or 'reply'", errpkg.ErrInvalid)
	}
	if !entityAuthor.Valid || entityAuthor == voterID {
		return false, nil
	}
	return s.IsBlocked(ctx, voterID, entityAuthor)
}

// RemoveVote retracts the user's vote on a thread or reply and recalculates
// the entity's score. Returns the thread's backing content ID and the net
// score delta for the engagement counter (E-006).
// Ref: api-routes-catalog L591 (DELETE /thread/{id}/vote).
func (s *Service) RemoveVote(ctx context.Context, userID pgtype.UUID, entityType string, entityID pgtype.UUID) (pgtype.UUID, int16, error) {
	if entityType != EntityTypeThread && entityType != EntityTypeReply {
		return pgtype.UUID{}, 0, fmt.Errorf("%w: entity type must be 'thread' or 'reply'", errpkg.ErrInvalid)
	}

	// Resolve the thread's backing content id + the entity author before the
	// tx so the engagement delta is exact and the vote revert reaches the
	// right wallet (ADR-136).
	var contentID pgtype.UUID
	var entityAuthor pgtype.UUID
	if entityType == EntityTypeThread {
		if t, err := s.store.getThreadByID(ctx, entityID); err == nil {
			contentID = t.ContentID
			entityAuthor = t.AuthorUserID
		}
	} else if r, err := s.store.getReplyByID(ctx, entityID); err == nil {
		entityAuthor = r.AuthorUserID
		if t, err := s.store.getThreadByID(ctx, r.ThreadID); err == nil {
			contentID = t.ContentID
		}
	}

	// F-003: the delete and the score recalculation commit atomically.
	var delta int16
	if err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		prev, err := q.GetForumVote(ctx, gen.GetForumVoteParams{
			UserID:     userID,
			EntityType: entityType,
			EntityID:   entityID,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // nothing to remove
			}
			return fmt.Errorf("getting previous forum vote: %w", err)
		}

		if err := q.DeleteForumVote(ctx, gen.DeleteForumVoteParams{
			UserID:     userID,
			EntityType: entityType,
			EntityID:   entityID,
		}); err != nil {
			return fmt.Errorf("removing vote: %w", err)
		}

		if entityType == EntityTypeThread {
			if err := q.UpdateThreadVoteScore(ctx, entityID); err != nil {
				return err
			}
		} else if err := q.UpdateReplyVoteScore(ctx, entityID); err != nil {
			return err
		}

		delta = -prev.Value
		return nil
	}); err != nil {
		return pgtype.UUID{}, 0, err
	}

	// ADR-136: removing a vote reverts its award/penalty (value 0 = removed).
	if delta != 0 && entityAuthor.Valid && entityAuthor != userID {
		s.emitVoteEvents(ctx, entityType, entityID, userID, entityAuthor, 0, -delta, time.Now().UTC().UnixMicro())
	}

	return contentID, delta, nil
}

// GetVoteScore returns the aggregate vote score for an entity.
func (s *Service) GetVoteScore(ctx context.Context, entityType string, entityID pgtype.UUID) (int32, error) {
	return s.store.getVoteScore(ctx, entityType, entityID)
}

// GetUserVotesForThread returns the current user's vote values for a thread
// and all of its replies. This is used to hydrate per-entity user_vote state
// in the detail page (BUG-006).
func (s *Service) GetUserVotesForThread(ctx context.Context, threadID, userID pgtype.UUID) ([]gen.ListUserVotesForThreadRow, error) {
	return s.store.getUserVotesForThread(ctx, threadID, userID)
}

// ---------------------------------------------------------------------------
// Bookmarks
// ---------------------------------------------------------------------------

// AddBookmark adds a bookmark for a thread or reply.
func (s *Service) AddBookmark(ctx context.Context, userID pgtype.UUID, entityType string, entityID pgtype.UUID, folder string) (gen.Bookmark, error) {
	normalized := normalizeForumEntityType(entityType)
	if normalized != EntityTypeForumThread && normalized != EntityTypeForumReply {
		return gen.Bookmark{}, fmt.Errorf("%w: entity type must be 'thread' or 'reply'", errpkg.ErrInvalid)
	}

	folderID := pgtype.UUID{}

	if folder == "" && s.folderResolver != nil {
		f, err := s.folderResolver.Resolve(ctx, userID, normalized, "")
		if err == nil && f.ID != "" {
			folder = f.Name

			var fid pgtype.UUID
			if scanErr := fid.Scan(f.ID); scanErr == nil {
				folderID = fid
			}
		} else if err != nil {
			slog.Warn("forum: failed to resolve default bookmark folder", "error", err)
		}
	}

	if folder == "" {
		folder = "discussions"
	}

	bm, err := s.store.addBookmark(ctx, gen.AddForumBookmarkParams{
		UserID:     userID,
		EntityType: normalized,
		EntityID:   entityID,
		Folder:     folder,
		FolderID:   folderID,
	})
	if err != nil {
		return gen.Bookmark{}, fmt.Errorf("adding bookmark: %w", err)
	}

	// Increment the entity's bookmark count (only forum_threads carry the count).
	if normalized == EntityTypeForumThread {
		if err := s.store.incrementEntityBookmarkCount(ctx, entityID, 1); err != nil {
			slog.Warn("failed to increment bookmark count", "error", err)
		}
	}

	return bm, nil
}

// RemoveBookmark removes a bookmark.
func (s *Service) RemoveBookmark(ctx context.Context, userID pgtype.UUID, entityType string, entityID pgtype.UUID) error {
	normalized := normalizeForumEntityType(entityType)
	if err := s.store.removeBookmark(ctx, userID, normalized, entityID); err != nil {
		return fmt.Errorf("removing bookmark: %w", err)
	}
	// Decrement the entity's bookmark count (only forum_threads carry the count).
	if normalized == EntityTypeForumThread {
		if err := s.store.incrementEntityBookmarkCount(ctx, entityID, -1); err != nil {
			slog.Warn("failed to decrement bookmark count", "error", err)
		}
	}

	return nil
}

// RemoveBookmarkByID removes a bookmark by its primary key
// (DELETE /thread/bookmarks/{id}). Resolves the entity first so the
// denormalized bookmark_count can be decremented. Ref: api-routes-catalog L610.
func (s *Service) RemoveBookmarkByID(ctx context.Context, id, userID pgtype.UUID) error {
	bm, err := s.store.getBookmarkByID(ctx, id, userID)
	if err != nil {
		return fmt.Errorf("resolving bookmark: %w", err)
	}

	if err := s.store.deleteBookmarkByID(ctx, id, userID); err != nil {
		return fmt.Errorf("deleting bookmark: %w", err)
	}

	// Decrement the entity's bookmark count (only forum_threads carry the count).
	if bm.EntityType == EntityTypeForumThread {
		if err := s.store.incrementEntityBookmarkCount(ctx, bm.EntityID, -1); err != nil {
			slog.Warn("failed to decrement bookmark count", "error", err)
		}
	}

	return nil
}

// ListBookmarksByUser returns paginated bookmarks for a user.
func (s *Service) ListBookmarksByUser(ctx context.Context, userID pgtype.UUID, limit, offset int32) ([]gen.Bookmark, error) {
	return s.store.listBookmarksByUser(ctx, userID, limit, offset)
}

// IsBookmarked checks if an entity is bookmarked by a user.
func (s *Service) IsBookmarked(ctx context.Context, userID pgtype.UUID, entityType string, entityID pgtype.UUID) (bool, error) {
	return s.store.isBookmarked(ctx, userID, normalizeForumEntityType(entityType), entityID)
}

// GetBookmarkByEntity fetches the bookmark row for a (user, entity) pair.
// Returns the bookmark so the frontend can call DELETE /thread/bookmarks/{id}.
// Ref: japaconnect-engineering/sections/08-forum-qa-solved.md (Bookmarks).
func (s *Service) GetBookmarkByEntity(ctx context.Context, userID pgtype.UUID, entityType string, entityID pgtype.UUID) (gen.Bookmark, error) {
	return s.store.getBookmarkByEntity(ctx, userID, normalizeForumEntityType(entityType), entityID)
}

// ListThreadTags returns the tags attached to a thread.
// Ref: Section 08 (tags are first-class on discussions) — GET /thread/{id}/tags.
func (s *Service) ListThreadTags(ctx context.Context, threadID pgtype.UUID) ([]gen.ListForumThreadTagsRow, error) {
	return s.store.listThreadTags(ctx, threadID)
}

// ---------------------------------------------------------------------------
// Reply Views
// ---------------------------------------------------------------------------

// RecordReplyView records that a user viewed a reply (idempotent).
func (s *Service) RecordReplyView(ctx context.Context, replyID, userID pgtype.UUID) error {
	return s.store.insertReplyView(ctx, replyID, userID)
}

// GetReplyViewCount returns the view count for a reply.
func (s *Service) GetReplyViewCount(ctx context.Context, replyID pgtype.UUID) (int32, error) {
	return s.store.getReplyViewCount(ctx, replyID)
}

// IncrementThreadView increments the view count for a thread. When a Valkey
// client is attached, the increment is buffered in the cache and flushed to the
// database by a background worker. Without Valkey, the increment is queued to
// the in-memory channel.
func (s *Service) IncrementThreadView(ctx context.Context, id pgtype.UUID) {
	if s.valkey != nil {
		s.enqueueViewIncrement(ctx, id)
		return
	}
	select {
	case s.viewChan <- viewIncrement{threadID: id}:
	default:
	}
}

// ---------------------------------------------------------------------------
// Enriched methods — return joined author + space data for public endpoints.
// Ref: japaconnect-engineering/sections/08-forum-qa-solved.md
// ---------------------------------------------------------------------------

// GetThreadBySlugWithDetails returns a thread plus joined author + space data.
func (s *Service) GetThreadBySlugWithDetails(ctx context.Context, slug string) (gen.GetForumThreadBySlugWithDetailsRow, error) {
	return s.store.getThreadBySlugWithDetails(ctx, slug)
}

// GetTopReplyForThread returns the highest-voted non-deleted reply for a
// thread, used as the accepted-answer candidate for QAPage JSON-LD on solved
// threads (BL-012). Returns pgx.ErrNoRows when the thread has no replies.
func (s *Service) GetTopReplyForThread(ctx context.Context, threadID pgtype.UUID) (gen.GetTopReplyForThreadRow, error) {
	return s.store.read.GetTopReplyForThread(ctx,
		threadID,
	)
}

// GetReplyByIDWithAuthor returns a single reply with author details.
// Used for the accepted-answer in QAPage JSON-LD (BL-012).
// viewerID scopes viewer_can_manage — public paths pass a zero UUID.
func (s *Service) GetReplyByIDWithAuthor(ctx context.Context, replyID, viewerID pgtype.UUID) (gen.GetForumReplyByIDWithAuthorRow, error) {
	return s.store.read.GetForumReplyByIDWithAuthor(ctx,
		gen.GetForumReplyByIDWithAuthorParams{ID: replyID, ViewerID: viewerID},
	)
}

// ListThreadsByPlatformWithDetails returns paginated threads with author + space.
// BUG-011: supports ?solved and ?sort=top|latest filters and keyset cursors.
func (s *Service) ListThreadsByPlatformWithDetails(ctx context.Context, viewerID pgtype.UUID, solved *bool, sortBy string, cursorCreatedAt pgtype.Timestamptz, cursorID pgtype.UUID, cursorVoteScore *int32, limit int32) ([]gen.ListForumThreadsWithDetailsRow, error) {
	return s.store.listThreadsByPlatformWithDetails(ctx, viewerID, solved, sortBy, cursorCreatedAt, cursorID, cursorVoteScore, limit)
}

// amaRequiresApproval parses an ama_config JSONB blob and returns true if
// question_approval_required is set to true (§88). Returns false on any
// parse error — fail-open to avoid blocking replies on malformed config.
func amaRequiresApproval(amaConfig []byte) bool {
	var cfg struct {
		QuestionApprovalRequired *bool `json:"question_approval_required"`
	}

	if err := json.Unmarshal(amaConfig, &cfg); err != nil {
		return false
	}

	return cfg.QuestionApprovalRequired != nil && *cfg.QuestionApprovalRequired
}

// ListThreadsBySpaceWithDetails returns paginated threads for a space with author + space.
func (s *Service) ListThreadsBySpaceWithDetails(ctx context.Context, spaceID pgtype.UUID, solved *bool, sortBy string, cursorCreatedAt pgtype.Timestamptz, cursorID pgtype.UUID, cursorVoteScore *int32, limit int32) ([]gen.ListForumThreadsBySpaceWithDetailsRow, error) {
	return s.store.listThreadsBySpaceWithDetails(ctx, spaceID, solved, sortBy, cursorCreatedAt, cursorID, cursorVoteScore, limit)
}

// ListThreadsByAuthorWithDetails returns paginated threads for an author with author + space.
func (s *Service) ListThreadsByAuthorWithDetails(ctx context.Context, viewerID, authorUserID pgtype.UUID, solved *bool, sortBy string, cursorCreatedAt pgtype.Timestamptz, cursorID pgtype.UUID, cursorVoteScore *int32, limit int32) ([]gen.ListForumThreadsByAuthorWithDetailsRow, error) {
	return s.store.listThreadsByAuthorWithDetails(ctx, viewerID, authorUserID, solved, sortBy, cursorCreatedAt, cursorID, cursorVoteScore, limit)
}

// ListThreadsByTagWithDetails returns paginated threads for a tag with author + space.
func (s *Service) ListThreadsByTagWithDetails(ctx context.Context, viewerID, tagID pgtype.UUID, solved *bool, sortBy string, cursorCreatedAt pgtype.Timestamptz, cursorID pgtype.UUID, cursorVoteScore *int32, limit int32) ([]gen.ListForumThreadsByTagWithDetailsRow, error) {
	return s.store.listThreadsByTagWithDetails(ctx, viewerID, tagID, solved, sortBy, cursorCreatedAt, cursorID, cursorVoteScore, limit)
}

// ListRepliesByThreadWithAuthor returns all replies for a thread with author data.
// viewerID scopes viewer_can_manage (author-or-creator, delegated-authorship spec).
func (s *Service) ListRepliesByThreadWithAuthor(ctx context.Context, threadID, viewerID pgtype.UUID) ([]gen.ListForumRepliesByThreadWithAuthorRow, error) {
	return s.store.listRepliesByThreadWithAuthor(ctx, threadID, viewerID)
}

// IsBotUser reports whether the user is a bot backing account — feeds the
// delegated-actor resolver for persona author_id/actor_id overrides
// (delegated-authorship spec §1.1).
func (s *Service) IsBotUser(ctx context.Context, userID pgtype.UUID) (bool, error) {
	return s.store.read.GetUserIsBot(ctx, userID)
}

// IsActivePersonaUser reports whether the user backs an active ai_personas
// row. The delegated-actor resolver uses this lifecycle check so paused or
// retired personas cannot be driven directly by user id (§68).
func (s *Service) IsActivePersonaUser(ctx context.Context, userID pgtype.UUID) (bool, error) {
	row, err := s.store.read.GetAIPersonaByUserID(ctx, userID)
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

// IsBlocked reports whether either user has blocked the other (§41).
func (s *Service) IsBlocked(ctx context.Context, a, b pgtype.UUID) (bool, error) {
	return gen.New(s.db.Reader).IsBlocked(ctx, gen.IsBlockedParams{BlockerID: a, BlockedID: b})
}
