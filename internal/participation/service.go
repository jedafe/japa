// Package participation implements the Participation Orchestration Engine
// (Section 76, ADR-077).
// // The orchestration engine selects eligible content, generates action content
// via the AI gateway (RAG-grounded, §69), and dispatches actions as the
// persona's is_bot backing account — or routes them to the §22 review queue
// in queued mode. No new action endpoints are created; the engine reuses
// existing action endpoints.
// // High-stakes gate: parent content in guide categories visa, banking, grants,
// health_insurance, or tagged immigration-advice/financial-advice always
// routes to content_reviews regardless of autonomy_mode. Hardcoded in task,
// not a setting.
// // Ref: japaconnect-engineering/sections/76-participation-orchestration.md
// //	japaconnect-engineering/adr/ADR-077-participation-orchestration.md
package participation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/valkey-io/valkey-go/valkeycompat"

	"github.com/jedafe/japa/internal/cdn"
	"github.com/jedafe/japa/internal/config"
	contentpkg "github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/formlogic"
	"github.com/jedafe/japa/internal/personas"
	"github.com/jedafe/japa/internal/valkey"
)

// TaskEnqueuer is the subset of worker.Enqueuer that participation needs.
type TaskEnqueuer interface {
	Enqueue(taskType string, payload []byte, opts ...interface{}) error
}

// ContextRetriever returns scoped RAG context for persona generation.
type ContextRetriever interface {
	RetrievePersonaContext(ctx context.Context, query string, geoSpaceID, viewerID pgtype.UUID) (string, error)
}

// EventTracker is the subset of the analytics service that participation needs
// to record persona-originated platform events with is_synthetic = true
// (ADR-068 §4 / P10 — metrics integrity).
type EventTracker interface {
	TrackSyntheticEvent(ctx context.Context, userID pgtype.UUID, eventType, entityType string, entityID pgtype.UUID, meta map[string]any) error
}

// PersonaTextInput is the generation context for one orchestrated,
// content-bearing action. TargetBody is pre-truncated by the participation
// service so adapters do not need to know prompt-size policy.
type PersonaTextInput struct {
	ActionType        string
	PersonaName       string
	VoicePrompt       string
	TargetTitle       string
	TargetBody        string
	TargetContentType string
}

// PersonaTextGenerator is the dependency-inverted seam for generating the
// natural-language body of comments, forum answers, and forum questions.
// The server wires it to the shared content_generation AI gateway.
type PersonaTextGenerator interface {
	GeneratePersonaText(ctx context.Context, input PersonaTextInput) (string, error)
}

// ActionDispatcher is the dependency-inverted interface for dispatching
// approved persona actions to the existing action endpoints (ADR-077 §5).
// The participation package does NOT import the comments, follows, content,
// forum, or customfields packages — instead the server wiring injects a
// concrete adapter that calls those services directly. This keeps the
// participation dependency graph narrow (BUG-010).
// // Each method is called as the persona's backing user (is_bot=true) and
// receives the platform ID, the persona's backing user_id, and the action
// payload. The methods return the created entity ID (when applicable) and
// an error. Implementations must platform-scope every write.
type ActionDispatcher interface {
	// CreateComment posts a comment on targetContentID as the persona.
	CreateComment(ctx context.Context, personaUserID, targetContentID pgtype.UUID, body []byte) (pgtype.UUID, error)
	// CreateForumThread creates a new forum thread (forum_question action).
	// contentID is the published contents row that backs the thread's root
	// post; the forum thread links to it via forum_threads.content_id
	// (BUG-004 — previously the thread was created with content_id=NULL,
	// leaving an orphan published content row).
	CreateForumThread(ctx context.Context, personaUserID, contentID, spaceID pgtype.UUID, title, slug string, body []byte) (pgtype.UUID, error)
	// CreateForumReply posts a reply to a forum thread (forum_answer action).
	CreateForumReply(ctx context.Context, personaUserID, threadID pgtype.UUID, body []byte) (pgtype.UUID, error)
	// ToggleFollow follows the target entity as the persona.
	ToggleFollow(ctx context.Context, personaUserID pgtype.UUID, entityType string, entityID pgtype.UUID) error
	// AddReaction adds a reaction to the target entity as the persona.
	AddReaction(ctx context.Context, personaUserID pgtype.UUID, entityType string, entityID pgtype.UUID, reactionKey string) error
	// CreateBookmark bookmarks the target entity as the persona.
	CreateBookmark(ctx context.Context, personaUserID pgtype.UUID, entityType string, entityID pgtype.UUID) error
	// SubmitForm submits a form as the persona.
	SubmitForm(ctx context.Context, personaUserID, formID pgtype.UUID, fieldValues map[string]any) (pgtype.UUID, error)
}

// FeatureChecker resolves feature flag state from the feature_flags table —
// the single source of truth for feature reachability.
type FeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// Service holds the business logic for the Participation Orchestration Engine.
type Service struct {
	db               *db.DB
	settings         *config.Settings
	checker          FeatureChecker
	vk               valkeycompat.Cmdable
	enqueuer         TaskEnqueuer
	tracker          EventTracker
	dispatcher       ActionDispatcher
	generator        PersonaTextGenerator
	contextRetriever ContextRetriever
}

// NewService creates a Service backed by the given database, settings, and
// Valkey client.
func NewService(database *db.DB, settings *config.Settings, vk valkeycompat.Cmdable) *Service {
	return &Service{db: database, settings: settings, vk: vk}
}

// SetEnqueuer injects the task enqueuer (called at server wiring time).
func (s *Service) SetEnqueuer(e TaskEnqueuer) { s.enqueuer = e }

// SetEventTracker injects the analytics event tracker (called at server wiring
// time). When set, every dispatched persona action is recorded as a
// platform_event with is_synthetic = true so the activity log works and
// real-metric materialized views exclude persona activity (ADR-068 §4).
func (s *Service) SetEventTracker(t EventTracker) { s.tracker = t }

// SetDispatcher injects the action dispatcher used to route approved persona
// actions to the existing action endpoints (ADR-077 §5, BUG-010). When unset,
// only content-type actions (forum_question, blog_post) are dispatched via
// the publish-content path; non-content actions (follow, react, bookmark,
// comment, forum_answer, form_submit) are skipped with a warning.
func (s *Service) SetDispatcher(d ActionDispatcher) { s.dispatcher = d }

// SetTextGenerator injects the content_generation gateway adapter used to
// write persona comment/forum text before an action is queued or dispatched.
func (s *Service) SetTextGenerator(g PersonaTextGenerator) { s.generator = g }

// SetContextRetriever injects scoped RAG retrieval for generation grounding.
func (s *Service) SetContextRetriever(r ContextRetriever) { s.contextRetriever = r }

// highStakesCategories are the guide categories that always require human
// review, regardless of autonomy_mode. Hardcoded per §76 — not configurable.
var highStakesCategories = map[string]bool{
	"visa":             true,
	"banking":          true,
	"grants":           true,
	"health_insurance": true,
}

// highStakesTags are tags that trigger the high-stakes gate.
var highStakesTags = map[string]bool{
	"immigration-advice": true,
	"financial-advice":   true,
}

// IsHighStakesContent returns true if the parent content's guide category or
// tags require mandatory human review. This is the unconditional gate from
// §76 — it cannot be overridden by autonomy_mode or any setting.
// // Exported so the personas package and studio package can reuse the same gate.
func IsHighStakesContent(guideCategory string, tags []string) bool {
	if highStakesCategories[strings.ToLower(guideCategory)] {
		return true
	}

	for _, tag := range tags {
		if highStakesTags[strings.ToLower(tag)] {
			return true
		}
	}

	return false
}

// ActivityPolicy is the per-persona policy that governs autonomous actions.
// Stored as jsonb in ai_personas.activity_policy.
// // EligibleSpaces and AvoidRecentAuthors use []string (space slugs / user
// slugs) to match the personas package's ActivityPolicy type (BUG-006).
// The §68 spec defines eligible_spaces as a string array; using pgtype.UUID
// here caused a JSON unmarshal mismatch when the participation engine read
// a policy written by the personas service.
type ActivityPolicy struct {
	ActionsPerDay        int            `json:"actions_per_day"`
	ActionBudget         map[string]int `json:"action_budget"`
	EligibleContentTypes []string       `json:"eligible_content_types"`
	EligibleSpaces       []string       `json:"eligible_spaces"`
	EligibleFormSlugs    []string       `json:"eligible_form_slugs"`
	AllowTriggeredForms  bool           `json:"allow_triggered_forms"`
	MinContentAgeHours   int            `json:"min_content_age_hours"`
	AvoidOwnContent      bool           `json:"avoid_own_content"`
	AvoidRecentAuthors   []string       `json:"avoid_recent_authors"`
	ActiveHoursUTC       [2]int         `json:"active_hours_utc"`
}

// DefaultActivityPolicy returns a sensible default policy.
func DefaultActivityPolicy() ActivityPolicy {
	return ActivityPolicy{
		ActionsPerDay:        10,
		ActionBudget:         map[string]int{"comment": 4, "forum_answer": 2, "forum_question": 1, "follow": 5, "react": 20, "bookmark": 10, "form_submit": 2},
		EligibleContentTypes: []string{"blog_post", "guide", "discussion", "forum_thread"},
		EligibleFormSlugs:    []string{"feedback", "community-checkin"},
		MinContentAgeHours:   1,
		AvoidOwnContent:      true,
		ActiveHoursUTC:       [2]int{8, 22},
	}
}

