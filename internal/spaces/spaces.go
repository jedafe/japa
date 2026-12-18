// Package spaces implements the Geo-First Space System for JapaConnect
// (Section 05).
// // Spaces are the primary organizational unit for content. They form a
// hierarchy: country -> state -> city, with custom spaces for non-geo
// communities. Each space has five permission axes (visibility, posting,
// replying, commenting, joining) that control who can do what. Seven
// default permission presets are seeded and admin-editable.
// // Space types (Country, City, University, Community) optionally link to
// custom field groups from Section 06 for type-specific fields.
package spaces

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/valkey"
	"github.com/jedafe/japa/internal/wallet"
	"github.com/jedafe/japa/internal/worker"
	valkeycompat "github.com/valkey-io/valkey-go/valkeycompat"
)

// Space hierarchy levels. Country is the root, state and city nest under
// it, custom covers member-created communities (clubs, education spaces),
// university marks platform-seeded universities (§05 amendment — education
// type, primary like geo), and global is for spaces not tied to any geo
// location at all.
const (
	LevelCountry    = "country"
	LevelState      = "state"
	LevelCity       = "city"
	LevelCustom     = "custom"
	LevelUniversity = "university"
	LevelGlobal     = "global"
)

// Visibility axis values. Public spaces are listed to everyone, members
// spaces only to logged-in members, and private spaces only to invited
// members.
const (
	VisibilityPublic  = "public"
	VisibilityMembers = "members"
	VisibilityPrivate = "private"
)

// Permission axis values shared by the posting, replying, and commenting
// axes. They describe the minimum role required to perform the action.
const (
	PermOpen       = "open"
	PermMembers    = "members"
	PermVerified   = "verified"
	PermModerators = "moderators"
	PermAdmins     = "admins"
)

// Joining axis values. Open lets anyone join immediately, request requires
// moderator approval, and invite means only invited users can join.
const (
	JoiningOpen    = "open"
	JoiningRequest = "request"
	JoiningInvite  = "invite"
)

// Space lifecycle status values.
const (
	StatusActive   = "active"
	StatusArchived = "archived"
	StatusDraft    = "draft"
)

// SpacePermAxes holds the five permission axes for a space. Each axis is
// a text value enforced by the permission-checking logic. A space moderator
// can override individual axes without changing the preset label.
type SpacePermAxes struct {
	Visibility string
	Posting    string
	Replying   string
	Commenting string
	Joining    string
}

// validLevels is the set of recognized space hierarchy levels.
var validLevels = map[string]bool{
	LevelCountry: true, LevelState: true, LevelCity: true, LevelCustom: true, LevelUniversity: true, LevelGlobal: true,
}

// IsValidLevel returns true if the given string is a recognized space level.
func IsValidLevel(level string) bool {
	return validLevels[level]
}

// validVisibility is the set of recognized visibility axis values.
var validVisibility = map[string]bool{
	VisibilityPublic: true, VisibilityMembers: true, VisibilityPrivate: true,
}

// validPostingPerm is the set of recognized posting, replying, and
// commenting axis values.
var validPostingPerm = map[string]bool{
	PermOpen: true, PermMembers: true, PermVerified: true,
	PermModerators: true, PermAdmins: true,
}

// validJoiningPerm is the set of recognized joining axis values.
var validJoiningPerm = map[string]bool{
	JoiningOpen: true, JoiningRequest: true, JoiningInvite: true,
}

// ValidPermissionAxes returns true if all five axis values are recognized.
// Posting, replying, and commenting share the same value set.
func ValidPermissionAxes(a SpacePermAxes) bool {
	return validVisibility[a.Visibility] &&
		validPostingPerm[a.Posting] &&
		validPostingPerm[a.Replying] &&
		validPostingPerm[a.Commenting] &&
		validJoiningPerm[a.Joining]
}

// primaryLevels are the platform-seeded space levels — the geo hierarchy
// (country/state/city), universities, and the global space. They are the
// platform's public squares: fully open engagement by default. LevelCustom
// is deliberately excluded — it marks member-created spaces.
var primaryLevels = map[string]bool{
	LevelCountry: true, LevelState: true, LevelCity: true,
	LevelUniversity: true, LevelGlobal: true,
}

// IsPrimaryLevel returns true if the level is a platform-seeded primary
// space level (geo or university — never member-created custom).
func IsPrimaryLevel(level string) bool {
	return primaryLevels[level]
}

