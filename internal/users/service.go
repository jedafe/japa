package users

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/atproto"
	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/bookmarkfolders"
	"github.com/jedafe/japa/internal/bots"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/tiers"
	"github.com/jedafe/japa/internal/verification"
	"github.com/jedafe/japa/internal/visitor"
	"github.com/jedafe/japa/internal/worker"
	"golang.org/x/sync/errgroup"
)

// Service provides user profile and preference operations with reader/writer
// pool separation. Business logic lives here; the Store handles raw queries.
type Service struct {
	store *Store
	db    *db.DB
	// MediaResolver resolves a media_id to a presigned URL. Optional —
	// when nil, avatar_media_id/header_media_id fields are stored as-is
	// without URL resolution (BUG-004).
	MediaResolver MediaResolver
	// PointsProvider returns a user's Points balance for public display.
	// Optional — when nil, the public profile omits the points field even
	// if the user has consented (Section 28). Implemented by wallet.Service.
	PointsProvider PointsProvider
	// enqueuer injects the Asynq task enqueuer for search index sync.
	// Optional — when nil, search reindex on privacy changes is skipped.
	enqueuer userEnqueuer
	// authSettings provides auth-specific system settings (password policy,
	// username cooldown). Implements auth.SettingsReader. Wired via
	// SetAuthSettings during server setup. When nil, compiled-in defaults
	// are used (BUG-005, Rule 3).
	authSettings auth.SettingsReader
	// settings provides general string system settings (e.g.
	// users.allowed_avatar_types). Wired via SetSettings during server
	// setup. When nil, the associated toggles are unenforced.
	settings stringSettingsReader
	// folderResolver resolves default bookmark folders when a /me/bookmarks
	// call omits folder. Optional — when nil, "default" is used.
	folderResolver folderResolver
	// tierService resolves and updates the unified regular/pro/business tier.
	// Used by admin profile-type changes so users.profile_type stays in sync
	// with group memberships (§unified-tiers).
	tierService *tiers.Service
	sources     sourceManager
	siteURL     string
	// journeyWriter promotes purpose/japa_status edits into the canonical
	// japa_intent / japa_stage columns (ADR-128). Optional.
	journeyWriter journeyClassWriter
	// ownerEmail is the JC_OWNER_EMAIL platform-owner address (§03 owner
	// amendment). Used to flag is_owner on responses and to enforce
	// owner-protected paths. Empty = ownership disabled.
	ownerEmail string
	// webhooks fans user.verified / user.unverified events out to subscribed
	// endpoints (Section 12). Optional — nil-safe.
	webhooks userWebhookEmitter
	// fedCache drops cached ActivityPub WebFinger/actor docs when a member
	// renames (§126). Implemented by *federation.Service; wired via
	// SetFederationCache. Optional — nil-safe.
	fedCache federationDocInvalidator
	// fedFanout pushes Update{Person} to the member's remote followers when
	// doc-rendered identity fields change (§126 M4). Implemented by
	// *federation.Service; wired via SetFederationFanout. Optional — nil-safe.
	fedFanout federationUpdateFanouter
}

// federationDocInvalidator drops cached WebFinger/actor docs for a
// member (jc:fed:webfinger:*, jc:fed:actor:*): the service resolves the
// actor's stored handles itself (preferred_username + live username —
// covering an earlier rename's stranded preferred too) and merges any
// extra handles the caller passes. Implemented by *federation.Service;
// injected at server wiring so users never imports the federation package.
type federationDocInvalidator interface {
	InvalidateActorIdentityForUser(ctx context.Context, userID pgtype.UUID, extraHandles ...string)
}

// SetFederationCache wires the federation doc invalidator used on username
// changes. Called once during server setup.
func (s *Service) SetFederationCache(i federationDocInvalidator) { s.fedCache = i }

// federationUpdateFanouter pushes Update{Person} fanout for a member —
// remote followers learn the new profile proactively instead of on next
// fetch. Implemented by *federation.Service; injected at server wiring so
// users never imports the federation package.
type federationUpdateFanouter interface {
	FanoutActorUpdateForUser(ctx context.Context, userID pgtype.UUID)
}

// SetFederationFanout wires the identity-change fanout used on profile
// edits. Called once during server setup.
func (s *Service) SetFederationFanout(f federationUpdateFanouter) { s.fedFanout = f }

// SetOwnerEmail wires the JC_OWNER_EMAIL designation. Called once during
// server setup.
func (s *Service) SetOwnerEmail(email string) {
	s.ownerEmail = strings.ToLower(strings.TrimSpace(email))
}

// IsOwnerEmail reports whether the given email is the configured owner.
func (s *Service) IsOwnerEmail(email string) bool {
	return auth.IsOwnerEmail(email, s.ownerEmail)
}

// GetUserEmail resolves a user's email for owner/super_admin checks.
func (s *Service) GetUserEmail(ctx context.Context, userID pgtype.UUID) (string, error) {
	return s.store.read.GetUserEmailByID(ctx, userID)
}

// userWebhookEmitter fans user.* events out to subscribed webhook endpoints
// (fire-and-forget, Section 12).
type userWebhookEmitter interface {
	EmitEvent(ctx context.Context, eventType string, payload any)
}

// SetWebhookEmitter injects the Section 12 event fan-out for user.verified /
// user.unverified. Nil-safe — a nil emitter disables delivery.
func (s *Service) SetWebhookEmitter(w userWebhookEmitter) { s.webhooks = w }

// emitWebhook fires a user.* event fire-and-forget (Rule 8). Errors are
// logged inside the emitter, never returned to the caller.
func (s *Service) emitWebhook(ctx context.Context, eventType string, payload any) {
	if s.webhooks == nil {
		return
	}
	s.webhooks.EmitEvent(ctx, eventType, payload)
}

// userEnqueuer is the subset of worker.Enqueuer that users needs.
type userEnqueuer interface {
	Enqueue(taskType string, payload []byte, opts ...interface{}) error
}

// sourceManager creates canonical intel_sources rows for entity profiles
// (v2 source directory, Task 5).
type sourceManager interface {
	CreateSourceFromEntity(ctx context.Context, entityID, userID pgtype.UUID, entityType, name, slug, sourceURL, category string) (gen.IntelSource, error)
}

// folderResolver resolves a default bookmark folder for an entity/content
// type pair. Implemented by bookmarkfolders.DefaultFolderResolver.
type folderResolver interface {
	Resolve(ctx context.Context, userID pgtype.UUID, entityType, contentType string) (bookmarkfolders.FolderResponse, error)
}

// journeyClassWriter merges journey-class values into the canonical
// user_profiles.japa_intent / japa_stage columns (ADR-128). *japastage.Service
// satisfies it.
type journeyClassWriter interface {
	ApplyJourneyClass(ctx context.Context, userID pgtype.UUID, rawIntent, stage, source string) error
}

// SetJourneyClassWriter wires the journey-class writer so PUT /me/journey
// purpose and japa_stage edits promote into the canonical columns. Nil skips
// the promotion.
func (s *Service) SetJourneyClassWriter(w journeyClassWriter) {
	s.journeyWriter = w
}

// SetEnqueuer injects the Asynq enqueuer for async user tasks (search index
// sync on privacy settings change).
func (s *Service) SetEnqueuer(e userEnqueuer) {
	s.enqueuer = e
}

// SetAuthSettings wires the auth-specific settings reader (implements
// auth.SettingsReader). Used by UpdateAccount to read the username change
// cooldown from system_settings (users.username_cooldown_days) instead of
// a hardcoded constant (BUG-005, Rule 3). Called once during server setup.
// When not wired, the compiled-in default (30 days) is used.
func (s *Service) SetAuthSettings(r auth.SettingsReader) {
	s.authSettings = r
}

// stringSettingsReader is the minimal string-valued settings reader the
// service needs beyond auth.SettingsReader (which has no string getter).
// Implemented by *config.Settings.
type stringSettingsReader interface {
	GetStringOr(ctx context.Context, key, fallback string) string
}

// SetSettings wires the general settings reader used for user-level string
// toggles such as users.allowed_avatar_types (Rule 3). Called once during
// server setup. When not wired, those toggles are unenforced.
func (s *Service) SetSettings(r stringSettingsReader) {
	s.settings = r
}

// SetFolderResolver injects the default bookmark folder resolver. Optional
// — when not set, /me/bookmarks falls back to the "default" folder.
func (s *Service) SetFolderResolver(r folderResolver) { s.folderResolver = r }

// SetTierService injects the unified tier service. When set, admin profile
// type updates route through SetUserTier so group memberships and the
// denormalized users.profile_type stay in sync.
func (s *Service) SetTierService(ts *tiers.Service) { s.tierService = ts }

// SetSourceManager links the user service to the canonical source registry
// (v2 source directory, Task 5).
func (s *Service) SetSourceManager(m sourceManager) { s.sources = m }

// SetSiteURL injects the public site base URL used to build canonical entity
// source URLs. Must never be derived from the request Host (CWE-601).
func (s *Service) SetSiteURL(u string) { s.siteURL = strings.TrimRight(u, "/") }

// MediaResolver resolves a media UUID to a presigned URL.
// Implemented by the media package; injected at server wiring time.
type MediaResolver interface {
	ResolveMediaURL(ctx context.Context, mediaID pgtype.UUID) (string, error)
	// ResolveMediaMIME returns the media row's stored MIME type. Used to
	// enforce users.allowed_avatar_types when an avatar media is assigned
	// (upload-time context checks alone cannot cover pre-existing media).
	ResolveMediaMIME(ctx context.Context, mediaID pgtype.UUID) (string, error)
}

// PointsProvider returns a user's Points balance. Implemented by wallet.Service.
// Used by GetPublicProfileByUsername to surface points on a public profile when
// the user has opted in via show_points_publicly (Section 28).
type PointsProvider interface {
	GetPointsBalance(ctx context.Context, userID pgtype.UUID) (int64, error)
}

// NewService creates a Service backed by the given database pool.
func NewService(database *db.DB) *Service {
	return &Service{
		store: &Store{
			read:  gen.New(database.Reader),
			write: gen.New(database.Writer),
		},
		db: database,
	}
}

// GetProfileID resolves the user_profiles.id for a user (ADR-064a). AI and
// custom-field integrations need this because user_profile custom field
// values key entity_id to the profile row, not the users row.
func (s *Service) GetProfileID(ctx context.Context, userID pgtype.UUID) (pgtype.UUID, error) {
	profileID, err := s.store.read.GetUserProfileID(ctx, userID)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("getting user profile id: %w", err)
	}
	return profileID, nil
}

// GetProfile returns the user profile for the given user within a platform.
func (s *Service) GetProfile(ctx context.Context, userID pgtype.UUID) (*UserProfileResponse, error) {
	p, err := s.store.getProfile(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("getting profile: %w", err)
	}

	groupName := ""
	if p.UserGroupName != nil {
		groupName = *p.UserGroupName
	}

	// Fetch all groups for this user.
	groupRows, err := s.store.read.ResolveUserGroups(ctx,

		userID,
	)
	groups := make([]string, 0, len(groupRows))
	groupRefs := make([]GroupRef, 0, len(groupRows))

	if err == nil {
		for _, g := range groupRows {
			groups = append(groups, g.Name)
			groupRefs = append(groupRefs, GroupRef{ID: g.ID.String(), Name: g.Name, Slug: g.Slug})
		}
	}

	var lastLogin *string

	if p.LastLoginAt.Valid {
		s := p.LastLoginAt.Time.Format(time.RFC3339)
		lastLogin = &s
	}

	// Best-effort fetch of the user's content_country_preference (ADR-064)
	// so the feed header can render the inline geo control without an extra
	// round-trip. A failure degrades to an empty string (frontend falls back
	// to the GeoIP-resolved country).
	contentCountry, _ := s.GetContentCountry(ctx, userID)

	// ADR-064a: best-effort fetch of origin/destination country custom field
	// values so the settings/location page can pre-populate. A failure
	// degrades to empty strings (the dropdowns show "Not set").
	originCountry, _ := s.store.getGeoCustomField(ctx, userID, "origin_country")
	originStateID, _ := s.store.getGeoCustomField(ctx, userID, "origin_state_id")
	originCityID, _ := s.store.getGeoCustomField(ctx, userID, "origin_city_id")
	destCountry, _ := s.store.getGeoCustomField(ctx, userID, "destination_country")

	// ADR-064 Option A: best-effort fetch of the user's current_geo_space_id
	// so sidebar widgets can pass it to geo-aware content endpoints without
	// an extra round-trip. A failure degrades to an empty string (widgets
	// fetch global content).
	currentGeoSpaceID := ""
	if geoSpace, gErr := s.store.getCurrentGeoSpace(ctx, userID); gErr == nil && geoSpace.CurrentGeoSpaceID.Valid {
		currentGeoSpaceID = geoSpace.CurrentGeoSpaceID.String()
	}

	// Map media IDs to strings for the response (BUG-004).
	var avatarMediaID, headerMediaID *string

	if p.AvatarMediaID.Valid {
		s := uuid.UUID(p.AvatarMediaID.Bytes).String()
		avatarMediaID = &s
	}

	if p.HeaderMediaID.Valid {
		s := uuid.UUID(p.HeaderMediaID.Bytes).String()
		headerMediaID = &s
	}

	// §03 alias amendment: the chosen public-role group, surfaced as a
	// string id so account settings can pre-select it.
	var publicGroupID *string

	if p.PublicGroupID.Valid {
		s := uuid.UUID(p.PublicGroupID.Bytes).String()
		publicGroupID = &s
	}

	return &UserProfileResponse{
		ID:                       p.UserID.String(),
		Email:                    p.Email,
		Username:                 p.Username,
		DisplayName:              p.DisplayName,
		AvatarURL:                p.AvatarUrl,
		AvatarMediaID:            avatarMediaID,
		CoverURL:                 p.CoverUrl,
		HeaderMediaID:            headerMediaID,
		Bio:                      p.Bio,
		Timezone:                 p.Timezone,
		Verified:                 p.Verified,
		VerificationType:         p.VerificationType,
		WebsiteURL:               p.WebsiteUrl,
		Education:                p.Education,
		Profession:               p.Profession,
		MaritalStatus:            p.MaritalStatus,
		DateOfBirth:              pgDatePtr(p.DateOfBirth),
		Gender:                   p.Gender,
		Interests:                p.Interests,
		ProfileType:              p.ProfileType,
		Status:                   p.Status,
		FollowerCount:            p.FollowerCount,
		UserGroupName:            groupName,
		Groups:                   groups,
		GroupRefs:                groupRefs,
		LastLoginAt:              lastLogin,
		CreatedAt:                p.CreatedAt.Time.Format(time.RFC3339),
		UpdatedAt:                p.UpdatedAt.Time.Format(time.RFC3339),
		ContentCountryPreference: contentCountry,
		OriginCountry:            originCountry,
		OriginStateID:            originStateID,
		OriginCityID:             originCityID,
		DestinationCountry:       destCountry,
		CurrentGeoSpaceID:        currentGeoSpaceID,
		PublicUsername:           p.PublicUsername,
		PublicGroupID:            publicGroupID,
		PublicRole:               p.PublicGroupName,
		IsOwner:                  auth.IsOwnerEmail(p.Email, s.ownerEmail),
	}, nil
}

