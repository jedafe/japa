// Package digest — service.go orchestrates digest edition browsing, draft
// editing, publication, and generation triggers. Feature-flagged via
// digest.enabled (feature_flags gate) and digest.email system_setting (§84).
// // Ref: japaconnect-engineering/sections/84-community-digest.md
// //	japaconnect-engineering/adr/ADR-092-community-digest.md
package digest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jedafe/japa/internal/brand"
	"html/template"
	"log/slog"
	"os"
	"strings"
	texttemplate "text/template"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/cdn"
	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/email"
	"github.com/jedafe/japa/internal/features"
	"github.com/jedafe/japa/internal/literals"
	valkeycompat "github.com/valkey-io/valkey-go/valkeycompat"
)

// digestDraftKeyTTL is the Valkey TTL for jc:digest_draft keys (§84 spec: 2h
// review window).
const digestDraftKeyTTL = 2 * time.Hour

// ErrInvalidContent is returned when a content payload is not a JSON object
// of §84 section keys. Handlers map it to 400.
var ErrInvalidContent = errors.New("digest: content must be a JSON object")

// ErrInvalidSchedule is returned when an admin delay target is not in the
// future. Handlers map it to 400.
var ErrInvalidSchedule = errors.New("digest: scheduled_for must be in the future")

// ErrSpaceNotFound is returned when an admin-scoped generation targets a
// space that does not exist. Handlers map it to 404.
var ErrSpaceNotFound = errors.New("digest: space not found")

// ErrGenerateCooldown is returned when an admin triggers generation inside
// the per-admin cooldown window (digest.admin_generate_cooldown_seconds).
// Handlers map it to 429.
var ErrGenerateCooldown = errors.New("digest: admin generation cooldown active")

// ErrInvalidCadence is returned when a PATCH carries a cadence outside the
// §84 set. Handlers map it to 400.
var ErrInvalidCadence = errors.New("digest: cadence must be weekly or monthly")

// ErrNoUpdateFields is returned when a PATCH carries no mutable fields.
// Handlers map it to 400.
var ErrNoUpdateFields = errors.New("digest: no updatable fields supplied")

// TaskEnqueuer is the interface for enqueuing Asynq background tasks
// (structural typing — *worker.Enqueuer satisfies this).
type TaskEnqueuer interface {
	Enqueue(taskType string, payload []byte, opts ...interface{}) error
}

// noopEnqueuer silently drops tasks when no real enqueuer is wired (tests,
// development).
type noopEnqueuer struct{}

func (noopEnqueuer) Enqueue(string, []byte, ...interface{}) error { return nil }

// EmailDispatcher is the interface for sending digest emails. Satisfied by
// *email.EmailDispatcher (structural typing). When nil, SendEditionEmail
// logs a warning and skips email delivery (the edition is still marked sent
// so the task does not retry indefinitely on misconfigured environments).
type EmailDispatcher interface {
	Dispatch(ctx context.Context, req email.EmailRequest) (email.EmailResponse, error)
}

// FeatureChecker is the feature-flag surface digest needs (§42) — scoped
// EvalFlag for section pruning plus IsEnabled for the master toggle.
// Satisfied by *features.Checker.
type FeatureChecker = features.FlagEvaluator

// DigestEditionDTO is the API response shape for a digest edition (listing).
// //nolint:revive // exported: stutter naming is intentional.
type DigestEditionDTO struct {
	ID           string `json:"id"`
	SpaceID      string `json:"space_id,omitempty"`
	SpaceName    string `json:"space_name,omitempty"`
	SpaceSlug    string `json:"space_slug,omitempty"`
	Cadence      string `json:"cadence"`
	Status       string `json:"status"`
	ScheduledFor string `json:"scheduled_for,omitempty"`
	PublishedAt  string `json:"published_at,omitempty"`
	EmailSent    bool   `json:"email_sent"`
	GeneratedBy  string `json:"generated_by,omitempty"`
	ReviewedBy   string `json:"reviewed_by,omitempty"`
	ReviewerName string `json:"reviewer_name,omitempty"`
	CreatedAt    string `json:"created_at"`
}

// PublicEditionDetailDTO is the response shape served on the public
// /digest/* routes. Operational fields (reviewed_by, generated_by,
// email_sent, scheduled_for) stay on the admin DTOs — a public payload
// must not leak which admin account reviewed an edition (audit BUG-012).
type PublicEditionDetailDTO struct {
	ID          string          `json:"id"`
	SpaceID     string          `json:"space_id,omitempty"`
	Cadence     string          `json:"cadence"`
	Status      string          `json:"status"`
	PublishedAt string          `json:"published_at,omitempty"`
	CreatedAt   string          `json:"created_at"`
	Content     json.RawMessage `json:"content"`
}

// DigestEditionDetailDTO is the full digest edition with content.
// //nolint:revive // exported: stutter naming is intentional.
type DigestEditionDetailDTO struct {
	DigestEditionDTO
	Content json.RawMessage `json:"content"`
}

// literalCatalog resolves {{...}} template literals inside digest content
// JSON (§14 Global Template Literals). Implemented by *literals.Catalog;
// nil disables resolution.
type literalCatalog interface {
	ResolveJSON(ctx context.Context, raw json.RawMessage, rc literals.RenderContext) json.RawMessage
}

// Service holds the business logic for the Community Digest.
type Service struct {
	store           *Store
	settings        *config.Settings
	enqueuer        TaskEnqueuer
	vk              valkeycompat.Cmdable
	emailDispatcher EmailDispatcher
	checker         FeatureChecker
	lit             literalCatalog // nil disables literal resolution (§14)
}

// NewService creates a digest service.
func NewService(store *Store, settings *config.Settings) *Service {
	return &Service{store: store, settings: settings, enqueuer: noopEnqueuer{}}
}

// SetEnqueuer injects the Asynq task enqueuer used to dispatch
// digest:generate and digest:send_email tasks (§84, Rule 7/8).
func (s *Service) SetEnqueuer(e TaskEnqueuer) {
	if e == nil {
		s.enqueuer = noopEnqueuer{}
		return
	}

	s.enqueuer = e
}