// DefaultPermAxes returns the default permission axes applied to a new
// member-created space when no preset is specified: public visibility,
// members-only posting, open replying/commenting, and open joining.
// Engagement (comment/reply, plus reactions and shares which are not
// space-gated) is open by default — see the §05 open-by-default engagement
// amendment.
func DefaultPermAxes() SpacePermAxes {
	return SpacePermAxes{
		Visibility: VisibilityPublic,
		Posting:    PermMembers,
		Replying:   PermOpen,
		Commenting: PermOpen,
		Joining:    JoiningOpen,
	}
}

// PrimaryPermAxes returns the default permission axes for primary
// (geo/university/global) spaces: fully open posting, replying, commenting,
// and joining — anyone may participate without joining first.
func PrimaryPermAxes() SpacePermAxes {
	return SpacePermAxes{
		Visibility: VisibilityPublic,
		Posting:    PermOpen,
		Replying:   PermOpen,
		Commenting: PermOpen,
		Joining:    JoiningOpen,
	}
}

// DefaultPermAxesForLevel returns PrimaryPermAxes for platform-seeded
// primary levels (geo/university/global) and DefaultPermAxes for
// member-created (custom) spaces.
func DefaultPermAxesForLevel(level string) SpacePermAxes {
	if IsPrimaryLevel(level) {
		return PrimaryPermAxes()
	}

	return DefaultPermAxes()
}

// ErrWikiOnlySpace rejects writes into a space whose type is wiki-only
// (§80 Wiki-Only Space Types & Attractions — a wiki-only space has no
// community surface). The WikiOnlySpace marker method lets consumers in
// other packages detect it via errors.As without importing this package.
var ErrWikiOnlySpace = wikiOnlySpaceError{errors.New("wiki_only_space")}

type wikiOnlySpaceError struct{ error }

func (wikiOnlySpaceError) WikiOnlySpace() bool { return true }

// WikiOnlyPermAxes returns the forced axes for wiki-only space types:
// public visibility, admin-only write surface, invite-only join (§80).
func WikiOnlyPermAxes() SpacePermAxes {
	return SpacePermAxes{
		Visibility: VisibilityPublic,
		Posting:    PermAdmins,
		Replying:   PermAdmins,
		Commenting: PermAdmins,
		Joining:    JoiningInvite,
	}
}

// IsWikiOnlyType reports whether the given space type is wiki-only.
// Fails closed — a lookup error must not convert a community space into
// a wiki-only one.
func (s *Service) IsWikiOnlyType(ctx context.Context, spaceTypeID pgtype.UUID) bool {
	if !spaceTypeID.Valid {
		return false
	}

	st, err := s.read.GetSpaceTypeByID(ctx, spaceTypeID)
	if err != nil {
		return false
	}

	return st.WikiOnly
}

// coerceWikiOnlyAxes forces the wiki-only axes onto create params when the
// target space type is wiki-only (§80). Applied in the service layer so
// every write path — HTTP create, seeders, imports — produces a space with
// no community surface.
func (s *Service) coerceWikiOnlyAxes(ctx context.Context, params *gen.CreateSpaceParams) {
	if !s.IsWikiOnlyType(ctx, params.SpaceTypeID) {
		return
	}

	axes := WikiOnlyPermAxes()
	params.Visibility = axes.Visibility
	params.PostingPerm = axes.Posting
	params.ReplyingPerm = axes.Replying
	params.CommentingPerm = axes.Commenting
	params.JoiningPerm = axes.Joining
}

// VerificationTypeOfficial is the §07 space badge stamped on platform-run
// primary spaces at creation (001236) — 'official' is the space-scope
// taxonomy seed for platform-operated spaces.
const VerificationTypeOfficial = "official"

// coercePrimaryVerification stamps verified+verification_type='official' on
// primary levels (§07/001236) — geo (country/state/city/global) and
// university spaces are platform-run and born verified. Member-created
// custom spaces arrive unverified; their owner files a verification_request
// for the badge. The CreateSpace INSERT enforces the same invariant for
// callers that bypass the service (CreateCity tx, intelligence promoter);
// this keeps params consistent for service-internal reads.
func (s *Service) coercePrimaryVerification(params *gen.CreateSpaceParams) {
	if !IsPrimaryLevel(params.Level) {
		return
	}

	params.Verified = true
	vtype := VerificationTypeOfficial
	params.VerificationType = &vtype
}

// sourceManager creates canonical intel_sources rows for entity profiles
// (v2 source directory, Task 5).
type sourceManager interface {
	CreateSourceFromEntity(ctx context.Context, entityID, userID pgtype.UUID, entityType, name, slug, sourceURL, category string) (gen.IntelSource, error)
}