// GetProfileByUsername returns the user profile for the given username within a platform.
func (s *Service) GetProfileByUsername(ctx context.Context, username string) (*UserProfileResponse, error) {
	p, err := s.store.getUserByUsername(ctx, username)
	if err != nil {
		return nil, fmt.Errorf("getting profile by username: %w", err)
	}

	groupName := ""
	if p.UserGroupName != nil {
		groupName = *p.UserGroupName
	}

	return &UserProfileResponse{
		ID:            p.UserID.String(),
		Email:         p.Email,
		Username:      p.Username,
		DisplayName:   p.DisplayName,
		AvatarURL:     p.AvatarUrl,
		CoverURL:      p.CoverUrl,
		Bio:           p.Bio,
		Timezone:      p.Timezone,
		WebsiteURL:    p.WebsiteUrl,
		ProfileType:   p.ProfileType,
		Status:        p.Status,
		FollowerCount: p.FollowerCount,
		UserGroupName: groupName,
		CreatedAt:     p.CreatedAt.Time.Format(time.RFC3339),
		UpdatedAt:     p.UpdatedAt.Time.Format(time.RFC3339),
	}, nil
}

// FillBlockState populates IsBlocked/BlockedBy on a public profile response
// for an authenticated viewer (BLK-006). Best-effort: lookup failures leave
// the fields unset rather than failing the profile read.
func (s *Service) FillBlockState(ctx context.Context, viewerID, targetID pgtype.UUID, resp *PublicProfileResponse) {
	blocked, err := s.store.read.IsUserBlockedDirectional(ctx, gen.IsUserBlockedDirectionalParams{
		BlockerID: viewerID,
		BlockedID: targetID,
	})
	if err != nil {
		return
	}

	blockedBy, err := s.store.read.IsUserBlockedDirectional(ctx, gen.IsUserBlockedDirectionalParams{
		BlockerID: targetID,
		BlockedID: viewerID,
	})
	if err != nil {
		return
	}

	resp.IsBlocked = &blocked
	resp.BlockedBy = &blockedBy
}

// GetPublicProfileByUsername returns the lean, PII-safe public profile for
// the given username within a platform, restricted to active users. It never
// exposes email, status, last_login_at, or groups (Section 19 / ADR-014).
// // When the user has opted in via show_points_publicly (Section 28) and a
// PointsProvider is wired, the response includes the user's Points balance.
// Credits are never included.
func (s *Service) GetPublicProfileByUsername(ctx context.Context, username string) (*PublicProfileResponse, error) {
	p, err := s.store.getPublicProfileByUsername(ctx, username)
	if err != nil {
		return nil, fmt.Errorf("getting public profile by username: %w", err)
	}

	if err := s.enforceProfileVisibility(ctx, p); err != nil {
		return nil, err
	}

	resp := &PublicProfileResponse{
		ID:              p.UserID.String(),
		Username:        p.Username,
		DisplayName:     p.DisplayName,
		AvatarURL:       p.AvatarUrl,
		CoverURL:        p.CoverUrl,
		Bio:             p.Bio,
		WebsiteURL:      p.WebsiteUrl,
		ProfileType:     p.ProfileType,
		FollowerCount:   p.FollowerCount,
		FollowingCount:  p.FollowingCount,
		CreatedAt:       p.CreatedAt.Time.Format(time.RFC3339),
		IsSynthetic:     p.IsSynthetic,
		SyntheticSource: p.SyntheticSource,
		Location:        p.Location,
		Role:            p.PublicRole,
	}

	// §68 disclosure toggle: surface ai_disclosed only when the persona
	// backing this profile opted into public disclosure. The internal
	// is_bot flag is unaffected by the toggle.
	if p.PersonaDisclosureMode != nil && *p.PersonaDisclosureMode == "disclosed" {
		resp.AIDisclosed = true
	}
	// §68 Plan B: carry the backing persona id unexported — the handler
	// exposes it to viewers holding persona.manage only.
	if p.PersonaID.Valid {
		resp.personaID = p.PersonaID.String()
	}

	resp.Verified = p.Verified
	resp.VerificationType = p.VerificationType

	// §43 quality gate — same rule the users sitemap applies.
	resp.Indexable = s.publicProfileIndexable(ctx, p.UserID)

	// §106 video channels: resolve the channel banner from
	// user_profiles.banner_media_id via the media resolver. Best-effort — a
	// resolution failure degrades to no banner rather than failing the
	// profile response.
	if p.BannerMediaID.Valid && s.MediaResolver != nil {
		if url, err := s.MediaResolver.ResolveMediaURL(ctx, p.BannerMediaID); err == nil && url != "" {
			resp.BannerURL = &url
		}
	}

	// Conditionally include Points if the user has consented (Section 28).
	// Credits are never exposed publicly.
	if p.ShowPointsPublicly && s.PointsProvider != nil {
		points, perr := s.PointsProvider.GetPointsBalance(ctx, p.UserID)
		if perr == nil {
			resp.Points = &points
		}
		// If the balance lookup fails, omit the field rather than failing
		// the entire profile response — points display is non-critical.
	}

	return resp, nil
}

// publicProfileIndexable mirrors the users sitemap quality gate
// (ServeUsersSitemap): the profile is indexable when the user belongs to no
// group or to at least one group with allow_search_indexing, and — when
// seo.sitemap.user_min_posts > 0 — has that many published public contents.
// Returns nil on error so the response omits the flag (fail-open).
func (s *Service) publicProfileIndexable(ctx context.Context, userID pgtype.UUID) *bool {
	minPosts := bots.DefaultSitemapQualityConfig().UserMinPosts
	if s.authSettings != nil {
		minPosts = s.authSettings.GetIntOr(ctx, "seo.sitemap.user_min_posts", minPosts)
	}
	if minPosts < 0 {
		minPosts = bots.DefaultSitemapQualityConfig().UserMinPosts
	}

	q := `SELECT (NOT EXISTS (SELECT 1 FROM user_group_memberships ugm WHERE ugm.user_id = $1)
		    OR EXISTS (SELECT 1 FROM user_group_memberships ugm
		               JOIN user_groups ug ON ug.id = ugm.group_id
		               WHERE ugm.user_id = $1 AND ug.allow_search_indexing))`
	args := []any{userID}
	if minPosts > 0 {
		q += ` AND (SELECT count(*) FROM contents c
		        WHERE c.author_id = $1 AND c.status = 'published'
		          AND c.visibility = 'public' AND c.deleted_at IS NULL) >= $2`
		args = append(args, minPosts)
	}

	var ok bool
	if err := s.db.Reader.QueryRow(ctx, q, args...).Scan(&ok); err != nil {
		slog.Warn("users: profile indexable check failed", "user_id", userID.String(), "error", err)
		return nil
	}
	return &ok
}

// ErrProfilePrivate is returned when a viewer without the required
// relationship requests a profile whose owner set profile_visibility to
// 'members' or 'followers' (§19/§50). The handler maps it to a 403
// 'profile_private' — distinct from user_blocked so the frontend can
// render a private-profile state instead of a block state.
var ErrProfilePrivate = errors.New("profile visibility restricts this profile")

// enforceProfileVisibility applies the owner's profile_visibility setting
// (§19/§50) to an already-fetched public-profile row.
func (s *Service) enforceProfileVisibility(ctx context.Context, p gen.GetPublicProfileByUsernameRow) error {
	return s.checkProfileAccess(ctx, p.ProfileVisibility, p.UserID)
}

// checkProfileAccess is the shared §19/§50 rule: the viewer rules below are
// applied identically whether the row was fetched by username (profile
// endpoint) or by user id (sub-resource gate).
//
//	public    → any viewer, including guests
//	members   → authenticated viewers only
//	followers → the owner themselves or viewers who follow them
//
// Missing/null rows default to 'public' (the column default), matching
// UpsertUserPrivacySettings' COALESCE semantics.
func (s *Service) checkProfileAccess(ctx context.Context, visibility string, ownerID pgtype.UUID) error {
	switch visibility {
	case "", "public":
		return nil
	case "members":
		if auth.FromContext(ctx) != nil {
			return nil
		}
		return ErrProfilePrivate
	case "followers":
		viewer := auth.FromContext(ctx)
		if viewer == nil {
			return ErrProfilePrivate
		}
		if viewer.UserID == ownerID {
			return nil
		}
		following, err := s.store.read.IsFollowing(ctx, gen.IsFollowingParams{
			FollowerID: viewer.UserID,
			EntityType: "user",
			EntityID:   ownerID,
		})
		if err != nil {
			return fmt.Errorf("users: profile visibility follow check: %w", err)
		}
		if !following {
			return ErrProfilePrivate
		}
		return nil
	default:
		return ErrProfilePrivate
	}
}

// CheckProfileAccessByID reports whether the current viewer may read the
// profile of the ACTIVE user with this id — the id-keyed access check for
// profile sub-resources (followers, media, content, certificates…).
// pgx.ErrNoRows = no active user → gate maps to 404; ErrProfilePrivate = the
// owner restricts visibility → gate maps to 403 profile_private.
func (s *Service) CheckProfileAccessByID(ctx context.Context, userID pgtype.UUID) error {
	vis, err := s.store.read.GetProfileVisibilityByUserID(ctx, userID)
	if err != nil {
		return err
	}
	return s.checkProfileAccess(ctx, vis, userID)
}

// CheckProfileAccessByUsername is the username-keyed twin — resolves
// public_username aliases and former handles through the same query the
// profile endpoint uses, so gated username routes can't be reached via a
// rename bypass.
func (s *Service) CheckProfileAccessByUsername(ctx context.Context, username string) error {
	p, err := s.store.getPublicProfileByUsername(ctx, username)
	if err != nil {
		return err
	}
	return s.checkProfileAccess(ctx, p.ProfileVisibility, p.UserID)
}