// SetValkey injects the Valkey client used for the jc:digest_draft lock
// (§84, valkey-keys-catalog.md, Rule 4).
func (s *Service) SetValkey(vk valkeycompat.Cmdable) { s.vk = vk }

// SetEmailDispatcher injects the email dispatcher used by SendEditionEmail
// to deliver the published digest to subscribers (§84 email channel, reuses
// §62 Newsletter infrastructure via the ADR-015 marketing provider).
func (s *Service) SetEmailDispatcher(d EmailDispatcher) { s.emailDispatcher = d }

// SetFeatureChecker injects the feature flag checker so Enabled can read the
// feature_flags table (the single source of truth for feature reachability)
// instead of system_settings. Falls back to system_settings when nil.
func (s *Service) SetFeatureChecker(c FeatureChecker) { s.checker = c }

// SetLiteralCatalog injects the template-literal catalog so published digest
// content renders {{...}} placeholders (§14). Applied on public reads and
// outbound email — never on the admin edit payload, which must keep the
// authored tokens.
func (s *Service) SetLiteralCatalog(c literalCatalog) { s.lit = c }

// resolveContent resolves {{...}} placeholders inside a digest content JSON
// payload using a request-independent context — digest output is shared.
func (s *Service) resolveContent(ctx context.Context, raw json.RawMessage) json.RawMessage {
	if s.lit == nil {
		return raw
	}

	return s.lit.ResolveJSON(ctx, raw, literals.NewContext(ctx, ""))
}

// filterGatedContent re-filters a stored edition's sections against the
// CURRENT flag state (§42): an edition generated before a flag flip must not
// keep serving gated content until the next generation. Sections map to
// content types via rssmodel.ContentTypeFeatureFlag (top_threads →
// forum_thread, events → event, story → story); the poll rides the same
// forum_thread gate (polls live on forum threads — generation already
// skips it under the gate, so a stored edition must too); members are
// entity data and pass through. Unattached contexts evaluate globally.
// Key-level filtering preserves unknown/future section keys verbatim —
// unmapped fields must not be dropped when one section is stripped.
func (s *Service) filterGatedContent(ctx context.Context, raw json.RawMessage) json.RawMessage {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return raw
	}

	changed := false
	for _, k := range [][2]string{
		{"top_threads", "forum_thread"},
		{"upcoming_threads", "forum_thread"},
		{"poll", "forum_thread"},
		{"events", "event"},
		{"upcoming_events", "event"},
		{"story", "story"},
		{"featured_story", "story"},
	} {
		if _, ok := doc[k[0]]; ok && features.ContentTypeHidden(ctx, s.checker, k[1]) {
			delete(doc, k[0])
			changed = true
		}
	}
	if !changed {
		return raw
	}

	out, err := json.Marshal(doc)
	if err != nil {
		return raw
	}

	return out
}

// Enabled checks whether the digest feature is enabled for the given platform.
// Delegates to the features.Checker (feature_flags table) when available,
// falling back to system_settings for backward compatibility.
func (s *Service) Enabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "digest.enabled")
	}

	if s.settings == nil {
		return false
	}

	return s.settings.GetBoolOr(ctx, "digest.enabled", false)
}

// EmailEnabled reads the digest.email system_setting toggle. §84: defaults
// to true when the digest feature is enabled — the previous false default
// made the email channel silently dead out of the box (audit DG-07).
func (s *Service) EmailEnabled(ctx context.Context) bool {
	if s.settings == nil {
		return true
	}

	return s.settings.GetBoolOr(ctx, "digest.email", true)
}

// GetLatest returns the most recently published edition for a platform
// (and optionally a space).
func (s *Service) GetLatest(ctx context.Context, spaceID pgtype.UUID) (PublicEditionDetailDTO, error) {
	edition, err := s.store.GetLatestPublished(ctx, spaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PublicEditionDetailDTO{}, pgx.ErrNoRows
		}

		return PublicEditionDetailDTO{}, fmt.Errorf("digest: get latest: %w", err)
	}

	dto := editionToPublicDTO(edition)
	dto.Content = s.resolveContent(ctx, s.filterGatedContent(ctx, dto.Content))

	return dto, nil
}

// Get returns a single published edition by id (public browse).
func (s *Service) Get(ctx context.Context, id pgtype.UUID) (PublicEditionDetailDTO, error) {
	edition, err := s.store.GetEdition(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PublicEditionDetailDTO{}, pgx.ErrNoRows
		}

		return PublicEditionDetailDTO{}, fmt.Errorf("digest: get: %w", err)
	}

	if edition.Status != "published" {
		return PublicEditionDetailDTO{}, pgx.ErrNoRows
	}

	dto := editionToPublicDTO(edition)
	dto.Content = s.resolveContent(ctx, s.filterGatedContent(ctx, dto.Content))

	return dto, nil
}

// AdminListFilter holds admin list filter parameters (§84 admin pattern:
// filter + sort + paginate, no infinite scroll).
type AdminListFilter struct {
	SpaceID pgtype.UUID
	Status  string // draft|review|published|cancelled
	Query   string // free-text search over cadence/status/generated_by
	Sort    string // cadence|status|email_sent|created_at|published_at|scheduled_for (default: created_at)
	Order   string // asc|desc (default: desc)
}

// AdminList returns all digest editions for admin management (paginated,
// filterable by space/status, sortable). offset is a row offset (Rule 5).
func (s *Service) AdminList(ctx context.Context, f AdminListFilter, offset, limit int32) ([]DigestEditionDTO, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if offset < 0 {
		offset = 0
	}

	editions, total, err := s.store.ListEditions(ctx, ListEditionsFilter{
		SpaceID: f.SpaceID,
		Status:  f.Status,
		Query:   f.Query,
		Sort:    f.Sort,
		Order:   f.Order,
		Limit:   limit,
		Offset:  offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("digest: admin list: %w", err)
	}

	dtos := make([]DigestEditionDTO, 0, len(editions))
	for _, e := range editions {
		dtos = append(dtos, editionToDTO(e))
	}

	return dtos, total, nil
}

// AdminGet returns a single edition (any status) for admin management.
func (s *Service) AdminGet(ctx context.Context, id pgtype.UUID) (DigestEditionDetailDTO, error) {
	edition, err := s.store.GetEdition(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return DigestEditionDetailDTO{}, pgx.ErrNoRows
		}

		return DigestEditionDetailDTO{}, fmt.Errorf("digest: admin get: %w", err)
	}

	return editionToDetailDTO(edition), nil
}

