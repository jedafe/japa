package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// ConversationService is the unified Japa AI transcript store (ADR-130).
// ai_conversations is the user-facing thread; ai_messages its turns.
// ai_agent_sessions remains the per-turn audit record, linked via
// conversation_id/message_id.
//
// Ref: japaconnect-engineering/adr/ADR-130-unified-japa-ai.md

// ConversationStore is the subset of *gen.Queries the service needs.
// *gen.Queries satisfies it; tests stub it.
type ConversationStore interface {
	CreateAIConversation(ctx context.Context, arg gen.CreateAIConversationParams) (gen.AiConversation, error)
	GetAIConversationForUser(ctx context.Context, arg gen.GetAIConversationForUserParams) (gen.AiConversation, error)
	GetAIConversationByAnchor(ctx context.Context, arg gen.GetAIConversationByAnchorParams) (gen.AiConversation, error)
	TouchAIConversation(ctx context.Context, id pgtype.UUID) error
	ListAIConversationsForUser(ctx context.Context, arg gen.ListAIConversationsForUserParams) ([]gen.ListAIConversationsForUserRow, error)
	CountAIConversationsForUser(ctx context.Context, userID pgtype.UUID) (int64, error)
	SoftDeleteAIConversationForUser(ctx context.Context, arg gen.SoftDeleteAIConversationForUserParams) (pgtype.UUID, error)
	InsertAIMessage(ctx context.Context, arg gen.InsertAIMessageParams) (gen.AiMessage, error)
	SetAIMessageAgentSession(ctx context.Context, arg gen.SetAIMessageAgentSessionParams) error
	ListAIConversationHistory(ctx context.Context, arg gen.ListAIConversationHistoryParams) ([]gen.AiMessage, error)
	CountAIConversationMessages(ctx context.Context, conversationID pgtype.UUID) (int64, error)
	ListAIConversationMessages(ctx context.Context, arg gen.ListAIConversationMessagesParams) ([]gen.AiMessage, error)
	LinkAgentSessionToConversation(ctx context.Context, arg gen.LinkAgentSessionToConversationParams) error
	UnlinkAgentSessionsForConversation(ctx context.Context, conversationID pgtype.UUID) error
	HasRunningAgentTurnForConversation(ctx context.Context, arg gen.HasRunningAgentTurnForConversationParams) (bool, error)
	GetRunningAgentSessionForConversation(ctx context.Context, arg gen.GetRunningAgentSessionForConversationParams) (pgtype.UUID, error)
	AIConversationExistsIncludingDeleted(ctx context.Context, arg gen.AIConversationExistsIncludingDeletedParams) (bool, error)
	GetAIConversationByLegacyRef(ctx context.Context, arg gen.GetAIConversationByLegacyRefParams) (gen.AiConversation, error)
	ListAIConversationLegacyRefsForUser(ctx context.Context, userID pgtype.UUID) ([]string, error)
	GetAIPreferences(ctx context.Context, userID pgtype.UUID) (json.RawMessage, error)
	UpsertAIPreferences(ctx context.Context, arg gen.UpsertAIPreferencesParams) error
	MergeAIPreferences(ctx context.Context, arg gen.MergeAIPreferencesParams) (json.RawMessage, error)
}

// ErrConversationNotFound is returned by owner-scoped lookups/deletes when
// the conversation doesn't exist or belongs to another user.
var ErrConversationNotFound = errors.New("conversation not found")

type ConversationService struct {
	store ConversationStore
	pool  *pgxpool.Pool // nil in tests — Delete then runs non-transactionally
}

func NewConversationService(store ConversationStore, pool *pgxpool.Pool) *ConversationService {
	return &ConversationService{store: store, pool: pool}
}

// Get returns a live, owned conversation by id — ErrConversationNotFound
// when it doesn't exist, is deleted, or belongs to another user.
func (s *ConversationService) Get(ctx context.Context, userID, convID pgtype.UUID) (gen.AiConversation, error) {
	conv, err := s.store.GetAIConversationForUser(ctx, gen.GetAIConversationForUserParams{
		ID:     convID,
		UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.AiConversation{}, ErrConversationNotFound
		}

		return gen.AiConversation{}, fmt.Errorf("loading conversation: %w", err)
	}

	return conv, nil
}