// resolveActivityPolicy merges a stored policy document over the spec defaults
// key-by-key. Legacy rows often contain '{}' or partial policies; unmarshalling
// those directly into ActivityPolicy would erase defaults for omitted keys.
// When a key is present, even a zero/false/empty value is authoritative.
func resolveActivityPolicy(raw json.RawMessage) ActivityPolicy {
	policy := DefaultActivityPolicy()
	if len(raw) == 0 {
		return policy
	}

	var stored ActivityPolicy
	var present map[string]json.RawMessage
	if err := json.Unmarshal(raw, &stored); err != nil {
		slog.Warn("participation: bad activity_policy, using default", "error", err)
		return policy
	}
	if err := json.Unmarshal(raw, &present); err != nil {
		slog.Warn("participation: bad activity_policy shape, using default", "error", err)
		return policy
	}

	if _, ok := present["actions_per_day"]; ok {
		policy.ActionsPerDay = stored.ActionsPerDay
	}
	if _, ok := present["action_budget"]; ok {
		// Budgets are merged one level deep so rows written before a new action
		// verb existed inherit its documented default. Operators can still
		// disable a verb explicitly with zero.
		merged := make(map[string]int, len(policy.ActionBudget)+len(stored.ActionBudget))
		for action, budget := range policy.ActionBudget {
			merged[action] = budget
		}
		for action, budget := range stored.ActionBudget {
			merged[action] = budget
		}
		policy.ActionBudget = merged
	}
	if _, ok := present["eligible_content_types"]; ok {
		policy.EligibleContentTypes = stored.EligibleContentTypes
	}
	if _, ok := present["eligible_spaces"]; ok {
		policy.EligibleSpaces = stored.EligibleSpaces
	}
	if _, ok := present["eligible_form_slugs"]; ok {
		policy.EligibleFormSlugs = stored.EligibleFormSlugs
	}
	if _, ok := present["allow_triggered_forms"]; ok {
		policy.AllowTriggeredForms = stored.AllowTriggeredForms
	}
	if _, ok := present["min_content_age_hours"]; ok {
		policy.MinContentAgeHours = stored.MinContentAgeHours
	}
	if _, ok := present["avoid_own_content"]; ok {
		policy.AvoidOwnContent = stored.AvoidOwnContent
	}
	if _, ok := present["avoid_recent_authors"]; ok {
		policy.AvoidRecentAuthors = stored.AvoidRecentAuthors
	}
	if _, ok := present["active_hours_utc"]; ok {
		policy.ActiveHoursUTC = stored.ActiveHoursUTC
	}

	return policy
}

// RunActivity is the orchestration loop entry point, called by the
// persona:run_activity task (every 60 min). It loads the persona's
// activity_policy, checks Valkey daily counters, checks active hours,
// queries eligible content, and dispatches actions.
func (s *Service) RunActivity(ctx context.Context, personaID pgtype.UUID) error {
	if !s.isEnabled(ctx) {
		slog.Info("participation: run_activity: feature disabled, skipping")
		return nil
	}

	// Acquire run-lock to prevent concurrent runs (5 min TTL).
	if !s.acquireRunLock(ctx, personaID) {
		slog.Info("participation: run_activity: run-lock held, skipping", "persona_id", personaID)
		return nil
	}
	defer s.releaseRunLock(ctx, personaID)

	// Load persona.
	persona, err := s.loadPersona(ctx, personaID)
	if err != nil {
		return fmt.Errorf("participation: load persona: %w", err)
	}

	if persona.Status != "active" {
		slog.Info("participation: run_activity: persona not active, skipping", "persona_id", personaID, "status", persona.Status)
		return nil
	}

	// Parse activity policy. Stored rows are partial JSON documents in legacy
	// data (notably the DB default '{}'), so merge key-by-key over the spec
	// defaults rather than letting omitted keys zero the whole policy. Explicit
	// zero values in stored keys remain authoritative.
	policy := resolveActivityPolicy(persona.ActivityPolicy)

	// Check active hours.
	if !s.isWithinActiveHours(policy.ActiveHoursUTC) {
		slog.Info("participation: run_activity: outside active hours, skipping", "persona_id", personaID)
		return nil
	}

	// Check daily counters.
	today := time.Now().UTC().Format("2006-01-02")
	totalToday := s.getDailyCounter(ctx, personaID, today, "total")

	globalCap := s.getGlobalDailyCap(ctx)
	globalToday := s.getGlobalDailyCounter(ctx, today)

	if totalToday >= policy.ActionsPerDay {
		slog.Info("participation: run_activity: per-persona daily cap reached", "persona_id", personaID, "count", totalToday)
		return nil
	}

	if globalToday >= globalCap {
		slog.Info("participation: run_activity: global daily cap reached", "count", globalToday)
		return nil
	}

	// Query eligible content.
	candidates, err := s.findEligibleContent(ctx, persona, policy)
	if err != nil {
		return fmt.Errorf("participation: find eligible content: %w", err)
	}

	slog.Info("participation: run_activity: found candidates", "persona_id", personaID, "count", len(candidates))

	// Dispatch actions up to the remaining budget.
	remaining := policy.ActionsPerDay - totalToday
	dispatched := 0

	// form_submit targets forms, not content, so it is handled before the
	// content-candidate loop. This also lets forms receive activity when no
	// eligible content rows exist. Form submissions can enter operational
	// workflows, so §76 routes them through review even for autonomous personas.
	if max, ok := policy.ActionBudget["form_submit"]; ok && s.getDailyCounter(ctx, personaID, today, "form_submit") < max && dispatched < remaining {
		formCarrier := eligibleContent{ContentType: "form"}
		err := s.routeToReviewQueue(ctx, persona, formCarrier, "form_submit", policy)
		if err != nil && !errors.Is(err, errNoEligibleFormTarget) && !errors.Is(err, errDuplicatePendingAction) {
			slog.Warn("participation: form_submit routing failed", "persona_id", personaID, "error", err)
		}
		if err == nil {
			s.incrementDailyCounter(ctx, personaID, today, "form_submit")
			s.incrementDailyCounter(ctx, personaID, today, "total")
			s.incrementGlobalCounter(ctx, today)
			dispatched++
		}
	}

	for _, c := range candidates {
		if dispatched >= remaining {
			break
		}

		actionType := s.selectAction(ctx, personaID, today, policy.ActionBudget)
		if actionType == "" {
			break
		}
		if !actionCompatibleWithCandidate(actionType, c) {
			continue
		}

		highStakes := IsHighStakesContent(c.GuideCategory, c.Tags)
		if highStakes || persona.AutonomyMode == "queued" {
			// Route to content_reviews queue.
			if err := s.routeToReviewQueue(ctx, persona, c, actionType, policy); err != nil {
				if !errors.Is(err, errDuplicateCompletedAction) {
					slog.Warn("participation: route to review failed", "content_id", c.ID, "error", err)
				}
				continue
			}
		} else {
			// Autonomous dispatch — enqueue persona:dispatch_action task.
			if err := s.enqueueDispatchAction(ctx, persona, c, actionType, policy); err != nil {
				if !errors.Is(err, errDuplicateCompletedAction) {
					slog.Warn("participation: enqueue dispatch failed", "content_id", c.ID, "error", err)
				}
				continue
			}
		}

		s.incrementDailyCounter(ctx, personaID, today, actionType)
		s.incrementDailyCounter(ctx, personaID, today, "total")
		s.incrementGlobalCounter(ctx, today)

		dispatched++
	}

	slog.Info("participation: run_activity: complete", "persona_id", personaID, "dispatched", dispatched)

	return nil
}