// AdminUpdateInput carries the mutable fields a PATCH /admin/digest/:id may
// touch (§84): the content body, the edition cadence, and the
// scheduled_for auto-publish gate. Nil fields are left unchanged.
type AdminUpdateInput struct {
	Content      *json.RawMessage
	Cadence      *string
	ScheduledFor *time.Time
}

// AdminUpdate edits a draft or review-status edition before publication.
// It preserves the §84 lifecycle guard by refusing to update editions that
// are already published or cancelled.
func (s *Service) AdminUpdate(ctx context.Context, id pgtype.UUID, in AdminUpdateInput) error {
	if in.Content == nil && in.Cadence == nil && in.ScheduledFor == nil {
		return ErrNoUpdateFields
	}

	// §84: content is a JSON object of section keys — reject scalars/arrays
	// before they hit storage and break renderDigestEmail.
	if in.Content != nil {
		var shape map[string]json.RawMessage
		if err := json.Unmarshal(*in.Content, &shape); err != nil || shape == nil {
			return ErrInvalidContent
		}
	}

	if in.Cadence != nil && *in.Cadence != "weekly" && *in.Cadence != "monthly" {
		return ErrInvalidCadence
	}

	if in.ScheduledFor != nil && !in.ScheduledFor.After(time.Now()) {
		return ErrInvalidSchedule
	}

	// Draft/review-only precondition enforced atomically in the UPDATE —
	// a Go-side status pre-check would race a concurrent publish.
	ui := UpdateEditionInput{
		Content:          in.Content,
		Cadence:          in.Cadence,
		ExpectedStatuses: []string{"draft", "review"},
	}
	if in.ScheduledFor != nil {
		ts := pgtype.Timestamptz{Time: *in.ScheduledFor, Valid: true}
		ui.ScheduledFor = &ts
	}

	if _, err := s.store.UpdateEdition(ctx, id, ui); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("digest: admin update: %w", err)
	}

	return nil
}

// AdminPublish publishes a draft or review edition, enqueues the
// digest:send_email task (fire-and-forget, Rule 8), and clears the
// jc:digest_draft Valkey key (§84, ADR-092).
func (s *Service) AdminPublish(ctx context.Context, reviewerID, id pgtype.UUID) error {
	// Read the edition first — the email fan-out below is platform-wide
	// only (§84 email channel), so a per-Space edition must not blast the
	// full digest subscriber list (audit BUG-001).
	edition, err := s.store.GetEdition(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("digest: admin publish: load edition: %w", err)
	}

	if err := s.store.PublishEdition(ctx, id, reviewerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("digest: admin publish: %w", err)
	}

	// Clear the draft review lock (§84, valkey-keys-catalog.md).
	// ADR-134: publishing changes the public edition page.
	cdn.PurgePublicPaths(ctx, []string{"digest_edition:" + id.String()}, "/digest/"+id.String(), "/digest")

	s.clearDraftLock(ctx, id)

	if !edition.SpaceID.Valid {
		// Fire-and-forget: enqueue digest:send_email so members with the
		// digest notification preference receive the published edition
		// (§84, Rule 8). Reuses §62 Newsletter infrastructure in the task
		// handler. Per-Space editions skip email — they are a web widget
		// surface; the full subscriber list must not be re-mailed per
		// space (audit BUG-001).
		payload, _ := json.Marshal(map[string]string{
			"edition_id": id.String(),
		})
		if err := s.enqueuer.Enqueue("digest:send_email", payload); err != nil {
			// Log but do not fail the publish — email delivery is async and
			// retryable. The edition is already published.
			slog.Error("digest: enqueue send_email failed", "error", err, "edition_id", id.String())
		}
	}

	return nil
}

// AdminGenerate triggers generation of a new digest edition by enqueuing the
// digest:generate Asynq task (§84, ADR-092). The task assembles the edition
// from platform analytics — no AI generation (purely metrics-driven).
// Returns "accepted" to indicate the task was enqueued (202 response).
func (s *Service) AdminGenerate(ctx context.Context, adminID, spaceID pgtype.UUID) (string, error) {
	// Reject a bogus space_id up front — otherwise the task enqueues
	// successfully and fails later at the digest_editions FK insert with
	// no admin-visible feedback (audit BUG-013). Runs before the cooldown
	// check so a 404 never burns the admin's rate-limit window.
	if spaceID.Valid && spaceID != (pgtype.UUID{}) {
		exists, err := s.store.SpaceExists(ctx, spaceID)
		if err != nil {
			return "", fmt.Errorf("digest: admin generate: check space: %w", err)
		}
		if !exists {
			return "", ErrSpaceNotFound
		}
	}

	// Per-admin cooldown (audit BUG-013): a manual generate fans out to a
	// platform-wide edition plus every space and enqueues mail work, so
	// repeated triggers are rate-limited with a SET NX lock (Rule 9
	// pattern). The window is tunable via
	// digest.admin_generate_cooldown_seconds (default 300s; 0 disables).
	// Fail-open on Valkey errors — the caller is an authenticated
	// digest.manage admin, and the lock guards against accidental repeats
	// rather than hostile abuse.
	var cooldownKey string
	if s.vk != nil && adminID.Valid {
		if cooldown := s.settings.GetIntOr(ctx, "digest.admin_generate_cooldown_seconds", 300); cooldown > 0 {
			cooldownKey = "jc:digest_admin_gen_lock:" + adminID.String()
			ok, err := s.vk.SetNX(ctx, cooldownKey, "1", time.Duration(cooldown)*time.Second).Result()
			if err != nil {
				slog.Warn("digest: admin generate cooldown check failed — allowing", "error", err)
			} else if !ok {
				return "", ErrGenerateCooldown
			}
		}
	}

	// An empty space_id payload triggers a full sweep — platform-wide
	// edition plus per-space fan-out; a concrete id scopes to that Space.
	// "manual" marks the run as admin-triggered so the worker skips the
	// cron leader lock + cadence gate — an explicit admin command must
	// never be silently swallowed (e.g. re-generating the same day as the
	// cron, or mid-month under a monthly cadence).
	payloadMap := map[string]string{"manual": "true"}
	if spaceID.Valid && spaceID != (pgtype.UUID{}) {
		payloadMap["space_id"] = spaceID.String()
	}

	payload, _ := json.Marshal(payloadMap)
	if err := s.enqueuer.Enqueue("digest:generate", payload); err != nil {
		if cooldownKey != "" {
			// Release the lock so the admin can retry a failed enqueue —
			// the cooldown guards completed triggers, not retries.
			_ = s.vk.Del(ctx, cooldownKey).Err()
		}
		return "", fmt.Errorf("digest: enqueue generate: %w", err)
	}

	return "accepted", nil
}