// UpdateProfile updates the user profile fields. Only non-nil fields are
// overwritten; nil fields are left unchanged via a read-then-merge strategy.
// Supports both URL-based (avatar_url/cover_url) and media-system
// (avatar_media_id/header_media_id) fields per Section 50 (BUG-004).
func (s *Service) UpdateProfile(ctx context.Context, userID pgtype.UUID, req *UpdateProfileRequest) error {
	// BUG-002: Wrap the read-merge-upsert in a transaction with a FOR UPDATE
	// lock on the user_profiles row so two concurrent PATCH /me/profile
	// calls cannot both read the same baseline and the second write
	// overwrite the first (lost update).
	if err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		// Read current profile to preserve existing values for omitted fields.
		// The FOR UPDATE lock is held until commit.
		current, err := s.store.getProfileForUpdateTx(ctx, q, userID)
		if err != nil {
			// First-time profile edit: no user_profiles row exists yet.
			// The upsert below will INSERT it. Use zero values for the merge.
			if !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("reading current profile: %w", err)
			}
			current = gen.GetUserProfileForUpdateRow{}
		}

		// Merge: use request value when provided, otherwise keep existing.
		displayName := current.DisplayName
		if req.DisplayName != nil {
			displayName = req.DisplayName
		}

		avatarURL := current.AvatarUrl
		if req.AvatarURL != nil {
			avatarURL = req.AvatarURL
		}

		coverURL := current.CoverUrl
		if req.CoverURL != nil {
			coverURL = req.CoverURL
		}

		bio := current.Bio
		if req.Bio != nil {
			bio = req.Bio
		}

		timezone := current.Timezone
		if req.Timezone != nil {
			timezone = req.Timezone
		}

		websiteURL := current.WebsiteUrl
		if req.WebsiteURL != nil {
			// Rendered into <a href> on the public profile — require an
			// http(s) URL so javascript:/data: schemes cannot be persisted.
			v := strings.TrimSpace(*req.WebsiteURL)
			if v != "" {
				if len(v) > 2048 ||
					(!strings.HasPrefix(v, "https://") && !strings.HasPrefix(v, "http://")) {
					return fmt.Errorf("%w: website_url must be a valid http(s) URL", errpkg.ErrInvalid)
				}
			}
			websiteURL = nil
			if v != "" {
				websiteURL = &v
			}
		}

		// Blank strings normalize to NULL so the column never holds "".
		blankToNil := func(s string) *string {
			if s == "" {
				return nil
			}
			return &s
		}

		education := current.Education
		if req.Education != nil {
			v := strings.TrimSpace(*req.Education)
			if len(v) > 200 {
				return fmt.Errorf("%w: education is too long", errpkg.ErrInvalid)
			}
			education = blankToNil(v)
		}
		profession := current.Profession
		if req.Profession != nil {
			v := strings.TrimSpace(*req.Profession)
			if len(v) > 200 {
				return fmt.Errorf("%w: profession is too long", errpkg.ErrInvalid)
			}
			profession = blankToNil(v)
		}
		maritalStatus := current.MaritalStatus
		if req.MaritalStatus != nil {
			v := strings.TrimSpace(*req.MaritalStatus)
			if len(v) > 50 {
				return fmt.Errorf("%w: marital_status is too long", errpkg.ErrInvalid)
			}
			maritalStatus = blankToNil(v)
		}
		gender := current.Gender
		if req.Gender != nil {
			v := strings.TrimSpace(*req.Gender)
			if len(v) > 50 {
				return fmt.Errorf("%w: gender is too long", errpkg.ErrInvalid)
			}
			gender = blankToNil(v)
		}
		dob := current.DateOfBirth
		if req.DateOfBirth != nil {
			// "YYYY-MM-DD" → pgtype.Date; empty clears the field.
			s := strings.TrimSpace(*req.DateOfBirth)
			if s == "" {
				dob = pgtype.Date{}
			} else {
				var d pgtype.Date
				if err := d.Scan(s); err != nil {
					return fmt.Errorf("%w: invalid date_of_birth", errpkg.ErrInvalid)
				}
				if d.Time.After(time.Now()) || d.Time.Year() < 1900 {
					return fmt.Errorf("%w: date_of_birth out of range", errpkg.ErrInvalid)
				}
				dob = d
			}
		}

		// §87: free-form interest/skill chips shown on the japa-stage
		// directory. nil leaves the stored list; [] clears it.
		interests := current.Interests
		if req.Interests != nil {
			var err error
			interests, err = normalizeInterests(*req.Interests)
			if err != nil {
				return err
			}
		}

		// Media ID fields (BUG-004): when provided, resolve to URLs via the
		// MediaResolver (if wired) and store both the media_id and the URL.
		avatarMediaID := current.AvatarMediaID
		if req.AvatarMediaID != nil {
			if *req.AvatarMediaID == "" {
				avatarMediaID = pgtype.UUID{}
			} else {
				var mid pgtype.UUID
				if err := mid.Scan(*req.AvatarMediaID); err != nil {
					return fmt.Errorf("invalid avatar_media_id: %w", err)
				}
				if err := s.checkAvatarMIMEAllowed(ctx, mid); err != nil {
					return err
				}
				avatarMediaID = mid
				// Resolve to URL if a MediaResolver is wired.
				if s.MediaResolver != nil {
					url, err := s.MediaResolver.ResolveMediaURL(ctx, mid)
					if err == nil {
						avatarURL = &url
					}
				}
			}
		}

		headerMediaID := current.HeaderMediaID
		if req.HeaderMediaID != nil {
			if *req.HeaderMediaID == "" {
				headerMediaID = pgtype.UUID{}
			} else {
				var mid pgtype.UUID
				if err := mid.Scan(*req.HeaderMediaID); err != nil {
					return fmt.Errorf("invalid header_media_id: %w", err)
				}
				if err := s.checkImageMedia(ctx, mid, "header_media_id"); err != nil {
					return err
				}
				headerMediaID = mid
				// Resolve to URL if a MediaResolver is wired.
				if s.MediaResolver != nil {
					url, err := s.MediaResolver.ResolveMediaURL(ctx, mid)
					if err == nil {
						coverURL = &url
					}
				}
			}
		}

		if err := s.store.upsertProfileTx(ctx, q, userID, displayName, avatarURL, coverURL, bio, timezone, websiteURL, education, profession, maritalStatus, gender, interests, dob, avatarMediaID, headerMediaID); err != nil {
			return fmt.Errorf("updating profile: %w", err)
		}

		// ADR-064a: Save geo custom fields (origin_country, origin_state_id,
		// origin_city_id, destination_country) as custom_field_values on the
		// user_profile entity. These are saved after the profile upsert to
		// ensure the profile row exists.
		if req.OriginCountry != nil {
			if err := s.store.setGeoCustomFieldTx(ctx, q, userID, "origin_country", normalizeCountryCode(*req.OriginCountry)); err != nil {
				return fmt.Errorf("saving origin_country: %w", err)
			}
		}
		if req.OriginStateID != nil {
			if err := s.store.setGeoCustomFieldTx(ctx, q, userID, "origin_state_id", strings.TrimSpace(*req.OriginStateID)); err != nil {
				return fmt.Errorf("saving origin_state_id: %w", err)
			}
		}
		if req.OriginCityID != nil {
			if err := s.store.setGeoCustomFieldTx(ctx, q, userID, "origin_city_id", strings.TrimSpace(*req.OriginCityID)); err != nil {
				return fmt.Errorf("saving origin_city_id: %w", err)
			}
		}
		if req.DestinationCountry != nil {
			if err := s.store.setGeoCustomFieldTx(ctx, q, userID, "destination_country", normalizeCountryCode(*req.DestinationCountry)); err != nil {
				return fmt.Errorf("saving destination_country: %w", err)
			}
		}
		return nil
	}); err != nil {
		return err
	}

	// Re-index the user in Meilisearch when any indexed field changes —
	// display_name, avatar, and bio are all in the users index doc
	// (§13/§19). Enqueued after commit so we don't index a row that might
	// roll back.
	if req.DisplayName != nil || req.AvatarURL != nil || req.AvatarMediaID != nil || req.Bio != nil {
		s.enqueueUserSearchIndex(userID)
	}

	// §127 A2/A4: re-project app.bsky.actor.profile into the member's repo
	// when the fields the record carries change — same fire-and-forget
	// pattern as search (Rule 8). displayName/description come from
	// display_name/bio; avatar is the blob projected from avatar_media_id.
	if req.DisplayName != nil || req.Bio != nil || req.AvatarMediaID != nil {
		s.enqueueAtprotoProfile(ctx, userID)
	}

	// §126: the Person actor doc renders display_name/avatar/bio — drop
	// the cached WebFinger/actor docs on those edits so remote fetches
	// see the new identity immediately rather than at the 5-min TTL, and
	// push Update{Person} to remote followers so they don't wait on a
	// re-fetch at all (§126 M4).
	docFieldsChanged := req.DisplayName != nil || req.AvatarURL != nil || req.AvatarMediaID != nil || req.Bio != nil ||
		req.CoverURL != nil || req.HeaderMediaID != nil || req.WebsiteURL != nil
	if s.fedCache != nil && docFieldsChanged {
		s.fedCache.InvalidateActorIdentityForUser(ctx, userID)
	}
	if s.fedFanout != nil && docFieldsChanged {
		s.fedFanout.FanoutActorUpdateForUser(ctx, userID)
	}

	return nil
}

// enqueueAtprotoProfile fires atproto:publish_record with the member's
// fresh profile record. Skipped unless the member holds an active
// mini-PDS account — opt-in members only (§127).
func (s *Service) enqueueAtprotoProfile(ctx context.Context, userID pgtype.UUID) {
	if s.enqueuer == nil {
		return
	}

	// Read off Writer so the just-committed profile is visible
	// (read-your-writes — Reader can be a replica).
	q := gen.New(s.db.Writer)
	acct, err := q.GetAtprotoAccountByUserID(ctx, userID)
	if err != nil || acct.Status != atproto.AccountStatusActive {
		return // no active mini-PDS account — nothing to re-project
	}
	user, err := q.GetUserByID(ctx, userID)
	if err != nil {
		return
	}
	profile, err := q.GetAtprotoUserProfile(ctx, userID)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			// Transient read failure — abort rather than overwrite a
			// good record with a degraded username-only one.
			slog.Warn("users: atproto profile read failed", "user_id", userID.String(), "error", err)
			return
		}
		// No user_profiles row yet — project username-only defaults.
		profile = gen.GetAtprotoUserProfileRow{}
	}

	record, err := atproto.ProfileRecordJSON(profile.DisplayName, profile.Bio, user.Username, acct.CreatedAt.Time)
	if err != nil {
		slog.Warn("users: marshal atproto profile record", "user_id", userID.String(), "error", err)
		return
	}
	payload, _ := json.Marshal(map[string]any{
		"account_id": acct.ID.String(),
		"collection": atproto.CollectionProfile,
		"rkey":       atproto.ProfileRkey,
		"record":     record,
	})
	if err := s.enqueuer.Enqueue(worker.TypeAtprotoPublishRecord, payload); err != nil {
		slog.Warn("users: failed to enqueue atproto:publish_record for profile", "user_id", userID.String(), "error", err)
	}

	// A profile media still unconfirmed when the task lands is skipped by
	// the write-time blob attach — dropping an existing avatar ref until
	// the next trigger. The upload → confirm → PATCH sequence races the
	// confirm call by design (separate HTTP steps), so schedule one delayed
	// replay: the record converges once confirmation lands instead of
	// clearing the ref permanently.
	if s.profileMediaPending(ctx, q, profile) {
		if err := s.enqueuer.Enqueue(worker.TypeAtprotoPublishRecord, payload,
			asynq.ProcessIn(profileMediaReplayDelay)); err != nil {
			slog.Warn("users: failed to enqueue delayed atproto profile replay", "user_id", userID.String(), "error", err)
		}
	}
}

// profileMediaReplayDelay bounds the upload→confirm window for a profile
// media replay. Confirmation is a synchronous client call, so the gap is
// seconds in practice; 90s leaves comfortable margin.
const profileMediaReplayDelay = 90 * time.Second

// profileMediaPending reports whether a media id the profile record will
// project (avatar_media_id / banner_media_id) exists but is not yet
// confirmed — the transient state between upload and ConfirmUpload.
// Read failures and absent/deleted rows are NOT pending: a missing row is
// a permanent skip, not something a delayed retry can change.
func (s *Service) profileMediaPending(ctx context.Context, q *gen.Queries, profile gen.GetAtprotoUserProfileRow) bool {
	var ids []pgtype.UUID
	for _, id := range []pgtype.UUID{profile.AvatarMediaID, profile.BannerMediaID} {
		if id.Valid {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return false
	}
	rows, err := q.GetMediaByIDs(ctx, ids)
	if err != nil {
		return false
	}
	for _, m := range rows {
		if !m.Confirmed {
			return true
		}
	}
	return false
}

// avatarExtMIME maps the extension tokens allowed by
// users.allowed_avatar_types to the canonical media MIME type they permit.
var avatarExtMIME = map[string]string{
	"jpg":  "image/jpeg",
	"jpeg": "image/jpeg",
	"png":  "image/png",
	"gif":  "image/gif",
	"webp": "image/webp",
	"svg":  "image/svg+xml",
}

// resolveMediaMIME fetches and normalizes a media row's MIME type via the
// MediaResolver. loaded reports whether the row itself was read — false when
// the resolver is unwired or the load fails, in which case callers fail open
// (a dangling ID still fails on the FK constraint downstream). A loaded row
// with an empty stored type returns ("", true): the row is real but its type
// can no longer be verified, so callers must reject it.
func (s *Service) resolveMediaMIME(ctx context.Context, mediaID pgtype.UUID) (mime string, loaded bool) {
	if s.MediaResolver == nil {
		return "", false
	}

	mimeType, err := s.MediaResolver.ResolveMediaMIME(ctx, mediaID)
	if err != nil {
		return "", false
	}

	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if mimeType == "image/jpg" || mimeType == "image/pjpeg" {
		mimeType = "image/jpeg"
	}

	return mimeType, true
}

// checkAvatarMIMEAllowed enforces users.allowed_avatar_types (Rule 3) when a
// media item is assigned as a profile avatar. Avatars must always be images
// — regardless of the setting; when the CSV is configured the media type must
// additionally map to an extension in it.
func (s *Service) checkAvatarMIMEAllowed(ctx context.Context, mediaID pgtype.UUID) error {
	mimeType, loaded := s.resolveMediaMIME(ctx, mediaID)
	if !loaded {
		return nil
	}
	if mimeType == "" {
		return fmt.Errorf("%w: avatar media has no recorded MIME type", errpkg.ErrInvalid)
	}

	if !strings.HasPrefix(mimeType, "image/") {
		return fmt.Errorf("%w: avatar media must be an image, got %q", errpkg.ErrInvalid, mimeType)
	}

	if s.settings == nil {
		return nil
	}

	csv := strings.TrimSpace(s.settings.GetStringOr(ctx, "users.allowed_avatar_types", ""))
	if csv == "" {
		return nil
	}

	for _, ext := range strings.Split(csv, ",") {
		ext = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
		if m, ok := avatarExtMIME[ext]; ok && m == mimeType {
			return nil
		}
	}

	return fmt.Errorf("%w: media type %q is not allowed for avatars", errpkg.ErrInvalid, mimeType)
}

// checkImageMedia verifies the referenced media row stores an image — used
// for header_media_id, which has no dedicated allowed-types setting but can
// never legitimately point at a video, audio file, or PDF. Fail-open only
// when the row itself cannot be loaded (the FK reports dangling ids); a row
// with an empty stored type fails closed.
func (s *Service) checkImageMedia(ctx context.Context, mediaID pgtype.UUID, field string) error {
	mimeType, loaded := s.resolveMediaMIME(ctx, mediaID)
	if !loaded {
		return nil
	}
	if mimeType == "" {
		return fmt.Errorf("%w: %s media has no recorded MIME type", errpkg.ErrInvalid, field)
	}
	if !strings.HasPrefix(mimeType, "image/") {
		return fmt.Errorf("%w: %s must reference an image, got %q", errpkg.ErrInvalid, field, mimeType)
	}

	return nil
}

// UpdateJourney updates the journey-related custom field values on the user's
// profile (origin_country, destination_country, japa_status, visa_route,
// purpose, planned_travel_date). All fields are optional partial updates.
// Ref: docs/superpowers/specs/2026-08-21-journey-aware-recommendations-design.md.
func (s *Service) UpdateJourney(ctx context.Context, userID pgtype.UUID, req *UpdateJourneyRequest) error {
	if err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		if req.OriginCountry != nil {
			if err := s.store.setGeoCustomFieldTx(ctx, q, userID, "origin_country", normalizeCountryCode(*req.OriginCountry)); err != nil {
				return fmt.Errorf("saving origin_country: %w", err)
			}
		}
		if req.DestinationCountry != nil {
			if err := s.store.setGeoCustomFieldTx(ctx, q, userID, "destination_country", normalizeCountryCode(*req.DestinationCountry)); err != nil {
				return fmt.Errorf("saving destination_country: %w", err)
			}
		}
		if req.JapaStage != nil {
			if err := s.store.setGeoCustomFieldTx(ctx, q, userID, "japa_status", normalizeJourneyValue(*req.JapaStage)); err != nil {
				return fmt.Errorf("saving japa_status: %w", err)
			}
		}
		if req.VisaRoute != nil {
			if err := s.store.setGeoCustomFieldTx(ctx, q, userID, "visa_route", normalizeJourneyValue(*req.VisaRoute)); err != nil {
				return fmt.Errorf("saving visa_route: %w", err)
			}
		}
		if req.Purpose != nil {
			if err := s.store.setGeoCustomFieldTx(ctx, q, userID, "purpose", normalizeJourneyValue(*req.Purpose)); err != nil {
				return fmt.Errorf("saving purpose: %w", err)
			}
		}
		if req.TravelDate != nil {
			if err := s.store.setGeoCustomFieldTx(ctx, q, userID, "planned_travel_date", strings.TrimSpace(*req.TravelDate)); err != nil {
				return fmt.Errorf("saving planned_travel_date: %w", err)
			}
		}
		return nil
	}); err != nil {
		return err
	}

	// ADR-128: keep the two journey vocabularies aligned — a submitted
	// purpose promotes to japa_intent and a submitted japa_status promotes
	// to japa_stage (canonical §87 values). Best-effort: the journey columns
	// are derived convenience, not part of the custom-field transaction.
	if s.journeyWriter != nil && (req.Purpose != nil || req.JapaStage != nil) {
		var rawIntent, stage string
		if req.Purpose != nil {
			rawIntent = *req.Purpose
		}

		if req.JapaStage != nil {
			// The japa_status custom field stores legacy vocabulary
			// (newly_japa, settling_in…); the column wants canonical §87
			// stages.
			stage = visitor.NormalizeJourneyStage(normalizeJourneyValue(*req.JapaStage))
		}

		if err := s.journeyWriter.ApplyJourneyClass(ctx, userID, rawIntent, stage, "me/journey"); err != nil {
			slog.Warn("users: failed to apply journey class", "error", err)
		}
	}

	return nil
}