// spaceSettingsReader is the subset of config.Settings used by the space service.
type spaceSettingsReader interface {
	GetSettingBool(ctx context.Context, key string) (bool, error)
	// GetStringOr resolves hot-reloadable string settings (e.g.
	// i18n.default_language for RAG indexing language selection).
	GetStringOr(ctx context.Context, key, fallback string) string
}

// Service provides space operations with reader/writer pool separation.
// Reads go through the reader pool; writes go through the writer pool.
// This follows the same pattern as the existing db.DB struct.
type Service struct {
	read     *gen.Queries
	write    *gen.Queries
	db       *db.DB
	enqueuer spaceEnqueuer
	vk       valkeycompat.Cmdable // nil disables caching (tests/development)
	activity wallet.ActivityEmitter
	sources  sourceManager
	siteURL  string
	settings spaceSettingsReader
	// ragIndexer embeds spaces into content_embeddings on creation
	// (§69/ADR-069 BUG-001). Service-level so every write path — REST
	// handlers, the governed agent lane, future callers — shares the one
	// implementation instead of each path remembering to index. nil disables.
	ragIndexer RAGEntityIndexer
	// followInv invalidates jc:is_following keys for every follower of a
	// deleted space (wired to follows.Service.InvalidateEntityFollowers).
	followInv func(ctx context.Context, entityType string, entityID pgtype.UUID)
	// anchorDrop drops /thread anchors bound to this space — its wiki pages'
	// threads and any content threads filed under it — when the space
	// leaves public/active. Wired to comments.Service.DropAnchorsForSpace.
	anchorDrop func(ctx context.Context, spaceID pgtype.UUID) error
	// groupProvision mints (or revives) the space's fediverse Group actor —
	// §126: member-created public spaces federate by default. Wired to
	// federation.ProvisionGroupActor behind feature.federation; a no-op
	// error for ineligible spaces makes the call site unconditional.
	groupProvision func(ctx context.Context, spaceID pgtype.UUID) error
	// webhooks fans space.verified / space.unverified events out to
	// subscribed endpoints (Section 12). Optional — nil-safe.
	webhooks spaceWebhookEmitter
}

// SetValkey wires the Valkey client for mute SET cache invalidation
// (Section 52 / VALKEY-001, BUG-003: platform-scoped). Key:
// jc:muted_spaces:{}:{user_id}.
func (s *Service) SetValkey(vk valkeycompat.Cmdable) { s.vk = vk }

// SetFollowCacheInvalidator wires the follows service's entity-follower cache
// invalidation so space deletes flush stale jc:is_following keys on every
// path (space routes, universities, admin force-delete) — not just handlers
// that happen to hold a follows dep (BUG-009).
func (s *Service) SetFollowCacheInvalidator(fn func(ctx context.Context, entityType string, entityID pgtype.UUID)) {
	s.followInv = fn
}

// SetThreadAnchorSpaceDropper wires the wiki-page thread-anchor dropper so
// public /thread pages die with the space's publicness (unified-discussion
// spec — the mint query only admits public, active spaces).
func (s *Service) SetThreadAnchorSpaceDropper(d func(ctx context.Context, spaceID pgtype.UUID) error) {
	s.anchorDrop = d
}

// dropThreadAnchorsIfClosed drops the /thread pages bound to this space —
// its wiki pages' threads and content threads filed under it — when the
// space is no longer public+active. A public thread would keep serving the
// entity's title and excerpt after the space itself closed. Idempotent;
// threads re-mint lazily when the space reopens.
func (s *Service) dropThreadAnchorsIfClosed(ctx context.Context, spaceID pgtype.UUID) {
	if s.anchorDrop == nil {
		return
	}
	row, err := s.read.GetSpaceByID(ctx, spaceID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		slog.Warn("spaces: thread-anchor gate check failed",
			"space_id", spaceID.String(), "error", err)
		return
	}
	// ErrNoRows means the space is gone (DeleteSpace soft-deletes before
	// this runs) — closed for anchor purposes. A space that never existed
	// has no anchors, so the drop is a harmless no-op.
	if err == nil && row.Visibility == "public" && row.Status == StatusActive {
		return
	}
	if err := s.anchorDrop(ctx, spaceID); err != nil {
		slog.Warn("spaces: thread-anchor drop failed",
			"space_id", spaceID.String(), "error", err)
	}
}