// AdminCancel cancels a draft or review edition before publication (§84
// lifecycle: cancelled is terminal). Published editions cannot be
// cancelled — they are already live. The draft lock is released so a fresh
// generation is not blocked by the abandoned edition.
func (s *Service) AdminCancel(ctx context.Context, id pgtype.UUID) error {
	cancelled := "cancelled"
	// Atomic draft/review precondition — a concurrent publish wins, the
	// UPDATE matches no rows, and the caller sees 404 (same as the prior
	// read-then-check shape, minus the TOCTOU).
	if _, err := s.store.UpdateEdition(ctx, id, UpdateEditionInput{
		Status:           &cancelled,
		ExpectedStatuses: []string{"draft", "review"},
	}); err != nil {
		return fmt.Errorf("digest: admin cancel: %w", err)
	}

	s.clearDraftLock(ctx, id)
	return nil
}

// AdminDelay pushes the auto-publish gate (scheduled_for) forward, extending
// the 1-hour admin review window (§84). Draft/review editions only.
func (s *Service) AdminDelay(ctx context.Context, id pgtype.UUID, until time.Time) error {
	if !until.After(time.Now()) {
		return ErrInvalidSchedule
	}

	ts := pgtype.Timestamptz{Time: until, Valid: true}
	// Atomic draft/review precondition (mirrors AdminCancel).
	if _, err := s.store.UpdateEdition(ctx, id, UpdateEditionInput{
		ScheduledFor:     &ts,
		ExpectedStatuses: []string{"draft", "review"},
	}); err != nil {
		return fmt.Errorf("digest: admin delay: %w", err)
	}

	return nil
}

// GenerateEdition is the digest:generate task processor (§84, ADR-092). It
// assembles a new digest edition from platform analytics (top threads, new
// members, upcoming events, featured story) and stores it in draft status
// for the admin review window. When ID is the zero UUID (cron mode),
// it iterates all active platforms. When spaceID is valid, the edition is
// scoped to that Space; otherwise it is platform-wide.
// // This method satisfies the worker.DigestProcessor interface. It is
// idempotent per (space_id, cadence, period) — enforced atomically in
// CreateEdition: a duplicate generate within the same period refreshes the
// pending draft/review edition rather than creating a second one, and a
// period that already shipped is skipped outright (a second published
// edition would re-mail the whole subscriber list).
// // Ref: japaconnect-engineering/sections/84-community-digest-widget.md.
func (s *Service) GenerateEdition(ctx context.Context, spaceID pgtype.UUID) error {
	return s.generateForPlatform(ctx, spaceID)
}

// generateForPlatform assembles and stores a single digest edition for one
// platform (and optionally one Space).
func (s *Service) generateForPlatform(ctx context.Context, spaceID pgtype.UUID) error {
	if !s.Enabled(ctx) {
		slog.Info("task:digest:generate: feature disabled, skipping")
		return nil
	}

	// §42: sections backed by feature-flagged content types are skipped
	// entirely — a disabled feature must not keep advertising its content
	// inside an edition (worker path → global flag state).
	gated := map[string]bool{}
	for _, ct := range features.GatedContentTypes(ctx, s.checker) {
		gated[ct] = true
	}

	// Generation windows/limits come from system_settings (Rule 3) so ops
	// can tune the digest without a deploy (audit DG-10).
	cfg := DigestGenConfig{ThreadsLimit: 5, MembersLimit: 10, EventsLimit: 5, RecentWindowDays: 7, StoryWindowDays: 30}
	if s.settings != nil {
		cfg.ThreadsLimit = s.settings.GetIntOr(ctx, "digest.top_threads_limit", cfg.ThreadsLimit)
		cfg.MembersLimit = s.settings.GetIntOr(ctx, "digest.new_members_limit", cfg.MembersLimit)
		cfg.EventsLimit = s.settings.GetIntOr(ctx, "digest.events_limit", cfg.EventsLimit)
		cfg.RecentWindowDays = s.settings.GetIntOr(ctx, "digest.recent_window_days", cfg.RecentWindowDays)
		cfg.StoryWindowDays = s.settings.GetIntOr(ctx, "digest.story_window_days", cfg.StoryWindowDays)
	}

	content, err := s.store.AssembleDigestContent(ctx, spaceID, gated, cfg)
	if err != nil {
		return fmt.Errorf("digest: generate: assemble content: %w", err)
	}

	// §84: cadence is configurable (weekly|monthly, weekly default) via
	// digest.cadence — the worker gates the monthly schedule; an
	// unrecognised value falls back to weekly.
	cadence := "weekly"
	if s.settings != nil {
		if c := s.settings.GetStringOr(ctx, "digest.cadence", "weekly"); c == "monthly" {
			cadence = "monthly"
		}
	}

	// §84: "A 1-hour review window opens after generation before
	// auto-publish." The edition enters 'review' on creation — the review
	// window IS the draft period per §84's lifecycle (a fresh edition is
	// never worked on before it exists). scheduled_for gates the
	// digest:auto_publish cron, which publishes draft/review editions once
	// scheduled_for <= now(). Admins can still publish early via
	// AdminPublish (which short-circuits the window).
	// Ref: japaconnect-engineering/sections/84-community-digest-widget.md
	editionID, err := s.store.CreateEdition(ctx, DigestEdition{
		SpaceID:      spaceID,
		Cadence:      cadence,
		Status:       "review",
		ScheduledFor: pgtype.Timestamptz{Time: time.Now().Add(1 * time.Hour), Valid: true},
		Content:      content,
		GeneratedBy:  "system",
	})
	if err != nil {
		// ErrNoRows = the period already shipped a published edition — a
		// duplicate generate must not create a second one (subscribers
		// would be re-mailed). Skip cleanly.
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Info("task:digest:generate: period already shipped, skipping", "space_id", spaceID.Valid)
			return nil
		}

		return fmt.Errorf("digest: generate: create edition: %w", err)
	}

	// Set the draft review lock so the admin review window is tracked (§84).
	s.setDraftLock(ctx, editionID)

	slog.Info("task:digest:generate: edition assembled", "edition_id", editionID, "space_id", spaceID.Valid)

	return nil
}