// DispatchAction executes a single approved queued persona action. Called by
// the persona:dispatch_action task. It reads the action payload from
// content_reviews.persona_payload and routes the action to the correct existing
// endpoint via the ActionDispatcher (ADR-077 §5, BUG-010).
// // Content-type actions (forum_question, blog_post, discussion) are published
// directly via the contents table. Non-content actions (comment, forum_answer,
// follow, react, bookmark, form_submit) are dispatched through the existing
// action services via the injected ActionDispatcher.
func (s *Service) DispatchAction(ctx context.Context, actionID pgtype.UUID) error {
	if !s.isEnabled(ctx) {
		return nil
	}

	// Load the queued action from content_reviews + the content's author
	// (the persona's backing user_id) + the action payload from
	// persona_payload (migration 000482, BUG-003). COALESCE falls back to
	// feedback for legacy rows queued before the persona_payload column
	// existed (the 000482 backfill copies them, but this guard covers any
	// row that escaped the backfill).
	var (
		contentID  pgtype.UUID
		reviewerID pgtype.UUID
		status     string
		authorID   pgtype.UUID
		payload    []byte
	)

	err := s.db.Reader.QueryRow(ctx, `SELECT cr.content_id, cr.reviewer_user_id, cr.status,
		        c.author_id, COALESCE(cr.persona_payload::text, cr.feedback)::bytea
		 FROM content_reviews cr
		 JOIN contents c ON c.id = cr.content_id
		 WHERE cr.id = $1 AND cr.source = 'persona_action'`, actionID).Scan(&contentID, &reviewerID, &status, &authorID, &payload)
	if err != nil {
		return fmt.Errorf("participation: load action: %w", err)
	}

	if status != "approved" {
		slog.Info("participation: dispatch_action: action not approved, skipping", "action_id", actionID, "status", status)
		return nil
	}

	// Parse the action payload to determine the routing.
	var p actionPayload
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &p); err != nil {
			return fmt.Errorf("participation: parse action payload: %w", err)
		}
	}

	if p.ActionType == "" {
		// Legacy row queued before BUG-010 fix — default to content publish.
		p.ActionType = "blog_post"
	}

	// Route the action. Content-type actions publish the draft content row
	// directly; non-content actions call the existing action endpoints via
	// the dispatcher (ADR-077 §5, BUG-010).
	var dispatchedEntityID pgtype.UUID
	dispatchedEntityType := "content"

	// ADR-134: the direct UPDATE below bypasses content.Service, so the
	// edge purge fires here — clears any cached 404/draft response at the
	// content URL the moment the orchestration publishes it.
	publishContent := func(id pgtype.UUID) error {
		var slug, cType string
		err := s.db.Writer.QueryRow(ctx, `UPDATE contents SET status = 'published', published_at = now()
			 WHERE id = $1 RETURNING slug, content_type`, id).Scan(&slug, &cType)
		if err != nil {
			return err
		}

		cdn.PurgeContentDetail(ctx, id.String(), cType, slug)

		return nil
	}

	switch p.ActionType {
	case "blog_post", "discussion", "guide", "forum_thread":
		// Content-type action: publish the draft content row.
		if err := publishContent(contentID); err != nil {
			return fmt.Errorf("participation: publish content: %w", err)
		}

		dispatchedEntityID = contentID
	case "forum_question":
		// forum_question creates a new forum thread in the target space.
		// The draft content row is the thread's root content; publish it
		// first, then create the forum thread linked to that content via
		// forum_threads.content_id (BUG-004 — previously the thread was
		// created with content_id=NULL, leaving an orphan content row).
		if err := publishContent(contentID); err != nil {
			return fmt.Errorf("participation: publish forum thread content: %w", err)
		}

		dispatchedEntityID = contentID

		if s.dispatcher == nil {
			return fmt.Errorf("participation: dispatch forum_question: no dispatcher configured")
		}

		var spaceID pgtype.UUID
		_ = spaceID.Scan(p.TargetSpaceID)
		title := "Community question"
		slug := fmt.Sprintf("persona-%d", time.Now().UnixNano())
		if err := s.db.Reader.QueryRow(ctx, `SELECT title, slug FROM contents WHERE id = $1`, contentID).Scan(&title, &slug); err != nil {
			return fmt.Errorf("participation: load forum question backing content: %w", err)
		}

		threadID, derr := s.dispatcher.CreateForumThread(ctx, authorID, contentID, spaceID, title, slug, p.Body)
		if derr != nil {
			return fmt.Errorf("participation: dispatch forum_question: %w", derr)
		}
		dispatchedEntityID = threadID
		dispatchedEntityType = "forum_thread"
	default:
		// Non-content action: route through the dispatcher (BUG-010).
		if s.dispatcher == nil {
			slog.Warn("participation: dispatch_action: no dispatcher configured, skipping non-content action", "action_id", actionID, "action_type", p.ActionType)
			return nil
		}

		entityType, entityID, dispErr := s.dispatchNonContentAction(ctx, p, authorID)
		if dispErr != nil {
			slog.Error("participation: dispatch_action: non-content action failed", "action_id", actionID, "action_type", p.ActionType, "error", dispErr)
			return dispErr
		}

		dispatchedEntityID = entityID
		dispatchedEntityType = entityType
	}

	if !carrierIsPublishedContent(p.ActionType) {
		if _, err := s.db.Writer.Exec(ctx, `UPDATE contents SET deleted_at = now() WHERE id = $1 AND deleted_at IS NULL`, contentID); err != nil {
			slog.Warn("participation: carrier cleanup failed", "content_id", contentID, "error", err)
		}
	}

	// Record a synthetic platform_event so the persona activity log works
	// and real-metric materialized views exclude this action (ADR-068 §4, P10).
	s.trackPersonaEvent(ctx, authorID, "persona.action_dispatched", dispatchedEntityType, dispatchedEntityID, map[string]any{
		"action_id":   actionID.String(),
		"reviewer_id": reviewerID.String(),
		"action_type": p.ActionType,
	})

	slog.Info("participation: dispatch_action: complete", "action_id", actionID, "action_type", p.ActionType, "content_id", contentID)

	return nil
}

// dispatchNonContentAction routes a non-content persona action to the correct
// existing action endpoint via the ActionDispatcher (ADR-077 §5, BUG-010).
func (s *Service) dispatchNonContentAction(ctx context.Context, payload actionPayload, personaUserID pgtype.UUID) (string, pgtype.UUID, error) {
	var (
		targetContentID pgtype.UUID
		targetEntityID  pgtype.UUID
		targetThreadID  pgtype.UUID
		targetFormID    pgtype.UUID
	)

	_ = targetContentID.Scan(payload.TargetContentID)
	_ = targetEntityID.Scan(payload.TargetEntityID)
	_ = targetThreadID.Scan(payload.TargetThreadID)
	_ = targetFormID.Scan(payload.TargetFormID)

	switch payload.ActionType {
	case "comment":
		id, err := s.dispatcher.CreateComment(ctx, personaUserID, targetContentID, payload.Body)
		return "comment", id, err
	case "forum_answer":
		// Look up the forum thread by the target content's content_id.
		var threadID pgtype.UUID

		err := s.db.Reader.QueryRow(ctx, `SELECT id FROM forum_threads WHERE content_id = $1`, targetContentID).Scan(&threadID)
		if err != nil {
			return "", pgtype.UUID{}, fmt.Errorf("participation: find forum thread for answer: %w", err)
		}

		replyID, err := s.dispatcher.CreateForumReply(ctx, personaUserID, threadID, payload.Body)

		return "forum_reply", replyID, err
	case "follow":
		err := s.dispatcher.ToggleFollow(ctx, personaUserID, payload.TargetEntityType, targetEntityID)
		return payload.TargetEntityType, targetEntityID, err
	case "react":
		err := s.dispatcher.AddReaction(ctx, personaUserID, payload.TargetEntityType, targetEntityID, payload.ReactionKey)
		return payload.TargetEntityType, targetEntityID, err
	case "bookmark":
		err := s.dispatcher.CreateBookmark(ctx, personaUserID, payload.TargetEntityType, targetEntityID)
		return payload.TargetEntityType, targetEntityID, err
	case "form_submit":
		var fieldValues map[string]any
		if len(payload.Body) > 0 {
			_ = json.Unmarshal(payload.Body, &fieldValues)
		}

		if err := s.validateFormDispatchTarget(ctx, targetFormID, fieldValues); err != nil {
			return "form_submission", pgtype.UUID{}, err
		}

		submissionID, err := s.dispatcher.SubmitForm(ctx, personaUserID, targetFormID, fieldValues)

		return "form_submission", submissionID, err
	default:
		return "", pgtype.UUID{}, fmt.Errorf("participation: unknown action type %q", payload.ActionType)
	}
}

// SweepActivePersonas queries all active personas across all platforms and
// enqueues a persona:run_activity task for each. Called by the periodic
// scheduler. The sweep interval is controlled by the
// participation.run_interval_minutes system_settings key (default 60 min)
// via a Valkey timestamp guard — this makes the interval hot-reloadable
// without restarting the scheduler.
// Ref: japaconnect-engineering/sections/76-participation-orchestration.md.
func (s *Service) SweepActivePersonas(ctx context.Context) error {
	if !s.isEnabled(ctx) {
		slog.Info("participation: sweep: feature disabled, skipping")
		return nil
	}

	// Hot-reloadable interval guard via Valkey. The scheduler fires at a
	// fixed 60-min cron, but this check skips the sweep if the configured
	// interval hasn't elapsed since the last sweep.
	intervalMinutes := 60
	if s.settings != nil {
		intervalMinutes = s.settings.GetIntOr(ctx, "participation.run_interval_minutes", 60)
	}

	if intervalMinutes <= 0 {
		intervalMinutes = 60
	}

	if s.vk != nil {
		lastSweepKey := "jc:persona:sweep:last_run"

		lastVal, err := s.vk.Get(ctx, lastSweepKey).Result()
		if err == nil {
			if lastTime, err := time.Parse(time.RFC3339, lastVal); err == nil {
				if time.Since(lastTime) < time.Duration(intervalMinutes)*time.Minute {
					slog.Debug("participation: sweep: interval not elapsed, skipping", "elapsed", time.Since(lastTime), "interval_min", intervalMinutes)
					return nil
				}
			}
		}
		// Record this sweep time with TTL = interval + buffer.
		_ = s.vk.Set(ctx, lastSweepKey, time.Now().UTC().Format(time.RFC3339),
			time.Duration(intervalMinutes+10)*time.Minute).Err()
	}

	if s.enqueuer == nil {
		slog.Warn("participation: sweep: no enqueuer configured, skipping")
		return nil
	}

	// Query all active personas across all platforms.
	rows, err := s.db.Reader.Query(ctx, `SELECT id FROM ai_personas WHERE status = 'active'`)
	if err != nil {
		return fmt.Errorf("participation: sweep: query active personas: %w", err)
	}
	defer rows.Close()

	count := 0

	for rows.Next() {
		var personaID pgtype.UUID
		if err := rows.Scan(&personaID); err != nil {
			slog.Warn("participation: sweep: scan persona id", "error", err)
			continue
		}

		payload, err := json.Marshal(map[string]string{"persona_id": personaID.String()})
		if err != nil {
			slog.Warn("participation: sweep: marshal payload", "error", err)
			continue
		}

		if err := s.enqueuer.Enqueue("persona:run_activity", payload); err != nil {
			slog.Warn("participation: sweep: enqueue failed", "persona_id", personaID, "error", err)
			continue
		}

		count++
	}

	slog.Info("participation: sweep: enqueued run_activity tasks", "count", count, "interval_min", intervalMinutes)

	return rows.Err()
}