// normalizeCountryCode trims and upper-cases a 2-letter ISO country code.
// Values that are not 2 letters are returned as-is (preserving user intent
// while still trimming) so the custom field value remains searchable.
func normalizeCountryCode(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) == 2 {
		return s
	}

	return strings.TrimSpace(s)
}

// normalizeInterests cleans a requested interests list for storage (§87):
// trims each entry, drops blanks, dedupes case-insensitively, and enforces
// the 10-item / 40-char caps. An empty result returns a non-nil empty
// slice — the upsert treats NULL as "preserve" so clearing requires an
// explicit empty array.
func normalizeInterests(in []string) ([]string, error) {
	if len(in) == 0 {
		return []string{}, nil
	}
	if len(in) > 10 {
		return nil, fmt.Errorf("%w: interests is limited to 10 items", errpkg.ErrInvalid)
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if len(v) > 40 {
			return nil, fmt.Errorf("%w: interest entries are limited to 40 characters", errpkg.ErrInvalid)
		}
		key := strings.ToLower(v)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, v)
	}
	if len(out) == 0 {
		return []string{}, nil
	}
	return out, nil
}

// pgDatePtr formats a pgtype.Date as "YYYY-MM-DD" for the JSON contract.
// Returns nil when the date is unset.
func pgDatePtr(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	s := d.Time.Format("2006-01-02")
	return &s
}

// normalizeJourneyValue trims and lower-cases a journey enumeration value.
func normalizeJourneyValue(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// GetPreferences returns user preferences. If no preferences exist yet,
// returns the system defaults (dark_mode='system', language='en-NG').
func (s *Service) GetPreferences(ctx context.Context, userID pgtype.UUID) (*UserPreferencesResponse, error) {
	pref, err := s.store.getPreferences(ctx, userID)
	if err != nil {
		// If no preferences exist yet, return defaults.
		return &UserPreferencesResponse{ //nolint:nilerr // intentional: missing prefs return defaults
			DarkMode: "system",
			Language: "en-NG",
		}, nil
	}

	return &UserPreferencesResponse{
		DarkMode: pref.DarkMode,
		Language: pref.Language,
	}, nil
}

// UpdatePreferences upserts user preferences. Only non-nil fields are
// overwritten; nil fields are left unchanged via a read-then-merge strategy.
// // BUG-003: The read-merge-upsert is wrapped in a transaction with a FOR
// UPDATE lock on the user_preferences row so two concurrent PUT
// /me/preferences calls cannot both read the same baseline and the second
// write overwrite the first (lost update).
func (s *Service) UpdatePreferences(ctx context.Context, userID pgtype.UUID, req *UpdatePreferencesRequest) error {
	return db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		// Read current preferences to preserve existing values for omitted
		// fields. The FOR UPDATE lock is held until commit.
		current, err := s.store.getPreferencesForUpdateTx(ctx, q, userID)
		darkMode := "system"
		language := "en-NG"

		if err == nil {
			darkMode = current.DarkMode
			language = current.Language
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("reading current preferences: %w", err)
		}

		// Merge: use request value when provided, otherwise keep existing/default.
		if req.DarkMode != nil {
			darkMode = *req.DarkMode
		}

		if req.Language != nil {
			language = *req.Language
		}

		if err := s.store.upsertPreferencesTx(ctx, q, userID, darkMode, language); err != nil {
			return fmt.Errorf("updating preferences: %w", err)
		}

		return nil
	})
}

// SetContentCountry updates the user's content_country_preference.
// An empty country clears the preference (falls back to GeoIP).
func (s *Service) SetContentCountry(ctx context.Context, userID pgtype.UUID, country string) error {
	return s.store.SetContentCountryPreference(ctx, userID, country)
}

// GetContentCountry returns the user's content_country_preference.
func (s *Service) GetContentCountry(ctx context.Context, userID pgtype.UUID) (string, error) {
	return s.store.GetContentCountryPreference(ctx, userID)
}

// SetCurrentGeoSpace updates the user's current_geo_space_id (ADR-064a).
// This is the user's declared current location (city/state/country Space).
// The VisitorContext resolver reads this to override GeoIP-based CurrentCountry.
func (s *Service) SetCurrentGeoSpace(ctx context.Context, userID, spaceID pgtype.UUID) error {
	return s.store.updateGeoSpace(ctx, userID, spaceID)
}

// GetUserModerationConfig returns the platform's valid user statuses, profile
// types, violation types, restriction operations, and restriction durations
// so the admin frontend does not need to hardcode them (BUG-017 through
// BUG-021). These are platform constants sourced from the schema CHECK
// constraints and the moderation subsystem's canonical value sets.
// Ref: japaconnect-engineering/sections/03-rbac.md (user statuses/profile types)
// //	japaconnect-engineering/sections/46-impersonation.md (moderation).
func (s *Service) GetUserModerationConfig(ctx context.Context) (*UserModerationConfig, error) {
	return &UserModerationConfig{
		// User statuses — mirrors the values used by the users.status column
		// and surfaced in the admin users filter (BUG-017).
		Statuses: []ConfigOption{
			{Value: "active", Label: "Active"},
			{Value: "pending", Label: "Pending"},
			{Value: "restricted", Label: "Restricted"},
			{Value: "suspended", Label: "Suspended"},
			{Value: "banned", Label: "Banned"},
			{Value: "deleted", Label: "Deleted"},
		},
		// Profile types — mirrors the unified regular/pro/business tier model
		// (§unified-tiers, BUG-019).
		ProfileTypes: []ConfigOption{
			{Value: "regular", Label: "Regular"},
			{Value: "pro", Label: "Pro"},
			{Value: "business", Label: "Business"},
		},
		// Violation types — canonical moderation violation categories
		// (BUG-020).
		ViolationTypes: []ConfigOption{
			{Value: "spam", Label: "Spam"},
			{Value: "harassment", Label: "Harassment"},
			{Value: "misinformation", Label: "Misinformation"},
			{Value: "hate_speech", Label: "Hate Speech"},
			{Value: "other", Label: "Other"},
		},
		// Restriction operations — the moderation actions that can be
		// applied to a user (BUG-021).
		RestrictionOps: []ConfigOption{
			{Value: "post", Label: "Post"},
			{Value: "comment", Label: "Comment"},
			{Value: "discussion", Label: "Discussion"},
			{Value: "blog", Label: "Blog"},
			{Value: "message", Label: "Message"},
		},
		// Restriction durations — the time-boxed enforcement windows
		// (BUG-021).
		RestrictionDurations: []ConfigDuration{
			{Value: "1h", Label: "1 Hour"},
			{Value: "2h", Label: "2 Hours"},
			{Value: "6h", Label: "6 Hours"},
			{Value: "12h", Label: "12 Hours"},
			{Value: "1d", Label: "1 Day"},
			{Value: "7d", Label: "7 Days"},
			{Value: "30d", Label: "30 Days"},
			{Value: "permanent", Label: "Permanent"},
		},
	}, nil
}

// adminUserSortKeys is the whitelist of ListUsers sort columns. The SQL
// maps each key via CASE — anything else falls back to created_at DESC.
var adminUserSortKeys = map[string]bool{
	"username": true, "email": true, "profile_type": true,
	"status": true, "follower_count": true, "created_at": true,
}

// ListUsers returns a paginated list of users for admin use, with optional
// search filtering by username/email, status filter, group slug filter, and
// whitelisted sort (sortKey + sortDir "asc"/"desc").
func (s *Service) ListUsers(ctx context.Context, search, status, groupSlug, sortKey, sortDir string, limit, offset int32) (*ListUsersResponse, error) {
	if limit <= 0 {
		limit = 20
	}

	if offset < 0 {
		offset = 0
	}

	if !adminUserSortKeys[sortKey] {
		sortKey = ""
	}

	if sortDir != "asc" {
		sortDir = "desc"
	}

	users, err := s.store.listUsers(ctx, search, status, groupSlug, sortKey, sortDir, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("listing users: %w", err)
	}

	total, err := s.store.countUsers(ctx, search, status, groupSlug)
	if err != nil {
		return nil, fmt.Errorf("counting users: %w", err)
	}

	items := make([]UserListItem, len(users))

	for i, u := range users {
		groups := parseGroups(u.Groups)
		items[i] = UserListItem{
			ID:               u.ID.String(),
			Email:            u.Email,
			Username:         u.Username,
			ProfileType:      u.ProfileType,
			Status:           parseString(u.Status),
			Verified:         u.Verified,
			VerificationType: u.VerificationType,
			FollowerCount:    u.FollowerCount,
			Groups:           groups,
			IsOwner:          auth.IsOwnerEmail(u.Email, s.ownerEmail),
			CreatedAt:        u.CreatedAt.Time.Format(time.RFC3339),
			UpdatedAt:        u.UpdatedAt.Time.Format(time.RFC3339),
		}
	}

	totalPages := total / limit
	if total%limit > 0 {
		totalPages++
	}

	return &ListUsersResponse{
		Items:      items,
		Page:       offset / limit,
		TotalPages: totalPages,
		Total:      total,
	}, nil
}

// publicUserSortKeys is the whitelist of ListPublicUsers sort keys. The SQL
// maps each key via CASE — anything else falls back to follower_count DESC.
var publicUserSortKeys = map[string]bool{
	"followers": true, "newest": true, "oldest": true, "name": true,
}

// ListPublicUsers returns a paginated, PII-safe list of active, search-indexable
// users for the public directory at GET /users. Never exposes email, status,
// last_login_at, or groups (Section 19 / ADR-014). Search filters by username
// or display_name. profileType filters by profile_type (empty = all). sortKey
// selects the ordering (empty/unknown = follower_count DESC so the directory
// surfaces prominent users first). Returns items + pagination metadata
// (total, page, total_pages).
// Ref: japaconnect-engineering/sections/02-authentication-sessions.md
// //	japaconnect-engineering/sections/19-privacy-gdpr.md (search_indexable opt-out).
// AnnotateFollowing stamps is_following on each item for an authenticated
// viewer via a single bulk query (Section 31).
func (s *Service) AnnotateFollowing(ctx context.Context, callerID pgtype.UUID, items []PublicProfileResponse) {
	if !callerID.Valid || len(items) == 0 {
		return
	}
	ids := make([]pgtype.UUID, 0, len(items))
	for i := range items {
		var id pgtype.UUID
		if err := id.Scan(items[i].ID); err == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}
	rows, err := s.store.read.GetBulkFollowingStatus(ctx, gen.GetBulkFollowingStatusParams{
		FollowerID: callerID, EntityType: "user", EntityIds: ids,
	})
	if err != nil {
		return
	}
	m := make(map[string]bool, len(rows))
	for _, r := range rows {
		if r.EntityID.Valid {
			m[r.EntityID.String()] = r.IsFollowing
		}
	}
	for i := range items {
		items[i].IsFollowing = m[items[i].ID]
	}
}