// AutoPublishDueEditions is the digest:auto_publish task processor (§84,
// ADR-092). It publishes every draft/review edition whose 1-hour admin review
// window has elapsed (scheduled_for <= now()), clears each edition's draft
// lock, and enqueues digest:send_email fire-and-forget per edition (Rule 8).
// // This method satisfies the worker.DigestProcessor interface. It is
// idempotent: the store UPDATE only matches rows still in draft/review, so a
// duplicate cron run publishes nothing and enqueues nothing.
// // Ref: japaconnect-engineering/sections/84-community-digest-widget.md.
func (s *Service) AutoPublishDueEditions(ctx context.Context) (int64, error) {
	published, err := s.store.AutoPublishDueEditions(ctx)
	if err != nil {
		return 0, fmt.Errorf("digest: auto-publish: %w", err)
	}

	for _, e := range published {
		// Clear the draft review lock (mirrors AdminPublish, §84).
		s.clearDraftLock(ctx, e.ID)

		// ADR-134: auto-published edition — same purge as AdminPublish.
		cdn.PurgePublicPaths(ctx, []string{"digest_edition:" + e.ID.String()}, "/digest/"+e.ID.String(), "/digest")

		// Per-Space editions never fan out to email (audit BUG-001) — the
		// §84 email channel delivers the platform-wide digest; space
		// editions live on the space widget only. Without this guard a
		// weekly run mailing up to 100 space editions would send every
		// subscriber ~101 near-identical emails.
		if e.SpaceID.Valid {
			continue
		}

		// Fire-and-forget: enqueue digest:send_email so subscribed members
		// receive the now-published edition. A failed enqueue is logged but
		// does not fail the sweep — the edition is already published and an
		// admin can re-trigger email from the panel.
		payload, _ := json.Marshal(map[string]string{
			"edition_id": e.ID.String(),
		})
		if err := s.enqueuer.Enqueue("digest:send_email", payload); err != nil {
			slog.Error("digest: auto-publish enqueue send_email failed", "error", err, "edition_id", e.ID.String())
		}
	}

	slog.Info("task:digest:auto_publish: complete", "published", len(published))

	return int64(len(published)), nil
}

// SendEditionEmail is the digest:send_email task processor (§84, ADR-092).
// It loads a published edition, renders its content into HTML, and sends it
// to all subscribers with digest_enabled=true via the ADR-015 marketing
// provider. One-click unsubscribe headers are generated per recipient
// (reusing §62 Newsletter unsubscribe token infrastructure). After
// dispatch, the edition's email_sent flag is stamped.
// // This method satisfies the worker.DigestProcessor interface.
// // Ref: japaconnect-engineering/sections/84-community-digest-widget.md.
func (s *Service) SendEditionEmail(ctx context.Context, editionID pgtype.UUID) error {
	if !editionID.Valid {
		return errors.New("digest: send_email: edition_id is required")
	}

	if !s.EmailEnabled(ctx) {
		slog.Info("task:digest:send_email: email disabled, skipping")
		return nil
	}

	if s.emailDispatcher == nil {
		slog.Warn("task:digest:send_email: no email dispatcher wired, skipping")
		return nil
	}

	edition, err := s.store.GetEdition(ctx, editionID)
	if err != nil {
		return fmt.Errorf("digest: send_email: load edition: %w", err)
	}

	// Per-Space editions are a web widget surface — email fan-out is
	// platform-wide only (audit BUG-001). A space-scoped task payload
	// (manual enqueue, agent tool) is a no-op here.
	if edition.SpaceID.Valid {
		slog.Info("task:digest:send_email: space-scoped edition, skipping", "edition_id", editionID)
		return nil
	}

	// cancelled is terminal — an admin scrapped the edition after the task
	// was enqueued; retrying can never succeed, so skip instead of burning
	// the retry budget (draft/review still error → edition may publish
	// before retries exhaust).
	if edition.Status == "cancelled" {
		slog.Info("task:digest:send_email: edition cancelled, skipping", "edition_id", editionID)
		return nil
	}

	if edition.Status != "published" {
		return fmt.Errorf("digest: send_email: edition %s is not published (status=%s)",
			editionID, edition.Status)
	}

	// Idempotent re-entry: a retry after a successful-but-unacked run (or a
	// duplicate enqueue that survived the Unique key) must not re-mail every
	// subscriber — email_sent is the delivery marker for the whole edition.
	if edition.EmailSent {
		slog.Info("task:digest:send_email: edition already mailed, skipping", "edition_id", editionID)
		return nil
	}

	baseURL := s.resolveBaseURL(ctx)
	// §14: resolve {{...}} placeholders before HTML render so outbound
	// email never contains raw literals.
	subject, htmlBody, textBody := s.renderEditionEmail(ctx, s.resolveContent(ctx, s.filterGatedContent(ctx, edition.Content)), baseURL, edition.Cadence)

	// Page recipients like newsletter:send (audit DG-11) — the full
	// digest-enabled list is never materialized at once.
	const pageSize = int32(500)
	sent, failed, total := 0, 0, 0

	for lastEmail := ""; ; {
		page, err := s.store.GetDigestSubscriberEmailsPage(ctx, lastEmail, pageSize)
		if err != nil {
			return fmt.Errorf("digest: send_email: list subscribers: %w", err)
		}

		if len(page) == 0 {
			break
		}

		lastEmail = page[len(page)-1]
		total += len(page)

		for _, recipient := range page {
			unsubURL, headers := s.unsubscribeLink(ctx, recipient, baseURL)
			body := htmlBody
			plain := textBody

			if unsubURL != "" {
				body = appendUnsubscribeLinkToHTML(body, unsubURL)
				if plain != "" {
					plain += "\n\nUnsubscribe: " + unsubURL + "\n"
				}
			}

			if _, err := s.emailDispatcher.Dispatch(ctx, email.EmailRequest{
				To:       recipient,
				Subject:  subject,
				Body:     body,
				TextBody: plain,
				IsHTML:   true,
				Category: "marketing",
				Headers:  headers,
			}); err != nil {
				slog.Warn("task:digest:send_email: send failed", "recipient", recipient, "error", err)

				failed++

				continue
			}

			sent++
		}

		if len(page) < int(pageSize) {
			break
		}
	}

	if total == 0 {
		slog.Info("task:digest:send_email: no subscribers, skipping")
		return nil
	}

	// Stamp email_sent only when at least one delivery succeeded — the admin
	// column must not claim delivery when every send failed (audit DG-04).
	if sent > 0 {
		if err := s.store.MarkEmailSent(ctx, editionID); err != nil {
			slog.Warn("task:digest:send_email: mark email_sent failed", "error", err)
		}
	} else {
		return fmt.Errorf("task:digest:send_email: all %d deliveries failed for edition %s", failed, editionID)
	}

	slog.Info("task:digest:send_email: complete", "edition_id", editionID, "subscribers", total, "sent", sent, "failed", failed)

	return nil
}