// eligibleContent is a minimal content row for candidate selection.
type eligibleContent struct {
	ID             pgtype.UUID
	SpaceID        pgtype.UUID
	GuideCategory  string
	Tags           []string
	AuthorID       pgtype.UUID
	CreatedAt      time.Time
	Title          string
	Body           string
	ContentType    string
	HasForumThread bool
}

// loadPersona loads a persona by ID.
func (s *Service) loadPersona(ctx context.Context, personaID pgtype.UUID) (personas.PersonaDetail, error) {
	// Use raw SQL to avoid importing the personas store (which would create
	// a dependency cycle if personas ever imports participation).
	var p personas.PersonaDetail

	var (
		userID         pgtype.UUID
		profileID      pgtype.UUID
		voicePrompt    *string
		activityPolicy []byte
		createdBy      pgtype.UUID
		createdAt      time.Time
		updatedAt      time.Time
	)

	var profileName string

	err := s.db.Reader.QueryRow(ctx, `SELECT ap.id, ap.user_id, ap.profile_id, ap.disclosure_mode,
		        ap.autonomy_mode, COALESCE(ap.voice_prompt, pv.voice_prompt) AS voice_prompt,
		        ap.activity_policy, ap.status, ap.created_by, ap.created_at, ap.updated_at,
		        COALESCE(up.display_name, u.username) AS profile_name
		 FROM ai_personas ap
		 JOIN users u ON u.id = ap.user_id
		 LEFT JOIN user_profiles up ON up.user_id = u.id
		 LEFT JOIN persona_voices pv ON pv.id = ap.voice_id
		 WHERE ap.id = $1`, personaID).Scan(&p.ID, &userID, &profileID, &p.DisclosureMode,
		&p.AutonomyMode, &voicePrompt, &activityPolicy, &p.Status, &createdBy,
		&createdAt, &updatedAt, &profileName)
	if err != nil {
		return p, err
	}

	p.UserID = userID.String()
	p.ProfileID = profileID.String()
	p.CreatedBy = createdBy.String()
	p.CreatedAt = createdAt.Format(time.RFC3339)
	p.UpdatedAt = updatedAt.Format(time.RFC3339)
	p.VoicePrompt = voicePrompt
	p.ProfileName = profileName
	p.ActivityPolicy = activityPolicy

	return p, nil
}