func (s *Service) ListPublicUsers(ctx context.Context, search, profileType, sortKey string, limit, offset int32) (*PublicUserListResponse, error) {
	if limit <= 0 {
		limit = 20
	}

	if offset < 0 {
		offset = 0
	}

	if !publicUserSortKeys[sortKey] {
		sortKey = ""
	}

	// §19/§50: the directory is viewer-aware — guests see 'public' profiles
	// only; authenticated viewers additionally see 'members' and profiles
	// they already follow.
	var viewerID pgtype.UUID
	if viewer := auth.FromContext(ctx); viewer != nil {
		viewerID = viewer.UserID
	}

	rows, err := s.store.listPublicUsers(ctx, search, profileType, sortKey, limit, offset, viewerID)
	if err != nil {
		return nil, fmt.Errorf("listing public users: %w", err)
	}

	items := make([]PublicProfileResponse, len(rows))
	for i, u := range rows {
		items[i] = PublicProfileResponse{
			ID:               u.UserID.String(),
			Username:         u.Username,
			DisplayName:      u.DisplayName,
			AvatarURL:        u.AvatarUrl,
			CoverURL:         u.CoverUrl,
			Bio:              u.Bio,
			ProfileType:      u.ProfileType,
			Verified:         u.Verified,
			VerificationType: u.VerificationType,
			FollowerCount:    u.FollowerCount,
			FollowingCount:   u.FollowingCount,
			CreatedAt:        u.CreatedAt.Time.Format(time.RFC3339),
			IsSynthetic:      u.IsSynthetic,
			SyntheticSource:  u.SyntheticSource,
			Location:         u.Location,
		}
	}

	total, err := s.store.countPublicUsers(ctx, search, profileType, viewerID)
	if err != nil {
		return nil, fmt.Errorf("counting public users: %w", err)
	}

	totalPages := total / limit
	if total%limit > 0 {
		totalPages++
	}

	return &PublicUserListResponse{
		Items:      items,
		Page:       offset / limit,
		TotalPages: totalPages,
		Total:      total,
	}, nil
}

// parseGroups extracts group names from the string_agg result.
// The SQL COALESCE returns "" for users with no groups.
func parseGroups(v interface{}) []string {
	if v == nil {
		return []string{}
	}

	s, ok := v.(string)
	if !ok || s == "" {
		return []string{}
	}

	return strings.Split(s, ", ")
}

// parseString converts an interface{} to string (for CASE expressions).
func parseString(v interface{}) string {
	if v == nil {
		return ""
	}

	s, _ := v.(string)

	return s
}

// PrivacyOptions returns the allowed values for the user's privacy enum
// fields. These mirror the CHECK constraints on user_privacy_settings
// (dm_privacy and profile_visibility) and are exposed so the frontend does
// not need to hardcode them (Rule 16).
type PrivacyOptions struct {
	DmPrivacy         []string `json:"dm_privacy"`
	ProfileVisibility []string `json:"profile_visibility"`
}

// GetPrivacyOptions returns the allowed privacy option values.
func (s *Service) GetPrivacyOptions(_ context.Context) *PrivacyOptions {
	return &PrivacyOptions{
		DmPrivacy:         []string{"everyone", "followers_only", "nobody"},
		ProfileVisibility: []string{"public", "members", "followers"},
	}
}

// GetPrivacySettings returns the user's privacy settings.
func (s *Service) GetPrivacySettings(ctx context.Context, userID pgtype.UUID) (*PrivacySettings, error) {
	settings, err := s.store.getUserPrivacySettings(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return &PrivacySettings{
				DmPrivacy:         "everyone",
				ProfileVisibility: "public",
				SearchIndexable:   true,
				ShowOnlineStatus:  true,
				ShowActivity:      true,
				// Opt-out model (PTS-002 + 000975): members show Points
				// publicly unless they explicitly turn it off — an absent
				// row means the default applies.
				ShowPointsPublicly: true,
			}, nil
		}

		return nil, fmt.Errorf("getting privacy settings: %w", err)
	}

	return &PrivacySettings{
		DmPrivacy:          settings.DmPrivacy,
		ProfileVisibility:  settings.ProfileVisibility,
		SearchIndexable:    settings.SearchIndexable,
		ShowOnlineStatus:   settings.ShowOnlineStatus,
		ShowActivity:       settings.ShowActivity,
		ShowPointsPublicly: settings.ShowPointsPublicly,
	}, nil
}

// UpdatePrivacySettings updates the user's privacy settings.
// // BUG-004: The read-merge-upsert is wrapped in a transaction with a FOR
// UPDATE lock on the user_privacy_settings row so two concurrent PATCH
// /me/privacy calls cannot both read the same baseline and the second
// write overwrite the first (lost update).
func (s *Service) UpdatePrivacySettings(ctx context.Context, userID pgtype.UUID, req *UpdatePrivacyRequest) error {
	if err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		// Read current settings with FOR UPDATE lock held until commit.
		current, err := s.store.getUserPrivacySettingsForUpdateTx(ctx, q, userID)
		dmPrivacy := "followers"
		profileVisibility := "public"
		var searchIndexable, showOnlineStatus, showActivity bool
		// Opt-out model: absent row = opted in, so the merge baseline for
		// show_points_publicly must be true — otherwise a user with no
		// privacy row would be silently opted out the first time they save
		// any unrelated preference.
		showPointsPublicly := true

		if err == nil {
			dmPrivacy = current.DmPrivacy
			profileVisibility = current.ProfileVisibility
			searchIndexable = current.SearchIndexable
			showOnlineStatus = current.ShowOnlineStatus
			showActivity = current.ShowActivity
			showPointsPublicly = current.ShowPointsPublicly
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("reading current settings: %w", err)
		}

		if req.DmPrivacy != nil {
			dmPrivacy = *req.DmPrivacy
		}
		if req.ProfileVisibility != nil {
			profileVisibility = *req.ProfileVisibility
		}
		if req.SearchIndexable != nil {
			searchIndexable = *req.SearchIndexable
		}
		if req.ShowOnlineStatus != nil {
			showOnlineStatus = *req.ShowOnlineStatus
		}
		if req.ShowActivity != nil {
			showActivity = *req.ShowActivity
		}
		if req.ShowPointsPublicly != nil {
			showPointsPublicly = *req.ShowPointsPublicly
		}

		return s.store.upsertUserPrivacySettingsTx(ctx, q, userID, dmPrivacy, profileVisibility, searchIndexable, showOnlineStatus, showActivity, showPointsPublicly)
	}); err != nil {
		return err
	}

	// §13/§19: when search_indexable changed, re-index the user so the
	// Meilisearch users index reflects their discoverability opt-out. The
	// IndexUser method checks search_indexable and deletes the document
	// if the user opted out, or upserts it if they opted back in.
	// Enqueued after commit so we don't index a row that might roll back.
	s.enqueueUserSearchIndex(userID)

	return nil
}

// enqueueUserSearchIndex enqueues a search:index_entity task for the user so
// the Meilisearch index reflects their current search_indexable setting.
// Best-effort — logs errors but never fails the caller.
func (s *Service) enqueueUserSearchIndex(userID pgtype.UUID) {
	if s.enqueuer == nil {
		return
	}

	payload, _ := json.Marshal(map[string]string{
		"entity_id":   userID.String(),
		"entity_type": "user",
	})
	if err := s.enqueuer.Enqueue(worker.TypeSearchIndexSync, payload); err != nil {
		slog.Warn("users: failed to enqueue search:index_entity for user", "user_id", userID.String(), "error", err)
	}
}

// ListSessions returns the user's active sessions. currentSessionID is the
// refresh_tokens.id of the session making the request (resolved from the
// jc_refresh cookie); it is used to flag the current session so the frontend
// can show a "current" badge and omit the revoke button on it.
// Ref: japaconnect-engineering/sections/50-user-dashboard-settings.md.
func (s *Service) ListSessions(ctx context.Context, userID, currentSessionID pgtype.UUID) ([]SessionInfo, error) {
	sessions, err := s.store.listUserSessions(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("listing sessions: %w", err)
	}

	result := make([]SessionInfo, len(sessions))

	for i, sess := range sessions {
		si := SessionInfo{
			ID:        sess.ID.String(),
			CreatedAt: sess.CreatedAt.Time.Format(time.RFC3339),
			ExpiresAt: sess.ExpiresAt.Time.Format(time.RFC3339),
			Current:   sess.ID == currentSessionID,
		}
		if sess.DeviceName != nil {
			si.DeviceName = *sess.DeviceName
		}

		if sess.IpAddress != nil {
			si.IpAddress = *sess.IpAddress
		}

		if sess.LastUsedAt.Valid {
			si.LastUsedAt = sess.LastUsedAt.Time.Format(time.RFC3339)
		}

		result[i] = si
	}

	return result, nil
}

// ListUserActivity returns a merged feed of the user's authored content and
// comments, newest first, plus the total count across both sources.
func (s *Service) ListUserActivity(ctx context.Context, userID pgtype.UUID, limit int32) (*UserActivityResponse, error) {
	rows, err := s.store.listUserActivity(ctx, userID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing user activity: %w", err)
	}

	total, err := s.store.countUserActivity(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("counting user activity: %w", err)
	}

	items := make([]UserActivityItem, len(rows))
	for i, row := range rows {
		items[i] = UserActivityItem{
			Type:      row.Type,
			Content:   row.Content,
			CreatedAt: row.CreatedAt.Time.Format(time.RFC3339),
		}
	}

	return &UserActivityResponse{Activities: items, Total: total}, nil
}

// RevokeSession revokes a specific session.
func (s *Service) RevokeSession(ctx context.Context, userID, sessionID pgtype.UUID) error {
	return s.store.revokeUserSession(ctx, sessionID, userID)
}

// RevokeAllSessions revokes all sessions except the current one. The current
// session's refresh_tokens.id is resolved from the jc_refresh cookie by the
// handler and passed here — NOT inferred from created_at DESC, which would
// keep the wrong session if the user has multiple concurrent sessions.
// Ref: japaconnect-engineering/sections/50-user-dashboard-settings.md.
func (s *Service) RevokeAllSessions(ctx context.Context, userID, currentSessionID pgtype.UUID) error {
	return s.store.revokeAllUserSessions(ctx, userID, currentSessionID)
}

// ListConnectedAccounts returns the user's linked OAuth accounts.
func (s *Service) ListConnectedAccounts(ctx context.Context, userID pgtype.UUID) ([]ConnectedAccountInfo, error) {
	accounts, err := s.store.listOAuthAccounts(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("listing connected accounts: %w", err)
	}

	result := make([]ConnectedAccountInfo, len(accounts))
	for i, acc := range accounts {
		result[i] = ConnectedAccountInfo{
			Provider:    acc.Provider,
			ConnectedAt: acc.CreatedAt.Time.Format(time.RFC3339),
		}
	}

	return result, nil
}

// DisconnectAccount removes a linked OAuth provider.
func (s *Service) DisconnectAccount(ctx context.Context, userID pgtype.UUID, provider string) error {
	return s.store.disconnectOAuthAccount(ctx, userID, provider)
}

// ListUserContentByStatus returns the user's content filtered by status,
// content_type, and an optional free-text search over title/slug.
// sort="" defaults to newest. Used by /me/content, /me/drafts, and /me/scheduled.
func (s *Service) ListUserContentByStatus(ctx context.Context, userID pgtype.UUID, status, contentType, q, sort string, limit, offset int32) ([]ContentListItem, error) {
	return s.listUserContentInternal(ctx, userID, status, contentType, q, sort, limit, offset)
}

func (s *Service) listUserContentInternal(ctx context.Context, userID pgtype.UUID, status, contentType, q, sort string, limit, offset int32) ([]ContentListItem, error) {
	content, err := s.store.listUserContent(ctx, userID, status, contentType, q, sort, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("listing user content: %w", err)
	}

	result := make([]ContentListItem, len(content))

	for i, c := range content {
		var publishAt *string

		if c.PublishAt.Valid {
			s := c.PublishAt.Time.Format(time.RFC3339)
			publishAt = &s
		}

		result[i] = ContentListItem{
			ID:           c.ID.String(),
			Title:        c.Title,
			Slug:         c.Slug,
			ContentType:  c.ContentType,
			Status:       c.Status,
			ViewCount:    c.ViewCount,
			CommentCount: c.CommentCount,
			PublishAt:    publishAt,
			CreatedAt:    c.CreatedAt.Time.Format(time.RFC3339),
			UpdatedAt:    c.UpdatedAt.Time.Format(time.RFC3339),
		}
	}

	return result, nil
}

// GetUserDraft returns the caller's own draft content by ID for the /create
// composer to restore. Returns pgx.ErrNoRows (→ 404) when the content is
// missing, not a draft, or owned by another user/platform. FieldValues is
// emitted as a json.RawMessage so the JSONB column round-trips as a JSON
// object.
func (s *Service) GetUserDraft(ctx context.Context, userID, contentID pgtype.UUID) (*DraftResponse, error) {
	row, err := s.store.getUserDraft(ctx, userID, contentID)
	if err != nil {
		return nil, fmt.Errorf("getting user draft: %w", err)
	}

	row.FieldValues = hydrateReviewComposerFieldValues(ctx, s.store.read, row.ContentType, row.FieldValues)
	var fieldValues json.RawMessage
	if len(row.FieldValues) > 0 {
		fieldValues = json.RawMessage(row.FieldValues)
	}

	seoIndexable := row.SeoIndexable

	return &DraftResponse{
		ID:              row.ID.String(),
		Slug:            row.Slug,
		ContentType:     row.ContentType,
		Title:           row.Title,
		Body:            row.Body,
		BodyHTML:        row.BodyHtml,
		FieldValues:     fieldValues,
		CanonicalURL:    row.CanonicalUrl,
		HeaderImageID:   uuidPtr(row.HeaderImageID),
		FeaturedImageID: uuidPtr(row.FeaturedImageID),
		VideoSourceID:   uuidPtr(row.VideoSourceID),
		MetaTitle:       row.MetaTitle,
		MetaDescription: row.MetaDescription,
		OgImageURL:      row.OgImageUrl,
		SeoIndexable:    &seoIndexable,
		OrganizationID:  uuidPtr(row.OrganizationID),
		Status:          row.Status,
		Visibility:      row.Visibility,
		SpaceID:         uuidPtr(row.SpaceID),
		GeoSpaceID:      uuidPtr(row.GeoSpaceID),
		GuideCategory:   row.GuideCategory,
		JourneyStage:    row.JourneyStage,
		VisaRoute:       row.VisaRoute,
		SourceCountry:   row.SourceCountry,
		TargetCountry:   row.TargetCountry,
		PublishAt:       tsPtr(row.PublishAt),
		PublishedAt:     tsPtr(row.PublishedAt),
		CreatedAt:       row.CreatedAt.Time.Format(time.RFC3339),
		// RFC3339Nano — the composer echoes updated_at back as
		// expected_updated_at for the U1 optimistic lock; second-precision
		// truncation would drop the Postgres microseconds and make every
		// edit of an existing post fail the stale-write check.
		UpdatedAt: row.UpdatedAt.Time.Format(time.RFC3339Nano),
	}, nil
}