// resolveBaseURL returns the platform's site base URL from system_settings,
// falling back to the JC_SITE_URL env var (mirrors worker.resolveBaseURL).
func (s *Service) resolveBaseURL(ctx context.Context) string {
	if s.settings != nil {
		if v := s.settings.GetStringOr(ctx, "site.base_url", ""); v != "" {
			return v
		}
	}

	return os.Getenv("JC_SITE_URL")
}

// emailSubject resolves the site name for the digest email subject line.
// Reads general.site_name — the catalogued key (site.name was a stale key
// that admin edits never populated). The cadence adjective follows the
// edition so a monthly digest does not mail a "Weekly" subject.
func (s *Service) emailSubject(ctx context.Context, cadence string) string {
	label := "Weekly"
	if cadence == "monthly" {
		label = "Monthly"
	}

	return label + " Community Digest — " + s.siteName(ctx)
}

// siteName resolves the platform brand name: general.site_name setting,
// then the compiled brand default (mirrors emailSubject).
func (s *Service) siteName(ctx context.Context) string {
	if s.settings != nil {
		if v := s.settings.GetStringOr(ctx, "general.site_name", ""); v != "" {
			return v
		}
	}

	return brand.Get()
}

// unsubscribeLink generates a per-recipient one-click unsubscribe URL + the
// List-Unsubscribe SMTP headers (§62 compliance, ADR-080 §4). Returns
// ("", nil) if the subscriber cannot be resolved (best-effort).
func (s *Service) unsubscribeLink(ctx context.Context, recipient, baseURL string) (string, map[string]string) {
	base := baseURL
	if base == "" {
		base = os.Getenv("JC_SITE_URL")
	}
	if base == "" {
		// No base URL — emit no link/header at all rather than a relative
		// List-Unsubscribe URI (invalid per RFC 2369, worse than absent).
		slog.Warn("task:digest:send_email: no base URL for unsubscribe link — sending without it")
		return "", nil
	}

	token, err := s.store.CreateUnsubscribeTokenForEmail(ctx, recipient)
	if err != nil {
		slog.Warn("task:digest:send_email: unsubscribe token failed", "recipient", recipient, "error", err)
		return "", nil
	}

	if token == "" {
		return "", nil
	}

	// The visible footer link is the human-facing frontend page; the
	// List-Unsubscribe header URI is the API endpoint so RFC 8058
	// one-click POSTs from mail clients land on the machine route
	// (mirrors worker.newsletterUnsubscribeLink — §62 Compliance).
	url := strings.TrimRight(base, "/") + "/unsubscribe?token=" + token

	headerURL := url
	if apiBase := digestAPIBase(base); apiBase != "" {
		headerURL = apiBase + "/newsletter/unsubscribe?token=" + token
	}

	headers := map[string]string{
		"List-Unsubscribe":      "<" + headerURL + ">",
		"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
	}

	return url, headers
}

// digestAPIBase resolves the public API routes base (origin + "/api/v1")
// for URLs that must reach the API server directly (the List-Unsubscribe
// header URI): JC_API_PUBLIC_URL first, then site base — mirrors
// worker.newsletterAPIBase.
func digestAPIBase(siteBase string) string {
	if v := os.Getenv("JC_API_PUBLIC_URL"); v != "" {
		return strings.TrimRight(v, "/") + "/api/v1"
	}

	if siteBase == "" {
		return ""
	}

	return strings.TrimRight(siteBase, "/") + "/api/v1"
}