// findEligibleContent queries content that the persona can act on.
// Results are cached in Valkey under jc:persona:eligible:{persona_id}:{hash}
// for 15 minutes (§76) to avoid re-running the candidate query on every
// run_activity cycle within the cache window.
func (s *Service) findEligibleContent(ctx context.Context, persona personas.PersonaDetail, policy ActivityPolicy) ([]eligibleContent, error) {
	var userID pgtype.UUID
	_ = userID.Scan(persona.UserID)

	minAge := time.Now().Add(-time.Duration(policy.MinContentAgeHours) * time.Hour)

	// Build a cache key hash from the query parameters.
	// Round the moving age threshold into the cache window; otherwise the key
	// changes every second and the 15-minute candidate cache can never hit.
	cacheHash := buildEligibleCacheHash(persona.ID, minAge.Truncate(15*time.Minute), policy.AvoidOwnContent, policy.EligibleContentTypes, policy.EligibleSpaces, policy.AvoidRecentAuthors)
	cacheKey := valkey.MustKey("persona:eligible:%s:%s", persona.ID, cacheHash)

	// Try cache first.
	if s.vk != nil {
		if cached, err := s.vk.Get(ctx, cacheKey).Bytes(); err == nil && len(cached) > 0 {
			var cachedResults []eligibleContent
			if err := json.Unmarshal(cached, &cachedResults); err == nil {
				return cachedResults, nil
			}
		}
	}

	query := `SELECT c.id, c.space_id, COALESCE(c.guide_category, '') AS guide_category,
	          COALESCE(
	              (SELECT array_agg(t.name) FROM content_tags ct
	               JOIN tags t ON t.id = ct.tag_id
	               WHERE ct.content_id = c.id ),
	              '{}'
	          ) AS tags,
	          c.author_id, c.created_at, c.title, left(COALESCE(c.body, ''), 3000) AS body, c.content_type,
	          EXISTS(SELECT 1 FROM forum_threads ft WHERE ft.content_id = c.id) AS has_forum_thread
	          FROM contents c
	          WHERE c.status = 'published'
	            AND c.deleted_at IS NULL
	            AND c.created_at <= $1`
	args := []interface{}{minAge}
	argIdx := 2

	if policy.AvoidOwnContent {
		query += ` AND c.author_id != $` + strconv.Itoa(argIdx)

		args = append(args, userID)
		argIdx++
	}

	if len(policy.EligibleContentTypes) > 0 {
		query += ` AND c.content_type = ANY($` + strconv.Itoa(argIdx) + `)`

		args = append(args, policy.EligibleContentTypes)
		argIdx++
	}

	// eligible_spaces: empty = all spaces. When set, restrict to contents
	// whose space slug is in the list (BUG-007 — previously ignored).
	if len(policy.EligibleSpaces) > 0 {
		query += ` AND EXISTS (SELECT 1 FROM spaces sp WHERE sp.id = c.space_id AND sp.slug = ANY($` + strconv.Itoa(argIdx) + `))`

		args = append(args, policy.EligibleSpaces)
		argIdx++
	}

	// avoid_recent_authors: list of usernames to never engage with
	// (BUG-007 — previously ignored). users.username is the identifier.
	if len(policy.AvoidRecentAuthors) > 0 {
		query += ` AND NOT EXISTS (SELECT 1 FROM users au WHERE au.id = c.author_id AND au.username = ANY($` + strconv.Itoa(argIdx) + `))`

		args = append(args, policy.AvoidRecentAuthors)
		argIdx++
	}

	// §76 / ADR-077 §2: score by recency and engagement gap — prefer content
	// with fewer comments/reactions (adds value where missing). Order by
	// engagement ascending, then recency descending (BUG-006 — previously
	// only ordered by created_at DESC, always targeting the newest content).
	query += ` ORDER BY (
		(SELECT count(*) FROM comments cm WHERE cm.content_id = c.id AND cm.deleted_at IS NULL) +
		(SELECT count(*) FROM reactions r WHERE r.entity_type = 'content' AND r.entity_id = c.id)
	) ASC, c.created_at DESC LIMIT 50`

	rows, err := s.db.Reader.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []eligibleContent

	for rows.Next() {
		var c eligibleContent
		if err := rows.Scan(&c.ID, &c.SpaceID, &c.GuideCategory, &c.Tags, &c.AuthorID, &c.CreatedAt, &c.Title, &c.Body, &c.ContentType, &c.HasForumThread); err != nil {
			return nil, err
		}

		results = append(results, c)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Cache the results for 15 minutes (§76).
	if s.vk != nil && len(results) > 0 {
		if data, err := json.Marshal(results); err == nil {
			_ = s.vk.Set(ctx, cacheKey, data, 15*time.Minute).Err()
		}
	}

	return results, nil
}

// buildEligibleCacheHash computes a deterministic hash of the eligible-content
// query parameters for the jc:persona:eligible:{persona_id}:{hash} cache key.
func buildEligibleCacheHash(personaID string, minAge time.Time, avoidOwn bool, contentTypes, eligibleSpaces, avoidAuthors []string) string {
	h := sha256.New()
	h.Write([]byte(personaID))
	h.Write([]byte(minAge.Format(time.RFC3339)))

	if avoidOwn {
		h.Write([]byte("avoid"))
	}

	for _, ct := range contentTypes {
		h.Write([]byte(ct))
	}

	for _, sp := range eligibleSpaces {
		h.Write([]byte("sp:"))
		h.Write([]byte(sp))
	}

	for _, au := range avoidAuthors {
		h.Write([]byte("au:"))
		h.Write([]byte(au))
	}

	return hex.EncodeToString(h.Sum(nil))[:16]
}

// actionCompatibleWithCandidate filters action verbs whose target requirements
// are not represented by a generic eligible-content row. forum_answer must
// attach to an existing forum thread; forum_question needs a space in which
// the new thread can be created.
func actionCompatibleWithCandidate(actionType string, c eligibleContent) bool {
	switch actionType {
	case "forum_answer":
		return c.HasForumThread
	case "forum_question":
		return c.SpaceID.Valid
	default:
		return true
	}
}

// actionPriority is the deterministic order in which action types are
// considered when selecting the next action within budget. Iterating a map
// directly yields non-deterministic order (BUG-011); this fixed order makes
// selection reproducible per run and biases toward higher-value actions
// (comment, forum_answer) before lightweight ones (react, bookmark, follow).
var actionPriority = []string{
	"comment",
	"forum_answer",
	"forum_question",
	"follow",
	"react",
	"bookmark",
}

// selectAction picks an action type that hasn't exhausted its budget. It
// iterates the action types in a deterministic priority order (BUG-011)
// rather than over the budget map, so the same run yields the same choice.
func (s *Service) selectAction(ctx context.Context, personaID pgtype.UUID, today string, budget map[string]int) string {
	for _, action := range actionPriority {
		max, ok := budget[action]
		if !ok {
			continue
		}

		used := s.getDailyCounter(ctx, personaID, today, action)
		if used < max {
			return action
		}
	}

	return ""
}

// eligibleForm is a schema-bearing form target for form_submit. Targets are
// explicit policy allowlist entries; paid, draft, non-standard, and
// already-submitted forms are excluded. System-owned forms are eligible only
// when the operator/spec policy explicitly allowlists their slug.
type eligibleForm struct {
	ID          pgtype.UUID
	SpaceID     pgtype.UUID
	Name        string
	Slug        string
	Description string
	Fields      []formFieldSpec
}

type formFieldSpec struct {
	Key          string
	StepKey      string
	StepConfig   []byte
	Config       []byte
	Label        string
	FieldType    string
	Placeholder  string
	DefaultValue string
	Required     bool
	Options      []formOption
}

type formOption struct {
	Value string
	Label string
}

var errNoEligibleFormTarget = errors.New("no eligible published form target")

// selectFormTarget chooses the least-submitted published standard form that
// this persona has not already submitted. Forms are intentionally independent
// of eligible content rows; form_submit is a first-class §76 action target.
func (s *Service) selectFormTarget(ctx context.Context, persona personas.PersonaDetail, policy ActivityPolicy) (*eligibleForm, error) {
	if len(policy.EligibleFormSlugs) == 0 {
		return nil, errNoEligibleFormTarget
	}

	var userID pgtype.UUID
	_ = userID.Scan(persona.UserID)

	rows, err := s.db.Reader.Query(ctx, `SELECT f.id, f.space_id, f.name, f.slug, COALESCE(f.description, '')
		 FROM forms f
		 WHERE f.status IN ('active', 'published')
		   AND f.form_type = 'standard'
		   AND f.slug = ANY($2)
		   AND f.submission_fee_credits <= 0
		   AND ($3::bool OR NOT EXISTS (SELECT 1 FROM form_submission_triggers ft WHERE ft.form_id = f.id))
		   AND NOT EXISTS (
		       SELECT 1 FROM form_submissions fs
		       WHERE fs.form_id = f.id AND fs.user_id = $1
		   )
		 ORDER BY (SELECT count(*) FROM form_submissions fs WHERE fs.form_id = f.id) ASC,
		          f.created_at DESC`, userID, policy.EligibleFormSlugs, policy.AllowTriggeredForms)
	if err != nil {
		return nil, fmt.Errorf("list eligible forms: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var form eligibleForm
		if err := rows.Scan(&form.ID, &form.SpaceID, &form.Name, &form.Slug, &form.Description); err != nil {
			return nil, err
		}
		fields, err := s.loadFormFieldSpecs(ctx, form.ID)
		if err != nil {
			return nil, err
		}
		form.Fields = fields
		if len(fields) > 0 && formSchemaSupported(fields) {
			return &form, nil
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return nil, errNoEligibleFormTarget
}

func (s *Service) loadFormFieldSpecs(ctx context.Context, formID pgtype.UUID) ([]formFieldSpec, error) {
	rows, err := s.db.Reader.Query(ctx, `SELECT key, step_key, step_config, config, label, field_type, placeholder, default_value, is_required, options FROM (
		 SELECT cf.key, cf.label, cf.field_type,
		       COALESCE(cf.placeholder, '') AS placeholder, COALESCE(cf.default_value, '') AS default_value,
		       cf.is_required, cf.options, cf.position, cf.created_at, '' AS step_key, NULL::jsonb AS step_config, cf.config
		 FROM custom_field_group_assignments a
		 JOIN custom_fields cf ON cf.group_id = a.group_id
		 WHERE a.entity_class = 'form' AND a.entity_id = $1
		 UNION ALL
		 SELECT cf.key, cf.label, cf.field_type,
		       COALESCE(cf.placeholder, '') AS placeholder, COALESCE(cf.default_value, '') AS default_value,
		       cf.is_required, cf.options, (st.position * 1000 + cf.position) AS position, cf.created_at, st.id::text AS step_key, st.config AS step_config, cf.config
		 FROM form_steps st
		 JOIN custom_field_group_assignments a ON a.entity_class = 'form_step' AND a.entity_id = st.id
		 JOIN custom_fields cf ON cf.group_id = a.group_id
		 WHERE st.form_id = $1
		) fields
		 ORDER BY position ASC, created_at ASC`, formID)
	if err != nil {
		return nil, fmt.Errorf("load form fields: %w", err)
	}
	defer rows.Close()

	var fields []formFieldSpec
	for rows.Next() {
		var f formFieldSpec
		var optionsJSON []byte
		if err := rows.Scan(&f.Key, &f.StepKey, &f.StepConfig, &f.Config, &f.Label, &f.FieldType, &f.Placeholder, &f.DefaultValue, &f.Required, &optionsJSON); err != nil {
			return nil, err
		}
		f.Options = parseFormOptions(optionsJSON)
		fields = append(fields, f)
	}
	return fields, rows.Err()
}

func parseFormOptions(raw []byte) []formOption {
	if len(raw) == 0 {
		return nil
	}
	var objs []struct {
		Value string `json:"value"`
		Label string `json:"label"`
	}
	if err := json.Unmarshal(raw, &objs); err == nil && len(objs) > 0 {
		out := make([]formOption, 0, len(objs))
		for _, o := range objs {
			if o.Value != "" {
				out = append(out, formOption{Value: o.Value, Label: o.Label})
			}
		}
		return out
	}
	var stringsIn []string
	if err := json.Unmarshal(raw, &stringsIn); err == nil {
		out := make([]formOption, 0, len(stringsIn))
		for _, v := range stringsIn {
			if v != "" {
				out = append(out, formOption{Value: v, Label: v})
			}
		}
		return out
	}
	return nil
}

func formSchemaSupported(fields []formFieldSpec) bool {
	for _, f := range fields {
		if !f.Required {
			continue
		}
		switch f.FieldType {
		case "text", "textarea", "rich_text", "number", "currency", "percentage", "boolean", "date", "datetime", "time", "duration", "select", "suggest", "multiselect", "url", "email", "phone", "color", "rating":
		default:
			return false
		}
	}
	return true
}

// validateFormDispatchTarget revalidates a queued form action at approval
// time. Review latency can be days; the target may have been unpublished,
// become paid, or have its schema edited after the values were generated.
func (s *Service) validateFormDispatchTarget(ctx context.Context, formID pgtype.UUID, values map[string]any) error {
	if !formID.Valid {
		return errors.New("form_submit payload has no target form")
	}
	if len(values) == 0 {
		return errors.New("form_submit payload has no field values")
	}

	var status, formType string
	var fee int
	err := s.db.Reader.QueryRow(ctx, `SELECT status, form_type, submission_fee_credits FROM forms WHERE id = $1`, formID).Scan(&status, &formType, &fee)
	if err != nil {
		return fmt.Errorf("load form target: %w", err)
	}
	if status != "active" && status != "published" {
		return fmt.Errorf("form target is no longer public (status %q)", status)
	}
	if formType != "standard" {
		return fmt.Errorf("form target type %q is not standard", formType)
	}
	if fee > 0 {
		return errors.New("form target now requires payment")
	}

	fields, err := s.loadFormFieldSpecs(ctx, formID)
	if err != nil {
		return err
	}
	if len(fields) == 0 {
		return errors.New("form target no longer has a schema")
	}

	return validateFormValuesAgainstSchema(fields, values)
}

func validateFormValuesAgainstSchema(fields []formFieldSpec, values map[string]any) error {
	visible, stepHidden := formVisibility(fields, values)
	values = visibleFormValues(fields, values)
	byKey := make(map[string]formFieldSpec, len(fields))
	for _, f := range fields {
		byKey[f.Key] = f
	}

	for key := range values {
		if _, ok := byKey[key]; !ok {
			return fmt.Errorf("field %q is not in the current form schema", key)
		}
	}

	for _, f := range fields {
		if !visible[f.Key] || stepHidden[f.StepKey] {
			continue
		}
		value, present := values[f.Key]
		if !present || emptyFormValue(value) {
			if f.Required {
				return fmt.Errorf("required field %q is empty", f.Key)
			}
			continue
		}

		switch f.FieldType {
		case "select":
			v, ok := value.(string)
			if !ok || (len(f.Options) > 0 && !formOptionValues(f.Options)[v]) {
				return fmt.Errorf("field %q is not a valid select option", f.Key)
			}
		case "multiselect":
			var items []string
			switch typed := value.(type) {
			case string:
				items = []string{typed}
			case []string:
				items = typed
			case []any:
				for _, item := range typed {
					str, _ := item.(string)
					items = append(items, str)
				}
			default:
				return fmt.Errorf("field %q is not a valid multiselect value", f.Key)
			}
			allowed := formOptionValues(f.Options)
			for _, item := range items {
				if len(f.Options) > 0 && !allowed[item] {
					return fmt.Errorf("field %q contains an invalid multiselect option", f.Key)
				}
			}
		case "email":
			v, _ := value.(string)
			if !strings.Contains(v, "@") || !strings.Contains(v, ".") {
				return fmt.Errorf("field %q is not a valid email", f.Key)
			}
		case "url":
			v, _ := value.(string)
			if !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
				return fmt.Errorf("field %q is not a valid URL", f.Key)
			}
		case "boolean":
			if _, ok := value.(bool); !ok {
				return fmt.Errorf("field %q is not a boolean", f.Key)
			}
		case "number", "currency", "percentage", "rating":
			switch value.(type) {
			case float64, float32, int, int64, int32, json.Number:
			default:
				return fmt.Errorf("field %q is not numeric", f.Key)
			}
		}
	}

	return nil
}

// visibleFormValues applies ADR-137 field/step visibility rules using the
// generated canonical answer set. Hidden values are removed and hidden
// required fields are therefore not required at validation time.
func formVisibility(fields []formFieldSpec, values map[string]any) (map[string]bool, map[string]bool) {
	ruleFields := make([]formlogic.RuleField, 0, len(fields))
	seenSteps := map[string]bool{}
	stepOrder := []string{}
	stepConfigs := map[string][]byte{}
	for _, f := range fields {
		ruleFields = append(ruleFields, formlogic.RuleField{Key: f.Key, StepKey: f.StepKey, Config: f.Config})
		if f.StepKey != "" && !seenSteps[f.StepKey] {
			seenSteps[f.StepKey] = true
			stepOrder = append(stepOrder, f.StepKey)
			stepConfigs[f.StepKey] = f.StepConfig
		}
	}
	visible, evalAnswers := formlogic.VisiblePath(ruleFields, values)
	stepHidden := map[string]bool{}
	for _, step := range stepOrder {
		if !formlogic.StepVisible(stepConfigs[step], evalAnswers) {
			stepHidden[step] = true
		}
	}
	for step := range formlogic.HiddenByJump(ruleFields, stepOrder, evalAnswers, stepHidden, visible) {
		stepHidden[step] = true
	}
	return visible, stepHidden
}

func visibleFormValues(fields []formFieldSpec, values map[string]any) map[string]any {
	visible, stepHidden := formVisibility(fields, values)
	stepCount := 0
	for _, f := range fields {
		if f.StepKey != "" {
			stepCount = 1
			break
		}
	}
	out := make(map[string]any, len(values))
	for _, f := range fields {
		v, ok := values[f.Key]
		if !ok || !visible[f.Key] || stepHidden[f.StepKey] || (stepCount > 0 && f.StepKey == "") {
			continue
		}
		out[f.Key] = v
	}
	return out
}

func emptyFormValue(value any) bool {
	if value == nil {
		return true
	}
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v) == ""
	case []any:
		return len(v) == 0
	case []string:
		return len(v) == 0
	default:
		return false
	}
}

// formChoiceIndex distributes choice answers deterministically across personas
// instead of making every synthetic submission select the first option.
func formChoiceIndex(personaID, fieldKey string, optionCount int) int {
	if optionCount <= 1 {
		return 0
	}
	sum := sha256.Sum256([]byte(personaID + ":" + fieldKey))
	return int(sum[0]) % optionCount
}

func formOptionValues(options []formOption) map[string]bool {
	out := make(map[string]bool, len(options))
	for _, option := range options {
		out[option.Value] = true
	}
	return out
}

// personaRAGContext retrieves scoped knowledge context for generation. RAG
// failure is non-fatal because generation already has target/form grounding.
func (s *Service) personaRAGContext(ctx context.Context, persona personas.PersonaDetail, query string, geoSpaceID pgtype.UUID) string {
	if s.contextRetriever == nil || strings.TrimSpace(query) == "" {
		return ""
	}
	var userID pgtype.UUID
	_ = userID.Scan(persona.UserID)
	text, err := s.contextRetriever.RetrievePersonaContext(ctx, query, geoSpaceID, userID)
	if err != nil {
		slog.Warn("participation: RAG retrieval failed", "error", err)
		return ""
	}
	if len(text) > 3000 {
		text = text[:3000]
	}
	return strings.TrimSpace(text)
}

// generateFormValues builds schema-valid values for every supported field.
// Choice/scalar types are constrained locally; prose fields use the persona
// text generator with the field label, type, placeholder, and form context so
// output remains schema-aware rather than generic placeholder text.
func (s *Service) generateFormValues(ctx context.Context, persona personas.PersonaDetail, form eligibleForm) (map[string]any, string, error) {
	values := make(map[string]any, len(form.Fields))
	now := time.Now().UTC()
	formRAGContext := s.personaRAGContext(ctx, persona, form.Name+" "+form.Description, form.SpaceID)

	for _, f := range form.Fields {
		var value any
		switch f.FieldType {
		case "text", "textarea", "rich_text":
			if s.generator == nil {
				if !f.Required {
					continue
				}
				return nil, "", errors.New("persona text generator is not configured")
			}
			voicePrompt := ""
			if persona.VoicePrompt != nil {
				voicePrompt = *persona.VoicePrompt
			}
			schemaContext := fmt.Sprintf("Form: %s\nDescription: %s\nField key: %s\nField label: %s\nField type: %s\nPlaceholder: %s", form.Name, form.Description, f.Key, f.Label, f.FieldType, f.Placeholder)
			if formRAGContext != "" {
				schemaContext += "\n\nRelevant community knowledge:\n" + formRAGContext
			}
			text, err := s.generator.GeneratePersonaText(ctx, PersonaTextInput{
				ActionType: "form_submit", PersonaName: persona.ProfileName, VoicePrompt: voicePrompt,
				TargetTitle: form.Name + " — " + f.Label, TargetBody: schemaContext, TargetContentType: "form",
			})
			if err != nil {
				return nil, "", fmt.Errorf("generate form field %q: %w", f.Key, err)
			}
			plain := strings.TrimSpace(text)
			if plain == "" {
				return nil, "", fmt.Errorf("persona text generator returned empty value for form field %q", f.Key)
			}
			if f.FieldType == "rich_text" {
				value = contentpkg.SanitizeHTML(contentpkg.RenderBodyHTML(plain))
			} else {
				value = plain
			}
		case "number", "currency", "percentage":
			value = 1
			if f.DefaultValue != "" {
				if n, err := strconv.ParseFloat(strings.TrimSpace(f.DefaultValue), 64); err == nil {
					value = n
				}
			}
		case "rating":
			value = 4
		case "boolean":
			value = true
		case "date":
			value = now.Format("2006-01-02")
		case "datetime":
			value = now.Format(time.RFC3339)
		case "time":
			value = now.Format("15:04")
		case "duration":
			value = "PT1H"
		case "select", "suggest":
			if len(f.Options) == 0 {
				if f.Required {
					return nil, "", fmt.Errorf("required choice field %q has no options", f.Key)
				}
				continue
			}
			value = f.Options[formChoiceIndex(persona.ID, f.Key, len(f.Options))].Value
		case "multiselect":
			if len(f.Options) == 0 {
				if f.Required {
					return nil, "", fmt.Errorf("required multiselect field %q has no options", f.Key)
				}
				continue
			}
			value = []string{f.Options[formChoiceIndex(persona.ID, f.Key, len(f.Options))].Value}
		case "url":
			value = "https://japa.to/"
			if persona.BackingUsername != "" {
				value = "https://japa.to/u/" + persona.BackingUsername
			}
		case "email":
			value = "persona+" + persona.ID[:8] + "@bot.internal"
		case "phone":
			value = "+10000000000"
		case "color":
			value = "#4f46e5"
		default:
			if f.Required {
				return nil, "", fmt.Errorf("unsupported required form field type %q", f.FieldType)
			}
			continue
		}
		values[f.Key] = value
	}

	values = visibleFormValues(form.Fields, values)
	if len(values) == 0 {
		return nil, "", errors.New("form schema produced no visible submittable values")
	}
	preview, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return nil, "", err
	}
	return values, string(preview), nil
}