// SetGroupProvisioner wires the §126 Group-actor provisioner called when a
// member-created space enters the public/active envelope — creation, a
// private→public flip, or clearing federate_opt_out. Soft-fail: a
// provisioning error must never break the space write that triggered it.
func (s *Service) SetGroupProvisioner(fn func(ctx context.Context, spaceID pgtype.UUID) error) {
	s.groupProvision = fn
}

// spaceWebhookEmitter fans space.* events out to subscribed webhook
// endpoints (fire-and-forget, Section 12).
type spaceWebhookEmitter interface {
	EmitEvent(ctx context.Context, eventType string, payload any)
}

// SetWebhookEmitter injects the Section 12 event fan-out for space.verified /
// space.unverified. Nil-safe — a nil emitter disables delivery.
func (s *Service) SetWebhookEmitter(w spaceWebhookEmitter) { s.webhooks = w }

// emitWebhook fires a space.* event fire-and-forget (Rule 8). Errors are
// logged inside the emitter, never returned to the caller.
func (s *Service) emitWebhook(ctx context.Context, eventType string, payload any) {
	if s.webhooks == nil {
		return
	}
	s.webhooks.EmitEvent(ctx, eventType, payload)
}

// maybeProvisionGroupActor asks the federation service to mint/revive the
// space's Group actor. The provisioner's own GetSpaceForGroupActor gate
// re-checks the full eligibility envelope, so callers only pre-check the
// cheap public/level predicates. Errors log-and-continue (§126).
func (s *Service) maybeProvisionGroupActor(ctx context.Context, spaceID pgtype.UUID) {
	if s.groupProvision == nil {
		return
	}
	if err := s.groupProvision(ctx, spaceID); err != nil {
		slog.Warn("spaces: group actor auto-provision failed",
			"space_id", spaceID.String(), "error", err)
	}
}

// SetSourceManager links the space service to the canonical source registry
// (v2 source directory, Task 5).
func (s *Service) SetSourceManager(m sourceManager) { s.sources = m }

// SetSiteURL injects the public site base URL used to build canonical entity
// source URLs. Must never be derived from the request Host (CWE-601).
func (s *Service) SetSiteURL(u string) { s.siteURL = strings.TrimRight(u, "/") }

// SetSettings injects the system settings reader used for source auto-creation
// gates (v2 source directory, Task 5).
func (s *Service) SetSettings(r spaceSettingsReader) { s.settings = r }

// SetActivityEmitter injects the wallet activity emitter used to record
// space.joined events so §64 badge/challenge triggers (e.g. space_explorer)
// can fire. Optional — nil-safe.
func (s *Service) SetActivityEmitter(e wallet.ActivityEmitter) { s.activity = e }

// emitActivity records a wallet activity event and enqueues its processing.
// Fire-and-forget (Rule 8): failures are logged, never propagated. A
// duplicate reference hits ON CONFLICT DO NOTHING and returns ErrNoRows —
// treated as "already recorded" so leave/rejoin cycles cannot farm the
// activity count.
func (s *Service) emitActivity(ctx context.Context, userID pgtype.UUID, key, reference string, payload map[string]interface{}) {
	if s.activity == nil || !userID.Valid {
		return
	}

	event, err := s.activity.EmitActivityEvent(ctx, userID, wallet.EmitActivityEventInput{
		ActivityKey: key,
		Reference:   reference,
		Payload:     payload,
	})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("spaces: emit activity event failed", "activity_key", key, "error", err)
		}

		return
	}

	if err := s.activity.EnqueueProcessActivityEvent(ctx, event.ID); err != nil {
		slog.Warn("spaces: enqueue activity event failed", "activity_key", key, "error", err)
	}
}

// invalidateMutedSpacesCache deletes the platform-scoped muted-spaces SET cache
// for the user. Called after mute/unmute so the next read refetches from the
// DB.
func (s *Service) invalidateMutedSpacesCache(ctx context.Context, userID pgtype.UUID) {
	if s.vk == nil {
		return
	}

	key := valkey.MustKey("muted_spaces:%s", userID.String())
	if err := s.vk.Del(ctx, key).Err(); err != nil {
		slog.Warn("invalidate muted_spaces cache", "error", err)
	}
}

// spaceEnqueuer is the subset of worker.Enqueuer that spaces needs.
type spaceEnqueuer interface {
	Enqueue(taskType string, payload []byte, opts ...interface{}) error
}