// resolveLogoURL resolves the absolute dark-on-light horizontal wordmark
// rendered as {{.LogoURL}} in the white digest email header. Empty when no
// base URL resolves — the shell guards with {{if .LogoURL}}.
// // Ref: conventions/system-settings-catalog.md (appearance.email_logo_url*).
func (s *Service) resolveLogoURL(ctx context.Context, baseURL string) string {
	return s.resolveLogoVariant(ctx, baseURL,
		[]string{"appearance.email_logo_url", "appearance.logo_url"},
		"/logos/japa-logo-d.png")
}

// resolveLogoDarkURL resolves the white horizontal wordmark rendered as
// {{.LogoDarkURL}} on the digest email's dark footer surface.
func (s *Service) resolveLogoDarkURL(ctx context.Context, baseURL string) string {
	return s.resolveLogoVariant(ctx, baseURL,
		[]string{"appearance.email_logo_url_dark", "appearance.logo_url_dark"},
		"/logos/japa-logo-w.png")
}

func (s *Service) resolveLogoVariant(ctx context.Context, baseURL string, keys []string, fallbackPath string) string {
	var lookup email.SettingLookupFunc
	if s.settings != nil {
		lookup = func(ctx context.Context, key string) (string, bool) {
			v := s.settings.GetStringOr(ctx, key, "")
			return v, v != ""
		}
	}

	return email.ResolveLogoVariant(ctx, baseURL, keys, fallbackPath, lookup)
}

// resolvePostalAddress reads the operator-configured sender postal
// address rendered as {{.PostalAddress}} in the edition footer
// (CAN-SPAM/CASL commercial-mail requirement). Empty when unset — the
// template guards with {{if .PostalAddress}}.
func (s *Service) resolvePostalAddress(ctx context.Context) string {
	if s.settings == nil {
		return ""
	}

	return s.settings.GetStringOr(ctx, "appearance.email_postal_address", "")
}

// renderEditionEmail renders the edition content into subject + body.
// The §84 section HTML goes through the seeded `community_digest`
// email_templates row ({{.DigestContent}}) so the branded shell — logo
// header, footer — wraps it and admin body/subject edits take effect
// without a deploy (ADR-055). The inline branded shell is the fallback
// when the row is missing/inactive, has no html_body, or fails to render.
func (s *Service) renderEditionEmail(ctx context.Context, content []byte, baseURL, cadence string) (string, string, string) {
	siteName := s.siteName(ctx)
	subject := s.emailSubject(ctx, cadence)
	inner := renderDigestEmail(content, baseURL)
	logoURL := s.resolveLogoURL(ctx, baseURL)
	logoDarkURL := s.resolveLogoDarkURL(ctx, baseURL)

	if tmpl, err := s.store.GetEmailTemplateBySlug(ctx, "community_digest"); err == nil && tmpl.HtmlBody != "" {
		// CadenceLabel feeds the seeded subject template so a monthly edition
		// does not mail a "Weekly" subject line when the DB subject wins.
		cadenceLabel := "Weekly"
		if cadence == "monthly" {
			cadenceLabel = "Monthly"
		}

		data := map[string]any{
			"SiteName":      siteName,
			"DigestContent": template.HTML(inner),
			"SiteURL":       baseURL,
			"SupportURL":    strings.TrimRight(baseURL, "/") + "/contact",
			"LogoURL":       logoURL,
			"LogoDarkURL":   logoDarkURL,
			"CadenceLabel":  cadenceLabel,
			"PostalAddress": s.resolvePostalAddress(ctx),
		}

		if t, err := template.New("community_digest").Parse(tmpl.HtmlBody); err == nil {
			var out strings.Builder
			if err := t.Execute(&out, data); err == nil {
				// The DB subject wins over the default when it renders
				// non-empty — subjects are plain text so render with
				// text/template (html/template entity-escapes).
				if tmpl.Subject != "" {
					if st, serr := texttemplate.New("subject").Parse(tmpl.Subject); serr == nil {
						var sb strings.Builder
						if st.Execute(&sb, data) == nil && sb.String() != "" {
							subject = sb.String()
						}
					}
				}

				// Prefer the template's authored plain-text alternative
				// over the HTML-derived one (ADR-055).
				plain := ""

				if tmpl.PlainTextBody != "" {
					if pt, perr := texttemplate.New("plain").Parse(tmpl.PlainTextBody); perr == nil {
						var pb strings.Builder
						if pt.Execute(&pb, data) == nil {
							plain = pb.String()
						}
					}
				}

				return subject, out.String(), plain
			}
		}

		slog.Warn("task:digest:send_email: community_digest template render failed — using inline shell")
	}

	return subject, digestEmailShell(inner, siteName, logoURL, logoDarkURL, baseURL), ""
}

// digestEmailShell is the inline branded fallback shell for the community
// digest email — the shared transactional shell so a missing/inactive row
// does not degrade branding. innerHTML is system-generated and escaped by
// renderDigestEmail before this point.
func digestEmailShell(innerHTML, siteName, logoURL, logoDarkURL, baseURL string) string {
	body, err := email.RenderBrandedShell(template.HTML(innerHTML), email.ShellOptions{
		SiteName:    siteName,
		SiteURL:     baseURL,
		SupportURL:  strings.TrimRight(baseURL, "/") + "/contact",
		LogoURL:     logoURL,
		LogoDarkURL: logoDarkURL,
		Title:       "Weekly Community Digest",
		Badge:       "Digest",
	})
	if err != nil {
		return innerHTML
	}

	return body
}