// hydrateReviewComposerFieldValues projects the current product slug/type
// onto review field_values for composer edit reads. product_id remains the
// authoritative key; the denormalized values are only selector/render aids.
func hydrateReviewComposerFieldValues(ctx context.Context, q *gen.Queries, contentType string, raw []byte) []byte {
	if contentType != "review" || len(raw) == 0 {
		return raw
	}
	var fv map[string]any
	if json.Unmarshal(raw, &fv) != nil || fv == nil {
		return raw
	}
	text, _ := fv["product_id"].(string)
	var productID pgtype.UUID
	if productID.Scan(strings.TrimSpace(text)) != nil || !productID.Valid {
		return raw
	}
	product, err := q.GetProductByID(ctx, productID)
	if err != nil {
		return raw
	}
	fv["product_slug"] = product.Slug
	fv["product_type_slug"] = product.TypeSlug
	out, err := json.Marshal(fv)
	if err != nil {
		return raw
	}
	return out
}

// GetUserContent returns the caller's own content by ID (any status) for the
// /create composer to restore published, scheduled, or draft content for
// editing. Returns pgx.ErrNoRows (→ 404) when the content is missing or owned
// by another user/platform. The response shape is identical to GetUserDraft so
// the composer's ContentRecord consumes it without branching.
func (s *Service) GetUserContent(ctx context.Context, userID, contentID pgtype.UUID) (*DraftResponse, error) {
	row, err := s.store.getUserContent(ctx, userID, contentID)
	if err != nil {
		return nil, fmt.Errorf("getting user content: %w", err)
	}

	row.FieldValues = hydrateReviewComposerFieldValues(ctx, s.store.read, row.ContentType, row.FieldValues)
	return draftResponseFromRow(row.ID, row.Slug, row.ContentType, row.Title, row.Body, row.BodyHtml, row.FieldValues, row.CanonicalUrl, row.HeaderImageID, row.FeaturedImageID, row.VideoSourceID, row.MetaTitle, row.MetaDescription, row.OgImageUrl, row.SeoIndexable, row.OrganizationID, row.Status, row.Visibility, row.SpaceID, row.GeoSpaceID, row.GuideCategory, row.JourneyStage, row.VisaRoute, row.SourceCountry, row.TargetCountry, row.PublishAt, row.PublishedAt, row.CreatedAt, row.UpdatedAt), nil
}

// GetContentForEditor returns any content by ID within the platform (no author
// filter) for super-admins or users with the RBAC `content.edit_any` permission
// who need to edit content they don't own. The handler is responsible for
// checking permissions before calling this — it is NOT author-scoped.
// Returns pgx.ErrNoRows (→ 404) when the content is missing or belongs to a
// different platform. The response shape is identical to GetUserContent.
func (s *Service) GetContentForEditor(ctx context.Context, contentID pgtype.UUID) (*DraftResponse, error) {
	row, err := s.store.getContentByIDForEditor(ctx, contentID)
	if err != nil {
		return nil, fmt.Errorf("getting content for editor: %w", err)
	}

	row.FieldValues = hydrateReviewComposerFieldValues(ctx, s.store.read, row.ContentType, row.FieldValues)
	return draftResponseFromRow(row.ID, row.Slug, row.ContentType, row.Title, row.Body, row.BodyHtml, row.FieldValues, row.CanonicalUrl, row.HeaderImageID, row.FeaturedImageID, row.VideoSourceID, row.MetaTitle, row.MetaDescription, row.OgImageUrl, row.SeoIndexable, row.OrganizationID, row.Status, row.Visibility, row.SpaceID, row.GeoSpaceID, row.GuideCategory, row.JourneyStage, row.VisaRoute, row.SourceCountry, row.TargetCountry, row.PublishAt, row.PublishedAt, row.CreatedAt, row.UpdatedAt), nil
}

// draftResponseFromRow maps the common column set shared by GetUserDraft,
// GetUserContent, and GetContentByIDForEditor into a DraftResponse. All
// three queries return the same columns, so this helper avoids duplicating
// the mapping logic.
func draftResponseFromRow(
	id pgtype.UUID, slug, contentType, title, body, bodyHtml string, fieldValues []byte,
	canonicalUrl *string, headerImageID, featuredImageID, videoSourceID pgtype.UUID, metaTitle, metaDescription, ogImageUrl *string, seoIndexable bool, organizationID pgtype.UUID, status, visibility string, spaceID, geoSpaceID pgtype.UUID, guideCategory, journeyStage, visaRoute, sourceCountry, targetCountry *string, publishAt, publishedAt, createdAt, updatedAt pgtype.Timestamptz,
) *DraftResponse {
	var fv json.RawMessage
	if len(fieldValues) > 0 {
		fv = json.RawMessage(fieldValues)
	}

	si := seoIndexable

	return &DraftResponse{
		ID:              id.String(),
		Slug:            slug,
		ContentType:     contentType,
		Title:           title,
		Body:            body,
		BodyHTML:        bodyHtml,
		FieldValues:     fv,
		CanonicalURL:    canonicalUrl,
		HeaderImageID:   uuidPtr(headerImageID),
		FeaturedImageID: uuidPtr(featuredImageID),
		VideoSourceID:   uuidPtr(videoSourceID),
		MetaTitle:       metaTitle,
		MetaDescription: metaDescription,
		OgImageURL:      ogImageUrl,
		SeoIndexable:    &si,
		OrganizationID:  uuidPtr(organizationID),
		Status:          status,
		Visibility:      visibility,
		SpaceID:         uuidPtr(spaceID),
		GeoSpaceID:      uuidPtr(geoSpaceID),
		GuideCategory:   guideCategory,
		JourneyStage:    journeyStage,
		VisaRoute:       visaRoute,
		SourceCountry:   sourceCountry,
		TargetCountry:   targetCountry,
		PublishAt:       tsPtr(publishAt),
		PublishedAt:     tsPtr(publishedAt),
		CreatedAt:       createdAt.Time.Format(time.RFC3339),
		// RFC3339Nano — see GetUserDraft: updated_at feeds the U1
		// optimistic-lock precondition and must keep microsecond precision.
		UpdatedAt: updatedAt.Time.Format(time.RFC3339Nano),
	}
}

// uuidPtr converts a nullable pgtype.UUID to a *string (nil when invalid).
func uuidPtr(u pgtype.UUID) *string {
	if !u.Valid {
		return nil
	}

	s := u.String()

	return &s
}

// tsPtr converts a nullable pgtype.Timestamptz to a *string RFC3339 (nil when invalid).
func tsPtr(t pgtype.Timestamptz) *string {
	if !t.Valid {
		return nil
	}

	s := t.Time.Format(time.RFC3339)

	return &s
}

// ListUserBookmarks returns the user's bookmarks enriched with the
// bookmarked entity's title + slug (joined server-side per entity_type).
// When folderID is valid, results are filtered to that folder (BL-002).
// When entityTypes is non-empty, results are filtered to those entity types
// (e.g. the academy app requests only 'academy_track' bookmarks).
func (s *Service) ListUserBookmarks(ctx context.Context, userID, folderID pgtype.UUID, entityTypes []string, limit, offset int32) ([]BookmarkListItem, error) {
	bookmarks, err := s.store.listUserBookmarks(ctx, userID, folderID, entityTypes, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("listing user bookmarks: %w", err)
	}

	result := make([]BookmarkListItem, len(bookmarks))
	for i, b := range bookmarks {
		result[i] = BookmarkListItem{
			ID:         b.ID.String(),
			EntityType: b.EntityType,
			EntityID:   b.EntityID.String(),
			Folder:     b.Folder,
			FolderID:   nullableUUIDString(b.FolderID),
			CreatedAt:  b.CreatedAt.Time.Format(time.RFC3339),
			Title:      nullableString(b.Title),
			Slug:       nullableString(b.Slug),
			Audience:   nullableString(b.Audience),
		}
	}

	return result, nil
}

// CreateBookmark adds a polymorphic bookmark for the given entity.
// It is idempotent — an existing bookmark updates the folder/folder_id.
// Ref: §50 (bookmarks), DOC-013 (doc_page bookmark creation support).
func (s *Service) CreateBookmark(ctx context.Context, userID, entityID, folderID pgtype.UUID, entityType, folder string) (gen.CreateBookmarkRow, error) {
	// Normalize legacy forum entity types to the consolidated names.
	switch entityType {
	case "thread":
		entityType = "forum_thread"
	case "reply":
		entityType = "forum_reply"
	}

	if folder == "" {
		if folderID.Valid && folderID.Bytes != [16]byte{} {
			f, err := s.store.read.GetBookmarkFolder(ctx, gen.GetBookmarkFolderParams{
				ID: folderID,

				UserID: userID,
			})

			switch {
			case err == nil:
				folder = f.Name
			case errors.Is(err, pgx.ErrNoRows):
				return gen.CreateBookmarkRow{}, fmt.Errorf("%w: folder not found", errpkg.ErrNotFound)
			default:
				return gen.CreateBookmarkRow{}, fmt.Errorf("looking up folder: %w", err)
			}
		} else if s.folderResolver != nil {
			contentType := ""

			if entityType == "content" || entityType == "blog_post" {
				c, err := s.store.read.GetContentByID(ctx,
					entityID,
				)
				if err == nil {
					contentType = c.ContentType
				} else if !errors.Is(err, pgx.ErrNoRows) {
					slog.Warn("users: failed to look up content type for bookmark folder", "error", err)
				}
			}

			f, err := s.folderResolver.Resolve(ctx, userID, entityType, contentType)
			if err == nil && f.ID != "" {
				folder = f.Name

				var fid pgtype.UUID
				if scanErr := fid.Scan(f.ID); scanErr == nil {
					folderID = fid
				}
			} else if err != nil {
				slog.Warn("users: failed to resolve default bookmark folder", "error", err)
			}
		}

		if folder == "" {
			folder = "default"
		}
	}

	bm, err := s.store.write.CreateBookmark(ctx, gen.CreateBookmarkParams{
		UserID:     userID,
		EntityType: entityType,
		EntityID:   entityID,
		Folder:     folder,
		FolderID:   folderID,
	})
	if err != nil {
		return gen.CreateBookmarkRow{}, fmt.Errorf("creating bookmark: %w", err)
	}

	return bm, nil
}

// DeleteBookmarkByID removes a single bookmark by its row ID. Platform + owner
// scoped — returns ErrNotFound when the bookmark doesn't exist or belongs to
// another user/platform. Works polymorphically across all entity types in the
// unified bookmarks table (§08/§50).
func (s *Service) DeleteBookmarkByID(ctx context.Context, id, userID pgtype.UUID) error {
	affected, err := s.store.write.DeleteBookmarkByID(ctx, gen.DeleteBookmarkByIDParams{
		ID: id,

		UserID: userID,
	})
	if err != nil {
		return fmt.Errorf("deleting bookmark by id: %w", err)
	}

	if affected == 0 {
		return errpkg.ErrNotFound
	}

	return nil
}

// nullableString coerces a sqlc interface{} column (from a LEFT JOIN CASE)
// into a *string. Returns nil for NULL/empty/non-string values.
func nullableString(v interface{}) *string {
	if v == nil {
		return nil
	}

	switch s := v.(type) {
	case string:
		if s == "" {
			return nil
		}

		return &s
	case *string:
		return s
	default:
		return nil
	}
}

// nullableUUIDString converts a pgtype.UUID to a *string. Returns nil when
// the UUID is zero/invalid (no folder assigned).
func nullableUUIDString(u pgtype.UUID) *string {
	if !u.Valid || u.Bytes == [16]byte{} {
		return nil
	}

	s := u.String()

	return &s
}

// UserAnalytics represents aggregated user analytics.
type UserAnalytics struct {
	TotalContent         int32                                  `json:"total_content"`
	DraftContent         int32                                  `json:"draft_content"`
	PublishedContent     int32                                  `json:"published_content"`
	TotalBookmarks       int32                                  `json:"total_bookmarks"`
	TotalFollowers       int32                                  `json:"total_followers"`
	TotalFollowing       int32                                  `json:"total_following"`
	TotalViews           int64                                  `json:"total_views"`
	TotalReactions       int64                                  `json:"total_reactions"`
	TotalComments        int64                                  `json:"total_comments"`
	TotalPointsEarned    int64                                  `json:"total_points_earned"`
	TotalFollowersGained int64                                  `json:"total_followers_gained"`
	DailyImpressions     []DailyImpression                      `json:"daily_impressions"`
	ReadersByCountry     []ReaderByCountry                      `json:"readers_by_country"`
	TopContent           []gen.GetUserTopContentByPeriodRow     `json:"top_content"`
	ContentCreated       gen.CountUserContentCreatedInPeriodRow `json:"content_created"`
}

// DailyImpression is a single day's view count.
type DailyImpression struct {
	Day   string `json:"day"`
	Views int64  `json:"views"`
}

// ReaderByCountry aggregates unique content views by country code.
type ReaderByCountry struct {
	CountryCode string `json:"country_code"`
	Readers     int64  `json:"readers"`
}