// SetEnqueuer injects the Asynq enqueuer for async space tasks.
func (s *Service) SetEnqueuer(e spaceEnqueuer) {
	s.enqueuer = e
}

// EnqueueAutoPopulate enqueues the space:auto_populate task if an enqueuer
// is wired. Best-effort — logs errors but never fails the caller.
func (s *Service) EnqueueAutoPopulate(ctx context.Context, spaceID pgtype.UUID) {
	if s.enqueuer == nil {
		return
	}

	payload, _ := json.Marshal(map[string]string{
		"version":  "1",
		"space_id": spaceID.String(),
	})
	if err := s.enqueuer.Enqueue(worker.TypeSpaceAutoPopulate, payload); err != nil {
		slog.Warn("spaces: failed to enqueue auto_populate", "space_id", spaceID.String(), "error", err)
	}
}

// EnqueueWikiSeedAttractions enqueues the wiki:seed_attractions bulk-seed
// task for a geo parent (§80 attractions amendment). Best-effort — logs
// errors but never fails the caller.
func (s *Service) EnqueueWikiSeedAttractions(ctx context.Context, parentSpaceID pgtype.UUID, limit int, dryRun bool) {
	if s.enqueuer == nil {
		return
	}

	payload, _ := json.Marshal(map[string]any{
		"parent_space_id": parentSpaceID.String(),
		"limit":           limit,
		"dry_run":         dryRun,
	})
	if err := s.enqueuer.Enqueue(worker.TypeWikiSeedAttractions, payload); err != nil {
		slog.Warn("spaces: failed to enqueue wiki:seed_attractions", "parent_space_id", parentSpaceID.String(), "error", err)
	}
}

// EnqueueSearchIndex enqueues a search:index_entity task to sync the space to
// the Meilisearch index (BL-004). operation is "index" (create/update) or
// "delete". Best-effort — logs errors but never fails the caller.
func (s *Service) EnqueueSearchIndex(ctx context.Context, spaceID pgtype.UUID, operation string) {
	if s.enqueuer == nil {
		return
	}

	payload, _ := json.Marshal(map[string]string{
		"entity_id":   spaceID.String(),
		"entity_type": "space",

		"operation": operation,
	})
	if err := s.enqueuer.Enqueue(worker.TypeSearchIndexSync, payload); err != nil {
		slog.Warn("spaces: failed to enqueue search:index_entity", "space_id", spaceID.String(), "operation", operation, "error", err)
	}
}

// enqueueVerifyEmail notifies the space owner of a badge grant/revocation
// via an email:send task — the §07 parity of org_verification_granted and
// users' verification_granted / verification_revoked emails. Ownerless
// spaces (platform-run geo/university primaries carry no 'owner' member)
// skip silently. Best-effort — the badge state change is already persisted,
// so failures only log.
func (s *Service) enqueueVerifyEmail(ctx context.Context, spaceID pgtype.UUID, spaceName, spaceSlug, kind, subject, body string) {
	if s.enqueuer == nil {
		return
	}

	ownerID, err := s.read.GetSpaceOwnerID(ctx, spaceID)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("spaces: fetch owner for verification notify", "space_id", spaceID.String(), "error", err)
		}
		return
	}

	email, err := s.read.GetUserEmailByID(ctx, ownerID)
	if err != nil || email == "" {
		slog.Warn("spaces: fetch owner email for verification notify",
			"space_id", spaceID.String(), "error", err)
		return
	}
	ownerName := ""
	if u, uerr := s.read.GetUserByID(ctx, ownerID); uerr == nil {
		ownerName = u.Username
	}

	// ADR-055: template_slug routes through the DB-template chain; subject/
	// body remain the caller-body fallback when the template row is
	// missing/inactive. kind matches the seeded slug.
	actionURL, supportURL := "", ""
	if s.siteURL != "" && spaceSlug != "" {
		actionURL = s.siteURL + "/spaces/" + spaceSlug
	}
	if s.siteURL != "" {
		supportURL = s.siteURL + "/contact"
	}

	payload, err := json.Marshal(map[string]any{
		"to":            email,
		"subject":       subject,
		"body":          body,
		"type":          kind,
		"template_slug": kind,
		"template_data": map[string]any{
			"user_name":   ownerName,
			"space_name":  spaceName,
			"action_url":  actionURL,
			"support_url": supportURL,
		},
	})
	if err != nil {
		slog.Error("spaces: marshal verification email payload", "error", err)
		return
	}

	if err := s.enqueuer.Enqueue(worker.TypeEmailSend, payload); err != nil {
		slog.Error("spaces: enqueue verification email", "to", email, "error", err)
	}
}