// actionPayload is the JSON blob stored in content_reviews.persona_payload when a
// persona action is queued. It carries everything DispatchAction needs to
// route the action to the correct existing endpoint (ADR-077 §5, BUG-010):
//   - action_type: the orchestration verb (comment, follow, react, ...)
//   - target_content_id: the content the persona is engaging with
//   - target_space_id: the space for forum_question thread creation
//   - target_thread_id: the forum thread for forum_answer replies
//   - target_entity_type: the polymorphic entity type for follow/react/bookmark
//   - target_entity_id: the polymorphic entity ID for follow/react/bookmark
//   - target_form_id: the form ID for form_submit
//   - reaction_key: the reaction key for react
//   - body: TipTap JSON for content-bearing actions; schema-keyed field values
//     for form_submit.
type actionPayload struct {
	ActionType       string          `json:"action_type"`
	TargetContentID  string          `json:"target_content_id,omitempty"`
	TargetSpaceID    string          `json:"target_space_id,omitempty"`
	TargetThreadID   string          `json:"target_thread_id,omitempty"`
	TargetEntityType string          `json:"target_entity_type,omitempty"`
	TargetEntityID   string          `json:"target_entity_id,omitempty"`
	TargetFormID     string          `json:"target_form_id,omitempty"`
	ReactionKey      string          `json:"reaction_key,omitempty"`
	Body             json.RawMessage `json:"body,omitempty"`
}