// GetUserAnalytics returns aggregated analytics for the user, optionally
// scoped to a date range for period-based engagement metrics.
// Uses SQL COUNT queries instead of row iteration (BUG-012).
// Ref: japaconnect-engineering/sections/40-platform-analytics-site-reports.md.
func (s *Service) GetUserAnalytics(ctx context.Context, userID pgtype.UUID, from, to *time.Time) (*UserAnalytics, error) {
	fromTs := pgtype.Timestamptz{}
	toTs := pgtype.Timestamptz{}

	if from != nil {
		fromTs = pgtype.Timestamptz{Time: *from, Valid: true}
	}

	if to != nil {
		toTs = pgtype.Timestamptz{Time: *to, Valid: true}
	}

	// Run independent aggregate queries concurrently so we are not blocked on
	// the sum of individual query latencies (BUG-ANALYTICS-12).
	var (
		contentCounts    gen.CountUserContentRow
		contentCreated   gen.CountUserContentCreatedInPeriodRow
		bookmarkCount    int32
		followStats      gen.CountUserFollowStatsRow
		engagement       gen.GetUserPeriodEngagementRow
		followersGained  int64
		pointsEarned     int64
		dailyImpressions []gen.GetUserDailyImpressionsRow
		readersByCountry []gen.GetUserReadersByCountryRow
		topContent       []gen.GetUserTopContentByPeriodRow
	)

	g, ctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		var err error
		contentCounts, err = s.store.countUserContent(ctx, userID)

		return err
	})
	g.Go(func() error {
		var err error
		contentCreated, err = s.store.countUserContentCreatedInPeriod(ctx, userID, fromTs, toTs)

		return err
	})
	g.Go(func() error {
		var err error
		bookmarkCount, err = s.store.countUserBookmarks(ctx, userID)

		return err
	})
	g.Go(func() error {
		var err error
		followStats, err = s.store.countUserFollowStats(ctx, userID)

		return err
	})
	g.Go(func() error {
		var err error
		engagement, err = s.store.getUserPeriodEngagement(ctx, userID, fromTs, toTs)

		return err
	})
	g.Go(func() error {
		var err error
		followersGained, err = s.store.countUserFollowersGained(ctx, userID, fromTs, toTs)

		return err
	})
	g.Go(func() error {
		var err error
		pointsEarned, err = s.store.countUserPointsEarned(ctx, userID, fromTs, toTs)

		return err
	})
	g.Go(func() error {
		var err error
		dailyImpressions, err = s.store.getUserDailyImpressions(ctx, userID, fromTs, toTs)

		return err
	})
	g.Go(func() error {
		var err error
		readersByCountry, err = s.store.getUserReadersByCountry(ctx, userID, fromTs, toTs)

		return err
	})
	g.Go(func() error {
		var err error
		topContent, err = s.store.getUserTopContentByPeriod(ctx, userID, fromTs, toTs)

		return err
	})

	if err := g.Wait(); err != nil {
		return nil, fmt.Errorf("loading user analytics: %w", err)
	}

	if topContent == nil {
		topContent = []gen.GetUserTopContentByPeriodRow{}
	}

	daily := make([]DailyImpression, 0, len(dailyImpressions))

	for _, row := range dailyImpressions {
		day := ""
		if row.Day.Valid {
			day = row.Day.Time.Format(time.DateOnly)
		}

		daily = append(daily, DailyImpression{Day: day, Views: row.Views})
	}

	readers := make([]ReaderByCountry, 0, len(readersByCountry))
	for _, row := range readersByCountry {
		readers = append(readers, ReaderByCountry{CountryCode: row.CountryCode, Readers: row.Readers})
	}

	return &UserAnalytics{
		TotalContent:         contentCounts.Total,
		DraftContent:         contentCounts.DraftCount,
		PublishedContent:     contentCounts.PublishedCount,
		TotalBookmarks:       bookmarkCount,
		TotalFollowers:       followStats.FollowerCount,
		TotalFollowing:       followStats.FollowingCount,
		TotalViews:           engagement.Views,
		TotalReactions:       engagement.Reactions,
		TotalComments:        engagement.Comments,
		TotalPointsEarned:    pointsEarned,
		TotalFollowersGained: followersGained,
		DailyImpressions:     daily,
		ReadersByCountry:     readers,
		TopContent:           topContent,
		ContentCreated:       contentCreated,
	}, nil
}

// DeactivateAccount soft-deactivates the user account.
func (s *Service) DeactivateAccount(ctx context.Context, userID pgtype.UUID) error {
	if err := s.store.deactivateUser(ctx, userID); err != nil {
		return err
	}
	// §127: the atproto account follows platform status — lifecycle_sync
	// freezes the repo + emits #account{active:false}.
	worker.EnqueueAtprotoLifecycleSync(ctx, userID)
	return nil
}

// SoftDeleteUser soft-deletes a user account (status = 'deleted').
func (s *Service) SoftDeleteUser(ctx context.Context, userID pgtype.UUID) error {
	if err := s.store.SoftDeleteUser(ctx, userID); err != nil {
		return err
	}
	// Re-sync the users search doc — a deleted account must drop out of
	// search results (IndexUser gates on effective status).
	s.enqueueUserSearchIndex(userID)
	worker.EnqueueAtprotoLifecycleSync(ctx, userID)
	return nil
}

// UpdateProfileType changes a user's unified tier and syncs the denormalized
// users.profile_type to regular/pro/business. If the tier service is wired,
// group membership is updated at the same time.
func (s *Service) UpdateProfileType(ctx context.Context, userID pgtype.UUID, profileType string) error {
	if s.tierService != nil {
		return s.tierService.SetUserTier(ctx, userID, profileType)
	}

	return s.store.write.UpdateUserProfileType(ctx, gen.UpdateUserProfileTypeParams{
		ID:          userID,
		ProfileType: profileType,
	})
}

// ActiveUserExists reports whether an active user with this id exists in the
// platform. Used by the public profile gate to 404 non-active users.
func (s *Service) ActiveUserExists(ctx context.Context, userID pgtype.UUID) (bool, error) {
	return s.store.activeUserExistsByID(ctx, userID)
}

// GetUserContentAnalytics returns per-content analytics for the authenticated user.
// Ref: japaconnect-engineering/sections/40-platform-analytics-site-reports.md.
func (s *Service) GetUserContentAnalytics(ctx context.Context, userID pgtype.UUID, limit, offset int32) ([]gen.GetUserContentAnalyticsRow, error) {
	return s.store.getUserContentAnalytics(ctx, userID, limit, offset)
}

// GetUserContentByPeriod returns a paginated, period-scored list of the user's
// content. Used by GET /me/analytics/content when a period is supplied.
func (s *Service) GetUserContentByPeriod(ctx context.Context, userID pgtype.UUID, from, to pgtype.Timestamptz, limit, offset int32) ([]gen.GetUserContentByPeriodRow, error) {
	return s.store.getUserContentByPeriod(ctx, userID, from, to, limit, offset)
}

// GetUserFollowerGrowth returns daily follower growth for the authenticated user.
// Ref: japaconnect-engineering/sections/40-platform-analytics-site-reports.md.
func (s *Service) GetUserFollowerGrowth(ctx context.Context, userID pgtype.UUID, days int) ([]gen.GetUserFollowerGrowthRow, error) {
	if days <= 0 {
		days = 30
	}

	from := pgtype.Date{Time: time.Now().AddDate(0, 0, -days), Valid: true}

	return s.store.getUserFollowerGrowth(ctx, userID, &from, nil)
}

// ---------------------------------------------------------------------------
// Account management (Section 50: PATCH /me/account)
// Ref: japaconnect-engineering/sections/50-user-dashboard-settings.md
// ---------------------------------------------------------------------------

// defaultUsernameCooldownDays is the fallback interval between username
// changes when system_settings.users.username_cooldown_days is not set.
// Section 50: "username (once per 30 days)".
const defaultUsernameCooldownDays = 30

// usernameCooldownDaysFor returns the configured username change cooldown
// from system_settings (users.username_cooldown_days), falling back to the
// compiled-in default when the settings reader is not wired or the key is
// unset (BUG-005, Rule 3).
func (s *Service) usernameCooldownDaysFor(ctx context.Context) int {
	if s.authSettings == nil {
		return defaultUsernameCooldownDays
	}

	return s.authSettings.GetIntOr(ctx, "users.username_cooldown_days", defaultUsernameCooldownDays)
}

// ErrUsernameCooldown is returned when the user attempts to change their
// username before the cooldown window has elapsed.
var ErrUsernameCooldown = errors.New("username change cooldown not elapsed")

// ErrUsernameTaken is returned when the requested username is already in use.
var ErrUsernameTaken = errors.New("username already taken")

// ErrInvalidUsername is returned when a user-supplied username fails the
// §50 charset contract (^[a-zA-Z0-9_]{3,30}$). Maps to 400 invalid_username.
var ErrInvalidUsername = errors.New("username must be 3-30 characters of letters, numbers, and underscores")

// ErrEmailTaken is returned when the requested email is already in use.
var ErrEmailTaken = errors.New("email already taken")

// UpdateAccountResult describes the outcome of an account update so the
// handler can inform the frontend whether email re-verification is needed.
type UpdateAccountResult struct {
	UsernameChanged         bool `json:"username_changed"`
	EmailChanged            bool `json:"email_changed"`
	EmailVerificationNeeded bool `json:"email_verification_needed"`
	DisplayNameChanged      bool `json:"display_name_changed"`
	PublicIdentityChanged   bool `json:"public_identity_changed"`

	// OldEmail/NewEmail carry the change out of the transaction so the
	// ADR-055 email_changed security notice can reach the address the
	// account owner still controls.
	OldEmail string `json:"-"`
	NewEmail string `json:"-"`

	// Username personalizes the ADR-055 email_changed notice ({{.UserName}}).
	Username string `json:"-"`

	// OldUsername/NewUsername carry a rename out of the transaction so the
	// §126 federation doc cache can drop keys for both old and new handles.
	OldUsername string `json:"-"`
	NewUsername string `json:"-"`
}

// ErrNotGroupMember is returned when a user picks a public role group they do
// not belong to (§03 alias amendment).
var ErrNotGroupMember = errors.New("public_group_id must be a group the user belongs to")

// ErrInvalidPublicGroupID is returned when public_group_id is not a valid UUID
// (§03 alias amendment).
var ErrInvalidPublicGroupID = errors.New("invalid public_group_id")

// ErrOwnerEmailImmutable is returned when an account tries to claim the
// JC_OWNER_EMAIL address or the owner tries to move off it (§03 owner
// amendment). Ownership is bound to that exact address — neither direction is
// permitted through self-service.
var ErrOwnerEmailImmutable = errors.New("the owner account email is immutable")