// EnqueueSpaceEntitiesReindex enqueues a search:reindex_space_entities
// fan-out after a space visibility/status change — forum threads and
// content both inherit space visibility (§05), so every doc must be
// re-evaluated by the indexer's gate. Best-effort — never fails the
// caller.
func (s *Service) EnqueueSpaceEntitiesReindex(ctx context.Context, spaceID pgtype.UUID) {
	if s.enqueuer == nil {
		return
	}

	payload, _ := json.Marshal(map[string]string{"space_id": spaceID.String()})
	if err := s.enqueuer.Enqueue(worker.TypeSearchReindexSpaceEntities, payload); err != nil {
		slog.Warn("spaces: failed to enqueue search:reindex_space_entities", "space_id", spaceID.String(), "error", err)
	}
}

// EnqueueSpaceEntitiesReindexByIDs enqueues a search:reindex_space_entities
// fan-out for explicit entity-ID sets. Used by the space-delete path: the
// delete NULLs each entity's space_id (ON DELETE SET NULL), so the IDs
// must be captured before the delete commits. Best-effort — never fails
// the caller.
func (s *Service) EnqueueSpaceEntitiesReindexByIDs(ctx context.Context, threadIDs, contentIDs, wikiPageIDs []pgtype.UUID) {
	if s.enqueuer == nil || (len(threadIDs) == 0 && len(contentIDs) == 0 && len(wikiPageIDs) == 0) {
		return
	}

	toStrings := func(ids []pgtype.UUID) []string {
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			out = append(out, id.String())
		}
		return out
	}
	payload, _ := json.Marshal(map[string][]string{
		"thread_ids":    toStrings(threadIDs),
		"content_ids":   toStrings(contentIDs),
		"wiki_page_ids": toStrings(wikiPageIDs),
	})
	if err := s.enqueuer.Enqueue(worker.TypeSearchReindexSpaceEntities, payload); err != nil {
		slog.Warn("spaces: failed to enqueue search:reindex_space_entities",
			"threads", len(threadIDs), "contents", len(contentIDs), "wiki_pages", len(wikiPageIDs), "error", err)
	}
}

var spaceKeywordStopWords = map[string]struct{}{
	"a": {}, "an": {}, "the": {}, "in": {}, "of": {}, "for": {}, "and": {}, "or": {},
	"community": {}, "global": {}, "world": {}, "university": {}, "college": {},
}

var spaceKeywordSeparators = regexp.MustCompile(`[^\p{L}\p{N}]+`)

// extractSpaceKeywords tokenises a short space name into normalised n-grams
// (1-2 words) for keyword matching against primary geo spaces. Stop words
// are dropped only when they appear as single-word grams.
func extractSpaceKeywords(name string) []string {
	if name == "" {
		return nil
	}

	normalized := spaceKeywordSeparators.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), " ")
	raw := strings.Fields(normalized)
	words := make([]string, 0, len(raw))

	for _, w := range raw {
		if len(w) >= 2 {
			words = append(words, w)
		}
	}

	if len(words) == 0 {
		return nil
	}

	seen := make(map[string]struct{})
	out := make([]string, 0, len(words)*2)

	maxN := 2
	if len(words) < maxN {
		maxN = len(words)
	}

	for n := 1; n <= maxN; n++ {
		for i := 0; i+n <= len(words); i++ {
			phrase := strings.Join(words[i:i+n], " ")
			if n == 1 {
				if _, ok := spaceKeywordStopWords[phrase]; ok {
					continue
				}
			}

			if _, ok := seen[phrase]; ok {
				continue
			}

			seen[phrase] = struct{}{}

			out = append(out, phrase)
		}
	}

	return out
}

// FindSpacesByKeywords finds public primary (country/state/city/university)
// spaces whose configured keywords, full name, or university initials
// overlap with the given keyword list. Used by the content
// auto-assign feature to link content to spaces based on title matching.
// Ref: sections/05-geo-first-space-system.md, sections/14-content-type-system.md.
func (s *Service) FindSpacesByKeywords(ctx context.Context, keywords []string) ([]gen.FindSpacesByKeywordsRow, error) {
	return s.read.FindSpacesByKeywords(ctx,

		keywords,
	)
}

// NewService creates a Service backed by the given database pool.
func NewService(database *db.DB) *Service {
	return &Service{
		read:  gen.New(database.Reader),
		write: gen.New(database.Writer),
		db:    database,
	}
}