// Resolve returns the existing conversation when conversationID is a live,
// owned row; otherwise it creates a fresh one. Unknown/foreign IDs never
// error — legacy clients may send Honcho-era IDs that never existed in the
// table (ADR-130). title is stored only on create. projectID (when valid)
// is stamped on the newly created row only — existing threads keep their
// membership; reassignment goes through the PUT …/project endpoint.
// Resolve returns the conversation for a send: an explicit id wins, then
// the §115 page anchor, then a fresh create (stamped with the anchor so
// later sends on the same page resume the thread). A 23505 race on the
// anchor unique index re-reads by anchor once.
func (s *ConversationService) Resolve(ctx context.Context, userID pgtype.UUID, conversationID, projectID *pgtype.UUID, title, anchor string) (gen.AiConversation, error) {
	if conversationID != nil && conversationID.Valid {
		conv, err := s.store.GetAIConversationForUser(ctx, gen.GetAIConversationForUserParams{
			ID:     *conversationID,
			UserID: userID,
		})
		if err == nil {
			return conv, nil
		}

		if !errors.Is(err, pgx.ErrNoRows) {
			return gen.AiConversation{}, fmt.Errorf("resolving conversation: %w", err)
		}
		// Unknown or foreign → fall through to create.
	}

	if anchor != "" {
		conv, err := s.store.GetAIConversationByAnchor(ctx, gen.GetAIConversationByAnchorParams{
			UserID: userID,
			Anchor: &anchor,
		})
		if err == nil {
			return conv, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return gen.AiConversation{}, fmt.Errorf("resolving conversation by anchor: %w", err)
		}
	}

	var pid pgtype.UUID
	if projectID != nil && projectID.Valid {
		pid = *projectID
	}
	var anchorArg *string
	if anchor != "" {
		anchorArg = &anchor
	}

	conv, err := s.store.CreateAIConversation(ctx, gen.CreateAIConversationParams{
		UserID:    userID,
		Title:     title,
		ProjectID: pid,
		Anchor:    anchorArg,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && anchor != "" {
			if existing, lerr := s.store.GetAIConversationByAnchor(ctx, gen.GetAIConversationByAnchorParams{
				UserID: userID,
				Anchor: &anchor,
			}); lerr == nil {
				return existing, nil
			}
		}
		return gen.AiConversation{}, fmt.Errorf("creating conversation: %w", err)
	}

	return conv, nil
}

// GetByAnchor returns the live anchored thread for the panel's
// pre-send resume (GET /ai/conversations?anchor=, §115).
func (s *ConversationService) GetByAnchor(ctx context.Context, userID pgtype.UUID, anchor string) (gen.AiConversation, error) {
	conv, err := s.store.GetAIConversationByAnchor(ctx, gen.GetAIConversationByAnchorParams{
		UserID: userID,
		Anchor: &anchor,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.AiConversation{}, ErrConversationNotFound
		}
		return gen.AiConversation{}, err
	}

	return conv, nil
}

func (s *ConversationService) AppendUserMessage(ctx context.Context, convID pgtype.UUID, content string) (gen.AiMessage, error) {
	return s.store.InsertAIMessage(ctx, gen.InsertAIMessageParams{
		ConversationID: convID,
		Role:           "user",
		Content:        content,
		// cost_usd is NOT NULL — an unset pgtype.Numeric marshals to SQL
		// NULL and the insert fails, silently dropping the user turn.
		CostUsd: floatToNumeric(0),
	})
}

func (s *ConversationService) AppendAssistantMessage(ctx context.Context, convID pgtype.UUID, content, model, voiceID string, tokens int, cost float64, sessionID *pgtype.UUID) (gen.AiMessage, error) {
	var modelArg, voiceArg *string
	if model != "" {
		modelArg = &model
	}

	if voiceID != "" {
		voiceArg = &voiceID
	}

	var sess pgtype.UUID
	if sessionID != nil {
		sess = *sessionID
	}

	return s.store.InsertAIMessage(ctx, gen.InsertAIMessageParams{
		ConversationID: convID,
		Role:           "assistant",
		Content:        content,
		Model:          modelArg,
		VoiceID:        voiceArg,
		TokensUsed:     int32(tokens), // #nosec G115 -- provider usage counts are well below int32 range
		CostUsd:        floatToNumeric(cost),
		AgentSessionID: sess,
	})
}

// History returns the newest `limit` messages oldest-first, mapped to
// provider-agnostic ChatMessage for prompt building.
func (s *ConversationService) History(ctx context.Context, convID pgtype.UUID, limit int32) ([]ChatMessage, error) {
	rows, err := s.store.ListAIConversationHistory(ctx, gen.ListAIConversationHistoryParams{
		ConversationID: convID,
		RowLimit:       limit,
	})
	if err != nil {
		return nil, fmt.Errorf("loading conversation history: %w", err)
	}

	out := make([]ChatMessage, 0, len(rows))
	for _, m := range rows {
		out = append(out, ChatMessage{Role: m.Role, Content: m.Content})
	}

	return out, nil
}

// MessageCount is the thread's real persisted message count — used for
// turn_count bookkeeping where the windowed history length would
// under-count long conversations.
func (s *ConversationService) MessageCount(ctx context.Context, convID pgtype.UUID) (int64, error) {
	return s.store.CountAIConversationMessages(ctx, convID)
}

func (s *ConversationService) List(ctx context.Context, userID pgtype.UUID, limit, offset int32) ([]gen.ListAIConversationsForUserRow, int64, error) {
	rows, err := s.store.ListAIConversationsForUser(ctx, gen.ListAIConversationsForUserParams{
		UserID:     userID,
		PageLimit:  limit,
		PageOffset: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("listing conversations: %w", err)
	}

	total, err := s.store.CountAIConversationsForUser(ctx, userID)
	if err != nil {
		return nil, 0, fmt.Errorf("counting conversations: %w", err)
	}

	return rows, total, nil
}

// Detail returns the conversation + its messages, owner-scoped.
func (s *ConversationService) Detail(ctx context.Context, userID, convID pgtype.UUID, limit, offset int32) (gen.AiConversation, []gen.AiMessage, error) {
	conv, err := s.store.GetAIConversationForUser(ctx, gen.GetAIConversationForUserParams{
		ID:     convID,
		UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.AiConversation{}, nil, ErrConversationNotFound
		}

		return gen.AiConversation{}, nil, fmt.Errorf("loading conversation: %w", err)
	}

	msgs, err := s.store.ListAIConversationMessages(ctx, gen.ListAIConversationMessagesParams{
		ConversationID: convID,
		PageLimit:      limit,
		PageOffset:     offset,
	})
	if err != nil {
		return gen.AiConversation{}, nil, fmt.Errorf("listing messages: %w", err)
	}

	return conv, msgs, nil
}

// Delete soft-deletes the thread (Rule 11) and unlinks its agent session
// rows so the audit trail survives without exposing the deleted thread.
// When a pool is available both writes run in one transaction; tests with a
// stub store run them sequentially.
func (s *ConversationService) Delete(ctx context.Context, userID, convID pgtype.UUID) error {
	do := func(st ConversationStore) error {
		deleted, err := st.SoftDeleteAIConversationForUser(ctx, gen.SoftDeleteAIConversationForUserParams{
			ID:     convID,
			UserID: userID,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrConversationNotFound
			}

			return fmt.Errorf("deleting conversation: %w", err)
		}

		_ = deleted

		return st.UnlinkAgentSessionsForConversation(ctx, convID)
	}

	if s.pool != nil {
		return db.WithTx(ctx, s.pool, func(q *gen.Queries) error { return do(q) })
	}

	return do(s.store)
}

// Touch bumps the thread's updated_at so the list ordering reflects the
// latest turn.
func (s *ConversationService) Touch(ctx context.Context, convID pgtype.UUID) error {
	return s.store.TouchAIConversation(ctx, convID)
}

// HasRunningTurn reports whether the conversation already has a running
// agent session newer than `cutoff` (caller passes now − the agent loop
// timeout, so a stale "running" row from a crashed turn doesn't lock the
// thread). Concurrent sends against one thread interleave their
// transcript — callers reject with 409 conversation_busy.
func (s *ConversationService) HasRunningTurn(ctx context.Context, convID, userID pgtype.UUID, cutoff time.Time) (bool, error) {
	return s.store.HasRunningAgentTurnForConversation(ctx, gen.HasRunningAgentTurnForConversationParams{
		ConversationID: convID,
		UserID:         userID,
		RunningSince:   pgtype.Timestamptz{Time: cutoff, Valid: true},
	})
}

// RunningSessionID returns the conversation's in-flight agent session id
// (invalid UUID when none) — same staleness semantics as HasRunningTurn.
// Clients use it to poll a detached turn to completion.
func (s *ConversationService) RunningSessionID(ctx context.Context, convID, userID pgtype.UUID, cutoff time.Time) (pgtype.UUID, error) {
	id, err := s.store.GetRunningAgentSessionForConversation(ctx, gen.GetRunningAgentSessionForConversationParams{
		ConversationID: convID,
		UserID:         userID,
		RunningSince:   pgtype.Timestamptz{Time: cutoff, Valid: true},
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, nil
	}

	return id, err
}

// ExistsIncludingDeleted reports whether the conversation row exists for
// this user regardless of soft-delete state — used to stop deleted unified
// threads from resurfacing via the legacy Honcho fallback.
func (s *ConversationService) ExistsIncludingDeleted(ctx context.Context, convID, userID pgtype.UUID) (bool, error) {
	return s.store.AIConversationExistsIncludingDeleted(ctx, gen.AIConversationExistsIncludingDeletedParams{
		ID:     convID,
		UserID: userID,
	})
}

// MigratedLegacyRefs returns the set of non-empty legacy_ref values already
// migrated for the user — including soft-deleted rows so deleted threads
// never resurface via the legacy union.
func (s *ConversationService) MigratedLegacyRefs(ctx context.Context, userID pgtype.UUID) (map[string]bool, error) {
	refs, err := s.store.ListAIConversationLegacyRefsForUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("listing legacy refs: %w", err)
	}

	out := make(map[string]bool, len(refs))
	for _, r := range refs {
		out[r] = true
	}

	return out, nil
}

// LookupByLegacyRef resolves 'honcho:{id}' to its migrated thread. Returns
// ErrConversationNotFound when no row carries the ref; the caller inspects
// DeletedAt to decide between serving the thread and 404.
func (s *ConversationService) LookupByLegacyRef(ctx context.Context, userID pgtype.UUID, legacyRef string) (gen.AiConversation, error) {
	conv, err := s.store.GetAIConversationByLegacyRef(ctx, gen.GetAIConversationByLegacyRefParams{
		UserID:    userID,
		LegacyRef: legacyRef,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.AiConversation{}, ErrConversationNotFound
		}

		return gen.AiConversation{}, fmt.Errorf("looking up legacy ref: %w", err)
	}

	return conv, nil
}

// LinkSession points an agent audit session at its conversation and the
// assistant message it produced.
func (s *ConversationService) LinkSession(ctx context.Context, sessionID, convID, messageID pgtype.UUID) error {
	return s.store.LinkAgentSessionToConversation(ctx, gen.LinkAgentSessionToConversationParams{
		ID:             sessionID,
		ConversationID: convID,
		MessageID:      messageID,
	})
}

// Prefs reads user_preferences.ai_prefs; absent row or malformed JSON
// degrade to defaults.
func (s *ConversationService) Prefs(ctx context.Context, userID pgtype.UUID) (AIPrefs, error) {
	raw, err := s.store.GetAIPreferences(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AIPrefs{}, nil
		}

		return AIPrefs{}, fmt.Errorf("loading ai prefs: %w", err)
	}

	return ParseAIPrefs(raw), nil
}

func (s *ConversationService) SavePrefs(ctx context.Context, userID pgtype.UUID, prefs AIPrefs) error {
	raw, err := json.Marshal(prefs)
	if err != nil {
		return fmt.Errorf("encoding ai prefs: %w", err)
	}

	return s.store.UpsertAIPreferences(ctx, gen.UpsertAIPreferencesParams{
		UserID:  userID,
		AiPrefs: raw,
	})
}

// MergePrefs atomically applies a sparse top-level JSONB patch. Independent
// writers (settings mode/tools and composer templates) can therefore update
// disjoint fields concurrently without a read-merge-write lost update.
func (s *ConversationService) MergePrefs(ctx context.Context, userID pgtype.UUID, patch map[string]any) (AIPrefs, error) {
	raw, err := json.Marshal(patch)
	if err != nil {
		return AIPrefs{}, fmt.Errorf("encoding ai prefs patch: %w", err)
	}

	merged, err := s.store.MergeAIPreferences(ctx, gen.MergeAIPreferencesParams{
		UserID:  userID,
		AiPrefs: raw,
	})
	if err != nil {
		return AIPrefs{}, fmt.Errorf("merging ai prefs: %w", err)
	}

	return ParseAIPrefs(merged), nil
}