// UpdateAccount updates the user's account-level fields (username, email,
// display_name) per Section 50. Username changes are rate-limited to once
// per 30 days; email changes reset email_verified_at to NULL (triggering
// re-verification). All fields are optional (partial update).
// // BUG-001: The entire update is wrapped in a single transaction so the
// FOR UPDATE row lock acquired by getUserAccountForUpdateTx is held until
// commit. This prevents two concurrent PATCH /me/account requests from
// both passing the uniqueness check and both writing, which would create
// a duplicate username or email.
func (s *Service) UpdateAccount(ctx context.Context, userID pgtype.UUID, req *UpdateAccountRequest) (*UpdateAccountResult, error) {
	result, err := db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (*UpdateAccountResult, error) {
		txResult := &UpdateAccountResult{}

		// Row-lock the user for the duration of the transaction to prevent
		// concurrent account edits from racing on uniqueness checks.
		acct, err := s.store.getUserAccountForUpdateTx(ctx, q, userID)
		if err != nil {
			return nil, fmt.Errorf("getting account for update: %w", err)
		}

		// --- Username change (with 30-day cooldown) ---
		if req.Username != nil {
			newUsername := strings.TrimSpace(*req.Username)
			if newUsername == "" {
				return nil, errors.New("username cannot be empty")
			}

			// §50 charset contract — enforced on write only; the user's
			// existing (possibly pre-rule) username is never re-validated.
			if newUsername != acct.Username && !auth.ValidateUsername(newUsername) {
				return nil, ErrInvalidUsername
			}

			if newUsername != acct.Username {
				// Enforce cooldown (configurable via system_settings,
				// users.username_cooldown_days; default 30 per §50).
				if acct.UsernameChangedAt.Valid {
					elapsed := time.Since(acct.UsernameChangedAt.Time)
					cooldown := time.Duration(s.usernameCooldownDaysFor(ctx)) * 24 * time.Hour

					if elapsed < cooldown {
						return nil, ErrUsernameCooldown
					}
				}
				// Check uniqueness within the platform.
				count, err := s.store.usernameExistsForPlatformTx(ctx, q, userID, newUsername)
				if err != nil {
					return nil, fmt.Errorf("checking username uniqueness: %w", err)
				}

				if count > 0 {
					return nil, ErrUsernameTaken
				}

				// §03 alias amendment: a canonical username must not collide
				// with another user's public_username alias either.
				aliasCount, err := q.PublicHandleTaken(ctx, gen.PublicHandleTakenParams{
					Handle:    newUsername,
					ExcludeID: userID,
				})
				if err != nil {
					return nil, fmt.Errorf("checking public handle uniqueness: %w", err)
				}

				if aliasCount > 0 {
					return nil, ErrUsernameTaken
				}

				if err := s.store.updateUsernameTx(ctx, q, userID, newUsername); err != nil {
					return nil, fmt.Errorf("updating username: %w", err)
				}

				// §50 former-username amendment: release the new handle if it
				// was a redirect, then record the old one so /u/{old} keeps
				// resolving to this account.
				if err := q.DeleteUsernameRedirectByName(ctx, newUsername); err != nil {
					return nil, fmt.Errorf("releasing username redirect: %w", err)
				}
				if acct.Username != "" {
					if err := q.RecordUsernameRedirect(ctx, gen.RecordUsernameRedirectParams{
						Username: acct.Username,
						UserID:   userID,
					}); err != nil {
						return nil, fmt.Errorf("recording username redirect: %w", err)
					}
				}

				txResult.UsernameChanged = true
				txResult.OldUsername = acct.Username
				txResult.NewUsername = newUsername
			}
		}

		// --- Email change (triggers re-verification) ---
		if req.Email != nil {
			newEmail := strings.TrimSpace(strings.ToLower(*req.Email))
			if newEmail == "" {
				return nil, errors.New("email cannot be empty")
			}

			if newEmail != acct.Email {
				// §03 owner amendment: the owner email is the ownership
				// anchor. Nobody may claim JC_OWNER_EMAIL as their address
				// (instant ownership takeover — email_verified_at resets only
				// after the write), and the owner may not move off it either
				// (that would shed owner protection and leave the configured
				// address claimable). Transfers happen via the env var.
				if s.IsOwnerEmail(newEmail) || s.IsOwnerEmail(acct.Email) {
					return nil, ErrOwnerEmailImmutable
				}

				// Check uniqueness within the platform.
				count, err := s.store.emailExistsForPlatformTx(ctx, q, userID, newEmail)
				if err != nil {
					return nil, fmt.Errorf("checking email uniqueness: %w", err)
				}

				if count > 0 {
					return nil, ErrEmailTaken
				}

				if err := s.store.updateEmailTx(ctx, q, userID, newEmail); err != nil {
					return nil, fmt.Errorf("updating email: %w", err)
				}

				txResult.EmailChanged = true
				txResult.EmailVerificationNeeded = true
				txResult.OldEmail = acct.Email
				txResult.NewEmail = newEmail
				txResult.Username = acct.Username
			}
		}

		// --- Display name change (upserts user_profiles within the same
		// transaction so the FOR UPDATE lock covers this write too) ---
		if req.DisplayName != nil {
			newDisplayName := strings.TrimSpace(*req.DisplayName)
			if err := q.SetUserDisplayName(ctx, gen.SetUserDisplayNameParams{
				UserID:      userID,
				DisplayName: &newDisplayName,
			}); err != nil {
				return nil, fmt.Errorf("updating display name: %w", err)
			}

			txResult.DisplayNameChanged = true
		}

		// --- Public identity (§03 alias amendment; super_admin-gated by the
		// handler). Merged against the locked row so each field is only
		// overwritten when present in the request; empty string clears.
		if req.PublicUsername != nil || req.PublicGroupID != nil {
			pubUsername := acct.PublicUsername
			pubGroupID := acct.PublicGroupID

			if req.PublicUsername != nil {
				v := strings.TrimSpace(*req.PublicUsername)
				if v == "" {
					pubUsername = nil
				} else {
					if !auth.ValidateUsername(v) {
						return nil, ErrInvalidUsername
					}

					taken, err := q.PublicHandleTaken(ctx, gen.PublicHandleTakenParams{
						Handle:    v,
						ExcludeID: userID,
					})
					if err != nil {
						return nil, fmt.Errorf("checking public handle uniqueness: %w", err)
					}

					if taken > 0 {
						return nil, ErrUsernameTaken
					}

					pubUsername = &v
				}
			}

			if req.PublicGroupID != nil {
				g := strings.TrimSpace(*req.PublicGroupID)
				if g == "" {
					pubGroupID = pgtype.UUID{}
				} else {
					var gid pgtype.UUID
					if err := gid.Scan(g); err != nil {
						return nil, ErrInvalidPublicGroupID
					}

					// The public role must be a group the user actually
					// belongs to ("pick from own groups").
					member, err := q.IsUserInGroupID(ctx, gen.IsUserInGroupIDParams{
						UserID:  userID,
						GroupID: gid,
					})
					if err != nil {
						return nil, fmt.Errorf("checking group membership: %w", err)
					}

					if !member {
						return nil, ErrNotGroupMember
					}

					pubGroupID = gid
				}
			}

			if err := q.SetUserPublicIdentity(ctx, gen.SetUserPublicIdentityParams{
				PublicUsername: pubUsername,
				PublicGroupID:  pubGroupID,
				UserID:         userID,
			}); err != nil {
				return nil, fmt.Errorf("updating public identity: %w", err)
			}

			// §50 former-username amendment: alias changes feed the same
			// redirect mechanism — release the newly claimed handle, record
			// the previous alias so its links keep resolving.
			if pubUsername != nil && *pubUsername != "" && (acct.PublicUsername == nil || *acct.PublicUsername != *pubUsername) {
				if err := q.DeleteUsernameRedirectByName(ctx, *pubUsername); err != nil {
					return nil, fmt.Errorf("releasing alias redirect: %w", err)
				}
			}
			if acct.PublicUsername != nil && *acct.PublicUsername != "" && (pubUsername == nil || *pubUsername != *acct.PublicUsername) {
				if err := q.RecordUsernameRedirect(ctx, gen.RecordUsernameRedirectParams{
					Username: *acct.PublicUsername,
					UserID:   userID,
				}); err != nil {
					return nil, fmt.Errorf("recording alias redirect: %w", err)
				}
			}

			txResult.PublicIdentityChanged = true
		}

		return txResult, nil
	})
	if err != nil {
		return nil, err
	}

	// Email change resets email_verified_at — revoke all refresh tokens so
	// a session bound to the old address cannot survive the identity
	// change. The handler revokes the caller's live access-token JTI.
	if result.EmailChanged {
		if err := s.store.revokeAllRefreshTokens(ctx, userID); err != nil {
			slog.Error("update-account: failed to invalidate sessions",
				"user_id", userID.String(), "error", err)
		}

		// ADR-055: security notification to the OLD address via the
		// email_changed template — if the change was unauthorized the
		// victim still receives the alert at the address they control.
		if s.enqueuer != nil && result.OldEmail != "" {
			payload, _ := json.Marshal(map[string]any{
				"to":            result.OldEmail,
				"template_slug": "email_changed",
				"template_data": map[string]any{
					"user_name": result.Username,
					"new_email": result.NewEmail,
				},
			})
			if err := s.enqueuer.Enqueue(worker.TypeEmailSend, payload); err != nil {
				slog.Error("update-account: failed to enqueue email_changed notification", "user_id", userID.String(), "error", err)
			}
		}
	}

	// Re-index the user in Meilisearch when username or display_name
	// changes so the search index reflects the new values (§13/§19).
	// Enqueued after commit so we don't index a row that might roll back.
	if result.UsernameChanged || result.DisplayNameChanged || result.PublicIdentityChanged {
		s.enqueueUserSearchIndex(userID)
	}

	// §126: a rename orphans the old handle's cached WebFinger/actor docs
	// and may collide with docs cached under the newly claimed handle —
	// drop both so lookups resolve immediately, not after the 5-min TTL.
	// The service additionally drops the stored preferred_username key,
	// which an earlier rename may have stranded. The actor doc also
	// renders display_name and the public identity fields, so those
	// mutations drop the same caches.
	identityChanged := result.UsernameChanged || result.DisplayNameChanged || result.PublicIdentityChanged
	if identityChanged && s.fedCache != nil {
		s.fedCache.InvalidateActorIdentityForUser(ctx, userID, result.OldUsername, result.NewUsername)
	}
	// Same trigger set pushes Update{Person} to remote followers (§126 M4).
	if identityChanged && s.fedFanout != nil {
		s.fedFanout.FanoutActorUpdateForUser(ctx, userID)
	}

	// §127 A2/A4: re-project app.bsky.actor.profile — this endpoint mutates
	// the same fields UpdateProfile does (display_name via SetUserDisplayName)
	// plus username, which feeds the record's displayName fallback.
	if result.UsernameChanged || result.DisplayNameChanged {
		s.enqueueAtprotoProfile(ctx, userID)
	}

	return result, nil
}

// EnsureSyntheticUser returns an existing synthetic user by username or creates
// one with the supplied channel metadata. It is used by the video import flow
// to represent external channels as platform-scoped users.
func (s *Service) EnsureSyntheticUser(ctx context.Context, input SyntheticUserInput) (pgtype.UUID, error) {
	var userID pgtype.UUID

	err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		existing, err := q.GetSyntheticUserByUsername(ctx,

			input.Username,
		)
		if err == nil {
			userID = existing
			return nil
		}

		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("looking up synthetic user: %w", err)
		}

		// §03 alias amendment: a synthetic canonical username must not shadow
		// an existing public_username alias.
		if taken, terr := q.PublicHandleTaken(ctx, gen.PublicHandleTakenParams{
			Handle: input.Username,
		}); terr == nil && taken > 0 {
			return ErrUsernameTaken
		}

		newID, err := q.CreateSyntheticUser(ctx, gen.CreateSyntheticUserParams{
			Email:           input.Email,
			Username:        input.Username,
			SyntheticSource: &input.SourceType,
		})
		if err != nil {
			return fmt.Errorf("creating synthetic user: %w", err)
		}

		// §50 former-username amendment: release any redirect left on the
		// claimed handle — live name wins at read regardless (hygiene).
		if err := q.DeleteUsernameRedirectByName(ctx, input.Username); err != nil {
			return fmt.Errorf("releasing username redirect: %w", err)
		}

		displayName := stringOrNil(input.DisplayName)
		bio := stringOrNil(input.Bio)
		avatarURL := stringOrNil(input.AvatarURL)
		coverURL := stringOrNil(input.CoverURL)
		location := stringOrNil(input.Location)

		if err := q.UpsertUserProfile(ctx, gen.UpsertUserProfileParams{
			UserID:        newID,
			DisplayName:   displayName,
			Bio:           bio,
			AvatarUrl:     avatarURL,
			CoverUrl:      coverURL,
			Location:      location,
			BannerMediaID: input.BannerMediaID,
		}); err != nil {
			return fmt.Errorf("upserting synthetic user profile: %w", err)
		}

		userID = newID

		return nil
	})
	if err != nil {
		return pgtype.UUID{}, err
	}

	return userID, nil
}

func stringOrNil(s string) *string {
	if s == "" {
		return nil
	}

	return &s
}

// VerifyUser grants the §07 profile verification badge and emits the
// user.verified webhook event (Section 12). adminID is the administrator who
// performed the verification (for the webhook payload). vtype is the badge
// type (business|embassy|notable|immigration_lawyer|professional_body); nil
// preserves any existing value.
// Ref: sections/07-organization-profiles-claim-ownership.md (Verification Requests)
// isValidVerificationType validates a badge type against the managed
// verification_types taxonomy (migration 001013); falls back to the compiled
// §07 vocabulary when the table read fails — the same fallback contract as
// servicedir's categorySet.
func (s *Service) isValidVerificationType(ctx context.Context, scope, value string) bool {
	ok, err := s.store.VerificationTypeExists(ctx, scope, value)
	if err != nil {
		return verification.IsValidType(value)
	}
	return ok
}

func (s *Service) VerifyUser(ctx context.Context, id, adminID pgtype.UUID, vtype *string) error {
	// vtype is validated against the managed verification_types taxonomy
	// (scope 'user', 001013) with the compiled §07 vocabulary as fallback.
	if vtype != nil && *vtype != "" && !s.isValidVerificationType(ctx, verification.ScopeUser, *vtype) {
		return fmt.Errorf("%w: verification_type must be an active user verification type", errpkg.ErrInvalid)
	}

	// Existence check — the atomic-idempotent UPDATE returns 0 rows for a
	// no-op, which is indistinguishable from a missing id without it.
	if _, err := s.store.read.GetUserByID(ctx, id); err != nil {
		return fmt.Errorf("fetching user for verify: %w", err)
	}

	effectiveType, changed, err := s.store.VerifyUser(ctx, id, vtype)
	if err != nil {
		return fmt.Errorf("verifying user: %w", err)
	}
	if !changed {
		// Already in the requested state (or a concurrent grant won the
		// race) — the UPDATE's atomic predicate, not the possibly-stale
		// replica read, is the authority on "nothing changed".
		return nil
	}

	// §07: the users index carries verified/verification_type — resync so
	// search results reflect the badge grant immediately.
	s.enqueueUserSearchIndex(id)

	s.emitWebhook(ctx, "user.verified", map[string]any{
		"user_id":           id,
		"verification_type": effectiveType,
		"verified_by":       adminID,
	})

	s.enqueueVerificationEmail(ctx, id, "verification_granted",
		"Your profile has been verified",
		"Your JapaConnect profile has been verified — the badge is now shown publicly on your profile.\n")

	return nil
}

// UnverifyUser revokes the profile verification badge, clears its type, and
// emits the user.unverified webhook event (Section 12).
func (s *Service) UnverifyUser(ctx context.Context, id, adminID pgtype.UUID) error {
	// Existence check — the UPDATE matches 0 rows on a missing id, which
	// would otherwise emit user.unverified for a phantom account.
	if _, err := s.store.read.GetUserByID(ctx, id); err != nil {
		return fmt.Errorf("fetching user for unverify: %w", err)
	}

	rows, err := s.store.UnverifyUser(ctx, id)
	if err != nil {
		return fmt.Errorf("unverifying user: %w", err)
	}
	if rows == 0 {
		// Already unverified — the UPDATE's AND verified predicate is the
		// atomic authority (a stale replica could show verified=false while
		// the primary still holds the badge). Skip the webhook/email.
		return nil
	}

	s.enqueueUserSearchIndex(id)

	s.emitWebhook(ctx, "user.unverified", map[string]any{
		"user_id":       id,
		"unverified_by": adminID,
	})

	s.enqueueVerificationEmail(ctx, id, "verification_revoked",
		"Your profile verification was removed",
		"Your JapaConnect profile verification badge has been removed.\n")

	return nil
}

// enqueueVerificationEmail notifies the user of a badge grant/revocation via
// an email:send task through the shared enqueuer. Best-effort — the badge
// state change is already persisted, so delivery failures are only logged.
func (s *Service) enqueueVerificationEmail(ctx context.Context, userID pgtype.UUID, kind, subject, body string) {
	if s.enqueuer == nil {
		return
	}

	email, err := s.GetUserEmail(ctx, userID)
	if err != nil || email == "" {
		slog.Warn("users: fetch email for verification notify",
			"user_id", userID.String(), "error", err)
		return
	}

	// ADR-055: template_slug routes through the DB-template chain so admins
	// can customize the badge emails; subject/body remain the caller-body
	// fallback when the template row is missing/inactive. kind matches the
	// seeded slug (verification_granted / verification_revoked).
	supportURL := ""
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
			"support_url": supportURL,
		},
	})
	if err != nil {
		slog.Error("users: marshal verification email payload", "error", err)
		return
	}

	if err := s.enqueuer.Enqueue(worker.TypeEmailSend, payload); err != nil {
		slog.Error("users: enqueue verification email", "to", email, "error", err)
	}
}