// createPersonaAction creates the draft contents row and the content_reviews
// row that back a persona action, returning the review and content IDs plus
// the action payload that was stored. status is either "pending" (queued for
// human approval) or "approved" (autonomous dispatch).
func (s *Service) createPersonaAction(ctx context.Context, persona personas.PersonaDetail, content eligibleContent, actionType, status string, policy ActivityPolicy) (reviewID, contentID pgtype.UUID, payload actionPayload, err error) {
	var userID pgtype.UUID
	_ = userID.Scan(persona.UserID)

	var formTarget *eligibleForm
	if actionType == "form_submit" {
		var selectErr error
		formTarget, selectErr = s.selectFormTarget(ctx, persona, policy)
		if selectErr != nil {
			return reviewID, contentID, payload, selectErr
		}
	}

	var bodyText string
	var bodyJSON json.RawMessage
	if formTarget != nil {
		var values map[string]any
		values, bodyText, err = s.generateFormValues(ctx, persona, *formTarget)
		if err != nil {
			return reviewID, contentID, payload, err
		}
		bodyJSON, err = json.Marshal(values)
		if err != nil {
			return reviewID, contentID, payload, fmt.Errorf("marshal form field values: %w", err)
		}
	} else {
		bodyText, bodyJSON, err = s.buildActionBody(ctx, persona, content, actionType)
		if err != nil {
			return reviewID, contentID, payload, err
		}
	}

	// Build the action payload that DispatchAction will read back after
	// approval (BUG-010, ADR-077 §5). This captures the full action context
	// at queue time so the dispatcher can route to the correct existing
	// endpoint without re-deriving the target.
	payload = actionPayload{
		ActionType: actionType,
		Body:       bodyJSON,
	}

	switch actionType {
	case "comment":
		payload.TargetContentID = content.ID.String()
	case "forum_answer":
		// The eligible content is the thread's root content; the dispatcher
		// looks up the forum thread by content_id at dispatch time.
		payload.TargetContentID = content.ID.String()
	case "forum_question":
		// The persona starts a new thread in the content's space.
		payload.TargetSpaceID = content.SpaceID.String()
	case "follow":
		payload.TargetEntityType = "user"
		payload.TargetEntityID = content.AuthorID.String()
	case "react":
		payload.TargetEntityType = "content"
		payload.TargetEntityID = content.ID.String()
		payload.ReactionKey = "like" // default reaction key
	case "bookmark":
		payload.TargetEntityType = "content"
		payload.TargetEntityID = content.ID.String()
	case "form_submit":
		if formTarget == nil {
			return reviewID, contentID, payload, errNoEligibleFormTarget
		}
		payload.TargetFormID = formTarget.ID.String()
	}

	if completed, err := s.actionAlreadyCompleted(ctx, userID, payload); err != nil {
		return reviewID, contentID, payload, err
	} else if completed {
		return reviewID, contentID, payload, errDuplicateCompletedAction
	}

	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return reviewID, contentID, payload, fmt.Errorf("marshal action payload: %w", err)
	}

	carrierSpaceID := content.SpaceID
	if formTarget != nil && formTarget.SpaceID.Valid {
		carrierSpaceID = formTarget.SpaceID
	}

	contentType := actionTypeToContentType(actionType)
	slug := fmt.Sprintf("persona-%s-%s", actionType, uuid.NewString())
	title := personaActionTitle(actionType, content.Title, bodyText)
	if formTarget != nil {
		title = "Form submission: " + formTarget.Name
	}
	bodyHTML := ""
	var hashValue any
	contentBearing := isContentBearingAction(actionType)
	aiGenerated := contentBearing || formTarget != nil
	var aiGeneratedAt any

	if strings.TrimSpace(bodyText) != "" {
		bodyHTML = contentpkg.SanitizeHTML(contentpkg.RenderBodyHTML(bodyText))
		// Only content-bearing actions use the carrier body as publishable
		// content. Form/engagement carriers are review envelopes; hashing their
		// serialized payload would collide across personas and repeat submissions.
		if carrierIsPublishedContent(actionType) {
			hash := contentpkg.ComputeContentHash(bodyText)
			hashValue = hash
		}
	}
	if aiGenerated {
		aiGeneratedAt = time.Now().UTC()
	}

	// For autonomous dispatch, the persona's backing user is recorded as the
	// reviewer so the row is approved immediately (ADR-077 §4).
	var reviewerID pgtype.UUID
	if status == "approved" {
		_ = reviewerID.Scan(persona.UserID)
	}

	// Create the draft content and review in one transaction. The contents
	// row is only a carrier/review preview for non-content actions, but it
	// must still satisfy the post-000607 contents schema: author_profile_id
	// was removed with professional profiles. content_hash is computed only
	// for carrier rows that can become real published content; internal review
	// envelopes use NULL to avoid false duplicate collisions.
	err = db.WithTxHandle(ctx, s.db.Writer, func(tx pgx.Tx, _ *gen.Queries) error {
		// Prevent a sweep loop from filling the moderation queue with copies of
		// the same action while the first one is still awaiting review.
		var duplicate bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
			 SELECT 1
			 FROM content_reviews cr
			 JOIN contents dc ON dc.id = cr.content_id
			 WHERE cr.source = 'persona_action'
			   AND cr.status = 'pending'
			   AND dc.author_id = $1
			   AND cr.persona_payload->>'action_type' = $2
			   AND COALESCE(cr.persona_payload->>'target_content_id', '') = $3
			   AND COALESCE(cr.persona_payload->>'target_entity_id', '') = $4
			   AND COALESCE(cr.persona_payload->>'target_space_id', '') = $5
			   AND COALESCE(cr.persona_payload->>'reaction_key', '') = $6
			   AND COALESCE(cr.persona_payload->>'target_form_id', '') = $7
		 )`, userID, actionType, payload.TargetContentID, payload.TargetEntityID, payload.TargetSpaceID, payload.ReactionKey, payload.TargetFormID).Scan(&duplicate); err != nil {
			return fmt.Errorf("check duplicate persona action: %w", err)
		}
		if duplicate {
			return errDuplicatePendingAction
		}

		if err := tx.QueryRow(ctx, `INSERT INTO contents (author_id, content_type,
			                       title, slug, body, body_html, content_hash, space_id, status,
			                       ai_generated, ai_generated_at, created_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'draft', $9, $10, now())
			 RETURNING id`, userID, contentType, title, slug, bodyText, bodyHTML, hashValue, carrierSpaceID, aiGenerated, aiGeneratedAt).Scan(&contentID); err != nil {
			return fmt.Errorf("create draft: %w", err)
		}

		// contents.space_id is the legacy denormalized primary-space column;
		// feed and space visibility queries read content_spaces. Write both in
		// the same transaction so a published persona thread is actually visible
		// in its space (§14).
		if carrierSpaceID.Valid {
			if _, err := tx.Exec(ctx, `INSERT INTO content_spaces (content_id, space_id, is_primary)
				 VALUES ($1, $2, true) ON CONFLICT (content_id, space_id) DO NOTHING`, contentID, carrierSpaceID); err != nil {
				return fmt.Errorf("assign draft primary space: %w", err)
			}
		}

		if err := tx.QueryRow(ctx, `INSERT INTO content_reviews (content_id, reviewer_user_id, status, source, persona_payload)
			 VALUES ($1, $2, $3, 'persona_action', $4)
			 RETURNING id`, contentID, reviewerID, status, payloadJSON).Scan(&reviewID); err != nil {
			return fmt.Errorf("create review: %w", err)
		}

		return nil
	})
	if err != nil {
		return reviewID, contentID, payload, err
	}

	return reviewID, contentID, payload, nil
}

var errDuplicatePendingAction = errors.New("persona action already pending review")
var errDuplicateCompletedAction = errors.New("persona action already completed")

// actionAlreadyCompleted prevents idempotent engagement verbs from being
// queued repeatedly after a successful earlier dispatch. Comments and forum
// participation may legitimately repeat, so they are not deduplicated here.
func (s *Service) actionAlreadyCompleted(ctx context.Context, userID pgtype.UUID, payload actionPayload) (bool, error) {
	var entityID pgtype.UUID
	_ = entityID.Scan(payload.TargetEntityID)
	if !entityID.Valid {
		return false, nil
	}

	var query string
	switch payload.ActionType {
	case "follow":
		query = `SELECT EXISTS(SELECT 1 FROM follows WHERE follower_id = $1 AND entity_type = $2 AND entity_id = $3)`
	case "react":
		query = `SELECT EXISTS(SELECT 1 FROM reactions WHERE user_id = $1 AND entity_type = $2 AND entity_id = $3 AND reaction_key = $4)`
	case "bookmark":
		query = `SELECT EXISTS(SELECT 1 FROM bookmarks WHERE user_id = $1 AND entity_type = $2 AND entity_id = $3)`
	default:
		return false, nil
	}

	args := []any{userID, payload.TargetEntityType, entityID}
	if payload.ActionType == "react" {
		args = append(args, payload.ReactionKey)
	}
	var exists bool
	if err := s.db.Reader.QueryRow(ctx, query, args...).Scan(&exists); err != nil {
		return false, fmt.Errorf("check completed persona action: %w", err)
	}
	return exists, nil
}

// carrierIsPublishedContent reports whether the carrier contents row becomes
// real published content. Other carriers are internal review envelopes and can
// be soft-deleted once their concrete action has dispatched.
func carrierIsPublishedContent(actionType string) bool {
	switch actionType {
	case "blog_post", "discussion", "guide", "forum_thread", "forum_question":
		return true
	default:
		return false
	}
}

// isContentBearingAction reports whether the action's carrier body is the
// publishable content body rather than internal review metadata.
func isContentBearingAction(actionType string) bool {
	return actionType == "comment" || actionType == "forum_answer" || actionType == "forum_question"
}

// buildActionBody generates the natural-language body for content-bearing
// actions. Low-risk engagement actions (follow/react/bookmark) carry no
// prose, so their review carrier remains an empty draft rather than burning
// AI tokens or colliding on a repeated placeholder hash.
func (s *Service) buildActionBody(ctx context.Context, persona personas.PersonaDetail, target eligibleContent, actionType string) (string, json.RawMessage, error) {
	contentBearing := isContentBearingAction(actionType)
	if !contentBearing {
		return "", json.RawMessage(`{"type":"doc"}`), nil
	}

	if s.generator == nil {
		return "", nil, errors.New("persona text generator is not configured")
	}

	targetBody := target.Body
	if len(targetBody) > 3000 {
		targetBody = targetBody[:3000]
	}

	voicePrompt := ""
	if persona.VoicePrompt != nil {
		voicePrompt = *persona.VoicePrompt
	}

	if ragContext := s.personaRAGContext(ctx, persona, target.Title+" "+targetBody, target.SpaceID); ragContext != "" {
		targetBody += "\n\nRelevant community knowledge:\n" + ragContext
	}

	text, err := s.generator.GeneratePersonaText(ctx, PersonaTextInput{
		ActionType:        actionType,
		PersonaName:       persona.ProfileName,
		VoicePrompt:       voicePrompt,
		TargetTitle:       target.Title,
		TargetBody:        targetBody,
		TargetContentType: target.ContentType,
	})
	if err != nil {
		return "", nil, fmt.Errorf("generate persona %s text: %w", actionType, err)
	}

	text = strings.TrimSpace(text)
	if text == "" {
		return "", nil, errors.New("persona text generator returned empty text")
	}

	return text, tipTapDocument(text), nil
}

// tipTapDocument converts plain generated text into the ProseMirror/TipTap
// JSON shape stored by comments, forum threads, and forum replies.
func tipTapDocument(text string) json.RawMessage {
	type node struct {
		Type    string `json:"type"`
		Text    string `json:"text,omitempty"`
		Content []node `json:"content,omitempty"`
	}

	paragraphs := make([]node, 0)
	for _, part := range strings.Split(text, "\n") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		paragraphs = append(paragraphs, node{Type: "paragraph", Content: []node{{Type: "text", Text: part}}})
	}
	if len(paragraphs) == 0 {
		paragraphs = append(paragraphs, node{Type: "paragraph"})
	}

	doc, _ := json.Marshal(map[string]any{"type": "doc", "content": paragraphs})
	return doc
}

func personaActionTitle(actionType, targetTitle, bodyText string) string {
	switch actionType {
	case "comment":
		if targetTitle != "" {
			return "Comment on " + targetTitle
		}
		return "Persona comment"
	case "forum_answer":
		if targetTitle != "" {
			return "Answer on " + targetTitle
		}
		return "Persona forum answer"
	case "forum_question":
		line := strings.TrimSpace(strings.Split(bodyText, "\n")[0])
		line = strings.TrimRight(line, ".!?")
		if len(line) > 90 {
			line = strings.TrimSpace(line[:90])
		}
		if line != "" {
			return line
		}
		return "Community question"
	default:
		return "Persona action"
	}
}

// routeToReviewQueue creates a pending content_reviews entry for the persona
// action so an admin can approve or reject it before it is dispatched.
func (s *Service) routeToReviewQueue(ctx context.Context, persona personas.PersonaDetail, content eligibleContent, actionType string, policy ActivityPolicy) error {
	_, contentID, payload, err := s.createPersonaAction(ctx, persona, content, actionType, "pending", policy)
	if err != nil {
		return err
	}

	var userID pgtype.UUID
	_ = userID.Scan(persona.UserID)

	// Record a synthetic platform_event for the queued action (ADR-068 §4, P10).
	s.trackPersonaEvent(ctx, userID, "persona.action_queued", "content", contentID, map[string]any{
		"action_type":        actionType,
		"content_type":       actionTypeToContentType(actionType),
		"target_content_id":  content.ID.String(),
		"target_entity_type": payload.TargetEntityType,
		"target_entity_id":   payload.TargetEntityID,
	})

	return nil
}

// actionTypeToContentType maps a participation action type to a valid §14
// content_type. Action types (comment, forum_answer, follow, react, bookmark)
// are orchestration verbs, not content types. Without this mapping, the draft
// content row would carry an invalid content_type that breaks feed rendering,
// RAG indexing, and content-type filters (BUG-007).
func actionTypeToContentType(actionType string) string {
	switch actionType {
	case "forum_question":
		return "forum_thread"
	case "blog_post", "guide", "discussion", "forum_thread":
		return actionType // already a valid content_type
	default:
		return "discussion" // safe fallback for react/follow/bookmark/form_submit
	}
}

// trackPersonaEvent records a platform_event with is_synthetic = true for a
// persona action. This is the core metrics-integrity mechanism (ADR-068 §4,
// P10): persona-originated events are tagged so the activity log can find
// them (WHERE is_synthetic = true) and real-metric materialized views can
// exclude them (WHERE NOT is_synthetic). If no tracker is wired, the event
// is silently skipped — the orchestration engine must not fail because of
// analytics unavailability.
func (s *Service) trackPersonaEvent(ctx context.Context, userID pgtype.UUID, eventType, entityType string, entityID pgtype.UUID, meta map[string]any) {
	if s.tracker == nil {
		slog.Warn("participation: no event tracker configured, synthetic event not recorded", "event_type", eventType)
		return
	}

	if err := s.tracker.TrackSyntheticEvent(ctx, userID, eventType, entityType, entityID, meta); err != nil {
		slog.Warn("participation: track synthetic event failed", "event_type", eventType, "error", err)
	}
}

// enqueueDispatchAction creates an auto-approved content_reviews row for an
// autonomous persona action and enqueues persona:dispatch_action with the
// review ID. This matches the contract the worker expects (BUG-010, ADR-077 §5).
func (s *Service) enqueueDispatchAction(ctx context.Context, persona personas.PersonaDetail, content eligibleContent, actionType string, policy ActivityPolicy) error {
	if s.enqueuer == nil {
		return errors.New("no enqueuer configured")
	}

	reviewID, _, _, err := s.createPersonaAction(ctx, persona, content, actionType, "approved", policy)
	if err != nil {
		return err
	}

	payload, _ := json.Marshal(map[string]string{
		"action_id": reviewID.String(),
	})

	if err := s.enqueuer.Enqueue("persona:dispatch_action", payload); err != nil {
		// The review row commits before Asynq can accept the job. Move it back to
		// the visible pending queue so an operator can approve it manually instead
		// of leaving an approved row stranded with no retry path.
		if _, dbErr := s.db.Writer.Exec(ctx, `UPDATE content_reviews SET status = 'pending', updated_at = now() WHERE id = $1 AND source = 'persona_action'`, reviewID); dbErr != nil {
			slog.Error("participation: failed to requeue stranded approved action", "review_id", reviewID, "error", dbErr)
		}
		return fmt.Errorf("enqueue dispatch action: %w", err)
	}

	return nil
}

// --- Valkey helpers ---

func (s *Service) acquireRunLock(ctx context.Context, personaID pgtype.UUID) bool {
	if s.vk == nil {
		return true
	}

	key := valkey.MustKey("persona:lock:%s", personaID.String())

	ok, err := s.vk.SetNX(ctx, key, "1", 5*time.Minute).Result()
	if err != nil {
		slog.Warn("participation: acquire run-lock failed", "error", err)
		return true // fail open
	}

	return ok
}

func (s *Service) releaseRunLock(ctx context.Context, personaID pgtype.UUID) {
	if s.vk == nil {
		return
	}

	_ = s.vk.Del(ctx, valkey.MustKey("persona:lock:%s", personaID.String())).Err()
}

func (s *Service) getDailyCounter(ctx context.Context, personaID pgtype.UUID, date, actionType string) int {
	if s.vk == nil {
		return 0
	}

	key := valkey.MustKey("persona:daily:%s:%s:%s", personaID.String(), date, actionType)

	val, err := s.vk.Get(ctx, key).Int()
	if err != nil {
		return 0
	}

	return val
}

func (s *Service) incrementDailyCounter(ctx context.Context, personaID pgtype.UUID, date, actionType string) {
	if s.vk == nil {
		return
	}

	key := valkey.MustKey("persona:daily:%s:%s:%s", personaID.String(), date, actionType)
	pipe := s.vk.Pipeline()
	pipe.Incr(ctx, key)
	pipe.ExpireAt(ctx, key, nextMidnightUTC())
	_, _ = pipe.Exec(ctx)
}

func (s *Service) getGlobalDailyCounter(ctx context.Context, date string) int {
	if s.vk == nil {
		return 0
	}

	key := valkey.MustKey("persona:global:%s", date)

	val, err := s.vk.Get(ctx, key).Int()
	if err != nil {
		return 0
	}

	return val
}

func (s *Service) incrementGlobalCounter(ctx context.Context, date string) {
	if s.vk == nil {
		return
	}

	key := valkey.MustKey("persona:global:%s", date)
	pipe := s.vk.Pipeline()
	pipe.Incr(ctx, key)
	pipe.ExpireAt(ctx, key, nextMidnightUTC())
	_, _ = pipe.Exec(ctx)
}

func (s *Service) getGlobalDailyCap(ctx context.Context) int {
	if s.settings == nil {
		return 500
	}

	return s.settings.GetIntOr(ctx, "participation.global_daily_cap", 500)
}

// SetFeatureChecker injects the feature flag checker so isEnabled reads the
// feature_flags table instead of system_settings. Falls back to
// system_settings when nil.
func (s *Service) SetFeatureChecker(c FeatureChecker) { s.checker = c }

// isEnabled resolves the participation.enabled feature flag;
// system_settings is consulted only as a fallback when no checker is wired.
func (s *Service) isEnabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "participation.enabled")
	}

	if s.settings == nil {
		return true
	}
	// Use the default platform for the global check.
	return s.settings.GetBoolOr(ctx, "participation.enabled", true)
}

func (s *Service) isWithinActiveHours(hours [2]int) bool {
	if hours[0] == 0 && hours[1] == 0 {
		return true
	}

	hour := time.Now().UTC().Hour()
	// §76 / ADR-077 §1: active_hours_utc is an inclusive range [start, end].
	// Previously used < (exclusive), which excluded the final hour (BUG-005).
	return hour >= hours[0] && hour <= hours[1]
}

func nextMidnightUTC() time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
}