// renderDigestEmail renders the edition content JSON into an HTML email
// body using html/template for XSS safety. The template mirrors the v1
// HandleNewsletterDigest layout (§62).
func renderDigestEmail(content []byte, baseURL string) string {
	var c DigestContent
	_ = json.Unmarshal(content, &c)

	// Poll URLs are admin-editable (PATCH /admin/digest/:id). Normalize to
	// an absolute href before render: same-origin paths get the site
	// BaseURL; absolute https:// links pass through; anything else
	// (javascript:, bare http:, malformed) is dropped so the question
	// still renders without a broken/unsafe link (audit BUG-008 parity).
	if c.Poll != nil {
		switch {
		case strings.HasPrefix(c.Poll.URL, "/"):
			c.Poll.URL = baseURL + c.Poll.URL
		case strings.HasPrefix(c.Poll.URL, "https://"):
			// keep verbatim
		default:
			c.Poll.URL = ""
		}
	}

	const tmpl = `<div style="font-family: sans-serif; max-width: 600px; margin: 0 auto;">
{{if .TopThreads}}<h3>Top Threads</h3><ul>{{range .TopThreads}}<li><a href="{{$.BaseURL}}/thread/{{.Slug}}">{{.Title}}</a></li>{{end}}</ul>{{end}}
{{if .NewMembers}}<h3>New Members</h3><ul>{{range .NewMembers}}<li>{{if .DisplayName}}{{.DisplayName}}{{else}}{{.Username}}{{end}}</li>{{end}}</ul>{{end}}
{{if .UpcomingEvents}}<h3>Upcoming Events</h3><ul>{{range .UpcomingEvents}}<li><a href="{{$.BaseURL}}/content/{{.Slug}}">{{.Title}}</a></li>{{end}}</ul>{{end}}
{{if .FeaturedStory}}<h3>Featured Story</h3><p><a href="{{$.BaseURL}}/story/{{.FeaturedStory.Slug}}">{{.FeaturedStory.Title}}</a></p>{{end}}
{{if .Poll}}<h3>Community Poll</h3><p>{{if .Poll.URL}}<a href="{{.Poll.URL}}">{{.Poll.Question}}</a>{{else}}{{.Poll.Question}}{{end}}</p>{{end}}
</div>`

	t, err := template.New("digest").Parse(tmpl)
	if err != nil {
		return "<div style=\"font-family: sans-serif;\"><h2>Weekly Community Digest</h2></div>"
	}

	data := struct {
		BaseURL string
		DigestContent
	}{BaseURL: baseURL, DigestContent: c}

	var body strings.Builder
	_ = t.Execute(&body, data)

	return body.String()
}

// appendUnsubscribeLinkToHTML appends a visible unsubscribe link to the
// email body before </body> (or at the end). Mirrors worker.appendUnsubscribeLink.
func appendUnsubscribeLinkToHTML(htmlBody, unsubURL string) string {
	footer := fmt.Sprintf(`<p style="margin-top: 24px; font-size: 12px; color: #888;"><a href="%s">Unsubscribe</a></p>`, unsubURL)
	if strings.Contains(htmlBody, "</body>") {
		return strings.Replace(htmlBody, "</body>", footer+"</body>", 1)
	}

	return htmlBody + footer
}

// setDraftLock sets jc:digest_draft:{edition_id} with a 2h TTL
// marking the edition as pending admin review (§84, valkey-keys-catalog.md).
func (s *Service) setDraftLock(ctx context.Context, editionID pgtype.UUID) {
	if s.vk == nil || !editionID.Valid {
		return
	}

	key := "jc:digest_draft:" + editionID.String()
	if err := s.vk.Set(ctx, key, "1", digestDraftKeyTTL).Err(); err != nil {
		slog.Error("digest: set draft lock", "error", err, "key", key)
	}
}

// clearDraftLock removes the jc:digest_draft key on publish or cancel.
func (s *Service) clearDraftLock(ctx context.Context, editionID pgtype.UUID) {
	if s.vk == nil || !editionID.Valid {
		return
	}

	key := "jc:digest_draft:" + editionID.String()
	if err := s.vk.Del(ctx, key).Err(); err != nil {
		slog.Error("digest: clear draft lock", "error", err, "key", key)
	}
}

// editionToDTO converts a DigestEdition to a DigestEditionDTO.
func editionToDTO(e DigestEdition) DigestEditionDTO {
	dto := DigestEditionDTO{
		ID:        e.ID.String(),
		Cadence:   e.Cadence,
		Status:    e.Status,
		EmailSent: e.EmailSent,
		CreatedAt: formatTs(e.CreatedAt),
	}
	if e.SpaceID.Valid {
		dto.SpaceID = e.SpaceID.String()
		dto.SpaceName = e.SpaceName
		dto.SpaceSlug = e.SpaceSlug
	}

	dto.ScheduledFor = formatTs(e.ScheduledFor)
	dto.PublishedAt = formatTs(e.PublishedAt)

	if e.GeneratedBy != "" {
		dto.GeneratedBy = e.GeneratedBy
	}

	if e.ReviewedBy.Valid {
		dto.ReviewedBy = e.ReviewedBy.String()
		dto.ReviewerName = e.ReviewerName
	}

	return dto
}

// editionToPublicDTO converts a DigestEdition to the slim public DTO —
// operational fields (reviewed_by, generated_by, email_sent,
// scheduled_for) are intentionally dropped on public routes.
func editionToPublicDTO(e DigestEdition) PublicEditionDetailDTO {
	dto := PublicEditionDetailDTO{
		ID:        e.ID.String(),
		Cadence:   e.Cadence,
		Status:    e.Status,
		CreatedAt: formatTs(e.CreatedAt),
	}
	if e.SpaceID.Valid {
		dto.SpaceID = e.SpaceID.String()
	}

	dto.PublishedAt = formatTs(e.PublishedAt)

	if len(e.Content) > 0 {
		dto.Content = json.RawMessage(NormalizeContent(e.Content))
	}

	return dto
}

// editionToDetailDTO converts a DigestEdition to a DigestEditionDetailDTO.
func editionToDetailDTO(e DigestEdition) DigestEditionDetailDTO {
	dto := DigestEditionDetailDTO{
		DigestEditionDTO: editionToDTO(e),
	}
	if len(e.Content) > 0 {
		// §84: emit the canonical section keys (events/story) even for rows
		// persisted with the legacy upcoming_events/featured_story spellings.
		dto.Content = json.RawMessage(NormalizeContent(e.Content))
	}

	return dto
}

// formatTs renders a pgtype.Timestamptz as RFC 3339 UTC, or "" if NULL.
func formatTs(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}

	return t.Time.UTC().Format(time.RFC3339)
}
