package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jedafe/japa/internal/brand"
	"github.com/jedafe/japa/internal/buymeacoffee"

	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/academy"
	"github.com/jedafe/japa/internal/academy/creator"
	"github.com/jedafe/japa/internal/achievement"
	"github.com/jedafe/japa/internal/admin"
	"github.com/jedafe/japa/internal/adsselfserve"
	"github.com/jedafe/japa/internal/advancedanalytics"
	"github.com/jedafe/japa/internal/advertising"
	"github.com/jedafe/japa/internal/affiliate"
	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/ama"
	"github.com/jedafe/japa/internal/analytics"
	"github.com/jedafe/japa/internal/appeals"
	"github.com/jedafe/japa/internal/appointmentalert"
	"github.com/jedafe/japa/internal/arrivalchecklist"
	"github.com/jedafe/japa/internal/assessment"
	"github.com/jedafe/japa/internal/atproto"
	"github.com/jedafe/japa/internal/attestationguide"
	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/blog"
	"github.com/jedafe/japa/internal/bookmarkfolders"
	"github.com/jedafe/japa/internal/bots"
	"github.com/jedafe/japa/internal/calendar"
	"github.com/jedafe/japa/internal/campaign"
	"github.com/jedafe/japa/internal/catalog"
	"github.com/jedafe/japa/internal/cdn"
	"github.com/jedafe/japa/internal/checklist"
	"github.com/jedafe/japa/internal/comments"
	"github.com/jedafe/japa/internal/communitylocator"
	"github.com/jedafe/japa/internal/comparison"
	"github.com/jedafe/japa/internal/comparison/resolver"
	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/content/grounding"
	"github.com/jedafe/japa/internal/contentimport"
	"github.com/jedafe/japa/internal/control"
	"github.com/jedafe/japa/internal/costofliving"
	"github.com/jedafe/japa/internal/coupons"
	"github.com/jedafe/japa/internal/credentialchecker"
	"github.com/jedafe/japa/internal/crscalculator"
	"github.com/jedafe/japa/internal/csrf"
	"github.com/jedafe/japa/internal/customfields"
	"github.com/jedafe/japa/internal/cvformatter"
	"github.com/jedafe/japa/internal/dataexport"
	"github.com/jedafe/japa/internal/dataimport"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/desktopauth"
	"github.com/jedafe/japa/internal/devices"
	"github.com/jedafe/japa/internal/digest"
	"github.com/jedafe/japa/internal/docs"
	"github.com/jedafe/japa/internal/drafts"
	"github.com/jedafe/japa/internal/ecaguide"
	"github.com/jedafe/japa/internal/email"
	emailtemplates "github.com/jedafe/japa/internal/email/templates"
	errtracking "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/features"
	"github.com/jedafe/japa/internal/federation"
	"github.com/jedafe/japa/internal/feed"
	"github.com/jedafe/japa/internal/follows"
	"github.com/jedafe/japa/internal/forum"
	"github.com/jedafe/japa/internal/fx"
	"github.com/jedafe/japa/internal/gamification"
	"github.com/jedafe/japa/internal/gates"
	"github.com/jedafe/japa/internal/gdpr"
	"github.com/jedafe/japa/internal/geoip"
	"github.com/jedafe/japa/internal/honcho"
	"github.com/jedafe/japa/internal/housingguide"
	"github.com/jedafe/japa/internal/i18n"
	"github.com/jedafe/japa/internal/impersonation"
	"github.com/jedafe/japa/internal/intelligence/curator"
	"github.com/jedafe/japa/internal/intelligence/dedup"
	"github.com/jedafe/japa/internal/intelligence/events"
	"github.com/jedafe/japa/internal/intelligence/extractassist"
	"github.com/jedafe/japa/internal/intelligence/extractor"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	intel_fetcher "github.com/jedafe/japa/internal/intelligence/fetcher"
	intel_handlers "github.com/jedafe/japa/internal/intelligence/handlers"
	intel_probe "github.com/jedafe/japa/internal/intelligence/probe"
	"github.com/jedafe/japa/internal/intelligence/promoter"
	"github.com/jedafe/japa/internal/intelligence/scheduler"
	"github.com/jedafe/japa/internal/intelligence/sources"
	intel_stores "github.com/jedafe/japa/internal/intelligence/stores"
	"github.com/jedafe/japa/internal/interactions"
	"github.com/jedafe/japa/internal/japastage"
	"github.com/jedafe/japa/internal/jce"
	"github.com/jedafe/japa/internal/jobs"
	"github.com/jedafe/japa/internal/languagetesthub"
	"github.com/jedafe/japa/internal/linkpreview"
	"github.com/jedafe/japa/internal/literals"
	"github.com/jedafe/japa/internal/mcp"
	"github.com/jedafe/japa/internal/media"
	"github.com/jedafe/japa/internal/mentions"
	"github.com/jedafe/japa/internal/mentorship"
	"github.com/jedafe/japa/internal/menus"
	mw "github.com/jedafe/japa/internal/middleware"
	"github.com/jedafe/japa/internal/mutualaid"
	"github.com/jedafe/japa/internal/newsletter"
	"github.com/jedafe/japa/internal/nextactions"
	"github.com/jedafe/japa/internal/notifications"
	"github.com/jedafe/japa/internal/onboarding"
	"github.com/jedafe/japa/internal/opencollective"
	"github.com/jedafe/japa/internal/organizations"
	"github.com/jedafe/japa/internal/pagebuilder"
	"github.com/jedafe/japa/internal/pagespeed"
	"github.com/jedafe/japa/internal/participation"
	"github.com/jedafe/japa/internal/payments"
	"github.com/jedafe/japa/internal/personas"
	"github.com/jedafe/japa/internal/planninggroups"
	"github.com/jedafe/japa/internal/pofcalculator"
	"github.com/jedafe/japa/internal/publicapi"
	"github.com/jedafe/japa/internal/rag"
	"github.com/jedafe/japa/internal/rbac"
	"github.com/jedafe/japa/internal/recommendations"
	"github.com/jedafe/japa/internal/redirects"
	"github.com/jedafe/japa/internal/referral"
	"github.com/jedafe/japa/internal/remittance"
	"github.com/jedafe/japa/internal/renderer"
	"github.com/jedafe/japa/internal/reports"
	"github.com/jedafe/japa/internal/reviews"
	"github.com/jedafe/japa/internal/roadmap"
	rsspkg "github.com/jedafe/japa/internal/rss"
	rssmodel "github.com/jedafe/japa/internal/rss/model"
	"github.com/jedafe/japa/internal/scamalert"
	"github.com/jedafe/japa/internal/scholarships"
	"github.com/jedafe/japa/internal/search"
	"github.com/jedafe/japa/internal/seo"
	"github.com/jedafe/japa/internal/servicedir"
	"github.com/jedafe/japa/internal/sidebars"
	"github.com/jedafe/japa/internal/sopgenerator"
	"github.com/jedafe/japa/internal/spaces"
	"github.com/jedafe/japa/internal/spam"
	"github.com/jedafe/japa/internal/stablecoin"
	"github.com/jedafe/japa/internal/stablecoin/crossmint"
	"github.com/jedafe/japa/internal/stock"
	"github.com/jedafe/japa/internal/story"
	"github.com/jedafe/japa/internal/studio"
	"github.com/jedafe/japa/internal/tags"
	"github.com/jedafe/japa/internal/taxcalculator"
	"github.com/jedafe/japa/internal/tickets"
	"github.com/jedafe/japa/internal/tiers"
	"github.com/jedafe/japa/internal/tips"
	"github.com/jedafe/japa/internal/toollink"
	"github.com/jedafe/japa/internal/travel"
	"github.com/jedafe/japa/internal/trending"
	"github.com/jedafe/japa/internal/umami"
	"github.com/jedafe/japa/internal/universities"
	"github.com/jedafe/japa/internal/university_courses"
	"github.com/jedafe/japa/internal/users"
	"github.com/jedafe/japa/internal/valkey"
	"github.com/jedafe/japa/internal/verification"
	"github.com/jedafe/japa/internal/video"
	"github.com/jedafe/japa/internal/visaroutes"
	"github.com/jedafe/japa/internal/visatimeline"
	"github.com/jedafe/japa/internal/visitor"
	"github.com/jedafe/japa/internal/wallet"
	"github.com/jedafe/japa/internal/wallet/payout"
	"github.com/jedafe/japa/internal/webhooks"
	"github.com/jedafe/japa/internal/websocket"
	"github.com/jedafe/japa/internal/widgets"
	"github.com/jedafe/japa/internal/wiki"
	"github.com/jedafe/japa/internal/worker"
	"github.com/jedafe/japa/internal/workerv2"
	"github.com/valkey-io/valkey-go/valkeycompat"
)

// calendarProcessorAdapter adapts calendar.Service to the
// worker.CalendarProcessor interface, converting the staleness sweep's
// entry shape between the two packages (identical structs kept separate
// because the calendar package transitively imports the worker package).
type calendarProcessorAdapter struct {
	svc *calendar.Service
}

func (a calendarProcessorAdapter) FlagStaleEntries(ctx context.Context) ([]worker.CalendarStaleEntry, error) {
	stale, err := a.svc.FlagStaleEntries(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]worker.CalendarStaleEntry, 0, len(stale))
	for _, se := range stale {
		out = append(out, worker.CalendarStaleEntry{ID: se.ID, Title: se.Title})
	}

	return out, nil
}

func (a calendarProcessorAdapter) SendReminders(ctx context.Context) (int, error) {
	return a.svc.SendReminders(ctx)
}

// closers holds cleanup functions registered during NewServer that must be
// invoked during application shutdown to release background goroutines
// (e.g. the settings cache cleanup loop). Shutdown() drains them once.
var closers []func()

// Shutdown invokes all registered cleanup functions. Call this during
// application shutdown after the HTTP server has stopped accepting requests.
// It is safe to call multiple times.
var shutdownOnce sync.Once

// Shutdown is an exported function.
// oga9SyncAdapter adapts the sync service's result-returning PullSync to the
// worker package's primitive interface (ADR-141) — worker must not import
// feature packages, so the adaptation lives at the wiring site.
type oga9SyncAdapter struct {
	sync *communitylocator.SyncService
}

func (a oga9SyncAdapter) PullSync(ctx context.Context) error {
	_, err := a.sync.PullSync(ctx)
	return err
}

func Shutdown() {
	shutdownOnce.Do(func() {
		for _, fn := range closers {
			fn()
		}
	})
}

type studioReviewHookLike interface {
	OnStudioReviewApproved(ctx context.Context, reviewID, reviewerID pgtype.UUID) error
	OnStudioReviewRejected(ctx context.Context, reviewID, reviewerID pgtype.UUID) error
}

// multiStudioReviewHook calls every registered studio review hook so the
// campaign service can keep campaign_items in sync alongside the core studio
// publishing/rejection logic.
type multiStudioReviewHook struct {
	hooks []studioReviewHookLike
}

func (m *multiStudioReviewHook) OnStudioReviewApproved(ctx context.Context, reviewID, reviewerID pgtype.UUID) error {
	var errs []error

	for _, h := range m.hooks {
		if err := h.OnStudioReviewApproved(ctx, reviewID, reviewerID); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

func (m *multiStudioReviewHook) OnStudioReviewRejected(ctx context.Context, reviewID, reviewerID pgtype.UUID) error {
	var errs []error

	for _, h := range m.hooks {
		if err := h.OnStudioReviewRejected(ctx, reviewID, reviewerID); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

// NewServer creates a fully configured Chi router with middleware and routes.
// composeFetchSearchTimeout bounds the external-search discovery call for
// freeform Studio composition. Result-page fetches carry their own crawler
// client timeouts inside the composer.
const composeFetchSearchTimeout = 20 * time.Second

func NewServer(database *db.DB, cfg *config.Config) *chi.Mux {
	// Initialize error tracking (Section 27 — GlitchTip).
	errtracking.InitGlitchTip(cfg.GlitchtipDSN, cfg.ReleaseSHA, cfg.Env)

	r := chi.NewRouter()
	RegisterMiddleware(r)

	// Explicitly non-production deployments are never indexed: robots.txt
	// serves a blanket Disallow: / (see RobotsHandler) and every response
	// carries X-Robots-Tag: noindex so stage/dev content cannot leak into
	// search indexes even when linked externally. Fails open — an unset or
	// unrecognized JC_ENV is treated as indexable.
	if cfg.BlocksIndexing() {
		r.Use(noindexMiddleware)
	}

	// Open GeoIP database (graceful if missing - server still works).
	// The middleware runs on every request so downstream handlers can
	// read geo context via geoip.FromContext. Wired from day one to
	// avoid retrofitting every handler later.
	geoipReader, err := geoip.NewReader(cfg.GeoIPDBPath)
	if err != nil {
		slog.Warn("geoip database not loaded", "error", err)
	}

	// Optional GeoLite2-Anonymous-IP database (Section 37 is_vpn). Loaded
	// eagerly when a path is configured; the response field stays gated on
	// the geoip.anonymous_ip feature flag until an operator turns it on.
	if cfg.GeoIPAnonDBPath != "" {
		if aerr := geoipReader.LoadAnonymousDB(cfg.GeoIPAnonDBPath); aerr != nil {
			slog.Warn("geoip anonymous-IP database not loaded",
				"path", cfg.GeoIPAnonDBPath, "error", aerr)
		}
	}

	r.Use(geoip.Middleware(geoipReader))

	// Give auth a geoip-backed "City, Country" resolver for login_alert
	// emails. A func injection keeps the auth→geoip dependency inverted —
	// geoip already imports auth for AuthenticatedUser, so a direct import
	// in auth would cycle.
	auth.SetGeoLocator(func(ctx context.Context) (string, bool) {
		g := geoip.FromContext(ctx)
		if !g.IsValid {
			return "", false
		}
		switch {
		case g.City != "" && g.CountryName != "":
			return g.City + ", " + g.CountryName, true
		case g.CountryName != "":
			return g.CountryName, true
		case g.Subdivision != "" && g.CountryCode != "":
			return g.Subdivision + ", " + g.CountryCode, true
		}
		return "", false
	})

	// GeoIP updater for the maintenance: update_geoip_db task.
	// Created here and registered with the worker so the Asynq handler
	// can atomically swap in a fresh MaxMind database weekly.
	geoipUpdater := geoip.NewUpdater(cfg.MaxmindAccountID, cfg.MaxmindLicenseKey, cfg.GeoIPDBPath, geoipReader)
	if cfg.GeoIPAnonDBPath != "" {
		geoipUpdater.AddAnonymousTarget(cfg.GeoIPAnonDBPath, geoipReader)
	}
	worker.RegisterGeoIPUpdater(geoipUpdater)

	// Register site name for worker handlers (RSS feeds, LLMS.txt, emails) and
	// the process-wide brand package used by services without a SiteName param.
	worker.RegisterSiteName(cfg.SiteName)
	brand.Set(cfg.SiteName)

	// IP block middleware — reject blocked IPs before they reach any handler.
	// Resolves the client IP internally via clientip.FromRequest (trusted-proxy
	// model, JEOS Section 37) and runs before all other middleware and route
	// handlers.
	r.Use(spam.IPBlockMiddleware(database))

	// Legacy forum path rewrite — /api/v1/forum* requests are rewritten to
	// /api/v1/thread* before routing so existing API consumers keep working.
	r.Use(mw.LegacyForumPathRewrite)

	h := NewHandler(database)

	// JWT key rotation — keys are persisted in the jwt_signing_keys table
	// (§02) so they survive server restarts. On first boot (empty table),
	// the key is seeded from JC_JWT_SECRET (or a random dev key) and
	// persisted. On subsequent boots, keys are loaded from the DB.
	var signingKey []byte
	if cfg.JWTSecret != "" {
		signingKey = []byte(cfg.JWTSecret)
	} else {
		signingKey = make([]byte, 32)
		if _, err := rand.Read(signingKey); err != nil {
			slog.Error("generating random JWT key", "error", err)
		}

		slog.Warn("using random JWT key — sessions will not persist across restarts", "key_id", cfg.JWTKeyID)
	}

	kr := auth.NewKeyRotation(cfg.JWTKeyID, signingKey)

	// Load persisted signing keys from the database. If the table has
	// active keys, they replace the env-derived key. If the table is empty
	// (first boot), the env-derived key is persisted for future restarts.
	jwtKeyStore := auth.NewJWTKeyStore(database)
	if err := kr.LoadFromDB(context.Background(), jwtKeyStore); err != nil {
		slog.Error("loading JWT signing keys from DB, using env key", "error", err)
	} else if len(kr.Keys) > 0 {
		slog.Info("loaded JWT signing keys from DB", "count", len(kr.Keys), "current_kid", kr.CurrentKeyID)
	} else {
		slog.Info("no JWT signing keys in DB, persisting env key", "kid", cfg.JWTKeyID)

		if err := kr.PersistKey(context.Background(), jwtKeyStore, cfg.JWTKeyID, signingKey); err != nil {
			slog.Error("persisting JWT signing key to DB", "error", err)
		}
	}

	// Valkey client for cache, rate limiting, edit locks, brute-force
	// tracking, and space unread counters. Created with graceful fallback
	// so the server boots even when Valkey is unreachable. Password, DB
	// number, pool size, timeouts, and TLS are configurable via JC_ env
	// vars (Rule 3) so the client can authenticate to a protected Valkey
	// instance in production.
	vkClient := valkey.NewWithFallbackConfig(valkey.ClientConfig{
		Addr:          cfg.RedisAddr,
		Password:      cfg.RedisPassword,
		DB:            cfg.RedisDB,
		PoolSize:      cfg.RedisPoolSize,
		DialTimeoutMs: cfg.RedisDialTimeoutMs,
		ReadTimeoutMs: cfg.RedisReadTimeoutMs,
		TLSEnabled:    cfg.RedisTLSEnabled,
	})

	slog.Info("valkey client created", "addr", cfg.RedisAddr)

	// Spam pipeline — multi-layer content safety checks (IP reputation,
	// rate limiting, content hash, censored words, link analysis, user
	// age, content length). Used by content creation and DM handlers.
	spamStore := spam.NewStore(database)
	spamPipeline := spam.NewPipeline(spamStore, vkClient, database)

	// Bookmark Folders subsystem — first-class named folders (distinct from
	// bookmarks.folder, a free-text column).
	bookmarkFoldersService := bookmarkfolders.NewService(database)
	bookmarkFoldersHandlers := bookmarkfolders.NewHandlers(bookmarkFoldersService)

	// §50 Default bookmark folders are pre-seeded at registration.
	defaultFolderResolver := bookmarkFoldersService.Resolver()

	// Auth handlers and DB store
	authStore := auth.NewDBStore(database)
	bruteForce := auth.NewValkeyBruteForceStore(vkClient.Redis(), auth.DefaultFailWindow)
	authHandlers := &auth.AuthHandlers{
		DB:                  authStore,
		Queries:             authStore.Queries(),
		Database:            database,
		KeyRotation:         kr,
		BruteForce:          bruteForce,
		Policy:              auth.DefaultPasswordPolicy(),
		VKClient:            vkClient,
		SiteName:            cfg.SiteName,
		SiteURL:             cfg.SiteURL,
		SupportURL:          cfg.SiteURL + "/contact",
		CookieDomain:        cfg.CookieDomain,
		CookiePrefix:        cfg.CookiePrefix,
		SecureCookies:       cfg.IsProduction(),
		DefaultFolderSetter: defaultFolderResolver,
		OwnerEmail:          cfg.OwnerEmail,
	}

	// TOTP 2FA handlers — uses the same auth store for TOTP credential storage.
	totpStore := auth.NewTOTPStore(database)
	totpHandlers := &auth.TOTPHandlers{Store: totpStore, Queries: gen.New(database.Writer), KeyRotation: kr, Redis: vkClient.Redis()}

	// OAuth social login handlers — provider config from environment.
	// Read Apple private key content from file if configured.
	var applePrivateKeyPEM string

	if cfg.OAuthApplePrivateKeyPath != "" {
		data, err := os.ReadFile(cfg.OAuthApplePrivateKeyPath)
		if err != nil {
			slog.Warn("failed to read Apple private key file", "path", cfg.OAuthApplePrivateKeyPath, "error", err)
		} else {
			applePrivateKeyPEM = string(data)
		}
	}

	oauthCfg := auth.OAuthConfig{
		GoogleClientID:     cfg.OAuthGoogleID,
		GoogleClientSecret: cfg.OAuthGoogleSecret,
		GitHubClientID:     cfg.OAuthGitHubID,
		GitHubClientSecret: cfg.OAuthGitHubSecret,
		AppleClientID:      cfg.OAuthAppleClientID,
		AppleTeamID:        cfg.OAuthAppleTeamID,
		AppleKeyID:         cfg.OAuthAppleKeyID,
		ApplePrivateKeyPEM: applePrivateKeyPEM,
		FacebookAppID:      cfg.OAuthFacebookAppID,
		FacebookAppSecret:  cfg.OAuthFacebookAppSecret,
		OGA9ClientID:       cfg.OAuthOGA9ClientID,
		OGA9ClientSecret:   cfg.OAuthOGA9ClientSecret,
		OGA9BaseURL:        cfg.OAuthOGA9BaseURL,
		RedirectBase:       cfg.OAuthRedirectBase,
	}
	oauthStore := auth.NewOAuthStore(database)
	authQueries := gen.New(database.Writer)
	oauthHandlers := &auth.OAuthHandlers{
		Config:              oauthCfg,
		Store:               oauthStore,
		Queries:             authQueries,
		KeyRot:              kr,
		FrontendBaseURL:     cfg.SiteURL,
		CookieDomain:        cfg.CookieDomain,
		CookiePrefix:        cfg.CookiePrefix,
		SecureCookies:       cfg.IsProduction(),
		DefaultFolderSetter: defaultFolderResolver,
		OwnerEmail:          cfg.OwnerEmail,
	}

	// Feature flag checker — uses Valkey L2 cache for cross-instance
	// consistency (Section 42: jc:flags:{}:{flag_key}, TTL 5min).
	featureChecker := features.New(database, vkClient.Redis())
	closers = append(closers, featureChecker.Close)

	// RBAC resolver and store for permission checks at the router level.
	// The resolver uses Valkey as L2 cache (shared across server instances)
	// with in-memory L1 as the fastest path.
	rbacResolver := rbac.New(database, vkClient.Redis())
	rbacStore := rbac.NewStore(database)
	rbacStore.SetRBAC(rbacResolver)

	// RBAC admin management handlers.
	rbacHandlers := rbac.NewHandlers(rbacStore, rbacResolver)
	rbacHandlers.SetOwnerEmail(cfg.OwnerEmail)

	// §03 owner amendment: the JC_OWNER_EMAIL account is the platform owner.
	// The promoter grants super_admin membership at registration; the
	// boot-time reconciliation below re-asserts it for accounts that existed
	// before the env var was configured.
	ownerPromoter := &superAdminPromoter{q: authQueries, r: rbacResolver}
	authHandlers.SetOwnerPromoter(ownerPromoter)
	oauthHandlers.OwnerPromoter = ownerPromoter

	if cfg.OwnerEmail != "" {
		if owner, err := authQueries.GetUserByEmail(context.Background(), cfg.OwnerEmail); err == nil && owner.ID.Valid {
			if err := ownerPromoter.PromoteToSuperAdmin(context.Background(), owner.ID); err != nil {
				slog.Warn("owner reconciliation: failed to ensure super_admin membership", "error", err)
			} else {
				slog.Info("owner reconciliation: super_admin membership verified", "email", cfg.OwnerEmail)
			}
		}
	}

	// Permission bootstrap is now handled by migration 000099_seed_data.sql.
	// The runtime bootstrap path was removed per AUDIT-BE-039 to avoid
	// maintaining two independent permission seeds.

	// Intelligence store — created early so the custom-field and university
	// handlers can mark human edits as intel editorial overrides.
	intelStores := intel_stores.NewStore(database)

	// Custom field and form subsystem (Section 06).
	cfService := customfields.NewService(database)
	cfService.SetCache(vkClient.Redis()) // BUG-016: cache field-level RBAC checks

	// CF8: membership add/remove flushes the member's cached field permission
	// sets so grant changes are visible immediately (not after the TTL).
	rbacHandlers.SetFieldPermissionCacheInvalidator(cfService)

	embedResolver := customfields.NewEmbedResolver()
	cfHandlers := customfields.NewHandlers(cfService, embedResolver)
	cfHandlers.SetRBAC(rbacResolver) // SEC-005: field-level RBAC enforcement
	// Intel editorial-override marking: human CFV edits on an intel-linked
	// entity (university spaces) join its overrides set so a re-crawl
	// never reverts them.
	cfHandlers.SetIntelOverrideMarker(&intelOverrideMarker{store: intelStores})

	// Template literal catalog — shared by admin, content, and pagebuilder.
	literalsCatalog := literals.NewCatalog(gen.New(database.Reader), vkClient.Redis())
	literalsHandlers := literals.NewHandlers(literalsCatalog)
	bookmarkFoldersHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in folder names

	// Content subsystem (Section 14 — Content Type System). Service created
	// early because spaces/blog handlers below need it for their
	// content-related sub-resources (space content/pinned, blog post CRUD).
	contentService := content.NewService(database)
	contentService.SetFolderResolver(defaultFolderResolver)
	contentService.SetCatalog(literalsCatalog)

	// Spaces subsystem (Section 05 — Geo-First Space System).
	spaceService := spaces.NewService(database)
	spaceUnread := spaces.NewUnreadCounter(vkClient)
	spaceHandlers := spaces.NewHandlers(spaceService, spaceUnread, contentService)
	spaceHandlers.SetFeatureChecker(featureChecker) // §42: space content listings prune gated types

	// Register space auto-populate processor for the worker's space:auto_populate task.
	spaceAutoPopulateAdapter := spaces.NewProcessorAdapter(spaceService)
	worker.RegisterSpaceAutoPopulateProcessor(spaceAutoPopulateAdapter)
	// §80 attractions: the adapter doubles as the wiki:seed_attractions
	// processor (it owns the Wikidata fetches, media uploader, and custom
	// fields enricher) and the dry-run candidate lister for the admin route.
	worker.RegisterWikiSeedAttractionsProcessor(spaceAutoPopulateAdapter)
	worker.RegisterWikiFactsProcessor(spaceAutoPopulateAdapter)
	spaceHandlers.SetAttractionSeeder(spaceAutoPopulateAdapter)

	// Geo HTTP handlers — /api/v1/geo/*. The hierarchy endpoints reuse
	// spaceService (countries/states/cities are seeded as spaces).
	geoHandlers := geoip.NewHandlers(geoipReader, spaceService)

	// Feature flags handlers — declared in the outer scope so both the
	// /api/v1 and /control route groups can use them.
	featureHandlers := features.NewHandlers(featureChecker)
	// Caller-scoped flag resolution (unified rollout §5.1): RBAC-backed
	// audience resolver so features.Gate and the flags endpoints can apply
	// group/permission/super_admin overlays per caller.
	featureChecker.SetAudienceResolver(audienceResolverAdapter{rbac: rbacResolver})

	// Ops access gates (§123): super-admin start/stop toggles for admin
	// surfaces via the Coolify API + api_surface flag lockdowns. nil service
	// = no JC_ACCESS_GATES targets = feature off.
	gatesService, err := gates.New(cfg.CoolifyURL, cfg.CoolifyToken, cfg.AccessGatesJSON, featureChecker)
	if err != nil {
		slog.Error("access gates: invalid configuration, feature disabled", "error", err)
	}
	gatesHandlers := gates.NewHandlers(gatesService, rbacResolver)

	// Universities subsystem (Section 39) — read-view over spaces of the
	// University space-type + their custom field values, no dedicated table.
	universitiesHandlers := universities.NewHandlers(spaceService, cfService)
	universitiesHandlers.SetFeatureChecker(featureChecker) // §42: gated types excluded from space counts
	// Intel editorial-override marking for space-column edits (name,
	// country, initials) on intel-linked universities.
	universitiesHandlers.SetIntelOverrideMarker(&intelOverrideMarker{store: intelStores})
	universitiesHandlers.SetIntelOverrideReleaser(&intelOverrideMarker{store: intelStores})
	universitiesHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in universities responses

	// Create Asynq client for enqueuing background tasks (push delivery, etc.)
	asynqClient := worker.NewClient(worker.DefaultConfig())
	// Shared adapter so feature services enqueue real tasks instead of the
	// per-package noopEnqueuer that silently drops them (AUDIT-BE-001).
	taskEnqueuer := worker.NewEnqueuer(asynqClient)
	// Wire the enqueuer into the worker package so task handlers (e.g.
	// payment webhook) can enqueue follow-up tasks like affiliate commission.
	worker.RegisterTaskEnqueuer(taskEnqueuer)

	// Boot-gap (Section 37): a fresh deploy has no GeoIP database until the
	// weekly maintenance task runs (Sunday 02:00 UTC). Kick an immediate
	// update when a configured DB file is missing so geo-aware surfaces work
	// on first boot instead of degrading to defaults for days.
	missingGeoDB := (cfg.GeoIPDBPath != "" && !geoipReader.IsLoaded()) ||
		(cfg.GeoIPAnonDBPath != "" && !geoipReader.AnonymousLoaded())
	if missingGeoDB && cfg.MaxmindLicenseKey != "" {
		err := taskEnqueuer.Enqueue(worker.TypeMaintenanceUpdateGeoIPDB, nil)
		switch {
		case errors.Is(err, asynq.ErrDuplicateTask):
			// Another replica already queued the update — that's the
			// dedupe working, not a failure.
			slog.Info("server: geoip boot update already queued")
		case err != nil:
			slog.Warn("server: geoip boot update enqueue failed", "error", err)
		default:
			slog.Info("server: geoip database missing — enqueued immediate update")
		}
	}

	// Wire enqueuer into services that need async tasks.
	spaceService.SetEnqueuer(taskEnqueuer)
	spaceService.SetValkey(vkClient.Redis()) // VALKEY-001: mute key cache invalidation (Section 52)
	// AUDIT-C4: enqueue university:fetch_logo when an admin sets/changes a
	// university's logo_url via POST/PATCH /admin/universities.
	universitiesHandlers.SetEnqueuer(taskEnqueuer)

	// Wire the ProcessorAdapter for university enrichment (Section 39):
	// - customfields service: upserts founded_year, student_population,
	// official_website_url from Wikidata data
	// - enqueuer: triggers university:fetch_logo when Wikidata returns a logo URL
	// - system user ID: attributes downloaded logos to the platform system
	//   bot (machine identity — the pipeline downloads them, not a staffer)
	spaceAutoPopulateAdapter.SetCustomFieldsEnricher(cfService)
	spaceAutoPopulateAdapter.SetUniversityLogoEnqueuer(taskEnqueuer)

	if sysUID, err := lookupSystemUserID(context.Background(), database); err == nil {
		spaceAutoPopulateAdapter.SetSystemUserID(sysUID)
	} else {
		slog.Warn("server: could not resolve system user for university logo attribution", "error", err)
	}

	// Hot-reloadable system settings (AUDIT-BE-009). Previously config.NewSettings
	// was never instantiated, so documented operational limits were dead and
	// services used compiled-in constants. Instantiate once and inject where limits
	// are read.
	settingsService := config.NewSettings(database, vkClient.Redis())
	closers = append(closers, settingsService.Close)
	// §37 is_vpn: emit the anonymous-IP flag only while the
	// geoip.anonymous_ip feature flag is on (Control → Extensions).
	geoHandlers.SetVPNChecker(func(ctx context.Context) bool {
		return featureChecker.IsEnabled(ctx, "geoip.anonymous_ip")
	})
	contentService.SetSettings(settingsService)
	universitiesHandlers.SetSettings(settingsService) // §43: sitemap quality thresholds for the indexable flag

	// Template-literal platform name: {{Platform_Name}}/{{Tenant_Name}}
	// resolves from the hot-reloadable general.site_name setting (env config
	// fallback). Key must match system-settings-catalog.md.
	literals.SetPlatformNameResolver(func(ctx context.Context) string {
		return settingsService.GetStringOr(ctx, "general.site_name", cfg.SiteName)
	})

	// Unified user tier service (regular/pro/business + staff tiers). Resolves
	// effective tier from user_groups, syncs users.profile_type, and enforces
	// per-tier limits. Wired into users, organizations, public API, and
	// registration handlers.
	tierService := tiers.NewService(database)

	// BL-014: apply the configurable iframe embed allowlist from system_settings
	// at startup. The content sanitizer reads this list at render time under a
	// read lock, so a later settings change requires a process restart or a
	// dedicated reload hook. Empty/unset restores the compiled-in defaults.
	iframeHostsCSV := settingsService.GetStringOr(context.Background(), "content.sanitization.allowed_iframe_hosts", "")
	if iframeHostsCSV != "" {
		content.SetAllowedIframeHosts(strings.Split(iframeHostsCSV, ","))
	}

	// Content Reports & Flagging subsystem (Section 51).
	reportsService := reports.NewService(database, settingsService, vkClient.Redis())
	reportsService.SetRBACResolver(rbacResolver)
	reportsHandlers := reports.NewHandlers(reportsService)
	reportsHandlers.SetEnqueuer(taskEnqueuer)

	// Content HTTP handlers (Service created earlier, above spaceService).
	contentHandlers := content.NewHandlers(contentService)
	contentHandlers.SiteURL = cfg.SiteURL
	contentHandlers.SetSpamPipeline(spamPipeline)
	contentHandlers.SetSettings(settingsService)
	contentHandlers.SetFeatureChecker(featureChecker) // list.enabled reads feature_flags

	// Renderer subsystem (Section 15 — Block Editor SSR).
	// The script path is validated against the allowlist root
	// (JC_RENDERER_SCRIPT_ROOT or ./scripts/tiptap-ssr) inside renderer.New.
	// A misconfigured path is logged and the renderer is left nil; the
	// route below registers a 503 stub handler so SSR requests fail
	// gracefully instead of nil-dereferencing (BUG-002).
	rendererInstance, err := renderer.New("scripts/tiptap-ssr.ts", vkClient)
	if err != nil {
		slog.Error("renderer init failed, SSR disabled", "error", err)

		rendererInstance = nil
	}

	var rendererHandlers *renderer.Handlers
	if rendererInstance != nil {
		rendererHandlers = renderer.NewHandlers(rendererInstance)
	}

	// Link preview subsystem (Section 15 — Link Preview Fetch).
	linkPreviewFetcher := linkpreview.NewFetcher(nil, vkClient)
	linkPreviewFetcher.SetSettings(settingsService) // SEC-013: configurable fetch timeout
	linkPreviewHandlers := linkpreview.NewHandlers(linkPreviewFetcher)

	// Register link preview processor for the worker's link_preview_fetch task.
	linkPreviewAdapter := linkpreview.NewProcessorAdapter(linkPreviewFetcher)
	worker.RegisterLinkPreviewProcessor(linkPreviewAdapter)
	worker.RegisterSourceLinkPreviewer(&sourceLinkPreviewAdapter{fetcher: linkPreviewFetcher})

	// Follow System subsystem (Section 31 — Follow System).
	followService := follows.NewService(database)
	spaceService.SetFollowCacheInvalidator(followService.InvalidateEntityFollowers)
	followHandlers := follows.NewHandlers(followService)
	// L3: wire Valkey for is_following read-through cache (60s TTL).
	followService.SetValkey(vkClient.Redis())
	// H3: route space follow through the generic follows service for
	// consistent auto-join (BL-010) and notification dispatch.
	spaceHandlers.SetFollowToggleService(followService)
	spaceHandlers.SetPermCacheInvalidator(rbacResolver)
	spaceHandlers.SetPermissionChecker(rbacResolver)

	// ActivityPub Federation subsystem (Section 126 — ActivityPub
	// Federation, ADR-138). Public AP surface lives at root under
	// /federation/* and /.well-known/*; member opt-in + admin management
	// under /api/v1. feature.federation gates the whole surface.
	//
	// Federation identifiers and atproto DIDs must be absolute URLs. Prefer
	// the dedicated public-API base; when it is unset, an explicitly configured
	// §120 MCP public URL is the fallback — that variable is defined as the
	// public origin of this same API host. Derived config defaults are not
	// trusted with permanent identifiers. Without this fallback a stock
	// docker-compose boot silently minted relative
	// ActivityPub ids and left the mini-PDS permanently misconfigured.
	apiPublicBase := effectiveAPIPublicBase(cfg)
	federationService := federation.NewService(database, federation.Config{
		APIBase:      apiPublicBase,
		SiteBase:     cfg.SiteURL,
		HandleDomain: cfg.FederationDomain,
		Version:      cfg.DeploymentVersion,
	})
	federationService.SetSettings(settingsService)
	federationService.SetValkey(vkClient.Redis())
	federationService.SetFlags(featureChecker) // §42: prune flag-gated content types from AP projections
	worker.RegisterFederationService(federationService)

	// §126: member-created spaces entering the public envelope auto-provision
	// their Group actor. Feature-gated; ineligible spaces (opted out, not
	// public, non-custom) resolve to a no-op so space writes never fail on
	// federation state.
	spaceService.SetGroupProvisioner(func(ctx context.Context, spaceID pgtype.UUID) error {
		if !featureChecker.IsEnabled(ctx, "feature.federation") {
			return nil
		}
		if _, err := federationService.ProvisionGroupActor(ctx, spaceID, pgtype.UUID{}); err != nil {
			if errors.Is(err, federation.ErrConflict) {
				return nil // space not in the Group envelope
			}
			return err
		}
		return nil
	})
	federationHandlers := federation.NewHandlers(federationService)

	atprotoService := atproto.NewService(database, atproto.Config{
		PDSURL:                 cfg.ATProtoPDSURL,
		APIBase:                apiPublicBase,
		SiteBase:               cfg.SiteURL,
		HandleDomain:           cfg.ATProtoHandleDomain,
		RelayURL:               cfg.ATProtoRelayURL,
		PLCURL:                 cfg.ATProtoPLCURL,
		JetstreamURL:           cfg.ATProtoJetstreamURL,
		AppViewURL:             cfg.ATProtoAppViewURL,
		JWTSecret:              cfg.JWTSecret,
		InboundRetentionDays:   cfg.ATProtoInboundRetentionDays,
		SessionRetentionDays:   cfg.ATProtoSessionRetentionDays,
		OAuthReuseGraceSeconds: cfg.ATProtoOAuthReuseGraceSecs,
		OAuthLocalhostClients:  cfg.ATProtoOAuthLocalhostClients,
	})
	atprotoService.SetValkey(vkClient.Redis())
	atprotoService.SetFlags(featureChecker)     // §42: same federatable-type pruning as AP
	atprotoService.SetSettings(settingsService) // §127 projection floor (federation.min_posts_discoverable)
	worker.RegisterAtprotoService(atprotoService)
	atprotoHandlers := atproto.NewHandlers(atprotoService)
	atprotoHandlers.SetCookiePrefix(cfg.CookiePrefix)

	// BUG-003: wire the space posting-permission checker into the content
	// handler so CreateContent enforces the space's posting_perm axis
	// (Section 05 lines 145-154). The PermChecker is wired after
	// usersService is created (the "verified" axis needs email status).
	spacePostChecker := spaces.NewPostCheckerAdapter(spaceService)
	spacePostChecker.PermChecker = rbacResolver
	contentHandlers.SetSpacePostChecker(spacePostChecker)
	contentService.SetSpaceChecker(spacePostChecker)

	// Wire the space keyword matcher for auto-assigning content to spaces
	// based on title keyword matching (Section 05 — geo-first space system).
	contentHandlers.SetSpaceMatcher(spaceService)

	// General Tags subsystem (Sections 08, 49) — distinct from forum_tags.
	// Composes contentService + followService directly.
	tagsService := tags.NewService(database)
	// Metadata-worker keywords can be the first writer of source keywords —
	// materialize their directory tags there too, not only on propose/approve.
	worker.RegisterSourceTagEnsurer(sourceTagEnsurerAdapter{svc: tagsService})
	tagsHandlers := tags.NewHandlers(tagsService, contentService, followService)
	tagsHandlers.SetFeatureChecker(featureChecker) // §42: tag content listings prune gated types
	// Wire the RBAC resolver so AddTagModerator/RemoveTagModerator can flush
	// the TARGET user's permission cache after the mutation (Rule 6).
	tagsHandlers.SetPermCacheInvalidator(rbacResolver)
	// Directory-tag CRUD enqueues search:index_entity (entity_type
	// "directory_tag") so the shared tags index stays in sync (§12).
	tagsHandlers.SetAsynqClient(asynqClient)
	// Tag detail embeds tag entity-class field definitions so guests can
	// render labeled field_values — /custom-field-groups is auth-gated.
	tagsHandlers.SetFieldDefLister(cfService)
	// Wire the tag slug resolver so content handlers can accept bulk {tag_slugs} (BUG-006).
	contentHandlers.SetTagResolver(tagSlugResolverAdapter{svc: tagsService})
	// Wire the guide category lister so ListContentTypes returns admin-configured categories.
	contentHandlers.SetGuideCategoryLister(guideCategoryListerAdapter{svc: cfService})
	// Wire the category existence checker so create/update rejects unknown
	// guide_category slugs — an unvalidated value would silently bypass the
	// category's required-field gate at publish time (§14).
	contentService.SetGuideCategoryChecker(guideCategoryCheckerAdapter{svc: cfService})

	// Notification System subsystem (Section 35 — Notification System).
	// Rule 3: VAPID keys come from the centralized config.Config (JC_VAPID_*)
	// rather than ad-hoc os.Getenv inside the notifications package.
	notificationService := notifications.NewServiceWithConfig(database, notifications.PushConfig{
		PrivateKey: cfg.VAPIDPrivateKey,
		PublicKey:  cfg.VAPIDPublicKey,
		Subject:    cfg.VAPIDSubject,
	})
	notificationHandlers := notifications.NewHandlers(notificationService)
	// §05 hub-redesign: space_invite notifications to invitees.
	spaceHandlers.SetNotifier(notificationService)
	// §14: resolve {{...}} literals embedded in notification titles/bodies.
	notificationHandlers.SetLiteralResolver(literalsCatalog)
	// C3: wire follow.received notification dispatch (Section 35). Fire-and-forget
	// per Rule 8 — the adapter ignores the DispatchResult and any error.
	followService.SetNotificationDispatcher(followNotificationAdapter{svc: notificationService})
	// BL-002: wire content mention notification dispatcher (fire-and-forget, Rule 8).
	contentHandlers.SetMentionNotifier(commentNotificationAdapter{svc: notificationService})
	// BUG-004: wire DB-backed privacy checkers for mention filtering
	// (blocks, erased users, private-space membership). Section 15.
	mentionCheckers := mentions.NewDBCheckers(database)
	contentHandlers.SetMentionCheckers(mentionCheckers)

	// Comments subsystem (Section 49 — Unified Comments).
	commentsService := comments.NewService(database)
	commentsService.SetSettings(settingsService)      // BL-009: configurable comment edit window
	commentsService.SetFeatureChecker(featureChecker) // §42: parents on flagged-off types are unreachable
	// §49: derived discussion threads must go through the shared content
	// service — slug uniqueness, field_values defaults, content_spaces, and
	// the require_content_review gate all live there (BUG-008).
	commentsService.SetContentCreator(contentService)
	commentsHandlers := comments.NewHandlers(commentsService)
	commentsHandlers.SetSpamPipeline(spamPipeline)
	// BL-001: wire comment notification dispatcher (fire-and-forget, Rule 8).
	commentsHandlers.SetNotifier(commentNotificationAdapter{svc: notificationService})
	// Wire the Asynq client so comment creation enqueues a content engagement
	// count update (keeps content_scores.comment_count in sync for feed
	// ranking). Ref: Section 32, Guide §21.
	commentsHandlers.SetAsynqClient(asynqClient)
	// BUG-004: wire DB-backed privacy checkers for comment mention filtering.
	commentsService.SetMentionCheckers(mentionCheckers)
	// Wire erased-mention redaction for GDPR/ADR-029 compliance in comment
	// responses (ListComments / GetComment / UpdateComment).
	commentsHandlers.SetMentionCheckers(mentionCheckers)
	// BUG-003: wire the RBAC resolver so DeleteComment can distinguish
	// comments.delete_own (author) from comments.delete_any (moderator).
	commentsHandlers.SetPermissionChecker(rbacResolver)
	// BUG-002: wire the space permission checker so CreateComment enforces
	// the space's commenting_perm (top-level comments) and replying_perm
	// (replies) axes (Section 05 lines 145-154). Reuses the same adapter
	// already wired for content posting checks.
	commentsHandlers.SetSpaceChecker(spacePostChecker)
	// §14: resolve {{...}} literals in comment bodies and discussion thread
	// titles before they reach user-facing responses.
	commentsHandlers.SetLiteralResolver(literalsCatalog)

	// Interactions subsystem (Sections 41, 52 — Blocks & Mutes).
	interactionsService := interactions.NewService(database)
	interactionsService.SetFollowCacheInvalidator(followService.InvalidateFollowing)
	interactionsService.SetValkey(vkClient.Redis()) // VALKEY-001: mute key cache invalidation
	interactionsHandlers := interactions.NewHandlers(interactionsService)

	worker.RegisterSettings(settingsService)
	worker.RegisterFeatureChecker(featureChecker) // intel.enabled + future worker-side reachability reads feature_flags
	worker.RegisterRedis(vkClient.Redis())        // TASK-003: RSS feed caching in Valkey
	// §14: resolve {{...}} literals in worker-generated output (cached RSS
	// feeds, digest emails). The adapter binds a request-independent render
	// context — the worker package can't import literals (import cycle).
	worker.RegisterLiteralResolver(literalResolverAdapter{cat: literalsCatalog})
	// BUG-005: configure the Wiki API rate limiter interval from
	// spaces.wiki_rate_interval_ms (default 2000ms). Hot-reloadable — the
	// worker re-reads the setting on each wiki enrichment task.
	spaces.SetWikiRateInterval(time.Duration(
		settingsService.GetIntOr(context.Background(), "spaces.wiki_rate_interval_ms", 2000),
	) * time.Millisecond)

	// Initialize email provider gateway (ADR-015 — multi-provider failover)
	emailDispatcher := email.NewEmailDispatcher()

	// smtpFallback is re-registered for any category left without a
	// DB-backed provider after each LoadAndRegisterProviders rebuild —
	// including reloads triggered by control-panel CRUD.
	var smtpFallback *email.SMTPProvider

	if smtpProvider, err := email.NewSMTPProvider(); err != nil {
		slog.Warn("email: smtp provider not available", "error", err)
	} else if smtpProvider != nil {
		smtpFallback = smtpProvider
		emailDispatcher.RegisterProvider("transactional", smtpProvider)
		emailDispatcher.RegisterProvider("marketing", smtpProvider)
		slog.Info("email: registered smtp provider")
	}

	worker.RegisterEmailGateway(emailDispatcher)

	// Inject into services with hot-reloadable moderation/ops limits (AUDIT-BE-009).
	spamPipeline.SetSettings(settingsService)
	notificationService.SetAsynqClient(asynqClient)
	notificationService.SetSettings(settingsService)
	notificationService.SetValkey(vkClient)
	notificationService.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in live WS payloads
	// §77: device token reader for notification:send_push mobile fan-out.
	notificationService.SetDeviceTokenLister(gen.New(database.Reader))

	// §127 A5 — Jetstream inbound: remote likes/follows/replies notify via
	// the §35 pipeline; the consumer is a supervised daemon goroutine gated
	// on feature.atproto + JC_ATPROTO_JETSTREAM_URL.
	atprotoService.SetNotifier(notificationService)
	go atprotoService.StartJetstreamConsumer(context.Background())

	// §126 M2 — inbound Follows/Likes/Announces/replies notify via §35;
	// delivery + inbound task kicks go through the worker enqueue seam
	// (federation can't import worker).
	federationService.SetNotifier(notificationService)
	federationService.SetEnqueuer(worker.FederationEnqueuer())
	federationService.SetSpamChecker(spamPipeline) // §126: remote comments through the §41 pipeline

	authHandlers.AsynqClient = asynqClient
	authHandlers.Settings = settingsService
	authHandlers.SetTierManager(tierService)

	oauthHandlers.Settings = settingsService
	oauthHandlers.SetTierManager(tierService)
	oauthHandlers.AsynqClient = asynqClient
	oauthHandlers.SiteName = cfg.SiteName
	oauthHandlers.Clients = auth.NewValkeyOAuthClientStore(vkClient.Redis())
	// SEC-W-015: /auth/step-up accepts Google/Microsoft proof via linked
	// oauth_accounts — resolve providers through the OAuth handlers' store.
	authHandlers.OAuthProviderResolver = oauthHandlers.ResolveProvider

	kr.Settings = settingsService
	contentHandlers.AsynqClient = asynqClient
	// Wire the Asynq client into customfields so SubmitForm can enqueue
	// form:fire_submission_triggers tasks (Section 06, BUG-002).
	cfHandlers.SetAsynqClient(asynqClient)

	authHandlers.Policy = auth.PasswordPolicyFromSettings(context.Background(), settingsService)
	// Wire link preview blacklist fallback from system_settings (AUDIT-BE-010,
	// BE-037, BUG-001). The blacklist is a JSON array of domains stored under
	// 'content.link_preview.blacklist'. This startup load is a fallback for
	// when the settings reader is not wired per-request; the Fetcher also
	// resolves the blacklist per-request via resolveBlacklist (BUG-004).
	if blacklistStr, err := settingsService.GetSetting(context.Background(), "content.link_preview.blacklist"); err == nil && blacklistStr != "" {
		blacklist := linkpreview.ParseBlacklistJSON(blacklistStr)
		if len(blacklist) > 0 {
			linkPreviewFetcher.SetBlacklist(blacklist)
		}

		slog.Info("link preview: blacklist loaded from system_settings", "count", len(blacklist))
	} else {
		slog.Warn("link preview: could not resolve default platform for blacklist", "error", err)
	}

	// Feed System subsystem (Section 32 — Activity Feed / Timeline).
	feedService := feed.NewService(database, vkClient.Redis())
	feedService.SetSettings(settingsService)      // BUG-FEED-004: For-You feed reads feed.for_you_window_days, feed.max_followed_spaces_in_feed, and geo_personalization.enabled from system_settings (Rule 3).
	feedService.SetFeatureChecker(featureChecker) // geo_personalization.enabled reads feature_flags
	feedHandlers := feed.NewHandlers(feedService)
	feedHandlers.SetSettings(settingsService)
	feedHandlers.SetCache(vkClient.Valkey())        // BUG-006: explore feed caching
	feedHandlers.SetCustomFields(cfService)         // journey options from custom fields (Rule 16)
	feedHandlers.SetContentResolver(contentService) // §14: resolve {{...}} literals in feed item titles/excerpts

	// Trending & Discovery subsystem (Phase 28).
	trendingStore := trending.NewStore(database)
	trendingHandlers := trending.NewHandlers(trendingStore)
	trendingHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in trending titles
	trendingHandlers.SetCache(vkClient.Valkey())
	trendingHandlers.SetSettings(settingsService)      // ADR-128: intent_matrix space-type demotion
	trendingHandlers.SetFeatureChecker(featureChecker) // §42: prune disabled-feature content types

	// Recommendation engine (ADR-064a) — geo-aware tool/feature suggestions.
	recommendationsHandlers := recommendations.NewHandlers(settingsService, vkClient.Redis(), trendingStore)
	recommendationsHandlers.SetFeatureChecker(featureChecker) // §42: prune gated content types

	// Register trending processor with worker for background tasks.
	trendingProc := trending.NewProcessor(database, slog.Default())
	trendingProc.SetSettings(settingsService) // BUG-016: configurable scoring weights
	trendingAdapter := trending.NewWorkerAdapter(trendingProc)
	worker.RegisterTrendingProcessor(trendingAdapter)

	// Blog Extension subsystem (Section 24 — Blog Extension).
	blogService := blog.NewService(database)
	blogService.SetFeatureChecker(featureChecker) // §42: cross-type series posts prune gated types
	blogHandlers := blog.NewHandlers(blogService, contentService, cfg.SiteURL, cfg.SiteName)
	// §43 indexability thresholds — honor seo.sitemap.* Control → Settings.
	blogHandlers.SetSettings(settingsService)
	// Wire mention notification dispatch for blog posts (Section 15 / ADR-029).
	// Fire-and-forget per Rule 8.
	blogHandlers.SetMentionNotifier(commentNotificationAdapter{svc: notificationService})
	// Wire erased-mention redaction for GDPR/ADR-029 compliance.
	blogHandlers.SetMentionCheckers(mentionCheckers)
	// Wire RSS cache + on-publish regeneration (Section 24 — rss:regenerate
	// task is enqueued on publish and the live /feed.xml route reads the
	// cached XML from jc:cache:feed:rss:{}). Without these the
	// handler's AsynqClient/Redis are nil, so enqueue is a no-op and every
	// feed request hits the database.
	blogHandlers.SetAsynqClient(asynqClient)
	blogHandlers.SetRedis(vkClient.Redis())
	// Wire spam rate-limit recording so blog post creation counts toward the
	// spam pipeline's rate_limit layer (§41, BUG-004). Without this, a spammer
	// flooding blog posts evades the rate-limit signal.
	blogHandlers.SetSpamRecorder(spamPipeline)
	blogHandlers.SetLiteralCatalog(literalsCatalog) // §14: resolve {{...}} in the live RSS fallback

	// Reviews subsystem (Section 29 — Universal Ratings & Reviews).
	reviewService := reviews.NewService(database)
	reviewHandlers := reviews.NewHandlers(reviewService)
	reviewHandlers.AsynqClient = asynqClient
	reviewHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in review titles/bodies

	// Comparison subsystem (Section 30 — Generic Comparison System).
	comparisonService := comparison.NewService(database)
	comparisonService.SetSettings(settingsService)
	comparisonService.SetContentService(contentService)
	comparisonService.SetTierResolver(tierService)      // jce.comparisons.max_per_day.{tier} quota
	comparisonService.SetFeatureChecker(featureChecker) // feature.jce.nested_items

	comparisonService.SetValkey(vkClient.Redis())

	// jceResolver is populated below once all backing services are available.

	comparisonHandlers := comparison.NewHandlers(comparisonService)
	comparisonHandlers.SiteURL = cfg.SiteURL
	comparisonHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in comparison titles/descriptions
	contentHandlers.SetComparisonJSONLDResolver(comparisonService)

	// Organization system (Section 07).
	orgService := organizations.NewServiceWithSettings(database, settingsService)
	orgService.SetTierResolver(tierService)
	orgService.SetValkeyCache(vkClient.Redis()) // jc:org:profile / jc:org:list read-through cache
	orgService.SetAsynqClient(asynqClient)      // BUG-018: invitation email:send tasks
	orgService.SetSiteURL(cfg.SiteURL)          // absolute accept links in invitation emails
	orgHandlers := organizations.NewHandlers(orgService, followService, contentService)
	orgHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in org responses
	orgHandlers.SetCustomFieldLookup(cfService)     // org_type options from custom_fields (Section 07 + 08)
	orgService.SetCustomFieldLookup(cfService)      // validateOrgType reads the same org_type options
	orgService.SetSuperAdminChecker(rbacResolver)   // super_admin bypasses the max_per_user gate
	orgHandlers.SetAsynqClient(asynqClient)         // §12 stale-index fix: org CRUD enqueues search:index_entity

	// Verification requests (Section 07 — Verification Requests). Webhook
	// emitter is wired inside the route group below alongside the other
	// services (orgService.SetWebhookEmitter call site).
	verificationService := verification.NewService(database)
	verificationService.SetAsynqClient(asynqClient)  // review-outcome email:send tasks
	verificationService.SetSiteURL(cfg.SiteURL)      // absolute links in notify emails
	verificationService.SetSettings(settingsService) // verification.form_slug lookup
	verificationHandlers := verification.NewHandlers(verificationService)

	// §06 paid-form-submission link adapter: the payment webhook task calls
	// this when a paid submission's metadata carries a link intent, so a
	// verification request / ownership claim is created even if the
	// submitter never returns from hosted checkout. Lives here (not in the
	// worker) because worker cannot import verification/organizations.
	worker.RegisterSubmissionLinker(func(ctx context.Context, requesterID, submissionID string, in worker.SubmissionLinkInput) error {
		var uid, subID pgtype.UUID
		if err := uid.Scan(requesterID); err != nil {
			return fmt.Errorf("link: invalid requester id: %w", err)
		}

		if err := subID.Scan(submissionID); err != nil {
			return fmt.Errorf("link: invalid submission id: %w", err)
		}

		switch in.Kind {
		case "verification_request":
			input := verification.SubmitInput{
				EntityType:       in.EntityType,
				FormSubmissionID: submissionID,
			}

			if in.OrganizationID != "" {
				input.OrganizationID = &in.OrganizationID
			}

			if in.ServiceListingID != "" {
				input.ServiceListingID = &in.ServiceListingID
			}

			if in.SpaceID != "" {
				input.SpaceID = &in.SpaceID
			}

			if in.RequestedType != "" {
				input.RequestedType = &in.RequestedType
			}

			_, err := verificationService.SubmitRequest(ctx, uid, input)

			return err
		case "org_claim":
			var orgID pgtype.UUID
			if err := orgID.Scan(in.OrganizationID); err != nil {
				return fmt.Errorf("link: invalid organization_id: %w", err)
			}

			_, err := orgService.ClaimOwnership(ctx, uid, orgID, organizations.ClaimOwnershipInput{
				FormSubmissionID: &subID,
			})

			return err
		default:
			return fmt.Errorf("link: unknown kind %q", in.Kind)
		}
	})

	// Wallet & Credits subsystem (Section 28 — Wallet & Credits).
	walletService := wallet.NewService(database)
	// Gamification v2 — approved member verifications emit identity.verified.
	verificationService.SetActivityEmitter(walletService)
	walletService.SetSettings(settingsService) // SETTING-007/008: global earn cap + currency settings
	walletHandlers := wallet.NewHandlers(walletService)
	walletService.SetEnqueuer(taskEnqueuer)
	// §128: RBAC resolver for grant-gated member flows — lets
	// wallet.credits.purchase grantees (staff/pilot) exercise credit
	// purchases while the killswitch keeps them off for members.
	walletService.SetPermChecker(tipsPermAdapter{rbac: rbacResolver})

	// Currency resolver for geo-aware currency resolution at checkout
	// (Section 58, ADR-065). The default currency is read from
	// system_settings wallet.default_currency (fallback NGN). The default
	// platform ID is used because this read happens at boot time, outside any
	// request context. The resolver also has SetDefaultCurrency for
	// hot-reload when the setting changes.
	defaultCurrency := settingsService.GetStringOr(context.Background(), "wallet.default_currency", "USD")
	currencyResolver := wallet.NewCurrencyResolver(walletService.Store(), defaultCurrency)
	walletService.SetCurrencyResolver(currencyResolver)

	// Wire outbound payout providers (Section 58 Credit Withdrawal amendment).
	// The payout API key (JC_NOWPAYMENTS_API_KEY) is a separate credential
	// from the inbound IPN HMAC secret (JC_NOWPAYMENTS_IPN_SECRET) — they
	// must never be substituted for each other. Without an explicit API key
	// the payout provider stays unwired and crypto withdrawals fall back to
	// the manual flow.
	if cfg.NOWPaymentsAPIKey != "" {
		walletService.SetPayoutProvider(payout.NewNOWPaymentsPayoutProvider(cfg.NOWPaymentsAPIKey, cfg.NOWPaymentsIPNSecret))
	} else {
		slog.Error("payments: JC_NOWPAYMENTS_API_KEY not set, crypto payouts disabled (manual flow only)")
	}

	// SEC-W-009: Circle USDC payouts carry a REQUIRED idempotencyKey — the
	// withdrawal ID is sent server-side so retries can't duplicate real
	// money. Preferred stablecoin provider when configured.
	if cfg.CircleAPIKey != "" {
		walletService.SetPayoutProvider(payout.NewCirclePayoutProvider(cfg.CircleAPIKey))
	}

	// SEC-W-NGN: Paystack transfers are the cheap NGN rail (~₦10-100 flat
	// vs ~2% crypto). `reference`=withdrawalID dedupes server-side.
	if cfg.PaystackSecretKey != "" {
		walletService.SetPayoutProvider(payout.NewPaystackPayoutProvider(cfg.PaystackSecretKey))
	}

	// SEC-W-008: signed payout status callbacks land on the public API
	// base. Empty when JC_API_PUBLIC_URL is unset — status then relies on
	// the wallet:reconcile_payouts poller alone.
	if cfg.APIPublicURL != "" {
		walletService.SetPayoutCallbackURL(strings.TrimRight(cfg.APIPublicURL, "/") + "/api/v1/payments/webhook/nowpayments/payout")
	}

	// Wire the Valkey cache invalidator for the currency cache
	// (Section 58, Rule 4). After any currency CRUD operation, the
	// jc:wallet:currencies:{} key is flushed.
	walletService.SetCacheInvalidator(&walletCacheInvalidator{vk: vkClient.Redis()})

	// SEC-W-015: withdrawals and payout-method creation require a scoped
	// step_up token (fresh TOTP/password check via POST /auth/step-up).
	walletService.SetStepUpVerifier(func(ctx context.Context, userID pgtype.UUID, token string) error {
		claims, err := kr.ValidateStepUpToken(token)
		if err != nil {
			return err
		}
		if claims.UserID != userID.String() {
			return fmt.Errorf("step-up token subject mismatch")
		}
		// SEC-W-015 single-use: check the JTI isn't already consumed, then
		// revoke — a captured token can't be replayed within its 2min TTL.
		if auth.IsTokenRevoked(ctx, claims.JTI, vkClient.Redis()) {
			return fmt.Errorf("step-up token already used")
		}
		if err := auth.RevokeToken(ctx, claims.JTI, claims.ExpiresAt.Time, vkClient.Redis()); err != nil {
			return fmt.Errorf("consuming step-up token: %w", err)
		}
		return nil
	})

	// Register wallet processor with worker for background tasks.
	worker.RegisterWalletProcessor(walletService)

	// Stablecoin wallet subsystem (Section 128 — non-custodial member
	// USDC/USDT wallets on Solana). The Crossmint adapter is a stubbed
	// seam pending commercial validations (§128 open items): every
	// provider method returns ErrNotImplemented → 503 surfaces.
	stablecoinService := stablecoin.NewService(
		crossmint.NewClient(cfg.CrossmintAPIKey, cfg.CrossmintBaseURL, cfg.CrossmintWebhookSecret),
		stablecoin.NewStore(gen.New(database.Writer), database.Writer),
		settingsService,
		stablecoinVK{vk: vkClient.Redis()},
	)
	stablecoinService.SetEnqueuer(taskEnqueuer)
	stablecoinService.SetBonusLedger(stablecoinBonusLedger{svc: walletService})
	stablecoinService.SetCreditRater(stablecoinCreditRater{q: gen.New(database.Reader)})
	// §128: durable killswitch backing — the Valkey flag is mirrored into
	// system_settings so a cache flush can't silently disengage the halt.
	stablecoinService.SetSettingsWriter(settingsService)
	stablecoinHandlers := stablecoin.NewHandlers(stablecoinService)
	worker.RegisterStablecoinProcessor(stablecoinService)

	// Payment Core subsystem (Section 17 — Payment Core).
	paymentService := payments.NewService(database, &walletCreditAdapter{svc: walletService})
	paymentService.SetEnqueuer(taskEnqueuer)
	// §58/§128: PayWithCredit requires the wallet.credits.spend grant.
	paymentService.SetPermChecker(tipsPermAdapter{rbac: rbacResolver})

	// Wire the payments service back into the wallet so credit purchases can
	// create payment rows (Section 58). The adapter converts between the
	// wallet.PaymentCreator interface and payments.Service.CreatePayment.
	walletService.SetPaymentsService(&walletPaymentAdapter{svc: paymentService})

	// §111: the service:booking_fee_settle worker task refunds platform
	// fees through this payments-side adapter (worker can't import
	// payments — payments already imports worker for task constants).
	worker.RegisterServiceBookingFeeRefunder(payments.NewBookingFeeRefunder(paymentService))

	// Tips & Donations subsystem (Section 125). Payment + OC + notifier
	// seams are wired as they become available; the settings/config surface
	// works without them.
	tipsService := tips.NewService(database)
	tipsService.SetRecoveryManager(walletService)
	tipsService.SetBackedRecovery(stablecoinService)
	walletService.SetTipClawbacker(func(ctx context.Context, tipID, paymentID pgtype.UUID) error {
		return tipsService.ClawbackTip(tips.WithRecoveryResolutionDisabled(ctx), tipID, paymentID)
	})
	stablecoinService.SetTipReader(stablecoinTipReader{svc: tipsService})
	// §05: wire the tips-lookup so space PATCH can enforce tips-vs-paid
	// mutual exclusivity (a space is either tips-funded or paid — never both).
	spaceHandlers.SetTipSettingsChecker(tipsService)
	tipsService.SetSettings(settingsService)
	tipsService.SetPermChecker(tipsPermAdapter{rbac: rbacResolver})
	tipsService.SetOrgChecker(tipsOrgAdapter{svc: orgService})
	tipsService.SetOCClient(tipsOCAdapter{client: opencollective.New()})
	tipsService.SetPaymentsService(tipsPaymentAdapter{svc: paymentService})
	tipsService.SetPaymentRefunder(tipsRefundAdapter{svc: paymentService})
	tipsService.SetProviderLister(tipsPaymentAdapter{svc: paymentService})
	tipsService.SetFeatureChecker(tipsFeatureAdapter{checker: featureChecker})
	tipsService.SetNotifier(tipsNotifierAdapter{enq: taskEnqueuer})
	// §128: fiat tips settle to the recipient's backed wallet when the
	// stablecoin rail is live — real money never mints bonus credits.
	tipsService.SetBackedSettler(stablecoinService)
	// §128: onchain tips fail fast at create time when the sender's wallet
	// can't originate the delegated transfer (unprovisioned/signerless).
	tipsService.SetSenderWalletChecker(stablecoinService)
	tipsService.SetSyncLocker(tipsSyncLockAdapter{rdb: vkClient.Redis()})
	tipsService.SetClawbackNotifier(tipsNotifyDispatchAdapter{svc: notificationService})
	tipsService.SetActivityEmitter(walletService) // ADR-136: tip.sent points for the sender
	tipsService.SetSiteURL(cfg.SiteURL)
	tipsHandlers := tips.NewHandlers(tipsService)

	// §125: worker-side settle/clawback/notify/sync seam — handlers live in
	// internal/worker/tips.go and call back into the service.
	worker.RegisterTipSettlement(tipsSettlementAdapter{svc: tipsService, notify: notificationService})

	// Wire the wallet activity emitter into the domain services that produce
	// §64 badge/challenge triggers — without this the activity_events rows are
	// never written and activity_count badges cannot fire (BUG-GAMMA-004).
	contentService.SetActivityEmitter(walletService)
	commentsService.SetActivityEmitter(walletService)
	followService.SetActivityEmitter(walletService)
	spaceService.SetActivityEmitter(walletService)
	authHandlers.SetActivityEmitter(&authActivityEmitter{svc: walletService})  // ADR-136: user.registered / daily.login
	oauthHandlers.SetActivityEmitter(&authActivityEmitter{svc: walletService}) // ADR-136: OAuth signup + login
	reportsService.SetActivityEmitter(walletService)                           // ADR-136: report.upheld / content.flagged_removed

	// Register payment providers so InitiatePayment can call real provider
	// APIs. Providers with no credentials configured are NOT registered —
	// ProviderNames() (which §125 tip configs consult) must reflect only
	// usable rails; an advertised-but-uncredentialed provider surfaces as
	// an InitiatePayment error on every attempt. Stripe/NOWPayments need
	// their webhook credential too or payments could never settle —
	// matching the production-credential pairing config.Validate enforces.
	if cfg.PaystackSecretKey != "" {
		paymentService.SetProvider(payments.NewPaystackProvider(cfg.PaystackSecretKey))
	}
	if cfg.StripeSecretKey != "" && cfg.StripeWebhookSecret != "" {
		stripeProvider := payments.NewStripeProvider(cfg.StripeSecretKey)
		stripeProvider.SetWebhookSecret(cfg.StripeWebhookSecret)
		paymentService.SetProvider(stripeProvider)
	}
	if cfg.NOWPaymentsAPIKey != "" && cfg.NOWPaymentsIPNSecret != "" {
		paymentService.SetProvider(payments.NewNOWPaymentsProvider(cfg.NOWPaymentsAPIKey))
	}
	paymentService.SetProvider(payments.NewManualTransferProvider())

	paymentHandlers := payments.NewHandlers(paymentService)
	paymentHandlers.SetSettings(settingsService) // SETTING-001: configurable pricing
	paymentHandlers.StripeSecretKey = cfg.StripeSecretKey
	paymentHandlers.StripeWebhookSecret = cfg.StripeWebhookSecret
	paymentHandlers.NOWPaymentsIPNKey = cfg.NOWPaymentsIPNSecret
	paymentHandlers.PaystackSecretKey = cfg.PaystackSecretKey
	// SEC-W-NGN: transfer.* events on the shared Paystack webhook route
	// delegate to the wallet payout processor (same signature scheme).
	paymentHandlers.PayoutWebhookHandler = func(ctx context.Context, payload []byte, sig string) error {
		return walletService.ProcessPayoutWebhook(ctx, "paystack", payload, sig)
	}

	// §17 recurring billing: tier grants flow through tiers.Service, provider
	// return URLs are built off the public site URL, and the worker handles
	// subscription:webhook_process / subscription:expiry_sweep via this seam.
	paymentService.SetSettings(settingsService)
	paymentService.SetTierManager(tierService)
	paymentService.SetSiteURL(cfg.SiteURL)
	paymentService.SetSubscriptionLocker(vkClient.Redis())
	worker.RegisterSubscriptionProcessor(paymentService)

	// Wire wallet, payments, and settings into customfields so SubmitForm can
	// handle paid form submissions (Section 06 Paid Form Submissions).
	cfHandlers.SetWalletService(walletService)
	cfHandlers.SetPaymentsService(paymentService)
	cfHandlers.SetSettings(settingsService)
	// BUG-001: wire the HTML sanitizer so rich_text field values are scrubbed
	// before storage (stored XSS prevention). content.SanitizeHTML is the
	// whitelist-based sanitizer shared across the platform.
	cfHandlers.SetRichTextSanitizer(content.SanitizeHTML)
	// CF2: the wiki field-ops path (submit + apply) shares the same sanitizer
	// so rich_text in ops payloads and cfv rows converge on clean bytes.
	wiki.SetRichTextSanitizer(content.SanitizeHTML)

	// Advertising subsystem (Section 25 — Ad Placement).
	adService := advertising.NewService(database, settingsService)
	adHandlers := advertising.NewHandlers(adService)
	adHandlers.AsynqClient = asynqClient

	// Ticket System subsystem (Section 38 — Ticket System).
	ticketService := tickets.NewServiceWithEnqueuer(database, taskEnqueuer)
	ticketService.SetSettings(settingsService)
	ticketHandlers := tickets.NewHandlers(ticketService)
	ticketHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in tickets responses

	// §38 inbound email bridge: let the support:poll_inbox worker file
	// inbound support mail as tickets — worker cannot import tickets.
	worker.RegisterSupportTicketBridge(supportTicketBridge{svc: ticketService})

	// Public Product Roadmap subsystem (Section 113, ADR-127).
	roadmapService := roadmap.NewServiceWithEnqueuer(database, taskEnqueuer)
	roadmapService.SetSettings(settingsService)
	roadmapService.SetValkey(vkClient.Redis()) // jc:roadmap:board + jc:roadmap:releases caches
	roadmapHandlers := roadmap.NewHandlers(roadmapService)
	roadmapHandlers.SetSpamPipeline(spamPipeline) // §113: submission safety filters
	roadmapHandlers.SiteURL = cfg.SiteURL         // releases RSS feed (ADR-135)
	roadmapHandlers.SiteName = cfg.SiteName

	// Coupons & External Affiliate Providers subsystem (Section 55).
	couponService := coupons.NewServiceWithEnqueuer(database, taskEnqueuer)
	couponService.SetCache(vkClient.Redis())   // VALKEY-005: jc:coupon:{id} + jc:coupon_list:{page_size} caching (§55)
	couponService.SetSettings(settingsService) // affiliate.author_commission_default fallback (Rule 3)
	couponHandlers := coupons.NewHandlers(couponService)
	couponHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in coupons responses
	couponHandlers.SetOrgResolver(orgService)          // §55 org deal submissions
	worker.RegisterCouponFeedSyncer(couponService)     // §55: coupon:sync_feeds / coupon:import_feed

	// Wire the coupon service into the renderer for render-time coupon_embed
	// resolution and affiliate link href rewriting (Section 55 P4, BUG-004/005).
	if rendererInstance != nil {
		rendererInstance.SetCouponResolver(&couponRenderAdapter{svc: couponService})
		rendererInstance.SetAffiliateLinkResolver(&affiliateLinkRenderAdapter{svc: couponService})
	}

	// §125 external tip link monetization — the /tips/links/{id}/out redirect
	// injects provider tracking params via the same §55 matcher, and
	// dedup/record rides Valkey + Asynq like the §56 affiliate redirect.
	tipsService.SetAffiliateResolver(tipsAffAdapter{svc: couponService})
	tipsService.SetBMCClient(tipsBMCAdapter{client: buymeacoffee.New()})
	tipsHandlers.AsynqClient = asynqClient
	tipsHandlers.Dedup = func(ctx context.Context, key string, ttl time.Duration) (bool, error) {
		set, err := vkClient.Redis().SetNX(ctx, key, "1", ttl).Result()
		return set && err == nil, err
	}

	// User Affiliate Program subsystem (Section 56).
	affiliateService := affiliate.NewServiceWithEnqueuer(database, taskEnqueuer)
	affiliateService.SetSettings(settingsService) // SETTING-002/003: configurable commission/limits
	affiliateService.SetFeatureChecker(featureChecker)
	affiliateService.SetTierResolver(tierService) // staff-tier quota overrides (001060)
	affiliateHandlers := affiliate.NewHandlers(affiliateService)
	affiliateHandlers.AsynqClient = asynqClient
	affiliateHandlers.Cache = vkClient.Redis() // jc:aff_dedup + jc:aff_click (Section 56)

	// i18n Translation System.
	i18nService := i18n.NewService(database)
	i18nService.SetValkey(vkClient.Redis()) // VALKEY-002: distributed i18n cache
	i18nHandlers := i18n.NewHandlers(i18nService)
	i18nHandlers.AsynqClient = asynqClient

	// Register AI translate processor for the worker's i18n:translate_language_pack task.
	i18nTranslateAdapter := i18n.NewProcessorAdapter(i18nService)
	worker.RegisterAITranslateProcessor(i18nTranslateAdapter)

	// GDPR / NDPR Compliance subsystem (Section 19).
	honchoClient := honcho.NewClient(cfg.HonchoURL)
	gdprService := gdpr.NewServiceWithEnqueuer(database, taskEnqueuer, cfg.SiteName)
	// Only wire the Honcho eraser/fetcher when a deployment exists — the
	// client otherwise defaults to an unreachable localhost:8001 and GDPR
	// erasure would fail on a dead endpoint. With JC_HONCHO_URL unset the
	// gdpr service treats AI-context deletion as a no-op (nothing to erase).
	if os.Getenv("JC_HONCHO_URL") != "" {
		gdprService.SetHonchoEraser(honchoClient)
		gdprService.SetHonchoFetcher(&honchoFetcherAdapter{client: honchoClient})
	}
	// ADR-130 Phase 4: the ai:migrate_conversations task reads legacy
	// context entries through the same client.
	worker.RegisterHonchoFetcher(honchoClient)
	// The daily retention sweep needs GetContext + DeleteEntry — wired the
	// same way: explicit JC_HONCHO_URL only, so it no-ops without a deployment.
	if os.Getenv("JC_HONCHO_URL") != "" {
		worker.RegisterHonchoSweeper(honchoClient)
	}
	gdprService.SetSessionDeleter(gdpr.NewValkeySessionDeleter(vkClient.Redis()))
	gdprService.SetSettings(settingsService)
	gdprService.SetOwnerEmail(cfg.OwnerEmail)
	// §127: the mini-PDS retraction path — hard delete must sign its
	// tombstone commits while key custody still exists.
	gdprService.SetAtprotoEraser(atprotoService)
	gdprService.SetFederationEraser(federationService)
	// §17: provider-side billing stops before erasure — an erased member
	// must never keep being charged on a saved payment method.
	gdprService.SetSubscriptionCanceller(paymentService)
	// GAP-GDPR-A: explicit LocalStorage wiring so the data export file is
	// persisted to data/gdpr-exports/{ID}/. Swap for an S3/SeaweedFS
	// adapter (ADR-048) in production via gdprService.SetStorage(...).
	gdprService.SetStorage(gdpr.NewLocalStorage(""))
	// §128: privileged money-movement controls (signer killswitch) write
	// to audit_logs — injected here because gdprService is constructed
	// after stablecoinService.
	stablecoinService.SetAuditor(stablecoinAuditor{svc: gdprService})
	gdprHandlers := gdpr.NewHandlers(gdprService)

	// Register GDPR processor with worker for background tasks.
	gdprAdapter := gdpr.NewWorkerAdapter(gdprService)
	worker.RegisterGDPRProcessor(gdprAdapter)

	// Menus — Navigation menus with RBAC-gated and feature-flag-gated items
	// (ADR-054). The public GET /menus/{slug} endpoint prunes items whose
	// permission_node is not held and items tied to disabled features.
	menusService := menus.NewServiceWithPerms(database, rbacResolver)
	menusService.SetFeatureChecker(featureChecker)
	menusService.SetSettings(settingsService) // ADR-128: geo_personalization.intent_matrix nav adaptation
	menusHandlers := menus.NewHandlersWithPerms(menusService, rbacResolver)
	// §14: resolve {{...}} literals in menu labels on the public resolution
	// endpoint (admin CRUD keeps authored source for editing).
	menusHandlers.SetLiteralResolver(literalsCatalog)

	// Sidebars — Sidebar Management System (Section 59, ADR-066).
	// Replaces the deprecated pagebuilder sidebar approach.
	sidebarService := sidebars.NewServiceWithPerms(database, vkClient.Redis(), rbacResolver)
	sidebarHandlers := sidebars.NewHandlers(sidebarService)
	sidebarHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in sidebars responses

	// Email Templates — Platform-customizable transactional emails (ADR-055).
	emailTemplatesService := emailtemplates.NewService(database)
	emailTemplatesHandlers := emailtemplates.NewHandlers(emailTemplatesService, asynqClient)
	emailTemplatesHandlers.SetRedisClient(vkClient.Redis())

	// Redirects — Admin-managed URL redirect rules (ADR-056).
	redirectsService := redirects.NewService(database, vkClient.Redis())
	redirectsService.SetEnqueuer(taskEnqueuer)
	redirectsHandlers := redirects.NewHandlers(redirectsService)

	// Redirect middleware (ADR-056) — resolves admin-managed URL redirects
	// before the request reaches route handlers. Runs on the root router
	// (after standard middleware + IP block) but before Platform/Auth groups.
	// Skips /api/, /health, /ready, and /seaweedfs/ paths.
	r.Use(redirects.Middleware(redirectsService, nil))

	// Media subsystem (Section 34 — Media System).
	// Rule 3: S3 storage config comes from the centralized config.Config
	// (JC_S3_*) rather than ad-hoc os.Getenv inside the media package.
	mediaService := media.NewServiceWithConfig(database, media.S3Config{
		Endpoint:  cfg.S3Endpoint,
		AccessKey: cfg.S3AccessKey,
		SecretKey: cfg.S3SecretKey,
		Region:    cfg.S3Region,
		Bucket:    cfg.S3Bucket,
	})
	verificationService.SetMediaResolver(&mediaURLResolver{media: mediaService}) // badge artwork URLs
	orgHandlers.SetMediaResolver(mediaService)                                   // org logo/header imgproxy URLs
	// Pin the local-storage root (JC_MEDIA_ROOT) before any upload, scan, or
	// transcode path resolves mediaRoot — an unset env keeps the default.
	media.SetMediaRoot(cfg.MediaRoot)
	// Inject system_settings provider for Rule 3 compliance
	// (media.max_upload_mb, media.allowed_video_types, media.cdn.base_url,
	// media.proxy.*).
	mediaService.SetSettings(settingsService)
	// Valkey cache for the /media/proxy remote-image cache
	// (jc:media:proxy:{sha256(url)} — valkey-keys-catalog).
	mediaService.SetValkey(vkClient.Redis())
	// Rebuild the S3 client from media.storage.* system_settings when the
	// operator has configured storage via the Control Panel (Section 34).
	// When the settings are absent the env-var-based client is retained.
	mediaService.ReconfigureS3FromSettings(context.Background())
	// §127 A4: the mini-PDS embed/avatar pipeline reads stored media bytes
	// through this seam (S3 or local, whichever media is configured for).
	atprotoService.SetMediaReader(mediaService)
	// Wire the admin-configurable CDN base URL (media.cdn.base_url) into the
	// package-level media.MediaURL so all callers (tags, blog, feed, widgets,
	// seo) honour the system_setting without each needing a *media.Service.
	// Section 34 — CDN & S3-Compatible Object Storage. Resolved against the
	// default platform because the CDN prefix is platform-wide.
	media.SetCDNBaseURLResolver(func() string {
		return settingsService.GetStringOr(context.Background(), "media.cdn.base_url", "")
	})

	// Edge CDN integration (ADR-134): provider + credentials resolve from
	// system_settings on every call so Control Panel edits take effect with
	// no redeploy. Empty integrations.cdn.provider disables purge/geo/tags.
	cdn.SetConfigResolver(func() cdn.Config {
		ctx := context.Background()

		return cdn.Config{
			Provider:           settingsService.GetStringOr(ctx, "integrations.cdn.provider", ""),
			SiteURL:            cfg.SiteURL,
			CloudflareZoneID:   settingsService.GetStringOr(ctx, "integrations.cloudflare.zone_id", ""),
			CloudflareAPIToken: settingsService.GetStringOr(ctx, "integrations.cloudflare.api_token", ""),
			BunnyPullZoneID:    settingsService.GetStringOr(ctx, "integrations.bunnycdn.pull_zone_id", ""),
			BunnyAPIKey:        settingsService.GetStringOr(ctx, "integrations.bunnycdn.api_key", ""),
		}
	})
	// geoip country-header fallback consults the configured provider's
	// visitor-country header (CF-IPCountry / CDN-RequestCountryCode).
	geoip.SetCountryHeaderResolver(cdn.CountryHeader)

	mediaHandlers := media.NewHandlers(mediaService)
	// Inject RBAC resolver for in-handler permission checks (media.video.upload).
	mediaHandlers.SetPermissionChecker(rbacResolver)
	// Resolve logo_media_id to an imgproxy-signed logo_url in university
	// and space responses (Section 34 / ADR-039 — audit finding H5).
	universitiesHandlers.SetMediaResolver(mediaService)
	spaceHandlers.SetMediaResolver(mediaService)
	// §05 Auto-Population: lets space:auto_populate ingest remote images
	// (flagcdn flags, Wikimedia Commons emblems, Wikipedia article photos)
	// into platform media storage and attach them as space logo/header —
	// surfaces then serve them from our own store, not external hotlinks.
	spaceAutoPopulateAdapter.SetMediaUploader(mediaService)

	// Stock photo service — provider search and import (Unsplash, Pexels,
	// Pixabay, Openverse). ReloadProviders seeds provider rows from env vars
	// and constructs enabled provider instances.
	stockService := stock.NewService(database, mediaService, cfg)
	if err := stockService.ReloadProviders(context.Background()); err != nil {
		slog.Warn("server: failed to load stock providers on startup", "error", err)
	}

	stockHandlers := stock.NewStockHandlers(stockService)

	// Register image processor for the worker's content:process_image task.
	mediaImageAdapter := media.NewProcessorAdapter(mediaService)
	worker.RegisterImageProcessor(mediaImageAdapter)

	// ClamAV virus scanner — connects to the ClamAV daemon for media
	// scanning. The ScanProcessor orchestrates the full scan flow: read
	// media record → open file → send to ClamAV → update status.
	clamavClient := media.NewClamAVClient(cfg.ClamAVAddr)
	mediaScanProcessor := media.NewScanProcessor(mediaService, clamavClient)
	worker.RegisterMediaScanProcessor(mediaScanProcessor)
	worker.RegisterMediaCleaner(mediaService)

	// Video processor — ffmpeg-based transcoding/compression for video
	// uploads. The adapter wraps the ffmpeg processor with storage
	// plumbing (object fetch, storage rewrite, media row update) since
	// storage_path is a storage key, not a filesystem path.
	worker.RegisterMediaVideoProcessor(media.NewVideoProcessorAdapter(mediaService))

	// Webhook Delivery subsystem — registers the processor so the Asynq
	// webhook_delivery handler can fetch, sign, and deliver outgoing webhooks.
	webhookService := webhooks.NewService(database, cfg.SiteName)
	webhookService.SetSettings(settingsService)
	webhookService.SetEnqueuer(taskEnqueuer)
	webhookHandlers := webhooks.NewHandlers(webhookService)
	webhookAdapter := webhooks.NewWorkerAdapter(webhookService)
	worker.RegisterWebhookProcessor(webhookAdapter)

	// Push Delivery — registers the VAPID push delivery implementation
	// so the Asynq push_delivery handler can send web push notifications.
	worker.RegisterPushDelivery(notificationService.PushDelivery())
	worker.RegisterNotificationBatchDispatcher(notificationService)
	// BUG-005: dm:notify_* tasks create in-app notification rows through the
	// service (prefs honoured, WS broadcast, unread invalidation) instead of
	// push-only delivery.
	worker.RegisterNotificationCreator(notificationService)

	// Form submission triggers (Section 06, BUG-002): register the
	// TriggerDispatcher so the form:fire_submission_triggers worker handler
	// can dispatch assign_user_group / send_email / send_webhook /
	// create_ticket / notify_admin triggers after a form submission.
	formTriggerDispatcher := customfields.NewTriggerDispatcher(cfService)
	formTriggerDispatcher.SetRBACAssigner(func(ctx context.Context, userID, groupID pgtype.UUID) error {
		return rbacStore.AddUserToGroup(ctx, userID, groupID)
	})
	formTriggerDispatcher.SetNotifyAdmin(func(ctx context.Context, title, body, actionURL string) error {
		// Fan out an in-app notification to every active user in the
		// platform's system super_admin group (Section 06 notify_admin
		// trigger). Best-effort: a failure for one admin does not abort
		// the others; the first error is returned so the trigger
		// dispatcher can log it.
		queries := gen.New(database.Reader)

		adminIDs, err := queries.ListSystemAdminIDs(ctx)
		if err != nil {
			slog.Error("customfields: notify_admin form trigger, listing system admins", "error", err)
			return fmt.Errorf("notify_admin: listing system admins: %w", err)
		}

		slog.Info("customfields: notify_admin form trigger", "title", title, "admin_count", len(adminIDs))

		var systemID pgtype.UUID

		var firstErr error

		for _, adminID := range adminIDs {
			if err := notificationService.CreateNotification(ctx, adminID,
				"admin_notification", "system", systemID,
				"form_submission", systemID,
				title, body, actionURL); err != nil {
				slog.Warn("customfields: notify_admin delivery failed", "admin_id", adminID.String(), "error", err)

				if firstErr == nil {
					firstErr = err
				}
			}
		}

		return firstErr
	})
	// Wire the create_ticket trigger (Section 06 → Section 38): form
	// submissions with a create_ticket trigger create a support ticket
	// via the ticket service. Without this hook the trigger silently skips.
	formTriggerDispatcher.SetTicketCreator(func(ctx context.Context, typeSlug, subject, description string, submitterUserID *pgtype.UUID) error {
		input := tickets.CreateTicketInput{
			Subject:     subject,
			Description: description,
			Priority:    string(tickets.PriorityNormal),
		}
		if submitterUserID != nil {
			input.SubmitterUserID = *submitterUserID
		}

		// Resolve the filing ticket type — the trigger's config.type_slug
		// wins; otherwise fall back to the default support type used by the
		// inbound-mail bridge (JC_SUPPORT_TICKET_TYPE, seeded "General
		// Support"). Tickets.type_id is NOT NULL, so there is no valid
		// "no type" path.
		if typeSlug == "" {
			typeSlug = strings.TrimSpace(os.Getenv("JC_SUPPORT_TICKET_TYPE"))
			if typeSlug == "" {
				typeSlug = "demo-ticket-type-general"
			}
		}
		tt, err := ticketService.GetTicketTypeBySlug(ctx, typeSlug)
		if err != nil {
			return fmt.Errorf("create_ticket: resolving ticket type %q: %w", typeSlug, err)
		}
		input.TypeID = tt.ID

		_, err = ticketService.CreateTicket(ctx, input)

		return err
	})
	// Wire the send_email trigger (Section 06): submissions enqueue an
	// email:send task through the ADR-055 template chain so admin-authored
	// trigger mail ships in a branded shell — the trigger's optional
	// template_slug picks the row (default `notification`) and the raw
	// subject/body stays the fallback when the row is absent. Field
	// values interpolated into the body are user input; the template
	// renders them escaped.
	formTriggerDispatcher.SetEmailSender(func(ctx context.Context, mail customfields.TriggerEmail) error {
		slug := mail.TemplateSlug
		if slug == "" {
			slug = "notification"
		}

		payload, _ := json.Marshal(map[string]any{
			"to":            mail.To,
			"subject":       mail.Subject,
			"body":          mail.Body,
			"type":          "form.send_email",
			"template_slug": slug,
			"template_data": map[string]any{
				"title":      mail.Subject,
				"body":       mail.Body,
				"action_url": mail.ActionURL,
			},
		})
		return taskEnqueuer.Enqueue(worker.TypeEmailSend, payload)
	})
	worker.RegisterFormTriggerProcessor(formTriggerDispatcher)

	// Documentation System subsystem (Section 44).
	docsService := docs.NewService(database)
	docsService.SetCache(vkClient.Redis()) // VALKEY-003: cache doc pages + nav
	docsHandlers := docs.NewHandlers(docsService, cfg.SiteURL, cfg.SiteName)
	docsHandlers.AsynqClient = asynqClient           // SEARCH-001: enqueue Meilisearch index sync
	docsHandlers.SetRBAC(rbacResolver)               // §44: audience RBAC gating
	docsHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in doc titles/bodies

	// Public option catalog (Rule 16 — no hardcoded option lists).
	catalogHandlers := catalog.NewHandlers()

	// Admin Settings subsystem.
	adminHandlers := admin.NewHandlers(database, gen.New(database.Writer))
	adminHandlers.SetRBAC(rbacResolver)
	adminHandlers.SetValkey(vkClient.Redis())
	adminHandlers.SetSettings(settingsService)
	adminHandlers.SetGDPR(gdprService)
	adminHandlers.SetOrgVerifier(orgService)
	adminHandlers.SetSpaceVerifier(spaceService)
	adminHandlers.SetOrgClaimReviewer(orgService)
	adminHandlers.SetTaskEnqueuer(taskEnqueuer)
	adminHandlers.SetDefaultFolderProvider(defaultFolderResolver)
	adminHandlers.SetTierManager(tierService)
	adminHandlers.SetOwnerEmail(cfg.OwnerEmail)
	adminHandlers.SetLiteralCatalog(literalsCatalog)

	// Bot & Crawler Management subsystem (Section 43).
	botStore := bots.NewStoreWithDB(database)
	botService := bots.NewServiceWithValkey(botStore, vkClient)
	botHandlers := bots.NewHandlers(botService)

	// Spam Prevention & Content Safety admin handlers (Section 41).
	// Wired with the Valkey client so censored-word mutations invalidate the
	// jc:spam:censored:{} cache immediately (BUG-002).
	spamHandlers := spam.NewHandlersWithCache(spamStore, vkClient)

	// Platform Analytics & Site Reports subsystem (Section 40).
	analyticsService := analytics.NewServiceWithEnqueuer(database, taskEnqueuer)
	analyticsService.SetSettings(settingsService) // BUG-003: security scan thresholds from system_settings
	analyticsHandlers := analytics.NewHandlers(analyticsService)

	// Next-Action Suggestion Engine (Section 122, ADR-132). The pull path
	// serves /api/v1/next-actions (OptionalAuth — guests + members); the
	// notifier for the sweep path is wired after notificationsService below.
	nextActionsResolver := nextactions.NewStateResolver(gen.New(database.Reader), tierService)
	// §122 sweep path: request-less member VisitorContext (japa stage,
	// archetype, countries) so all predicates evaluate off-request too.
	nextActionsVisitor := visitor.NewResolver(gen.New(database.Reader), vkClient.Redis(), settingsService)
	nextActionsVisitor.SetFeatureChecker(featureChecker)
	nextActionsResolver.SetVisitorResolver(nextActionsVisitor)
	nextActionsSvc := nextactions.New(nextactions.Deps{
		Read:     gen.New(database.Reader),
		Write:    gen.New(database.Writer),
		Cache:    vkClient.Redis(),
		Settings: settingsService,
		Resolver: nextActionsResolver,
		Tracker:  analyticsService,
		Checker:  featureChecker, // feature_enabled predicates suppress rules whose CTA feature is off
	})
	nextActionsHandlers := nextactions.NewHandlers(nextActionsSvc, settingsService)
	nextActionsHandlers.SetAuditDB(database.Writer)
	// §122 sweep path: dispatch materialized suggestions via §35.
	nextActionsSvc.SetNotifier(nextactions.NewNotifier(notificationService))
	worker.RegisterNextActionsService(nextActionsSvc)

	// Japa Academy subsystem (Section 36).
	academyStore := academy.NewStore(database)
	academyHandlers := academy.NewHandlers(academyStore, contentService)
	academyHandlers.AsynqClient = asynqClient
	academyHandlers.SetAdminChecker(rbacResolver)     // platform admins bypass learner-side gates (§36)
	academyHandlers.SetActivityEmitter(walletService) // ADR-136: academy.lesson/track_completed

	// Register academy processor for the worker's academy tasks.
	academyAdapter := academy.NewProcessorAdapter(academyStore)
	worker.RegisterAcademyProcessor(academyAdapter)

	// Japa Academy creator-economy subsystem (ADR-063).
	// The handlers/service/store already exist; this wires them into the router
	// and the worker so the 24 catalogued routes stop 404ing (ROUTE-001/002).
	creatorStore := creator.NewStore(database)
	creatorService := creator.NewService(creatorStore, settingsService, taskEnqueuer)
	creatorService.SetValkey(vkClient.Redis())

	// University course catalog/offerings for the JCE course resolver.
	universityCourseStore := university_courses.NewStore(database)
	universityCourseService := university_courses.NewService(universityCourseStore)
	universityCourseHandlers := university_courses.NewHandlers(universityCourseService, spaceService)
	// Intel editorial-override release for course offerings
	// (DELETE /admin/course-offerings/{id}/intel-overrides).
	universityCourseHandlers.SetIntelOverrideReleaser(&intelOverrideMarker{store: intelStores})

	creatorService.SetMediaUploader(mediaService)
	creatorService.SetSpaceLogoUpdater(spaceService)
	creatorService.SetNotifier(notificationService)
	creatorService.SetAdminChecker(rbacResolver) // platform admins skip the instructor-application flow (ADR-063)
	creatorHandlers := creator.NewHandlers(creatorService)
	creatorHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in university responses
	// Register university processor for the worker's 5 university Asynq tasks.
	creatorProcessor := creator.NewProcessor(creatorService)
	worker.RegisterCreatorProcessor(creatorProcessor)

	// Newsletter subsystem (Section 33).
	newsletterService := newsletter.NewService(database)
	newsletterService.SetAsynqClient(asynqClient)
	newsletterService.SetSettings(settingsService)
	newsletterService.SetFeatureChecker(featureChecker) // feature.newsletter reads feature_flags
	newsletterService.SetValkey(vkClient.Redis())       // jc:newsletter_webhook_evt:* webhook idempotency
	newsletterHandlers := newsletter.NewHandlers(newsletterService)
	newsletterHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in newsletter responses

	// Referral Program subsystem (Section 34 / §60, ADR-078).
	referralService := referral.NewService(database)
	referralService.SetSettings(settingsService)
	referralService.SetFeatureChecker(featureChecker) // feature.referral reads feature_flags
	referralService.SetValkey(vkClient.Redis())       // jc:referral_attr attribution key
	referralService.SetEnqueuer(taskEnqueuer)         // referral:record_click + wallet:award_points
	referralService.SetActivityEmitter(walletService) // ADR-136: referral.completed
	referralService.SetTierResolver(tierService)      // staff-tier quota overrides (001060)
	walletService.SetTierResolver(tierService)        // ADR-136: tier-scoped daily earn caps
	referralHandlers := referral.NewHandlers(referralService)
	// Wire referral capture into the auth signup flow (§60 — ?ref=CODE at
	// registration creates a pending referrals row). Injected here because
	// referral.Service is constructed after AuthHandlers.
	authHandlers.SetReferralCapturer(referralService)

	// V2 feature subsystems (Sections 61–76, ADRs 079–085).
	// Each follows the same Store→Service→Handlers layering as v1 packages.
	// Ref: japaconnect-engineering/sections/63-jobs-board.md (ADR-081)
	jobsStore := jobs.NewStore(database)
	jobsService := jobs.NewService(jobsStore, settingsService)
	jobsService.SetFeatureChecker(featureChecker) // jobs.enabled reads feature_flags
	jobsService.SetEnqueuer(taskEnqueuer)         // jobs:notify_application_status (§63, ADR-081)
	jobsHandlers := jobs.NewHandlers(jobsService, settingsService)
	jobsHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in job titles/descriptions

	// Ref: japaconnect-engineering/sections/64-gamification.md (ADR-082)
	gamificationStore := gamification.NewStore(database)
	gamificationService := gamification.NewService(gamificationStore, settingsService)
	gamificationService.SetCache(vkClient.Redis()) // §64: jc:leaderboard:{scope}:{period} 1h cache
	// §42 conformance — badges/challenges linked to a feature_flag hide
	// while that feature is disabled (migration 001086).
	gamificationService.SetFeatureChecker(featureChecker)
	gamificationHandlers := gamification.NewHandlers(gamificationService, settingsService)
	gamificationHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in gamification responses
	// Wire the wallet service as the gamification PointsAwarder so challenge
	// completion credits reward_points to the user's wallet (BUG-GAMMA-002).
	// The wallet service enqueues wallet:award_points fire-and-forget (Rule 8).
	gamificationService.SetPointsAwarder(walletService)
	// Wire the notification service as the gamification Notifier so badge
	// awards and challenge completions send user notifications
	// (BUG-GAMMA-003, ADR-082 §2). Fire-and-forget per Rule 8.
	gamificationService.SetNotifier(gamificationNotifierAdapter{svc: notificationService})
	// Resolve badge artwork (icon_media_id) to imgproxy-signed icon_url so
	// public badge surfaces can render the uploaded image — same adapter the
	// verification service uses for its badge artwork (§64).
	gamificationService.SetMediaResolver(&mediaURLResolver{media: mediaService})
	// Knock out solid edge backgrounds on newly attached badge/challenge
	// artwork so uploads on a white matte rhyme with the circular badge UI.
	gamificationService.SetMediaImageProcessor(mediaService)
	// Wire the gamification evaluator into the wallet service so
	// wallet:process_activity_event evaluates activity_count badges,
	// lifetime_points badges, and challenge progress after each successful
	// ledger earn (BUG-GAMMA-001, ADR-082 §2).
	walletService.SetGamificationEvaluator(gamificationService)
	// Wire the wallet service back into gamification as the activity emitter
	// so challenge completions can emit challenge.completed events (feeding
	// the challenge-count badge track, gamification v2).
	gamificationService.SetActivityEmitter(gamificationActivityEmitter{svc: walletService})

	// Ref: japaconnect-engineering/sections/65-content-import.md (ADR-083)
	contentImportStore := contentimport.NewStore(database)
	contentImportService := contentimport.NewService(contentImportStore, settingsService)
	// Wire the Asynq task enqueuer so StartImport and RetryImport can
	// enqueue the import:process_source and import:fetch_media tasks
	// fire-and-forget (Rule 8). Without this, imports are created with
	// status='pending' but never processed — the worker never picks them up.
	contentImportService.SetEnqueuer(taskEnqueuer)
	// Wire the content creator adapter so ProcessSource can create draft
	// contents rows. Without this, importSingleItem returns "no content
	// creator configured" and every import fails.
	contentImportService.SetContentCreator(newContentCreatorAdapter(contentService))
	// Wire the media fetcher adapter so import:fetch_media downloads
	// external images and replaces their URLs with stored media URLs.
	contentImportService.SetMediaFetcher(newMediaFetcherAdapter(contentService, mediaService))
	contentImportHandlers := contentimport.NewHandlers(contentImportService, settingsService)

	// Ref: japaconnect-engineering/sections/67-platform-data-portability.md
	// Platform data export/import (admin-initiated, separate from GDPR
	// per-user exports). Supports CSV/JSON/XLSX export and CSV/JSON import
	// of users, posts, comments, orders, transactions, analytics, moderation.
	platformDataExportService := dataexport.NewService(database)
	platformDataExportService.SetEnqueuer(taskEnqueuer)
	platformDataExportHandlers := dataexport.NewHandlers(platformDataExportService)
	worker.RegisterPlatformDataExportProcessor(platformDataExportService)

	platformDataImportService := dataimport.NewService(database)
	platformDataImportService.SetEnqueuer(taskEnqueuer)
	platformDataImportHandlers := dataimport.NewHandlers(platformDataImportService)
	worker.RegisterPlatformDataImportProcessor(platformDataImportService)

	// Ref: japaconnect-engineering/sections/66-advanced-analytics.md (ADR-084)
	advancedAnalyticsStore := advancedanalytics.NewStore(database)
	advancedAnalyticsService := advancedanalytics.NewService(advancedAnalyticsStore, settingsService)
	advancedAnalyticsHandlers := advancedanalytics.NewHandlers(advancedAnalyticsService)

	// Ref: japaconnect-engineering/sections/67-travel-search.md (ADR-085)
	travelStore := travel.NewStore(database)
	travelService := travel.NewService(travelStore, settingsService)
	travelService.SetFeatureChecker(featureChecker) // travel.enabled reads feature_flags
	travelService.SetCache(vkClient.Redis())        // VALKEY-006: jc:travel:search:{hash} result cache (§67)
	travelHandlers := travel.NewHandlers(travelService, settingsService)
	travelHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in travel responses
	worker.RegisterHotelDirectorySyncer(travelService) // §67, ADR-124: travel:sync_hotel_directory

	// Ref: japaconnect-engineering/sections/68-ai-personas.md (ADR-068)
	personasStore := personas.NewStore(database)
	personasService := personas.NewService(personasStore, settingsService, taskEnqueuer)
	personasService.SetMediaResolver(&mediaURLResolver{media: mediaService}) // avatar/cover media
	personasHandlers := personas.NewHandlers(personasService)

	// Ref: japaconnect-engineering/sections/70-visa-checklist.md (ADR-070)
	checklistStore := checklist.NewStore(database)
	checklistService := checklist.NewService(checklistStore, settingsService)
	checklistService.SetFeatureChecker(featureChecker)
	checklistService.SetEnqueuer(taskEnqueuer) // wallet:award_points on full completion (§28)
	checklistService.SetCache(vkClient)        // ADR-070 §8: jc:render cache for selector + guide items
	checklistHandlers := checklist.NewHandlers(checklistService, settingsService)
	checklistHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in checklist responses

	// §71 amendment — generic in-progress form drafts (reusable save-progress
	// for multi-step tools: readiness, tour, sop, future wizards).
	draftsHandlers := drafts.NewHandlers(gen.New(database.Writer))

	// Ref: japaconnect-engineering/sections/79-community-story-wall.md (ADR-087)
	storyStore := story.NewStore(database)
	storyService := story.NewService(storyStore, contentService, settingsService)
	storyService.SetFeatureChecker(featureChecker)
	storyHandlers := story.NewHandlers(storyService, settingsService)
	// §14: resolve {{...}} literals in story titles/bodies.
	storyHandlers.SetLiteralResolver(literalsCatalog)

	// Ref: japaconnect-engineering/sections/80-destination-wiki.md (ADR-088)
	wikiStore := wiki.NewStore(database)
	wikiService := wiki.NewService(wikiStore, settingsService)
	wikiService.SetGuideCategoryResolver(contentService) // §80 Topics amendment — guide_categories annotation
	wikiService.SetFeatureChecker(featureChecker)
	wikiHandlers := wiki.NewHandlers(wikiService, settingsService)

	// Register wiki seed-stub-pages processor for the worker's
	// wiki:seed_stub_pages task (§80, ADR-088). Auto-seeds the 7 default
	// wiki sub-pages for a Country Space when wiki.enabled is activated.
	worker.RegisterWikiSeedStubPagesProcessor(wiki.NewWorkerAdapter(wikiService))
	// Register the wiki refresh processor for the worker's wiki:refresh_page
	// task (spec 2026-12-23 amendment 2) — batch space refresh composes one
	// revision per page through the grounded pipeline.
	worker.RegisterWikiRefreshProcessor(wiki.NewWorkerAdapter(wikiService))
	// Register the wiki fields propagator for the worker's
	// wiki:fields_propagate task (§80 Community Field Ops, §30 Sub-spec 5):
	// busts JCE comparison caches when an approved fields revision changes
	// an entity's structured values.
	worker.RegisterWikiFieldsPropagator(wiki.NewWorkerAdapter(wikiService))
	// Community field ops collaborators (§80): the custom-fields read store
	// backs submit-time ops validation and the entity field schema; the RBAC
	// resolver enforces the wiki.fields.* per-op permission tiers; the Asynq
	// enqueuer fires wiki:fields_propagate post-approval (Rule 8).
	wikiService.SetCustomFields(cfService)
	wikiService.SetPermissionChecker(rbacResolver)
	wikiService.SetEnqueuer(taskEnqueuer)
	// Unified-discussion spec: wiki pages mint their /thread anchor on
	// first approval (authored by the page creator) and drop it on delete.
	wikiService.SetThreadAnchorMinter(func(ctx context.Context, userID pgtype.UUID, entityType, entityKey string) error {
		_, err := commentsService.CreateAnchor(ctx, userID, entityType, entityKey)
		return err
	})
	wikiService.SetThreadAnchorDeleter(func(ctx context.Context, entityType, entityKey string) error {
		return commentsService.DeleteAnchor(ctx, entityType, entityKey)
	})
	// Unified-discussion spec: every published content row gets its own
	// canonical discussion thread — minted on the publish seams (create,
	// status transition, PATCH-driven publish), authored by the content
	// author, and dropped when the content row is deleted.
	contentService.SetThreadAnchorMinter(func(ctx context.Context, contentID, authorID pgtype.UUID) error {
		_, err := commentsService.CreateAnchor(ctx, authorID, "content", contentID.String())
		return err
	})
	contentService.SetThreadAnchorDeleter(func(ctx context.Context, contentID pgtype.UUID) error {
		return commentsService.DeleteAnchor(ctx, "content", contentID.String())
	})
	// Unified-discussion spec: a space leaving public/active takes the
	// public /thread pages bound to it down with it — wiki-page threads and
	// content threads filed under the space (the mint gates only admit
	// public, active spaces, so live threads die on the same gate).
	spaceService.SetThreadAnchorSpaceDropper(func(ctx context.Context, spaceID pgtype.UUID) error {
		return commentsService.DropAnchorsForSpace(ctx, spaceID)
	})
	// Unified-discussion spec: admin removal and worker-side auto-hide
	// bypass content.Service's soft-delete hook — wire the same anchor drop
	// so their public /thread pages die with the row.
	anchorDropForContent := func(ctx context.Context, contentID pgtype.UUID) error {
		return commentsService.DeleteAnchor(ctx, "content", contentID.String())
	}
	adminHandlers.ThreadAnchorDeleter = anchorDropForContent
	worker.RegisterThreadAnchorDeleter(anchorDropForContent)
	// The scheduled-publish worker writes status via raw gen — the
	// content.Service mint hook never sees it. Empty userID is safe: a
	// content anchor always resolves its author from the content row.
	worker.RegisterThreadAnchorMinter(func(ctx context.Context, contentID pgtype.UUID) error {
		_, err := commentsService.CreateAnchor(ctx, pgtype.UUID{}, "content", contentID.String())
		return err
	})
	reportsService.SetThreadAnchorDeleter(anchorDropForContent)
	// Roadmap shadow rows are contents too — item deletes bypass
	// content.Service, so the same drop keeps a deleted item's thread down.
	roadmapService.SetThreadAnchorDeleter(anchorDropForContent)
	// The jobs:expire_listings sweep bulk-archives past-deadline listings —
	// their threads die on the same raw-query bypass.
	jobsService.SetThreadAnchorDeleter(anchorDropForContent)
	// §80: activating wiki.enabled fans out wiki:seed_stub_pages to every
	// country space (idempotent — existing pages are skipped).
	featureHandlers.SetOnFlagEnabled(func(ctx context.Context, flagName string) {
		if flagName == "wiki.enabled" {
			wikiService.EnqueueStubSeedFanOut(ctx)
		}
	})
	// Unified rollout §4.4: every flag write (phase, show_on_roadmap,
	// surfaces, delete) fires the config-change hook; the roadmap service
	// reconciles the linked item's status with the flag's phase. Runs
	// fire-and-forget inside the Checker (context.WithoutCancel, Rule 8).
	// reloadProviderDispatchers is assigned after the AI/email dispatchers
	// and provider stores are constructed (much later in this function —
	// the flag hook can't reference them directly from this scope). When
	// the ai.env_providers/email.env_providers flags toggle, it rebuilds
	// both dispatchers so env fallback flips without waiting for the next
	// provider CRUD reload.
	var reloadProviderDispatchers func(ctx context.Context)

	featureChecker.SetOnConfigChanged(func(ctx context.Context, key string, cfg features.FlagConfig) {
		if err := roadmapService.SyncFlagPhase(ctx, key, cfg); err != nil {
			slog.Error("roadmap sync flag phase failed", "key", key, "error", err)
		}
		// Flag toggles change which sub-sitemaps/URLs are listed — drop the
		// cached sitemap XML so the next crawl sees the gated state.
		seo.InvalidateSitemapCache(ctx, vkClient.Redis())
		// Unified-discussion spec: a flag flipping off takes the public
		// /thread pages of the entities it gates (disabled tools, the wiki
		// surface, gated content types) — mirrors the space-close drop.
		commentsService.ReconcileAnchorsWithFlags(ctx)
		// Env-provider fallback toggles take effect immediately — the
		// dispatcher rebuilds drop or restore the env chains.
		if reloadProviderDispatchers != nil && (key == ai.EnvProvidersFlagKey || key == email.EnvProvidersFlagKey) {
			reloadProviderDispatchers(ctx)
		}
	})
	// Same reconcile once at startup — flags already off before this hook
	// existed leave stale threads behind; the sweep is an idempotent no-op
	// when everything live is enabled. Legacy tool anchors (pre tool-guide
	// indirection) convert alongside — both sweeps are idempotent.
	go func() {
		commentsService.MigrateLegacyToolAnchors(context.Background())
		commentsService.ReconcileAnchorsWithFlags(context.Background())
	}()
	// B4/B5: wire the reputation (points) checker and RBAC resolver so the
	// wiki.edit submission gate can enforce wiki.min_reputation_to_edit and
	// wiki.community_edits (§80 business-logic gates).
	wikiHandlers.SetPointsChecker(walletService)
	wikiHandlers.SetPermissionChecker(rbacResolver)
	// §80 Reader UX: resolves spaces.logo_media_id → signed logo_url on
	// destination cards.
	wikiService.SetMediaResolver(mediaService)

	// Ref: japaconnect-engineering/sections/81-scam-alert-board.md (ADR-089)
	scamAlertStore := scamalert.NewStore(database)
	scamAlertAgentWriter := scamalert.NewAgentWriter(scamAlertStore)
	scamAlertService := scamalert.NewService(scamAlertStore, settingsService)
	scamAlertService.SetFeatureChecker(featureChecker)
	scamAlertService.SetRBAC(rbacResolver)
	scamAlertHandlers := scamalert.NewHandlers(scamAlertService, settingsService)
	// §14: resolve {{...}} literals in scam report descriptions.
	scamAlertHandlers.SetLiteralResolver(literalsCatalog)
	// Wire the Asynq enqueuer for fire-and-forget notification fan-out on
	// report confirmation (Rule 8), the notification service for
	// subscriber dispatch (§35), and the gamification service for the
	// Community Guardian badge (§64). Register the service as the
	// scam_alert:notify_subscribers processor (§81, ADR-089).
	scamAlertService.SetEnqueuer(taskEnqueuer)
	scamAlertService.SetNotifier(notificationService)
	// Subscriber-notification dedup guard — jc:scam_alert:notified:* (24h).
	scamAlertService.SetValkey(vkClient.Redis())
	// §64: the reporter's community_guardian badge fires via the wallet
	// activity pipeline — the emitted event is evaluated by
	// wallet:process_activity_event, not by a direct awarder call.
	scamAlertService.SetActivityEmitter(walletService)
	worker.RegisterScamAlertProcessor(scamAlertService)

	// Ref: japaconnect-engineering/sections/82-japa-planning-groups.md (ADR-090)
	planningGroupStore := planninggroups.NewStore(database)
	planningGroupService := planninggroups.NewService(planningGroupStore, settingsService).
		WithNotifier(notificationService)
	planningGroupService.SetFeatureChecker(featureChecker) // planning_group.enabled + achievement.enabled read feature_flags
	planningGroupHandlers := planninggroups.NewHandlers(planningGroupService, settingsService)
	planningGroupHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in group/milestone text
	// Register the service as the planning_group:expire /
	// planning_group:checkin_reminder processor so the Asynq tasks are
	// handled (§82, ADR-090).
	worker.RegisterPlanningGroupProcessor(planningGroupService)

	// Ref: japaconnect-engineering/sections/83-visa-timeline-tracker.md (ADR-091)
	visaTimelineStore := visatimeline.NewStore(database)
	visaTimelineService := visatimeline.NewService(visaTimelineStore, settingsService).
		WithNotifier(notificationService)
	visaTimelineService.SetFeatureChecker(featureChecker)
	visaTimelineHandlers := visatimeline.NewHandlers(visaTimelineService, settingsService)
	visaTimelineHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in visatimeline responses
	// Wire the wallet service for the anti-gaming reputation gate on shared
	// timelines (§83: contribute to aggregate requires reputation ≥
	// visa_timeline.min_reputation).
	visaTimelineHandlers.SetPointsChecker(walletService)
	// Register the service as the visa_timeline:refresh_stats /
	// visa_timeline:prompt_update processor so the Asynq tasks are
	// handled (§83, ADR-091).
	worker.RegisterVisaTimelineProcessor(visaTimelineService)

	// Ref: japaconnect-engineering/sections/84-community-digest-widget.md (ADR-092)
	digestStore := digest.NewStore(database)
	digestService := digest.NewService(digestStore, settingsService)
	digestService.SetFeatureChecker(featureChecker)
	digestService.SetEnqueuer(taskEnqueuer)
	digestService.SetValkey(vkClient.Redis())
	digestService.SetEmailDispatcher(emailDispatcher)
	digestService.SetLiteralCatalog(literalsCatalog) // §14: resolve {{...}} in public digests + outbound email
	digestHandlers := digest.NewHandlers(digestService, settingsService)
	// Register the service as the digest:generate / digest:send_email
	// processor so the Asynq tasks are handled (§84, ADR-092).
	worker.RegisterDigestProcessor(digestService)

	// Ref: japaconnect-engineering/sections/85-mutual-aid-board.md (ADR-093)
	mutualAidStore := mutualaid.NewStore(database)
	mutualAidService := mutualaid.NewService(mutualAidStore, settingsService)
	mutualAidService.SetNotifier(notificationService)
	mutualAidHandlers := mutualaid.NewHandlers(mutualAidService, settingsService)
	mutualAidHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in mutual-aid post text
	// Wire RBAC resolver for post_type-specific permission checks
	// (create_need, create_skill_swap) and wallet service for the
	// reputation gate on need posts.
	mutualAidHandlers.SetPermissionChecker(rbacResolver)
	mutualAidHandlers.SetPointsChecker(walletService)
	// DM adapter is wired later, after wsDMService is created.

	// Ref: japaconnect-engineering/sections/86-community-calendar.md (ADR-094)
	calendarStore := calendar.NewStore(database)
	calendarService := calendar.NewService(calendarStore, settingsService)
	calendarService.SetFeatureChecker(featureChecker) // calendar.enabled reads feature_flags
	calendarService.SetRBAC(rbacResolver)
	calendarService.SetNotifier(notificationService)
	calendarService.SetValkey(vkClient) // reminder idempotency markers (jc:calendar:reminded:*)
	calendarHandlers := calendar.NewHandlers(calendarService, settingsService)
	calendarHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in event titles/descriptions
	// Register the service as the calendar processor so the
	// calendar:staleness_check / calendar:send_reminders Asynq tasks are
	// handled (§86, ADR-094). The adapter converts calendar.StaleEntry to
	// worker.CalendarStaleEntry — identical shapes in different packages,
	// kept separate because calendar transitively imports worker.
	worker.RegisterCalendarProcessor(calendarProcessorAdapter{svc: calendarService})

	// Register the mutual aid service as the mutual_aid:expire processor
	// so the nightly Asynq task is handled (§85, ADR-093).
	worker.RegisterMutualAidProcessor(mutualAidService)

	// Ref: japaconnect-engineering/sections/87-japa-stage-profiles.md (ADR-095)
	japaStageStore := japastage.NewStore(database)
	japaStageService := japastage.NewService(japaStageStore, settingsService).
		WithNotifier(notificationService).
		WithHoncho(honcho.NewClient(cfg.HonchoURL))
	japaStageService.SetFeatureChecker(featureChecker) // japa_stage.enabled + achievement.enabled read feature_flags
	japaStageService.SetTierResolver(tierService)      // staff-tier quota overrides (001060)
	japaStageHandlers := japastage.NewHandlers(japaStageService, settingsService, asynqClient).WithRedis(vkClient.Redis())
	japaStageHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in japastage responses

	// Ref: japaconnect-engineering/sections/88-ask-an-expat.md (ADR-096)
	amaStore := ama.NewStore(database)
	amaService := ama.NewService(amaStore, settingsService)
	amaService.SetRBAC(rbacResolver)
	amaService.SetWebhookEmitter(&forumWebhookEmitter{svc: webhookService})
	amaService.SetValkey(vkClient.Redis())
	amaHandlers := ama.NewHandlers(amaService)
	// §14: resolve {{...}} literals in AMA titles/bodies.
	amaHandlers.SetLiteralResolver(literalsCatalog)

	// Ref: japaconnect-engineering/sections/89-achievement-feed.md (ADR-097)
	achievementStore := achievement.NewStore(database)
	achievementService := achievement.NewService(achievementStore, contentService, settingsService).
		WithActivityEmitter(&achievementActivityEmitter{svc: walletService})
	achievementService.SetFeatureChecker(featureChecker) // achievement.enabled reads feature_flags
	achievementHandlers := achievement.NewHandlers(achievementService, settingsService)
	achievementHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in achievement titles/bodies

	// Ref: japaconnect-engineering/sections/98-service-directory.md (ADR-106)
	//        japaconnect-engineering/sections/111-service-packages-bookings.md (ADR-123)
	serviceDirStore := servicedir.NewStore(gen.New(database.Reader), gen.New(database.Writer), database)
	serviceDirService := servicedir.NewService(serviceDirStore, contentService, settingsService)
	serviceDirService.SetFeatureChecker(featureChecker)
	// §111 seams: package detail cache (jc:svc_package:*), booking task
	// fan-out, and the §17 platform-fee payment creator.
	serviceDirService.SetCache(vkClient.Redis())
	serviceDirService.SetEnqueuer(taskEnqueuer)
	serviceDirService.SetTierResolver(tierService) // staff-tier quota overrides (001063)
	serviceDirService.SetPayments(&serviceDirPaymentAdapter{svc: paymentService})
	serviceDirService.SetEscrowCoordinator(&serviceEscrowCoordinator{svc: stablecoinService})
	// BUG-014: §98 spec says GET /services/:slug returns "service detail +
	// reviews". The adapter bridges the §29 reviews subsystem to the
	// servicedir.ReviewFetcher interface using the read pool.
	serviceDirReviewFetcher := serviceReviewAdapter{read: gen.New(database.Reader)}
	serviceDirHandlers := servicedir.NewHandlers(serviceDirService, settingsService, rbacResolver, serviceDirReviewFetcher)
	serviceDirHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in service listings

	// Phase 49 — V2 Functional Tools (§90–§97, §99–§101)
	// Ref: japaconnect-engineering/sections/90-97,99-101
	// Shared topic researcher (spec 2026-12-23 §5): one search-then-fetch
	// pipeline for every tool-guide generator — provider search as discovery
	// only, then SSRF-safe platform fetch of result pages into evidence
	// passages. Same provider indirection and settings surface as the
	// composer's search wiring below.
	topicResearcher := promoter.NewTopicResearcher(func(ctx context.Context, query string, limit int) ([]ai.WebSearchResult, error) {
		_, results, err := ai.SearchWeb(ctx, &http.Client{Timeout: composeFetchSearchTimeout}, settingsService, query, limit)
		return results, err
	})

	visaRoutesStore := visaroutes.NewStore(database)
	visaRoutesService := visaroutes.NewService(visaRoutesStore, settingsService)
	visaRoutesService.SetFeatureChecker(featureChecker)
	visaRoutesService.SetTopicResearcher(topicResearcher)
	visaRoutesHandlers := visaroutes.NewHandlers(visaRoutesService, settingsService)
	visaRoutesHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in visaroutes responses

	appointmentAlertStore := appointmentalert.NewStore(database)
	appointmentAlertService := appointmentalert.NewService(appointmentAlertStore, settingsService)
	appointmentAlertService.SetFeatureChecker(featureChecker)
	appointmentAlertService.SetEnqueuer(taskEnqueuer)
	appointmentAlertService.SetNotifier(notificationService)
	appointmentAlertService.SetCache(vkClient.Redis())
	// Premium-tier polling + SMS channel gating (§91, ADR-099). The RBAC
	// resolver is used to check the appointment_alert.premium permission;
	// the SMS sender is nil for now (pending platform-wide SMS gateway
	// integration) and SMS dispatch degrades to a warning log.
	appointmentAlertService.SetRBAC(rbacResolver)
	appointmentAlertHandlers := appointmentalert.NewHandlers(appointmentAlertService, settingsService)
	// Register the service as the embassy alerter processor so the
	// embassy:poll / embassy:dispatch_alerts / embassy:expire_checks Asynq
	// tasks are handled (§91, ADR-099).
	worker.RegisterEmbassyAlerterProcessor(appointmentAlertService)

	arrivalChecklistStore := arrivalchecklist.NewStore(database)
	arrivalChecklistService := arrivalchecklist.NewService(arrivalChecklistStore, settingsService)
	arrivalChecklistService.SetFeatureChecker(featureChecker)
	arrivalChecklistService.SetTopicResearcher(topicResearcher)
	arrivalChecklistHandlers := arrivalchecklist.NewHandlers(arrivalChecklistService, settingsService)
	arrivalChecklistHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in arrivalchecklist responses

	credentialCheckerStore := credentialchecker.NewStore(database)
	credentialCheckerService := credentialchecker.NewService(credentialCheckerStore, settingsService)
	credentialCheckerService.SetEnqueuer(taskEnqueuer)
	credentialCheckerService.SetFeatureChecker(featureChecker)
	credentialCheckerService.SetTopicResearcher(topicResearcher)
	credentialCheckerHandlers := credentialchecker.NewHandlers(credentialCheckerService, settingsService)
	credentialCheckerHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in credentialchecker responses

	cvFormatterStore := cvformatter.NewStore(database)
	cvFormatterService := cvformatter.NewService(cvFormatterStore, settingsService)
	cvFormatterService.SetFeatureChecker(featureChecker)
	cvFormatterService.SetRBAC(rbacResolver)
	cvFormatterService.SetEnqueuer(taskEnqueuer)
	cvFormatterService.SetTierResolver(tierService) // staff-tier quota overrides (001060)
	cvFormatterService.SetCache(&cvFormatterCache{rdb: vkClient.Redis()})
	cvFormatterHandlers := cvformatter.NewHandlers(cvFormatterService, settingsService)

	housingGuideStore := housingguide.NewStore(database)
	housingGuideService := housingguide.NewService(housingGuideStore, settingsService)
	housingGuideService.SetFeatureChecker(featureChecker)
	housingGuideService.SetTopicResearcher(topicResearcher)
	housingGuideService.SetEnqueuer(taskEnqueuer)
	housingGuideHandlers := housingguide.NewHandlers(housingGuideService, settingsService)
	housingGuideHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in housingguide responses

	attestationGuideStore := attestationguide.NewStore(database)
	attestationGuideService := attestationguide.NewService(attestationGuideStore, settingsService)
	attestationGuideService.SetTopicResearcher(topicResearcher)
	attestationGuideService.SetFeatureChecker(featureChecker)
	attestationGuideHandlers := attestationguide.NewHandlers(attestationGuideService, settingsService)
	attestationGuideHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in attestationguide responses

	languageTestHubStore := languagetesthub.NewStore(database)
	languageTestHubService := languagetesthub.NewService(languageTestHubStore, settingsService)
	languageTestHubService.SetFeatureChecker(featureChecker)
	languageTestHubHandlers := languagetesthub.NewHandlers(languageTestHubService, settingsService)
	languageTestHubHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in languagetesthub responses

	taxCalculatorStore := taxcalculator.NewStore(database)
	taxCalculatorService := taxcalculator.NewService(taxCalculatorStore, settingsService)
	taxCalculatorService.SetFeatureChecker(featureChecker)
	taxCalculatorHandlers := taxcalculator.NewHandlers(taxCalculatorService, settingsService)

	communityLocatorStore := communitylocator.NewStore(database)
	communityLocatorService := communitylocator.NewService(communityLocatorStore, settingsService)
	communityLocatorService.SetFeatureChecker(featureChecker)
	communityLocatorService.SetTopicResearcher(topicResearcher)
	communityLocatorHandlers := communitylocator.NewHandlers(communityLocatorService, settingsService)
	communityLocatorHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in communitylocator responses

	// ADR-141 phase 1 — OGA9 federation sync: pull is canonical, push intake
	// verifies against per-org pairing credentials resolved through env-backed
	// references (never the database). The worker adapter drops the result
	// struct — worker must not import feature packages (import-cycle rule).
	communityLocatorSync := communitylocator.NewSyncService(communityLocatorStore, settingsService,
		communitylocator.PairingSecretResolver(),
		func(taskType string, payload []byte) error { return taskEnqueuer.Enqueue(taskType, payload) },
		slog.Default())
	worker.SetOGA9Syncer(oga9SyncAdapter{sync: communityLocatorSync})
	communityLocatorIntake := communitylocator.NewIntakeHandlers(communityLocatorSync)
	communityLocatorIntake.SetOAuthLookup(func(ctx context.Context, userID pgtype.UUID, provider string) (string, error) {
		sub, err := gen.New(database.Reader).GetOAuthProviderUserID(ctx, gen.GetOAuthProviderUserIDParams{
			UserID:   userID,
			Provider: provider,
		})
		if err != nil {
			return "", err
		}
		return sub, nil
	})

	crsCalculatorStore := crscalculator.NewStore(database)
	crsCalculatorService := crscalculator.NewService(crsCalculatorStore, settingsService)
	crsCalculatorService.SetEnqueuer(taskEnqueuer)
	crsCalculatorHandlers := crscalculator.NewHandlers(crsCalculatorService, settingsService)
	// §122: emit feature.gate_hit on publicapi tier-gate denies.
	publicapi.SetGateTracker(func(ctx context.Context, userID pgtype.UUID, feature, requiredTier string) {
		_, _ = analyticsService.TrackEvent(ctx, analytics.TrackEventInput{
			EventType: analytics.EventFeatureGateHit, UserID: userID,
			EntityType: "feature", Meta: map[string]any{"feature": feature, "required_tier": requiredTier},
		})
	})
	// §122: emit feature.<slug> events on feature-gate-allowed requests —
	// powers the feature_used/feature_not_used predicates. Flag names carry
	// ".enabled" suffixes; the event slug strips it (checklist.enabled →
	// feature.checklist).
	features.SetUsageTracker(func(ctx context.Context, r *http.Request, flag string) {
		var uid pgtype.UUID
		session := ""
		if u := auth.FromContext(ctx); u != nil {
			uid = u.UserID
			session = u.SessionID
		} else {
			session = nextactions.GuestSessionKey(r)
		}
		_, _ = analyticsService.TrackEvent(ctx, analytics.TrackEventInput{
			EventType:  analytics.EventType("feature." + strings.TrimSuffix(flag, ".enabled")),
			UserID:     uid,
			SessionID:  session,
			EntityType: "feature",
		})
	})

	// Ref: japaconnect-engineering/sections/71-readiness-assessment.md (ADR-071)
	assessmentStore := assessment.NewStore(database)
	assessmentService := assessment.NewService(assessmentStore, settingsService)
	assessmentService.SetEnqueuer(taskEnqueuer)
	assessmentService.SetActivityEmitter(walletService) // §64: japa_ready badge
	assessmentHandlers := assessment.NewHandlers(assessmentService, settingsService)
	assessmentHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in assessment responses
	assessmentHandlers.SetFeatureChecker(featureChecker)
	assessmentHandlers.SetFeedService(feedService)

	// Wire the Readiness Assessment checker into the japa stage service and
	// register the japa_stage:recommend processor (§87, ADR-095). The
	// assessment store satisfies japastage.AssessmentChecker; the service
	// satisfies worker.JapaStageProcessor.
	japaStageService.WithAssessmentChecker(assessmentStore)
	worker.RegisterJapaStageProcessor(japaStageService)

	// Ref: japaconnect-engineering/sections/72-cost-of-living.md (ADR-072)
	costOfLivingStore := costofliving.NewStore(database)
	costOfLivingService := costofliving.NewService(costOfLivingStore, settingsService)
	costOfLivingService.SetFeatureChecker(featureChecker) // col_calculator.enabled reads feature_flags
	costOfLivingHandlers := costofliving.NewHandlers(costOfLivingService, settingsService)
	costOfLivingHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in costofliving responses

	// Ref: japaconnect-engineering/sections/73-scholarship-finder.md (ADR-073)
	scholarshipsStore := scholarships.NewStore(database)
	scholarshipsService := scholarships.NewService(scholarshipsStore, settingsService)
	scholarshipsService.SetFeatureChecker(featureChecker)
	scholarshipsService.SetEnqueuer(taskEnqueuer)
	scholarshipsHandlers := scholarships.NewHandlers(scholarshipsService)
	scholarshipsHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in scholarships responses
	worker.RegisterScholarshipSyncer(scholarshipsStore)

	// Ref: japaconnect-engineering/sections/74-remittance-tracker.md (ADR-075)
	remittanceStore := remittance.NewStore(database)
	remittanceService := remittance.NewService(remittanceStore, settingsService)
	remittanceService.SetFeatureChecker(featureChecker)
	remittanceService.SetCache(vkClient.Redis())       // VALKEY-004: jc:remit:* corridor rate cache
	remittanceService.SetEnqueuer(taskEnqueuer)        // admin fetch trigger + alert check tasks
	remittanceService.SetNotifier(notificationService) // rate-alert notification dispatch (ADR-075 §4)
	remittanceHandlers := remittance.NewHandlers(remittanceService, settingsService)
	remittanceHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in remittance responses

	// Ref: japaconnect-engineering/sections/112-fx-converter.md (ADR-125)
	// FX converter — matrix service + the rate-provider adapter that feeds
	// the seeded 'mid-market' benchmark provider on remittance:fetch_rates.
	fxService := fx.NewService(fx.NewStore(database), settingsService)
	fxService.SetFeatureChecker(featureChecker)
	fxService.SetCache(vkClient.Redis()) // jc:fx:matrix:* base-matrix cache
	fxHandlers := fx.NewHandlers(fxService)
	remittanceService.SetProviders(map[string]remittance.RateProvider{
		"mid-market": fx.NewAdapter(fxService, nil),
	})

	// §58+§112: wiki money-field "(base)" equivalents resolve through the
	// fx matrix; local-only display when the provider is absent.
	wikiService.SetFxRateProvider(fxService)
	costOfLivingService.SetFxRateProvider(fxService)
	// §58+§112: JCE currency cells normalize via geo_space_id → country
	// currency → fx base rate.
	comparisonService.SetFxRateProvider(fxService)
	comparisonService.SetCurrencyResolver(wikiStore)

	pofCalculatorStore := pofcalculator.NewStore(database)
	pofCalculatorService := pofcalculator.NewService(pofCalculatorStore, settingsService)
	pofCalculatorService.SetFXConverter(pofFXAdapter{svc: remittanceService})
	pofCalculatorService.SetEnqueuer(taskEnqueuer)
	pofCalculatorHandlers := pofcalculator.NewHandlers(pofCalculatorService, settingsService)

	ecaGuideStore := ecaguide.NewStore(database)
	ecaGuideService := ecaguide.NewService(ecaGuideStore, settingsService)
	ecaGuideService.SetEnqueuer(taskEnqueuer)
	ecaGuideService.SetFeatureChecker(featureChecker)
	ecaGuideHandlers := ecaguide.NewHandlers(ecaGuideService, settingsService)
	ecaGuideHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in ecaguide responses

	// §97 pattern extended: publishing a tool-category guide auto-provisions
	// a draft row for its natural key in whichever tool owns the category —
	// attestation (document_type + corridor), eca (provider + destination +
	// purpose), credential (profession + corridor), housing (destination +
	// optional city + accommodation_type). The fan-out replaces the
	// single attestation hook; each service early-returns on foreign
	// categories and no-ops when its feature flag is off.
	contentService.SetGuidePublishHook(guidePublishFanout{hooks: []content.GuidePublishHook{
		attestationGuideService,
		ecaGuideService,
		credentialCheckerService,
		housingGuideService,
	}})

	// Guide↔tool reverse binding (conventions/guide-tool-binding.md):
	// the same four services implement toollink.Binder — the read-time
	// reverse of the publish hook — so guide detail responses carry the
	// tool_links payload every surface consumes generically.
	contentHandlers.SetToolLinker(toollink.Fanout{Binders: []toollink.Binder{
		attestationGuideService,
		ecaGuideService,
		credentialCheckerService,
		housingGuideService,
		// Tool stub guides (the backing entities for /tools/{slug}
		// discussions) bind their tool page as a landing-only link so
		// the guide renders the generic CTA card into the tool.
		&toollink.StubBinder{Enabled: featureChecker.IsEnabled},
	}})

	sopGeneratorStore := sopgenerator.NewStore(database)
	sopGeneratorService := sopgenerator.NewService(sopGeneratorStore, settingsService)
	sopGeneratorService.SetEnqueuer(taskEnqueuer)
	sopGeneratorService.SetCache(&sopQuotaCache{rdb: vkClient.Redis()})
	sopGeneratorService.SetTierResolver(tierService) // staff-tier quota overrides (001062)
	sopGeneratorHandlers := sopgenerator.NewHandlers(sopGeneratorService, settingsService)
	sopGeneratorHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in sopgenerator responses

	// Ref: japaconnect-engineering/sections/61-self-serve-ads.md (ADR-079)
	adsSelfServeStore := adsselfserve.NewStore(database)
	adsSelfServeService := adsselfserve.NewService(adsSelfServeStore, settingsService)
	adsSelfServeService.SetEnqueuer(taskEnqueuer)
	adsSelfServeService.SetNotifier(adsNotificationAdapter{svc: notificationService})
	adsSelfServeService.SetBalanceChecker(adsBalanceChecker{wallet: walletService, db: database})
	adsSelfServeHandlers := adsselfserve.NewHandlers(adsSelfServeService)

	// Ref: japaconnect-engineering/sections/77-flutter-mobile-app.md (ADR-074)
	// Mobile push device registration + admin push test.
	devicesStore := devices.NewStore(database)
	devicesService := devices.NewService(devicesStore, settingsService)
	devicesService.SetFeatureChecker(featureChecker) // push.enabled reads feature_flags
	// Wire the FCM/APNs CompositeDispatcher. It reads credentials per-platform
	// from system_settings (hot-reloadable per Rule 3). When credentials are
	// not configured, Dispatch returns a clear error per-token (§77).
	devicesService.SetDispatcher(devices.NewCompositeDispatcher(settingsService))
	devicesHandlers := devices.NewHandlers(devicesService)

	// Register all v2 background-task processors with the worker. Without
	// this call every v2 Asynq task handler logs "no processor registered,
	// skipping" and returns nil — all v2 background work is a silent no-op.
	// Ref: sections 60-78, ADRs 061-086.
	workerv2.RegisterV2Processors(
		database,
		jobsService,
		gamificationService,
		contentImportService,
		assessmentService,
		scholarshipsService,
		remittanceService,
		fxService,
		referralService,
		adsSelfServeService,
		devicesService,
		notificationService,
	)

	// AI Content Studio (Section 75, ADR-076).
	studioStore := studio.NewStore(database)
	studioService := studio.NewService(studioStore, settingsService)
	studioService.SetFeatureChecker(featureChecker) // studio.enabled reads feature_flags
	studioService.SetEnqueuer(taskEnqueuer)
	// §14: studio guide generation targets the live admin-configured
	// category set, not the seeded list.
	studioService.SetGuideCategoryLister(func(ctx context.Context) ([]string, error) {
		cats, err := cfService.ListGuideCategories(ctx)
		if err != nil {
			return nil, err
		}
		slugs := make([]string, 0, len(cats))
		for _, c := range cats {
			slugs = append(slugs, c.Slug)
		}
		return slugs, nil
	})
	studioHandlers := studio.NewHandlers(studioService)
	studioHandlers.SetPersonaService(personasService)
	// The full §75 generation pipeline adapter (persona voice → AI gateway →
	// draft content → HITL review / auto-publish) is registered as the
	// StudioProcessor after aiStore/aiDispatcher are created (see below).

	// Participation Orchestration Engine (Section 76, ADR-077).
	participationService := participation.NewService(database, settingsService, vkClient.Redis())
	participationService.SetFeatureChecker(featureChecker) // participation.enabled reads feature_flags
	participationService.SetEnqueuer(taskEnqueuer)
	participationService.SetEventTracker(analyticsService)        // ADR-068 §4: synthetic event tracking
	personas.SetHighStakesGate(participation.IsHighStakesContent) // single canonical gate
	ai.SetHighStakesGate(participation.IsHighStakesContent)       // BUG-002: AI content tools use same gate
	worker.RegisterPersonaProcessor(participationService)

	// Mentorship subsystem (Section 35, §102 ADR-110).
	mentorshipService := mentorship.NewService(database)
	mentorshipService.SetEnqueuer(taskEnqueuer)
	mentorshipService.SetSettingsProvider(settingsService)
	mentorshipService.SetTierResolver(tierService) // staff-tier quota overrides (001060)
	mentorshipService.SetEventTracker(analyticsEventTrackerAdapter{analyticsService})
	// 000824 unification: connection lifecycle + mentor shadow listing
	// delegate to servicedir bookings/listings. The servicedir service
	// gets the same tracker seam — the frontend's real mentorship flow
	// (services bookings) emits the §102 events there.
	serviceDirService.SetEventTracker(analyticsEventTrackerAdapter{analyticsService})
	mentorshipService.SetBookingBackend(serviceDirService)
	// Gamification v2 — role-aware mentorship activity emissions.
	mentorshipService.SetActivityEmitter(walletService)
	// §102 2026-11-28 — member mentor applications: eligibility probe,
	// mentors-group grant seam (rbac.Store handles perm-cache invalidation
	// + the mentor-retire sweep on revoke), and decision notifications.
	mentorshipService.SetPermChecker(rbacResolver)
	mentorshipService.SetPermCacheInvalidator(rbacStore)
	mentorshipService.SetApplicationNotifier(notificationService)
	mentorshipHandlers := mentorship.NewHandlers(mentorshipService)
	mentorshipHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in mentorship responses

	// Page Builder subsystem (Section 16 — Page Builder admin CRUD).
	pagebuilderService := pagebuilder.NewService(database)
	pagebuilderService.SetRedis(vkClient.Redis())
	pagebuilderService.SetSettings(settingsService) // Rule 3: page.cache_ttl_secs
	pagebuilderHandlers := pagebuilder.NewHandlers(pagebuilderService)

	// Widget configurations subsystem (Section 16 — data-source-driven dynamic
	// blocks with Valkey-cached rendering).
	widgetStore := widgets.NewStore(database)
	widgetRenderer := widgets.NewRenderer(database.Reader)
	widgetService := widgets.NewService(widgetStore, widgetRenderer, vkClient.Redis())
	widgetHandlers := widgets.NewHandlers(widgetService)
	widgetHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in rendered widget data post-cache

	// Wire the widget resolver into the page builder so GetPublishedPage
	// can server-side resolve widget blocks (Section 16: "blocks + resolved
	// widget data").
	pagebuilderHandlers.SetWidgetResolver(widgetService)
	pagebuilderHandlers.SetLiteralCatalog(literalsCatalog)

	// Register analytics processor with worker for background tasks.
	analyticsAdapter := analytics.NewWorkerAdapter(analyticsService)
	worker.RegisterAnalyticsProcessor(analyticsAdapter)

	// AI Core subsystem (Section 20 — AI Core).
	aiDispatcher := ai.NewDispatcher()
	participationService.SetTextGenerator(&personaTextGenerator{dispatcher: aiDispatcher, settings: settingsService})

	// jceAIDispatcher adapts *ai.Dispatcher to the narrow interface the jce
	// package defines, keeping the ai package out of the jce dependency graph
	// and avoiding an import cycle.
	jceAIDispatcher := &aiDispatcherAdapter{d: aiDispatcher}

	// Section 104 — AI Content Campaigns.
	campaignStore := campaign.NewStore(database)
	campaignPlanner := campaign.NewDefaultPlanner(aiDispatcher)
	campaignService := campaign.NewService(campaignStore, campaignPlanner, personasService, studioService, rbacResolver, settingsService)
	campaignService.SetFeatureChecker(featureChecker) // campaign.enabled reads feature_flags
	campaignHandlers := campaign.NewHandlers(campaignService)

	// §102: wire the AI embedder into the mentorship service for
	// mentor:generate_embedding tasks (ADR-110).
	mentorshipService.SetEmbedder(ai.NewRAGEmbedder(aiDispatcher))

	// JCE item_ref resolver registry — backed by content, spaces, and tool services.
	jceResolver := resolver.NewRegistry()
	jceReadQueries := gen.New(database.Reader)

	jceResolver.Register("content", resolver.NewContentResolver(contentService))
	jceResolver.Register("comparison", resolver.NewComparisonResolver(contentService, jceReadQueries))
	jceResolver.Register("space", resolver.NewSpaceResolver(
		spaceService,
		resolver.WithCOLStore(costOfLivingStore),
		resolver.WithVisaService(visaRoutesService),
		resolver.WithQueries(jceReadQueries),
	))
	jceResolver.Register("university", resolver.NewUniversityResolver(
		spaceService,
		resolver.WithCOLStore(costOfLivingStore),
		resolver.WithVisaService(visaRoutesService),
		resolver.WithQueries(jceReadQueries),
	))
	jceResolver.Register("country", resolver.NewSpaceTypeResolver(
		spaceService, "country", "country",
		resolver.WithCOLStore(costOfLivingStore),
		resolver.WithVisaService(visaRoutesService),
		resolver.WithQueries(jceReadQueries),
	))
	jceResolver.Register("state", resolver.NewSpaceTypeResolver(
		spaceService, "state", "state",
		resolver.WithCOLStore(costOfLivingStore),
		resolver.WithVisaService(visaRoutesService),
		resolver.WithQueries(jceReadQueries),
	))
	jceResolver.Register("city", resolver.NewSpaceTypeResolver(
		spaceService, "city", "city",
		resolver.WithCOLStore(costOfLivingStore),
		resolver.WithVisaService(visaRoutesService),
		resolver.WithQueries(jceReadQueries),
	))
	jceResolver.Register("course", resolver.NewCourseResolver(universityCourseService, resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("product", resolver.NewProductResolver(resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("provider", resolver.NewProviderResolver(resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("deal", resolver.NewDealResolver(resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("col_city", resolver.NewCityResolver(costOfLivingStore, resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("visa_route", resolver.NewVisaRouteResolver(visaRoutesService, resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("scholarship", resolver.NewScholarshipResolver(scholarshipsService))
	jceResolver.Register("languagetest", resolver.NewLanguageTestResolver(languageTestHubService, resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("mentor", resolver.NewMentorResolver(mentorshipService, resolver.WithQueries(jceReadQueries)))
	// §80 Tool Surface Hydration: housing_guide registered so wiki field ops
	// and JCE comparisons can target housing_guides rows.
	jceResolver.Register("housing_guide", resolver.NewHousingGuideResolver(housingGuideService, resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("attestation_guide", resolver.NewAttestationGuideResolver(attestationGuideService, resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("eca_guide", resolver.NewECAGuideResolver(ecaGuideService, resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("credential_pathway", resolver.NewCredentialPathwayResolver(credentialCheckerService, resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("pof_requirement", resolver.NewPOFRequirementResolver(pofCalculatorService))
	jceResolver.Register("tax_guide", resolver.NewTaxGuideResolver(taxCalculatorService))
	jceResolver.Register("remittance", resolver.NewDBResolver(database.Reader, resolver.DBConfig{
		Entity: "remittance", Table: "remittance_providers", IDColumn: "id", TitleColumn: "name", SlugColumn: "slug",
		DescColumn: "website_url", PlatformColumn: "", ActiveWhere: "t.is_active = true",
	}, resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("organization", resolver.NewDBResolver(database.Reader, resolver.DBConfig{
		Entity: "organization", Table: "organizations", IDColumn: "id", TitleColumn: "name", SlugColumn: "slug",
		DescColumn: "description", PlatformColumn: "", ActiveWhere: "t.verified = true",
		GeoSpaceIDColumn: "geo_space_id", CountryColumn: "country_code", FieldValuesColumn: "field_values",
		FilterParam: "org_type", FilterColumn: "org_type",
	}, resolver.WithQueries(jceReadQueries)))
	// bank entities live in the dedicated banks table (001045) — informational
	// wiki entities, never organizations, so no org_type discriminator or
	// verified gate applies.
	jceResolver.Register("bank", resolver.NewDBResolver(database.Reader, resolver.DBConfig{
		Entity: "bank", Table: "banks", IDColumn: "id", TitleColumn: "name", SlugColumn: "slug",
		DescColumn: "description", PlatformColumn: "", ActiveWhere: "t.is_active = true",
		GeoSpaceIDColumn: "geo_space_id", CountryColumn: "country_code", FieldValuesColumn: "field_values",
	}, resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("job", resolver.NewDBResolver(database.Reader, resolver.DBConfig{
		Entity: "job", Table: "intel_jobs", IDColumn: "id", TitleColumn: "title", SlugColumn: "",
		DescColumn: "description", PlatformColumn: "", ActiveWhere: "t.verification_status = 'verified'",
		GeoSpaceIDColumn: "country_space_id", CountryColumn: "country", TagsColumn: "skills",
	}, resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("job_listing", resolver.NewJobListingResolver(contentService))
	jceResolver.Register("travel", resolver.NewDBResolver(database.Reader, resolver.DBConfig{
		Entity: "travel", Table: "travel_providers", IDColumn: "id", TitleColumn: "name", SlugColumn: "slug",
		DescColumn: "", PlatformColumn: "", ActiveWhere: "t.is_active = true",
	}, resolver.WithQueries(jceReadQueries)))
	// JCE ↔ wiki mapping: entity-bound wiki kinds get resolvers so comparisons
	// and wiki field ops can target them. neighborhood is space-backed;
	// embassy binds monitored_embassies until a dedicated embassies table lands.
	jceResolver.Register("neighborhood", resolver.NewSpaceTypeResolver(
		spaceService, "neighborhood", "neighborhood",
		resolver.WithCOLStore(costOfLivingStore),
		resolver.WithQueries(jceReadQueries),
	))
	jceResolver.Register("region", resolver.NewSpaceTypeResolver(
		spaceService, "region", "region",
		resolver.WithQueries(jceReadQueries),
	))
	jceResolver.Register("attraction", resolver.NewSpaceTypeResolver(
		spaceService, "attraction", "attraction",
		resolver.WithQueries(jceReadQueries),
	))
	// program entities are canonical university_course_catalog rows, not
	// spaces — the 'program' space type exists for wiki categorization only.
	jceResolver.Register("program", resolver.NewDBResolver(database.Reader, resolver.DBConfig{
		Entity: "program", Table: "university_course_catalog", IDColumn: "id",
		TitleColumn: "title", SlugColumn: "slug", DescColumn: "description",
		ActiveWhere: "t.deleted_at IS NULL AND t.is_published = true",
	}, resolver.WithQueries(jceReadQueries)))
	jceResolver.Register("embassy", resolver.NewDBResolver(database.Reader, resolver.DBConfig{
		Entity: "embassy", Table: "embassies", IDColumn: "id", TitleColumn: "name", SlugColumn: "slug",
		DescColumn: "address", ActiveWhere: "t.is_active = true",
		GeoSpaceIDColumn: "host_space_id",
	}, resolver.WithQueries(jceReadQueries)))
	comparisonService.SetResolver(jceResolver)
	// §80 Community Field Ops: the wiki service resolves suggest/target
	// entities through the same item_ref registry and busts JCE comparison
	// caches via the comparison service when a fields revision is approved
	// (§30 Sub-spec 5 propagation, wiki:fields_propagate).
	wikiService.SetEntityResolver(jceResolver)
	wikiService.SetJCECacheBuster(comparisonService)

	// JCE Sub-spec 4 service and handlers — must be created after
	// comparisonService and jceResolver are wired so data sources, freshness,
	// and refresh receive a fully configured comparison service and resolver
	// registry.
	jceService := jce.NewService(database, comparisonService, jceResolver, settingsService, vkClient.Redis())
	jceService.SetFeatureChecker(featureChecker)
	jceService.SetEnqueuer(taskEnqueuer)
	jceService.SetAIDispatcher(jceAIDispatcher)

	// Wire the JCE ingestion service into the worker package so the
	// jce:refresh_values Asynq handler can process refresh jobs.
	worker.RegisterJCEService(jceService)
	jceHandlers := jce.NewHandlers(jceService)

	// Register Xiaomi MiMo as the primary content generation + chat provider.
	// The "chat" category is required by the unified chat handler — without it,
	// every /ai/chat request fails with "no providers registered for category
	// \"chat\"". The same Xiaomi provider serves both categories.
	// "moderation" is used by the spam pipeline's AI classification layer
	// (checkAIClassification) for semantic spam detection.
	if cfg.XiaomiAPIKey != "" {
		xiaomiProvider := ai.NewXiaomiProvider(cfg.XiaomiAPIKey, "")
		aiDispatcher.RegisterProvider("content_generation", xiaomiProvider)
		aiDispatcher.RegisterProvider("chat", xiaomiProvider)
		aiDispatcher.RegisterProvider("moderation", xiaomiProvider)
		aiDispatcher.RegisterProvider("extraction", xiaomiProvider)
		// "classification" serves the intel relevance gate's borderline
		// band (spec §4) — cheap yes/no calls, same provider.
		aiDispatcher.RegisterProvider("classification", xiaomiProvider)
		slog.Info("ai: registered xiaomi provider", "model", ai.XiaomiModelFlash, "categories", []string{"content_generation", "chat", "moderation", "extraction", "classification"})
	}

	// Wire the AI classifier into the spam pipeline so the
	// checkAIClassification layer can call the moderation category for
	// semantic spam detection. When no moderation provider is registered,
	// the classifier returns a zero result and the pipeline degrades to
	// rule-only mode.
	spamPipeline.SetClassifier(spam.NewAIClassifier(aiDispatcher))

	aiStore := ai.NewStore(database.Reader, database.Writer)

	// Read the AI extraction model from system_settings (Rule 3, INTEL-007).
	// When empty, the provider's configured default model is used (so
	// changing the model in the AI Providers UI takes effect without
	// also updating this setting). This model is stamped on every
	// AI-generated content row created by the promoters (ADR-088, INTEL-003).
	intelExtractionModel := settingsService.GetStringOr(context.Background(), "intel.extraction_model", "")
	// Meter worker-side AI calls (extraction, relevance classification) into
	// ai_usage_log — they bypass the HTTP handlers where usage was
	// previously recorded, leaving all pipeline spend unmetered.
	intelAIUsage := &intelUsageRecorder{
		store: aiStore,
		costs: ai.NewCostEstimator(settingsService),
	}

	// Resolve the fallback author ID for intelligence promoters. The
	// intel.default_persona_id system setting points to an AI persona whose
	// backing bot user (is_bot=true) is stamped as contents.author_id when a
	// source has no explicit persona_id. Falls back to the super admin user
	// if the setting is missing or the persona lookup fails — the fallback
	// must be a valid users(id) row to avoid the FK violation on
	// contents.author_id (BUG: the prior code passed a default platform UUID, which
	// is a platform UUID, not a user UUID).
	var intelDefaultAuthorID pgtype.UUID

	if personaIDStr := settingsService.GetStringOr(context.Background(), "intel.default_persona_id", ""); personaIDStr != "" {
		var personaID pgtype.UUID
		if err := personaID.Scan(personaIDStr); err == nil && personaID.Valid {
			if userID, err := intelStores.GetPersonaUserID(context.Background(), personaID); err == nil && userID.Valid {
				intelDefaultAuthorID = userID
			} else {
				slog.Warn("server: intel.default_persona_id resolve failed, falling back to platform system bot", "error", err)
			}
		}
	}

	if intelDefaultAuthorID == (pgtype.UUID{}) {
		// Final fallback: the platform system bot — a roleless machine
		// identity, so auto-promote jobs can never borrow human privileges
		// even in this misconfiguration posture (spec 2026-12-22 §2).
		if sysUID, err := lookupSystemUserID(context.Background(), database); err == nil && sysUID.Valid {
			intelDefaultAuthorID = sysUID
		} else {
			slog.Error("server: could not resolve platform system bot for intel promoter fallback", "error", err)
		}
	}

	// RAG Knowledge Layer construction is hoisted ahead of the composition
	// engine because the composer's spec-grounding retriever is a second
	// caller of the §121 privileged retrieval path (spec 2026-12-22). All
	// downstream RAG wiring (indexers, handlers) stays in place below.
	ragStore := rag.NewStore(database)
	ragService := rag.NewService(ragStore, settingsService)
	ragService.SetEmbedder(ai.NewRAGEmbedder(aiDispatcher))
	ragService.SetEnqueuer(taskEnqueuer)
	ragService.SetCache(vkClient.Redis())
	ragService.SetFeatureChecker(featureChecker) // rag.enabled reads feature_flags

	// Guide composition engine (operator directive 2026-12-20): at promotion
	// time one content_generation turn writes the comprehensive reader-facing
	// body — replacing the thin deterministic field-list stub — and surfaces
	// supplementary structured fields the single captured landing page could
	// not evidence. Metered through the same gateway wrapper as extraction so
	// composition spend lands in ai_usage_log. intel.composition_enabled=false
	// degrades every promoter to pre-composition stub behavior with zero spend.
	studioGuideComposer := promoter.NewGuideComposer(
		&intelMeteredAIGateway{inner: aiDispatcher, usage: intelAIUsage},
		time.Duration(settingsService.GetIntOr(context.Background(), "intel.composition_timeout_seconds", 960))*time.Second,
		promoter.WithComposerModel(settingsService.GetStringOr(context.Background(), "ai.model.default.content_generation", "")),
		promoter.WithComposerInternalLinkProvider(&intelComposeInternalLinkProvider{queries: gen.New(database.Reader)}),
		promoter.WithComposerImageProvider(composeImageryProvider(composeImageryDeps{
			stock:      stockService,
			media:      mediaService,
			dispatcher: aiDispatcher,
			usage:      aiStore,
			costs:      ai.NewCostEstimator(settingsService),
			settings:   settingsService,
			flags:      featureChecker,
			uploaderID: intelDefaultAuthorID,
		})),
		promoter.WithComposerVoiceResolver((&intelComposeVoiceResolver{intel: intelStores, personas: personasStore, settings: settingsService}).ResolvePersonaVoice),
		promoter.WithComposerHumanizeResolver(intelComposeHumanizeResolver(settingsService)),
		promoter.WithComposerWebSearcher(func(ctx context.Context, query string, limit int) ([]ai.WebSearchResult, error) {
			// The existing agent external-search settings are the admin-controlled
			// reachability surface. Search is discovery only; the composer fetches
			// result pages through its SSRF-safe context builder before use.
			_, results, err := ai.SearchWeb(ctx, &http.Client{Timeout: composeFetchSearchTimeout}, settingsService, query, limit)
			return results, err
		}),
		promoter.WithComposerMinWordsResolver(func(ctx context.Context, contentType string) int {
			return content.SeoMinWordsForType(func(key string, def int) int {
				return settingsService.GetIntOr(ctx, key, def)
			}, contentType)
		}),
		// Spec-grounded generation (spec 2026-12-22): the retriever rides the
		// §121 privileged path; the resolver folds both feature flags into the
		// capability gate. The elevation gate lives in the studio adapter —
		// grounding still requires all three gates to pass.
		promoter.WithComposerSpecRetriever(&specGroundingRetriever{svc: ragService}),
		promoter.WithComposerSpecGroundingResolver(specGroundingResolver(featureChecker, settingsService)),
	)

	// intel.composition_enabled controls autonomous promotion spend only. An
	// explicit Studio generation request always uses the composition engine;
	// disabling autonomous enrichment must not degrade deliberate editorial
	// generation back to the legacy one-shot prompt.
	var intelGuideComposer *promoter.GuideComposer
	if settingsService.GetBoolOr(context.Background(), "intel.composition_enabled", true) {
		intelGuideComposer = studioGuideComposer
	}

	// Wiki generation composes through the same engine (spec 2026-12-23):
	// researched, outline-structured, contract-compliant drafts for every
	// entry point — the agent tool, studio wiki_page routing, and MCP alike.
	// Deliberate editorial generation is never degraded by the autonomous-
	// promotion toggle, so the wiki adapter uses the studio composer
	// unconditionally.
	wikiService.SetDraftComposer(&wikiComposerAdapter{
		composer: studioGuideComposer,
		perms:    rbacResolver,
		userBots: gen.New(database.Reader),
	})

	// Register the full §75 generation pipeline adapter (persona voice →
	// AI gateway → draft content → HITL review / auto-publish) as the
	// StudioProcessor so content:generate_draft, studio:run_batch, and
	// studio:retry_failed run the real pipeline instead of a no-op.
	worker.RegisterStudioProcessor(&studioDraftProcessorAdapter{
		studio:          studioService,
		contentSvc:      contentService,
		aiStore:         aiStore,
		personaStore:    personasStore,
		dispatcher:      aiDispatcher,
		intelStore:      intelStores,
		composer:        studioGuideComposer,
		campaignSvc:     campaignService,
		arrivalSvc:      arrivalChecklistService,
		communityOrgSvc: communityLocatorService,
		attestationSvc:  attestationGuideService,
		languageTestSvc: languageTestHubService,
		taxSvc:          taxCalculatorService,
		credentialSvc:   credentialCheckerService,
		housingSvc:      housingGuideService,
		visaRouteSvc:    visaRoutesService,
		wikiSvc:         wikiService,
		calendarSvc:     calendarService,
		docsSvc:         docsService,
		storySvc:        storyService,
		perms:           rbacResolver,
		userBots:        gen.New(database.Reader),
	})

	// Wire the intelligence store into the Studio handlers so the
	// create-job endpoint can validate intel_record_id ownership (ADR-076
	// Amendment 1). Without this, the Promote-to-Studio flow accepts
	// intel_record_id values without verifying they belong to the platform.
	studioHandlers.SetIntelStore(intelStores)

	// Wire the Studio review hook into the admin moderation handler so
	// PATCH /admin/moderation-queue/:id transitions studio_jobs status
	// (published/rejected) and the linked intel_records status when a
	// source='studio' HITL review is approved/rejected (§75, ADR-076 §3).
	// Without this, studio jobs stay 'in_review' forever after admin review.
	contentPub := &studioContentPublisherAdapter{svc: contentService}
	toolTablePub := &toolTablePublisher{
		db:              database,
		arrivalSvc:      arrivalChecklistService,
		communityOrgSvc: communityLocatorService,
		attestationSvc:  attestationGuideService,
		languageTestSvc: languageTestHubService,
		taxSvc:          taxCalculatorService,
		credentialSvc:   credentialCheckerService,
		housingSvc:      housingGuideService,
		visaRouteSvc:    visaRoutesService,
		wikiSvc:         wikiService,
		calendarSvc:     calendarService,
		docsSvc:         docsService,
	}

	studioService.SetIntelRecordUpdater(&studioIntelStatusAdapter{store: intelStores})
	studioService.SetContentPublisher(contentPub)
	studioService.SetHITLReviewReader(&hitlReviewReaderAdapter{store: aiStore})
	studioService.SetToolTablePublisher(toolTablePub)
	studioService.SetRegenDraftMerger(&regenDraftMergerAdapter{contentSvc: contentService})

	studioReviewHook := &multiStudioReviewHook{hooks: []studioReviewHookLike{studioService, campaignService}}
	adminHandlers.SetStudioReviewHook(studioReviewHook)
	adminHandlers.SetCampaignReviewHook(campaignService)
	// §103 "Approve → publish": non-studio ai_hitl_reviews rows moderated via
	// PATCH /admin/moderation-queue publish their content_id target on
	// approve (agent_draft_request drafts enter the queue unpublished).
	draftPub := &hitlDraftPublisher{contentPub: contentPub, toolTablePub: toolTablePub}
	adminHandlers.SetDraftPublishHook(draftPub)

	// §97: wire the AI Gateway dispatcher into the attestation guide so
	// GenerateDraft can populate pathway_steps via the content_generation
	// category (ADR-088). The dispatcher is optional; GenerateDraft falls
	// back to empty steps if it is nil or the call fails.
	attestationGuideService.SetDispatcher(aiDispatcher)
	arrivalChecklistService.SetDispatcher(aiDispatcher)
	languageTestHubService.SetDispatcher(aiDispatcher)
	// ADR-088: wire the AI Gateway dispatcher into the remaining content
	// services so their GenerateDraft methods can call the content_generation
	// category. The dispatcher is optional; each GenerateDraft falls back to
	// placeholder content when nil or when the call fails.
	housingGuideService.SetDispatcher(aiDispatcher)
	visaRoutesService.SetDispatcher(aiDispatcher)
	wikiService.SetDispatcher(aiDispatcher)
	calendarService.SetDispatcher(aiDispatcher)
	docsService.SetDispatcher(aiDispatcher)
	storyService.SetDispatcher(aiDispatcher)
	// DOC-002: register the docs service as the real docs:generate_page worker.
	worker.RegisterDocsPageGenerator(docsService)
	// §101: wire the AI Gateway dispatcher into the community locator so
	// its Generate method can call the content_generation category
	// (ADR-088). The dispatcher is optional; Generate falls back to the
	// admin-supplied structured input when nil.
	communityLocatorService.SetDispatcher(aiDispatcher)
	// §99: wire the Asynq client so the approve handler can enqueue
	// Meilisearch index sync for JapaBot RAG retrieval (ADR-088).
	languageTestHubHandlers.SetAsynqClient(asynqClient)

	aiHandlers := ai.NewHandlers(aiDispatcher, aiStore)
	// Honcho is optional infrastructure — §11 documents the sweep skipping
	// entirely when JC_HONCHO_URL is unset, and the chat memory integration
	// follows the same posture: without an explicit deployment the client
	// would point at a dead localhost default and WARN-spam every turn.
	if os.Getenv("JC_HONCHO_URL") != "" {
		aiHandlers.SetHonchoClient(honchoClient)
	}
	aiHandlers.SetSettings(settingsService)
	aiHandlers.SetFeatureChecker(featureChecker) // feature.japabot reads feature_flags (same key as the route gate)
	aiHandlers.SetRBAC(rbacResolver)             // ADR-025: ai.context.* category node checks
	aiHandlers.SetStudioReviewHook(studioReviewHook)
	aiHandlers.SetCampaignReviewHook(campaignService)
	// §103 "Approve → publish": non-studio HITL reviews carrying a content_id
	// (agent_draft_request drafts, manual submissions) publish their target
	// on approve; without this the review is approved but the draft stays
	// unpublished forever.
	aiHandlers.SetDraftPublishHook(draftPub)
	aiHandlers.SetPersonaVoiceResolver(personasService)
	aiHandlers.AsynqClient = asynqClient

	// ADR-130 unified Japa AI transcript store + preferences. Always wired —
	// the unified surface is gated by feature.japabot at the route.
	convoService := ai.NewConversationService(gen.New(database.Writer), database.Writer)
	aiHandlers.SetConversationService(convoService)
	aiHandlers.SetAgentSessionQueries(gen.New(database.Reader))

	// §103 AI Projects — conversation/session grouping, instructions
	// injection, pinned defaults. Same always-wired/unified-gated pattern.
	projectService := ai.NewProjectService(gen.New(database.Writer), database.Writer)
	aiHandlers.SetProjectService(projectService)

	// Wire the AI dispatcher into the i18n handlers + processor adapter so
	// POST /admin/i18n/strings/{id}/translate and the
	// i18n:translate_language_pack Asynq task actually translate via the AI
	// gateway instead of copying source values verbatim (BE-i18n-001/002/003).
	i18nHandlers.AIDispatcher = aiDispatcher
	i18nTranslateAdapter.SetAIDispatcher(aiDispatcher)

	aiToolRegistry := ai.NewToolRegistry(database)

	aiToolHandlers := ai.NewToolHandlers(aiToolRegistry)

	// Content Embedder — generates vector embeddings via the AI dispatcher
	// and stores them in content_scores.relevance_embedding. Registered with
	// the worker so the ai:generate_content_embedding handler can invoke it.
	contentEmbedder := ai.NewContentEmbedder(aiDispatcher, database.Writer)
	worker.RegisterContentEmbedder(contentEmbedder)

	// RAG Knowledge Layer (Section 69, ADR-069) — chunked embedding storage
	// in content_embeddings (pgvector HNSW) + cosine retrieval at chat time.
	participationService.SetContextRetriever(&personaRAGRetriever{svc: ragService})
	ragHandlers := rag.NewHandlers(ragService, settingsService)
	ragHandlers.SetFeatureChecker(featureChecker) // rag.enabled read/write-through to feature_flags
	// §19/ADR-014: wire the GDPR consent checker so the AI admission gates
	// verify ai_processing consent before sending user prompts to external
	// providers.
	aiHandlers.SetConsentChecker(gdprService)

	// B6/B8: wire Valkey (edit lock) and RAG indexer (embedding on approval)
	// into the wiki service/handlers. These are wired here because ragService
	// is created above; the wiki handlers were created earlier at line ~1028.
	wikiService.SetValkey(vkClient.Redis())
	// Service-level RAG injection registers the store's page lifecycle
	// hook — the agent tool registry calls wikiStore.UpdatePage /
	// DeleteWikiPage directly, so embedding sync must live below the
	// handler layer to cover that path too (§69/ADR-069).
	wikiService.SetRAGIndexer(ragService)
	// BUG-001 fix: wire RAG indexer into the spaces and academy handlers so
	// spaces and learning tracks are embedded into content_embeddings
	// (§69/ADR-069). These handlers were created earlier; ragService is
	// created above.
	spaceHandlers.SetRAGIndexer(ragService)
	// Service-level injection covers the creation embedding for every write
	// path — the REST route delegates to it and the governed agent
	// spaces.create lane calls it through the shared service (the handler
	// injection above remains for purge/reconcile operations).
	spaceService.SetRAGIndexer(ragService)
	academyHandlers.SetRAGIndexer(ragService)
	creatorHandlers.SetRAGIndexer(ragService)
	// BUG-002 (rag-audit): inject the settings reader so the spaces and
	// academy handlers can resolve i18n.default_language for RAG indexing
	// instead of hardcoding "en".
	spaceHandlers.SetSettings(settingsService)
	academyHandlers.SetSettings(settingsService)
	// §14: wire the template-literal catalog into the wiki and academy
	// handlers so {{...}} placeholders in page titles, revision content,
	// track/lesson text resolve at render time.
	wikiHandlers.SetLiteralResolver(literalsCatalog)
	academyHandlers.SetLiteralResolver(literalsCatalog)

	// AI Agent Executor (Section 103, ADR-111) — Phase 6 wiring.
	// The agent handler ties together the gateway function-calling extension
	// (Phase 1), the tool executor (Phase 3), the core tool catalog
	// (Phase 4), and the pre-search + agent loop (Phase 5). The HTTP
	// handlers (Phase 6) expose it via SSE streaming + REST routes.
	agentRAG := &agentRAGAdapter{svc: ragService}
	agentCache := &agentCacheAdapter{rdb: vkClient.Redis()}
	agentRateLimiter := &agentRateLimiterAdapter{rdb: vkClient.Redis()}

	// Wire the shared Valkey cache into the AI core handlers so
	// jc:ai:response:* semantic caching can short-circuit repeated prompts.
	aiHandlers.SetCacheClient(agentCache)

	// Shared §20 AI preflight — feature gate → ai_processing consent →
	// unified daily budget (jc:ai:queries + jc:ai:cost) for every
	// user-facing AI surface (chat, assist, agent). Per-surface limits
	// (agent.rate_limit_per_day et al.) still apply on top for the agent.
	aiPreflight := ai.NewPreflight(featureChecker, settingsService, gdprService, agentRateLimiter, tierService)
	aiHandlers.SetPreflight(aiPreflight)

	contentCreatorBridge := &agentContentCreatorBridge{svc: contentService}
	contentUpdaterBridge := &agentContentUpdaterBridge{svc: contentService, perms: rbacResolver}

	// Phase 9: the users service is needed for the user.* AI tools. It is
	// constructed here (before the agent deps wiring) because the agent
	// deps block runs before the User Profile & Preferences subsystem
	// section below. The full usersService wiring (MediaResolver, wallet
	// points provider, etc.) happens later — only the base service is
	// needed for the AI agent's GetProfile/UpdateProfile calls.
	agentUsersSvc := users.NewService(database)
	agentUsersSvc.SetOwnerEmail(cfg.OwnerEmail)

	agentDeps := ai.NewToolDeps().
		WithContent(contentService).
		WithCustomFields(cfService).
		WithRAG(agentRAG).
		WithComparison(&agentComparisonAdapter{svc: comparisonService}).
		WithJCE(jce.NewToolAdapter(jceService)).
		WithCOL(costOfLivingStore).
		WithPrivacy(ai.NewPrivacyChecker(gen.New(database.Reader))).
		WithPermission(rbacResolver).
		WithSettings(settingsService).
		WithCache(agentCache).
		WithTaskEnqueuer(taskEnqueuer).
		WithIntelQuerier(gen.New(database.Reader)).
		WithIntelExtractionWriter(intelStores).
		WithScholarshipSearcher(newAgentScholarshipAdapter(scholarshipsService))
	agentDeps.ContentCreator = contentCreatorBridge.create
	agentDeps.ContentUpdater = contentUpdaterBridge.update
	agentDeps.IsBotUser = contentService.IsBotUser
	// Phase 8: persona resolver + HITL store for content.create_draft.
	agentDeps.Persona = &agentPersonaAdapter{store: personasStore}
	agentDeps.HITL = aiStore
	// Section 104 — AI Content Campaigns agent tool adapters.
	agentDeps.PersonaProvisioner = &agentPersonaProvisionerAdapter{svc: personasService}
	agentDeps.Campaign = &agentCampaignAdapter{svc: campaignService}
	agentDeps.StudioCompose = &agentStudioComposeAdapter{svc: studioService}
	// Persona voice + catalog read tools (§68, ADR-114): surfaced to the
	// agent catalog and the MCP bridge (§119) so callers can discover
	// voices and personas before drafting content.
	agentDeps.PersonaVoices = &agentPersonaVoicesAdapter{svc: personasService}
	agentDeps.PersonaCatalog = &agentPersonaCatalogAdapter{svc: personasService}
	// Phase 9: extended tool catalog (Section 103). Spaces, custom field
	// definitions, and content lifecycle services match the ai package
	// interfaces 1:1 and are wired directly. Academy, docs, menus, and
	// users use mirror types in the ai package to avoid import cycles, so
	// adapters are wired here.
	agentDeps.Spaces = spaceService
	agentDeps.Academy = &agentAcademyAdapter{store: academyStore}
	agentDeps.Docs = &agentDocsAdapter{svc: docsService}
	// §44 amendment 2: PATCH now carries parent_id/position with hierarchy
	// validation, so the docs.organize bridge resolves through the service.
	agentDeps.DocsOrganize = func(ctx context.Context, entries []ai.DocsOrganizeEntry) error {
		svcEntries := make([]docs.OrganizeEntry, 0, len(entries))
		for _, e := range entries {
			svcEntries = append(svcEntries, docs.OrganizeEntry{
				ID:       e.ID,
				ParentID: e.ParentID,
				Position: e.Position,
			})
		}

		// One writer transaction for the whole reorganization — a mid-batch
		// failure rolls back rather than stranding a partial nav tree behind
		// an error result the caller would retry.
		return docsService.OrganizeDocPages(ctx, svcEntries)
	}
	// settings.get / settings.set — raw store + catalog metadata bridge.
	agentDeps.SettingsStore = settingsService
	agentDeps.SettingsCatalog = agentSettingsCatalog{}
	agentDeps.Menus = &agentMenusAdapter{svc: menusService}
	agentDeps.Users = &agentUsersAdapter{svc: agentUsersSvc}
	agentDeps.CustomFieldDefs = cfService
	agentDeps.GuideCategories = &agentGuideCategoriesAdapter{svc: cfService}
	agentDeps.ContentTypes = &agentContentTypesAdapter{cf: cfService}
	agentDeps.ContentLifecycle = contentService
	// §103 Media Library + Content Tagging Agent Tools (2026-12-10): the
	// media service needs the mirror-type adapter (attribution conversion,
	// zero-option GetMediaURL); the tags service matches the ai package
	// interface 1:1 and wires directly.
	agentDeps.Media = &agentMediaAdapter{svc: mediaService}
	// Content imagery tools (spec 2026-12-31 §10): generation assembles
	// the live collaborators — dispatch/flag/cost/usage/budget — each
	// resolved per call so hot-reload applies without a restart.
	agentDeps.ImageGeneration = &agentImageGenerationAdapter{
		dispatcher: aiDispatcher,
		flags:      featureChecker,
		costs:      ai.NewCostEstimator(settingsService),
		usage:      aiStore,
		preflight:  aiPreflight,
	}
	agentDeps.Tags = tagsService
	// Phase 9: tools registry for tools.list / tools.read handlers. The
	// adapter queries per-tool tables directly via the reader pool so the
	// ai package does not import each tool package.
	// Wire the per-tool services for dedicated create/update/delete/assign_geo.
	agentDeps.ToolsRegistry = newAgentToolsRegistry(database.Reader, buildToolWriters(toolServiceSet{
		scholarship:          scholarshipsStore,
		visaRoute:            visaRoutesService,
		housingGuide:         housingGuideService,
		attestationGuide:     attestationGuideService,
		arrivalChecklist:     arrivalChecklistService,
		credentialPathway:    credentialCheckerService,
		languageTestReq:      languageTestHubService,
		taxObligation:        taxCalculatorService,
		communityOrg:         communityLocatorStore,
		wikiPage:             wikiStore,
		calendarEntry:        calendarStore,
		scamReport:           scamAlertAgentWriter,
		planningGroup:        planningGroupService,
		visaTimeline:         visaTimelineService,
		digestEdition:        digestStore,
		mutualAid:            mutualAidService,
		embassy:              appointmentAlertService,
		appointmentAlert:     appointmentAlertService,
		cvFormatter:          cvFormatterStore,
		credentialProfession: credentialCheckerService,
		languageTest:         languageTestHubService,
		mentorship:           mentorshipService,
		processingStat:       visaTimelineService,
		remittanceRate:       remittanceService,
		remittanceProvider:   remittanceService,
		readinessAssessment:  assessmentService,
		taxTreatyPair:        taxCalculatorStore,
		travelProvider:       travelService,
		// Merge-getter stores for read-modify-write updates on
		// provider tables (getters live on the stores).
		remittanceProviderStore: remittanceStore,
		travelProviderStore:     travelStore,
		// Calculator + reference-data tools (§107, §108, §109, §110).
		crsCalculator: crsCalculatorService,
		pofCalculator: pofCalculatorService,
		sopGenerator:  sopGeneratorService,
		ecaGuide:      ecaGuideService,
	}))

	// Community discussion tools (§08 forum, §49 comments). forumService is
	// created later inside the API route group; agentDeps.Forum is wired
	// there — handlers resolve deps lazily at call time.
	agentDeps.Comments = &agentCommentsAdapter{
		svc:      commentsService,
		spam:     spamPipeline,
		space:    spacePostChecker,
		notifier: commentNotificationAdapter{svc: notificationService},
		onCreate: commentsHandlers.EnqueueEngagementUpdate,
	}
	// Deterministic calculator tools (§107 CRS, §108 POF, §112 FX).
	agentDeps.FXConverter = &agentFXAdapter{svc: fxService}
	agentDeps.CRSCalculator = &agentCRSAdapter{svc: crsCalculatorService}
	agentDeps.POFCalculator = &agentPOFAdapter{svc: pofCalculatorService}
	// Destination wiki content tools (§80 revision queue). Points feeds
	// the wiki.min_reputation_to_edit community-submission gate.
	agentDeps.Wiki = &agentWikiAdapter{svc: wikiService, store: wikiStore}
	agentDeps.Points = walletService
	// §113 roadmap tools (migration 000928): the admin item/category
	// surface exposed to the agent catalog + §119 MCP bridge under the
	// same roadmap.* RBAC nodes as the REST routes.
	agentDeps.Roadmap = &agentRoadmapAdapter{svc: roadmapService, checker: featureChecker}
	// §113 releases (ADR-135): mirror-DTO adapter — the ai package
	// can't import internal/roadmap (import cycle).
	agentDeps.RoadmapReleases = &agentReleaseAdapter{svc: roadmapService}
	// §20 V1 assist tools (migration 000847): the agent executor shares
	// the same AssistRunner implementation as POST /ai/assist/*.
	agentDeps.Assist = aiHandlers

	agentRegistry := ai.NewToolHandlerRegistry()
	ai.RegisterPhase4Tools(agentRegistry, agentDeps)
	ai.RegisterPhase9Tools(agentRegistry, agentDeps)
	// Load tool configs from the ai_tools table (migration 000388 seed).
	// Errors are non-fatal — the agent degrades to no tools if the table
	// is empty or the configs are unparseable.
	if err := agentRegistry.LoadFromDB(context.Background(), aiToolRegistry); err != nil {
		slog.Warn("server: loading agent tool configs from DB", "error", err)
	}
	if toolsRegistry, ok := agentDeps.ToolsRegistry.(*agentToolsRegistry); ok {
		enrichGenericWriterSchemas(agentRegistry, toolsRegistry)
	}
	// §103 schema discoverability (2026-12-12): every write-classified tool
	// must advertise client_operation_id in its input schema. The ai_tools
	// seed migration declares it; this pass is the invariant backstop for
	// rows seeded before the amendment or by future migrations that forget.
	if patched := agentRegistry.EnrichIdempotencySchemas(); patched > 0 {
		slog.Info("server: injected client_operation_id into write-tool schemas missing it", "count", patched)
	}

	agentExecutor := ai.NewExecutor(
		agentRegistry,
		ai.WithPrivacyChecker(ai.NewPrivacyChecker(gen.New(database.Reader))),
		ai.WithPermissionChecker(rbacResolver),
		ai.WithStore(aiStore),
		ai.WithWriteQueries(gen.New(database.Writer)),
	)

	agentPreSearcher := ai.NewPreSearcher(agentDeps)

	// BYOK: admin-curated provider allowlist + encrypted per-user keys.
	// userAIKeyStore resolves byok_key_id on unified chat turns.
	byokProviderStore := ai.NewByokProviderStore(database.Reader, database.Writer)
	userAIKeyStore := ai.NewUserAIKeyStore(database.Reader, database.Writer)

	agentHandler := ai.NewAgentHandler(
		aiDispatcher, agentExecutor, agentRegistry, agentPreSearcher,
		ai.WithAgentPerms(rbacResolver),
		ai.WithAgentSettings(settingsService),
		ai.WithAgentFeatureChecker(featureChecker), // feature.ai_agent reads feature_flags
		ai.WithAgentSessions(gen.New(database.Writer)),
		ai.WithAgentGeoResolver(gen.New(database.Reader)),
		ai.WithAgentRateLimiter(agentRateLimiter),
		ai.WithAgentCache(agentCache),
		ai.WithAgentPersona(&agentPersonaAdapter{store: personasStore}),
		ai.WithAgentPreflight(aiPreflight), // §20 shared consent + unified daily budget
		// ADR-130 unified chat plumbing — transcript persistence, Honcho
		// memory/AI context injection, voice + model override validation.
		ai.WithAgentConversations(convoService),
		ai.WithAgentProjects(projectService),
		ai.WithAgentAIContext(aiHandlers.UserAIContextFunc()),
		ai.WithAgentChatPersist(aiHandlers.PersistChatTurnFunc()),
		ai.WithAgentVoiceResolver(personasService),
		ai.WithAgentModelValidator(aiHandlers.ChatModelValidator()),
		ai.WithAgentUserKeys(userAIKeyStore), // BYOK: resolves byok_key_id on unified chat turns
	)

	agentHTTPHandlers := ai.NewAgentHTTPHandlers(
		agentHandler, gen.New(database.Reader),
		ai.WithAgentSessionWrites(gen.New(database.Writer)),
		ai.WithAgentPrivacyReads(gen.New(database.Writer)),
		ai.WithAgentRegistry(agentRegistry),
		ai.WithAgentHTTPPerms(rbacResolver),
		ai.WithAgentContentStore(gen.New(database.Writer)),
		ai.WithAgentHTTPCache(agentCache),
		ai.WithAgentComparisonEngine(ai.NewComparisonEngine(agentDeps)),
		ai.WithAgentPreSearcher(agentPreSearcher),
	)

	// MCP server bridge (§119, ADR-116). Exposes the agent tool catalog over
	// Model Context Protocol on a single JSON-RPC HTTP endpoint.
	mcpServer := mcp.NewServer(agentExecutor, agentRegistry, gen.New(database.Writer), rbacResolver)
	mcpVersion := strings.TrimSpace(cfg.DeploymentVersion)
	if mcpVersion == "" {
		mcpVersion = strings.TrimSpace(control.BuildVersion)
	}
	mcpServer.SetVersion(mcpVersion)
	// ADR-130 Phase 3: the JWT-only japa.chat synthetic tool needs the
	// unified engine, not the tool executor.
	mcpServer.SetAgentHandler(agentHandler)
	// BUG-MCP-002: advertise/dispatch japa.chat only while the unified chat
	// surface (feature.japabot) is enabled — catalog must mirror reachability.
	mcpServer.SetJapaChatGate(func(ctx context.Context) bool {
		return featureChecker.IsEnabled(ctx, "feature.japabot")
	})

	// Inject the AI dispatcher + RAG retriever into the assessment service
	// for AI-assisted roadmap generation (ADR-071 §3). Gated by
	// assessment.ai_roadmap_enabled at runtime; falls back to curated-only.
	assessmentService.SetAIDispatcher(&assessmentAIDispatcher{dispatcher: aiDispatcher})
	assessmentService.SetRAGRetriever(&assessmentRAGRetriever{svc: ragService})
	// Register the RAG indexer with the worker so content:generate_embedding
	// also chunks and upserts into content_embeddings (Section 69, ADR-069).
	worker.RegisterRAGIndexer(ragService)

	// §121 (ADR-131): register the spec corpus indexer for the
	// rag:reindex_specs task. Flag-off is a stable state — wrap it in
	// asynq.SkipRetry so the task doesn't burn retries.
	worker.RegisterSpecCorpusIndexer(func(ctx context.Context, dir string) error {
		// An explicit dir payload is a deliberate single-root re-scoping;
		// empty resolves the full configured root list so the shared sweep
		// never treats a subset run as mass deletion (spec 2026-12-22).
		roots := cfg.SpecCorpusRootList()
		if dir != "" {
			roots = []string{dir}
		}

		if _, err := ragService.ReindexSpecCorpusRoots(ctx, roots); err != nil {
			if errors.Is(err, rag.ErrSpecCorpusDisabled) {
				return fmt.Errorf("%w: %w", asynq.SkipRetry, err)
			}

			return err
		}

		return nil
	})

	// Cache flusher for admin-only cache invalidation.
	cacheFlusher := analytics.NewCacheFlusher(vkClient)
	analyticsHandlers.SetCacheFlusher(cacheFlusher)
	analyticsHandlers.SetRBAC(rbacResolver)      // BUG-ANALYTICS-03: inline owner-or-admin check for /content/{id}/analytics
	analyticsHandlers.SetCache(vkClient.Redis()) // BUG-010: jc:cache:analytics:* read-through cache

	// Register AI and moderation processor adapters so the ai:process_task
	// and content:scan_moderation background handlers use real implementations
	// instead of noops. Must come before RegisterNoopProcessors() so the noop
	// guard (if nil → register noop) sees the real adapters.
	aiProcessorAdapter := ai.NewWorkerAdapter(aiDispatcher)
	aiProcessorAdapter.SetSettings(settingsService) // honor ai.humanize.* for background generation
	worker.RegisterAIProcessor(aiProcessorAdapter)

	// Phase 8: register the agent draft processor so the
	// agent:create_draft_request Asynq task creates draft content + a HITL
	// review with source='agent_draft_request'. The adapter closes over the
	// content service + AI store + persona store + AI dispatcher so the
	// worker package does not import internal/ai or internal/content.
	worker.RegisterAgentDraftProcessor(&agentDraftProcessorAdapter{
		contentSvc:   contentService,
		aiStore:      aiStore,
		personaStore: personasStore,
		dispatcher:   &agentDraftDispatcherAdapter{dispatcher: aiDispatcher},
		perms:        rbacResolver,
	})

	// §95 CV Formatter — wire the AI dispatcher into the service and
	// register the service as the cv_format:process / cv_format_sessions:purge
	// Asynq task processor (ADR-103).
	cvFormatterService.SetAIDispatcher(&cvFormatterAIDispatcher{dispatcher: aiDispatcher})
	worker.RegisterCvFormatterProcessor(cvFormatterService)

	// §110 AI SOP Generator — wire the AI Gateway dispatcher and register
	// the service as the sop:generate Asynq task processor (ADR-121).
	sopGeneratorService.SetAIDispatcher(&sopAIDispatcher{dispatcher: aiDispatcher})
	worker.RegisterSopProcessor(sopGeneratorService)

	// §§107–110 — wire the AI Gateway dispatcher into all four tool
	// services and register the tool:generate_draft task processor
	// (Content Agent drafts, ADR-088 HITL).
	crsCalculatorService.SetAIDispatcher(&crsAIDispatcher{dispatcher: aiDispatcher})
	pofCalculatorService.SetAIDispatcher(&pofAIDispatcher{dispatcher: aiDispatcher})
	ecaGuideService.SetAIDispatcher(&ecaAIDispatcher{dispatcher: aiDispatcher})
	worker.RegisterToolDraftProcessor(&toolDraftAdapter{
		crs:  crsCalculatorService,
		pof:  pofCalculatorService,
		eca:  ecaGuideService,
		sop:  sopGeneratorService,
		cred: credentialCheckerService,
	})

	// §§107–110 — plug the tool entities into the unified moderation
	// queue (Phase 49.22): queue_source='tool' rows dispatch through the
	// adapter so approve/reject applies entity-level transitions.
	adminHandlers.SetToolReviewHook(&toolReviewAdapter{
		crs: crsCalculatorService,
		pof: pofCalculatorService,
		eca: ecaGuideService,
		sop: sopGeneratorService,
	})

	// Wire the AI Gateway dispatcher into the credential checker service
	// so GeneratePathwayDraft can call the Content Agent (§20, ADR-088).
	credentialCheckerService.SetAIDispatcher(&credentialCheckerAIDispatcher{dispatcher: aiDispatcher})

	moderationProcessorAdapter := spam.NewWorkerAdapter(spamPipeline)
	moderationProcessorAdapter.SetActivityEmitter(&spamActivityEmitter{svc: walletService}) // ADR-136: spam.detected
	moderationProcessorAdapter.SetNotifier(&spamNotifierAdapter{svc: notificationService})  // author warning with reason
	worker.RegisterModerationProcessor(moderationProcessorAdapter)

	// Register no-op implementations for any remaining processor interface
	// that hasn't been wired to a real service yet. This ensures all Asynq
	// task handlers degrade gracefully instead of crashing on a nil interface.
	worker.RegisterNoopProcessors()

	// Intelligence System (Section INTEL) — construct the spine stores,
	// services, and HTTP handlers, then register the Asynq worker
	// dependencies (including the extractor + promoter port adapters that
	// break the import cycle documented in internal/worker/intelligence.go).
	intelSourcesStore := sources.NewStore(database)
	intelSourcesService := sources.NewService(intelSourcesStore)
	intelSourcesService.SetMetadataQueue(func(ctx context.Context, sourceID sources.SourceID) error {
		return taskEnqueuer.EnqueueSourceMetadata(sourceID.String())
	})
	// intel-channels §2: approving a proposed source enqueues the deep
	// verify probe (intel:probe_verify) which materializes its channels.
	intelSourcesService.SetProbeQueue(func(ctx context.Context, sourceID sources.SourceID) error {
		return taskEnqueuer.EnqueueIntelProbeVerify(sourceID.String())
	})

	agentDeps.IntelSourceManager = intelSourcesService
	jceService.SetSourceRegistry(intelSourcesService)
	orgService.SetSourceManager(intelSourcesService)
	spaceService.SetSourceManager(intelSourcesService)
	spaceService.SetSiteURL(cfg.SiteURL)
	spaceService.SetSettings(settingsService)
	authHandlers.SetSourceManager(intelSourcesService)
	oauthHandlers.SetSourceManager(intelSourcesService)

	intelSchedulerSourceLister := &intelSchedulerSourceAdapter{store: intelSourcesStore}
	intelScheduler := scheduler.NewScheduler(intelSchedulerSourceLister, intelSchedulerSourceLister, vkClient.Redis())
	intelDedupService := dedup.NewService(intelStores)
	intelEventPublisher := events.NewAsynqEventPublisher(asynqClient)

	// Extractor port adapter: wraps *extractor.Extractor so the worker
	// package can call Extract without importing internal/ai (which would
	// close the extractor → ai → auth → worker cycle). The adapter looks
	// up the entity schema by entityType from the schemas registry; the
	// worker derives entityType from the source's category.
	// Read max retries from system_settings (Rule 3, INTEL-012 fix).
	intelExtractionMaxRetries := settingsService.GetIntOr(context.Background(), "intel.extraction_max_retries", 3)

	intelExtractionTimeout := time.Duration(settingsService.GetIntOr(context.Background(), "intel.extraction_timeout_seconds", 60)) * time.Second

	intelExtractor := extractor.NewExtractor(
		&intelMeteredAIGateway{inner: aiDispatcher, usage: intelAIUsage},
		extractor.WithModel(intelExtractionModel),
		extractor.WithMaxRetries(intelExtractionMaxRetries),
		// Per-call ceiling. Metered extraction fails fast inside 60s; a
		// cli-agent provider pinned via intel.extraction_model needs
		// minutes — raise intel.extraction_timeout_seconds (spec
		// 2026-12-21-multi) or every turn dies at the deadline mid-flight.
		extractor.WithTimeout(intelExtractionTimeout),
		// BUG-18/audit BUG-003: wire the Valkey extraction cache — identical
		// source content skips the LLM call (24hr TTL, cataloged key).
		extractor.WithCache(vkClient.Redis()),
	)
	intelExtractionAssessor := extractassist.NewAssessor(aiDispatcher, settingsService, vkClient.Redis())
	intelExtractorAdapter := &intelExtractorPortAdapter{ext: intelExtractor, assist: intelExtractionAssessor, usage: intelAIUsage}
	// External-extraction assist (specs/2026-12-16-intel-systemone-extraction-assist.md
	// — "External extraction lane"): agent-submitted extractions receive the
	// same System One verification as worker-lane extraction. agentDeps is a
	// shared pointer consumed at request time, so late field assignment is
	// safe even though the deps block wires earlier in this function.
	agentDeps.IntelExtractionAssessor = &intelExternalExtractionAssessor{assist: intelExtractionAssessor, usage: intelAIUsage}
	// Content-grounding verification (specs/2026-12-18-content-grounding-verification.md):
	// intel-grounded prose writes through the agent lane receive System One
	// fidelity verification before the write commits. Same late-assignment
	// safety as the extraction-assessor wiring above.
	groundingVerifier := grounding.NewVerifier(aiDispatcher, settingsService, vkClient.Redis())
	agentDeps.ContentGroundingVerifier = &contentGroundingVerifier{verifier: groundingVerifier, records: gen.New(database.Reader), usage: intelAIUsage}

	// Promoter registry: one adapter per domain, keyed by entity_type.
	// The worker's HandleIntelPromote dispatches to the correct promoter
	// by the record's entity_type. Each domain has its own store adapter
	// because the WithTx callback type differs per domain (the TxStore
	// interface is domain-specific). The underlying *stores.Store is
	// shared; only the WithTx bridge differs.
	// §43 substance gates for machine-promoted rows — one option instance
	// shared across every GuideContentPromoter construction below.
	guideSeoMinWordsOpt := promoter.WithGuideContentSeoMinWords(
		settingsService.GetIntOr(context.Background(), "seo.sitemap.guide_min_words", content.DefaultGuideMinWords()),
		settingsService.GetIntOr(context.Background(), "seo.sitemap.content_min_words", content.DefaultContentMinWords()),
	)

	intelPromoters := map[string]worker.IntelPromoterPort{
		schemas.EntityTypeScholarship: &intelPromoterPortAdapter{
			prom: promoter.NewScholarshipPromoter(
				&intelPromoterStoreAdapter{Store: intelStores},
				intelDefaultAuthorID,
				promoter.WithAIModel(intelExtractionModel),
				promoter.WithConfidenceThresholds(
					settingsService.GetFloatOr(context.Background(), "intel.extraction_confidence_auto", 0.85),
					settingsService.GetFloatOr(context.Background(), "intel.extraction_confidence_review", 0.50),
				),
				// §43: machine-promoted guides derive seo_indexable from the
				// same substance gate as editorial content.
				promoter.WithGuideMinWords(
					settingsService.GetIntOr(context.Background(), "seo.sitemap.guide_min_words", content.DefaultGuideMinWords()),
				),
				promoter.WithComposer(intelGuideComposer),
			),
		},
		schemas.EntityTypeJob: &intelPromoterPortAdapter{
			prom: promoter.NewJobPromoter(&intelJobPromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, promoter.WithJobAIModel(intelExtractionModel), promoter.WithJobComposer(intelGuideComposer)),
		},
		schemas.EntityTypeVisa: &intelPromoterPortAdapter{
			prom: promoter.NewVisaPromoter(&intelVisaPromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, promoter.WithVisaAIModel(intelExtractionModel), promoter.WithVisaComposer(intelGuideComposer)),
		},
		schemas.EntityTypeHousing: &intelPromoterPortAdapter{
			prom: promoter.NewHousingPromoter(&intelHousingPromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, promoter.WithHousingAIModel(intelExtractionModel), promoter.WithHousingComposer(intelGuideComposer)),
		},
		schemas.EntityTypeRemittance: &intelPromoterPortAdapter{
			prom: promoter.NewRemittancePromoter(&intelRemittancePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, promoter.WithRemittanceComposer(intelGuideComposer)),
		},
		schemas.EntityTypeCostOfLiving: &intelPromoterPortAdapter{
			prom: promoter.NewCostOfLivingPromoter(&intelCostOfLivingPromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, promoter.WithCostOfLivingComposer(intelGuideComposer)),
		},
		// 7 pure guide content type domains — each creates a contents
		// guide row with the appropriate guide_category. They share the
		// GuideContentPromoter implementation with different entityType
		// + guideCategory parameters.
		schemas.EntityTypeTravelRoutes: &intelPromoterPortAdapter{
			prom: promoter.NewGuideContentPromoter(&intelGuidePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, "travel_routes", "travel_routes", promoter.WithGuideContentComposer(intelGuideComposer), promoter.WithGuideContentAIModel(intelExtractionModel), guideSeoMinWordsOpt),
		},
		schemas.EntityTypeGrants: &intelPromoterPortAdapter{
			prom: promoter.NewGuideContentPromoter(&intelGuidePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, "grants", "grants", promoter.WithGuideContentComposer(intelGuideComposer), promoter.WithGuideContentAIModel(intelExtractionModel), guideSeoMinWordsOpt),
		},
		schemas.EntityTypeAdmission: &intelPromoterPortAdapter{
			prom: promoter.NewGuideContentPromoter(&intelGuidePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, "admission", "admission", promoter.WithGuideContentComposer(intelGuideComposer), promoter.WithGuideContentAIModel(intelExtractionModel), guideSeoMinWordsOpt),
		},
		schemas.EntityTypeBanking: &intelPromoterPortAdapter{
			prom: promoter.NewGuideContentPromoter(&intelGuidePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, "banking", "banking", promoter.WithGuideContentComposer(intelGuideComposer), promoter.WithGuideContentAIModel(intelExtractionModel), guideSeoMinWordsOpt),
		},
		schemas.EntityTypeWorkCareer: &intelPromoterPortAdapter{
			prom: promoter.NewGuideContentPromoter(&intelGuidePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, "work_career", "work_career", promoter.WithGuideContentComposer(intelGuideComposer), promoter.WithGuideContentAIModel(intelExtractionModel), guideSeoMinWordsOpt),
		},
		schemas.EntityTypeHealthInsurance: &intelPromoterPortAdapter{
			prom: promoter.NewGuideContentPromoter(&intelGuidePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, "health_insurance", "health_insurance", promoter.WithGuideContentComposer(intelGuideComposer), promoter.WithGuideContentAIModel(intelExtractionModel), guideSeoMinWordsOpt),
		},
		schemas.EntityTypeCultureLifestyle: &intelPromoterPortAdapter{
			prom: promoter.NewGuideContentPromoter(&intelGuidePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, "culture_lifestyle", "culture_lifestyle", promoter.WithGuideContentComposer(intelGuideComposer), promoter.WithGuideContentAIModel(intelExtractionModel), guideSeoMinWordsOpt),
		},
		schemas.EntityTypeInternship: &intelPromoterPortAdapter{
			prom: promoter.NewGuideContentPromoter(&intelGuidePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, "internship", "internship", promoter.WithGuideContentComposer(intelGuideComposer), promoter.WithGuideContentAIModel(intelExtractionModel), guideSeoMinWordsOpt),
		},
		schemas.EntityTypeImportExport: &intelPromoterPortAdapter{
			prom: promoter.NewGuideContentPromoter(&intelGuidePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, "import_export", "import_export", promoter.WithGuideContentComposer(intelGuideComposer), promoter.WithGuideContentAIModel(intelExtractionModel), guideSeoMinWordsOpt),
		},
		schemas.EntityTypeWikiPage: &intelPromoterPortAdapter{
			prom: promoter.NewWikiPromoter(&intelWikiPromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, promoter.WithWikiAIModel(intelExtractionModel), promoter.WithWikiComposer(intelGuideComposer)),
		},
		schemas.EntityTypeLanguageTest: &intelPromoterPortAdapter{
			prom: promoter.NewLanguageTestPromoter(&intelLanguageTestPromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, promoter.WithLanguageTestAIModel(intelExtractionModel)),
		},
		schemas.EntityTypeTaxObligation: &intelPromoterPortAdapter{
			prom: promoter.NewTaxPromoter(&intelTaxPromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, promoter.WithTaxAIModel(intelExtractionModel), promoter.WithTaxComposer(intelGuideComposer)),
		},
		schemas.EntityTypeCommunityOrganisation: &intelPromoterPortAdapter{
			prom: promoter.NewCommunityOrgPromoter(&intelCommunityOrgPromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, promoter.WithCommunityOrgAIModel(intelExtractionModel), promoter.WithCommunityOrgComposer(intelGuideComposer)),
		},
		schemas.EntityTypeCredentialPathway: &intelPromoterPortAdapter{
			prom: promoter.NewCredentialPromoter(&intelCredentialPromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, promoter.WithCredentialAIModel(intelExtractionModel), promoter.WithCredentialComposer(intelGuideComposer)),
		},
		schemas.EntityTypeUniversity: &intelPromoterPortAdapter{
			prom: promoter.NewUniversityPromoter(&intelUniversityPromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, promoter.WithUniversityAIModel(intelExtractionModel), promoter.WithUniversityComposer(intelGuideComposer), promoter.WithUniversityEnqueuer(taskEnqueuer)),
		},
		schemas.EntityTypeUniversityCourse: &intelPromoterPortAdapter{
			prom: promoter.NewUniversityCoursePromoter(&intelUniversityCoursePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, promoter.WithUniversityCourseAIModel(intelExtractionModel), promoter.WithUniversityCourseComposer(intelGuideComposer)),
		},
		// News promotes into contents rows (content_type='news', no
		// guide_category) so extracted articles surface on the source feed
		// and the generic /content/{slug} detail page. Records still go
		// through the review queue before approval — the promoter only runs
		// once the publish gate or a moderator approves them.
		schemas.EntityTypeNews: &intelPromoterPortAdapter{
			prom: promoter.NewGuideContentPromoter(&intelGuidePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, "news", "", promoter.WithGuideContentType(content.TypeNews), promoter.WithGuideContentComposer(intelGuideComposer), promoter.WithGuideContentAIModel(intelExtractionModel), guideSeoMinWordsOpt),
		},
		// intel-channels Phase 1 curate-only types (spec §6): curator output
		// promotes to contents rows like every other content-projection
		// domain — article → content_type='article', event → 'event' (spec
		// §5's news|article|event set), dataset → 'guide' with
		// guide_category='dataset' (the no-projection-table pattern shared
		// with the guide domains). The composer rewrites the deterministic
		// extraction into reader-facing copy before publication. Without
		// these the
		// no-promoter branch would flip every curated record back to
		// review_required after the trust gate already approved it.
		schemas.EntityTypeArticle: &intelPromoterPortAdapter{
			prom: promoter.NewGuideContentPromoter(&intelGuidePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, "article", "", promoter.WithGuideContentType(content.TypeArticle), promoter.WithGuideContentComposer(intelGuideComposer), promoter.WithGuideContentAIModel(intelExtractionModel), guideSeoMinWordsOpt),
		},
		schemas.EntityTypeEvent: &intelPromoterPortAdapter{
			prom: promoter.NewGuideContentPromoter(&intelGuidePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, "event", "", promoter.WithGuideContentType(content.TypeEvent), promoter.WithGuideContentComposer(intelGuideComposer), promoter.WithGuideContentAIModel(intelExtractionModel), guideSeoMinWordsOpt),
		},
		schemas.EntityTypeDataset: &intelPromoterPortAdapter{
			prom: promoter.NewGuideContentPromoter(&intelGuidePromoterStoreAdapter{Store: intelStores}, intelDefaultAuthorID, "dataset", "dataset", promoter.WithGuideContentComposer(intelGuideComposer), promoter.WithGuideContentAIModel(intelExtractionModel), guideSeoMinWordsOpt),
		},
	}

	// Register the intelligence spine dependencies with the worker package
	// so the 11 Asynq task handlers (schedule_crawls → notify_discoveries)
	// can dispatch to the concrete services.
	// Egress-pool client for robots.txt — a mapped domain's policy fetch
	// must egress through the same proxy as its content, else the upstream
	// sees two origin IPs and can correlate them. NewEgressClient is a
	// no-op while intel.egress.proxy_domains is unconfigured.
	intelRobotsChecker := intel_fetcher.NewRobotsCheckerWithClient(
		vkClient.Redis(),
		intel_fetcher.NewEgressClient(10*time.Second, 1*1024*1024, settingsService, vkClient.Redis()),
	)
	intelPreflightChecker := intel_fetcher.NewPreflightChecker(vkClient.Redis(), intelRobotsChecker, settingsService)
	worker.RegisterIntelDependencies(
		intelSourcesStore,
		intelStores,
		intelScheduler,
		intelExtractorAdapter,
		intelDedupService,
		intelPromoters,
		intelEventPublisher,
		// composite fetcher: dispatches by crawl_method (BUG-008 fix);
		// settings + valkey feed the Phase-2 config-gated adapters
		// (render service URL, social allowlist, render circuit).
		intel_fetcher.NewComposite(settingsService, vkClient.Redis()),
		intelPreflightChecker, // pre-flight: crawl lock, rate limit, robots.txt (INTEL-001/006 fix)
		asynqClient,
		// intel-channels §2 verify prober for intel:probe_verify — same
		// egress-pool client as the fetchers (a mapped domain probed
		// direct would leak the host IP the pool exists to hide);
		// larger request budget (sitemap walk + category-path probes +
		// feed re-checks).
		intel_probe.NewProber(
			intel_fetcher.NewEgressClient(10*time.Second, 0, settingsService, vkClient.Redis()),
			settingsService.GetIntOr(context.Background(), "intel.probe.verify_max_requests", intel_probe.DefaultVerifyMaxRequests),
		),
	)

	// intel-channels Phase 1: wire the deterministic curator registry so
	// HandleIntelCurateChannel can normalize curate/hybrid-pipeline channel
	// bodies (rss/jsonld/ical/tabular) without an LLM call. The adapter
	// wraps curator.Default() and keeps the import cycle in the wiring
	// layer like the extractor/promoter adapters above.
	worker.RegisterIntelCurator(&intelCuratorPortAdapter{reg: curator.Default()})

	// intel-channels Phase 1 (Task 10): wire the borderline-band relevance
	// classifier port — the AI gateway's "classification" category decides
	// items the deterministic scorer can't resolve. RegisterIntelDependencies
	// already installed the production gate (deterministic scorer + URL
	// patterns); this adds the classifier leg. With no "classification"
	// provider the adapter errors per call and the gate fails open.
	worker.RegisterIntelRelevanceClassifier(&intelRelevanceClassifierAdapter{
		d:        aiDispatcher,
		settings: settingsService,
		usage:    intelAIUsage,
	})

	// ADR-076 Amendment 1: wire the Studio auto-promote port so
	// HandleIntelPromote can auto-create Studio jobs for high-confidence
	// extracted records when studio.auto_promote_intel_records is true.
	worker.RegisterIntelStudioAutoPromoter(&studioAutoPromoterAdapter{
		svc:      studioService,
		settings: settingsService,
		authorID: intelDefaultAuthorID,
	})

	// intel-channels Phase 3: the public base URL for WebSub hub.callback
	// — the hub must reach back into this deployment.
	worker.RegisterIntelSiteURL(cfg.SiteURL)

	// CAVEAT-016 fix: wire the .discovered consumer — intel:discovery_fanout
	// resolves space followers via the intel store and creates
	// intel.discovery notifications via the notifications service.
	worker.RegisterIntelDiscoveryFanout(intelStores, notificationService)

	// HTTP handlers for the /api/v1/intel/* routes. The radar reuses the
	// existing follows service (entity_type "space") and scholarships
	// service (saved-scholarship tracker) so no parallel tables are needed.
	intelHandlers := intel_handlers.NewHandlers(intelStores, intelSourcesService, followService, scholarshipsService, asynqClient, settingsService)
	intelHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in radar/source text

	// Admin Impersonation subsystem (Section 46).
	impersonationStore := impersonation.NewStore(vkClient.Redis())
	// Section 46 identity injection: route-level RequireAuth re-validates the
	// JWT on every protected endpoint and would overwrite the swap applied by
	// the impersonation middleware — the hook re-applies it at the point of
	// validation so the target identity survives the whole chain.
	auth.SetEffectiveUserHook(impersonation.EffectiveUserHook(impersonationStore))
	impersonationService := impersonation.NewService(impersonationStore, database.Writer)
	impersonationService.SetRBAC(rbacResolver) // SEC-009: no-admin-on-admin safety check (Section 46, ADR-047)
	impersonationHandlers := impersonation.NewHandlers(impersonationService)

	// Public API & Developer Portal subsystem (Section 47).
	publicapi.SetSiteURL(cfg.SiteURL)
	publicAPIStore := publicapi.NewStore(database.Writer)
	publicAPIService := publicapi.NewService(publicAPIStore)
	publicAPIService.SetKeyCountReader(settingsService) // api.keys.max_per_user (Rule 3)
	publicAPIService.SetTierResolver(tierService)       // cap rate limits by user tier
	publicAPIService.SetFeatureChecker(featureChecker)  // §42: prune flagged-off content types

	// §120 OAuth 2.1 authorization server (ADR-126): web agents (claude.ai,
	// ChatGPT connectors) obtain per-user bearer tokens for /api/v1/mcp via
	// DCR + PKCE auth-code flow. Consent-page CSRF token is HMAC-signed with
	// the at-rest encryption key (JWT secret as dev fallback).
	mcpOAuthSecret := cfg.EncryptionKey
	if mcpOAuthSecret == "" {
		mcpOAuthSecret = cfg.JWTSecret
	}

	mcpOAuthService := mcp.NewOAuthService(mcp.NewOAuthStore(database.Writer), settingsService, vkClient.Redis())
	mcpOAuthHandlers := mcp.NewOAuthHandlers(mcpOAuthService, cfg.MCPPublicURL, cfg.SiteURL, cfg.SiteName, kr, vkClient.Redis(), mcpOAuthSecret)
	mcpOAuthHandlers.SetCookiePrefix(cfg.CookiePrefix)
	mcpOAuthHandlers.SetPermissionResolver(rbacResolver) // §120 v1.4: agent.use grants require the user's RBAC node
	mcpOAuthService.SetTierResolver(publicAPIService)    // §120 v1.4: OAuth bearers get the owner's rate-tier cap
	// §127 A6-5: the atproto consent flow resolves the same jc_token
	// member session §120 uses — same KeyRotation + jti revocation check.
	atprotoHandlers.SetConsentAuth(kr, vkClient.Redis(), cfg.SiteURL, cfg.SiteName)
	mcpServer.SetSiteBaseURL(cfg.SiteURL)
	publicAPIService.SetAdminChecker(rbacResolver) // Phase 3: admin-only scope gating
	// Agent Data API: narrow readers over the moat domain services. The
	// domain services are injected here — publicapi never re-implements
	// domain queries (docs/superpowers/specs/2026-09-23-agent-data-api-design.md).
	publicAPIService.SetMoatReaders(&publicapi.MoatReaders{
		VisaRoutes:    visaRoutesService,
		VisaTimeline:  visaTimelineService,
		Credentials:   credentialCheckerService,
		LanguageTests: languageTestHubService,
		Scholarships:  scholarshipsService,
		Spaces:        spaceService,
		ScamAlerts:    scamAlertService,
	})
	publicAPIService.SetCache(vkClient.Redis())         // destination-brief response cache
	publicAPIService.SetSettingsReader(settingsService) // api.destination_brief.cache_ttl_seconds (Rule 3)
	// Agent Data API Phase 2: feeds, scam alerts, semantic search readers.
	publicAPIService.SetFeedReader(feedService)
	publicAPIService.SetSafetyReader(scamAlertService)
	publicAPIService.SetSemanticSearcher(ragService)
	// Extension digest (Section 47 v1.3): destination intel via the radar's
	// promoted-domain queries with null keyset cursors (latest-N merge),
	// honouring the viewer's blocked intel sources like the radar does.
	publicAPIService.SetIntelReader(&intelDigestReader{
		q:            gen.New(database.Reader),
		intelStores:  intelStores,
		intelSources: intelSourcesService,
	})
	publicAPIService.SetQueries(gen.New(database.Reader))
	mcpServer.SetTierResolver(publicAPIService) // premium MCP tool gates mirror RequireTier
	// Agent data tools: the moat facade reaches the ai executor's
	// AgentDataReader via a wiring-layer adapter — internal/ai cannot
	// import publicapi (import cycle through visaroutes). agentDeps is a
	// *ToolDeps read at tool-call time, so this late assignment is safe.
	agentDeps.AgentData = &agentDataAdapter{svc: publicAPIService}
	publicAPIHandlers := publicapi.NewHandlers(publicAPIService)
	publicAPIHandlers.SetQueries(gen.New(database.Reader))

	// Desktop studio auth handler (Section 105 — exchange API key for JWT).
	desktopAuthHandlers := &desktopauth.Handlers{
		KeyRotation: kr,
		Queries:     gen.New(database.Writer),
		APIKeys:     publicAPIService,
		Audit:       &desktopExchangeAuditor{db: database},
	}

	// User Profile & Preferences subsystem.
	usersService := users.NewService(database)
	usersService.SetOwnerEmail(cfg.OwnerEmail)
	usersService.SetTierService(tierService)
	// Public base URL for canonical profile URLs (Person JSON-LD `url`).
	usersService.SetSiteURL(cfg.SiteURL)
	// Wire the media resolver so PATCH /me/profile can accept
	// avatar_media_id/header_media_id and resolve them to URLs (BUG-004).
	usersService.MediaResolver = &mediaURLResolver{media: mediaService}
	// Wire the wallet service as the PointsProvider for the users service so
	// public profiles can conditionally display a user's Points balance when
	// they have opted in via show_points_publicly (Section 28). Credits are
	// never exposed publicly.
	usersService.PointsProvider = walletService
	// Wire the Asynq enqueuer so privacy settings changes (search_indexable
	// opt-out) trigger a search:index_entity task to sync the user's
	// document in the Meilisearch users index (§13/§19).
	usersService.SetEnqueuer(taskEnqueuer)
	adminHandlers.SetUserVerifier(usersService) // §07 profile badge grant
	usersService.SetFolderResolver(defaultFolderResolver)
	// Wire auth settings so UpdateAccount reads the username change cooldown
	// (users.username_cooldown_days) from system_settings instead of a
	// hardcoded constant (BUG-005, Rule 3).
	usersService.SetAuthSettings(settingsService)
	// Wire general settings so UpdateProfile enforces
	// users.allowed_avatar_types on avatar_media_id assignments (Rule 3).
	usersService.SetSettings(settingsService)
	// §126: drop jc:fed:webfinger|actor docs for both handles on rename.
	usersService.SetFederationCache(federationService)
	// §126 M4: push Update{Person} to remote followers on identity edits.
	usersService.SetFederationFanout(federationService)
	// Phase 3: API-key-scoped bookmark surface — the adapter composes the
	// users/content bookmark services and the shared engagement enqueuer.
	publicAPIHandlers.SetBookmarkService(&publicBookmarkAdapter{
		users:    usersService,
		content:  contentService,
		queries:  gen.New(database.Reader),
		onChange: contentHandlers.EnqueueEngagementUpdate,
	})
	// Phase 3: draft-only content creation for api.write.content keys.
	publicAPIHandlers.SetContentDraftService(&publicDraftAdapter{
		content: contentService,
		tags:    tagsService,
	})
	// Phase 3: personal webhook subscriptions (scope='user' endpoints).
	publicAPIHandlers.SetWebhookSubscriptions(&publicWebhookAdapter{svc: webhookService})
	// Phase 4: API-key comment writes — the adapter composes the session-side
	// abuse model (spam pipeline, space perms, notifications, engagement).
	publicAPIHandlers.SetCommentService(&publicCommentAdapter{
		comments: commentsService,
		spam:     spamPipeline,
		space:    spacePostChecker,
		notifier: commentNotificationAdapter{svc: notificationService},
		queries:  gen.New(database.Reader),
		onCreate: commentsHandlers.EnqueueEngagementUpdate,
	})
	// Reaction parity for key-scoped consumers — reuses the session-side
	// visibility/validation semantics through the adapter (§14).
	publicAPIHandlers.SetReactionService(&publicReactionAdapter{
		svc:      contentService,
		settings: settingsService,
		onChange: contentHandlers.EnqueueEngagementUpdate,
	})

	usersHandlers := users.NewHandlers(usersService, contentService)
	usersHandlers.SetCookiePrefix(cfg.CookiePrefix)
	// Relationship bundle on GET /users/{username} — folds follow-status,
	// block-status and mute-status into one sidecar so the SSR profile page
	// makes ~3 fewer API calls per navigation. Best-effort per flag: a
	// failed lookup degrades to false rather than failing the profile read.
	usersHandlers.SetProfileRelations(func(ctx context.Context, viewerID, targetID pgtype.UUID) users.ProfileRelations {
		var rel users.ProfileRelations
		if b, err := interactionsService.GetBlockStatus(ctx, viewerID, targetID); err == nil {
			rel.Blocked, rel.BlockedBy = b.Blocked, b.BlockedBy
		}
		if m, err := interactionsService.IsUserMuted(ctx, viewerID, targetID); err == nil {
			rel.Muted = m
		}
		if f, err := followService.IsFollowing(ctx, viewerID, follows.EntityTypeUser, targetID); err == nil {
			rel.Following = f
		}
		if fb, err := followService.IsFollowing(ctx, targetID, follows.EntityTypeUser, viewerID); err == nil {
			rel.FollowedBy = fb
		}
		return rel
	})
	// Wire the RBAC resolver so GetMyContent can fall back to a
	// platform-scoped (non-author-scoped) fetch for super-admins and users
	// with the `content.edit_any` permission node.
	usersHandlers.SetPermissionResolver(rbacResolver)
	// Wire the RBAC permission lister so GetMyProfile surfaces the caller's
	// effective permission nodes on /me (§26 RBAC wiring). Frontend pages
	// gate UI on the actual node (e.g. `forum.ama.create`) instead of
	// hardcoded role names (Rule 16).
	usersHandlers.SetPermissionLister(rbacResolver)
	// ADR-064a: wire settings for configurable Nominatim URL/timeout
	// (Rule 3: no hardcoded URLs or limits).
	usersHandlers.SetSettings(settingsService)
	// Wire auth settings so ChangePassword enforces the platform's password
	// policy (auth.password.* keys) from system_settings instead of
	// hardcoding validation rules (Rule 3).
	usersHandlers.SetAuthSettings(settingsService)

	// Wire the JWT key rotation so ChangePassword can revoke the caller's
	// current access token JTI after a successful password change.
	usersHandlers.SetKeyRotation(kr)
	// Wire Valkey so ChangePassword / UpdateMyAccount / DeactivateAccount
	// can revoke the caller's live access-token JTI (without this the
	// `h.Redis != nil` guard skips JTI revocation and the old access JWT
	// survives until TTL expiry).
	usersHandlers.Redis = vkClient.Redis()
	// §14: resolve {{...}} literals in /me content lists and bookmarks.
	usersHandlers.SetLiteralResolver(literalsCatalog)

	// Video subsystem (§106 — Video Content Import).
	// Placed after content handlers because it depends on the users and
	// media subsystems and registers its own routes.
	videoStore := video.NewStore(database.Writer, database.Reader)
	ytProvider := video.NewYouTubeProvider()
	vimeoProvider := video.NewVimeoProvider()
	tiktokProvider := video.NewTikTokProvider()
	instagramProvider := video.NewInstagramProvider()
	videoService := video.NewService(videoStore, usersService, mediaService, video.NewResolver(ytProvider, vimeoProvider, tiktokProvider, instagramProvider))
	videoService.SetFeatureChecker(featureChecker) // video.enabled reads feature_flags
	videoService.SetSourceRegistry(intelSourcesService)
	videoService.SetEnqueuer(taskEnqueuer)
	videoService.SetSettings(settingsService)
	videoService.SetTierResolver(tierService) // staff-tier quota overrides (001062)
	videoService.SetContentService(contentService)
	videoService.SetYouTubeProvider(ytProvider)
	videoService.SetDispatcher(aiDispatcher)
	// §106: enforce video.* permission nodes (import.single, create,
	// import.bulk, channel.claim) and restrict cross-user target_username.
	videoService.SetPermissionChecker(rbacResolver)
	intelHandlers.SetVideoStore(videoStore)

	// §22 Appeals — user-facing appeal flow backed by moderation_appeals +
	// a linked §38 'appeal' ticket per submission. Built-in subjects cover
	// moderation actions, content removals, and service claims; the
	// cross-service subjects wire their domain approve paths here.
	appealsService := appeals.NewService(database, ticketService)
	appealsService.SetEnqueuer(taskEnqueuer)
	appealsHandlers := appeals.NewHandlers(appealsService)
	appealsService.SetAccessCacheInvalidator(func(ctx context.Context, uid pgtype.UUID) {
		// InvalidateUserCache clears L1 + L2 — the package-level
		// InvalidatePermCache only clears L2, leaving this process's
		// in-memory entries stale for up to 60s.
		rbacResolver.InvalidateUserCache(ctx, uid)
		// Both enforcement caches — a stale jc:restrictions entry would keep
		// an overturned operation ban in effect until TTL expiry.
		_ = vkClient.Redis().Del(ctx,
			valkey.MustKey("ban:%s", uid.String()),
			valkey.MustKey("restrictions:%s", uid.String()),
		).Err()
	})
	// org_claim overturn → re-run the §07 approve path (ownership transfer,
	// owner membership, webhook) as the resolving admin.
	appealsService.RegisterOverturn(appeals.SubjectOrgClaim, func(ctx context.Context, a appeals.Appeal, reviewedBy pgtype.UUID) error {
		var claimID pgtype.UUID
		if err := claimID.Scan(a.EntityID); err != nil {
			return err
		}

		return orgService.ReviewOwnershipClaim(ctx, claimID, reviewedBy, organizations.ReviewClaimInput{
			Status:         organizations.ClaimStatusApproved,
			ResolutionNote: "Appeal overturned — claim approved",
		})
	})
	// verification_request overturn → §07 reopen: rejected goes back to pending
	// so the review queue picks it up again (badge grant stays separate).
	appealsService.RegisterOverturn(appeals.SubjectVerificationRequest, func(ctx context.Context, a appeals.Appeal, _ pgtype.UUID) error {
		var requestID pgtype.UUID
		if err := requestID.Scan(a.EntityID); err != nil {
			return err
		}

		return verificationService.ReopenRequest(ctx, requestID)
	})
	// video_channel_claim overturn → §106 approve path (rejected→approved is
	// a legal transition; side-effects run inside the same tx).
	appealsService.RegisterOverturn(appeals.SubjectVideoClaim, func(ctx context.Context, a appeals.Appeal, reviewedBy pgtype.UUID) error {
		var claimID pgtype.UUID
		if err := claimID.Scan(a.EntityID); err != nil {
			return err
		}

		_, err := videoService.ReviewClaim(ctx, reviewedBy, claimID, "approved", "Appeal overturned — claim approved")

		return err
	})
	// withdrawal overturn → wallet.ReopenWithdrawalOnAppeal re-reserves the
	// refunded credits inside the wallet advisory lock before flipping the
	// withdrawal back to pending_approval (prevents double-spend).
	appealsService.RegisterOverturn(appeals.SubjectWithdrawal, func(ctx context.Context, a appeals.Appeal, reviewedBy pgtype.UUID) error {
		var withdrawalID pgtype.UUID
		if err := withdrawalID.Scan(a.EntityID); err != nil {
			return err
		}

		err := walletService.ReopenWithdrawalOnAppeal(ctx, withdrawalID)
		if errors.Is(err, wallet.ErrInsufficientCredits) {
			return fmt.Errorf("%w: %w", appeals.ErrReversalBlocked, err)
		}

		return err
	})
	// ad_campaign overturn → adsselfserve.ReopenCampaignOnAppeal re-escrows
	// the reject-time credit refund (inside the wallet advisory lock) before
	// the campaign returns to pending_review — otherwise approval would
	// serve ads against an already-refunded budget.
	appealsService.RegisterOverturn(appeals.SubjectAdCampaign, func(ctx context.Context, a appeals.Appeal, reviewedBy pgtype.UUID) error {
		var campaignID pgtype.UUID
		if err := campaignID.Scan(a.EntityID); err != nil {
			return err
		}

		err := adsSelfServeService.ReopenCampaignOnAppeal(ctx, campaignID)
		if errors.Is(err, adsselfserve.ErrInsufficientBalance) {
			return fmt.Errorf("%w: %w", appeals.ErrReversalBlocked, err)
		}

		return err
	})
	adminHandlers.SetAppealResolver(appealsService)
	intelHandlers.SetContentStore(contentService)
	intelHandlers.SetReportService(reportsService)
	intelHandlers.SetTagService(tagsService)
	intelHandlers.SetSourceDecisionNotifier(sourceDecisionNotifierAdapter{svc: notificationService})
	// Intel-channels §2 preview probe: POST /sources/probe. The prober's
	// outbound client is the fetcher safetransport (redirect SSRF guard +
	// shared pool); the handler adds an entry-URL private-IP check and a
	// per-user Valkey quota (jc:intel:probe_quota:{user_id}, 1h window).
	intelHandlers.SetValkey(vkClient.Redis())
	intelHandlers.SetProber(intel_probe.NewProber(
		intel_fetcher.NewSafeClient(10*time.Second, 0),
		settingsService.GetIntOr(context.Background(), "intel.probe.max_requests", intel_probe.DefaultMaxRequests),
	))
	worker.RegisterVideoImportProcessor(videoService)
	worker.RegisterVideoSummaryProcessor(videoService)
	worker.RegisterVideoChannelSyncer(videoService)
	videoHandlers := video.NewHandlers(videoService)
	videoHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in video responses
	videoHandlers.SetAuthMiddleware(auth.RequireAuth(kr, vkClient.Redis()))
	videoHandlers.SetPermissionChecker(rbacResolver)
	// §19/§50: /u/{username}/videos mirrors the owner's profile visibility.
	videoHandlers.SetProfileChecker(usersService.CheckProfileAccessByUsername)
	videoAdminHandlers := video.NewAdminHandlers(videoService, auth.RequireAuth(kr, vkClient.Redis()), rbacResolver)

	// BUG-003: wire the "verified" axis checker for CanPostInSpace. The
	// "verified" posting_perm requires email_verified_at IS NOT NULL.
	spacePostChecker.VerifiedChecker = func(ctx context.Context, userID pgtype.UUID) (bool, error) {
		verifiedAt, err := gen.New(database.Reader).GetUserEmailVerifiedStatus(ctx,
			userID,
		)
		if err != nil {
			return false, err
		}

		return verifiedAt.Valid, nil
	}

	// Search engine (Meilisearch driver — §13 Search Engine Port; graceful if
	// unreachable — NewEngine logs a warning and returns a usable engine so
	// the server boots even when the search engine is down).
	searchEngine, err := search.NewEngine(cfg.MeilisearchURL, cfg.MeilisearchKey, cfg.MeiliIndexPrefix)
	if err != nil {
		slog.Warn("search engine not created", "error", err)
	}

	// Wire the search engine into the content service for ?q= search offload
	// (ADR-004 amendment performance tuning — docs/PERFORMANCE_AUDIT.md §4).
	// When wired, list-page ?q= queries use the search engine (typo
	// tolerance, ranking) instead of PostgreSQL ILIKE. Falls back to ILIKE
	// if nil.
	if searchEngine != nil {
		contentService.SetSearcher(search.NewContentSearchAdapter(searchEngine))
		docsService.SetSearcher(search.NewDocPagesSearchAdapter(searchEngine)) // DOC-003
	}

	// Search subsystem.
	// The indexer syncs content rows into the posts index. Bulk reindex
	// sweeps read from the replica; per-entity fetches read from the
	// writer pool so a write-triggered sync task can't hit replica lag
	// and reindex (or resurrect) a stale row.
	scholarshipsService.SetSearcher(search.NewScholarshipSearchAdapter(searchEngine))
	if intelDefaultAuthorID.Valid {
		scholarshipsService.SetStubAuthorID(intelDefaultAuthorID)
	}
	searchIndexer := search.NewIndexer(searchEngine, gen.New(database.Reader))
	searchIndexer.SetLatestRead(gen.New(database.Writer))
	searchIndexer.SetPool(database)
	searchIndexer.SetFeatureChecker(featureChecker) // §42: gated types excluded from indexed counts
	worker.RegisterScholarshipGuideStubBackfiller(scholarshipsService)
	worker.RegisterSearchIndexer(searchIndexer)

	// §102: wire the search indexer into the mentorship service and
	// register it as the MentorProcessor so mentor:generate_embedding and
	// mentor:update_meilisearch tasks are handled (ADR-110).
	mentorshipService.SetMeilisearchIndexer(searchIndexer)
	worker.RegisterMentorProcessor(mentorshipService)

	searchHandlers := search.NewHandlers(searchEngine)
	searchHandlers.SetQueries(gen.New(database.Reader))
	searchHandlers.SetWriteQueries(gen.New(database.Writer))
	searchHandlers.SetSettings(settingsService)
	searchHandlers.SetCache(vkClient.Redis())          // BUG-010: jc:cache:search:* read-through cache
	searchHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in result titles/excerpts post-cache
	searchHandlers.SetFeatureChecker(featureChecker)   // §42: drop results for disabled features

	// Onboarding subsystem (Section 09).
	onboardingService := onboarding.NewService(database, settingsService)
	onboardingService.SetActivityEmitter(walletService) // ADR-136: profile.completed
	onboardingService.SetFollower(followService)
	// ADR-128: promote onboarding journey answers (primary_goal → japa_intent,
	// japa_status → japa_stage) into the canonical profile columns.
	onboardingService.SetJourneyClassWriter(japaStageService)
	// ADR-128: PUT /me/journey purpose/japa_status edits promote into the
	// canonical journey columns so both vocabularies stay aligned.
	usersService.SetJourneyClassWriter(japaStageService)

	onboardingHandlers := onboarding.NewHandlers(onboardingService).WithRedis(vkClient.Redis())
	onboardingHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in onboarding responses

	// SEO & Performance subsystem (Section 26).
	seoQueries := gen.New(database.Writer)
	sitemapHandler := seo.NewSitemapHandler(seoQueries, database.Reader, settingsService, vkClient, cfg.SiteURL)
	sitemapHandler.SetFeatureChecker(featureChecker) // gated sub-sitemaps drop out when their flag is off (§42)
	// <image:loc> URLs point at the original media object via the same-origin
	// serve endpoint — the canonical full-resolution file is the right URL
	// for image indexing (a 640px imgproxy derivative would be a poor
	// image:loc). ServeURL is absolute when JC_API_PUBLIC_URL is set and
	// relative otherwise; the handler prefixes the site base for relatives.
	sitemapHandler.SetMediaURLResolver(media.ServeURL)
	ogImageHandler := seo.NewOGImageHandler(database.Reader, settingsService, vkClient, cfg.SiteName)

	// Config handlers for public settings endpoint.
	configHandlers := config.NewHandlers(settingsService)
	configHandlers.SiteURL = cfg.SiteURL

	// Control panel handlers (super-admin).
	controlHandlers := control.NewHandlers(database, featureChecker, spamStore, publicAPIHandlers)
	controlHandlers.SetDeploymentVersion(cfg.DeploymentVersion)
	// Wire Asynq inspector for queue monitoring (BE-040).
	workerCfg := worker.DefaultConfig()
	inspector := asynq.NewInspector(asynq.RedisClientOpt{
		Addr:     workerCfg.RedisAddr,
		Password: workerCfg.RedisPassword,
		DB:       workerCfg.RedisDB,
	})
	controlHandlers.SetInspector(inspector)

	controlClient := asynq.NewClient(asynq.RedisClientOpt{
		Addr:     workerCfg.RedisAddr,
		Password: workerCfg.RedisPassword,
		DB:       workerCfg.RedisDB,
	})
	controlHandlers.SetClient(controlClient)
	controlHandlers.SetRBAC(rbacResolver)
	controlHandlers.SetSettings(settingsService)
	controlHandlers.SetValkey(vkClient.Redis())
	controlHandlers.SetSearchEngine(searchEngine)
	controlHandlers.SetHoncho(honcho.NewClient(cfg.HonchoURL)) // ADR-027: infra health
	controlHandlers.SetGeoIP(geoIPHealth{                      // §37: .mmdb load status
		reader:      geoipReader,
		cityPending: cfg.GeoIPDBPath != "",
		anonPending: cfg.GeoIPAnonDBPath != "",
	})
	controlHandlers.SetAIStore(aiStore) // AI budget dashboard aggregation
	// Same off→on activation hook as the admin flag endpoints — /extensions
	// is the primary manage surface, so enabling a flag there must not skip
	// the activation fan-out (§80 wiki stub seeding).
	controlHandlers.SetOnFlagEnabled(func(ctx context.Context, flagName string) {
		if flagName == "wiki.enabled" {
			wikiService.EnqueueStubSeedFanOut(ctx)
		}
	})

	// AI Provider management — DB-backed provider configs with hot-reload.
	// The ProviderStore reads/writes the ai_providers table (migration 000269);
	// the AIDispatcher is injected so create/update/delete operations can
	// re-register providers at runtime without a server restart.
	providerStore := ai.NewProviderStore(database.Reader, database.Writer)
	controlHandlers.SetProviderStore(providerStore)
	controlHandlers.SetAIDispatcher(aiDispatcher)

	// BYOK: admin-curated provider allowlist + encrypted per-user keys.
	// The user-facing handlers live on aiHandlers; the control-plane CRUD on
	// controlHandlers.
	// BYOK stores are constructed before the agent handler (which takes
	// userAIKeyStore as an option) — see the wiring block near
	// NewAgentHandler.
	aiHandlers.SetByokStores(byokProviderStore, userAIKeyStore)
	controlHandlers.SetByokProviderStore(byokProviderStore)

	// Snapshot the env-registered provider chains BEFORE the first DB load —
	// LoadAndRegisterProviders rebuilds every category from the DB and
	// restores this snapshot for categories left without a DB-backed
	// provider (including delete/disable of the last row on hot-reload).
	aiFallbackChains := aiDispatcher.SnapshotProviders()
	controlHandlers.SetAIFallbackChains(aiFallbackChains)

	// CLI-agent provider runtime (spec 2026-12-21): process-wide dependencies
	// the provider factory cannot thread through NewProviderFromConfig.
	// Registered before the first loadAIProviders so a clicli row constructs
	// with live deps on startup and every hot-reload thereafter.
	ai.SetCliCliRuntime(&ai.CliCliRuntime{
		Settings: settingsService,
		Links:    gen.New(database.Writer),
		Gauge:    ai.NewCliGaugeAdapter(vkClient.Redis()),
		TurnLock: ai.NewCliTurnLockAdapter(vkClient.Redis()),
	})

	// Workspace knowledge grounding: sync the spec corpus + docs into the
	// agent workspace and seed the orientation files. Background — boot
	// never blocks on corpus size; the first turn after startup may race a
	// large initial sync, which degrades to the pre-grounding posture
	// honestly rather than failing.
	{
		wsDir := settingsService.GetStringOr(context.Background(), "agent.cli.workspace_dir", "/var/lib/japaconnect/agent-workspace")
		srcDir := settingsService.GetStringOr(context.Background(), "agent.cli.knowledge_source_dir", "")
		knowledgeDir := settingsService.GetStringOr(context.Background(), "agent.cli.knowledge_dir", "/var/lib/japaconnect/agent-knowledge")
		if srcDir != "" {
			// Boot sync in the background, then hourly re-syncs: the corpus
			// is incremental (size+mtime skips) so ticks are cheap, and the
			// cadence both heals any tampering of the read-only tree and
			// picks up mid-day code/spec changes without waiting for a
			// restart.
			go func() {
				ai.SyncCliKnowledge(context.Background(), srcDir, knowledgeDir)
				ticker := time.NewTicker(time.Hour)
				defer ticker.Stop()
				for range ticker.C {
					ai.SyncCliKnowledge(context.Background(), srcDir, knowledgeDir)
				}
			}()
		}
		ai.SeedCliWorkspaceOrientation(wsDir)
		// claude/codex cwd is the workspace root — their knowledge/ access
		// rides the same symlink contract as the devin conv dirs.
		ai.EnsureKnowledgeLink(wsDir, knowledgeDir)
		// Crash-leaked one-shot scratch dirs are definitionally dead at
		// boot — purge their vendor sessions and remove them.
		ai.SweepCliScratchDirs(context.Background())
	}

	// emailFallback bridges the concrete *SMTPProvider and the EmailProvider
	// interface the loader/setter take: a typed-nil *SMTPProvider inside an
	// interface is non-nil, which would register a nil-receiver provider and
	// panic on dispatch when env SMTP is unconfigured.
	var emailFallback email.EmailProvider
	if smtpFallback != nil {
		emailFallback = smtpFallback
	}

	// Email Provider management — DB-backed provider configs with hot-reload
	// (ADR-015). The ProviderStore reads/writes the email_providers table
	// (migration 001121); the EmailDispatcher is injected so control-panel
	// CRUD operations re-register providers at runtime without a restart.
	emailProviderStore := email.NewProviderStore(database.Reader, database.Writer)
	controlHandlers.SetEmailProviderStore(emailProviderStore)
	controlHandlers.SetEmailDispatcher(emailDispatcher)
	controlHandlers.SetEmailFallbackProvider(emailFallback)

	// Reconciler state: each load records the flag state it applied so the
	// background poll can rebuild only on drift — flag writes made by OTHER
	// instances never reach this instance's config-changed hook.
	var aiEnvFallbackApplied, emailEnvFallbackApplied atomic.Bool

	// Load DB-backed provider configs and register them with the dispatcher.
	// This runs AFTER env-var providers are registered above, so DB configs
	// take priority (LoadAndRegisterProviders clears and re-registers
	// categories that have DB-backed providers). The default platform is used
	// for the initial load; per-platform reload happens on config changes.
	// The ai.env_providers / email.env_providers feature flags gate env
	// restore — off means the dispatcher runs strictly on control-plane
	// rows (features.Registry default keeps them on).
	loadAIProviders := func(ctx context.Context) {
		enabled := featureChecker.IsEnabled(ctx, ai.EnvProvidersFlagKey)
		aiEnvFallbackApplied.Store(enabled)

		fb := aiFallbackChains
		if !enabled {
			fb = nil
		}

		if err := ai.LoadAndRegisterProviders(ctx, providerStore, aiDispatcher, fb); err != nil {
			slog.Warn("ai: loading db-backed providers", "error", err)
		}
	}
	loadEmailProviders := func(ctx context.Context) {
		enabled := featureChecker.IsEnabled(ctx, email.EnvProvidersFlagKey)
		emailEnvFallbackApplied.Store(enabled)

		fb := emailFallback
		if !enabled {
			fb = nil
		}

		if err := email.LoadAndRegisterProviders(ctx, emailProviderStore, emailDispatcher, fb); err != nil {
			slog.Warn("email: loading db-backed providers", "error", err)
		}
	}
	// Assigned to the hook declared before SetOnConfigChanged — toggling
	// either env-providers flag flips the fallback without waiting for the
	// next provider CRUD reload.
	reloadProviderDispatchers = func(ctx context.Context) {
		loadAIProviders(ctx)
		loadEmailProviders(ctx)
	}

	loadAIProviders(context.Background())
	loadEmailProviders(context.Background())

	// Flag writes on OTHER instances don't fire this instance's config-
	// changed hook — poll the flags and rebuild on drift so every instance
	// converges within roughly one interval. IsEnabled reads mostly hit the
	// L1 cache, so the tick is cheap; the worst-case lag is one interval
	// plus a cache TTL.
	const envProviderReconcileInterval = 60 * time.Second

	go func() {
		t := time.NewTicker(envProviderReconcileInterval)
		defer t.Stop()

		for range t.C {
			ctx := context.Background()

			if featureChecker.IsEnabled(ctx, ai.EnvProvidersFlagKey) != aiEnvFallbackApplied.Load() {
				loadAIProviders(ctx)
			}

			if featureChecker.IsEnabled(ctx, email.EnvProvidersFlagKey) != emailEnvFallbackApplied.Load() {
				loadEmailProviders(ctx)
			}
		}
	}()

	// Infrastructure routes bypass platform middleware
	r.Get("/health", h.HealthCheck)
	r.Get("/ready", h.ReadinessCheck)

	// Public bot-facing endpoints (robots.txt and llms.txt)
	// These require platform resolution but no authentication.
	r.Group(func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler { return next })
		// §14 literal safety net — resolves {{...}} in JSON responses
		// (public settings, OpenAPI). XML/images pass through untouched.
		r.Use(literals.Middleware(literalsCatalog))
		r.Get("/robots.txt", bots.RobotsHandler(botStore, vkClient, cfg.SiteURL, !cfg.BlocksIndexing()))
		r.Get("/llms.txt", bots.LLMsHandler(botStore, vkClient, settingsService, cfg.SiteName, cfg.SiteDescription, cfg.SiteURL, !cfg.BlocksIndexing()))
		r.Get("/llms-full.txt", bots.LLMsHandler(botStore, vkClient, settingsService, cfg.SiteName, cfg.SiteDescription, cfg.SiteURL, !cfg.BlocksIndexing()))
		r.Get("/sitemap.xml", sitemapHandler.ServeSitemap)
		r.Get("/sitemap-content.xml", sitemapHandler.ServeContentSitemap)
		r.Get("/sitemap-spaces.xml", sitemapHandler.ServeSpacesSitemap)
		r.Get("/sitemap-tags.xml", sitemapHandler.ServeTagsSitemap)
		r.Get("/sitemap-users.xml", sitemapHandler.ServeUsersSitemap)
		r.Get("/sitemap-images.xml", sitemapHandler.ServeImagesSitemap)
		// §42: sub-sitemaps for gated surfaces carry the same Gate as the
		// routes they describe — a disabled feature must not keep public SEO
		// entry points that all 404.
		r.With(features.Gate(featureChecker, "feature.products.deals")).Get("/sitemap-deals.xml", sitemapHandler.ServeDealsSitemap)
		r.With(features.Gate(featureChecker, "feature.jce")).Get("/sitemap-products.xml", sitemapHandler.ServeProductsSitemap)
		r.With(features.Gate(featureChecker, "roadmap.enabled")).Get("/sitemap-roadmap.xml", sitemapHandler.ServeRoadmapSitemap)
		r.Get("/sitemap-universities.xml", sitemapHandler.ServeUniversitiesSitemap)
		// University course offerings live on the §39 university surface —
		// ungated like /sitemap-universities.xml. The old /sitemap-courses.xml
		// name (misgated on feature.academy) redirects permanently so external
		// references (Search Console submissions) keep resolving.
		r.Get("/sitemap-university-courses.xml", sitemapHandler.ServeUniversityCoursesSitemap)
		r.Get("/sitemap-courses.xml", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/sitemap-university-courses.xml", http.StatusMovedPermanently)
		})
		r.With(features.Gate(featureChecker, "jobs.enabled")).Get("/sitemap-jobs.xml", sitemapHandler.ServeJobsSitemap)
		r.With(features.Gate(featureChecker, "scholarship_finder.enabled")).Get("/sitemap-scholarships.xml", sitemapHandler.ServeScholarshipsSitemap)
		r.With(features.Gate(featureChecker, "service_directory.enabled")).Get("/sitemap-services.xml", sitemapHandler.ServeServicesSitemap)
		r.With(features.Gate(featureChecker, "wiki.enabled")).Get("/sitemap-wiki.xml", sitemapHandler.ServeWikiSitemap)
		r.With(features.Gate(featureChecker, "calendar.enabled")).Get("/sitemap-calendar.xml", sitemapHandler.ServeCalendarSitemap)
		r.With(features.Gate(featureChecker, "scam_alert.enabled")).Get("/sitemap-scam-alerts.xml", sitemapHandler.ServeScamAlertsSitemap)
		r.With(features.Gate(featureChecker, "feature.comparison"), features.Gate(featureChecker, "feature.jce")).Get("/sitemap-comparisons.xml", sitemapHandler.ServeComparisonsSitemap)
		r.Get("/sitemap-tools.xml", sitemapHandler.ServeToolsSitemap)
		r.Get("/og/{id}.png", ogImageHandler.ServeOGImage)
		// Universal RSS feeds (public — no auth required)
		rssHandlers := rsspkg.NewHandlers(gen.New(database.Reader), cfg.SiteURL, cfg.SiteName)
		rssHandlers.SetRedis(vkClient.Redis())
		rssHandlers.SetLiteralCatalog(literalsCatalog) // §14: resolve {{...}} before feed XML render
		rssHandlers.SetFeatureChecker(featureChecker)  // §42: prune disabled-feature content types
		r.Get("/feed.xml", rssHandlers.HandleFeed)
		r.Get("/spaces/{slug}/feed.xml", rssHandlers.HandleSpaceFeed)
		r.Get("/tags/{slug}/feed.xml", rssHandlers.HandleTagFeed)
		r.With(auth.OptionalAuth(kr, vkClient.Redis()), requireVisibleProfileByUsername(usersService)).Get("/users/{username}/feed.xml", rssHandlers.HandleUserFeed)
		// Legacy forum feed URL — 301 to the canonical /thread/feed.xml so
		// existing subscriptions follow to one URL instead of the feed
		// being served under two indexable paths.
		r.With(features.Gate(featureChecker, "feature.forum")).Get("/forum/feed.xml", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/thread/feed.xml", http.StatusMovedPermanently)
		})
		r.With(features.Gate(featureChecker, "feature.forum")).Get("/thread/feed.xml", rssHandlers.HandleForumFeed)
		// Per-content-type feeds — one per ADR-058 route family
		// (/story/feed.xml, /guide/feed.xml, …). Registry: model.TypeFeeds().
		// §42: gated content types carry the same Gate as their routes — a
		// disabled feature must not keep a public feed of 404'd content.
		rssFeedFlags := map[string][]string{
			"story":       {"story.enabled"},
			"comparisons": {"feature.comparison", "feature.jce"},
			"jobs":        {"jobs.enabled"},
			"services":    {"service_directory.enabled"},
			"video":       {"video.enabled"},
			"list":        {"list.enabled"},
			"review":      {"feature.jce"},
		}
		for _, tf := range rssmodel.TypeFeeds() {
			feedHandler := rssHandlers.HandleTypeFeed(tf.Prefix)
			// Variable path: the routes_test.go source parser only understands
			// string literals — a computed concat would scan as a duplicate "GET /".
			feedPath := "/" + tf.Prefix + "/feed.xml"
			if keys, gated := rssFeedFlags[tf.Prefix]; gated {
				gates := make([]func(http.Handler) http.Handler, 0, len(keys))
				for _, key := range keys {
					gates = append(gates, features.Gate(featureChecker, key))
				}
				r.With(gates...).Get(feedPath, feedHandler)
				continue
			}
			r.Get(feedPath, feedHandler)
		}

		// Public settings endpoint (no auth required, platform-scoped)
		r.Get("/site/settings/public", configHandlers.GetPublicSettings)

		// SeaweedFS upload fallback — dev-only presigned URL PUT handler.
		// When S3/SeaweedFS is not configured, InitiateUpload returns a fallback
		// presigned URL at /seaweedfs/upload/... which the client PUTs to. This
		// handler writes the raw bytes to the local filesystem so ServeMedia can
		// serve them back. BUG-007: gated behind auth.RequireAuth so an
		// unauthenticated attacker cannot write arbitrary files into any bucket
		// directory. The client already holds a session from InitiateUpload.
		r.With(auth.RequireAuth(kr, vkClient.Redis())).Put("/seaweedfs/upload/{bucket}/*", mediaHandlers.SeaweedFSUpload)

		// OpenAPI Spec (Section 44 — docs subdomain)
		// catalog: GET /docs/openapi.json (single canonical spec, §6.4 dedupe)
		r.Get("/docs/openapi.json", docsHandlers.OpenAPIHandler)
		// §120: curated spec for ChatGPT GPT Actions.
		r.Get("/docs/gpt-actions.json", docsHandlers.GPTActionsHandler)
	})

	// §120 OAuth 2.1 authorization server + MCP discovery (ADR-126).
	// Root-level paths — web MCP clients resolve them from host metadata.
	// Tight rate limit on the write-ish endpoints; metadata is public.
	// mcp.PublicCORS wraps the machine-facing endpoints so browser-based MCP
	// tooling can call them; OPTIONS preflights are answered before the rate
	// limiter and never reach auth. /oauth/authorize stays unwrapped — it is
	// a cookie-authenticated top-level navigation, not a fetch target.
	// §127 A6-5 unified-AS dispatchers — the atproto OAuth profile shares
	// this authorization server (its bare-origin issuer cannot be a second
	// doc on one host), so endpoints discriminate by request shape:
	// request_uri on authorize, a URL client_id on token, an atp_* token
	// prefix on revoke, the PDS host on the protected-resource doc, and the
	// feature flag on the merged AS doc. No ambiguity is possible.
	oauthDispatchToken := func(w http.ResponseWriter, r *http.Request) {
		if atproto.IsAtprotoClientID(r.PostFormValue("client_id")) {
			atprotoHandlers.HandleToken(w, r)
			return
		}
		mcpOAuthHandlers.HandleToken(w, r)
	}
	oauthDispatchRevoke := func(w http.ResponseWriter, r *http.Request) {
		if atproto.IsAtprotoToken(r.PostFormValue("token")) {
			atprotoHandlers.HandleRevoke(w, r)
			return
		}
		mcpOAuthHandlers.HandleRevoke(w, r)
	}
	oauthDispatchAuthorize := func(w http.ResponseWriter, r *http.Request) {
		reqURI := r.URL.Query().Get("request_uri")
		if reqURI == "" {
			reqURI = r.PostFormValue("request_uri")
		}
		if reqURI != "" && atprotoService.FeatureOn(r.Context()) {
			atprotoHandlers.HandleAuthorize(w, r)
			return
		}
		mcpOAuthHandlers.HandleAuthorize(w, r)
	}
	oauthDispatchPRDoc := func(w http.ResponseWriter, r *http.Request) {
		if atprotoService.FeatureOn(r.Context()) && atprotoService.IsPDSHost(r.Host) {
			atprotoHandlers.HandleProtectedResourceMetadata(w, r)
			return
		}
		mcpOAuthHandlers.HandleProtectedResourceMetadata(w, r)
	}
	oauthDispatchASDoc := func(w http.ResponseWriter, r *http.Request) {
		if atprotoService.FeatureOn(r.Context()) {
			atprotoHandlers.HandleAuthorizationServerMetadata(w, r)
			return
		}
		mcpOAuthHandlers.HandleAuthorizationServerMetadata(w, r)
	}

	r.Group(func(r chi.Router) {
		r.Use(mcp.PublicCORS, mw.RateLimit(vkClient.Redis(), "tight"))
		r.Post("/oauth/register", mcpOAuthHandlers.HandleRegister)
		r.Post("/oauth/revoke", oauthDispatchRevoke)
		r.Options("/oauth/register", mcp.NoContent)
		r.Options("/oauth/revoke", mcp.NoContent)
	})
	// Token endpoint gets its own tier: hosted connectors call it from a
	// small set of provider egress IPs on behalf of all their users.
	r.With(mcp.PublicCORS, mw.RateLimit(vkClient.Redis(), "oauth_token")).Post("/oauth/token", oauthDispatchToken)
	r.With(mcp.PublicCORS).Options("/oauth/token", mcp.NoContent)
	// §127 A6-5: PAR is atproto-only — MCP clients don't use it.
	r.With(mcp.PublicCORS, mw.RateLimit(vkClient.Redis(), "oauth_token")).Post("/oauth/par", atprotoHandlers.HandlePAR)
	r.With(mcp.PublicCORS).Options("/oauth/par", mcp.NoContent)
	r.Group(func(r chi.Router) {
		r.Use(mw.RateLimit(vkClient.Redis(), "loose"))
		r.With(mcp.PublicCORS).Get("/.well-known/oauth-protected-resource", oauthDispatchPRDoc)
		r.With(mcp.PublicCORS).Get("/.well-known/oauth-protected-resource/api/v1/mcp", mcpOAuthHandlers.HandleProtectedResourceMetadata)
		r.With(mcp.PublicCORS).Get("/.well-known/oauth-authorization-server", oauthDispatchASDoc)
		r.With(mcp.PublicCORS).Options("/.well-known/oauth-protected-resource", mcp.NoContent)
		r.With(mcp.PublicCORS).Options("/.well-known/oauth-protected-resource/api/v1/mcp", mcp.NoContent)
		r.With(mcp.PublicCORS).Options("/.well-known/oauth-authorization-server", mcp.NoContent)
		// Consent GET renders the page; POST consumes the signed consent.
		r.With(mw.RateLimit(vkClient.Redis(), "tight")).Get("/oauth/authorize", oauthDispatchAuthorize)
		r.With(mw.RateLimit(vkClient.Redis(), "tight")).Post("/oauth/authorize", oauthDispatchAuthorize)

		// §120 v1.4 userinfo — a fetch target (unlike /oauth/authorize), so
		// it carries PublicCORS like the other machine-facing OAuth routes.
		r.With(mcp.PublicCORS, mw.RateLimit(vkClient.Redis(), "tight")).Get("/oauth/userinfo", mcpOAuthHandlers.HandleUserinfo)
		r.With(mcp.PublicCORS).Options("/oauth/userinfo", mcp.NoContent)
	})

	// §126 ActivityPub public surface (ADR-138 — M1 identity + read-only).
	// Unversioned at root: actor/object @id URLs are permanent. PublicCORS
	// because remote instances and proxies fetch cross-origin; the whole
	// surface 404s when feature.federation is off (ADR-042).
	r.Group(func(r chi.Router) {
		r.Use(mcp.PublicCORS, mw.RateLimit(vkClient.Redis(), "loose"), features.Gate(featureChecker, "feature.federation"))
		r.Get("/.well-known/webfinger", federationHandlers.GetWebfinger)
		r.Get("/.well-known/nodeinfo", federationHandlers.GetWellKnownNodeInfo)
		r.Get("/federation/nodeinfo/2.1", federationHandlers.GetNodeInfo)
		r.Get("/federation/actors/{username}", federationHandlers.GetActor)
		r.Get("/federation/actors/{username}/outbox", federationHandlers.GetOutbox)
		r.Get("/federation/actors/{username}/followers", federationHandlers.GetFollowers)
		r.Get("/federation/actors/{username}/following", federationHandlers.GetFollowing)
		// §126 M4: featured/featuredTags the actor doc advertises.
		r.Get("/federation/actors/{username}/collections/featured", federationHandlers.GetFeatured)
		r.Get("/federation/actors/{username}/collections/tags", federationHandlers.GetFeaturedTags)
		r.Get("/federation/objects/contents/{id}", federationHandlers.GetObject)
		// §126 M3 — instance Application actor + space Group actors.
		r.Get("/federation/instance", federationHandlers.GetInstance)
		r.Get("/federation/instance/outbox", federationHandlers.GetInstanceOutbox)
		r.Get("/federation/instance/followers", federationHandlers.GetInstanceFollowers)
		r.Get("/federation/groups/{slug}", federationHandlers.GetGroup)
		r.Get("/federation/groups/{slug}/outbox", federationHandlers.GetGroupOutbox)
		r.Get("/federation/groups/{slug}/followers", federationHandlers.GetGroupFollowers)
		r.Get("/federation/groups/{slug}/collections/featured", federationHandlers.GetGroupFeatured)
		r.Get("/federation/groups/{slug}/collections/tags", federationHandlers.GetGroupFeaturedTags)
		// §126 M2 — ActivityPub delivery targets.
		r.Post("/federation/inbox", federationHandlers.PostInbox)
		r.Post("/federation/actors/{username}/inbox", federationHandlers.PostActorInbox)
	})

	// Section 127 — AT Protocol mini-PDS (ADR-139). Public identity
	// surface (handle→DID proof + did:web resolution docs) and A3 sync
	// surface (XRPC reads + subscribeRepos firehose). Unversioned —
	// DIDs and handles are permanent. 404s when feature.atproto is off.
	r.Group(func(r chi.Router) {
		r.Use(mcp.PublicCORS, mw.RateLimit(vkClient.Redis(), "loose"), features.Gate(featureChecker, "feature.atproto"))
		r.Get("/.well-known/atproto-did", atprotoHandlers.GetAtprotoDID)
		r.Get("/.well-known/did.json", atprotoHandlers.GetHostDIDDoc)
		r.Get("/atproto/u/{id}/did.json", atprotoHandlers.GetDIDDoc)
		r.Get("/xrpc/com.atproto.server.describeServer", atprotoHandlers.DescribeServer)
		r.Get("/xrpc/com.atproto.sync.getRepo", atprotoHandlers.GetRepo)
		r.Get("/xrpc/com.atproto.sync.getBlocks", atprotoHandlers.GetBlocks)
		r.Get("/xrpc/com.atproto.sync.getLatestCommit", atprotoHandlers.GetLatestCommit)
		r.Get("/xrpc/com.atproto.sync.getRecord", atprotoHandlers.GetRecord)
		r.Get("/xrpc/com.atproto.sync.getBlob", atprotoHandlers.GetBlob)
		r.Get("/xrpc/com.atproto.sync.getRepoStatus", atprotoHandlers.GetRepoStatus)
		r.Get("/xrpc/com.atproto.sync.listRepos", atprotoHandlers.ListRepos)
		r.Get("/xrpc/com.atproto.sync.subscribeRepos", atprotoHandlers.SubscribeRepos)
		// §127 A6-4: external-client sessions (app-password login) +
		// A6-3 portability endpoints. createSession is the only public
		// one; the rest authenticate on the Bearer JWTs it mints.
		r.With(mw.RateLimit(vkClient.Redis(), "tight")).Post("/xrpc/com.atproto.server.createSession", atprotoHandlers.CreateSession)
		r.Post("/xrpc/com.atproto.server.refreshSession", atprotoHandlers.RefreshSession)
		r.Post("/xrpc/com.atproto.server.deleteSession", atprotoHandlers.DeleteSession)
		r.Get("/xrpc/com.atproto.server.getSession", atprotoHandlers.GetSession)
		r.Post("/xrpc/com.atproto.server.createAppPassword", atprotoHandlers.CreateAppPasswordXRPC)
		r.Get("/xrpc/com.atproto.server.listAppPasswords", atprotoHandlers.ListAppPasswords)
		r.Post("/xrpc/com.atproto.server.revokeAppPassword", atprotoHandlers.RevokeAppPassword)
		r.Get("/xrpc/com.atproto.server.getServiceAuth", atprotoHandlers.GetServiceAuth)
		r.Get("/xrpc/com.atproto.server.checkAccountStatus", atprotoHandlers.CheckAccountStatus)
		r.Post("/xrpc/com.atproto.server.activateAccount", atprotoHandlers.ActivateAccount)
		r.Post("/xrpc/com.atproto.server.deactivateAccount", atprotoHandlers.DeactivateAccount)
		// §127 A6-4: external clients call app.bsky.* on the PDS —
		// read-proxy GETs to the configured appview; writes 501.
		// com.atproto.repo.* is PDS-local space — always 501, never
		// proxied. r.Handle registers every verb so the handlers' own
		// checks answer 501 rather than chi's bare 405.
		r.Handle("/xrpc/app.bsky.*", http.HandlerFunc(atprotoHandlers.ProxyAppView))
		r.Handle("/xrpc/com.atproto.repo.*", http.HandlerFunc(atprotoHandlers.ProxyRepo))
	})

	// API routes go through platform resolution
	r.Group(func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler { return next })
		r.Route("/api/v1", func(r chi.Router) {
			// Super admins bypass every rate-limit tier — they operate the
			// platform and must not be throttled by shared-egress traffic
			// (office NAT, crawler egress IPs) landing in their bucket.
			mw.SetRateLimitExemptFunc(rbacResolver.IsSuperAdmin)

			// Soft auth (ADR-064) — populates the authenticated-user context for
			// every /api/v1 request when a valid Bearer token is present, without
			// rejecting guests. Must run BEFORE the rate limiter so authenticated
			// callers are keyed on user ID rather than client IP (otherwise a
			// shared egress IP — e.g. the SSR frontend's — would collapse all
			// logged-in traffic into one bucket). The VisitorContext resolver
			// also reads the user's content_country_preference on
			// public+authenticated routes without each route needing its own
			// OptionalAuth wrapper. Per-route RequireAuth guards still enforce
			// 401 on protected endpoints.
			r.Use(auth.OptionalAuth(kr, vkClient.Redis()))

			// Baseline rate limit for all API routes (ADR-022) — method-aware:
			// reads get the baseline_read bucket (SSR page loads fan out to
			// dozens of API calls), writes stay on the "loose" ceiling.
			// Tighter tiers are applied to specific subgroups below.
			r.Use(mw.BaselineRateLimit(vkClient.Redis()))

			// Backstop body cap: json.NewDecoder/ReadAll sites that don't
			// set their own limit would otherwise read unbounded bodies.
			// Multipart/raw-octet uploads are exempt (they self-cap or
			// stream behind pending-upload records). 16 MiB covers every
			// legitimate JSON payload with headroom.
			r.Use(mw.RequestBodyLimit(16 << 20))

			// Literal safety net (§14): resolves any {{...}} still present in
			// JSON response bodies so endpoints that don't call a resolver
			// explicitly can't leak raw template syntax. Skips ?raw=1 (edit
			// flows) and non-JSON/streaming responses.
			r.Use(literals.Middleware(literalsCatalog))

			// Bot detection middleware — identifies known bots from User-Agent
			// and stores bot info in request context for downstream handlers.
			// Runs after platform middleware (needs platform context) but before
			// route handlers.
			r.Use(bots.BotDetectionMiddleware(botStore, vkClient))

			// CSRF double-submit enforcement for all mutating /api/v1 requests
			// (Bug Hunter §5). Cookie-authenticated browser requests (the admin
			// SPA) are protected; non-cookie auth (Authorization: Bearer,
			// X-API-Key) is exempt — those clients are CSRF-immune and would
			// otherwise break. The public /auth/* subtree (login, register,
			// password reset) is also exempt: those endpoints are reached before
			// any token cookie exists and are not state-changing on behalf of an
			// already-authenticated session. Public form submissions
			// (/forms/{id}/submissions) and payment provider webhooks
			// (/payments/webhook/*) are exempt: the former accepts anonymous
			// submissions, the latter authenticates via webhook signatures, not
			// cookies. Admin form CRUD (PATCH/DELETE /forms/{id}) is NOT exempt.
			// Safe GET/OPTIONS pass through.
			// // WithOriginCheck adds Origin header validation as defense-in-depth:
			// a cross-site request carries a foreign Origin that is rejected
			// even if the double-submit cookie was forged via subdomain
			// injection. Same-origin SPA requests and exempt API clients
			// (no Origin header) are unaffected.
			r.Use(csrf.Middleware([]string{"/"}, makeCSRFExempt(cfg.CookiePrefix), csrf.WithOriginCheck(mw.IsOriginAllowed), csrf.WithCookiePrefix(cfg.CookiePrefix)))

			// Impersonation middleware (SEC-002) — injects impersonated identity
			// into request context when an active impersonation session exists.
			// Must run AFTER OptionalAuth so the admin's identity is populated in
			// context before the Valkey lookup. Skips /api/v1/admin/ routes so the
			// admin can still manage impersonation sessions with their real identity
			// (Section 46: "wraps all non-admin routes").
			r.Use(impersonation.ImpersonationMiddleware(impersonationStore))

			// §122 guest identity — issues the jc_guest cookie on the first
			// anonymous request so guest state + event feeds key on a stable
			// identity (survives IP rotation) rather than raw IP. Must run
			// AFTER OptionalAuth so members are skipped.
			r.Use(nextactions.GuestSessionMiddleware(cfg.IsProduction()))

			// §122 tool.used feed — emits a platform_event for successful
			// requests to tool action/engagement endpoints (see
			// nextactions.ToolUsageRoutes). Must run AFTER OptionalAuth so
			// member events carry user_id; guests key on the jc_guest cookie.
			r.Use(nextactions.TrackToolUsage(analyticsService, vkClient.Redis()))
			// Gamification v2: emit activity_events for route-derivable badge
			// triggers (tool.*.used, wiki/content views, journey actions).
			r.Use(nextactions.TrackActivityUsage(func(ctx context.Context, userID pgtype.UUID, key, reference string) {
				event, err := walletService.EmitActivityEvent(ctx, userID, wallet.EmitActivityEventInput{
					ActivityKey: key,
					Reference:   reference,
				})
				if err != nil {
					return
				}
				_ = walletService.EnqueueProcessActivityEvent(ctx, event.ID)
			}))

			// Identity-dependent enforcement middleware — MUST run after
			// OptionalAuth + impersonation so auth.FromContext is populated.
			// Registered before soft-auth these all no-op silently.

			// Ban enforcement middleware (BE-035) — checks Valkey cache then
			// falls back to DB lookup for active bans on user_moderation_actions.
			r.Use(mw.BanEnforcement(vkClient.Redis(), func(ctx context.Context, userID string) (bool, *time.Time) {
				var banned bool

				var expiresAt *time.Time

				uid, err := parseUUIDString(userID)
				if err != nil {
					return false, nil
				}

				banned, err = gen.New(database.Reader).IsUserBannedOrSuspended(ctx, uid)
				if err != nil || !banned {
					return false, nil
				}

				expiry, _ := gen.New(database.Reader).GetActiveBanExpiry(ctx, uid)
				if expiry.Valid {
					t := expiry.Time
					expiresAt = &t
				}

				return true, expiresAt
			}))

			// Operation-level ban enforcement — checks user_operation_bans
			// for per-operation restrictions (post, comment, discussion, blog,
			// message). Chi runs mux-level r.Use before route-level r.With
			// middleware, so enforcement must be applied per-route as
			// r.With(mw.WithOperation(op), opBanEnforce) — a mux-level r.Use
			// would always see an empty operation and silently no-op.
			opBanEnforce := mw.OperationBanEnforcement(vkClient.Redis(), func(ctx context.Context, userID, op string) (bool, *time.Time) {
				var expiresAt *time.Time

				uid, err := parseUUIDString(userID)
				if err != nil {
					return false, nil
				}

				// The operation column is a pg enum — the pre-conversion
				// comparison relied on the implicit text→enum cast;
				// gen.BanOperation(op) is the same wire value.
				restricted, err := gen.New(database.Reader).IsOperationBanned(ctx, gen.IsOperationBannedParams{
					UserID:    uid,
					Operation: gen.BanOperation(op),
				})
				if err != nil || !restricted {
					return false, nil
				}

				expiry, _ := gen.New(database.Reader).GetOperationBanExpiry(ctx, gen.GetOperationBanExpiryParams{
					UserID:    uid,
					Operation: gen.BanOperation(op),
				})
				if expiry.Valid {
					t := expiry.Time
					expiresAt = &t
				}

				return true, expiresAt
			})

			// TOTP-for-admin enforcement (SEC-006) — when the
			// "security.totp_required_for_admin" setting is enabled, admin-level
			// users (per rbac.HasAdminCapability) without an active TOTP
			// enrollment are rejected with 403 totp_required on /api/v1/admin/*.
			r.Use(auth.RequireTOTPForAdmin(settingsService, rbacResolver, totpStore))

			// VisitorContext resolver (ADR-064) — resolves the effective
			// content country for geo-aware feed/search personalization. Runs
			// after GeoIP (line 105), platform, and soft-auth so it can use all
			// three sources. Priority: ?geo= param → user preference → GeoIP →
			// "NG" default. Cached in Valkey at jc:visitor:ctx:{session_id} (30m
			// TTL, falls back to jc:visitor:ctx:user:{user_id} for legacy tokens
			// without a JTI, or jc:visitor:ctx:ip:{ip} for anonymous visitors).
			// Honors the geo_personalization.enabled killswitch.
			visitorResolver := visitor.NewResolver(gen.New(database.Reader), vkClient.Redis(), settingsService)
			visitorResolver.SetFeatureChecker(featureChecker) // geo_personalization.enabled reads feature_flags
			r.Use(visitorResolver.Middleware)

			// CSRF token bootstrap endpoint — issues the double-submit cookie and
			// echoes the token so the SPA can attach it as X-CSRF-Token. The SPA
			// calls this once at startup and again after a 403 CSRF rejection.
			r.Get("/csrf", csrf.TokenHandler(cfg.CookieDomain, cfg.IsProduction()))

			// Public site settings (appearance/branding) — no auth required.
			// Also registered outside /api/v1 at /site/settings/public for bot/SSR use.
			r.Get("/site/settings/public", configHandlers.GetPublicSettings)

			// Auth routes (public - no auth required, platform-scoped)
			// Tight rate limit to throttle brute-force attempts.
			r.Route("/auth", func(r chi.Router) {
				r.Use(mw.RateLimit(vkClient.Redis(), "tight"))
				// Per §41, a "registration" IP block only blocks the registration
				// endpoint, not all requests (BUG-003).
				r.With(spam.RequireNotIPBlocked(spam.BlockTypeRegistration)).Post("/register", authHandlers.Register)
				r.Post("/login", authHandlers.Login)
				r.Post("/refresh", authHandlers.Refresh)
				r.Post("/logout", authHandlers.Logout)
				r.Post("/exchange-key", desktopAuthHandlers.ExchangeKey) // Section 105 — desktop studio

				// TOTP 2FA challenge verification & backup code (AUDIT-BE-001)
				// These are unauthenticated — the challenge token itself proves
				// the user completed password auth.
				r.Post("/totp/verify-challenge", authHandlers.VerifyLoginChallenge)
				r.Post("/totp/backup", authHandlers.ConsumeBackupCode)

				// Password reset flow.
				// GET /reset-password is a token-validity oracle: the tight tier
				// throttles token-guessing, and the handler keeps a uniform
				// {data:{valid:bool}} 200 shape so validity is not
				// distinguishable by status code.
				r.Post("/forgot-password", authHandlers.HandleForgotPassword)
				r.With(mw.RateLimit(vkClient.Redis(), "tight")).Get("/reset-password", authHandlers.HandleResetPasswordPage)
				r.Post("/reset-password", authHandlers.HandleResetPassword)

				// Email verification
				r.Get("/verify-email", authHandlers.HandleVerifyEmail)
				r.Post("/resend-verification", authHandlers.HandleResendVerification)

				// OAuth social login routes.
				// GET /oauth/providers lists configured providers for the
				// frontend buttons; POST initiate returns auth_url as JSON
				// for frontend-driven redirect. The callback serves GET
				// (standard redirect) and POST (Sign in with Apple uses
				// response_mode=form_post).
				r.Get("/oauth/providers", oauthHandlers.HandleProviders)
				r.Post("/oauth/{provider}/initiate", oauthHandlers.HandleInitiate)
				r.Get("/oauth/{provider}/callback", oauthHandlers.HandleCallback)
				r.Post("/oauth/{provider}/callback", oauthHandlers.HandleCallback)
			})

			// Feature flags endpoint (public - frontend needs flags to
			// render navigation, no auth required). /details is the same
			// public posture — a richer per-flag projection (phase, rollout,
			// visibility) for surfaces that render state badges (§5.3).
			r.Get("/feature-flags", featureHandlers.HandleGetFeatureFlags)
			r.Get("/feature-flags/details", featureHandlers.HandleGetFeatureFlagDetails)
			r.Get("/feature-flags/details/{key}", featureHandlers.HandleGetFeatureFlagDetail)

			// Public option catalog (Rule 16 — canonical option lists for
			// Tools surface dropdowns, no auth required).
			r.Get("/catalogs/{name}", catalogHandlers.GetCatalog)

			// Feature flags admin toggle (requires auth + RBAC permission)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.feature_flags.manage")).
				Patch("/admin/feature-flags/{flag_name}", featureHandlers.HandleSetFeatureFlag)

			// Admin Reviews list — all reviews for moderation (gated by reviews.moderate).
			// Registered outside the ratings_reviews feature gate so admins can always
			// reach the moderation queue regardless of the feature flag.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "reviews.moderate")).
				Get("/admin/reviews", reviewHandlers.ListAllReviews)

			// Admin Feature Flags management — full CRUD for the admin SPA, all
			// gated by admin.feature_flags.manage. The public GET /feature-flags
			// returns a map; GET /admin/feature-flags returns the array form.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.feature_flags.manage")).
				Get("/admin/feature-flags", featureHandlers.ListFeatureFlags)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.feature_flags.manage")).
				Post("/admin/feature-flags", featureHandlers.CreateFeatureFlag)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.feature_flags.manage")).
				Put("/admin/feature-flags/{flag_name}", featureHandlers.UpdateFeatureFlag)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.feature_flags.manage")).
				Delete("/admin/feature-flags/{flag_name}", featureHandlers.DeleteFeatureFlag)

			// Ops access gates (§123) — super_admin group membership enforced
			// inside the handlers; no permission node, so the surface cannot
			// be delegated through roles.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/admin/access-gates", gatesHandlers.HandleList)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Post("/admin/access-gates/{key}/toggle", gatesHandlers.HandleToggle)

			// Custom field group routes
			// Read (require auth)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/custom-field-groups", cfHandlers.ListFieldGroups)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/custom-field-groups/{id}", cfHandlers.GetFieldGroup)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/custom-field-groups/{id}/fields", cfHandlers.ListFieldsByGroup)
			// Custom field entity types (public — for frontend entity type selection)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/custom-field-entity-types", cfHandlers.ListEntityTypes)
			// Admin CRUD for custom field entity types (Section 06)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.view")).
				Get("/admin/custom-field-entity-types", cfHandlers.ListEntityTypesAdmin)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.create")).
				Post("/admin/custom-field-entity-types", cfHandlers.CreateEntityType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.edit")).
				Patch("/admin/custom-field-entity-types/{id}", cfHandlers.UpdateEntityType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.delete")).
				Delete("/admin/custom-field-entity-types/{id}", cfHandlers.DeleteEntityType)
			// Guide Category admin CRUD (Section 14 — Guide Content Type System)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.view")).
				Get("/admin/guide-categories", cfHandlers.ListGuideCategoriesAdmin)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.create")).
				Post("/admin/guide-categories", cfHandlers.CreateGuideCategoryAdmin)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.delete")).
				Delete("/admin/guide-categories/{slug}", cfHandlers.DeleteGuideCategoryAdmin)
			// Write (require auth + permission)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.create")).
				Post("/custom-field-groups", cfHandlers.CreateFieldGroup)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.edit")).
				Patch("/custom-field-groups/{id}", cfHandlers.UpdateFieldGroup)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.delete")).
				Delete("/custom-field-groups/{id}", cfHandlers.DeleteFieldGroup)

			// Custom field routes (field-level operations, separate path prefix)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.field.create")).
				Post("/custom-field-groups/{id}/fields", cfHandlers.CreateField)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.field.edit")).
				Patch("/custom-fields/{id}", cfHandlers.UpdateField)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.field.delete")).
				Delete("/custom-fields/{id}", cfHandlers.DeleteField)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.field.edit")).
				Put("/custom-fields/{id}/permissions", cfHandlers.SetFieldPermission)
			// BUG-007: gate ListFieldPermissions with custom_fields.group.view so
			// non-admin users cannot read the field-level RBAC configuration.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.view")).
				Get("/custom-fields/{id}/permissions", cfHandlers.ListFieldPermissions)
			// BUG-009: DELETE route for field permissions — completes the CRUD
			// surface so permissions can be removed, not just upserted.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.field.edit")).
				Delete("/custom-fields/{id}/permissions", cfHandlers.DeleteFieldPermission)

			// Field value routes
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/custom-field-values/{entity_type}/{entity_id}", cfHandlers.ListFieldValues)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.values.set")).
				Put("/custom-field-values", cfHandlers.SetFieldValue)

			// Form routes
			// Public submission (optional auth — anonymous users can submit forms)
			// §06: rate-limited to 10 submissions per user (or IP for anonymous) per hour.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "form_submission")).Post("/forms/{id}/submissions", cfHandlers.SubmitForm)
			// Read (require auth)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/forms", cfHandlers.ListForms)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/forms/{id}", cfHandlers.GetForm)
			// Public form schema by slug (§06 L240). The embed route is the
			// iframe-friendly variant; /forms/{slug}/embed serves both the
			// canonical schema and the embed use case. A separate
			// /forms/{slug} route would conflict with /forms/{id} in chi's
			// router (both are single-segment params), so the embed route
			// is the canonical public form schema route.
			r.Get("/forms/{slug}/embed", cfHandlers.GetFormEmbed)
			// Write (require auth + permission)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.create")).
				Post("/forms", cfHandlers.CreateForm)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.edit")).
				Patch("/forms/{id}", cfHandlers.UpdateForm)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.delete")).
				Delete("/forms/{id}", cfHandlers.DeleteForm)
			// Ensure form has a backing field group (called by admin UI before adding fields)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.edit")).
				Post("/forms/{id}/ensure-field-group", cfHandlers.EnsureFormGroup)
			// Space-scoped form creation (the builder UI posts here)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.create")).
				Post("/spaces/{spaceId}/forms", cfHandlers.CreateSpaceForm)
			// Submission listing (require auth + permission)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.submissions.view")).
				Get("/forms/{id}/submissions", cfHandlers.ListFormSubmissions)

			// Form submission trigger management (Section 06, BUG-003). The
			// admin form builder UI calls these to configure triggers that
			// fire after a submission is created.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.submissions.view")).
				Get("/forms/{id}/triggers", cfHandlers.ListFormTriggers)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.edit")).
				Post("/forms/{id}/triggers", cfHandlers.CreateFormTrigger)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.edit")).
				Patch("/forms/{id}/triggers/{triggerId}", cfHandlers.UpdateFormTrigger)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.delete")).
				Delete("/forms/{id}/triggers/{triggerId}", cfHandlers.DeleteFormTrigger)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.edit")).
				Post("/forms/{id}/triggers/reorder", cfHandlers.ReorderFormTriggers)

			// Form steps (multi-step forms, Section 06). Steps are owned by a
			// form; viewing requires forms.submissions.view (same as the form
			// detail), mutation requires forms.edit / forms.delete.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.submissions.view")).
				Get("/forms/{id}/steps", cfHandlers.ListFormSteps)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.edit")).
				Post("/forms/{id}/steps", cfHandlers.CreateFormStep)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.edit")).
				Patch("/forms/{id}/steps/{stepId}", cfHandlers.UpdateFormStep)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.delete")).
				Delete("/forms/{id}/steps/{stepId}", cfHandlers.DeleteFormStep)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.edit")).
				Post("/forms/{id}/steps/reorder", cfHandlers.ReorderFormSteps)

			// Admin field-group routes — the same underlying handlers as the
			// /custom-field-groups block above, mounted a second time under
			// /admin per catalog (an admin-facing management surface distinct
			// from the platform-scoped API the SPA consumes at the bare paths).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.view")).
				Get("/admin/field-groups", cfHandlers.ListFieldGroups)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.view")).
				Get("/admin/field-groups/{id}", cfHandlers.GetFieldGroup)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.create")).
				Post("/admin/field-groups", cfHandlers.CreateFieldGroupAdmin)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.edit")).
				Patch("/admin/field-groups/{id}", cfHandlers.UpdateFieldGroup)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.delete")).
				Delete("/admin/field-groups/{id}", cfHandlers.DeleteFieldGroup)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.view")).
				Get("/admin/field-groups/{id}/fields", cfHandlers.ListFieldsByGroup)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.field.create")).
				Post("/admin/field-groups/{id}/fields", cfHandlers.CreateField)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.field.edit")).
				Patch("/admin/field-groups/{id}/fields/{fid}", cfHandlers.UpdateFieldInGroup)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.field.delete")).
				Delete("/admin/field-groups/{id}/fields/{fid}", cfHandlers.DeleteFieldInGroup)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.field.edit")).
				Post("/admin/field-groups/{id}/fields/reorder", cfHandlers.ReorderFields)
			// §06 field-type catalog — the admin create/edit field pickers
			// consume this instead of a hardcoded list (Rule 16).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "custom_fields.group.view")).
				Get("/admin/field-types", cfHandlers.ListFieldTypes)

			// Admin form submission single-item routes — the list already
			// exists at /forms/{id}/submissions above; these add the
			// per-submission GET/PATCH/DELETE the catalog documents under
			// /admin/forms.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.submissions.view")).
				Get("/admin/forms/{id}/submissions/{sub_id}", cfHandlers.GetFormSubmission)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.submissions.edit")).
				Patch("/admin/forms/{id}/submissions/{sub_id}", cfHandlers.UpdateFormSubmission)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.submissions.delete")).
				Delete("/admin/forms/{id}/submissions/{sub_id}", cfHandlers.DeleteFormSubmission)

			// Admin form management (Section 06 L253-261, BUG-008). The bare
			// /forms routes above remain for backward compatibility with the
			// existing admin frontend; these /admin/forms routes are the
			// §06-canonical admin surface. The list-submissions route is
			// mounted here because §06 specifies it under /admin/forms.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.submissions.view")).
				Get("/admin/forms", cfHandlers.ListForms)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.create")).
				Post("/admin/forms", cfHandlers.CreateForm)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.submissions.view")).
				Get("/admin/forms/{id}", cfHandlers.GetForm)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.edit")).
				Patch("/admin/forms/{id}", cfHandlers.UpdateForm)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.delete")).
				Delete("/admin/forms/{id}", cfHandlers.DeleteForm)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forms.submissions.view")).
				Get("/admin/forms/{id}/submissions", cfHandlers.ListFormSubmissions)

			// Space type routes — reads are public (OptionalAuth) so the /spaces
			// directory page can render the type filter chips for guests; writes
			// move under /admin per catalog (management of the type definitions
			// themselves is admin-only).
			r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/space-types", spaceHandlers.ListSpaceTypes)
			r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/space-types/{id}", spaceHandlers.GetSpaceType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.types.create")).
				Get("/admin/space-types", spaceHandlers.ListSpaceTypes)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.types.create")).
				Get("/admin/space-type-categories", spaceHandlers.ListSpaceTypeCategories)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.types.create")).
				Post("/admin/space-types", spaceHandlers.CreateSpaceType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.types.edit")).
				Patch("/admin/space-types/{id}", spaceHandlers.UpdateSpaceType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.types.delete")).
				Delete("/admin/space-types/{id}", spaceHandlers.DeleteSpaceType)

			// Space routes
			// Public space reads use OptionalAuth so guests can browse public
			// spaces (Section 05: "public spaces visible to all"; Guide §16 lists
			// /spaces/* as SSR-public). Mutations and /me/* stay RequireAuth.
			// OptionalPermission lets admins revoke directory.spaces.view from a
			// group to hide /spaces from that group's authed members.
			// Ref: japaconnect-engineering/sections/03-rbac.md (Directory visibility nodes)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), rbac.OptionalPermission(rbacResolver, "directory.spaces.view")).Get("/spaces", spaceHandlers.ListSpaces)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "directory.spaces.view")).Get("/spaces/regions", spaceHandlers.ListDistinctRegions)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "directory.spaces.view")).Get("/spaces/region-options", spaceHandlers.ListPublicRegionOptions)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "directory.spaces.view")).Get("/spaces/subregions", spaceHandlers.ListSubregionsByRegion)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/spaces", spaceHandlers.ListMySpaces)
			// §05 hub-redesign: the caller's pending space invites
			// (notification action surface — accept via POST /spaces/{slug}/join).
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/space-invites", spaceHandlers.ListMySpaceInvites)
			// Invitee-scoped decline — the scoped update enforces ownership.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/me/space-invites/{id}/decline", spaceHandlers.DeclineMySpaceInvite)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/spaces/moderated", spaceHandlers.ListMyModeratedSpaces)
			// BUG-006: /me/spaces/owned — ownership is tracked via
			// space_members.role='owner' (migration 000033), not a spaces
			// column. The ListMyOwnedSpaces handler queries that join.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/spaces/owned", spaceHandlers.ListMyOwnedSpaces)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), spaces.SpaceResolver(spaceService)).
				Get("/spaces/{slug}", spaceHandlers.GetSpace)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.create")).
				Post("/spaces", spaceHandlers.CreateSpace)
			// RequireSpacePermission resolves these nodes per space:
			// spaces.edit → owner or assigned moderator (§05); spaces.delete
			// → owner only. Static-node holders (e.g. platform admins) still
			// pass through the static check.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireSpacePermission(rbacResolver, "spaces.edit")).
				Patch("/spaces/{id}", spaceHandlers.UpdateSpace)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireSpacePermission(rbacResolver, "spaces.delete")).
				Delete("/spaces/{id}", spaceHandlers.DeleteSpace)
			// Space membership (join/leave toggle)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService)).
				Post("/spaces/{slug}/join", spaceHandlers.ToggleSpaceMembership)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService)).
				Get("/spaces/{slug}/members", spaceHandlers.ListMembers)
			// Invite path (§05 joining='invite'): owner/mod/admin adds a member directly.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), rbac.RequireSpacePermission(rbacResolver, "spaces.moderate")).
				Post("/spaces/{slug}/members", spaceHandlers.AddMember)
			// Space tips (§05 addendum): public button state, owner writes, tips ledger.
			// All three are gated by tips.enabled like the rest of §125; the
			// ledger requires auth + space management (catalog: owner full view).
			r.With(features.Gate(featureChecker, "tips.enabled"), auth.OptionalAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "loose")).
				Get("/spaces/{slug}/tip-settings", tipsHandlers.GetSpaceTipSettings)
			r.With(features.Gate(featureChecker, "tips.enabled"), auth.RequireAuth(kr, vkClient.Redis())).
				Patch("/spaces/{slug}/tip-settings", tipsHandlers.UpdateSpaceTipSettings)
			r.With(features.Gate(featureChecker, "tips.enabled"), auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "loose")).
				Get("/spaces/{slug}/tips", tipsHandlers.ListSpaceTips)

			// Space follow/unfollow (Section 31) — M5: rate-limited
			r.With(features.Gate(featureChecker, "feature.follow"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.toggle"), spaces.SpaceResolver(spaceService), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/spaces/{slug}/follow", spaceHandlers.ToggleFollow)
			r.With(features.Gate(featureChecker, "feature.follow"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.toggle"), spaces.SpaceResolver(spaceService), mw.RateLimit(vkClient.Redis(), "moderate")).
				Delete("/spaces/{slug}/follow", spaceHandlers.ToggleFollow)

			// Space mute/unmute (Section 52). BE-3: enforce
			// interactions.mute.manage — the same node that guards user mutes
			// (Section 41 line 176). Mute-status is a read-only check and
			// stays behind RequireAuth only.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), rbac.RequirePermission(rbacResolver, "interactions.mute.manage")).
				Post("/spaces/{slug}/mute", spaceHandlers.MuteSpace)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), rbac.RequirePermission(rbacResolver, "interactions.mute.manage")).
				Delete("/spaces/{slug}/mute", spaceHandlers.UnmuteSpace)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService)).
				Get("/spaces/{slug}/mute-status", spaceHandlers.GetMuteStatus)

			// Space content & pinned posts
			// §42: ScopeMiddleware attaches the caller scope so gated content
			// types are pruned per-caller.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), spaces.SpaceResolver(spaceService)).
				Get("/spaces/{slug}/content", spaceHandlers.ListSpaceContent)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), spaces.SpaceResolver(spaceService)).
				Get("/spaces/{slug}/pinned", spaceHandlers.ListPinned)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), rbac.RequireSpacePermission(rbacResolver, "spaces.moderate")).
				Post("/spaces/{slug}/pinned", spaceHandlers.AddPinned)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), rbac.RequireSpacePermission(rbacResolver, "spaces.moderate")).
				Delete("/spaces/{slug}/pinned/{content_id}", spaceHandlers.RemovePinned)

			// Top contributors + member invites (§05 hub-redesign amendment).
			// Contributors is public like the members roster; invites are a
			// custom-space feature — the handler itself 403s primary spaces
			// and non-member inviters.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService)).
				Get("/spaces/{slug}/contributors", spaceHandlers.ListContributors)
			// Leaders = owners ∪ moderators — one call for the sidebar card
			// (a members list can't resolve role='owner' rows).
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService)).
				Get("/spaces/{slug}/leaders", spaceHandlers.ListLeaders)
			// Rate-limited like the sibling write routes — an invite files a
			// notification to another user, so it's a spam vector without a
			// throttle.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/spaces/{slug}/invites", spaceHandlers.CreateInvite)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), rbac.RequireSpacePermission(rbacResolver, "spaces.moderate")).
				Get("/spaces/{slug}/invites", spaceHandlers.ListInvites)
			// Space-admin revoke — frees the (space, invitee) pair; the
			// space-scoped update can't touch another space's rows.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), rbac.RequireSpacePermission(rbacResolver, "spaces.moderate")).
				Delete("/spaces/{slug}/invites/{id}", spaceHandlers.RevokeInvite)

			// Dedicated leave (catalog: DELETE /spaces/:id/leave), split from
			// the join/leave toggle above.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService)).
				Delete("/spaces/{slug}/leave", spaceHandlers.Leave)
			// catalog: POST /spaces/:id/report — takes a raw ID (like the other
			// report routes), not the slug the rest of this block resolves on.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "form_submission"), mw.WithOperation(mw.OpReport), opBanEnforce, rbac.RequirePermission(rbacResolver, "reports.submit")).Post("/spaces/{id}/report", reportsHandlers.ReportSpace)
			// catalog: GET /spaces/:id/reviews — public reviews for a university/space.
			// Ref: Section 29 (polymorphic reviews), Section 39 (university as space).
			r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/spaces/{id}/reviews", reviewHandlers.ListSpaceReviews)

			// Space rule routes (slug-resolved via SpaceResolver middleware)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService)).
				Get("/spaces/{slug}/rules", spaceHandlers.ListSpaceRules)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), rbac.RequireSpacePermission(rbacResolver, "spaces.moderate")).
				Post("/spaces/{slug}/rules", spaceHandlers.CreateSpaceRule)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), rbac.RequireSpacePermission(rbacResolver, "spaces.moderate")).
				Patch("/spaces/{slug}/rules/{ruleId}", spaceHandlers.UpdateSpaceRule)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), rbac.RequireSpacePermission(rbacResolver, "spaces.moderate")).
				Delete("/spaces/{slug}/rules/{ruleId}", spaceHandlers.DeleteSpaceRule)

			// Space moderator routes (slug-resolved via SpaceResolver middleware).
			// These use RequirePermissionWithInvalidation so the affected
			// user's permission cache is flushed immediately after the mutation.
			// AUDIT-FRESH-NAME-001: consolidated on spaces.moderator.assign
			// (spaces.moderate.assigned removed as a duplicate node).
			// RequireSpacePermission resolves spaces.moderator.assign per-space:
			// the static node covers admins, the space owner (space_members
			// role='owner') qualifies dynamically per Section 05
			// ("creator + admin only"). Moderators cannot delegate.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), rbac.RequireSpacePermission(rbacResolver, "spaces.moderator.assign")).
				Post("/spaces/{slug}/moderators", spaceHandlers.AssignModerator)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), rbac.RequireSpacePermission(rbacResolver, "spaces.moderator.assign")).
				Delete("/spaces/{slug}/moderators/{userId}", spaceHandlers.RemoveModerator)
			// OptionalAuth (§05 hub-redesign amendment): community leadership is
			// public data — the space hub's "Space leaders" card renders it to
			// guests, matching the already-public members roster.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService)).
				Get("/spaces/{slug}/moderators", spaceHandlers.ListModerators)

			// Space parent spaces (many-to-many hierarchy)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), rbac.RequireSpacePermission(rbacResolver, "spaces.edit")).
				Post("/spaces/{slug}/parents", spaceHandlers.AddParentSpace)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService), rbac.RequireSpacePermission(rbacResolver, "spaces.edit")).
				Delete("/spaces/{slug}/parents/{parentId}", spaceHandlers.RemoveParentSpace)
			// OptionalAuth (§05 hub-redesign amendment): the hub's About-card
			// location line resolves parent names for guests too.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), spaces.SpaceResolver(spaceService)).
				Get("/spaces/{slug}/parents", spaceHandlers.ListParentSpaces)

			// Permission preset routes
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/space-permission-presets", spaceHandlers.ListPermissionPresets)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.admin")).
				Put("/space-permission-presets/{name}", spaceHandlers.UpdatePermissionPreset)

			// Content routes (Section 14 — Content Type System)
			// Create (require auth + moderate rate limit + censor check + permission)
			// §42: ScopeMiddleware attaches the caller scope so creating a
			// scoped-away content type is unreachable per-caller.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), mw.RateLimit(vkClient.Redis(), "moderate"), spam.CensorMiddleware(database, vkClient), spam.RequireNotIPBlocked(spam.BlockTypePosting), mw.WithOperation(mw.OpPost), opBanEnforce, rbac.RequirePermission(rbacResolver, "content.create")).
				Post("/content", contentHandlers.CreateContent)
			// Read (require auth for list; single content is public for
			// published items — Section 14 public content SSR).
			// OptionalAuth: guests may list published+public content — the
			// visibility filter restricts anonymous callers (§14 public read).
			// §42: ScopeMiddleware attaches the caller scope so gated content
			// types are filtered/denied for geo-, audience-, and
			// surface-scoped callers, not just globally-disabled flags.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/content", contentHandlers.ListContent)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/content/{slug}", contentHandlers.GetContent)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/post/{content_type}/{slug}", contentHandlers.GetPost)
			// Content types (public — for frontend content type selection)
			// OptionalAuth: static type metadata + guide category labels are
			// public (needed by the guest-facing /guides hub filter — §14).
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/content-types", contentHandlers.ListContentTypes)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/content/visibility-options", contentHandlers.GetVisibilityOptions)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/content/status-options", contentHandlers.GetStatusOptions)
			// Update/Delete (require auth + edit lock + censor check + permission)
			// BUG-001/BUG-002: route gates now use _own/_any scoping; authorship
			// is verified in the handler so non-owners cannot edit/delete others.
			// No EditLockMiddleware here: PATCH carries expected_updated_at,
			// so real concurrent writes already fail cooperatively as
			// stale_write. The Valkey lock added a 90s hard-block against any
			// other principal that merely touched the content (admins, agents,
			// co-editors) — "currently being edited by another user" with no
			// way to wait it out — while adding nothing expected_updated_at
			// doesn't already cover.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spam.CensorMiddleware(database, vkClient), rbac.RequirePermission(rbacResolver, "content.edit_own")).
				Patch("/content/{id}", contentHandlers.UpdateContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.delete_own")).
				Delete("/content/{id}", contentHandlers.DeleteContent)
			// Lifecycle: publish/archive/schedule are status transitions.
			// BUG-003: routes now use the dedicated content.publish and
			// content.schedule nodes; authorship is verified in the handler.
			// §42: ScopeMiddleware attaches the caller scope so gated content
			// types are unreachable per-caller on the publish/schedule/view
			// interaction paths, not just globally disabled.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), rbac.RequireAnyPermission(rbacResolver, "content.publish", "story.verify")).
				Post("/content/{id}/publish", contentHandlers.PublishContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.publish")).
				Post("/content/{id}/archive", contentHandlers.ArchiveContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), rbac.RequireAnyPermission(rbacResolver, "content.schedule", "story.verify")).
				Post("/content/{id}/schedule", contentHandlers.ScheduleContent)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), mw.RateLimit(vkClient.Redis(), "loose")).Post("/content/{id}/view", contentHandlers.RecordContentView)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/content/{id}/share-count", contentHandlers.GetContentShareCount)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "form_submission"), mw.WithOperation(mw.OpReport), opBanEnforce, rbac.RequirePermission(rbacResolver, "reports.submit")).Post("/content/{id}/report", reportsHandlers.ReportContent)
			// Revisions (require auth + permission to view)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.revisions.view")).
				Get("/content/{id}/revisions", contentHandlers.ListRevisions)
			// Pin/Unpin (require auth + content.pin permission)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.pin")).
				Post("/content/{id}/pin", contentHandlers.PinContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.pin")).
				Delete("/content/{id}/pin", contentHandlers.UnpinContent)
			// Reactions (require auth + permission)
			// §42: ScopeMiddleware attaches the caller scope so parent-type
			// flag checks inside the reaction handlers are caller-scoped.
			r.With(features.Gate(featureChecker, "feature.reactions"), auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Group(func(r chi.Router) {
				// E-007: reaction writes are DB writes — throttle per-user like
				// forum votes to stop reaction spam / count manipulation.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.reactions.add"), mw.RateLimit(vkClient.Redis(), "tight")).Post("/content/{id}/reactions", contentHandlers.AddReaction)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.reactions.remove"), mw.RateLimit(vkClient.Redis(), "tight")).Delete("/content/{id}/reactions/{key}", contentHandlers.RemoveReaction)
				// Public read of per-type counts so ReactionRail can show counts
				// to guest visitors; user reactions (active states) remain behind
				// auth at /reactions/me.
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/content/{id}/reactions", contentHandlers.ListReactions)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/content/{id}/reactions/me", contentHandlers.ListUserReactions)
				// "Who reacted" listing for the popover — public read,
				// same visibility gate as the counts endpoint.
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/content/{id}/reactors", contentHandlers.ListReactors)
				// Public read of the enabled reaction-type catalog so guest
				// rails can render the picker; gated by feature.reactions.
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/reaction-types", contentHandlers.ListReactionTypes)
			})
			// Content → series lookup (auth-required). Returns the series_id
			// for a content item so the editor can restore the series selector.
			// §42: series are a blog-extension concept — gated like /series*.
			r.With(features.Gate(featureChecker, "feature.blog"), auth.RequireAuth(kr, vkClient.Redis())).Get("/content/{id}/series", blogHandlers.GetContentSeries)

			// Reaction type routes (admin-configurable emoji set). The public
			// GET lives inside the feature.reactions gate above (E-007
			// follow-up); admin CRUD stays auth-gated here.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.reaction_types.manage")).
				Post("/reaction-types", contentHandlers.CreateReactionType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.reaction_types.manage")).
				Patch("/reaction-types/{key}", contentHandlers.UpdateReactionType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.reaction_types.manage")).
				Delete("/reaction-types/{key}", contentHandlers.DeleteReactionType)

			// Share platform routes (admin-configurable social media sharing)
			// Public read for enabled platforms, admin CRUD for management.
			r.Get("/share-platforms/enabled", contentHandlers.ListEnabledSharePlatforms)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/share-platforms", contentHandlers.ListSharePlatforms)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.share_platforms.manage")).
				Post("/share-platforms", contentHandlers.CreateSharePlatform)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.share_platforms.manage")).
				Patch("/share-platforms/{key}", contentHandlers.UpdateSharePlatform)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.share_platforms.manage")).
				Delete("/share-platforms/{key}", contentHandlers.DeleteSharePlatform)

			// JSON-LD template routes
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/content/jsonld-templates", contentHandlers.ListJSONLDTemplates)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.jsonld.manage")).
				Put("/content/jsonld-templates", contentHandlers.UpsertJSONLDTemplate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.jsonld.manage")).
				Delete("/content/jsonld-templates/{id}", contentHandlers.DeleteJSONLDTemplate)

			// Video import routes (§106).
			videoHandlers.RegisterRoutes(r)
			videoAdminHandlers.RegisterRoutes(r)

			// Page builder block types (Section 16 — Page Builder).
			// Any authenticated user can view the block registry; no
			// special permission required.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/page-builder/block-types", contentHandlers.ListBlockTypes)

			// Renderer routes (Section 15 — Block Editor SSR).
			// When the renderer failed to initialise (bad script path),
			// register a 503 stub so the route is reachable but reports
			// the service is unavailable instead of nil-dereferencing.
			renderHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				errtracking.WriteError(w, http.StatusServiceUnavailable, "renderer_disabled", "Content rendering is temporarily unavailable")
			})
			if rendererHandlers != nil {
				renderHandler = rendererHandlers.Render
			}

			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate")).Post("/content/render", renderHandler)

			// Link preview routes (Section 15 — Link Preview Fetch, BUG-008 RBAC gate)
			// BUG-007: tight rate limit (10 req/min per user) — the endpoint
			// triggers server-side external fetches, so it must be throttled
			// to prevent authenticated abuse (server-side fetch amplification).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "link_preview.fetch"), mw.RateLimit(vkClient.Redis(), "tight")).Get("/link-preview", linkPreviewHandlers.Fetch)

			// Content Bookmarks (Section 14 — Content System API)
			// §42: ScopeMiddleware attaches the caller scope so parent-type
			// flag checks inside bookmark handlers are caller-scoped.
			r.With(features.Gate(featureChecker, "feature.bookmarks"), auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Group(func(r chi.Router) {
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "bookmarks.create")).Post("/content/{id}/bookmark", contentHandlers.AddBookmark)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "bookmarks.create")).Delete("/content/{id}/bookmark", contentHandlers.RemoveBookmark)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/content/{id}/bookmark", contentHandlers.GetBookmarkStatus)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "bookmarks.create")).Patch("/content/{id}/bookmark/folder", contentHandlers.MoveBookmark)
			})

			// Content Tags (Section 14 — Content System API)
			// Listing is public (tags render on public content pages); attach
			// and detach stay auth+permission gated.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/content/{id}/tags", contentHandlers.ListContentTags)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.edit_own")).
				Post("/content/{id}/tags", contentHandlers.AddContentTag)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.edit_own")).
				Delete("/content/{id}/tags/{tagId}", contentHandlers.RemoveContentTag)

			// Generic Featuring (Section 14 — content_featured junction).
			// Generic counterpart of POST/DELETE /blog/featured for any
			// content_type; powers the Featured tabs on /guides, /stories,
			// /forum. Gated by the content.feature node (§03).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.feature")).Post("/content/{id}/feature", contentHandlers.FeatureContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.feature")).Delete("/content/{id}/feature", contentHandlers.UnfeatureContent)

			// Content Shares (Section 14 — Content System API)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), rbac.RequirePermission(rbacResolver, "content.share")).Post("/content/{id}/share", contentHandlers.ShareContent)

			// Related Content (Section 14 — Content System API, pgvector cosine similarity)
			// BUG-FIX: public read so the /blog/[slug] "Related" section renders
			// for guest visitors. The handler only requires a platform.
			// §42: scope attached so related-item pruning is caller-scoped.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/content/{id}/related", contentHandlers.GetRelatedContent)

			// Singular reaction action routes (catalog lines 259-260). The
			// plural /content/{id}/reactions collection routes are registered
			// above; these singular aliases are required by the route catalog
			// for non-admin callers. POST reads reaction_key from the body;
			// DELETE reads key from the query string (no {key} path param).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), rbac.RequirePermission(rbacResolver, "content.reactions.add"), mw.RateLimit(vkClient.Redis(), "tight")).
				Post("/content/{id}/react", contentHandlers.AddReaction)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), rbac.RequirePermission(rbacResolver, "content.reactions.remove"), mw.RateLimit(vkClient.Redis(), "tight")).
				Delete("/content/{id}/react", contentHandlers.RemoveReaction)

			// Content space assignment (catalog line 261). Multi-space read + update
			// with primary_space_id + additional_space_ids.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.edit_own")).
				Get("/content/{id}/spaces", contentHandlers.GetContentSpaces)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.edit_own")).
				Patch("/content/{id}/spaces", contentHandlers.UpdateContentSpaces)

			// Comments (Section 49 — Unified Comment System)
			// §42: ScopeMiddleware attaches the caller scope so comments on a
			// flagged-off content type's parent are scoped away, not just
			// globally gated.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/comments/{id}", commentsHandlers.GetComment)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/content/{id}/comments", commentsHandlers.ListComments)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), spam.CensorMiddleware(database, vkClient), spam.RequireNotIPBlocked(spam.BlockTypePosting), mw.WithOperation(mw.OpComment), opBanEnforce, rbac.RequirePermission(rbacResolver, "comments.create")).Post("/content/{id}/comments", commentsHandlers.CreateComment)
			// No EditLockMiddleware on owner comment edit/delete — the same
			// false "another user" blocks hit sole authors here; concurrent
			// edits resolve last-write-wins, ownership-checked in the handler.
			// Own-vs-any resolved in the handler (RequireAuth only) so a
			// moderator with comments.edit_any is not blocked by an edit_own
			// middleware gate — same pattern as DeleteComment (BUG-003 class).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), spam.CensorMiddleware(database, vkClient)).Patch("/comments/{id}", commentsHandlers.UpdateComment)
			// BUG-003: own-vs-any resolved in the handler (RequireAuth only) so a
			// moderator with comments.delete_any is not blocked by a delete_own
			// middleware gate, and a plain member cannot delete another's comment.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/comments/{id}", commentsHandlers.DeleteComment)
			// E-007: comment votes are DB writes — same per-user throttle as
			// forum votes to prevent vote-score manipulation spam.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comments.vote"), mw.RateLimit(vkClient.Redis(), "tight")).Post("/comments/{id}/vote", commentsHandlers.VoteComment)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comments.vote"), mw.RateLimit(vkClient.Redis(), "tight")).Delete("/comments/{id}/vote", commentsHandlers.RemoveVote)
			// Contents-level votes — the VoteRail surface on the unified
			// thread page. Same middleware stack as comment votes
			// (RequireAuth + comments.vote + tight rate limit); /content/{id}
			// PATCH/DELETE registered above are different methods/paths and
			// do not conflict.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comments.vote"), mw.RateLimit(vkClient.Redis(), "tight")).Post("/content/{id}/vote", commentsHandlers.VoteContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comments.vote"), mw.RateLimit(vkClient.Redis(), "tight")).Delete("/content/{id}/vote", commentsHandlers.RemoveContentVote)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "form_submission"), mw.WithOperation(mw.OpReport), opBanEnforce, rbac.RequirePermission(rbacResolver, "reports.submit")).Post("/comments/{id}/report", reportsHandlers.ReportComment)
			// Section 49 — optional reply view tracking (Section 08 parity
			// with /forum/replies/{id}/view): guests 204 without a record.
			// §42: scope attached so gated-parent comments accrue no views.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).
				Post("/comments/{id}/view", commentsHandlers.RecordCommentView)
			// Batch counterpart — the frontend flushes all rendered comment
			// views in one call (Guide §4.3 N+1 fix).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).
				Post("/comments/views", commentsHandlers.RecordCommentViews)
			// BL-003: pin/unpin route is RequireAuth only; the handler resolves
			// moderator (comments.pin) vs content-author at request time so a
			// content author who doesn't hold comments.pin can still pin comments
			// on their own content (Section 49).
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Post("/comments/{id}/pin", commentsHandlers.PinComment)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Delete("/comments/{id}/pin", commentsHandlers.UnpinComment)

			// Follow System routes (Section 31 — Follow System)
			// M5: rate-limit all follow mutation routes to prevent follow spam.
			r.With(features.Gate(featureChecker, "feature.follow")).Group(func(r chi.Router) {
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.toggle"), mw.RateLimit(vkClient.Redis(), "moderate")).Post("/follows", followHandlers.ToggleFollow)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.toggle"), mw.RateLimit(vkClient.Redis(), "moderate")).Delete("/follows", followHandlers.ToggleFollow)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.view")).Get("/me/following", followHandlers.ListMyFollowing)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.view")).Get("/me/followers", followHandlers.ListMyFollowers)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.view")).Get("/me/followed-tags", followHandlers.ListMyFollowedTags)
				// Follower/following lists are public per Section 31 — the
				// handlers degrade is_following to false for anonymous callers.
				// §19/§50 amendment: when the owner restricts profile_visibility,
				// these lists are profile surfaces and follow the same gate —
				// §31's "public" holds only while the profile itself is public.
				// Rows are additionally filtered per-member: a public profile's
				// list still elides members/followers-only accounts from
				// unauthorised viewers (same rule as the user directory).
				// follow-status and mutual remain RequireAuth: both are
				// caller-scoped and meaningless for guests.
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), requireVisibleProfileUser(usersService, "user_id")).Get("/users/{user_id}/followers", followHandlers.GetFollowers)
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), requireVisibleProfileUser(usersService, "user_id")).Get("/users/{user_id}/following", followHandlers.GetFollowing)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.view")).Get("/users/{user_id}/mutual/{other_user_id}", followHandlers.CheckMutual)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.view")).Get("/users/{user_id}/follow-status", followHandlers.GetFollowStatus)
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/spaces/{space_id}/followers", followHandlers.GetFollowers)
			})

			// Section 126 — ActivityPub Federation (ADR-138). Member opt-in +
			// admin management; the public AP surface itself is at root.
			// /api/v1/federation/webfinger + nodeinfo/2.1 exist as proxy
			// targets for the apex SvelteKit well-known endpoints.
			r.With(features.Gate(featureChecker, "feature.federation")).Group(func(r chi.Router) {
				r.With(mcp.PublicCORS, mw.RateLimit(vkClient.Redis(), "loose")).Get("/federation/webfinger", federationHandlers.GetWebfinger)
				r.With(mcp.PublicCORS, mw.RateLimit(vkClient.Redis(), "loose")).Get("/federation/nodeinfo/2.1", federationHandlers.GetNodeInfo)

				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use")).Get("/me/federation", federationHandlers.GetMyFederation)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use"), mw.RateLimit(vkClient.Redis(), "tight")).Post("/me/federation", federationHandlers.EnableMyFederation)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use"), mw.RateLimit(vkClient.Redis(), "tight")).Delete("/me/federation", federationHandlers.DisableMyFederation)
				// §126 M2: pending remote-Follow resolution for manually_approves_followers
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use")).Get("/me/federation/follow-requests", federationHandlers.ListFollowRequests)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use"), mw.RateLimit(vkClient.Redis(), "tight")).Post("/me/federation/follow-requests/{remote_actor_id}/accept", federationHandlers.AcceptFollowRequest)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use"), mw.RateLimit(vkClient.Redis(), "tight")).Post("/me/federation/follow-requests/{remote_actor_id}/reject", federationHandlers.RejectFollowRequest)
				// §126 M3a: member key rotation (cooldown-gated service-side)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use"), mw.RateLimit(vkClient.Redis(), "tight")).Post("/me/federation/rotate-key", federationHandlers.RotateMyFederationKey)

				// §126 M5 — consume-side surface: outbound remote follows,
				// the remote timeline, and outbound account migration.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use"), mw.RateLimit(vkClient.Redis(), "tight")).Post("/me/federation/following", federationHandlers.FollowRemote)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use")).Get("/me/federation/following", federationHandlers.ListOutboundFollowing)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use"), mw.RateLimit(vkClient.Redis(), "tight")).Delete("/me/federation/following/{remote_actor_id}", federationHandlers.UnfollowRemote)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use")).Get("/me/federation/timeline", federationHandlers.RemoteTimeline)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use"), mw.RateLimit(vkClient.Redis(), "tight")).Get("/me/federation/search", federationHandlers.RemoteTagSearch)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use")).Get("/me/federation/tag-subscriptions", federationHandlers.ListTagSubscriptions)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use"), mw.RateLimit(vkClient.Redis(), "tight")).Post("/me/federation/tag-subscriptions", federationHandlers.SubscribeTag)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use"), mw.RateLimit(vkClient.Redis(), "tight")).Delete("/me/federation/tag-subscriptions/{id}", federationHandlers.UnsubscribeTag)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.use"), mw.RateLimit(vkClient.Redis(), "tight")).Post("/me/federation/move", federationHandlers.RequestMove)

				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.actors.view")).Get("/admin/federation/actors", federationHandlers.ListActors)
				// §126 M3a: admin rotation for incident response — bypasses the cooldown
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.actors.manage"), mw.RateLimit(vkClient.Redis(), "tight")).Post("/admin/federation/actors/{id}/rotate-key", federationHandlers.RotateActorKey)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.actors.view")).Get("/admin/federation/stats", federationHandlers.GetStats)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.instances.manage")).Get("/admin/federation/instances", federationHandlers.ListBlocks)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.instances.manage")).Post("/admin/federation/instances", federationHandlers.CreateBlock)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.instances.manage")).Delete("/admin/federation/instances/{id}", federationHandlers.DeleteBlock)
				// §126 M3 — relay subscriptions (FEP-ae0c) + space Group actors.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.instances.manage")).Get("/admin/federation/relays", federationHandlers.ListRelays)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.instances.manage")).Post("/admin/federation/relays", federationHandlers.CreateRelay)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.instances.manage")).Delete("/admin/federation/relays/{id}", federationHandlers.DeleteRelay)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.actors.view")).Get("/admin/federation/groups", federationHandlers.ListGroups)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.actors.manage")).Post("/admin/federation/groups", federationHandlers.CreateGroup)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "federation.actors.manage")).Delete("/admin/federation/groups/{id}", federationHandlers.DeleteGroup)
			})

			// Section 127 — AT Protocol mini-PDS (ADR-139). Member opt-in; the
			// ops surface lives under /control/atproto, the public PDS at root.
			r.With(features.Gate(featureChecker, "feature.atproto")).Group(func(r chi.Router) {
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "atproto.use")).Get("/me/atproto", atprotoHandlers.GetMyAccount)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "atproto.use"), mw.RateLimit(vkClient.Redis(), "tight")).Post("/me/atproto", atprotoHandlers.EnableMyAccount)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "atproto.use"), mw.RateLimit(vkClient.Redis(), "tight")).Delete("/me/atproto", atprotoHandlers.DisableMyAccount)
				// §127 A6-3/A6-4: repo export + app-password management
				// (the bootstrap path for external-client sessions —
				// members mint app passwords under JapaConnect auth).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "atproto.use")).Get("/me/atproto/export", atprotoHandlers.ExportMyRepo)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "atproto.use")).Get("/me/atproto/app-passwords", atprotoHandlers.ListMyAppPasswords)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "atproto.use"), mw.RateLimit(vkClient.Redis(), "tight")).Post("/me/atproto/app-passwords", atprotoHandlers.CreateMyAppPassword)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "atproto.use"), mw.RateLimit(vkClient.Redis(), "tight")).Delete("/me/atproto/app-passwords/{id}", atprotoHandlers.DeleteMyAppPassword)
				// §127 A6-5: OAuth grant management — the member's view +
				// delete surface for external OAuth client sessions.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "atproto.use")).Get("/me/atproto/oauth-sessions", atprotoHandlers.HandleListOAuthSessions)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "atproto.use"), mw.RateLimit(vkClient.Redis(), "tight")).Delete("/me/atproto/oauth-sessions", atprotoHandlers.HandleRevokeOAuthSession)
			})

			// User Blocks (Section 41 — user-facing, non-admin)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "interactions.block.manage"), mw.RateLimit(vkClient.Redis(), "moderate")).Post("/users/{user_id}/block", interactionsHandlers.BlockUser)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "interactions.block.manage"), mw.RateLimit(vkClient.Redis(), "moderate")).Delete("/users/{user_id}/block", interactionsHandlers.UnblockUser)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "loose")).Get("/users/{user_id}/block-status", interactionsHandlers.GetUserBlockStatus)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/blocked-users", interactionsHandlers.ListBlocked)

			// User Mutes (Section 52)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "interactions.mute.manage")).Post("/users/{user_id}/mute", interactionsHandlers.MuteUser)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "interactions.mute.manage")).Delete("/users/{user_id}/mute", interactionsHandlers.UnmuteUser)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/users/{user_id}/mute-status", interactionsHandlers.GetUserMuteStatus)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "form_submission"), mw.WithOperation(mw.OpReport), opBanEnforce, rbac.RequirePermission(rbacResolver, "reports.submit")).Post("/users/{id}/report", reportsHandlers.ReportUser)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/muted-users", interactionsHandlers.ListMutedUsers)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/muted-spaces", interactionsHandlers.ListMutedSpaces)

			// Form drafts — reusable save-progress API (readiness, tour, sop…)
			// /me/form-drafts because /me/drafts + /me/drafts/{id} are the
			// catalog's content-draft routes (composer autosave).
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/form-drafts", draftsHandlers.ListDrafts)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/form-drafts/{kind}", draftsHandlers.GetDraft)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Put("/me/form-drafts/{kind}", draftsHandlers.PutDraft)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/me/form-drafts/{kind}", draftsHandlers.DeleteDraft)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/form-drafts/{kind}/{key}", draftsHandlers.GetDraft)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Put("/me/form-drafts/{kind}/{key}", draftsHandlers.PutDraft)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/me/form-drafts/{kind}/{key}", draftsHandlers.DeleteDraft)

			// Notification System routes (Section 35 — Notification System)
			r.With(features.Gate(featureChecker, "feature.notifications")).Group(func(r chi.Router) {
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/notifications", notificationHandlers.ListNotifications)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/notifications/unread-count", notificationHandlers.GetUnreadCount)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/me/notifications/{id}/read", notificationHandlers.MarkAsRead)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/me/notifications/read-all", notificationHandlers.MarkAllAsRead)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/me/notifications/{id}", notificationHandlers.DeleteNotification)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/notification-preferences", notificationHandlers.GetPreferences)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Patch("/me/notification-preferences", notificationHandlers.UpdatePreferences)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Patch("/me/notification-preferences/{type}", notificationHandlers.UpdatePreference)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/notification-types", notificationHandlers.ListNotificationTypes)

				// Push Subscription routes (public VAPID key, authenticated subscribe/unsubscribe)
				// catalog: GET /me/push-tokens, POST /me/push-tokens, DELETE /me/push-tokens/:id
				r.Get("/push/vapid-key", notificationHandlers.HandleGetVAPIDKey)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/push-tokens", notificationHandlers.HandleListPushTokens)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/me/push-tokens", notificationHandlers.HandlePushSubscribe)
				// BUG-005: catalog route is DELETE /me/push-tokens/:id (path-param id).
				// The {id} variant is registered below (Task 28 me-additions block) and
				// uses HandlePushUnsubscribeByID. This body-endpoint variant is kept for
				// backward compatibility with older clients that key by endpoint.
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/me/push-tokens", notificationHandlers.HandlePushUnsubscribe)
			})

			// Feed routes (Section 32 — Activity Feed / Timeline)
			r.Get("/feed/card-style", feedHandlers.GetCardStyle)           // public — no auth required
			r.Get("/feed/context", feedHandlers.GetFeedContext)            // public — returns resolved VisitorContext
			r.Get("/feed/journey-options", feedHandlers.GetJourneyOptions) // public — option lists for guest onboarding
			r.Post("/feed/context", feedHandlers.SetFeedContext)           // public — set guest journey context cookie
			// §42: ScopeMiddleware attaches the caller scope so feed item
			// filtering evaluates scoped flag visibility per request.
			feedScope := features.ScopeMiddleware(featureChecker)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), feedScope).Get("/explore", feedHandlers.GetExploreFeed)     // public — OptionalAuth so member scopes resolve (catalog: /explore)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), feedScope).Get("/feed", feedHandlers.GetPrimaryFeed)         // catalog: /feed (primary timeline)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), feedScope).Get("/feed/for-you", feedHandlers.GetForYouFeed)  // catalog: /feed/for-you (personalized ranked)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), feedScope).Get("/feed/roadmap", feedHandlers.GetRoadmapFeed) // catalog: /feed/roadmap (readiness roadmap)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), feedScope).Get("/feed/space/{space_id}", feedHandlers.GetSpaceFeed)
			// catalog: GET /spaces/:id/feed — same handler, param name matches (space_id).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), feedScope).Get("/spaces/{space_id}/feed", feedHandlers.GetSpaceFeed)
			// Public per Section 32:12 (profile timeline audience = "Anyone"), but
			// gated so a banned/suspended/deleted user's timeline 404s like the rest
			// of their profile (governing decision: "the whole profile 404s for
			// non-active users"). The feed route's param is {user_id}, not {id}.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), requireVisibleProfileUser(usersService, "user_id"), feedScope).Get("/feed/profile/{user_id}", feedHandlers.GetProfileFeed)

			// Trending & Discovery routes (Phase 28)
			// Public trending endpoints (no auth required)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/trending/content", trendingHandlers.GetTrendingContent)
			r.Get("/trending/tags", trendingHandlers.GetTrendingTags)
			// Catalog alias: /tags/trending
			r.Get("/tags/trending", trendingHandlers.GetTrendingTags)
			r.Get("/trending/spaces", trendingHandlers.GetTrendingSpaces)
			r.Get("/trending/users", trendingHandlers.GetTrendingUsers)

			// Auth-required suggestion endpoints
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/suggestions/users", trendingHandlers.GetSuggestedUsers)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/suggestions/spaces", trendingHandlers.GetSuggestedSpaces)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/suggestions/tags", trendingHandlers.GetSuggestedTags)

			// Recommendation engine (ADR-064a) — public, works for guests and
			// authenticated users. Uses VisitorContext for geo-aware ranking.
			// §42: scope attached so content pruning is caller-scoped.
			r.With(features.ScopeMiddleware(featureChecker)).
				Get("/recommendations", recommendationsHandlers.GetRecommendations)

			// Next-Action Suggestions (§122, ADR-132) — public, guests + members.
			r.With(features.Gate(featureChecker, "next_actions.enabled")).Group(func(r chi.Router) {
				r.Get("/next-actions", nextActionsHandlers.GetSuggestions)
				r.Post("/next-actions/{id}/dismiss", nextActionsHandlers.Dismiss)
				r.Post("/next-actions/{id}/complete", nextActionsHandlers.Complete)
				r.Post("/next-actions/{id}/track", nextActionsHandlers.Track)
			})
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "next_actions.enabled")).
				Get("/me/next-actions", nextActionsHandlers.GetSuggestions)

			// Geo routes (Phase 30 — Geo IP; catalog: Sections 05, 37)
			// Public: returns geo data for the current request IP (resolved by middleware)
			// /geo/me fires once per SSR navigation on published/wiki/home pages,
			// so the tight 10/min tier 429s normal browsing — moderate (60/min)
			// still bounds abuse without breaking fast navigation.
			r.With(mw.RateLimit(vkClient.Redis(), "moderate")).Get("/geo/me", geoHandlers.HandleGeoMe)
			r.Get("/geo/detect", geoHandlers.HandleGeoDetect)
			// Admin: resolve an arbitrary IP address
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "geo.lookup")).
				Get("/geo/lookup", geoHandlers.HandleGeoLookup)
			// Geo hierarchy (public — read-views over seeded country/state/city spaces)
			r.Get("/geo/countries", geoHandlers.HandleListCountries)
			r.Get("/geo/countries/{code}/states", geoHandlers.HandleListStates)
			r.Get("/geo/states/{id}/cities", geoHandlers.HandleListCities)
			// Public currency reference (Section 58, ADR-065) — name/symbol
			// lookup for anonymous surfaces (jobs, universities, wiki, tools).
			// Intentionally outside the feature.wallet gate.
			r.Get("/currencies", walletHandlers.ListPublicCurrencies)
			// Authenticated users can add a missing city to the geo catalog for
			// location settings. It is intentionally quota-free.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/geo/states/{id}/cities", geoHandlers.CreateCity)

			// Universities (Section 39 — read-view over University-type spaces)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/universities", universitiesHandlers.ListUniversities)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/universities/{slug}", universitiesHandlers.GetUniversity)
			// Section 39 line 152: comparison matrix link redirects to the
			// /compare/universities picker with this university pre-selected.
			r.Get("/universities/{slug}/compare", universitiesHandlers.CompareUniversities)
			// Section 39: institutional course offerings — Programs tab + the
			// public offering detail page at /universities/{slug}/courses/{offeringSlug}.
			r.Get("/universities/{slug}/courses", universityCourseHandlers.ListUniversityCourses)
			r.Get("/universities/{slug}/courses/{offeringSlug}", universityCourseHandlers.GetUniversityCourse)

			// University admin CRUD (P5.6 — Task 11, catalog paths)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).
				Get("/admin/universities", universitiesHandlers.ListUniversitiesAdmin)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).
				Post("/admin/universities", universitiesHandlers.CreateUniversity)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).
				Patch("/admin/universities/{id}", universitiesHandlers.UpdateUniversity)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).
				Delete("/admin/universities/{id}", universitiesHandlers.DeleteUniversity)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).
				Post("/admin/universities/{id}/verify", universitiesHandlers.VerifyUniversity)
			// Audit U-1: unverify, status change, and CSV bulk-import routes
			// called by the admin frontend were missing (404). Wired here so the
			// admin panel's Unverify / Change Status / CSV Import buttons work.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).
				Delete("/admin/universities/{id}/verify", universitiesHandlers.UnverifyUniversity)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).
				Patch("/admin/universities/{id}/status", universitiesHandlers.UpdateUniversityStatus)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).
				Post("/admin/universities/bulk-import", universitiesHandlers.BulkImportUniversities)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).
				Delete("/admin/universities/{id}/intel-overrides", universitiesHandlers.ReleaseIntelOverrides)

			// University course catalog + offerings admin CRUD (Section 39).
			// Distinct from /admin/academy/* (Japa Academy creator tracks,
			// ADR-063): these manage institutional degree programs and are
			// gated by the universities.course_catalog/offering.* nodes.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "universities.course_catalog.list")).
				Get("/admin/course-catalog", universityCourseHandlers.AdminListCatalog)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "universities.course_catalog.create")).
				Post("/admin/course-catalog", universityCourseHandlers.AdminCreateCatalog)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "universities.course_catalog.view")).
				Get("/admin/course-catalog/{id}", universityCourseHandlers.AdminGetCatalog)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "universities.course_catalog.update")).
				Patch("/admin/course-catalog/{id}", universityCourseHandlers.AdminUpdateCatalog)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "universities.course_catalog.delete"), rbac.RequireForceDelete(rbacResolver)).
				Delete("/admin/course-catalog/{id}", universityCourseHandlers.AdminDeleteCatalog)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "universities.course_offering.list")).
				Get("/admin/course-offerings", universityCourseHandlers.AdminListOfferings)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "universities.course_offering.create")).
				Post("/admin/course-offerings", universityCourseHandlers.AdminCreateOffering)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "universities.course_offering.update")).
				Post("/admin/course-offerings/bulk", universityCourseHandlers.AdminBulkOfferings)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "universities.course_offering.view")).
				Get("/admin/course-offerings/{id}", universityCourseHandlers.AdminGetOffering)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "universities.course_offering.update")).
				Patch("/admin/course-offerings/{id}", universityCourseHandlers.AdminUpdateOffering)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "universities.course_offering.update")).
				Delete("/admin/course-offerings/{id}/intel-overrides", universityCourseHandlers.ReleaseOfferingIntelOverrides)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "universities.course_offering.delete"), rbac.RequireForceDelete(rbacResolver)).
				Delete("/admin/course-offerings/{id}", universityCourseHandlers.AdminDeleteOffering)

			// WebSocket + DM routes (Section 10 — Real-Time WebSockets)
			wsHub := websocket.NewHub()
			controlHandlers.SetWSHub(wsHub)
			// BUG-002: wire the WS hub into the notification service so new
			// notifications are pushed to clients in real time. Ref: §35 L88.
			notificationService.SetWSHub(wsHubWSAdapter{hub: wsHub})
			// PubSub bridge for multi-instance WebSocket scaling.
			wsBridge := websocket.NewPubSubBridge(vkClient.Redis(), wsHub)
			wsHub.SetPubSub(wsBridge)

			// PGX-002: use a signal-aware context so the bridge stops on
			// SIGINT/SIGTERM instead of running forever on context.Background().
			wsCtx, wsCancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			// Register the cancel func with the shutdown closers so a graceful
			// Shutdown() (not triggered by a signal) also stops the bridge
			// goroutine and releases the signal handler. Previously the cancel
			// func was discarded, leaking the goroutine + signal handler on
			// non-signal shutdown.
			closers = append(closers, wsCancel)

			go wsBridge.Start(wsCtx)

			wsService := websocket.NewService(database, wsHub)
			wsDMStore := websocket.NewDMStore(gen.New(database.Reader), gen.New(database.Writer))
			wsDMService := websocket.NewDMService(wsDMStore, wsHub)
			// BLK-004: route the DM-request "block" action through the full
			// §41 side-effect path (follows + counts + caches), not just the
			// bare user_blocks insert.
			wsDMService.SetBlockApplier(interactionsService)
			wsDMService.AsynqClient = asynqClient
			wsDMService.SetValkeyClient(vkClient)
			wsDMService.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in live DM broadcasts
			// Wire DM store into mentorship service for auto-opening DM
			// threads when a mentorship connection is accepted (§102, ADR-110).
			mentorshipService.SetDMCreator(wsDMStore)
			// Same seam on the unified bookings pipeline — a mentorship-kind
			// booking accept (000824) auto-opens the provider↔booker thread.
			serviceDirService.SetDMCreator(wsDMStore)
			// Wire DM service into mutual aid handlers so HandleRespond can
			// open a DM thread with the post author (§85, ADR-093). An adapter
			// converts websocket.ConversationResult to mutualaid.dmConversationResult.
			mutualAidHandlers.SetDMInitiator(&mutualAidDMAdapter{dm: wsDMService})
			wsHandlers := websocket.NewHandlers(wsService, wsDMService, wsHub, vkClient, kr)
			wsHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} in DM bodies
			wsHandlers.SetSpamPipeline(spamPipeline)
			wsHandlers.SetSessionChecker(func(userID string) bool {
				var uid pgtype.UUID
				if err := uid.Scan(userID); err != nil {
					return false
				}

				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()

				q := gen.New(database.Reader)
				// Check 1: active ban or suspension via user_moderation_actions.
				if _, err := q.GetUserBanExpiration(ctx, uid); err == nil {
					return false
				}
				// Check 2: user status. Covers GDPR erasure (status='deleted')
				// and direct admin suspension (status='suspended') that may not
				// have a corresponding user_moderation_actions row. Only
				// status='active' keeps the connection live.
				user, err := q.GetUserByID(ctx,

					uid,
				)
				if err != nil || user.Status != "active" {
					return false
				}

				return true
			})

			// WebSocket transport routes are NOT gated by feature.dm: the
			// notification system (Section 35) delivers `notification` events
			// over the same socket, so disabling DM must not break realtime
			// notifications, presence, or feed updates. DM-specific routes
			// below stay behind the flag.
			// WebSocket — tight rate limit on upgrade to prevent abuse
			// (10 connections per minute per IP, per ADR-022).
			r.With(mw.RateLimit(vkClient.Redis(), "tight")).Get("/ws", wsHandlers.HandleWebSocket)
			// /auth/ws-ticket: any authenticated user needs a WebSocket
			// ticket for real-time notifications — not just DM users. The
			// previous dm.view gate caused 403 for users without DM
			// permission, breaking notification delivery on the Academy app.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/auth/ws-ticket", wsHandlers.GetWSTicket)
			// SEC-W-015: step-up verification mints a scoped token required
			// by sensitive mutations (withdrawals, payout-method creation).
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/auth/step-up", authHandlers.StepUp)
			// SEC-W-015b: self-serve KYC submission — feeds the admin review queue.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/me/kyc", authHandlers.SubmitKYC)

			// WebSocket + DM routes — gated by feature.dm (Section 10)
			r.With(features.Gate(featureChecker, "feature.dm")).Group(func(r chi.Router) {
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "dm.view")).Get("/ws/online", wsHandlers.GetOnlineUsers)

				// Direct Messaging — dm.view enforced on all read routes (BUG-016).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "dm.view")).Get("/dm/conversations", wsHandlers.ListConversations)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "dm.request")).Post("/dm/conversations", wsHandlers.InitiateConversation)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "dm.view")).Get("/dm/conversations/{id}/messages", wsHandlers.ListMessages)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.WithOperation(mw.OpMessage), opBanEnforce, rbac.RequirePermission(rbacResolver, "dm.send")).Post("/dm/conversations/{id}/messages", wsHandlers.SendMessage)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "dm.send")).Patch("/dm/conversations/{id}/messages/{mid}", wsHandlers.EditMessage)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "dm.delete")).Delete("/dm/conversations/{id}/messages/{mid}", wsHandlers.DeleteMessage)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "dm.view")).Post("/dm/conversations/{id}/read", wsHandlers.MarkAsRead)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "form_submission"), mw.WithOperation(mw.OpReport), opBanEnforce, rbac.RequirePermission(rbacResolver, "reports.submit")).Post("/dm/conversations/{id}/messages/{mid}/report", reportsHandlers.ReportDMMessage)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "dm.view")).Get("/dm/requests", wsHandlers.ListMessageRequests)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "dm.view")).Post("/dm/requests/{id}/accept", wsHandlers.AcceptMessageRequest)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "dm.view")).Post("/dm/requests/{id}/decline", wsHandlers.DeclineMessageRequest)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "dm.view")).Post("/dm/requests/{id}/block", wsHandlers.BlockMessageRequest)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "dm.view")).Get("/dm/privacy", wsHandlers.GetDMPrivacy)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "dm.manage_privacy")).Put("/dm/privacy", wsHandlers.UpdateDMPrivacy)
			})

			// Media routes (Section 34 — Media System)
			mediaHandlers.AsynqClient = asynqClient
			mediaService.SetAsynqClient(asynqClient)

			// Media serving endpoint (no auth required for serving files)
			r.Get("/media/serve/{bucket}/*", mediaHandlers.ServeMedia)
			// Remote image proxy — public per api-routes-catalog (external
			// favicons/logos that block cross-origin embeds); SSRF-guarded and
			// Valkey-cached. Per-IP "loose" rate limit still prevents the
			// endpoint being used as an anonymous fetch oracle while allowing
			// the burst of favicon requests a directory page load requires.
			r.With(mw.RateLimit(vkClient.Redis(), "loose")).Get("/media/proxy", mediaHandlers.ProxyRemoteMedia)

			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.upload")).Post("/media/upload", mediaHandlers.InitiateUpload)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/media/confirm/{id}", mediaHandlers.ConfirmUpload)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.library.view_own")).Get("/media/{id}", mediaHandlers.GetMedia)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.edit_own")).Patch("/media/{id}", mediaHandlers.UpdateMetadata)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.delete_own")).Delete("/media/{id}", mediaHandlers.DeleteMedia)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.view_all")).Get("/media", mediaHandlers.ListMedia)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.library.view_own")).Get("/me/media", mediaHandlers.ListMyMedia)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.delete_own")).Post("/media/bulk-delete", mediaHandlers.BulkDelete)

			// Media quarantine admin routes — review queue for virus scan false positives
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.quarantine.manage")).
				Get("/admin/media/quarantined", mediaHandlers.ListQuarantined)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.quarantine.manage")).
				Post("/admin/media/{id}/approve", mediaHandlers.ApproveQuarantined)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.quarantine.manage")).
				Post("/admin/media/{id}/reject", mediaHandlers.RejectQuarantined)

			// Admin media listing and deletion (P5.6 — Task 9)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.view_all")).
				Get("/admin/media", mediaHandlers.ListMedia)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.delete_any"), rbac.RequireForceDelete(rbacResolver)).
				Delete("/admin/media/{id}", mediaHandlers.AdminDeleteMedia)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.edit_any")).
				Patch("/admin/media/{id}", mediaHandlers.AdminUpdateMetadata)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.quarantine.manage")).
				Post("/admin/media/{id}/status", mediaHandlers.AdminUpdateMediaStatus)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.upload")).
				Post("/admin/media/upload", mediaHandlers.AdminUpload)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.edit_any")).
				Post("/admin/media/reoptimize", mediaHandlers.AdminReoptimize)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.edit_any")).
				Post("/admin/media/reconcile-missing", mediaHandlers.AdminReconcileMissing)

			// Stock photo routes (Section 34 — Stock Photo Integration).
			// Openverse is available with media.stock.search; the other three
			// providers additionally require media.stock.providers (enforced in-handler).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.stock.search")).
				Get("/stock/providers", stockHandlers.ListProviders)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.stock.search")).
				Get("/stock/search", stockHandlers.Search)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.stock.search")).
				Get("/stock/photo/{provider}/{id}", stockHandlers.GetPhoto)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.stock.import")).
				Post("/stock/import", stockHandlers.ImportPhoto)

			// Stock photo admin routes — provider config management.
			// Gated by the dedicated media.stock.admin node (not media.edit_any)
			// so that managing provider API keys is decoupled from media edit rights.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.stock.admin")).
				Get("/admin/stock/providers", stockHandlers.AdminListProviders)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "media.stock.admin")).
				Patch("/admin/stock/providers/{name}", stockHandlers.AdminPatchProvider)

			// Forum Q&A / Solved routes — gated by feature.forum (Section 08)
			forumService := forum.NewService(database)
			forumService.SetSettings(settingsService)
			forumService.SetRBAC(rbacResolver)
			forumService.SetFolderResolver(defaultFolderResolver)
			forumService.SetPermCacheInvalidator(&forumPermCacheInvalidator{vk: vkClient.Redis()})
			forumService.SetWebhookEmitter(&forumWebhookEmitter{svc: webhookService})
			// Wire webhook event fan-out into the remaining spec-mandated services
			// (Section 12). Each emitter is nil-safe (no-op when unset).
			contentService.SetWebhookEmitter(webhookService)
			reviewService.SetWebhookEmitter(webhookService)
			paymentService.SetWebhookEmitter(webhookService)
			orgService.SetWebhookEmitter(webhookService)
			verificationService.SetWebhooks(webhookService)
			usersService.SetWebhookEmitter(webhookService)
			spaceService.SetWebhookEmitter(webhookService)
			forumService.SetSpaceBroadcaster(&forumSpaceBroadcaster{hub: wsHub})
			// BUG-009/010: wire Valkey for distributed JSON-LD cache and
			// view-count counters with periodic flush. Ref: valkey-keys-catalog.md.
			forumService.SetValkey(vkClient.Redis())
			// BUG-011/012: wire Asynq client for activity feed fan-out
			// (content:fan_out_to_feeds) and Meilisearch indexing
			// (search:index_entity). Ref: Section 11, 12, 32.
			forumService.SetAsynqClient(asynqClient)
			// BUG-013: wire notification dispatcher for reply-to-author
			// notifications. Ref: Section 35.
			forumService.SetNotificationDispatcher(commentNotificationAdapter{svc: notificationService})
			forumService.SetActivityEmitter(walletService) // ADR-136: reaction.negative / forum.solution_marked
			// §08 forum agent tools: wired here because forumService only
			// exists inside the API route group. Handlers read deps lazily.
			agentDeps.Forum = &agentForumAdapter{svc: forumService}
			forumHandlers := forum.NewHandlers(forumService, contentService)
			// BUG-001: wire per-category user site-activity into the AI context
			// builder (ADR-025). The adapter is created here because forumService
			// is only available inside the API route group.
			aiHandlers.SetUserContextProvider(newUserContextAdapter(
				walletService,
				academyStore,
				mentorshipService,
				forumService,
				referralService,
				gen.New(database.Reader),
			))
			// Backing contents row for forum threads: enables reporting,
			// related content, and content-type integrations (BUG-004).
			forumHandlers.SetContentStore(contentService)
			// Wire the persona action dispatcher (ADR-077 §5, BUG-010) now that
			// the forum service is created. The dispatcher routes approved
			// persona actions to the existing action endpoints (comments,
			// follows, content reactions/bookmarks, forum, customfields).
			participationService.SetDispatcher(&personaActionDispatcher{
				comments: commentsService,
				follows:  followService,
				content:  contentService,
				forum:    forumService,
				cf:       cfService,
				enqueuer: taskEnqueuer,
			})
			// Wire mention notification dispatch for forum threads and replies
			// (Section 15 / ADR-029). Fire-and-forget per Rule 8.
			forumHandlers.SetMentionNotifier(commentNotificationAdapter{svc: notificationService})
			// Wire erased-mention redaction for GDPR/ADR-029 compliance.
			forumHandlers.SetMentionCheckers(mentionCheckers)
			// Wire RAG indexer so forum threads are embedded into
			// content_embeddings (§69/ADR-069 BUG-001 fix).
			forumHandlers.SetRAGIndexer(ragService)
			// BUG-002 (rag-audit): inject the settings reader so the forum
			// handler can resolve i18n.default_language for RAG indexing
			// instead of hardcoding "en".
			forumHandlers.SetSettings(settingsService)
			forumHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {{...}} literals in thread/reply titles+bodies
			// §12 stale-index fix: wire Asynq so thread/tag CRUD enqueues
			// search:index_entity tasks.
			forumHandlers.SetAsynqClient(asynqClient)
			// §88 question_approval_required: the forum service checks each
			// new reply's parent thread for AMA question_approval_required and
			// holds non-host questions for host approval.
			forumService.SetAMAQuestionHandler(amaService)

			r.With(features.Gate(featureChecker, "feature.forum")).Group(func(r chi.Router) {
				// Thread routes — abuse controls mirror content.create (tight
				// 10/min + censor + posting IP block + operation ban).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight"), spam.CensorMiddleware(database, vkClient), spam.RequireNotIPBlocked(spam.BlockTypePosting), mw.WithOperation(mw.OpDiscussion), opBanEnforce, rbac.RequirePermission(rbacResolver, "forum.thread.create")).Post("/thread", forumHandlers.CreateThread)
				r.Get("/thread", forumHandlers.ListThreads)
				// Section 88 — AMA routes registered BEFORE /forum/{slug} to
				// avoid being shadowed by the wildcard route (chi matches in
				// registration order). Feature-gated via forum.ama.enabled (ADR-096).
				r.With(features.Gate(featureChecker, "forum.ama.enabled")).Group(func(r chi.Router) {
					r.Get("/thread/ama", amaHandlers.HandleList)
					r.Get("/thread/ama/{id}", amaHandlers.HandleGet)
					// AMA sessions are discussion content: tag OpDiscussion so
					// operation-ban enforcement covers AMA creation alongside
					// POST /thread.
					r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.WithOperation(mw.OpDiscussion), opBanEnforce, rbac.RequirePermission(rbacResolver, "forum.ama.create")).
						Post("/thread/ama", amaHandlers.HandleCreate)
					// Close (empty body or {"closed":true}) or edit title/body.
					// Host (author) OR forum.ama.moderate. The service resolves
					// authorship so the host can edit/close without holding the
					// moderator grant (§88 "host or moderator").
					r.With(auth.RequireAuth(kr, vkClient.Redis())).
						Patch("/thread/ama/{id}", amaHandlers.HandlePatch)
					// §88 question_approval_required: host or forum.ama.moderate
					// may approve a pending question.
					r.With(auth.RequireAuth(kr, vkClient.Redis())).
						Post("/thread/ama/{id}/questions/{replyId}/approve", amaHandlers.HandleApproveQuestion)
				})
				r.Get("/thread/{slug}", forumHandlers.GetThread)
				// BUG-014: edit/delete rely on service-level canModerateThread checks
				// (author, space moderator, or _any node) rather than a single *_own
				// permission in the route guard. RequireAuth only, like solve/unsolve.
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Patch("/thread/{id}", forumHandlers.UpdateThread)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Delete("/thread/{id}", forumHandlers.DeleteThread)
				// BUG-016: the solve and unsolve routes both use RequireAuth only
				// (not RequirePermission) so the OP — a regular member without the
				// forum.thread.solve grant — can solve/unsolve their own thread. The
				// service enforces author/space-moderator/permission-holder scope.
				// Ref: Section 08 "OP or moderator".
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Post("/thread/{id}/solve", forumHandlers.SolveThread)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Delete("/thread/{id}/solve", forumHandlers.UnsolveThread)

				// Reply routes — abuse controls mirror content.create (tight
				// 10/min + censor + posting IP block + operation ban).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight"), spam.CensorMiddleware(database, vkClient), spam.RequireNotIPBlocked(spam.BlockTypePosting), mw.WithOperation(mw.OpComment), opBanEnforce, rbac.RequirePermission(rbacResolver, "forum.reply.create")).Post("/thread/{id}/replies", forumHandlers.CreateReply)
				r.Get("/thread/{id}/replies", forumHandlers.ListReplies)
				// BUG-014: reply edit/delete rely on service-level canModerateReply
				// (author or _any node). RequireAuth only so moderators with the
				// _any node are not blocked by the *_own route guard.
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Patch("/thread/replies/{id}", forumHandlers.UpdateReply)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Delete("/thread/replies/{id}", forumHandlers.DeleteReply)
				r.Post("/thread/replies/{id}/view", forumHandlers.RecordReplyView)
				// Section 51: forum replies are reportable via the same
				// content_reports pipeline (entity_type 'forum_reply').
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "form_submission"), mw.WithOperation(mw.OpReport), opBanEnforce, rbac.RequirePermission(rbacResolver, "reports.submit")).Post("/thread/replies/{id}/report", reportsHandlers.ReportForumReply)

				// Vote routes — URL-param (catalog). Votes, poll votes, and
				// bookmarks are cheap spam/abuse vectors, so they carry the
				// tight bucket (10/min) plus the posting IP block.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight"), spam.RequireNotIPBlocked(spam.BlockTypePosting), rbac.RequirePermission(rbacResolver, "forum.vote")).Post("/thread/{id}/vote", forumHandlers.VoteOnThread)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight"), spam.RequireNotIPBlocked(spam.BlockTypePosting), rbac.RequirePermission(rbacResolver, "forum.vote")).Delete("/thread/{id}/vote", forumHandlers.RemoveThreadVote)

				// Poll routes
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight"), spam.RequireNotIPBlocked(spam.BlockTypePosting), rbac.RequirePermission(rbacResolver, "forum.poll.vote")).Post("/thread/polls/{id}/vote", forumHandlers.VotePoll)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight"), spam.RequireNotIPBlocked(spam.BlockTypePosting), rbac.RequirePermission(rbacResolver, "forum.poll.vote")).Post("/poll-options/{id}/vote", forumHandlers.VotePollOption)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight"), spam.RequireNotIPBlocked(spam.BlockTypePosting), rbac.RequirePermission(rbacResolver, "forum.poll.vote")).Delete("/poll-options/{id}/vote", forumHandlers.RetractPollVoteHandler)
				r.Get("/thread/polls/{id}", forumHandlers.GetPoll)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight"), spam.CensorMiddleware(database, vkClient), spam.RequireNotIPBlocked(spam.BlockTypePosting), rbac.RequirePermission(rbacResolver, "forum.poll.create")).
					Post("/thread/{id}/poll", forumHandlers.CreatePoll)

				// Tag routes
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forum.tag.create")).
					Post("/thread/tags", forumHandlers.CreateTag)
				r.Get("/thread/tags", forumHandlers.ListTags)
				r.Get("/thread/tags/{slug}", forumHandlers.GetTagBySlug)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forum.tag.edit")).
					Patch("/thread/tags/{id}", forumHandlers.UpdateTag)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forum.tag.moderate")).
					Delete("/thread/tags/{id}", forumHandlers.DeleteTag)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forum.tag.assign")).Post("/thread/{id}/tags", forumHandlers.AddThreadTagsBulk)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forum.tag.assign")).
					Post("/thread/{id}/tags/{tagId}", forumHandlers.AddThreadTag)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "forum.tag.assign")).
					Delete("/thread/{id}/tags/{tagId}", forumHandlers.RemoveThreadTag)
				r.Get("/thread/{id}/tags", forumHandlers.ListThreadTags)

				// Bookmark routes — votes/bookmarks share the tight bucket plus
				// the posting IP block (cheap abuse vectors).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight"), spam.RequireNotIPBlocked(spam.BlockTypePosting), rbac.RequirePermission(rbacResolver, "forum.bookmark.manage")).Post("/thread/bookmarks", forumHandlers.AddBookmark)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/thread/bookmarks", forumHandlers.ListBookmarks)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight"), spam.RequireNotIPBlocked(spam.BlockTypePosting), rbac.RequirePermission(rbacResolver, "forum.bookmark.manage")).Delete("/thread/bookmarks/{id}", forumHandlers.RemoveBookmark)
			})

			// Blog Extension routes — gated by feature.blog (Section 24)
			r.With(features.Gate(featureChecker, "feature.blog")).Group(func(r chi.Router) {
				// Base post CRUD — blog posts are content rows (content_type=
				// blog_post). BUG-001/BUG-012: use Section 24 granular blog.*
				// permission nodes (blog.create, blog.edit_own) instead of the
				// generic content.* nodes. The edit-window check in the content
				// service enforces own-vs-any scoping for blog.edit_own; admin
				// "edit any" is covered by PATCH /admin/blog/{id} (blog.review.manage).
				r.Get("/blog", blogHandlers.ListPosts)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate"), spam.CensorMiddleware(database, vkClient), mw.WithOperation(mw.OpBlog), opBanEnforce, rbac.RequirePermission(rbacResolver, "blog.create")).
					Post("/blog", blogHandlers.CreatePost)
				r.Get("/blog/{slug}", blogHandlers.GetPost)
				// No EditLockMiddleware: blog PATCH honours expected_updated_at
				// (stale_write) — the Valkey lock only added false "another user"
				// blocks for sole-author edits. DELETE keeps it (no token).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), spam.CensorMiddleware(database, vkClient), rbac.RequirePermission(rbacResolver, "blog.edit_own")).
					Patch("/blog/{id}", blogHandlers.UpdatePost)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.edit_own")).
					Delete("/blog/{id}", blogHandlers.DeletePost)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.create")).
					Post("/blog/{id}/submit-for-review", blogHandlers.SubmitForReview)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.feature")).
					Post("/blog/{id}/feature", blogHandlers.FeaturePostByID)

				// Series routes — top-level namespace: a series is cross-type
				// (any content_type may belong, §14), so it lives at /series,
				// not under /blog. RBAC nodes stay blog.series.*.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.series.create")).
					Post("/series", blogHandlers.CreateSeries)
				r.Get("/series", blogHandlers.ListSeries)
				r.Get("/series/{slug}", blogHandlers.GetSeries)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.series.edit")).
					Patch("/series/{id}", blogHandlers.UpdateSeries)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.series.delete"), rbac.RequireForceDelete(rbacResolver)).
					Delete("/series/{id}", blogHandlers.DeleteSeries)

				// Series post routes
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.series.edit")).
					Post("/series/{id}/posts", blogHandlers.AddPostToSeries)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.series.edit")).
					Delete("/series/{id}/posts/{postId}", blogHandlers.RemovePostFromSeries)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.series.edit")).
					Patch("/series/{id}/posts/reorder", blogHandlers.ReorderSeriesPosts)
				// List posts in a series (public — server-side fetched by frontend)
				// §42: scope attached so cross-type member posts are pruned per-caller.
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/series/{id}/posts", blogHandlers.ListSeriesPosts)

				// Review routes (admin workflow — keep auth-required)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.review.create")).
					Post("/blog/reviews", blogHandlers.CreateReview)
					// BUG-006: GET /blog/reviews returns ListPendingReviewSummaries
				// (post title/slug/author/excerpt for in-review posts). Without
				// blog.review.manage any authenticated user could read draft
				// metadata of other users' submissions.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.review.manage")).
					Get("/blog/reviews", blogHandlers.ListReviews)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.review.manage")).
					Patch("/blog/reviews/{id}", blogHandlers.UpdateReview)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.review.manage")).
					Delete("/blog/reviews/{id}", blogHandlers.DeleteReview)

				// Featured routes
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.feature")).
					Post("/blog/featured", blogHandlers.FeaturePost)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.feature")).
					Delete("/blog/featured/{contentId}", blogHandlers.UnfeaturePost)
				r.Get("/blog/featured", blogHandlers.ListFeatured)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.feature")).
					Patch("/blog/featured/reorder", blogHandlers.ReorderFeatured)

				// RSS feed (public — no auth required)
				r.Get("/blog/feed.xml", blogHandlers.GetRSSFeed)
			})

			// Universal Ratings & Reviews routes — gated by feature.ratings_reviews (Section 29).
			// Create + flag carry the content.create abuse stack (tight
			// 10/min + censor + posting IP block + operation ban).
			r.With(features.Gate(featureChecker, "feature.ratings_reviews")).Group(func(r chi.Router) {
				// catalog: /reviews/:entity_type/:entity_id[/aggregate]; bare /reviews
				// (reviewer-scoped list) kept as a documented extra. The bare
				// /reviews route is NOT marked [public] in the catalog (it
				// allows reviewer-scoped enumeration), so it requires auth.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight"), spam.CensorMiddleware(database, vkClient), spam.RequireNotIPBlocked(spam.BlockTypePosting), mw.WithOperation(mw.OpPost), opBanEnforce, rbac.RequirePermission(rbacResolver, "reviews.create")).Post("/reviews/{entity_type}/{entity_id}", reviewHandlers.CreateReview)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/reviews", reviewHandlers.ListReviews)
				r.Get("/reviews/{entity_type}/{entity_id}", reviewHandlers.ListReviews)
				r.Get("/reviews/{entity_type}/{entity_id}/aggregate", reviewHandlers.GetAggregate)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/reviews/{id}", reviewHandlers.GetReview)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "reviews.edit_own")).Patch("/reviews/{id}", reviewHandlers.UpdateReview)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "reviews.delete_own")).Delete("/reviews/{id}", reviewHandlers.DeleteReview)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate"), spam.CensorMiddleware(database, vkClient), spam.RequireNotIPBlocked(spam.BlockTypePosting), mw.WithOperation(mw.OpPost), opBanEnforce, rbac.RequirePermission(rbacResolver, "reviews.flag")).Post("/reviews/{id}/flag", reviewHandlers.FlagReview)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "reviews.moderate")).Patch("/admin/reviews/{id}", reviewHandlers.ModerateReview)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "reviews.moderate")).Delete("/admin/reviews/{id}", reviewHandlers.HardDeleteReview)
			})

			// Japa Comparison Engine (JCE) routes — gated by feature.comparison + feature.jce (Section 30)
			r.With(features.Gate(featureChecker, "feature.comparison"), features.Gate(featureChecker, "feature.jce")).Group(func(r chi.Router) {
				// JCE comparison type routes
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/jce/comparison-types", comparisonHandlers.ListComparisonTypes)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.type.create")).
					Post("/jce/comparison-types", comparisonHandlers.CreateComparisonType)
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/jce/comparison-types/{slug}", comparisonHandlers.GetComparisonType)
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/jce/comparison-types/{id}/fields", comparisonHandlers.GetComparisonTypeFields)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.type.edit")).
					Patch("/jce/comparison-types/{id}", comparisonHandlers.UpdateComparisonType)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.type.delete")).
					Delete("/jce/comparison-types/{id}", comparisonHandlers.DeleteComparisonType)

				// JCE comparison type access
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.type.access.manage")).
					Put("/jce/comparison-types/{id}/access", comparisonHandlers.SetComparisonTypeAccess)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.type.access.manage")).
					Get("/jce/comparison-types/{id}/access", comparisonHandlers.ListComparisonTypeAccess)

				// JCE comparison CRUD
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/jce/comparisons", comparisonHandlers.ListJCEComparisons)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.edit_any")).
					Get("/jce/comparisons/admin", comparisonHandlers.ListJCEComparisonsAdmin)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.create")).
					Post("/jce/comparisons", comparisonHandlers.CreateJCEComparison)
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/jce/comparisons/{idOrSlug}", comparisonHandlers.GetJCEComparison)
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/jce/comparisons/{id}/matrix", comparisonHandlers.GetJCEComparisonMatrix)
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/jce/comparisons/{idOrSlug}/page", comparisonHandlers.GetJCEComparisonPage)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "comparison.edit_own", "comparison.edit_any")).
					Patch("/jce/comparisons/{id}", comparisonHandlers.UpdateJCEComparison)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "comparison.delete_own", "comparison.delete_any"), rbac.RequireForceDelete(rbacResolver)).
					Delete("/jce/comparisons/{id}", comparisonHandlers.DeleteJCEComparison)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "comparison.edit_own", "comparison.edit_any")).
					Post("/jce/comparisons/{id}/promote", comparisonHandlers.PromoteJCEComparison)

				// JCE dimension types and auto-dimensions
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/jce/comparisons/dimension-types", comparisonHandlers.GetDimensionTypes)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.create")).
					Post("/jce/comparisons/auto-dimensions", comparisonHandlers.AutoGenerateDimensions)

				// JCE entity resolver routes for item picker / item_ref resolution.
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/jce/entities/{type}", comparisonHandlers.SearchJCEEntities)
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/jce/entities/{type}/{id}", comparisonHandlers.ResolveJCEEntity)

				// Guest selection token for anonymous item picking.
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).Post("/jce/selections", comparisonHandlers.CreateSelectionToken)

				// Guest token quick comparison creation
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.create")).
					Post("/jce/comparisons/from-token", comparisonHandlers.CreateJCEComparisonFromToken)

				// JCE item, dimension, and value routes
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.item.manage")).
					Post("/jce/comparisons/{id}/items", comparisonHandlers.CreateComparisonItem)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.item.manage")).
					Post("/jce/comparisons/{id}/items/reorder", comparisonHandlers.ReorderComparisonItems)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.item.manage")).
					Patch("/jce/comparisons/items/{id}", comparisonHandlers.UpdateComparisonItem)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.item.manage")).
					Delete("/jce/comparisons/items/{id}", comparisonHandlers.DeleteComparisonItem)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.item.manage")).
					Patch("/jce/comparisons/{id}/items/{itemId}", comparisonHandlers.UpdateComparisonItem)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.item.manage")).
					Delete("/jce/comparisons/{id}/items/{itemId}", comparisonHandlers.DeleteComparisonItem)

				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.dimension.manage")).
					Post("/jce/comparisons/{id}/dimensions", comparisonHandlers.CreateComparisonDimension)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.dimension.manage")).
					Patch("/jce/comparisons/dimensions/{id}", comparisonHandlers.UpdateComparisonDimension)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.dimension.manage")).
					Delete("/jce/comparisons/dimensions/{id}", comparisonHandlers.DeleteComparisonDimension)

				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comparison.value.manage")).
					Put("/jce/comparisons/dimensions/{id}/values", comparisonHandlers.UpsertComparisonValues)

				// JCE Sub-spec 4: data sources
				r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.jce.data_sources"), rbac.RequirePermission(rbacResolver, "jce.data_source.view")).
					Get("/jce/data-sources", jceHandlers.HandleListDataSources)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.jce.data_sources"), rbac.RequirePermission(rbacResolver, "jce.data_source.manage")).
					Post("/jce/data-sources", jceHandlers.HandleCreateDataSource)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.jce.data_sources"), rbac.RequirePermission(rbacResolver, "jce.data_source.view")).
					Get("/jce/data-sources/{id}", jceHandlers.HandleGetDataSource)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.jce.data_sources"), rbac.RequirePermission(rbacResolver, "jce.data_source.manage")).
					Patch("/jce/data-sources/{id}", jceHandlers.HandleUpdateDataSource)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.jce.data_sources"), rbac.RequirePermission(rbacResolver, "jce.data_source.manage")).
					Delete("/jce/data-sources/{id}", jceHandlers.HandleDeleteDataSource)

				// JCE Sub-spec 4: freshness, refresh, and ingestion jobs.
				// Freshness and ingestion-job listing enforce per-comparison
				// access inside the service (canViewJCEComparison); the routes
				// themselves only require auth.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.jce.refresh")).
					Get("/jce/comparisons/{id}/freshness", jceHandlers.HandleGetFreshness)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.jce.refresh"), rbac.RequirePermission(rbacResolver, "jce.refresh.trigger")).
					Post("/jce/comparisons/{id}/refresh", jceHandlers.HandleRefreshComparison)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.jce.refresh")).
					Get("/jce/comparisons/{id}/ingestion-jobs", jceHandlers.HandleListIngestionJobs)
			})

			// Organization routes (Section 07 — Organization Profiles & Claim Ownership)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "organizations.create")).Post("/organizations", orgHandlers.CreateOrganization)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "directory.organizations.view")).Get("/organizations", orgHandlers.ListPublicOrganizations)
			r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/organizations/meta", orgHandlers.GetOrganizationMeta)
			r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/organizations/{slug}", orgHandlers.GetPublicOrganization)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "organizations.edit_own")).Patch("/organizations/{id}", orgHandlers.UpdateOrganization)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "organizations.delete_own")).Delete("/organizations/{id}", orgHandlers.DeleteOrganization)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService)).Get("/organizations/{id}/members", orgHandlers.ListPublicMembers)
			// §42: ScopeMiddleware attaches the caller scope so gated content
			// types are pruned from the public org Posts tab per-caller.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), requireActiveOrgByID(orgService)).Get("/organizations/{id}/content", contentHandlers.ListByOrganization)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService)).Get("/organizations/{id}/analytics", orgHandlers.GetOrganizationAnalytics)
			if umamiProxy := umami.NewProxy(); umamiProxy.Enabled() {
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.analytics.view")).Get("/analytics/umami/*", umamiProxy.ServeHTTP)
			}
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService)).Get("/organizations/{id}/media", mediaHandlers.ListByOrganization)
			// Organization deal submissions (§55) — org member-role gated inside the handler.
			// These are product-deal submissions, so they follow feature.products.deals
			// rather than service_coupons.enabled (which gates service-listing coupons).
			r.With(features.Gate(featureChecker, "feature.products.deals"), auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/organizations/{id}/deals", couponHandlers.SubmitOrgDeal)
			r.With(features.Gate(featureChecker, "feature.products.deals"), auth.RequireAuth(kr, vkClient.Redis())).
				Get("/organizations/{id}/deals", couponHandlers.ListOrgDeals)
			// Org-owned service coupons (Services Marketplace) — member-role gated inside the handler.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/organizations/{id}/coupons", couponHandlers.ListOrgCoupons)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/organizations/{id}/coupons", couponHandlers.CreateOrgCoupon)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Patch("/organizations/{id}/coupons/{cid}", couponHandlers.UpdateOrgCoupon)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/organizations/{id}/coupons/{cid}", couponHandlers.DeleteOrgCoupon)
			// Org follow/unfollow (Section 31 — universal polymorphic follow) — M5: rate-limited
			r.With(features.Gate(featureChecker, "feature.follow"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.toggle"), mw.RateLimit(vkClient.Redis(), "moderate")).Post("/organizations/{id}/follow", orgHandlers.ToggleFollow)
			r.With(features.Gate(featureChecker, "feature.follow"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.toggle"), mw.RateLimit(vkClient.Redis(), "moderate")).Delete("/organizations/{id}/follow", orgHandlers.ToggleFollow)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "organizations.members.manage")).Post("/organizations/{id}/members", orgHandlers.AddMember)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "organizations.members.manage")).Delete("/organizations/{id}/members/{userId}", orgHandlers.RemoveMember)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "organizations.members.manage")).Patch("/organizations/{id}/members/{userId}", orgHandlers.UpdateMemberRole)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "organizations.invite")).Post("/organizations/{id}/invitations", orgHandlers.InviteMember)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/organizations/{id}/invitations", orgHandlers.ListInvitations)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "organizations.invite")).Delete("/organizations/{id}/invitations/{invitationId}", orgHandlers.RevokeInvitation)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "organizations.invite")).Post("/organizations/invitations/{token}/accept", orgHandlers.AcceptInvitation)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "organizations.claim")).Post("/claim-ownership", orgHandlers.ClaimOwnership)
			// Claimant-scoped claim list — the only way a claimant can
			// discover their claim IDs for GET/DELETE /claim-ownership/{id}.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "organizations.claim")).Get("/me/claim-ownership", orgHandlers.ListMyClaims)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).Get("/claim-ownership", orgHandlers.ListClaims)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "organizations.claim")).Get("/claim-ownership/{id}", orgHandlers.GetClaim)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "organizations.claim")).Delete("/claim-ownership/{id}", orgHandlers.WithdrawClaim)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).Patch("/claim-ownership/{id}", orgHandlers.ReviewClaim)

			// Verification requests (Section 07 — Verification Requests).
			// Requester-scoped list — the only way a requester can discover
			// their request IDs for GET/DELETE /verification-requests/{id}.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "verification.request")).Post("/verification-requests", verificationHandlers.SubmitRequest)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "verification.request")).Get("/me/verification-requests", verificationHandlers.ListMyRequests)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "verification.request")).Get("/verification-requests/{id}", verificationHandlers.GetRequest)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "verification.request")).Delete("/verification-requests/{id}", verificationHandlers.WithdrawRequest)
			// Public badge-type vocabulary — frontends fetch it (Rule 16).
			r.Get("/verification-requests/types", verificationHandlers.ListTypes)
			// Org-scoped pending lookup — lets owner/admin members detect a
			// pending request filed by ANOTHER admin before paying a fee.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "verification.request")).Get("/organizations/{id}/verification-request", verificationHandlers.GetOrgPendingRequest)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "verification.request")).Get("/spaces/{id}/verification-request", verificationHandlers.GetSpacePendingRequest)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).Get("/admin/verification-requests", verificationHandlers.AdminListRequests)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).Get("/admin/verification-requests/{id}/submission", adminHandlers.GetVerificationRequestSubmission)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).Patch("/admin/verification-requests/{id}", verificationHandlers.ReviewRequest)

			// verification_types taxonomy CRUD (001013) — managed badge types
			// + custom badge artwork per scope.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "verification.types.manage")).Get("/admin/verification-types", verificationHandlers.AdminListTypes)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "verification.types.manage")).Post("/admin/verification-types", verificationHandlers.AdminCreateType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "verification.types.manage")).Patch("/admin/verification-types/{id}", verificationHandlers.AdminUpdateType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "verification.types.manage")).Delete("/admin/verification-types/{id}", verificationHandlers.AdminDeleteType)

			// Payment Core routes (Section 17 — Payment Core)
			// Payment initiation — idempotency middleware prevents duplicate charges
			// when clients retry a failed POST. See AUDIT-BE-004 / Rule 9.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.create"),
				mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
				Post("/payments/intent", paymentHandlers.InitiatePayment)
			// Payment webhook routes — tighter rate limit for provider callbacks.
			r.With(mw.RateLimit(vkClient.Redis(), "webhook")).Post("/payments/webhook/paystack", paymentHandlers.HandlePaystackWebhook)
			r.With(mw.RateLimit(vkClient.Redis(), "webhook")).Post("/payments/webhook/stripe", paymentHandlers.HandleStripeWebhook)
			r.With(mw.RateLimit(vkClient.Redis(), "webhook")).Post("/payments/webhook/nowpayments", paymentHandlers.HandleNOWPaymentsWebhook)
			// NOWPayments payout IPN — signed outbound-payout status callbacks
			// (§58, SEC-W-008).
			r.With(mw.RateLimit(vkClient.Redis(), "webhook")).Post("/payments/webhook/nowpayments/payout", walletHandlers.HandleNOWPaymentsPayoutWebhook)
			// Payment listing and details (catalog: /me/payments)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/payments", paymentHandlers.ListPayments)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/payments/{id}", paymentHandlers.GetPayment)
			// Admin payment routes (Section 17 — Admin Payment Routes).
			// Gated by payments.refund (admin-only permission).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.refund")).
				Get("/admin/payments", paymentHandlers.ListAdminPayments)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.refund")).
				Get("/admin/payments/{id}", paymentHandlers.GetAdminPayment)
			// Refunds — idempotency middleware prevents duplicate refund processing. See AUDIT-BE-004 / Rule 9.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.refund"),
				mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
				Post("/payments/{id}/refund", paymentHandlers.RefundPayment)
			// Subscriptions — idempotency middleware prevents duplicate subscription creation/cancellation.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.subscriptions.manage"),
				mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
				Post("/subscriptions", paymentHandlers.CreateSubscription)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/subscriptions", paymentHandlers.ListSubscriptions)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/subscription", paymentHandlers.GetActiveSubscription)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
				Post("/me/subscription/cancel", paymentHandlers.CancelMySubscription)
			// Discount codes — admin-only per catalog (/admin/discount-codes).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.discount_codes.manage")).
				Post("/admin/discount-codes", paymentHandlers.CreateDiscountCode)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.discount_codes.manage")).
				Get("/admin/discount-codes", paymentHandlers.ListDiscountCodes)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/payments/discount-codes/validate", paymentHandlers.ValidateDiscountCode)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.discount_codes.manage")).
				Delete("/admin/discount-codes/{id}", paymentHandlers.DeleteDiscountCode)
			// NOTE (P5): PATCH /admin/discount-codes/:id and GET .../usage
			// deferred — no UpdateDiscountCode or usage-tracking service method exists.

			// Pricing and payment providers (public — catalog: /pricing/plans, /payment-providers)
			r.Get("/pricing/plans", paymentHandlers.ListPricingPlans)
			r.Get("/payment-providers", paymentHandlers.ListPaymentProviders)

			// Admin: Subscription Plans CRUD (catalog: /admin/plans).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.plans.manage")).
				Get("/admin/plans", paymentHandlers.ListAdminPlans)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.plans.manage")).
				Post("/admin/plans", paymentHandlers.CreateAdminPlan)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.plans.manage")).
				Patch("/admin/plans/{id}", paymentHandlers.UpdateAdminPlan)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.plans.manage")).
				Delete("/admin/plans/{id}", paymentHandlers.DeleteAdminPlan)

			// Admin: Subscription Plan ↔ Track management (migration 000273).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.plans.manage")).
				Get("/admin/plans/{id}/tracks", paymentHandlers.AdminListPlanTracks)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.plans.manage")).
				Put("/admin/plans/{id}/tracks", paymentHandlers.AdminSetPlanTracks)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.plans.manage")).
				Post("/admin/plans/{id}/tracks/{trackId}", paymentHandlers.AdminAddTrackToPlan)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.plans.manage")).
				Delete("/admin/plans/{id}/tracks/{trackId}", paymentHandlers.AdminRemoveTrackFromPlan)

			// Public: list tracks included in a plan (catalog: /pricing/plans/{slug}/tracks).
			r.Get("/pricing/plans/{slug}/tracks", paymentHandlers.PublicListPlanTracks)

			// Points (reputation) read routes — gated by feature.points
			// (PTS-010). These are engagement surfaces, not commerce, so they
			// work even when feature.wallet is off: users accrue points from
			// activity and must be able to see their own balance/ledger.
			r.With(features.Gate(featureChecker, "feature.points")).Group(func(r chi.Router) {
				// Balance and ledger (catalog: /me/wallet)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.points.balance")).
					Get("/me/wallet", walletHandlers.GetBalance)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.points.balance")).
					Get("/me/wallet/points", walletHandlers.GetPointsBalance)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.points.balance")).
					Get("/me/wallet/credits", walletHandlers.GetCreditsBalance)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.points.balance")).
					Get("/me/wallet/ledger", walletHandlers.GetLedger)
				// Activity events — §128.9: with feature.stablecoin_wallet
				// on this is the unified feed (onchain mirror + bonus
				// ledger, credits-denominated); off → legacy points feed.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.points.balance")).
					Get("/me/wallet/activity", func(w http.ResponseWriter, req *http.Request) {
						if featureChecker.IsEnabled(req.Context(), "feature.stablecoin_wallet") {
							stablecoinHandlers.ListActivity(w, req)
							return
						}
						walletHandlers.GetActivityEvents(w, req)
					})
					// Member-facing, read-only wallet limits (catalog: /me/wallet/settings).
				// Reuses wallet.points.balance — anyone who can view their balance can view them.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.points.balance")).
					Get("/me/wallet/settings", walletHandlers.GetMemberSettings)
			})

			// Wallet & Credits routes — gated by feature.wallet (Section 28)
			r.With(features.Gate(featureChecker, "feature.wallet")).Group(func(r chi.Router) {
				// Settings (admin)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.settings.manage")).
					Get("/admin/wallet/settings", walletHandlers.GetSettings)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.settings.manage")).
					Put("/admin/wallet/settings", walletHandlers.UpdateSettings)
				// Activity rules (admin)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.rules.manage")).
					Get("/admin/wallet/activity-keys", walletHandlers.HandleListEmittedActivityKeys)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.rules.manage")).
					Get("/admin/wallet/rules", walletHandlers.ListRules)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.rules.manage")).
					Post("/admin/wallet/rules", walletHandlers.CreateOrUpdateRule)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.rules.manage")).
					Patch("/admin/wallet/rules/{id}", walletHandlers.UpdateRule)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.rules.manage")).
					Patch("/admin/wallet/rules/{id}/toggle", walletHandlers.ToggleRule)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.rules.manage")).
					Delete("/admin/wallet/rules/{id}", walletHandlers.DeleteRule)
				// Admin adjustments — idempotency middleware prevents duplicate
				// adjustments on client retry (Rule 9, BUG-W-006).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.adjust"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Post("/admin/wallet/adjust", walletHandlers.AdminAdjust)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.adjust")).
					Get("/admin/wallet/user/{userId}/balance", walletHandlers.AdminGetUserBalance)
				// Per-user ledger + compensating reversals (e.g. undoing an
				// erroneous spam.detected penalty — ADR-136). Reversal is
				// idempotent per entry via reverse:{entryId}.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.adjust")).
					Get("/admin/wallet/user/{userId}/ledger", walletHandlers.AdminGetUserLedger)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.adjust"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Post("/admin/wallet/entries/{entryId}/reverse", walletHandlers.AdminReverseEntry)
				// Credits refunds are monetary writes — dedicated
				// permission node so reputation corrections and money
				// movement can be scoped independently (audit-logged).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.credits_refund"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Post("/admin/wallet/credits/{entryId}/refund", walletHandlers.AdminRefundCreditEntry)

				// Credit Currency System (Section 58, ADR-065)
				// Public: currencies + credit packs + purchase
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Get("/wallet/currencies", walletHandlers.ListCurrencies)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Get("/wallet/credit-packs", walletHandlers.ListCreditPacks)
				// Purchase credits — idempotency middleware prevents duplicate
				// payment rows / double-charges when clients retry a failed POST.
				// See AUDIT-BE-004 / Rule 9 (SET NX EX on financial endpoints).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.credits.purchase"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Post("/wallet/purchase-credits", walletHandlers.PurchaseCredits)

				// Withdrawal routes (Section 58 Credit Withdrawal amendment).
				// Gated by feature.withdraw so operators can disable the entire
				// withdrawal surface without disabling the wallet.
				r.With(features.Gate(featureChecker, "feature.withdraw")).Group(func(r chi.Router) {
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.withdraw")).
						Post("/wallet/withdraw/calculate", walletHandlers.CalculateWithdrawal)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.withdraw")).
						Get("/wallet/withdraw/providers", walletHandlers.ListWithdrawalProviders)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.withdraw"),
						mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
						Post("/me/wallet/withdraw", walletHandlers.CreateWithdrawal)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.withdraw")).
						Get("/me/wallet/withdrawals", walletHandlers.ListWithdrawals)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.withdraw")).
						Get("/me/wallet/withdrawals/{id}", walletHandlers.GetWithdrawal)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.withdraw")).
						Get("/me/wallet/withdrawal-methods", walletHandlers.ListWithdrawalMethods)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.withdraw")).
						Patch("/me/wallet/withdrawal-methods/{id}", walletHandlers.UpdateWithdrawalMethod)
					// Idempotency: the paystack branch makes external calls
					// (resolve + recipient create) before insert — a retry
					// without a key could orphan provider-side recipients.
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.withdraw"),
						mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
						Post("/me/wallet/withdrawal-methods", walletHandlers.CreateWithdrawalMethod)
					// SEC-W-NGN: bank_code picker for Paystack payout methods.
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.withdraw")).
						Get("/me/wallet/banks", walletHandlers.ListNGNBanks)
				})

				// Admin withdrawal management (Section 58 Credit Withdrawal amendment).
				// Control-plane operations stay available when feature.withdraw is off —
				// the feature flag gates member withdrawal use, not the operators who
				// must settle/refund existing withdrawals or reconfigure payout rails.
				r.Group(func(r chi.Router) {
					// wallet.withdraw.manage is the JEOS-catalogued super_admin
					// node for this surface; wallet.withdraw.approve is the
					// fine-grained operational node seeded alongside it.
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "wallet.withdraw.approve", "wallet.withdraw.manage")).
						Get("/admin/wallet/withdrawals", walletHandlers.AdminListWithdrawals)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "wallet.withdraw.approve", "wallet.withdraw.manage")).
						Get("/admin/wallet/withdrawals/{id}", walletHandlers.AdminGetWithdrawal)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "wallet.withdraw.approve", "wallet.withdraw.manage")).
						Post("/admin/wallet/withdrawals/{id}/process", walletHandlers.ProcessWithdrawal)
					// §58 payout-provider + fee-tier configuration. The
					// backend already gates method creation/quotes on these
					// tables; these routes expose the operational CRUD.
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.payout_provider.manage")).
						Get("/admin/wallet/payout-providers", walletHandlers.AdminListPayoutProviders)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.payout_provider.manage")).
						Post("/admin/wallet/payout-providers", walletHandlers.AdminCreatePayoutProvider)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.payout_provider.manage")).
						Patch("/admin/wallet/payout-providers/{id}", walletHandlers.AdminUpdatePayoutProvider)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.withdraw.manage")).
						Get("/admin/wallet/withdrawal-fee-tiers", walletHandlers.AdminListWithdrawalFeeTiers)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.withdraw.manage")).
						Post("/admin/wallet/withdrawal-fee-tiers", walletHandlers.AdminCreateWithdrawalFeeTier)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.withdraw.manage")).
						Patch("/admin/wallet/withdrawal-fee-tiers/{id}", walletHandlers.AdminUpdateWithdrawalFeeTier)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.withdraw.manage")).
						Delete("/admin/wallet/withdrawal-fee-tiers/{id}", walletHandlers.AdminDeleteWithdrawalFeeTier)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.credits_refund")).
						Get("/admin/wallet/recovery-cases", walletHandlers.AdminListWalletRecoveryCases)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.credits_refund")).
						Get("/admin/wallet/recovery-cases/{id}", walletHandlers.AdminGetWalletRecoveryCase)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.credits_refund")).
						Post("/admin/wallet/recovery-cases/{id}/retry", walletHandlers.AdminRetryWalletRecoveryCase)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.admin.credits_refund")).
						Post("/admin/wallet/recovery-cases/{id}/write-off", walletHandlers.AdminWriteOffWalletRecoveryCase)
					// SEC-W-NGN ops: provider float + Paystack OTP disable flow.
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "wallet.withdraw.approve", "wallet.withdraw.manage")).
						Get("/admin/wallet/payout-float", walletHandlers.GetPayoutFloat)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "wallet.withdraw.approve", "wallet.withdraw.manage")).
						Post("/admin/wallet/paystack/otp/disable", walletHandlers.DisablePaystackOTP)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "wallet.withdraw.approve", "wallet.withdraw.manage")).
						Post("/admin/wallet/paystack/otp/finalize", walletHandlers.FinalizePaystackOTP)
				})

				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Get("/me/preferences/currency", walletHandlers.GetPreferredCurrency)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Patch("/me/preferences/currency", walletHandlers.SetPreferredCurrency)

				// Admin Panel: credit pack CRUD + purchase history

				// Admin Panel: credit pack CRUD + purchase history
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.credit_pack.manage")).
					Get("/admin/wallet/credit-packs", walletHandlers.AdminListCreditPacks)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.credit_pack.manage")).
					Post("/admin/wallet/credit-packs", walletHandlers.AdminCreateCreditPack)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.credit_pack.manage")).
					Patch("/admin/wallet/credit-packs/{id}", walletHandlers.AdminUpdateCreditPack)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.credit_pack.manage")).
					Delete("/admin/wallet/credit-packs/{id}", walletHandlers.AdminDeleteCreditPack)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wallet.purchases.view_any")).
					Get("/admin/wallet/purchases", walletHandlers.AdminListCreditPurchases)
			})

			// Tips & Donations routes (Section 125) — gated by tips.enabled.
			// Settings mounts ride RequireAuth only: tips.receive eligibility
			// (perm OR active mentor profile) is enforced inside the service
			// so the implicit mentor grant isn't blocked at the route layer.
			r.With(features.Gate(featureChecker, "tips.enabled")).Group(func(r chi.Router) {
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/tip-settings", tipsHandlers.GetMyTipSettings)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Put("/me/tip-settings", tipsHandlers.UpdateMyTipSettings)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/me/tip-settings/links", tipsHandlers.CreateMyTipLink)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Patch("/me/tip-settings/links/{id}", tipsHandlers.UpdateMyTipLink)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/me/tip-settings/links/{id}", tipsHandlers.DeleteMyTipLink)
				r.With(features.Gate(featureChecker, "tips.opencollective")).Group(func(r chi.Router) {
					r.With(auth.RequireAuth(kr, vkClient.Redis())).Put("/me/tip-settings/opencollective", tipsHandlers.ConnectMyOC)
					r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/me/tip-settings/opencollective", tipsHandlers.DisconnectMyOC)
				})

				r.With(auth.RequireAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService)).Get("/organizations/{id}/tip-settings", tipsHandlers.GetOrgTipSettings)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService)).Put("/organizations/{id}/tip-settings", tipsHandlers.UpdateOrgTipSettings)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService)).Post("/organizations/{id}/tip-settings/links", tipsHandlers.CreateOrgTipLink)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService)).Patch("/organizations/{id}/tip-settings/links/{lid}", tipsHandlers.UpdateOrgTipLink)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService)).Delete("/organizations/{id}/tip-settings/links/{lid}", tipsHandlers.DeleteOrgTipLink)
				r.With(features.Gate(featureChecker, "tips.opencollective")).Group(func(r chi.Router) {
					r.With(auth.RequireAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService)).Put("/organizations/{id}/tip-settings/opencollective", tipsHandlers.ConnectOrgOC)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService)).Delete("/organizations/{id}/tip-settings/opencollective", tipsHandlers.DisconnectOrgOC)
				})
				r.With(features.Gate(featureChecker, "tips.kofi")).Group(func(r chi.Router) {
					r.With(auth.RequireAuth(kr, vkClient.Redis())).Put("/me/tip-settings/kofi", tipsHandlers.ConnectMyKofi)
					r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/me/tip-settings/kofi", tipsHandlers.DisconnectMyKofi)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService)).Put("/organizations/{id}/tip-settings/kofi", tipsHandlers.ConnectOrgKofi)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService)).Delete("/organizations/{id}/tip-settings/kofi", tipsHandlers.DisconnectOrgKofi)
				})
				r.With(features.Gate(featureChecker, "tips.buymeacoffee")).Group(func(r chi.Router) {
					r.With(auth.RequireAuth(kr, vkClient.Redis())).Put("/me/tip-settings/buymeacoffee", tipsHandlers.ConnectMyBMC)
					r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/me/tip-settings/buymeacoffee", tipsHandlers.DisconnectMyBMC)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService)).Put("/organizations/{id}/tip-settings/buymeacoffee", tipsHandlers.ConnectOrgBMC)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService)).Delete("/organizations/{id}/tip-settings/buymeacoffee", tipsHandlers.DisconnectOrgBMC)
				})

				r.With(auth.OptionalAuth(kr, vkClient.Redis()), requireVisibleProfileByUsername(usersService), mw.RateLimit(vkClient.Redis(), "loose")).Get("/users/{username}/tip-config", tipsHandlers.PublicUserTipConfig)
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), requireActiveOrgByID(orgService), mw.RateLimit(vkClient.Redis(), "loose")).Get("/organizations/{id}/donation-config", tipsHandlers.PublicOrgTipConfig)
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "loose")).Get("/donate", tipsHandlers.PublicDonate)

				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tips.send"),
					mw.RateLimit(vkClient.Redis(), "tight"), mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Post("/tips", tipsHandlers.CreateTip)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/tips/sent", tipsHandlers.ListMyTipsSent)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/tips/received", tipsHandlers.ListMyTipsReceived)
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "loose")).Get("/content/{id}/tip-summary", tipsHandlers.ContentTipSummary)
				// §125 external link click-tracked outbound redirect —
				// dedup (jc:tip_link_dedup) + async tips:record_link_click +
				// §55 tracking injection on provider host match.
				r.With(mw.RateLimit(vkClient.Redis(), "loose")).Get("/tips/links/{id}/out", tipsHandlers.RedirectExternalLink)
				r.With(mw.RateLimit(vkClient.Redis(), "loose")).Get("/tips/product-domains", tipsHandlers.ProductDomains)

				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tips.moderate")).Get("/admin/tips", tipsHandlers.AdminListTips)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tips.moderate")).Get("/admin/tips/stats", tipsHandlers.AdminTipStats)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tips.moderate")).Get("/admin/tips/{id}", tipsHandlers.AdminGetTip)

				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tips.moderate")).Get("/admin/donation-settings", tipsHandlers.AdminGetDonationSettings)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tips.moderate")).Put("/admin/donation-settings", tipsHandlers.AdminUpdateDonationSettings)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tips.moderate")).Post("/admin/donation-settings/links", tipsHandlers.AdminCreateDonationLink)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tips.moderate")).Patch("/admin/donation-settings/links/{id}", tipsHandlers.AdminUpdateDonationLink)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tips.moderate")).Delete("/admin/donation-settings/links/{id}", tipsHandlers.AdminDeleteDonationLink)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tips.moderate"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).Post("/admin/tips/{id}/refund", tipsHandlers.AdminRefundTip)

				// §125 inbound Open Collective contribution webhook —
				// per-collective secret in the query param identifies the owner.
				// Gated by tips.opencollective so disabling OC stops imports.
				r.With(features.Gate(featureChecker, "tips.opencollective"), mw.RateLimit(vkClient.Redis(), "webhook")).
					Post("/tips/webhook/opencollective", tipsHandlers.HandleOCWebhook)
				// Path-param secret variant — keeps the secret out of
				// query-string access logs (same handler, same auth).
				r.With(features.Gate(featureChecker, "tips.opencollective"), mw.RateLimit(vkClient.Redis(), "webhook")).
					Post("/tips/webhook/opencollective/{secret}", tipsHandlers.HandleOCWebhook)
				r.With(features.Gate(featureChecker, "tips.kofi"), mw.RateLimit(vkClient.Redis(), "webhook")).
					Post("/tips/webhook/kofi/{secret}", tipsHandlers.HandleKofiWebhook)
			})

			// Stablecoin wallet routes (Section 128 — api-routes-catalog).
			// Provider webhook lives OUTSIDE the member feature gate —
			// flag flips must never drop chain events (webhook misses are
			// the failure mode the mirror exists to survive). Verified by
			// the provider signature inside the handler.
			r.With(mw.RateLimit(vkClient.Redis(), "webhook")).
				Post("/webhooks/stablecoin/crossmint", stablecoinHandlers.ProviderWebhook)

			// Member surface is feature-gated + auth; the unified
			// /me/wallet/activity feed is dispatched in the wallet mount
			// above (flag on → onchain+bonus merge; off → legacy feed).
			// Mutating routes also require the stablecoin.wallet.use pilot
			// grant so ops can stage rollout to a user group before GA.
			r.With(features.Gate(featureChecker, "feature.stablecoin_wallet")).Group(func(r chi.Router) {
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/stablecoin-wallet", stablecoinHandlers.GetWallet)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "stablecoin.wallet.use"),
					mw.RateLimit(vkClient.Redis(), "tight")).
					Post("/me/stablecoin-wallet/provision", stablecoinHandlers.Provision)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "stablecoin.wallet.use"),
					mw.RateLimit(vkClient.Redis(), "tight"), mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Post("/me/stablecoin-wallet/signer/activate", stablecoinHandlers.ActivateSigner)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "stablecoin.wallet.use"),
					mw.RateLimit(vkClient.Redis(), "tight"), mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Post("/me/funding/onramp-session", stablecoinHandlers.CreateOnrampSession)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "stablecoin.wallet.use"),
					mw.RateLimit(vkClient.Redis(), "tight"), mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Post("/me/stablecoin-wallet/withdrawals", stablecoinHandlers.CreateWithdrawal)
			})

			// Service escrow routes (§128.5 — Squads 2-of-3 vaults). The
			// escrow.use pilot grant scopes create/confirm/release to the
			// staged user group.
			r.With(features.Gate(featureChecker, "feature.escrow_services")).Group(func(r chi.Router) {
				escrowMember := []func(http.Handler) http.Handler{auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "escrow.use")}
				r.With(escrowMember...).Get("/me/escrows", stablecoinHandlers.ListMyEscrows)
				r.With(escrowMember...).Get("/me/escrows/{id}", stablecoinHandlers.GetMyEscrow)
				r.With(append(escrowMember, mw.IdempotencyMiddleware(vkClient.Redis(), settingsService))...).
					Post("/me/escrows", stablecoinHandlers.PrepareEscrow)
				r.With(append(escrowMember, mw.IdempotencyMiddleware(vkClient.Redis(), settingsService))...).Post("/me/escrows/{id}/vault", stablecoinHandlers.RegisterVault)
				r.With(append(escrowMember, mw.IdempotencyMiddleware(vkClient.Redis(), settingsService))...).Post("/me/escrows/{id}/funded", stablecoinHandlers.ConfirmFunded)
				r.With(append(escrowMember, mw.IdempotencyMiddleware(vkClient.Redis(), settingsService))...).Post("/me/escrows/{id}/confirm-release", stablecoinHandlers.ConfirmRelease)
				r.With(append(escrowMember, mw.IdempotencyMiddleware(vkClient.Redis(), settingsService))...).Post("/me/escrows/{id}/refund", stablecoinHandlers.RefundEscrow)
				r.With(append(escrowMember, mw.IdempotencyMiddleware(vkClient.Redis(), settingsService))...).Post("/me/escrows/{id}/dispute", stablecoinHandlers.DisputeEscrow)
			})

			// Admin stablecoin surface — catalog paths, seeded RBAC nodes
			// (001178/001191). The killswitch gets its own node — halting
			// all delegated money movement is broader than one sweep
			// approval; seeded super_admin-only.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "stablecoin.wallet.view")).
				Get("/admin/stablecoin/wallets", stablecoinHandlers.AdminListWallets)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "treasury.killswitch")).
				Post("/admin/stablecoin/signer-killswitch", stablecoinHandlers.AdminKillswitch)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "treasury.view")).
				Get("/admin/treasury/wallets", stablecoinHandlers.AdminListTreasury)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "treasury.view")).
				Get("/admin/treasury/sweeps", stablecoinHandlers.AdminListSweeps)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "treasury.sweep_approve")).
				Post("/admin/treasury/sweeps/{id}/approve", stablecoinHandlers.AdminDecideSweep)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "treasury.view")).
				Get("/admin/stablecoin/recovery-cases", stablecoinHandlers.AdminListRecoveryCases)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "treasury.view")).
				Get("/admin/stablecoin/recovery-cases/{id}", stablecoinHandlers.AdminGetRecoveryCase)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "treasury.recovery_manage")).
				Post("/admin/stablecoin/recovery-cases/{id}/write-off", stablecoinHandlers.AdminWriteOffRecoveryCase)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "escrow.arbitrate")).
				Get("/admin/escrows", stablecoinHandlers.AdminListEscrows)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "escrow.arbitrate")).
				Get("/admin/escrows/{id}", stablecoinHandlers.AdminGetEscrow)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "escrow.arbitrate"), mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
				Post("/admin/escrows/{id}/arbitrate", stablecoinHandlers.AdminArbitrateEscrow)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "escrow.arbitrate"), mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
				Post("/admin/escrows/{id}/complete", stablecoinHandlers.CompleteEscrowExecution)

			// Advertising routes (Section 25 — Ad Placement)
			// Admin campaign management
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Post("/admin/ads/campaigns", adHandlers.CreateCampaign)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Get("/admin/ads/campaigns", adHandlers.ListCampaigns)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Get("/admin/ads/campaigns/{id}", adHandlers.GetCampaign)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Post("/admin/ads/campaigns/{id}/activate", adHandlers.ActivateCampaign)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Post("/admin/ads/campaigns/{id}/pause", adHandlers.PauseCampaign)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Post("/admin/ads/campaigns/{id}/end", adHandlers.EndCampaign)
			// §61: Reject a pending-review self-serve campaign (admin moderation).
			// Enqueues ads:refund_campaign_credits + ads:notify_campaign_status.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Post("/admin/ads/campaigns/{id}/reject", adHandlers.RejectCampaign)
			// Public ad serving and event tracking (catalog: /ads/serve, /ads/events —
			// §8: reachable by guests, OptionalAuth so a signed-in user's frequency
			// cap still applies; usergroup targeting itself is deferred to P5).
			// Gated by feature.ads flag (default: false).
			r.With(features.Gate(featureChecker, "feature.ads"), auth.OptionalAuth(kr, vkClient.Redis())).
				Get("/ads/serve", adHandlers.RenderSlot)
			r.With(features.Gate(featureChecker, "feature.ads"), mw.RateLimit(vkClient.Redis(), "moderate"), auth.OptionalAuth(kr, vkClient.Redis())).
				Post("/ads/events", adHandlers.IngestEvents)
			// Slot types (admin)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.slot.manage")).
				Get("/admin/ads/slot-types", adHandlers.ListSlotTypes)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.slot.manage")).
				Post("/admin/ads/slot-types", adHandlers.CreateSlotType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.slot.manage")).
				Put("/admin/ads/slot-types/{id}", adHandlers.UpdateSlotType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.slot.manage")).
				Delete("/admin/ads/slot-types/{id}", adHandlers.DeleteSlotType)

			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Delete("/admin/ads/campaigns/{id}", adHandlers.DeleteCampaign)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.stats.view")).
				Get("/admin/ads/campaigns/{id}/stats", adHandlers.GetCampaignStats)
			// Organization boosts
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Post("/admin/ads/boosts", adHandlers.CreateBoost)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Get("/admin/ads/boosts", adHandlers.ListBoosts)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Get("/admin/ads/boosts/active", adHandlers.ListActiveBoosts)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Post("/admin/ads/boosts/{id}/end", adHandlers.EndBoost)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Patch("/admin/ads/boosts/{id}", adHandlers.UpdateBoost)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Delete("/admin/ads/boosts/{id}", adHandlers.DeleteBoost)
			// Ad Network Config (public — no auth required)
			r.Get("/ads/networks/config", adHandlers.GetAdNetworkConfig)
			// Ad Networks (Section 25 — external ad network configuration)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.network.manage")).
				Get("/admin/ads/networks", adHandlers.ListAdNetworks)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.network.manage")).
				Post("/admin/ads/networks", adHandlers.CreateAdNetwork)
			// Providers list (Rule 16 — frontend fetches allowed providers
			// from the backend). Registered BEFORE /{id} so chi matches it.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.network.manage")).
				Get("/admin/ads/networks/providers", adHandlers.ListAdNetworkProviders)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.network.manage")).
				Get("/admin/ads/networks/{id}", adHandlers.GetAdNetwork)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.network.manage")).
				Put("/admin/ads/networks/{id}", adHandlers.UpdateAdNetwork)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.network.manage")).
				Delete("/admin/ads/networks/{id}", adHandlers.DeleteAdNetwork)

			// Ticket System routes (Section 38 — Ticket System)
			// Feature-flagged via features.Gate (returns 404 when disabled, ADR-042).
			// User portal (catalog: /tickets, /me/tickets)
			r.With(features.Gate(featureChecker, "feature.tickets")).Group(func(r chi.Router) {
				r.Get("/ticket-types", ticketHandlers.ListTicketTypes)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.submit")).
					Post("/tickets", ticketHandlers.CreateTicket)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.view_own")).
					Get("/me/tickets", ticketHandlers.ListMyTickets)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.view_own")).
					Get("/me/tickets/{id}", ticketHandlers.GetMyTicket)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.submit")).
					Post("/me/tickets/{id}/comments", ticketHandlers.AddReply)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.view_own")).
					Post("/me/tickets/{id}/attachments", ticketHandlers.AddAttachment)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.view_own")).
					Get("/me/tickets/{id}/attachments", ticketHandlers.ListAttachments)

				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.view_all")).
					Get("/admin/tickets", ticketHandlers.ListTickets)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.view_all")).
					Get("/admin/tickets/{id}", ticketHandlers.GetTicket)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.manage")).
					Patch("/admin/tickets/{id}", ticketHandlers.UpdateTicket)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.comment.internal")).
					Post("/admin/tickets/{id}/notes", ticketHandlers.AddInternalNote)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.view_all")).
					Get("/admin/tickets/{id}/events", ticketHandlers.GetTicketEvents)
				// Catalog: /admin/tickets/:id/comments accepts { body, is_internal }
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.comment.internal")).
					Post("/admin/tickets/{id}/comments", ticketHandlers.AddComment)
				// Delete ticket (admin, spam/test only)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.admin")).
					Delete("/admin/tickets/{id}", ticketHandlers.DeleteTicket)
				// Resolve ticket
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.manage")).
					Post("/admin/tickets/{id}/resolve", ticketHandlers.ResolveTicket)

				// Ticket type management
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.type.manage")).
					Get("/admin/ticket-types", ticketHandlers.AdminListTicketTypes)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.type.manage")).
					Post("/admin/ticket-types", ticketHandlers.CreateTicketType)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.type.manage")).
					Put("/admin/ticket-types/{id}", ticketHandlers.UpdateTicketType)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.type.manage")).
					Delete("/admin/ticket-types/{id}", ticketHandlers.DeleteTicketType)
			})

			// §22 Appeals — user-facing submission + own list/eligible. Each
			// submission creates a linked 'appeal' ticket (staff thread).
			// Deliberately OUTSIDE the feature.tickets gate: the appeal
			// channel is the contest path for moderation decisions and must
			// stay reachable even if the user-facing ticket portal is off —
			// a banned user has no other recourse. The linked ticket is still
			// created server-side (it just isn't listable while the portal
			// feature is disabled).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/appeals", appealsHandlers.HandleSubmit)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/me/appeals", appealsHandlers.HandleListMine)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/me/appeals/eligible", appealsHandlers.HandleListEligible)

			// Public Product Roadmap routes (Section 113, ADR-127).
			// Feature-flagged via features.Gate — every roadmap route
			// returns 404 when roadmap.enabled is off (ADR-042 contract).
			r.With(features.Gate(featureChecker, "roadmap.enabled")).Group(func(r chi.Router) {
				// Public board reads — OptionalAuth so guests can browse
				// and authenticated viewers get has_voted on board items.
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).
					Get("/roadmap/board", roadmapHandlers.GetBoard)
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).
					Get("/roadmap/changelog", roadmapHandlers.GetChangelog)
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).
					Get("/roadmap/items/{slug}", roadmapHandlers.GetItem)

				// §113 versioned releases (ADR-135) — static segments
				// registered before the {slug} wildcard.
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).
					Get("/roadmap/releases", roadmapHandlers.ListReleases)
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).
					Get("/roadmap/releases/feed.xml", roadmapHandlers.GetReleasesFeed)
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).
					Get("/roadmap/releases/unreleased", roadmapHandlers.GetUnreleasedEntries)
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).
					Get("/roadmap/releases/{slug}", roadmapHandlers.GetRelease)

				// Member actions — votes + community submissions.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.vote"), mw.RateLimit(vkClient.Redis(), "moderate")).
					Post("/roadmap/items/{id}/vote", roadmapHandlers.CastVote)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.vote"), mw.RateLimit(vkClient.Redis(), "moderate")).
					Delete("/roadmap/items/{id}/vote", roadmapHandlers.RemoveVote)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.submit"), mw.RateLimit(vkClient.Redis(), "form_submission")).
					Post("/roadmap/submissions", roadmapHandlers.CreateSubmission)

				// Admin item management.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.view")).
					Get("/admin/roadmap/items", roadmapHandlers.AdminListItems)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.create")).
					Post("/admin/roadmap/items", roadmapHandlers.AdminCreateItem)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.view")).
					Get("/admin/roadmap/items/{id}", roadmapHandlers.AdminGetItem)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.edit")).
					Patch("/admin/roadmap/items/{id}", roadmapHandlers.AdminUpdateItem)
				// Soft delete always; ?force=true engages the admin.hard_delete
				// check inside rbac.RequireForceDelete (Rule 11).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.delete"), rbac.RequireForceDelete(rbacResolver)).
					Delete("/admin/roadmap/items/{id}", roadmapHandlers.AdminDeleteItem)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.delete")).
					Post("/admin/roadmap/items/{id}/restore", roadmapHandlers.AdminRestoreItem)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.moderate")).
					Patch("/admin/roadmap/items/{id}/status", roadmapHandlers.AdminSetStatus)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.edit")).
					Post("/admin/roadmap/items/reorder", roadmapHandlers.AdminReorderItems)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.moderate")).
					Get("/admin/roadmap/submissions", roadmapHandlers.AdminListSubmissions)

				// Category management.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.view")).
					Get("/admin/roadmap/categories", roadmapHandlers.AdminListCategories)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.edit")).
					Post("/admin/roadmap/categories", roadmapHandlers.AdminCreateCategory)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.edit")).
					Patch("/admin/roadmap/categories/{id}", roadmapHandlers.AdminUpdateCategory)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.edit")).
					Delete("/admin/roadmap/categories/{id}", roadmapHandlers.AdminDeleteCategory)

				// Release management (ADR-135).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.view")).
					Get("/admin/roadmap/releases", roadmapHandlers.AdminListReleases)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.edit")).
					Post("/admin/roadmap/releases", roadmapHandlers.AdminCreateRelease)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.view")).
					Get("/admin/roadmap/releases/{id}", roadmapHandlers.AdminGetRelease)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.edit")).
					Patch("/admin/roadmap/releases/{id}", roadmapHandlers.AdminUpdateRelease)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.delete"), rbac.RequireForceDelete(rbacResolver)).
					Delete("/admin/roadmap/releases/{id}", roadmapHandlers.AdminDeleteRelease)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.edit")).
					Post("/admin/roadmap/releases/{id}/restore", roadmapHandlers.AdminRestoreRelease)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.moderate")).
					Patch("/admin/roadmap/releases/{id}/status", roadmapHandlers.AdminSetReleaseStatus)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.edit")).
					Put("/admin/roadmap/releases/{id}/items", roadmapHandlers.AdminReplaceReleaseItems)

				// Release commit entries — CI ingest + triage queue.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.edit")).
					Post("/admin/roadmap/releases/entries/ingest", roadmapHandlers.AdminIngestEntries)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.view")).
					Get("/admin/roadmap/releases/entries", roadmapHandlers.AdminListEntries)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.edit")).
					Patch("/admin/roadmap/releases/entries/{id}", roadmapHandlers.AdminUpdateEntry)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "roadmap.edit")).
					Delete("/admin/roadmap/releases/entries/{id}", roadmapHandlers.AdminDeleteEntry)
			})

			// i18n Translation management (admin) — catalog: /admin/i18n/*.
			// Manual CRUD + AI-driven translate routes. The AI translate
			// routes (POST .../translate, POST .../ai-translate-batch) are
			// registered further below alongside the other Task-25 routes.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "i18n.manage")).
				Get("/admin/i18n/strings", i18nHandlers.ListByLocale)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "i18n.manage")).
				Get("/admin/i18n/languages", i18nHandlers.ListLocales)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "i18n.manage")).
				Post("/admin/i18n/strings", i18nHandlers.Upsert)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "i18n.manage")).
				Post("/admin/i18n/strings/batch", i18nHandlers.UpsertBatch)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "i18n.manage")).
				Delete("/admin/i18n/strings/{id}", i18nHandlers.Delete)
			// Delete an entire locale and all its translations (BE-i18n-004).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "i18n.manage")).
				Delete("/admin/i18n/languages/{locale}", i18nHandlers.DeleteByLocale)

			// i18n public endpoints (no auth) — catalog: /i18n/packs, /i18n/packs/:lang_code
			r.Get("/i18n/packs", i18nHandlers.HandleListPublicLocales)
			r.Get("/i18n/packs/{lang_code}", i18nHandlers.GetLocaleTranslations)

			// GDPR / NDPR Compliance routes (Section 19)
			// User-facing endpoints. Consent + data-export + deletion are
			// sensitive identity operations: tight on POST/DELETE (10/min),
			// form_submission on the self-service account-erasure DELETE.
			// POST /consent is public (OptionalAuth already ran group-wide):
			// the cookie banner records anonymous decisions — user_id NULL —
			// before any session exists (§19).
			r.With(mw.RateLimit(vkClient.Redis(), "tight")).
				Post("/consent", gdprHandlers.RecordConsent)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/consent", gdprHandlers.GetUserConsents)
			// BUG-015/BUG-016: consent types + policy version config endpoint
			// so the frontend does not hardcode them.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/consent/config", gdprHandlers.GetConsentConfig)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight")).
				Delete("/consent/{type}", gdprHandlers.RevokeConsent)
			// NOTE (§6.1/§6.2 dedupe): data-export and account-deletion are served
			// by the real GDPR handlers under /me/data-export and DELETE /me (below).
			// The former POST /account/export and POST /account/delete are removed to
			// avoid duplicate routes and the users-package stubs that did nothing.

			// Admin endpoints
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gdpr.audit_logs.view")).
				Get("/admin/audit-logs", gdprHandlers.ListAuditLogs)

			// Moderation queue — Content Reports (Section 51)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "reports.review")).
				Get("/admin/reports", reportsHandlers.ListReports)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "reports.review")).
				Get("/admin/reports/{id}", reportsHandlers.GetReport)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "reports.review")).
				Patch("/admin/reports/{id}", reportsHandlers.UpdateReport)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "reports.review")).
				Delete("/admin/reports/{id}", reportsHandlers.DeleteReport)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gdpr.consents.view")).
				Get("/admin/consents", gdprHandlers.ListConsents)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gdpr.consents.delete")).
				Delete("/admin/consents/{id}", gdprHandlers.DeleteConsent)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gdpr.data_exports.view")).
				Get("/admin/gdpr/exports", gdprHandlers.ListPendingDataExports)
			// Platform data exports (Section 67) — admin-initiated exports of
			// platform data in CSV/JSON/XLSX. Separate from GDPR per-user
			// exports at /admin/gdpr/exports.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gdpr.data_exports.view")).
				Get("/admin/data-exports", platformDataExportHandlers.HandleListExports)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gdpr.data_exports.view")).
				Post("/admin/data-exports", platformDataExportHandlers.HandleCreateExport)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gdpr.data_exports.view")).
				Get("/admin/data-exports/{id}", platformDataExportHandlers.HandleGetExport)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gdpr.data_exports.view")).
				Delete("/admin/data-exports/{id}", platformDataExportHandlers.HandleDeleteExport)
			// Download endpoint for completed export files (BUG-006). Serves
			// the generated file from the storage backend, gated by the same
			// permission as the other export routes.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gdpr.data_exports.view")).
				Get("/admin/data-exports/{id}/download", platformDataExportHandlers.HandleDownloadExport)
			// Platform data imports (Section 67) — admin-initiated imports of
			// platform data from CSV/JSON files. Gated by the dedicated
			// data_imports.manage node (not the reused exports view node) so
			// imports can be granted independently of exports.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "data_imports.manage")).
				Get("/admin/data-imports", platformDataImportHandlers.HandleListImports)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "data_imports.manage")).
				Post("/admin/data-imports", platformDataImportHandlers.HandleCreateImport)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "data_imports.manage")).
				Get("/admin/data-imports/{id}", platformDataImportHandlers.HandleGetImport)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "data_imports.manage")).
				Delete("/admin/data-imports/{id}", platformDataImportHandlers.HandleDeleteImport)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Get("/admin/deletions", adminHandlers.ListDeletedContents)

			// Bot & Crawler Management routes (Section 43)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "bots.admin")).
				Get("/admin/bots", botHandlers.ListKnownBots)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "bots.admin")).
				Get("/admin/bots/{id}", botHandlers.GetKnownBot)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "bots.admin")).
				Post("/admin/bots", botHandlers.CreateKnownBot)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "bots.admin")).
				Put("/admin/bots/{id}", botHandlers.UpdateKnownBot)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "bots.admin")).
				Delete("/admin/bots/{id}", botHandlers.DeleteKnownBot)

			// Spam Prevention & Content Safety admin routes (Section 41)
			// IP block management
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spam.ip_block.manage")).
				Get("/admin/spam/ip-blocks", spamHandlers.ListIPBlocks)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spam.ip_block.manage")).
				Post("/admin/spam/ip-blocks", spamHandlers.CreateIPBlock)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spam.ip_block.manage")).
				Patch("/admin/spam/ip-blocks/{id}", spamHandlers.UpdateIPBlock)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spam.ip_block.manage")).
				Delete("/admin/spam/ip-blocks/{id}", spamHandlers.DeleteIPBlock)
			// Censored word management
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spam.censored_words.manage")).
				Get("/admin/spam/censored-words", spamHandlers.ListCensoredWords)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spam.censored_words.manage")).
				Post("/admin/spam/censored-words", spamHandlers.CreateCensoredWord)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spam.censored_words.manage")).
				Patch("/admin/spam/censored-words/{id}", spamHandlers.UpdateCensoredWord)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spam.censored_words.manage")).
				Delete("/admin/spam/censored-words/{id}", spamHandlers.DeleteCensoredWord)
			// User block management
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spam.user_block.manage")).
				Get("/admin/spam/user-blocks", spamHandlers.ListUserBlocks)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spam.user_block.manage")).
				Delete("/admin/spam/user-blocks/{blockerId}/{blockedId}", spamHandlers.DeleteUserBlock)

			// Platform Analytics & Site Reports routes (Section 40)
			// User dashboard
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Post("/analytics/events", analyticsHandlers.TrackEvent)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/analytics/dashboard", analyticsHandlers.GetUserDashboard)

			// Admin endpoints
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Get("/admin/analytics/overview", analyticsHandlers.GetAdminOverview)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Get("/admin/analytics/events", analyticsHandlers.ListEvents)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Get("/admin/analytics/security", analyticsHandlers.ListSecurityScanResults)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Post("/admin/analytics/security/{id}/resolve", analyticsHandlers.ResolveSecurityScanResult)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Delete("/admin/analytics/security/{id}", analyticsHandlers.DeleteSecurityScanResult)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Post("/admin/analytics/refresh", analyticsHandlers.RefreshViews)
			// Admin PageSpeed dashboard — PSI proxy (key stays server-side, report cached 30m)
			pagespeedHandlers := pagespeed.NewHandlers(vkClient)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Get("/admin/pagespeed", pagespeedHandlers.GetReport)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Post("/admin/pagespeed/run", pagespeedHandlers.RunAudit)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Post("/admin/pagespeed/scan", pagespeedHandlers.Scan)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Post("/admin/analytics/security/scan", analyticsHandlers.RunSecurityScan)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.cache.flush")).
				Post("/admin/analytics/cache/flush", analyticsHandlers.HandleCacheFlush)

			// Admin Impersonation routes (Section 46)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.impersonate")).
				Post("/admin/impersonate", impersonationHandlers.StartImpersonation)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.impersonate")).
				Delete("/admin/impersonate", impersonationHandlers.EndImpersonation)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.impersonate")).
				Get("/admin/impersonate/status", impersonationHandlers.GetImpersonationStatus)

			// Developer Portal — Swagger UI (public, no auth). The spec it fetches
			// is the canonical /docs/openapi.json (§6.4 dedupe — no second route).
			r.Get("/developer/swagger", publicapi.HandleSwaggerUI(cfg.SiteName))
			// Embedded Swagger UI assets (go:embed, no CDN — PUB-016, §47).
			r.Handle("/developer/swagger/assets/*",
				http.StripPrefix("/developer/swagger/assets", publicapi.HandleSwaggerUIAssets()))

			// Developer Portal — API Key management (Section 47)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "api.keys.self_manage")).
				Get("/me/api-keys", publicAPIHandlers.ListKeys)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "api.keys.self_manage")).
				Post("/me/api-keys", publicAPIHandlers.CreateKey)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "api.keys.self_manage")).
				Delete("/me/api-keys/{id}", publicAPIHandlers.RevokeKey)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "api.keys.self_manage")).
				Post("/me/api-keys/{id}/rotate", publicAPIHandlers.RotateKey)

			// IP Allowlist for API keys (Section 47)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "api.keys.self_manage")).
				Get("/me/api-keys/{id}/ip-allowlist", publicAPIHandlers.ListAllowedIPs)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "api.keys.self_manage")).
				Post("/me/api-keys/{id}/ip-allowlist", publicAPIHandlers.AddAllowedIP)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "api.keys.self_manage")).
				Delete("/me/api-keys/{id}/ip-allowlist/{ipId}", publicAPIHandlers.RemoveAllowedIP)

			// Browser-extension tokens (Section 47 v1.3) — narrow-scoped keys
			// minted for apps/extension; revocation reuses DELETE /me/api-keys/{id}.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "api.keys.self_manage")).
				Get("/me/extension-tokens", publicAPIHandlers.ListExtensionTokens)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "api.keys.self_manage")).
				Post("/me/extension-tokens", publicAPIHandlers.CreateExtensionToken)

			// Public API resource endpoints (Section 47 — api.japa.to).
			// Gated by API key auth via X-API-Key header. These are read-only
			// endpoints for external integrations.
			// // Mounted under /public/ to avoid chi radix-tree shadowing: the main
			// API registers /content/{slug}, /spaces, /spaces/{slug}, /tags,
			// /users/{id}, /search, and /me on the same router. Chi v5 treats
			// {slug} and {id} as the same wildcard pattern, so registering both
			// /content/{slug} and /content/{id} on the same tree causes the
			// second registration to silently overwrite the first. The /public/
			// prefix keeps the public API routes at a distinct path that does
			// not collide with the main API routes.
			r.Group(func(r chi.Router) {
				// §120 v1.4: jcpat_ OAuth bearers ("Login with JapaConnect")
				// resolve to the same synthetic key context as X-API-Key.
				r.Use(publicapi.APIKeyMiddleware(publicAPIService, mcpOAuthService.ResolveBearer))
				r.Use(publicapi.SlidingWindowRateLimitWithSettings(vkClient.Redis(), settingsService, publicAPIService))
				// §42: caller scope for scoped flag evaluation inside public
				// API reads (feed readers, content listings).
				r.Use(features.ScopeMiddleware(featureChecker))

				// Scope enforcement (Section 47 lines 169-182, BUG-003 fix:
				// RequireScope was defined but never wired — all public
				// endpoints accepted any valid key regardless of scopes).
				// Each endpoint requires its specific api.read.* scope. Keys
				// with the default api.read.* scope pass all checks via
				// wildcard matching in publicapi.HasScope().
				r.With(publicapi.RequireScope("api.read.content")).
					Get("/public/content", publicAPIHandlers.ListContent)
				r.With(publicapi.RequireScope("api.read.content")).
					Get("/public/content/{id}", publicAPIHandlers.GetContentByID)
				r.With(publicapi.RequireScope("api.read.content")).
					Get("/public/content/{id}/comments", publicAPIHandlers.ListContentComments)
				// Reaction reads/writes for key-scoped consumers — parity
				// with the session /content/{id}/reactions routes (§14).
				r.With(features.Gate(featureChecker, "feature.reactions"), publicapi.RequireScope("api.read.content")).
					Get("/public/content/{id}/reactions", publicAPIHandlers.ListPublicReactions)
				r.With(features.Gate(featureChecker, "feature.reactions"), publicapi.RequireScope("api.write.reactions")).
					Post("/public/content/{id}/reactions", publicAPIHandlers.CreatePublicReaction)
				r.With(features.Gate(featureChecker, "feature.reactions"), publicapi.RequireScope("api.write.reactions")).
					Delete("/public/content/{id}/reactions/{key}", publicAPIHandlers.DeletePublicReaction)
				r.With(publicapi.RequireScope("api.read.spaces")).
					Get("/public/spaces", publicAPIHandlers.ListSpaces)
				r.With(publicapi.RequireScope("api.read.spaces")).
					Get("/public/spaces/{slug}", publicAPIHandlers.GetSpaceBySlug)
				r.With(publicapi.RequireScope("api.read.tags")).
					Get("/public/tags", publicAPIHandlers.ListTags)
				r.With(publicapi.RequireScope("api.read.tags")).
					Get("/public/tags/{slug}", publicAPIHandlers.GetTagBySlug)
				r.With(publicapi.RequireScope("api.read.users.public")).
					Get("/public/users", publicAPIHandlers.ListUsers)
				r.With(publicapi.RequireScope("api.read.users.public")).
					Get("/public/users/{id}", publicAPIHandlers.GetUserByID)
				r.With(publicapi.RequireScope("api.read.content")).
					Get("/public/search", publicAPIHandlers.SearchContent)
				r.With(publicapi.RequireScope("api.read.me"), csrf.EnsureCookie(cfg.CookieDomain, cfg.IsProduction())).
					Get("/public/me", publicAPIHandlers.GetMyProfile)

				// Trending endpoints (Section 47 — public read-only snapshots)
				// Mounted under /public/trending/ to avoid chi radix-tree
				// collision with the existing /trending/* routes (line ~2246).
				r.With(publicapi.RequireScope("api.read.content")).
					Get("/public/trending/content", publicAPIHandlers.GetTrendingContentHandler)
				r.With(publicapi.RequireScope("api.read.tags")).
					Get("/public/trending/tags", publicAPIHandlers.GetTrendingTagsHandler)
				r.With(publicapi.RequireScope("api.read.spaces")).
					Get("/public/trending/spaces", publicAPIHandlers.GetTrendingSpacesHandler)
				r.With(publicapi.RequireScope("api.read.users.public")).
					Get("/public/trending/users", publicAPIHandlers.GetTrendingUsersHandler)

				// Agent Data API — visa & immigration (spec 2026-09-23-agent-data-api)
				r.With(features.Gate(featureChecker, "visa_routes.enabled"), publicapi.RequireScope("api.read.visa"), publicapi.RequireTier(publicAPIService, "pro")).
					Get("/public/visa-routes/compare", publicAPIHandlers.CompareVisaRoutes)
				r.With(features.Gate(featureChecker, "visa_routes.enabled"), publicapi.RequireScope("api.read.visa")).
					Get("/public/visa-routes", publicAPIHandlers.ListVisaRoutes)
				r.With(features.Gate(featureChecker, "visa_routes.enabled"), publicapi.RequireScope("api.read.visa")).
					Get("/public/visa-routes/{id}", publicAPIHandlers.GetVisaRoute)

				r.With(features.Gate(featureChecker, "visa_timeline.enabled"), publicapi.RequireScope("api.read.visa")).
					Get("/public/visa-timelines/stats", publicAPIHandlers.GetVisaTimelineStats)
				r.With(features.Gate(featureChecker, "visa_timeline.enabled"), publicapi.RequireScope("api.read.visa"), publicapi.RequireTier(publicAPIService, "pro")).
					Get("/public/visa-timelines/stats/trend", publicAPIHandlers.GetVisaTimelineTrend)

				r.With(features.Gate(featureChecker, "credential_checker.enabled"), publicapi.RequireScope("api.read.visa")).
					Get("/public/credentials/professions", publicAPIHandlers.ListCredentialProfessions)
				r.With(features.Gate(featureChecker, "credential_checker.enabled"), publicapi.RequireScope("api.read.visa")).
					Get("/public/credentials", publicAPIHandlers.ListCredentialPathways)
				r.With(features.Gate(featureChecker, "credential_checker.enabled"), publicapi.RequireScope("api.read.visa")).
					Get("/public/credentials/{id}", publicAPIHandlers.GetCredentialPathway)

				r.With(features.Gate(featureChecker, "language_test_hub.enabled"), publicapi.RequireScope("api.read.visa")).
					Get("/public/language-tests/requirements", publicAPIHandlers.ListLanguageTestRequirements)
				r.With(features.Gate(featureChecker, "language_test_hub.enabled"), publicapi.RequireScope("api.read.visa")).
					Get("/public/language-tests", publicAPIHandlers.ListLanguageTests)
				r.With(features.Gate(featureChecker, "language_test_hub.enabled"), publicapi.RequireScope("api.read.visa")).
					Get("/public/language-tests/{slug}", publicAPIHandlers.GetLanguageTest)

				// Agent Data API — education (spec 2026-09-23-agent-data-api)
				r.With(features.Gate(featureChecker, "scholarship_finder.enabled"), publicapi.RequireScope("api.read.education")).
					Get("/public/scholarships/statuses", publicAPIHandlers.ListScholarshipStatuses)
				r.With(features.Gate(featureChecker, "scholarship_finder.enabled"), publicapi.RequireScope("api.read.education")).
					Get("/public/scholarships/levels", publicAPIHandlers.ListScholarshipLevels)
				r.With(features.Gate(featureChecker, "scholarship_finder.enabled"), publicapi.RequireScope("api.read.education")).
					Get("/public/scholarships", publicAPIHandlers.FindScholarships)
				r.With(features.Gate(featureChecker, "scholarship_finder.enabled"), publicapi.RequireScope("api.read.education")).
					Get("/public/scholarships/{id}", publicAPIHandlers.GetScholarship)

				// Universities have no feature flag — they are plain spaces.
				r.With(publicapi.RequireScope("api.read.education")).
					Get("/public/universities", publicAPIHandlers.ListUniversities)
				r.With(publicapi.RequireScope("api.read.education")).
					Get("/public/universities/{slug}", publicAPIHandlers.GetUniversity)

				// Agent Data API — destination brief (premium)
				r.With(publicapi.RequireScope("api.read.brief"), publicapi.RequireTier(publicAPIService, "pro")).
					Get("/public/destinations/{slug}/brief", publicAPIHandlers.GetDestinationBrief)

				// Agent Data API Phase 2 — feeds, markdown, safety, semantic search
				r.With(publicapi.RequireScope("api.read.content")).
					Get("/public/feeds/tag/{tag}", publicAPIHandlers.GetTagFeed)
				r.With(publicapi.RequireScope("api.read.content")).
					Get("/public/feeds/space/{slug}", publicAPIHandlers.GetSpaceFeed)
				// feeds/popular also serves anonymous callers (extension
				// new-tab before connect) — OptionalScope allows name=popular
				// through without a key. The loose IP limiter applies to
				// anonymous requests only; keyed callers keep their per-key
				// tier limiter (the two must not stack).
				r.With(publicapi.AnonymousRateLimit(mw.RateLimit(vkClient.Redis(), "loose")), publicapi.OptionalScope("api.read.content", "popular")).
					Get("/public/feeds/{name}", publicAPIHandlers.GetExploreFeed)
				r.With(publicapi.RequireScope("api.read.me")).
					Get("/public/me/feed", publicAPIHandlers.GetMyFeed)
				r.With(publicapi.RequireScope("api.read.digest")).
					Get("/public/me/digest", publicAPIHandlers.GetDigest)
				// Phase 3: key-owner bookmark read/write. Invisible content
				// returns 404 (never 403) so the endpoints can't probe for
				// restricted rows.
				r.With(features.Gate(featureChecker, "feature.bookmarks"), publicapi.RequireScope("api.read.me")).
					Get("/public/me/bookmarks", publicAPIHandlers.ListMyBookmarks)
				r.With(features.Gate(featureChecker, "feature.bookmarks"), publicapi.RequireScope("api.write.bookmarks")).
					Put("/public/me/bookmarks/{content_id}", publicAPIHandlers.PutMyBookmark)
				r.With(features.Gate(featureChecker, "feature.bookmarks"), publicapi.RequireScope("api.write.bookmarks")).
					Delete("/public/me/bookmarks/{content_id}", publicAPIHandlers.DeleteMyBookmark)
				// Phase 3: draft-only content creation. Idempotency-Key is
				// required so retries never double-create.
				r.With(publicapi.RequireScope("api.write.content"), mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Post("/public/content", publicAPIHandlers.CreatePublicDraft)
				// Phase 4: comment writes. api.write.comments is admin-granted —
				// holding the scope is the permission (§47); the session route's
				// spam censor + IP-block middleware apply unchanged.
				r.With(publicapi.RequireScope("api.write.comments"), spam.CensorMiddleware(database, vkClient), spam.RequireNotIPBlocked(spam.BlockTypePosting)).
					Post("/public/content/{id}/comments", publicAPIHandlers.CreatePublicComment)
				// Phase 3: personal webhook subscriptions — content.published
				// only, capped by api.webhooks.max_per_key, owner-scoped.
				r.With(features.Gate(featureChecker, "webhooks.enabled"), publicapi.RequireScope("api.write.me")).
					Post("/public/me/webhooks", publicAPIHandlers.CreateMyWebhook)
				r.With(features.Gate(featureChecker, "webhooks.enabled"), publicapi.RequireScope("api.read.me")).
					Get("/public/me/webhooks", publicAPIHandlers.ListMyWebhooks)
				r.With(features.Gate(featureChecker, "webhooks.enabled"), publicapi.RequireScope("api.write.me")).
					Post("/public/me/webhooks/{id}/verify", publicAPIHandlers.VerifyMyWebhook)
				r.With(features.Gate(featureChecker, "webhooks.enabled"), publicapi.RequireScope("api.write.me")).
					Delete("/public/me/webhooks/{id}", publicAPIHandlers.DeleteMyWebhook)
				r.With(features.Gate(featureChecker, "webhooks.enabled"), publicapi.RequireScope("api.read.me")).
					Get("/public/me/webhooks/{id}/deliveries", publicAPIHandlers.ListMyWebhookDeliveries)
				r.With(publicapi.RequireScope("api.read.content")).
					Get("/public/content/{id}/markdown", publicAPIHandlers.GetContentMarkdown)
				r.With(features.Gate(featureChecker, "scam_alert.enabled"), publicapi.RequireScope("api.read.safety")).
					Get("/public/scam-alerts", publicAPIHandlers.ListScamAlerts)
				r.With(features.Gate(featureChecker, "scam_alert.enabled"), publicapi.RequireScope("api.read.safety")).
					Get("/public/scam-alerts/schema", publicAPIHandlers.GetScamAlertSchema)
				r.With(features.Gate(featureChecker, "scam_alert.enabled"), publicapi.RequireScope("api.read.safety")).
					Get("/public/scam-alerts/{id}", publicAPIHandlers.GetScamAlert)
				r.With(publicapi.RequireScope("api.read.search"), publicapi.RequireTier(publicAPIService, "pro")).
					Get("/public/search/semantic", publicAPIHandlers.SemanticSearch)
			})

			// User Profile & Preferences routes (catalog: /me, /me/profile)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), csrf.EnsureCookie(cfg.CookieDomain, cfg.IsProduction())).Get("/me", usersHandlers.GetMyProfile)
			// Ref: japaconnect-engineering/sections/50-user-dashboard-settings.md (user.profile.edit_own)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "user.profile.edit_own")).Patch("/me/profile", usersHandlers.UpdateMyProfile)
			// Journey-aware recommendations (docs/superpowers/specs/2026-08-21-journey-aware-recommendations-design.md)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "user.profile.edit_own")).Patch("/me/journey", usersHandlers.UpdateMyJourney)
			// NOTE (§6.3 dedupe): /me/preferences overlaps /me/notification-preferences;
			// kept as a documented extra pending confirmation of distinct semantics.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/preferences", usersHandlers.GetMyPreferences)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Put("/me/preferences", usersHandlers.UpdateMyPreferences)

			// User /me/ account management routes (Section 50)
			// Ref: japaconnect-engineering/sections/50-user-dashboard-settings.md (user.account.manage_own)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "user.account.manage_own")).Post("/me/change-password", usersHandlers.ChangePassword)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/privacy/options", usersHandlers.GetPrivacyOptions)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/privacy", usersHandlers.GetPrivacy)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Patch("/me/privacy", usersHandlers.UpdatePrivacy)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/sessions", usersHandlers.ListSessions)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/me/sessions/{id}", usersHandlers.RevokeSession)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/me/sessions", usersHandlers.RevokeAllSessions)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/connected-accounts", usersHandlers.ListConnectedAccounts)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/me/connected-accounts/{provider}", usersHandlers.DisconnectAccount)
			// §120 connected apps — list/revoke the caller's OAuth grants to
			// web-agent MCP clients (claude.ai connectors, ChatGPT, …).
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/oauth/grants", mcpOAuthHandlers.HandleListGrants)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/me/oauth/grants/{clientId}", mcpOAuthHandlers.HandleRevokeGrant)

			// TOTP 2FA (catalog: /me/totp/* — moved out of the /auth group)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/totp/status", totpHandlers.HandleStatus)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/me/totp/enable", totpHandlers.HandleSetup)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/me/totp/confirm", totpHandlers.HandleVerify)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/me/totp", totpHandlers.HandleDisable)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/content", usersHandlers.ListMyContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/content/{id}", usersHandlers.GetMyContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/drafts", usersHandlers.ListMyDrafts)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/drafts/{id}", usersHandlers.GetMyDraft)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/scheduled", usersHandlers.ListMyScheduled)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/in-review", usersHandlers.ListMyInReview)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/archived", usersHandlers.ListMyArchived)
			// Batch viewer-interaction state for content cards: one call returns
			// the caller's reaction keys + bookmark state across many content
			// ids, replacing per-card /reactions/me + /bookmark round-trips.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/content-states", contentHandlers.ViewerContentStates)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/bookmarks", usersHandlers.ListMyBookmarks)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.bookmarks"), rbac.RequirePermission(rbacResolver, "bookmarks.create")).Post("/me/bookmarks", usersHandlers.CreateMyBookmark)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Delete("/me/bookmarks/{id}", usersHandlers.DeleteMyBookmark)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/organizations", orgHandlers.ListMyOrganizations)
			// Delegated-authorship spec §1.8: slim active-persona list for the
			// "Interact as" picker; gated inside on content.assign_author.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.assign_author")).Get("/me/personas", personasHandlers.ListMyPersonas)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/bookmark-folders", bookmarkFoldersHandlers.ListFolders)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "bookmarks.manage")).Post("/me/bookmark-folders", bookmarkFoldersHandlers.CreateFolder)
			// BUG-008: reorder route registered before the {id} route so chi
			// matches the literal "reorder" path before treating it as an ID.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "bookmarks.manage")).Patch("/me/bookmark-folders/reorder", bookmarkFoldersHandlers.ReorderFolders)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "bookmarks.manage")).Patch("/me/bookmark-folders/{id}", bookmarkFoldersHandlers.UpdateFolder)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "bookmarks.manage")).Delete("/me/bookmark-folders/{id}", bookmarkFoldersHandlers.DeleteFolder)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/analytics", usersHandlers.GetMyAnalytics)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/analytics/content", usersHandlers.GetMyContentAnalytics)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/analytics/followers", usersHandlers.GetMyFollowerGrowth)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/me/deactivate", usersHandlers.DeactivateAccount)
			// Geo-aware location endpoints (ADR-064a): POST sets the user's
			// current_geo_space_id from browser geolocation or Space picker;
			// GET returns the resolved location. Both require auth.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/me/location", usersHandlers.UpdateMyLocation)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/location", usersHandlers.GetMyLocation)
			// GDPR deletion + data export — served by the REAL gdpr handlers
			// (queue-backed export via data:export_user_data + Honcho hard erasure),
			// not the users-package stubs. Consolidated here from /account/* (§6).
			// Ref: japaconnect-engineering/sections/50-user-dashboard-settings.md (user.account.delete_own, user.data.export_own)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "user.account.delete_own"), mw.RateLimit(vkClient.Redis(), "form_submission")).Delete("/me", gdprHandlers.RequestAccountDeletion)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "user.data.export_own"), mw.RateLimit(vkClient.Redis(), "tight")).Post("/me/data-export", gdprHandlers.RequestDataExport)
			// Cancel a pending/processing data export request.
			// Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight")).Delete("/me/data-export", gdprHandlers.CancelMyDataExport)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/data-export/status", gdprHandlers.GetMyDataExportStatus)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/data-export/download", gdprHandlers.GetMyDataExportDownload)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "reports.view_own")).Get("/me/reports", reportsHandlers.ListMyReports)
			// Moderator workbench (spec .jeos/specs/2026-09-23-studio-moderation-tab.md).
			// RequireAuth only — scope is resolved per caller in the service
			// (platform node OR space_moderators/owner OR tag_moderators —
			// forum tags are universal since 000719 — OR assigned reports).
			// No static node gate: a space/tag moderator holds no admin.* permission.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/me/moderation/scope", reportsHandlers.ModerationScope)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/me/moderation/queue", reportsHandlers.ListModerationQueue)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/me/moderation/queue/{id}", reportsHandlers.GetModerationItem)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Patch("/me/moderation/queue/{id}", reportsHandlers.ActionModerationItem)
			// Public user directory — PII-safe (no email/status/groups). OptionalAuth
			// so authed users get their session without a 401. OptionalPermission
			// lets admins revoke directory.users.view from a group to hide /users
			// from that group's authed members (guests always pass through).
			// Admin listing stays at GET /admin/users with admin.users.list.
			// Ref: japaconnect-engineering/sections/02-authentication-sessions.md
			// japaconnect-engineering/sections/03-rbac.md (Directory visibility nodes)
			// japaconnect-engineering/sections/19-privacy-gdpr.md (search_indexable opt-out)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "directory.users.view")).Get("/users", usersHandlers.ListPublicUsers)
			// Public per Section 32:12 (profile timeline audience = "Anyone").
			r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/users/{username}", usersHandlers.GetUserByUsername)
			// Public profile Media tab (Task A3) — same audience rule as above.
			// Gated by requireVisibleProfileUser: 404s for banned/suspended/deleted users.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), requireVisibleProfileUser(usersService, "id")).Get("/users/{id}/media", mediaHandlers.ListByUser)
			// Public profile Spaces tab — public+active spaces only; gated to 404 non-active users.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), requireVisibleProfileUser(usersService, "id")).Get("/users/{id}/spaces", spaceHandlers.ListByMemberUser)
			// Public profile Certificates tab — earned-certificate badges; gated to 404 non-active users.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), requireVisibleProfileUser(usersService, "id")).Get("/users/{id}/certificates", academyHandlers.ListCertificatesByUser)
			// Public profile Likes tab — published+public content the user reacted to; gated to 404 non-active users.
			// §42: ScopeMiddleware attaches the caller scope so gated content
			// types are pruned per-caller.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), requireVisibleProfileUser(usersService, "id")).Get("/users/{id}/likes", contentHandlers.ListLikedByUser)
			// Public profile Replies tab — user's comments on published+public content; gated to 404 non-active users.
			// §42: ScopeMiddleware attaches the caller scope so replies on
			// gated content types are pruned per-caller.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), requireVisibleProfileUser(usersService, "id")).Get("/users/{id}/replies", commentsHandlers.ListByAuthor)
			// Admin user routes (catalog: /admin/users)
			// BUG-017 through BUG-021: config endpoint surfacing valid user
			// statuses, profile types, violation types, restriction operations,
			// and restriction durations so the admin frontend does not hardcode them.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.users.list")).Get("/admin/users/config", usersHandlers.GetUserModerationConfig)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.users.list")).Get("/admin/users", usersHandlers.ListUsers)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.users.manage")).Post("/admin/users", adminHandlers.CreateUser)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.users.list")).Get("/admin/users/{id}", usersHandlers.GetAdminUser)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.users.manage")).Get("/admin/users/{id}/sessions", usersHandlers.ListUserSessions)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.users.manage")).Get("/admin/users/{id}/activity", usersHandlers.ListUserActivity)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "user.delete")).Delete("/admin/users/{id}", usersHandlers.DeleteUser)
			// Hard delete is permanent erasure — Rule 11 requires the dedicated
			// admin.hard_delete node (migration 000746), not just user.delete.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.hard_delete")).Delete("/admin/users/{id}/hard", adminHandlers.HardDeleteUser)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.users.manage")).Patch("/admin/users/{id}/profile-type", usersHandlers.UpdateProfileType)
			// SEC-W-015b: manual KYC decision — sets users.kyc_status that
			// the 'kyc' withdrawal verification level gates on.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.users.manage")).Post("/admin/users/{id}/kyc", authHandlers.AdminSetUserKYC)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.users.manage")).Get("/admin/kyc", authHandlers.AdminListPendingKYC)

			// Onboarding routes (Section 09)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/onboarding/status", onboardingHandlers.GetStatus)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Put("/onboarding/step", onboardingHandlers.UpdateStep)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/onboarding/complete", onboardingHandlers.Complete)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/onboarding/recommendations", onboardingHandlers.GetRecommendations)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/onboarding/options", onboardingHandlers.GetOptions)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/onboarding/tour/dismiss", onboardingHandlers.DismissTour)

			// Admin onboarding settings
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings.view")).Get("/admin/onboarding/settings", onboardingHandlers.GetAdminSettings)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).Put("/admin/onboarding/settings", onboardingHandlers.UpdateAdminSettings)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings.view")).Get("/admin/onboarding/templates", onboardingHandlers.ListTemplates)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings.view")).Get("/admin/onboarding/templates/{id}", onboardingHandlers.GetTemplate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).Post("/admin/onboarding/templates", onboardingHandlers.CreateTemplate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).Patch("/admin/onboarding/templates/{id}", onboardingHandlers.UpdateTemplate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).Delete("/admin/onboarding/templates/{id}", onboardingHandlers.DeleteTemplate)

			// Search routes — /search uses OptionalAuth so guests can search
			// published content (Phase 10.01 specifies public SSR search). The
			// handler degrades gracefully when no user is present (skips
			// user-scoped analytics logging). Ref: sections/13-search.md
			// §42: handlers build the caller scope via features.ScopeForRequest —
			// OptionalAuth must precede it so BuildScope sees the user.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate")).Get("/search", searchHandlers.Search)
			// Rate-limit autocomplete to prevent enumeration/abuse (SEC-010).
			// OptionalAuth so §41 blocked-user filtering applies for
			// authenticated callers (auth.FromContext is nil without it).
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate")).Get("/search/autocomplete", searchHandlers.Autocomplete)
			// catalog: GET /spaces/search — space-discovery search (distinct from
			// /spaces/{id}/search below, which searches one space's content).
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate")).Get("/spaces/search", searchHandlers.SearchSpaces)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/spaces/{id}/search", searchHandlers.SearchSpace)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/tags/{slug}/search", searchHandlers.SearchTag)

			// Template literals picker — public read of active platform tokens for
			// the composer `{{` trigger. Returns key/label/description metadata
			// only (never the raw expression value). Served from the cached
			// catalog (jc:literals:{}). Ref: §14 + template-literals ADR.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate")).Get("/literals", literalsHandlers.List)

			// General Tags (Sections 08, 49) — distinct from forum tags.
			// OptionalPermission lets admins revoke directory.tags.view from a
			// group to hide /tags from that group's authed members.
			// Ref: japaconnect-engineering/sections/03-rbac.md (Directory visibility nodes)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), rbac.OptionalPermission(rbacResolver, "directory.tags.view")).Get("/tags", tagsHandlers.ListTags)
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/tags/{slug}", tagsHandlers.GetTag)
			// §42: ScopeMiddleware attaches the caller scope so gated content
			// types are pruned per-caller on tag pages.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).Get("/tags/{slug}/content", tagsHandlers.GetTagContent)
			r.Get("/tags/{slug}/moderators", tagsHandlers.GetTagModerators)
			r.With(features.Gate(featureChecker, "feature.follow"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.toggle"), mw.RateLimit(vkClient.Redis(), "moderate")).Post("/tags/{slug}/follow", tagsHandlers.ToggleTagFollow)
			r.With(features.Gate(featureChecker, "feature.follow"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.toggle"), mw.RateLimit(vkClient.Redis(), "moderate")).Delete("/tags/{slug}/follow", tagsHandlers.ToggleTagFollow)
			r.With(auth.OptionalAuth(kr, vkClient.Redis())).Get("/tags/{slug}/followers", tagsHandlers.GetTagFollowers)
			// Admin tag CRUD (previously missing entirely — content_tags/
			// AddContentTag was unreachable since there was no way to create a tag).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tags.manage")).
				Post("/admin/tags", tagsHandlers.CreateTag)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tags.manage")).
				Patch("/admin/tags/{id}", tagsHandlers.UpdateTag)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tags.manage")).
				Delete("/admin/tags/{id}", tagsHandlers.DeleteTag)
			// Admin tag listing (reuses the platform-scoped ListTags handler).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tags.manage")).
				Get("/admin/tags", tagsHandlers.ListTags)
			// Tag moderators (Section 49).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tags.manage")).
				Get("/admin/tags/{id}/moderators", tagsHandlers.ListTagModerators)
			// AUDIT-RULE6: AddTagModerator/RemoveTagModerator mutate
			// tag_moderators → handler must call InvalidatePermCache (Rule 6).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "tags.manage")).
				Post("/admin/tags/{id}/moderators", tagsHandlers.AddTagModerator)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "tags.manage")).
				Delete("/admin/tags/{id}/moderators/{userId}", tagsHandlers.RemoveTagModerator)

			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.analytics.search")).
				Get("/admin/search/analytics", searchHandlers.SearchAdminAnalytics)

			// AI Core routes (Section 20 — AI Core)
			// AI content generation gated by feature.ai_content_gen flag (default: false).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.ai_content_gen"), rbac.RequirePermission(rbacResolver, "ai.generate")).
				Post("/ai/generate", aiHandlers.HandleGenerate)

			// Unified Japa AI chat (ADR-130) — gated by feature.japabot flag
			// (Section 20). The unified handler serves SSE
			// (Accept: text/event-stream) or the JSON {reply, conversation_id,
			// sources} contract with OR admission (ai.context.use OR agent.use).
			// ai.byok is in the OR-gate so own-key users reach the handler —
			// the handler confines them to BYOK turns (byok_key_id required).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.japabot"), rbac.RequireAnyPermission(rbacResolver, "ai.context.use", "agent.use", "ai.byok"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/ai/chat", agentHTTPHandlers.HandleUnifiedChat)

			// Content AI Assist endpoints (catalog: /ai/assist/*), gated by the
			// feature.ai_content_gen flag — the same flag as /ai/generate — plus
			// ai.editor.assist (Section 20 V1 Tool Catalog), moderate rate limit.
			// The legacy ai.content_assist_enabled setting is the deprecated
			// nil-checker fallback inside the handlers.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.ai_content_gen"), rbac.RequirePermission(rbacResolver, "ai.editor.assist"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/ai/assist/improve", aiHandlers.HandleImprove)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.ai_content_gen"), rbac.RequirePermission(rbacResolver, "ai.editor.assist"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/ai/assist/summarize", aiHandlers.HandleSummarize)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.ai_content_gen"), rbac.RequirePermission(rbacResolver, "ai.editor.assist"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/ai/assist/translate", aiHandlers.HandleTranslate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.ai_content_gen"), rbac.RequirePermission(rbacResolver, "ai.editor.assist"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/ai/assist/generate-tags", aiHandlers.HandleGenerateTags)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.ai_content_gen"), rbac.RequirePermission(rbacResolver, "ai.editor.assist"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/ai/assist/generate-og", aiHandlers.HandleGenerateOG)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.ai_content_gen"), rbac.RequirePermission(rbacResolver, "ai.editor.assist"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/ai/assist/draft", aiHandlers.HandleDraft)

			// HITL review routes — rate-limited to prevent review queue flooding and
			// abuse of the verify endpoint, which may make external API calls.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.hitl.review"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/ai/hitl", aiHandlers.HandleCreateHITL)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.hitl.review"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Get("/ai/hitl/pending", aiHandlers.HandleListPendingHITL)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.hitl.review"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/ai/hitl/{id}/approve", aiHandlers.HandleApproveHITL)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.hitl.review"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/ai/hitl/{id}/reject", aiHandlers.HandleRejectHITL)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.hitl.review"), mw.RateLimit(vkClient.Redis(), "tight")).
				Post("/ai/hitl/verify", aiHandlers.HandleVerifyHITL)

			// AI Tool Registry admin routes (Section 22 — AI Tools)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.tools.manage")).
				Get("/admin/ai/tools", aiToolHandlers.ListTools)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.tools.manage")).
				Get("/admin/ai/tools/{id}", aiToolHandlers.GetTool)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.tools.manage")).
				Put("/admin/ai/tools/{id}", aiToolHandlers.UpdateTool)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.tools.manage")).
				Delete("/admin/ai/tools/{id}", aiToolHandlers.DeleteTool)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.tools.manage")).
				Get("/admin/ai/tools/usage", aiToolHandlers.ListToolUsage)

			// AI Context admin routes — view/delete user AI context via Honcho.
			// Catalog lists two path forms (§20): /admin/ai/context/{user_id}
			// (canonical) and /admin/users/{id}/ai-context (legacy alias).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.context.admin_view")).
				Get("/admin/ai/context/{user_id}", aiHandlers.HandleGetUserContext)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.context.admin_delete_entry")).
				Delete("/admin/ai/context/{user_id}/{entry_id}", aiHandlers.HandleDeleteUserContextEntry)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.context.admin_view")).
				Get("/admin/users/{id}/ai-context", aiHandlers.HandleGetUserContext)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.context.admin_delete_entry")).
				Delete("/admin/users/{id}/ai-context/{entryId}", aiHandlers.HandleDeleteUserContextEntry)

			// AI Usage admin route (stub until ai_usage_log table exists)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.context.admin_view")).
				Get("/admin/ai/usage", aiHandlers.HandleGetAIUsage)
			// AI models admin route — lists available AI models
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.tools.manage")).
				Get("/admin/ai/models", aiHandlers.HandleListModels)

			// AI models and voices for both chat (ai.context.use) and generation
			// (ai.generate) surfaces. The public endpoints accept either node so
			// JapaBot users without ai.generate can still pick a model/voice.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/ai/models", func(w http.ResponseWriter, r *http.Request) {
				user := auth.FromContext(r.Context())
				if user == nil {
					errtracking.WriteError(w, http.StatusForbidden, "permission_denied", "Authentication required")
					return
				}

				hasChat := rbacResolver.HasPermission(r.Context(), user.UserID, "ai.context.use")
				hasGen := rbacResolver.HasPermission(r.Context(), user.UserID, "ai.generate")

				if !hasChat && !hasGen {
					errtracking.WriteError(w, http.StatusForbidden, "permission_denied", "ai.context.use or ai.generate required")
					return
				}

				aiHandlers.HandleListModels(w, r)
			})
			// Named handler (BUG-AI-004): the voice picker delegates to the
			// personas voice list after an OR-gate — chat/generate holders
			// pick voices without holding the admin persona.view node.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/ai/voices", aiVoicesGate(rbacResolver, personasHandlers))

			// AI BYOK — user-owned provider keys (spec:
			// docs/superpowers/specs/2026-10-19-ai-byok-design.md).
			// feature.ai_byok flag + ai.byok node gate every route.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.ai_byok"), rbac.RequirePermission(rbacResolver, "ai.byok")).
				Get("/ai/byok/providers", aiHandlers.HandleListByokProviders)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.ai_byok"), rbac.RequirePermission(rbacResolver, "ai.byok")).
				Post("/ai/byok/providers/{id}/referral-click", aiHandlers.HandleByokReferralClick)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.ai_byok"), rbac.RequirePermission(rbacResolver, "ai.byok")).
				Get("/me/ai-keys", aiHandlers.HandleListMyAIKeys)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.ai_byok"), rbac.RequirePermission(rbacResolver, "ai.byok"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/me/ai-keys", aiHandlers.HandleCreateMyAIKey)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.ai_byok"), rbac.RequirePermission(rbacResolver, "ai.byok"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Patch("/me/ai-keys/{id}", aiHandlers.HandleUpdateMyAIKey)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.ai_byok"), rbac.RequirePermission(rbacResolver, "ai.byok")).
				Delete("/me/ai-keys/{id}", aiHandlers.HandleDeleteMyAIKey)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.ai_byok"), rbac.RequirePermission(rbacResolver, "ai.byok"), mw.RateLimit(vkClient.Redis(), "tight")).
				Post("/me/ai-keys/{id}/verify", aiHandlers.HandleVerifyMyAIKey)

			// AI categories — gated by ai.generate so only users with generation
			// permission can enumerate available AI capabilities.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.generate")).
				Get("/ai/categories", aiHandlers.HandleListCategories)

			// RAG Knowledge Layer admin routes (Section 69, ADR-069).
			// All gated by ai.rag.* permission nodes seeded in migration 000245.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.rag.reindex")).
				Post("/admin/rag/reindex", ragHandlers.HandleReindex)
			// §121: spec corpus reindex — same ai.rag.reindex node.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.rag.reindex")).
				Post("/admin/rag/reindex-specs", ragHandlers.HandleReindexSpecs)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.rag.manage")).
				Get("/admin/rag/status", ragHandlers.HandleStatus)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.rag.manage")).
				Post("/admin/rag/retry-failures", ragHandlers.HandleRetryFailures)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.rag.manage")).
				Delete("/admin/rag/entity/{type}/{id}", ragHandlers.HandlePurgeEntity)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.rag.manage")).
				Get("/admin/settings/rag", ragHandlers.HandleGetSettings)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ai.rag.manage")).
				Put("/admin/settings/rag", ragHandlers.HandleUpdateSettings)

			// AI Agent Executor routes (Section 103, ADR-111) — Phase 6.
			// Capabilities, session history, and session management — the
			// agent request endpoint itself is POST /ai/chat (ADR-130). All
			// gated by the agent.use RBAC permission
			// (seeded by migration 000372) + RequireAuth + the feature.ai_agent
			// flag — previously only the UI hid the surface while the API
			// stayed reachable when the flag was off.
			r.With(features.Gate(featureChecker, "feature.ai_agent"),
				auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "agent.use")).
				Get("/ai/agent/capabilities", agentHTTPHandlers.HandleGetCapabilities)
			r.With(features.Gate(featureChecker, "feature.ai_agent"),
				auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "agent.use")).
				Get("/ai/agent/sessions", agentHTTPHandlers.HandleListSessions)
			r.With(features.Gate(featureChecker, "feature.ai_agent"),
				auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "agent.use")).
				Get("/ai/agent/sessions/{id}", agentHTTPHandlers.HandleGetSession)
			r.With(features.Gate(featureChecker, "feature.ai_agent"),
				auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "agent.use")).
				Post("/ai/agent/sessions/{id}/cancel", agentHTTPHandlers.HandleCancelSession)

			// MCP server bridge (§119, ADR-116). Deterministic JSON-RPC 2.0
			// endpoint that exposes the agent tool catalog to MCP clients.
			// Supports both JWT Bearer and X-API-Key auth; GET is the legacy SSE
			// fallback, POST is the Streamable HTTP JSON-RPC transport.
			r.With(mcp.PublicCORS,
				mcp.AuthMiddleware(kr, vkClient.Redis(), publicAPIService, rbacResolver, mcpOAuthService, cfg.MCPPublicURL),
				publicapi.SlidingWindowRateLimitWithSettings(vkClient.Redis(), settingsService, publicAPIService)).
				Handle("/mcp", mcpServer)

			// Direct comparison endpoint (Section 103 — Comparison Engine,
			// Phase 7). Agent-accessible + directly callable. Orchestrates
			// the ComparisonEngine: classifies the tier, gathers knowledge
			// via pre-search, and optionally creates a comparison content
			// row for Tier 3.
			r.With(features.Gate(featureChecker, "feature.ai_agent"),
				features.Gate(featureChecker, "feature.jce.ai_quick"),
				auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "agent.use")).
				Post("/ai/compare-entities", agentHTTPHandlers.HandleCompareEntities)

			// Authorship reassignment (Section 103 — Authorship Assignment).
			// Gated by the content.assign_author permission node.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.assign_author")).
				Post("/content/{id}/reassign-author", agentHTTPHandlers.HandleReassignAuthor)

			// AI Privacy exemption management (Section 103 — Privacy Exemption
			// Columns). User-facing; NOT exposed as an agent tool. Users can
			// only set the flag on their own data (enforced in the handler).
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/me/ai-privacy", agentHTTPHandlers.HandleGetAIPrivacy)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Put("/me/ai-privacy", agentHTTPHandlers.HandleSetAIPrivacy)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/me/ai-privacy/content", agentHTTPHandlers.HandleListAIPrivacyContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/me/ai-privacy/custom-field-values", agentHTTPHandlers.HandleListAIPrivacyCustomFieldValues)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "agent.privacy.manage")).
				Put("/admin/ai-privacy", agentHTTPHandlers.HandleAdminSetAIPrivacy)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "agent.privacy.manage")).
				Get("/admin/ai-privacy/content", agentHTTPHandlers.HandleAdminListAIPrivacyContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "agent.privacy.manage")).
				Get("/admin/ai-privacy/custom-field-values", agentHTTPHandlers.HandleAdminListAIPrivacyCustomFieldValues)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "agent.privacy.manage")).
				Get("/admin/ai-privacy/users", agentHTTPHandlers.HandleAdminListAIPrivacyUsers)

			// AI Agent admin routes (Section 103 — Admin Observability).
			// Session audit trail, tool usage statistics, and cost reporting.
			// Gated by the agent.admin permission node (seeded by migration
			// 000406).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "agent.admin")).
				Get("/admin/agent/sessions", agentHTTPHandlers.HandleAdminListSessions)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "agent.admin")).
				Get("/admin/agent/sessions/{id}", agentHTTPHandlers.HandleAdminGetSession)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "agent.admin")).
				Get("/admin/agent/tool-stats", agentHTTPHandlers.HandleAdminToolStats)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "agent.admin")).
				Get("/admin/agent/cost-report", agentHTTPHandlers.HandleAdminCostReport)

			// Webhook admin CRUD routes (Section 23 — Integrations)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "integrations.webhooks.manage"), features.Gate(featureChecker, "webhooks.enabled")).
				Get("/admin/webhooks", webhookHandlers.ListWebhooks)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "integrations.webhooks.manage"), features.Gate(featureChecker, "webhooks.enabled")).
				Get("/admin/webhooks/{id}", webhookHandlers.GetWebhook)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "integrations.webhooks.manage"), features.Gate(featureChecker, "webhooks.enabled")).
				Post("/admin/webhooks", webhookHandlers.CreateWebhook)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "integrations.webhooks.manage"), features.Gate(featureChecker, "webhooks.enabled")).
				Put("/admin/webhooks/{id}", webhookHandlers.UpdateWebhook)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "integrations.webhooks.manage"), features.Gate(featureChecker, "webhooks.enabled")).
				Delete("/admin/webhooks/{id}", webhookHandlers.DeleteWebhook)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "integrations.webhooks.manage"), features.Gate(featureChecker, "webhooks.enabled")).
				Post("/admin/webhooks/{id}/test", webhookHandlers.TestWebhook)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "integrations.webhooks.manage"), features.Gate(featureChecker, "webhooks.enabled")).
				Get("/admin/webhooks/{id}/deliveries", webhookHandlers.ListDeliveries)
			// Catalog: PATCH /admin/webhooks/:id (P5.6 — Task 8)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "integrations.webhooks.manage"), features.Gate(featureChecker, "webhooks.enabled")).
				Patch("/admin/webhooks/{id}", webhookHandlers.UpdateWebhook)
			// Catalog: POST /admin/webhooks/:id/verify (§12 challenge/response — BUG-001)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "integrations.webhooks.manage"), features.Gate(featureChecker, "webhooks.enabled")).
				Post("/admin/webhooks/{id}/verify", webhookHandlers.VerifyWebhook)
			// Catalog: POST /admin/webhooks/:id/deliveries/:delivery_id/retry (P5.6 — Task 8)
			// BUG-024: removed duplicate non-catalog route /admin/webhooks/:id/retry/:delivery_id
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "integrations.webhooks.manage"), features.Gate(featureChecker, "webhooks.enabled")).
				Post("/admin/webhooks/{id}/deliveries/{delivery_id}/retry", webhookHandlers.RetryDelivery)

			// Webhook event types — §12 admin-only management. Gated by
			// integrations.webhooks.manage so only admins can see the event
			// taxonomy (BUG-003: previously behind RequireAuth only, exposing
			// the catalog to any authenticated user).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "integrations.webhooks.manage"), features.Gate(featureChecker, "webhooks.enabled")).
				Get("/webhook-events", webhookHandlers.ListWebhookEvents)

			// Newsletter admin routes (Section 33 — Newsletter)
			// Public subscribe endpoint — gated by feature.newsletter, rate-limited
			// to prevent form-spam. Ref: conventions/api-routes-catalog.md
			r.With(features.Gate(featureChecker, "feature.newsletter"), mw.RateLimit(vkClient.Redis(), "form_submission")).
				Post("/newsletter/subscribe", newsletterHandlers.Subscribe)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.manage")).
				Get("/admin/newsletter/subscribers", newsletterHandlers.ListSubscribers)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.manage")).
				Get("/admin/newsletter/subscribers/{id}", newsletterHandlers.GetSubscriber)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.manage")).
				Post("/admin/newsletter/subscribers", newsletterHandlers.CreateSubscriber)
			// Subscriber import — gated by newsletter.import (§62 RBAC, ADR-080 §6).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.import")).
				Post("/admin/newsletter/subscribers/import", newsletterHandlers.ImportSubscribers)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.manage")).
				Delete("/admin/newsletter/subscribers/{id}", newsletterHandlers.DeleteSubscriber)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.manage")).
				Patch("/admin/newsletter/subscribers/{id}", newsletterHandlers.UpdateSubscriber)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.manage")).
				Get("/admin/newsletter/campaigns", newsletterHandlers.ListCampaigns)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.manage")).
				Get("/admin/newsletter/campaigns/{id}", newsletterHandlers.GetCampaign)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.manage")).
				Post("/admin/newsletter/campaigns", newsletterHandlers.CreateCampaign)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.manage")).
				Patch("/admin/newsletter/campaigns/{id}", newsletterHandlers.UpdateCampaign)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.manage")).
				Delete("/admin/newsletter/campaigns/{id}", newsletterHandlers.DeleteCampaign)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.manage")).
				Post("/admin/newsletter/campaigns/{id}/send", newsletterHandlers.HandleSendCampaign)

			// ── Menus — Navigation (ADR-054) ───────────────────────────

			// Admin: menu CRUD
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "menus.manage")).
				Get("/admin/menus", menusHandlers.ListMenus)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "menus.manage")).
				Post("/admin/menus", menusHandlers.CreateMenu)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "menus.manage")).
				Get("/admin/menus/{id}", menusHandlers.GetMenu)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "menus.manage")).
				Patch("/admin/menus/{id}", menusHandlers.UpdateMenu)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "menus.manage")).
				Delete("/admin/menus/{id}", menusHandlers.DeleteMenu)
			// Admin: menu item CRUD
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "menus.manage")).
				Post("/admin/menus/{id}/items", menusHandlers.CreateMenuItem)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "menus.manage")).
				Patch("/admin/menus/{id}/items/{itemId}", menusHandlers.UpdateMenuItem)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "menus.manage")).
				Delete("/admin/menus/{id}/items/{itemId}", menusHandlers.DeleteMenuItem)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "menus.manage")).
				Post("/admin/menus/{id}/items/reorder", menusHandlers.ReorderMenuItems)

			// Public: resolve menu by slug. OptionalAuth enriches the request with
			// the caller's identity when a Bearer token is present (it never rejects),
			// so the resolver returns authenticated-visibility items for logged-in
			// users while guests still receive the public menu.
			r.With(auth.OptionalAuth(kr, vkClient.Redis())).
				Get("/menus/{slug}", menusHandlers.GetMenuBySlug)

			// ── Email Templates (ADR-055) ───────────────────────────────

			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "email.templates.manage")).
				Get("/admin/email-templates", emailTemplatesHandlers.ListTemplates)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "email.templates.manage")).
				Get("/admin/email-templates/{id}", emailTemplatesHandlers.GetTemplate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "email.templates.manage")).
				Patch("/admin/email-templates/{id}", emailTemplatesHandlers.UpdateTemplate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "email.templates.manage")).
				Post("/admin/email-templates/{id}/reset", emailTemplatesHandlers.ResetTemplate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "email.templates.manage")).
				Post("/admin/email-templates/{id}/test", emailTemplatesHandlers.TestTemplate)

			// ── Redirects (ADR-056) ─────────────────────────────────────

			// Public frontend-edge resolver (ADR-056 amendment): SvelteKit
			// server hooks call this before rendering a public path because
			// browser navigations never traverse the API-host middleware.
			r.Get("/redirects/resolve", redirectsHandlers.ResolvePublic)

			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "redirects.manage")).
				Get("/admin/redirects", redirectsHandlers.ListRedirects)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "redirects.manage")).
				Post("/admin/redirects", redirectsHandlers.CreateRedirect)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "redirects.manage")).
				Get("/admin/redirects/{id}", redirectsHandlers.GetRedirect)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "redirects.manage")).
				Patch("/admin/redirects/{id}", redirectsHandlers.UpdateRedirect)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "redirects.manage")).
				Delete("/admin/redirects/{id}", redirectsHandlers.DeleteRedirect)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "redirects.manage")).
				Post("/admin/redirects/bulk", redirectsHandlers.BulkAction)

			// ── Coupons & External Affiliate Providers (Section 55) ────

			// §80 Product Domain — dedicated public surface (de-wikied):
			// products/providers/deals are comparison entities like mentors,
			// not wiki kinds. The public directory follows the same feature.jce
			// gate as /compare and the main app's /products routes.
			r.With(features.Gate(featureChecker, "feature.jce")).Group(func(r chi.Router) {
				r.Get("/products", wikiHandlers.HandleListProducts)
				r.Get("/products/types", wikiHandlers.HandleListProductTypes)
				r.Get("/products/{slug}", wikiHandlers.HandleGetProduct)
				r.Get("/products/{slug}/providers", wikiHandlers.HandleListProductProviders)
				r.With(mw.RateLimit(vkClient.Redis(), "loose")).Get("/products/{slug}/providers/{provider_id}/go", wikiHandlers.HandleProductProviderGo)
			})

			// §80 Product Domain — canonical admin CRUD under /admin/products*
			// + /admin/product-types*, gated by the dedicated products.* /
			// product_types.* nodes (001081). DELETE supports ?force=true
			// hard delete via rbac.RequireForceDelete (admin.hard_delete).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "products.list")).
				Get("/admin/products", wikiHandlers.HandleAdminListProducts)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "products.delete")).
				Post("/admin/products/bulk", wikiHandlers.HandleBulkProducts)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "products.view")).
				Get("/admin/products/{slug}", wikiHandlers.HandleAdminGetProduct)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "products.create")).
				Post("/admin/products", wikiHandlers.HandleCreateProduct)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "products.update")).
				Patch("/admin/products/{slug}", wikiHandlers.HandleUpdateProduct)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "products.delete"), rbac.RequireForceDelete(rbacResolver)).
				Delete("/admin/products/{slug}", wikiHandlers.HandleDeleteProduct)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "products.update")).
				Post("/admin/products/{slug}/restore", wikiHandlers.HandleRestoreProduct)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "products.update")).
				Put("/admin/products/{slug}/providers/{provider_id}", wikiHandlers.HandleSetProductProvider)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "products.update")).
				Delete("/admin/products/{slug}/providers/{provider_id}", wikiHandlers.HandleSetProductProvider)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "products.update")).
				Put("/admin/products/{slug}/deals/{coupon_id}", wikiHandlers.HandleSetProductDeal)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "products.update")).
				Delete("/admin/products/{slug}/deals/{coupon_id}", wikiHandlers.HandleSetProductDeal)

			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "product_types.list")).
				Get("/admin/product-types", wikiHandlers.HandleAdminProductTypes)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "product_types.view")).
				Get("/admin/product-types/{slug}", wikiHandlers.HandleAdminGetProductType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "product_types.create")).
				Post("/admin/product-types", wikiHandlers.HandleCreateProductType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "product_types.update")).
				Patch("/admin/product-types/{slug}", wikiHandlers.HandleUpdateProductType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "product_types.delete")).
				Delete("/admin/product-types/{slug}", wikiHandlers.HandleDeleteProductType)

			// Field schema for the product create/edit forms — auth-only like
			// the /custom-field-groups read routes.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/products/types/{slug}/field-schema", wikiHandlers.HandleProductFieldSchema)
			// Deal picker for the product forms — auth-only; the admin
			// /admin/coupons list needs coupons.manage which product
			// editors may not hold.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/products/deals", wikiHandlers.HandleListProductDeals)

			// §80 Product Domain legacy aliases: the original /admin/wiki/*
			// paths stay wired to the same handlers under wiki.manage —
			// canonical paths are /admin/products* + /admin/product-types*.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
				Post("/admin/wiki/product-types", wikiHandlers.HandleCreateProductType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
				Post("/admin/wiki/products", wikiHandlers.HandleCreateProduct)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
				Patch("/admin/wiki/products/{slug}", wikiHandlers.HandleUpdateProduct)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
				Delete("/admin/wiki/products/{slug}", wikiHandlers.HandleDeleteProduct)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
				Post("/admin/wiki/products/{slug}/providers/{provider_id}", wikiHandlers.HandleSetProductProvider)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
				Delete("/admin/wiki/products/{slug}/providers/{provider_id}", wikiHandlers.HandleSetProductProvider)

			// Public coupon/product-deal routes. These power /products/deals and
			// /deal/*, so they gate on feature.products.deals — decoupled from
			// service_coupons.enabled, which is only for service-listing coupons.
			// Affiliate provider directory is shared with product create/edit
			// pickers, so it stays reachable when only the public deal surface is off.
			r.Get("/deals/partners", couponHandlers.ListDealPartners)
			r.Get("/deals/partners/{slug}", couponHandlers.GetDealPartner)
			r.With(features.Gate(featureChecker, "feature.products.deals")).Group(func(r chi.Router) {
				r.Get("/coupons", couponHandlers.ListPublicCoupons)
				r.Get("/coupons/{id}", couponHandlers.GetCoupon)
				r.With(mw.RateLimit(vkClient.Redis(), "moderate")).Post("/coupons/{id}/click", couponHandlers.RecordCouponClick)

				// Deal pages — slug-based public routes backing /deal/* on the
				// main app (§55 Deal Pages).
				r.Get("/deals/{slug}", couponHandlers.GetDealBySlug)
				r.With(mw.RateLimit(vkClient.Redis(), "moderate")).Get("/deals/{slug}/go", couponHandlers.DealGo)
			})

			// Render helpers (internal — called by Go renderer, AUDIT-BE-022).
			// Gated by InternalGuard: only service-to-service calls or
			// loopback requests are allowed.
			r.With(mw.InternalGuard(cfg.InternalToken)).Get("/render/coupon/{id}", couponHandlers.RenderCoupon)
			r.With(mw.InternalGuard(cfg.InternalToken)).Get("/render/affiliate-link", couponHandlers.RenderAffiliateLink)

			// Admin: affiliate provider CRUD
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.providers.manage")).
				Get("/admin/affiliate-providers", couponHandlers.ListProviders)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.providers.manage")).
				Post("/admin/affiliate-providers", couponHandlers.CreateProvider)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.providers.manage")).
				Get("/admin/affiliate-providers/{id}", couponHandlers.GetProvider)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.providers.manage")).
				Patch("/admin/affiliate-providers/{id}", couponHandlers.UpdateProvider)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.providers.manage")).
				Delete("/admin/affiliate-providers/{id}", couponHandlers.DeleteProvider)

			// Admin: coupon CRUD
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "coupons.manage")).
				Get("/admin/coupons", couponHandlers.ListCouponsAdmin)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "coupons.manage")).
				Post("/admin/coupons", couponHandlers.CreateCouponAdmin)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "coupons.manage")).
				Get("/admin/coupons/{id}", couponHandlers.GetCouponAdmin)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "coupons.manage")).
				Patch("/admin/coupons/{id}", couponHandlers.UpdateCouponAdmin)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "coupons.manage")).
				Delete("/admin/coupons/{id}", couponHandlers.DeleteCouponAdmin)

			// Admin: deal feed sources CRUD + sync-now (§55 Deal Feed Import)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "coupons.manage")).
				Get("/admin/coupon-feeds", couponHandlers.ListCouponFeeds)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "coupons.manage")).
				Post("/admin/coupon-feeds", couponHandlers.CreateCouponFeed)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "coupons.manage")).
				Get("/admin/coupon-feeds/{id}", couponHandlers.GetCouponFeed)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "coupons.manage")).
				Patch("/admin/coupon-feeds/{id}", couponHandlers.UpdateCouponFeed)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "coupons.manage")).
				Delete("/admin/coupon-feeds/{id}", couponHandlers.DeleteCouponFeed)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "coupons.manage")).
				Post("/admin/coupon-feeds/{id}/sync", couponHandlers.SyncCouponFeedNow)

			// ── User Affiliate Program (Section 56) ────────────────────

			// Public program info
			r.With(features.Gate(featureChecker, "feature.affiliate_program")).Group(func(r chi.Router) {
				r.Get("/affiliate-program", affiliateHandlers.GetProgramInfo)

				// Enrollment (auth + affiliate.program.enroll — Section 56 RBAC)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.program.enroll")).
					Post("/affiliate-program/enroll", affiliateHandlers.Enroll)

				// User's own affiliate links (auth + affiliate.links.manage)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.links.manage")).
					Get("/me/affiliate-links", affiliateHandlers.ListMyLinks)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.links.manage")).
					Post("/me/affiliate-links", affiliateHandlers.CreateMyLink)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.links.manage")).
					Get("/me/affiliate-links/{id}", affiliateHandlers.GetMyLink)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.links.manage")).
					Patch("/me/affiliate-links/{id}", affiliateHandlers.UpdateMyLink)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.links.manage")).
					Delete("/me/affiliate-links/{id}", affiliateHandlers.DeleteMyLink)

				// Earnings summary (auth + affiliate.links.manage)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.links.manage")).
					Get("/me/affiliate-earnings", affiliateHandlers.GetMyEarnings)

				// Affiliate redirect (public — no auth)
				r.Get("/r/{code}", affiliateHandlers.Redirect)

				// Admin: affiliate program management
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.admin.view")).
					Get("/admin/affiliate-program", affiliateHandlers.GetProgramStatsAdmin)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.admin.view")).
					Get("/admin/affiliate-program/members", affiliateHandlers.ListMembersAdmin)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.admin.manage")).
					Patch("/admin/affiliate-program/members/{user_id}", affiliateHandlers.UpdateMemberStatusAdmin)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.admin.view")).
					Get("/admin/affiliate-links", affiliateHandlers.ListAllLinksAdmin)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.admin.manage")).
					Delete("/admin/affiliate-links/{id}", affiliateHandlers.DeleteLinkAdmin)
			})

			// Referral Program admin routes (Section 34 — Referral)
			r.With(features.Gate(featureChecker, "feature.referral")).Group(func(r chi.Router) {
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "referral.manage")).
					Get("/admin/referral/program", referralHandlers.GetProgram)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "referral.manage")).
					Put("/admin/referral/program", referralHandlers.UpdateProgram)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "referral.manage")).
					Get("/admin/referral/referrals", referralHandlers.ListReferrals)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "referral.manage")).
					Get("/admin/referral/referrals/{id}", referralHandlers.GetReferral)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "referral.manage")).
					Delete("/admin/referral/referrals/{id}", referralHandlers.DeleteReferral)
			})

			// Mentorship admin routes (Section 35 — Mentorship)

			// §102 Mentorship Matching routes (ADR-110).
			// Feature-flagged via features.Gate (returns 404 when disabled, ADR-042).
			r.With(features.Gate(featureChecker, "mentorship.enabled")).Group(func(r chi.Router) {
				// Public discovery: list mentors, view mentor profile, compare.
				r.Get("/mentors", mentorshipHandlers.ListMentors)
				r.Get("/mentors/{username}", mentorshipHandlers.GetMentorByUsername)
				r.With(features.Gate(featureChecker, "mentorship.comparison")).
					Get("/compare/mentors", mentorshipHandlers.CompareMentors)

				// Authenticated: manage own mentor profile.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.become_mentor")).
					Get("/me/mentor-profile", mentorshipHandlers.GetMyMentorProfile)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.become_mentor")).
					Patch("/me/mentor-profile", mentorshipHandlers.UpdateMyMentorProfile)

				// Authenticated: request mentorship (member+). Moderate
				// rate limit — same booking-write bucket as the unified
				// surface it delegates to (§111 hardening).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.request"), mw.RateLimit(vkClient.Redis(), "moderate")).
					Post("/mentorship/request", mentorshipHandlers.RequestMentorship)

				// Authenticated: manage outgoing requests (as mentee).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.request")).
					Get("/me/mentorship/outgoing", mentorshipHandlers.ListOutgoingConnections)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.request")).
					Delete("/me/mentorship/outgoing/{id}", mentorshipHandlers.CancelOutgoingConnection)

				// Authenticated: manage incoming requests (as mentor, elevated role).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.respond")).
					Get("/me/mentorship/incoming", mentorshipHandlers.ListIncomingConnections)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.respond")).
					Patch("/me/mentorship/incoming/{id}/accept", mentorshipHandlers.AcceptConnection)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.respond")).
					Patch("/me/mentorship/incoming/{id}/decline", mentorshipHandlers.DeclineConnection)

				// Authenticated: complete or cancel an active connection (either party).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.request")).
					Patch("/mentorship/{id}/complete", mentorshipHandlers.CompleteConnection)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.request")).
					Patch("/mentorship/{id}/cancel", mentorshipHandlers.CancelConnection)

				// Admin: list all connections and override status.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.manage")).
					Get("/admin/mentorship/connections", mentorshipHandlers.ListAllConnections)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.manage")).
					Patch("/admin/mentorship/connections/{id}", mentorshipHandlers.AdminUpdateConnection)

				// §102 2026-11-28 — member mentor applications. The /me
				// routes accept either node: members carry mentorship.apply,
				// elevated roles carry mentorship.become_mentor — the GET is
				// the eligibility probe every become-mentor surface calls.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "mentorship.apply", "mentorship.become_mentor")).
					Get("/me/mentor-application", mentorshipHandlers.GetMyMentorApplication)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "mentorship.apply", "mentorship.become_mentor"), mw.RateLimit(vkClient.Redis(), "moderate")).
					Post("/me/mentor-application", mentorshipHandlers.ApplyForMentorship)

				// Admin: mentor-application review queue (approve grants the
				// mentors group; decline on an approved row revokes it).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.manage")).
					Get("/admin/mentorship/applications", mentorshipHandlers.ListMentorApplications)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.manage")).
					Post("/admin/mentorship/applications/{id}/approve", mentorshipHandlers.ApproveMentorApplication)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mentorship.manage")).
					Post("/admin/mentorship/applications/{id}/decline", mentorshipHandlers.DeclineMentorApplication)
			})

			// Documentation System routes (Section 44)
			// Public: read published pages for an audience
			r.Get("/docs/{audience}", docsHandlers.ListDocPages)
			r.Get("/docs/{audience}/{slug}", docsHandlers.GetDocPage)
			// Public docs nav + search (P5.6 — Task 3)
			r.Get("/docs/nav", docsHandlers.ListDocNav)
			r.Get("/docs/search", docsHandlers.SearchDocPages)
			// Aggregate summaries for the docs landing changelog — one call
			// across all requester-accessible audiences (replaces N+1 fan-out).
			r.Get("/docs/summaries", docsHandlers.ListDocSummaries)
			// Public lookup endpoints used by the docs app and admin UI (DOC-009).
			// DOC-007: audience-gates returned from backend so the docs app mirrors RBAC exactly.
			r.Get("/docs/audience-gates", docsHandlers.ListDocAudienceGates)
			r.Get("/docs/audiences", docsHandlers.ListDocAudiences)
			// DOC-011: authenticated helpful-vote feedback for doc pages.
			// §44 amendment 2: per-user vote records — GET returns counts + the
			// caller's vote; POST upserts idempotently.
			r.Get("/docs/{audience}/{slug}/feedback", docsHandlers.GetDocFeedback)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/docs/{audience}/{slug}/feedback", docsHandlers.SubmitDocPageFeedback)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).Get("/docs/statuses", docsHandlers.ListDocStatuses)

			// Admin docs page list/detail (P5.6 — Task 3, catalog paths)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Get("/admin/docs/pages", docsHandlers.ListAllDocPages)
			// §44 amendment 2: editor draft preview — by-slug lookup, any status.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Get("/admin/docs/page", docsHandlers.GetAdminDocPageBySlug)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Get("/admin/docs/pages/{id}", docsHandlers.GetAdminDocPage)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Post("/admin/docs/pages", docsHandlers.CreateDocPage)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Patch("/admin/docs/pages/{id}", docsHandlers.UpdateDocPage)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Post("/admin/docs/pages/{id}/move", docsHandlers.MoveDocPage)
			// Soft delete by default; ?force=true hard-deletes a trashed row —
			// gated by admin.hard_delete via rbac.RequireForceDelete (Rule 11).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin"), rbac.RequireForceDelete(rbacResolver)).
				Delete("/admin/docs/pages/{id}", docsHandlers.DeleteDocPage)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Post("/admin/docs/pages/{id}/restore", docsHandlers.RestoreDocPage)
			// Doc page approve/publish (§44 — dedicated handlers with reviewer tracking)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Post("/admin/docs/pages/{id}/approve", docsHandlers.ApproveDocPage)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Post("/admin/docs/pages/{id}/publish", docsHandlers.PublishDocPage)
			// Revision history (§44 amendment 5 — view/restore/delete/clear)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Get("/admin/docs/pages/{id}/revisions", docsHandlers.ListDocPageRevisions)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Delete("/admin/docs/pages/{id}/revisions", docsHandlers.ClearDocRevisions)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Post("/admin/docs/pages/{id}/revisions/{revId}/restore", docsHandlers.RestoreDocRevision)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Get("/admin/docs/revisions/{revId}", docsHandlers.GetDocRevision)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Delete("/admin/docs/revisions/{revId}", docsHandlers.DeleteDocRevision)
			// AI doc generation (P5.6 — Task 3 — stub, delegates to ai/generate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "docs.admin")).
				Post("/admin/docs/ai-generate", aiHandlers.HandleGenerate)

			// Japa Academy routes (Section 36)
			// Gated by feature.academy flag (default: false).
			r.With(features.Gate(featureChecker, "feature.academy")).Group(func(r chi.Router) {
				// Public: view published tracks (catalog: /academy/*)
				r.Get("/academy/tracks", academyHandlers.ListPublishedTracks)
				r.Get("/academy/tracks/{slug}", academyHandlers.GetTrackDetail)
				r.Get("/academy/tracks/{trackSlug}/modules/{moduleSlug}/lessons/{lessonSlug}", academyHandlers.GetLesson)

				// Authenticated: enrollment, progress and certificates
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/academy/tracks/{id}/enroll", academyHandlers.EnrollInTrack)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/academy/lessons/{id}", academyHandlers.GetLessonByID)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/academy/lessons/{id}/progress", academyHandlers.UpdateProgress)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/academy/lessons/{id}/complete", academyHandlers.CompleteLesson)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/academy/progress/{trackId}", academyHandlers.GetTrackProgress)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/certificates", academyHandlers.GetMyCertificates)
				// /me/enrollments: any authenticated user can list their own
				// academy_enrollments — the handler filters by user.UserID, so no
				// academy-specific RBAC node is needed. The previous
				// university.enrollment.view_own gate caused 403 for regular
				// Academy users, breaking the track-detail enrollment state fetch.
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/me/enrollments", academyHandlers.ListMyEnrollments)

				// Quizzes
				r.Get("/academy/quizzes/{id}", academyHandlers.GetQuiz)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).Post("/academy/quizzes/{id}/submit", academyHandlers.SubmitQuiz)

				// Certificates (public detail + download — catalog: /certificates/:id)
				r.Get("/certificates/{id}", academyHandlers.GetCertificateDetail)
				r.Get("/certificates/{id}/download", academyHandlers.DownloadCertificate)

				// Track reviews (catalog: POST|GET /academy/tracks/{id}/reviews)
				// AUDIT-FRESH-DEAD-NODES: wired academy.review.create RBAC gate.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.review.create")).Post("/academy/tracks/{id}/reviews", academyHandlers.CreateTrackReview)
				r.Get("/academy/tracks/{id}/reviews", academyHandlers.ListTrackReviews)
			})

			// Japa Academy creator-economy routes (ADR-063).
			// Instructor lifecycle
			// AUDIT-FRESH-DEAD-NODES: wired academy.instructor.apply RBAC gate.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.instructor.apply")).Post("/academy/instructor/apply", creatorHandlers.Apply)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/academy/instructor/me", creatorHandlers.GetMyInstructorProfile)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Patch("/academy/instructor/me", creatorHandlers.UpdateMyInstructorProfile)
			r.Get("/academy/instructors/{id}", creatorHandlers.GetPublicInstructor)

			// Creator track management
			// AUDIT-FRESH-DEAD-NODES: wired academy.course.create/submit RBAC gates (BUG-011).
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/academy/my/tracks", creatorHandlers.ListMyTracks)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.create")).Post("/academy/my/tracks", creatorHandlers.CreateMyTrack)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Patch("/academy/my/tracks/{id}", creatorHandlers.UpdateMyTrack)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.submit")).Post("/academy/my/tracks/{id}/submit", creatorHandlers.SubmitMyTrack)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/academy/my/tracks/{id}/stats", creatorHandlers.GetMyTrackStats)

			// Creator curriculum authoring (ADR-063): modules, lessons, and
			// quiz questions on the instructor's own tracks. Platform admins
			// bypass the ownership check inside the service.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.create")).Get("/academy/my/tracks/{id}/curriculum", creatorHandlers.GetMyCurriculum)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.create")).Post("/academy/my/tracks/{id}/modules", creatorHandlers.CreateMyModule)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.create")).Patch("/academy/my/modules/{id}", creatorHandlers.UpdateMyModule)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.create")).Delete("/academy/my/modules/{id}", creatorHandlers.DeleteMyModule)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.create")).Post("/academy/my/modules/{id}/lessons", creatorHandlers.CreateMyLesson)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.create")).Patch("/academy/my/lessons/{id}", creatorHandlers.UpdateMyLesson)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.create")).Delete("/academy/my/lessons/{id}", creatorHandlers.DeleteMyLesson)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.create")).Get("/academy/my/lessons/{id}/questions", creatorHandlers.ListMyQuizQuestions)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.create")).Put("/academy/my/lessons/{id}/questions", creatorHandlers.ReplaceMyQuizQuestions)

			// Marketplace catalog
			r.Get("/academy/catalog", creatorHandlers.ListCatalog)
			// Catalog option lists are registered before the {slug} route so the
			// literal path /options is matched first (Rule 16).
			r.Get("/academy/catalog/options", creatorHandlers.GetCatalogOptions)
			r.Get("/academy/catalog/{slug}", creatorHandlers.GetCatalogTrack)

			// Earnings & payouts
			// AUDIT-FRESH-DEAD-NODES: wired academy.payout.view_own RBAC gate on both endpoints (BUG-013).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.payout.view_own")).Get("/academy/my/earnings", creatorHandlers.GetMyEarnings)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.payout.view_own")).Get("/academy/my/payouts", creatorHandlers.GetMyPayouts)

			// Content-country preference (ADR-064 geo personalization)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Patch("/me/preferences/content-country", usersHandlers.UpdateMyContentCountry)

			// Admin: Academy management (catalog: /admin/academy/*)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.instructor.approve")).
				Get("/admin/academy/instructors", creatorHandlers.AdminListInstructors)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.instructor.approve")).
				Get("/admin/academy/instructors/{id}", creatorHandlers.AdminGetInstructor)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.instructor.approve")).
				Post("/admin/academy/instructors/{id}/approve", creatorHandlers.AdminApproveInstructor)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.instructor.approve")).
				Post("/admin/academy/instructors/{id}/reject", creatorHandlers.AdminRejectInstructor)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.instructor.manage")).
				Post("/admin/academy/instructors/{id}/suspend", creatorHandlers.AdminSuspendInstructor)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.instructor.manage")).
				Post("/admin/academy/instructors/{id}/reinstate", creatorHandlers.AdminReinstateInstructor)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.instructor.manage")).
				Delete("/admin/academy/instructors/{id}", creatorHandlers.AdminDeleteInstructor)
			// BUG-002: PATCH instructor tier/commission override.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.instructor.manage")).
				Patch("/admin/academy/instructors/{id}", creatorHandlers.AdminUpdateInstructor)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.approve")).
				Get("/admin/academy/tracks/pending", creatorHandlers.AdminListPendingTracks)
			// BUG-002: GET all tracks (not just pending).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.approve")).
				Get("/admin/academy/tracks", creatorHandlers.AdminListAllTracks)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.approve")).
				Get("/admin/academy/tracks/{id}", creatorHandlers.AdminGetTrack)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.approve")).
				Post("/admin/academy/tracks/{id}/approve", creatorHandlers.AdminApproveTrack)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.approve")).
				Post("/admin/academy/tracks/{id}/unpublish", creatorHandlers.AdminUnpublishTrack)
			// BUG-002: POST reject track.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.approve")).
				Post("/admin/academy/tracks/{id}/reject", creatorHandlers.AdminRejectTrack)
			// BUG-012: POST feature/unfeature track (wires academy.course.feature node).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.course.feature")).
				Post("/admin/academy/tracks/{id}/feature", creatorHandlers.AdminFeatureTrack)
			// BUG-014: read-only payout endpoints gated by view_all, not the write process node.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.payout.view_all")).
				Get("/admin/academy/payouts", creatorHandlers.AdminListPayouts)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.payout.view_all")).
				Get("/admin/academy/payouts/{id}", creatorHandlers.AdminGetPayout)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.payout.process"),
				mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
				Post("/admin/academy/payouts/{id}/process", creatorHandlers.AdminProcessPayout)
			// BUG-002: POST fail payout.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.payout.process")).
				Post("/admin/academy/payouts/{id}/fail", creatorHandlers.AdminFailPayout)

			// Admin: revenue-split audit viewer (ADR-063 §9, read-only)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.revenue.list")).
				Get("/admin/academy/revenue-splits", creatorHandlers.AdminListRevenueSplits)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.revenue.view")).
				Get("/admin/academy/revenue-splits/{id}", creatorHandlers.AdminGetRevenueSplit)

			// Admin: track categories CRUD (ADR-063 §9.1)
			// Ref: japaconnect-engineering/sections/36-academy-platform.md (Track categories)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.category.manage")).
				Get("/admin/academy/categories", creatorHandlers.AdminListCategories)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.category.manage")).
				Post("/admin/academy/categories", creatorHandlers.AdminCreateCategory)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.category.manage")).
				Get("/admin/academy/categories/{id}", creatorHandlers.AdminGetCategory)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.category.manage")).
				Patch("/admin/academy/categories/{id}", creatorHandlers.AdminUpdateCategory)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.category.manage")).
				Delete("/admin/academy/categories/{id}", creatorHandlers.AdminDeleteCategory)

			// Public: active track categories for catalog dropdown (no auth required)
			r.Get("/academy/categories", creatorHandlers.PublicListActiveCategories)

			// Admin: CRUD for tracks, modules, lessons (curriculum management)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Get("/admin/academy/curriculum/tracks", academyHandlers.ListAllTracks)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Post("/admin/academy/curriculum/tracks", academyHandlers.CreateTrack)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Patch("/admin/academy/curriculum/tracks/{id}", academyHandlers.UpdateTrack)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Delete("/admin/academy/curriculum/tracks/{id}", academyHandlers.DeleteTrack)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Post("/admin/academy/curriculum/tracks/{trackId}/modules", academyHandlers.CreateModule)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Patch("/admin/academy/curriculum/modules/{id}", academyHandlers.UpdateModule)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Delete("/admin/academy/curriculum/modules/{id}", academyHandlers.DeleteModule)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Post("/admin/academy/curriculum/modules/{moduleId}/lessons", academyHandlers.CreateLesson)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Patch("/admin/academy/curriculum/lessons/{id}", academyHandlers.UpdateLesson)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Delete("/admin/academy/curriculum/lessons/{id}", academyHandlers.DeleteLesson)

			// Admin: flat list endpoints for DataTables
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Get("/admin/academy/curriculum/modules", academyHandlers.ListAllModules)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Get("/admin/academy/curriculum/lessons", academyHandlers.ListAllLessons)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Get("/admin/academy/curriculum/tracks/{trackId}/modules", academyHandlers.ListModulesByTrack)

			// Page Builder admin CRUD routes (Section 16 — Page Builder)
			// Page-type catalog (Rule 16 — no hardcoded option lists).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.manage")).
				Get("/admin/pagebuilder/page-types", pagebuilderHandlers.ListPageTypes)
			// Widget config catalog (Rule 16 — no hardcoded option lists).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "widgets.manage")).
				Get("/admin/pagebuilder/widget-config-options", adminHandlers.GetWidgetConfigOptions)

			// Blocks
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.blocks.manage")).
				Get("/admin/pagebuilder/blocks", pagebuilderHandlers.ListBlocks)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.blocks.manage")).
				Get("/admin/pagebuilder/blocks/{id}", pagebuilderHandlers.GetBlock)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.blocks.manage")).
				Post("/admin/pagebuilder/blocks", pagebuilderHandlers.CreateBlock)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.blocks.manage")).
				Patch("/admin/pagebuilder/blocks/{id}", pagebuilderHandlers.UpdateBlock)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.blocks.manage")).
				Delete("/admin/pagebuilder/blocks/{id}", pagebuilderHandlers.DeleteBlock)

			// Templates
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.templates.manage")).
				Get("/admin/page-templates", pagebuilderHandlers.ListTemplates)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.templates.manage")).
				Get("/admin/page-templates/{id}", pagebuilderHandlers.GetTemplate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.templates.manage")).
				Post("/admin/page-templates", pagebuilderHandlers.CreateTemplate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.templates.manage")).
				Patch("/admin/page-templates/{id}", pagebuilderHandlers.UpdateTemplate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.templates.manage")).
				Delete("/admin/page-templates/{id}", pagebuilderHandlers.DeleteTemplate)

			// Themes
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.themes.manage")).
				Get("/admin/pagebuilder/themes", pagebuilderHandlers.ListThemes)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.themes.manage")).
				Get("/admin/pagebuilder/themes/{id}", pagebuilderHandlers.GetTheme)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.themes.manage")).
				Post("/admin/pagebuilder/themes", pagebuilderHandlers.CreateTheme)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.themes.manage")).
				Patch("/admin/pagebuilder/themes/{id}", pagebuilderHandlers.UpdateTheme)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.themes.manage")).
				Delete("/admin/pagebuilder/themes/{id}", pagebuilderHandlers.DeleteTheme)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pagebuilder.themes.manage")).
				Post("/admin/pagebuilder/themes/{id}/default", pagebuilderHandlers.SetDefaultTheme)

			// Pages
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.manage")).
				Get("/admin/pages", pagebuilderHandlers.ListPages)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.manage")).
				Get("/admin/pages/{id}", pagebuilderHandlers.GetPage)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.manage")).
				Post("/admin/pages", pagebuilderHandlers.CreatePage)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.manage")).
				Patch("/admin/pages/{id}", pagebuilderHandlers.UpdatePage)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.manage")).
				Delete("/admin/pages/{id}", pagebuilderHandlers.DeletePage)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.publish")).
				Post("/admin/pages/{id}/publish", pagebuilderHandlers.PublishPage)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.publish")).
				Post("/admin/pages/{id}/archive", pagebuilderHandlers.ArchivePage)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.manage")).
				Patch("/admin/pages/{id}/blocks/reorder", pagebuilderHandlers.ReorderBlocks)

			// Public page endpoint (no auth required)
			r.Get("/pages/{slug}", pagebuilderHandlers.GetPublishedPage)

			// ── Sidebars — Sidebar Management System (Section 59, ADR-066) ──
			// Replaces the deprecated pagebuilder sidebar routes.

			// Admin: sidebar CRUD (requires sidebars.manage permission)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sidebars.manage")).
				Get("/admin/sidebars", sidebarHandlers.ListSidebars)
			// Sidebar option catalog (Rule 16 — no hardcoded option lists).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sidebars.manage")).
				Get("/admin/sidebars/options", sidebarHandlers.GetSidebarOptions)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sidebars.manage")).
				Post("/admin/sidebars", sidebarHandlers.CreateSidebar)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sidebars.manage")).
				Get("/admin/sidebars/{id}", sidebarHandlers.GetSidebar)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sidebars.manage")).
				Patch("/admin/sidebars/{id}", sidebarHandlers.UpdateSidebar)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sidebars.manage")).
				Delete("/admin/sidebars/{id}", sidebarHandlers.DeleteSidebar)
			// Admin: sidebar widget CRUD
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sidebars.manage")).
				Post("/admin/sidebars/{id}/widgets", sidebarHandlers.CreateSidebarWidget)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sidebars.manage")).
				Patch("/admin/sidebars/{id}/widgets/{widgetId}", sidebarHandlers.UpdateSidebarWidget)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sidebars.manage")).
				Delete("/admin/sidebars/{id}/widgets/{widgetId}", sidebarHandlers.DeleteSidebarWidget)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sidebars.manage")).
				Post("/admin/sidebars/{id}/widgets/reorder", sidebarHandlers.ReorderSidebarWidgets)

			// Public: sidebar widget type registry (no auth required).
			r.Get("/sidebars/widget-types", sidebarHandlers.ListWidgetTypes)

			// Public: resolve sidebar for current page. OptionalAuth enriches the
			// request with the caller's identity when a Bearer token is present
			// (it never rejects), so authenticated users see authenticated-visibility
			// sidebars/widgets while guests still receive public ones.
			r.With(auth.OptionalAuth(kr, vkClient.Redis())).
				Get("/sidebars/resolve", sidebarHandlers.Resolve)

			// Admin widget configurations CRUD (Section 16 — widget_configurations).
			// Gates on widgets.manage RBAC node (migration 000412).
			r.Group(func(r chi.Router) {
				r.Use(auth.RequireAuth(kr, vkClient.Redis()))
				r.Use(rbac.RequirePermission(rbacResolver, "widgets.manage"))
				r.Get("/admin/widgets", widgetHandlers.ListWidgets)
				r.Get("/admin/widgets/{id}", widgetHandlers.GetWidget)
				r.Post("/admin/widgets", widgetHandlers.CreateWidget)
				r.Patch("/admin/widgets/{id}", widgetHandlers.UpdateWidget)
				r.Delete("/admin/widgets/{id}", widgetHandlers.DeleteWidget)
			})

			// Platform Settings (admin)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).
				Get("/admin/settings", adminHandlers.ListSettings)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).
				Put("/admin/settings/{category}", adminHandlers.UpdateSettings)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).
				Post("/admin/settings/{category}/reset", adminHandlers.ResetSettings)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).
				Post("/admin/settings/{category}/reset/{key}", adminHandlers.ResetSetting)

			// Template Literals admin CRUD
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.literals.manage")).
				Get("/admin/literals", adminHandlers.ListLiterals)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.literals.manage")).
				Post("/admin/literals", adminHandlers.CreateLiteral)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.literals.manage")).
				Get("/admin/literals/{id}", adminHandlers.GetLiteral)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.literals.manage")).
				Patch("/admin/literals/{id}", adminHandlers.UpdateLiteral)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.literals.manage"), rbac.RequireForceDelete(rbacResolver)).
				Delete("/admin/literals/{id}", adminHandlers.DeleteLiteral)

			// RBAC Management routes (admin)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.rbac.manage")).
				Get("/admin/user-groups", rbacHandlers.ListGroups)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.rbac.manage")).
				Post("/admin/user-groups", rbacHandlers.CreateGroup)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.rbac.manage")).
				Delete("/admin/user-groups/{id}", rbacHandlers.DeleteGroup)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.rbac.manage")).
				Get("/admin/user-groups/{id}/members", rbacHandlers.ListGroupMembers)
			// AUDIT-RULE6: AddGroupMember/RemoveGroupMember mutate user_group
			// membership → RequirePermissionWithInvalidation signals that the
			// handler must call InvalidatePermCache for the target user (Rule 6).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "admin.rbac.manage")).
				Post("/admin/user-groups/{id}/members", rbacHandlers.AddGroupMember)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "admin.rbac.manage")).
				Delete("/admin/user-groups/{id}/members/{userId}", rbacHandlers.RemoveGroupMember)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.rbac.manage")).
				Get("/admin/permissions", rbacHandlers.ListPermissions)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.rbac.manage")).
				Get("/admin/roles", rbacHandlers.ListRoles)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.rbac.manage")).
				Post("/admin/roles", rbacHandlers.CreateRole)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.rbac.manage")).
				Get("/admin/roles/{id}/permissions", rbacHandlers.ListRolePermissions)
			// AUDIT-RULE6: AssignPermissionToRole mutates role_permissions →
			// RequirePermissionWithInvalidation signals handler must invalidate
			// affected users' caches (Rule 6).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "admin.rbac.manage")).
				Post("/admin/roles/{id}/permissions", rbacHandlers.AssignPermissionToRole)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.rbac.manage")).
				Get("/admin/user-groups/{id}/roles", rbacHandlers.ListGroupRoles)
			// AUDIT-RULE6: AssignRoleToGroup mutates user_role_assignments →
			// RequirePermissionWithInvalidation signals handler must invalidate
			// affected group members' caches (Rule 6).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "admin.rbac.manage")).
				Post("/admin/user-groups/{id}/roles", rbacHandlers.AssignRoleToGroup)
			// AUDIT-RULE6: role detach mutates group_roles → members' caches
			// are invalidated inside the store (Rule 6).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "admin.rbac.manage")).
				Delete("/admin/user-groups/{id}/roles/{roleId}", rbacHandlers.RemoveRoleFromGroup)
			// Additive grant: merge permission keys into the group's role
			// without replacing existing grants (PATCH = full-set replace).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "admin.rbac.manage")).
				Post("/admin/user-groups/{id}/permissions", rbacHandlers.AddGroupPermissions)

			// GetUserPermissions resolves the CALLER's own permission set (no admin
			// gate in the handler itself) — was never registered as a route, so the
			// admin panel's fetchPermissions() has been silently 404ing and falling
			// back to an empty permission set. Wired here at /me/permissions.
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/me/permissions", rbacHandlers.GetUserPermissions)

			// API scopes (public — for developer portal scope selection)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/developer/scopes", rbacHandlers.ListScopes)

			// Admin Moderation routes
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Get("/admin/moderation-queue", adminHandlers.ListModeration)
			// Moderation option catalog (Rule 16 — no hardcoded option lists).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Get("/admin/moderation/options", adminHandlers.GetModerationOptions)
			// Generic admin catalog (Rule 16 — centralised backend option lists).
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/admin/catalogs/{name}", adminHandlers.GetCatalog)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Post("/admin/moderation-queue/bulk", adminHandlers.BulkModeration)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Post("/admin/moderation-queue/{id}/appeal", adminHandlers.AppealModeration)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Patch("/admin/moderation-queue/{id}", adminHandlers.ModerateItem)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "moderation.alerts.manage")).
				Get("/admin/moderation/alerts", adminHandlers.ListModerationAlerts)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "moderation.alerts.manage")).
				Post("/admin/moderation/alerts/{id}/acknowledge", adminHandlers.AcknowledgeModerationAlert)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "moderation.alerts.manage")).
				Post("/admin/moderation/alerts/{id}/resolve", adminHandlers.ResolveModerationAlert)
			// BUG-010: moderator removal-by-status for comments (Section 49).
			// Sets status='removed' + removed_by + removed_reason; the row stays
			// visible for audit, unlike a soft-delete.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "comments.delete_any")).
				Post("/admin/comments/{id}/remove", commentsHandlers.RemoveComment)

			// Admin Broadcast route
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.broadcast")).
				Post("/admin/broadcasts", adminHandlers.Broadcast)

			// ═══════════════════════════════════════════════════════════
			// P5.6 — Batch route wiring for CATALOG_ONLY routes
			// ═══════════════════════════════════════════════════════════

			// Task 4: Notifications admin — notification type CRUD
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "notifications.manage")).
				Get("/admin/notification-types", notificationHandlers.AdminListNotificationTypes)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "notifications.manage")).
				Post("/admin/notification-types", notificationHandlers.CreateNotificationType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "notifications.manage")).
				Patch("/admin/notification-types/{key}", notificationHandlers.UpdateNotificationType)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "notifications.manage")).
				Delete("/admin/notification-types/{key}", notificationHandlers.DeleteNotificationType)
			// Broadcasts (P5.6 — Task 4)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.broadcast")).
				Get("/admin/broadcasts", adminHandlers.ListBroadcasts)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.broadcast")).
				Delete("/admin/broadcasts/{id}", adminHandlers.DeleteBroadcast)
			// BUG-010: send-by-id loads the stored draft — separate handler,
			// not the create path (which builds a new broadcast from the body).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.broadcast")).
				Post("/admin/broadcasts/{id}/send", adminHandlers.SendBroadcast)

			// Task 5: Tickets admin — PATCH ticket-types
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tickets.type.manage")).
				Patch("/admin/ticket-types/{id}", ticketHandlers.UpdateTicketType)

			// Task 6: RBAC admin — DELETE/PATCH roles, PATCH user-groups
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.rbac.manage")).
				Delete("/admin/roles/{id}", rbacHandlers.DeleteRole)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.rbac.manage")).
				Patch("/admin/roles/{id}", rbacHandlers.UpdateRole)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.rbac.manage")).
				Patch("/admin/roles/{id}/permissions", rbacHandlers.SetRolePermissions)
			// AUDIT-RULE6: revoking one node mutates role_permissions → members'
			// caches are invalidated inside the store (Rule 6).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "admin.rbac.manage")).
				Delete("/admin/roles/{id}/permissions/{key}", rbacHandlers.RemovePermissionFromRole)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.rbac.manage")).
				Patch("/admin/user-groups/{id}", rbacHandlers.UpdateGroup)

			// Task 8: Webhooks — already wired above

			// Task 9: Media admin — already wired above

			// Task 10: Organizations admin — verify
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Post("/admin/organizations/{id}/verify", adminHandlers.VerifyOrganization)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Delete("/admin/organizations/{id}/verify", adminHandlers.UnverifyOrganization)

			// §07 Verification Requests — profile badge grant/revoke (two-step:
			// the verification-request review only approves; these grant).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Post("/admin/users/{id}/verify", adminHandlers.VerifyUser)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Delete("/admin/users/{id}/verify", adminHandlers.UnverifyUser)
			// §07 space badge grant/revoke (same two-step flow — the
			// verification-request review only approves; these grant).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Post("/admin/spaces/{id}/verify", adminHandlers.VerifySpace)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Delete("/admin/spaces/{id}/verify", adminHandlers.UnverifySpace)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Post("/admin/organizations/{id}/claim", adminHandlers.ClaimOrganization)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Get("/admin/organizations/pending-claims", adminHandlers.ListPendingOwnershipClaims)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Get("/admin/organizations/claims/{id}/submission", adminHandlers.GetClaimFormSubmission)

			// Organizations admin CRUD
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Get("/admin/organizations", orgHandlers.AdminListOrganizations)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Get("/admin/organizations/{id}", orgHandlers.AdminGetOrganization)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Post("/admin/organizations", orgHandlers.AdminCreateOrganization)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Patch("/admin/organizations/{id}", orgHandlers.AdminUpdateOrganization)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation"), rbac.RequireForceDelete(rbacResolver)).
				Delete("/admin/organizations/{id}", orgHandlers.AdminDeleteOrganization)
			// Restore reverses a soft delete (deleted_at → NULL).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Post("/admin/organizations/{id}/restore", orgHandlers.AdminRestoreOrganization)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Get("/admin/organizations/{id}/members", orgHandlers.AdminListMembers)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Get("/admin/organizations/{id}/invitations", orgHandlers.AdminListInvitations)

			// Task 12: Spaces admin extras
			// Admin spaces CRUD (reuses the platform-scoped space handlers; the
			// admin's resolved platform scopes the listing).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.admin")).
				Get("/admin/spaces", spaceHandlers.AdminListSpaces)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.admin")).
				Get("/admin/spaces/{id}", spaceHandlers.AdminGetSpace)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.admin")).
				Get("/admin/spaces/{id}/moderators", spaceHandlers.AdminListModerators)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.admin")).
				Post("/admin/spaces", spaceHandlers.CreateSpace)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.admin")).
				Patch("/admin/spaces/{id}", spaceHandlers.UpdateSpace)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.admin"), rbac.RequireForceDelete(rbacResolver)).
				Delete("/admin/spaces/{id}", spaceHandlers.DeleteSpace)
			// Per-space join-request queue — RequireSpacePermission resolves
			// spaces.moderate per space so the space owner and assigned
			// moderators can work their queue (not just platform moderators).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireSpacePermission(rbacResolver, "spaces.moderate")).
				Get("/admin/spaces/{id}/join-requests", spaceHandlers.ListJoinRequests)
			// Admin-wide join requests (across all spaces in the admin platform).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.moderate")).
				Get("/admin/join-requests", spaceHandlers.AdminListJoinRequests)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.moderate")).
				Post("/admin/join-requests/{id}/approve", spaceHandlers.AdminApproveJoinRequest)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.moderate")).
				Post("/admin/join-requests/{id}/reject", spaceHandlers.AdminRejectJoinRequest)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireSpacePermission(rbacResolver, "spaces.moderate")).
				Patch("/admin/spaces/{id}/join-requests/{uid}", spaceHandlers.UpdateJoinRequest)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "spaces.moderate")).
				Patch("/admin/spaces/{id}/status", spaceHandlers.UpdateSpaceStatus)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "spaces.moderator.assign")).
				Post("/admin/spaces/{id}/moderators", spaceHandlers.AdminAssignModerator)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "spaces.moderator.assign")).
				Delete("/admin/spaces/{id}/moderators/{moderator_id}", spaceHandlers.AdminRemoveModerator)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/spaces/{id}/analytics", spaceHandlers.GetSpaceAnalytics)
			// RequireSpacePermission resolves spaces.moderate per space so the
			// space owner and assigned moderators can reorder — parity with the
			// pin/unpin routes which already use RequireSpacePermission.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireSpacePermission(rbacResolver, "spaces.moderate")).
				Patch("/spaces/{id}/pinned/reorder", spaceHandlers.ReorderPinned)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).Get("/spaces/suggest-parents", spaceHandlers.SuggestParentSpaces)

			// Task 14: Academy curriculum admin extras
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Get("/admin/academy/curriculum/tracks/{id}/enrollments", academyHandlers.ListTrackEnrollments)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Post("/admin/academy/curriculum/tracks/{id}/publish", academyHandlers.PublishTrack)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "academy.admin.manage")).
				Post("/admin/academy/curriculum/tracks/{id}/unpublish", academyHandlers.UnpublishTrack)

			// Task 15: Payments/coupons admin + subscription
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.discount_codes.manage")).
				Patch("/admin/discount-codes/{id}", paymentHandlers.UpdateDiscountCode)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "payments.discount_codes.manage")).
				Get("/admin/discount-codes/{id}/usage", paymentHandlers.GetDiscountCodeUsage)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Delete("/subscriptions/{id}", paymentHandlers.DeleteSubscription)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
				Post("/me/subscription/reactivate", paymentHandlers.ReactivateSubscription)

			// Task 16: Advertising admin
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.campaign.manage")).
				Patch("/admin/ads/campaigns/{id}", adHandlers.UpdateCampaign)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ad.slot.manage")).
				Get("/admin/ads/slot-types/{id}", adHandlers.GetSlotType)

			// Task 18: Blog review queue + admin blog post management.
			// BUG-010: gated by feature.blog so disabling the blog feature hides
			// the admin surface too (matches the public /blog route group at
			// server.go:3072). Ref: §42 feature.blog.
			r.With(features.Gate(featureChecker, "feature.blog")).Group(func(r chi.Router) {
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.review.manage")).
					Get("/admin/blog/review-queue", blogHandlers.ListReviews)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.review.manage")).
					Post("/admin/blog/review-queue/{id}/approve", blogHandlers.ApproveReview)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.review.manage")).
					Post("/admin/blog/review-queue/{id}/reject", blogHandlers.RejectReview)
				// Admin blog post management (Section 24 blog extension).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.review.manage")).
					Get("/admin/blog", blogHandlers.AdminListPosts)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.review.manage")).
					Post("/admin/blog", blogHandlers.AdminCreatePost)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.review.manage")).
					Patch("/admin/blog/{id}", blogHandlers.AdminUpdatePost)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "blog.review.manage")).
					Delete("/admin/blog/{id}", blogHandlers.AdminDeletePost)
			})

			// Task 19: Analytics admin — domain-specific
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Get("/admin/analytics/content", analyticsHandlers.GetAdminContentAnalytics)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Get("/admin/analytics/revenue", analyticsHandlers.GetRevenueAnalytics)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Get("/admin/analytics/search", analyticsHandlers.GetSearchAnalytics)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Get("/admin/analytics/spaces", analyticsHandlers.GetSpaceAnalytics)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.admin")).
				Get("/admin/analytics/users", analyticsHandlers.GetUserAnalytics)

			// Task 20: GDPR admin
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gdpr.deletions.view")).
				Get("/admin/gdpr/deletion-requests", gdprHandlers.ListPendingDeletions)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gdpr.deletions.view")).
				Post("/admin/gdpr/deletion-requests/{id}/execute", gdprHandlers.ExecuteDeletion)
			// NOTE: GET /admin/gdpr/exports is registered earlier in the GDPR
			// routes block (gdpr.data_exports.view). Do not re-register here.

			// Task 21: Users admin moderation
			// AUDIT-RULE6: Ban/Unban insert/remove user_bans → handler must call
			// InvalidatePermCache for the target user (Rule 6).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "admin.moderation")).
				Post("/admin/users/{id}/ban", adminHandlers.BanUser)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "admin.moderation")).
				Delete("/admin/users/{id}/ban", adminHandlers.UnbanUser)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Get("/admin/users/{id}/bans", adminHandlers.ListUserBans)
			// AUDIT-RULE6: UpdateUserGroup changes users.user_group_id → handler
			// must call InvalidatePermCache for the target user (Rule 6).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "admin.rbac.manage")).
				Patch("/admin/users/{id}/group", adminHandlers.UpdateUserGroup)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Patch("/admin/users/{id}/status", adminHandlers.UpdateUserStatus)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Post("/admin/users/{id}/warn", adminHandlers.WarnUser)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Get("/admin/users/{id}/warnings", adminHandlers.ListUserWarnings)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Delete("/admin/users/{id}/warnings/{warningId}", adminHandlers.DeleteUserWarning)

			// Granular ban system
			// AUDIT-RULE6: Restrict/LiftRestriction/LiftAllRestrictions mutate
			// user_operation_bans → handler must call InvalidatePermCache (Rule 6).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "admin.moderation")).
				Post("/admin/users/{id}/restrict", adminHandlers.RestrictUser)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "admin.moderation")).
				Delete("/admin/users/{id}/restrict/{operation}", adminHandlers.LiftRestriction)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermissionWithInvalidation(rbacResolver, "admin.moderation")).
				Delete("/admin/users/{id}/restrict", adminHandlers.LiftAllRestrictions)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Get("/admin/users/{id}/restrictions", adminHandlers.ListRestrictions)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Post("/admin/users/{id}/suspend", adminHandlers.SuspendUser)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Post("/admin/users/{id}/warn-typed", adminHandlers.WarnUserTyped)

			// Task 22: Appeals admin (§22 — gated by moderation.appeal.review)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "moderation.appeal.review")).
				Get("/admin/appeals", adminHandlers.ListAppeals)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "moderation.appeal.review")).
				Get("/admin/appeals/{id}", adminHandlers.GetAppeal)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "moderation.appeal.review")).
				Patch("/admin/appeals/{id}", adminHandlers.UpdateAppeal)

			// Task 23: Content admin moderation
			// List/detail are read-only: admin.moderation (moderation surface)
			// or admin.content.view (read-only All Content page node, §03).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "admin.moderation", "admin.content.view")).
				Get("/admin/content", adminHandlers.ListContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "admin.moderation", "admin.content.view")).
				Get("/admin/content/{id}", contentHandlers.GetAdminContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.edit_any")).
				Patch("/admin/content/{id}", contentHandlers.UpdateContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.delete_any"), rbac.RequireForceDelete(rbacResolver)).
				Get("/admin/content/{id}/remove", adminHandlers.RemoveContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.delete_any"), rbac.RequireForceDelete(rbacResolver)).
				Post("/admin/content/{id}/remove", adminHandlers.RemoveContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "content.delete_any")).
				Post("/admin/content/{id}/restore", adminHandlers.RestoreContent)

			// Task 24: Affiliate admin commission rates
			r.With(features.Gate(featureChecker, "feature.affiliate_program")).Group(func(r chi.Router) {
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.admin.manage")).
					Get("/admin/affiliate-program/commission-rates", affiliateHandlers.GetCommissionRates)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.admin.manage")).
					Patch("/admin/affiliate-program/commission-rates", affiliateHandlers.UpdateCommissionRates)
			})

			// Affiliate enhancements: author revenue sharing + unregistered link detection
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.admin.manage")).
				Get("/admin/affiliate/scan-results", couponHandlers.ListAffiliateScanResults)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.admin.manage")).
				Patch("/admin/affiliate/scan-results/{id}", couponHandlers.ReviewAffiliateScanResult)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.admin.manage")).
				Get("/admin/affiliate/commissions", couponHandlers.ListAffiliateCommissions)
			// AUDIT-BE-TASK-001 / audit route-diff: RecordAffiliateCommission was
			// fully implemented (handler + service + task enqueue) but never
			// registered as a route, so admins could never record an external
			// commission and the affiliate:credit_author_commission task never fired.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.admin.manage")).
				Post("/admin/affiliate/commissions", couponHandlers.RecordAffiliateCommission)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "affiliate.admin.manage")).
				Patch("/admin/affiliate/providers/{id}/author-commission", couponHandlers.UpdateProviderAuthorCommission)

			// Task 25: i18n AI translate
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "i18n.manage")).
				Post("/admin/i18n/strings/{id}/translate", aiHandlers.HandleTranslate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "i18n.manage")).
				Post("/admin/i18n/strings/ai-translate-batch", aiHandlers.HandleTranslate)

			// Task 26: Moderation queue assign + SEO validate
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.moderation")).
				Patch("/admin/moderation-queue/{id}/assign", adminHandlers.AssignModerationItem)
			// SEO validate is an admin utility (Section 26); gated by the same
			// admin.settings node the admin sidebar uses for /seo (apps/admin
			// +layout.svelte nav map), so the UI gate and backend gate agree.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "admin.settings")).
				Get("/admin/seo/validate/{id}", sitemapHandler.ValidateSEO)

			// Task 27: Pagebuilder admin extra + public pages
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.manage")).
				Post("/admin/pages/{id}/save-as-template", pagebuilderHandlers.SaveAsTemplate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.manage")).
				Post("/admin/pages/{id}/duplicate", pagebuilderHandlers.DuplicatePage)
			r.Get("/pages", pagebuilderHandlers.ListPublishedPages)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.manage")).
				Post("/pages", pagebuilderHandlers.CreatePage)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.manage")).
				Patch("/pages/{id}", pagebuilderHandlers.UpdatePage)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.manage")).
				Delete("/pages/{id}", pagebuilderHandlers.DeletePage)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pages.manage")).
				Patch("/pages/{id}/blocks", pagebuilderHandlers.ReorderBlocks)
			// Public widget render endpoint (Section 16 — Valkey-cached by
			// widget.cache_ttl_secs, key jc:widget:{id}).
			r.Get("/widgets/{id}", widgetHandlers.RenderWidget)

			// Task 28: Me additions
			// Ref: japaconnect-engineering/sections/50-user-dashboard-settings.md
			// /me/account updates username (30-day cooldown), email (re-verify),
			// display_name — distinct from /me/profile (avatar/bio/timezone).
			// Gated by user.account.manage_own (Section 50 line 263).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "user.account.manage_own")).
				Patch("/me/account", usersHandlers.UpdateMyAccount)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "api.keys.self_manage")).
				Get("/me/api-keys/{id}", publicAPIHandlers.GetAPIKey)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "api.keys.self_manage")).
				Patch("/me/api-keys/{id}", publicAPIHandlers.UpdateAPIKey)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Delete("/me/push-tokens/{id}", notificationHandlers.HandlePushUnsubscribeByID)

			// Task 29 / ADR-130: AI conversations — gated by feature.japabot +
			// OR admission (ai.context.use OR agent.use) matching unified
			// /ai/chat. The V2 handlers union ai_conversations with legacy
			// Honcho threads and fall back to the legacy path for non-UUID
			// ids.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.japabot"), rbac.RequireAnyPermission(rbacResolver, "ai.context.use", "agent.use")).
				Get("/ai/conversations", aiHandlers.HandleListConversationsV2)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.japabot"), rbac.RequireAnyPermission(rbacResolver, "ai.context.use", "agent.use")).
				Get("/ai/conversations/{id}", aiHandlers.HandleGetConversationV2)
			// ADR-130: soft-delete a unified conversation. Session audit rows
			// are unlinked, not deleted (Rule 11 carve-out).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.japabot"), rbac.RequireAnyPermission(rbacResolver, "ai.context.use", "agent.use")).
				Delete("/ai/conversations/{id}", aiHandlers.HandleDeleteConversation)

			// §103 AI Projects — CRUD + thread/session membership. Same gate
			// stack as the conversation routes (japabot + OR admission).
			projectGate := []func(http.Handler) http.Handler{
				auth.RequireAuth(kr, vkClient.Redis()),
				features.Gate(featureChecker, "feature.japabot"),
				rbac.RequireAnyPermission(rbacResolver, "ai.context.use", "agent.use"),
			}
			r.With(projectGate...).Put("/ai/conversations/{id}/project", aiHandlers.HandleAssignConversationProject)
			r.With(projectGate...).Put("/ai/agent/sessions/{id}/project", aiHandlers.HandleAssignSessionProject)
			r.With(projectGate...).Get("/ai/projects", aiHandlers.HandleListProjects)
			r.With(projectGate...).Post("/ai/projects", aiHandlers.HandleCreateProject)
			r.With(projectGate...).Get("/ai/projects/{id}", aiHandlers.HandleGetProject)
			r.With(projectGate...).Patch("/ai/projects/{id}", aiHandlers.HandleUpdateProject)
			r.With(projectGate...).Delete("/ai/projects/{id}", aiHandlers.HandleDeleteProject)

			// ADR-130: per-user AI preferences (default mode, tool/category
			// toggles). Same gate + OR admission as /ai/chat so users without
			// AI permission can't read or write preferences.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.japabot"), rbac.RequireAnyPermission(rbacResolver, "ai.context.use", "agent.use")).
				Get("/me/ai-preferences", aiHandlers.HandleGetAIPrefs)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.Gate(featureChecker, "feature.japabot"), rbac.RequireAnyPermission(rbacResolver, "ai.context.use", "agent.use")).
				Put("/me/ai-preferences", aiHandlers.HandlePutAIPrefs)

			// Task 33: Content public extras
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/content/{id}/analytics", analyticsHandlers.GetContentAnalytics)
			// BUG-001: /content/{id}/discussions is the thread-link feature
			// (Section 49 - list linked discussions / start a conversation), not
			// the plain comment list/create handlers.
			r.With(auth.OptionalAuth(kr, vkClient.Redis())).
				Get("/content/{id}/discussions", commentsHandlers.ListDiscussions)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.WithOperation(mw.OpDiscussion), opBanEnforce, rbac.RequirePermission(rbacResolver, "comments.create")).
				Post("/content/{id}/discussions", commentsHandlers.StartConversation)
			// Thread anchors — /thread/{slug} entity threads (tools, wiki
			// pages). Resolve is public-read like ListDiscussions; create
			// requires auth and reuses the comments.create permission since
			// an anchor is just a lazily-minted discussion row.
			r.With(auth.OptionalAuth(kr, vkClient.Redis())).
				Get("/threads/anchor/{entityType}/{entityKey}", commentsHandlers.ResolveAnchor)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight"), mw.WithOperation(mw.OpDiscussion), opBanEnforce, rbac.RequirePermission(rbacResolver, "comments.create")).
				Post("/threads/anchor", commentsHandlers.CreateAnchor)
			// NOTE: /content/{id}/react (POST+DELETE) and /content/{id}/spaces
			// (PATCH) are registered once in the main content route group above
			// (see "Singular reaction action routes"). They must not be
			// re-registered here — chi treats the second registration as a
			// duplicate and TestNoDuplicateRoutes fails.

			// Task 34: Users public extras
			// Profile Analytics dashboard — owner-only per JEOS §342 [auth, self].
			// RequireAuth blocks guests; the handler blocks non-owner users with
			// 403 analytics_forbidden. requireVisibleProfileUser still 404s for
			// banned/suspended/deleted users.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), requireVisibleProfileUser(usersService, "id")).
				Get("/users/{id}/analytics", usersHandlers.GetUserAnalytics)
			// Public profile Posts tab — author-scoped published+public content (was
			// wired to ListContent, which ignored {id} and returned all platform content).
			// Public per Section 32; gated to 404 non-active users.
			// §42: ScopeMiddleware attaches the caller scope so gated content
			// types are pruned from the public profile Posts tab per-caller.
			r.With(auth.OptionalAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker), requireVisibleProfileUser(usersService, "id")).
				Get("/users/{id}/content", contentHandlers.ListByAuthor)
			r.With(features.Gate(featureChecker, "feature.follow"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.toggle"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/users/{id}/follow", followHandlers.ToggleFollow)
			r.With(features.Gate(featureChecker, "feature.follow"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.toggle"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Delete("/users/{id}/follow", followHandlers.ToggleFollow)

			// Task 35: Suggestions/content — BUG-003: now uses pgvector similarity
			// (Section 53 "You might also like") instead of returning trending content.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), features.ScopeMiddleware(featureChecker)).
				Get("/suggestions/content", trendingHandlers.GetSuggestedContent)

			// ──────────────────────────────────────────────────────────────
			// V2 feature routes (Sections 61–76, ADRs 068, 070–085).
			// Each feature's toggle (e.g. jobs.enabled) is enforced inside the
			// handler via the service's feature_flags checker — scoped per §42
			// (surface/geo/audience/rollout), system_settings as fallback —
			// not via the feature.* flag gate, matching the RAG pattern (Section 69).
			// ──────────────────────────────────────────────────────────────

			// Section 63 — Jobs Board (ADR-081)
			// Public browse + auth apply + org admin CRUD + admin moderation.
			r.Get("/jobs", jobsHandlers.HandleFindJobs)
			// Public select-option source for the finder filters — the
			// /custom-field-groups surface is auth-gated (Rule 16).
			r.Get("/jobs/field-options", jobsHandlers.HandleFieldOptions)
			r.Get("/jobs/{slug}", jobsHandlers.HandleJobDetail)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "jobs.apply")).
				Post("/jobs/{id}/apply", jobsHandlers.HandleApply)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "jobs.apply")).
				Get("/me/jobs/applications", jobsHandlers.HandleMyApplications)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "jobs.apply")).
				Patch("/me/jobs/applications/{id}", jobsHandlers.HandleWithdrawApplication)
			// Org-scoped employer routes (Section 63).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "jobs.post")).
				Get("/org/{org_id}/jobs", jobsHandlers.HandleListOrgJobs)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "jobs.post")).
				Post("/org/{org_id}/jobs", jobsHandlers.HandleCreateJobListing)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "jobs.post")).
				Patch("/org/{org_id}/jobs/{id}", jobsHandlers.HandleUpdateJob)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "jobs.post")).
				Get("/org/{org_id}/jobs/{id}/applications", jobsHandlers.HandleListJobApplications)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "jobs.post")).
				Patch("/org/{org_id}/jobs/{id}/applications/{app_id}", jobsHandlers.HandleUpdateApplicationStatus)
			// Admin moderation (Section 63).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "jobs.manage")).
				Get("/admin/jobs", jobsHandlers.HandleAdminListJobs)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "jobs.manage")).
				Get("/admin/jobs/applications", jobsHandlers.HandleAdminListApplications)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "jobs.manage")).
				Patch("/admin/jobs/{id}/feature", jobsHandlers.HandleAdminToggleFeature)
			// Admin CRUD for job listings — jobs.manage
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "jobs.manage")).
				Patch("/admin/jobs/{id}", jobsHandlers.HandleAdminUpdateJob)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "jobs.manage")).
				Delete("/admin/jobs/{id}", jobsHandlers.HandleAdminDeleteJob)

			// Section 64 — Advanced Gamification (ADR-082)
			// Public/user surfaces are gated by the gamification.enabled feature
			// flag (ADR-042 — flag off → 404); the gamification.*_enabled
			// system_settings gate each sub-feature inside the handlers. Admin
			// CRUD routes stay ungated so admins can manage definitions while
			// the feature is off (same convention as calendar.enabled).
			r.With(features.Gate(featureChecker, "gamification.enabled")).Group(func(r chi.Router) {
				r.Get("/gamification/badges", gamificationHandlers.HandleListBadges)
				r.Get("/gamification/challenges", gamificationHandlers.HandleListChallenges)
				r.Get("/gamification/leaderboard", gamificationHandlers.HandleGetLeaderboard)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.view")).
					Get("/me/badges", gamificationHandlers.HandleMyBadges)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.view")).
					Get("/me/challenges", gamificationHandlers.HandleMyChallenges)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.view")).
					Get("/me/badge-collection", gamificationHandlers.HandleMyBadgeCollection)
				r.With(requireVisibleProfileByUsername(usersService)).Get("/users/{username}/badges", gamificationHandlers.HandleUserBadges)
			})
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_badges")).
				Get("/admin/gamification/badges", gamificationHandlers.HandleAdminListBadges)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_badges")).
				Post("/admin/gamification/badges", gamificationHandlers.HandleAdminCreateBadge)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_badges")).
				Patch("/admin/gamification/badges/{id}", gamificationHandlers.HandleAdminUpdateBadge)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_badges")).
				Delete("/admin/gamification/badges/{id}", gamificationHandlers.HandleAdminDeleteBadge)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.award_badge")).
				Post("/admin/gamification/badges/{id}/award", gamificationHandlers.HandleAdminAwardBadge)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_challenges")).
				Get("/admin/gamification/challenges", gamificationHandlers.HandleAdminListChallenges)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_challenges")).
				Post("/admin/gamification/challenges", gamificationHandlers.HandleAdminCreateChallenge)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_challenges")).
				Patch("/admin/gamification/challenges/{id}", gamificationHandlers.HandleAdminUpdateChallenge)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_challenges")).
				Delete("/admin/gamification/challenges/{id}", gamificationHandlers.HandleAdminDeleteChallenge)
			// Gamification v2 — award audit trail, seasons, tier metadata.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_badges")).
				Get("/admin/gamification/award-events", gamificationHandlers.HandleAdminListAwardEvents)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_badges")).
				Get("/admin/gamification/badge-groups", gamificationHandlers.HandleAdminListBadgeGroups)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_badges")).
				Get("/admin/gamification/seasons", gamificationHandlers.HandleAdminListSeasons)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_badges")).
				Post("/admin/gamification/seasons", gamificationHandlers.HandleAdminCreateSeason)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_badges")).
				Patch("/admin/gamification/seasons/{id}", gamificationHandlers.HandleAdminUpdateSeason)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_badges")).
				Delete("/admin/gamification/seasons/{id}", gamificationHandlers.HandleAdminDeleteSeason)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_badges")).
				Get("/admin/gamification/tiers", gamificationHandlers.HandleAdminListTiers)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_badges")).
				Post("/admin/gamification/tiers", gamificationHandlers.HandleAdminCreateTier)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_badges")).
				Patch("/admin/gamification/tiers/{id}", gamificationHandlers.HandleAdminUpdateTier)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "gamification.manage_badges")).
				Delete("/admin/gamification/tiers/{id}", gamificationHandlers.HandleAdminDeleteTier)

			// Section 65 — Content Import & Migration (ADR-083)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "import.use")).
				Post("/me/imports", contentImportHandlers.HandleStartImport)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "import.use")).
				Get("/me/imports", contentImportHandlers.HandleListImports)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "import.use")).
				Get("/me/imports/sources", contentImportHandlers.HandleListImportSources)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "import.use")).
				Get("/me/imports/{id}", contentImportHandlers.HandleGetImport)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "import.manage")).
				Get("/admin/imports", contentImportHandlers.HandleAdminListImports)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "import.manage")).
				Post("/admin/imports", contentImportHandlers.HandleAdminStartImport)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "import.manage")).
				Post("/admin/imports/{id}/retry", contentImportHandlers.HandleAdminRetryImport)

			// Section 66 — Advanced Analytics Dashboard (ADR-084)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.advanced")).
				Get("/admin/analytics/top-content", advancedAnalyticsHandlers.HandleTopContent)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.advanced")).
				Get("/admin/analytics/revenue-streams", advancedAnalyticsHandlers.HandleRevenueStreams)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.advanced")).
				Get("/admin/analytics/ads", advancedAnalyticsHandlers.HandleAdPerformance)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.advanced")).
				Get("/admin/analytics/newsletter", advancedAnalyticsHandlers.HandleNewsletterEngagement)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.advanced")).
				Get("/admin/analytics/retention", advancedAnalyticsHandlers.HandleRetention)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "analytics.export")).
				Get("/admin/analytics/export", advancedAnalyticsHandlers.HandleExport)

			// Section 67 — Travel Search & Compare (ADR-085)
			// Feature-flagged via features.Gate (returns 404 when disabled, ADR-042).
			r.With(features.Gate(featureChecker, "travel.enabled")).Group(func(r chi.Router) {
				r.Get("/travel/search/flights", travelHandlers.HandleSearchFlights)
				r.Get("/travel/search/hotels", travelHandlers.HandleSearchHotels)
				r.Get("/travel/locations", travelHandlers.HandleSearchLocations)
				r.Get("/travel/hotels", travelHandlers.HandleHotelDirectory)
				r.Get("/travel/airlines", travelHandlers.HandleAirlineDirectory)
				r.Get("/travel/providers", travelHandlers.HandlePublicListProviders)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "travel.manage")).
					Get("/admin/travel/providers", travelHandlers.HandleAdminListProviders)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "travel.manage")).
					Post("/admin/travel/providers", travelHandlers.HandleAdminCreateProvider)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "travel.manage")).
					Patch("/admin/travel/providers/{id}", travelHandlers.HandleAdminUpdateProvider)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "travel.manage")).
					Delete("/admin/travel/providers/{id}", travelHandlers.HandleAdminDeleteProvider)
			})

			// Section 68 — AI Persona System (ADR-068)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "persona.view", "persona.manage")).
				Get("/admin/personas", personasHandlers.HandleList)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "persona.manage"), mw.RateLimit(vkClient.Redis(), "mass_provision")).
				Post("/admin/personas", personasHandlers.HandleCreate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "persona.view", "persona.manage")).
				Get("/admin/personas/{id}", personasHandlers.HandleGet)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "persona.manage")).
				Patch("/admin/personas/{id}", personasHandlers.HandleUpdate)
			// §68 persona activity reads accept persona.view or persona.manage;
			// participation.view-only holders keep working via the OR gate.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "persona.view", "persona.manage", "participation.view")).
				Get("/admin/personas/{id}/activity", personasHandlers.HandleActivity)

			// Section 68 — Shared persona voices (ADR-114)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "persona.view", "persona.manage")).
				Get("/admin/persona-voices", personasHandlers.HandleListVoices)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "persona.manage")).
				Post("/admin/persona-voices", personasHandlers.HandleCreateVoice)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "persona.view", "persona.manage")).
				Get("/admin/persona-voices/{id}", personasHandlers.HandleGetVoice)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "persona.manage")).
				Patch("/admin/persona-voices/{id}", personasHandlers.HandleUpdateVoice)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "persona.manage")).
				Delete("/admin/persona-voices/{id}", personasHandlers.HandleDeleteVoice)

			// Section 75 — AI Content Studio (ADR-076)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "studio.view")).
				Get("/admin/studio/jobs", studioHandlers.HandleListJobs)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "studio.create")).
				Post("/admin/studio/jobs", studioHandlers.HandleCreateJob)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "studio.view")).
				Get("/admin/studio/jobs/{id}", studioHandlers.HandleGetJob)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "studio.manage")).
				Post("/admin/studio/jobs/{id}/retry", studioHandlers.HandleRetryJob)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "studio.manage")).
				Delete("/admin/studio/jobs/{id}", studioHandlers.HandleCancelJob)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "studio.view")).
				Get("/admin/studio/batches", studioHandlers.HandleListBatches)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "studio.create")).
				Post("/admin/studio/batches", studioHandlers.HandleCreateBatch)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "studio.view")).
				Get("/admin/studio/batches/{id}", studioHandlers.HandleGetBatch)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "studio.manage")).
				Post("/admin/studio/batches/{id}/retry", studioHandlers.HandleRetryBatch)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "studio.view")).
				Get("/admin/studio/personas", studioHandlers.HandlePersonas)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "studio.view")).
				Get("/admin/studio/content-types", studioHandlers.HandleContentTypes)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "studio.view")).
				Get("/admin/studio/stats", studioHandlers.HandleStats)

			// Section 104 — AI Content Campaigns
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "campaign.create")).
				Post("/admin/campaigns", campaignHandlers.HandleCreate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "campaign.view")).
				Get("/admin/campaigns", campaignHandlers.HandleList)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "campaign.view")).
				Get("/admin/campaigns/{id}", campaignHandlers.HandleGet)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "campaign.run")).
				Post("/admin/campaigns/{id}/run", campaignHandlers.HandleRun)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "campaign.retry")).
				Post("/admin/campaigns/items/{id}/retry", campaignHandlers.HandleRetry)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "campaign.cancel")).
				Post("/admin/campaigns/{id}/cancel", campaignHandlers.HandleCancel)

			// Section 76 — Participation Orchestration (ADR-077)
			// Admin queue/stats endpoints. The queue is the review surface
			// (participation.review, BUG-006); stats are read-only
			// (participation.view). Review approve/reject reuses
			// PATCH /admin/moderation-queue/:id (wired to content_reviews
			// in admin.ModerateItem, BUG-001).
			participationHandlers := participation.NewHandlers(database, participationService, settingsService, vkClient.Redis())
			participationHandlers.SetLiteralResolver(literalsCatalog) // §14: resolve {...} in participation responses
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "participation.review")).
				Get("/admin/participation/queue", participationHandlers.HandleQueue)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "participation.view")).
				Get("/admin/participation/stats", participationHandlers.HandleStats)

			// Section 122 — Next-Action Suggestions rule management (ADR-132).
			// Read routes accept view OR manage (view is the read subset).
			r.With(features.Gate(featureChecker, "next_actions.enabled")).Group(func(r chi.Router) {
				// A path may only be mounted once — apply the view/manage
				// split per method inside a single Route instead.
				r.Route("/admin/next-actions/rules", func(r chi.Router) {
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "nextactions.view", "nextactions.manage")).
						Get("/", nextActionsHandlers.ListRules)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "nextactions.view", "nextactions.manage")).
						Get("/{id}", nextActionsHandlers.GetRule)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "nextactions.manage")).
						Post("/", nextActionsHandlers.CreateRule)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "nextactions.manage")).
						Patch("/{id}", nextActionsHandlers.UpdateRule)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "nextactions.manage")).
						Delete("/{id}", nextActionsHandlers.DeleteRule)
				})
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "nextactions.view", "nextactions.manage")).
					Get("/admin/next-actions/predicates", nextActionsHandlers.Predicates)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "nextactions.view", "nextactions.manage")).
					Get("/admin/next-actions/vocab", nextActionsHandlers.Vocab)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "nextactions.view")).
					Get("/admin/next-actions/stats", nextActionsHandlers.Stats)
			})

			// Section 70 — Visa Document Checklist Generator (ADR-070)
			// Feature-flagged via features.Gate (returns 404 when disabled, ADR-042).
			r.With(features.Gate(featureChecker, "checklist.enabled")).Group(func(r chi.Router) {
				r.Get("/checklist/selector", checklistHandlers.HandleSelector)
				r.Get("/checklist/{guide_id}", checklistHandlers.HandleGetItems)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "checklist.use")).
					Get("/checklist/{guide_id}/progress", checklistHandlers.HandleGetProgress)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "checklist.use")).
					Patch("/checklist/{guide_id}/progress/{item_key}", checklistHandlers.HandleUpdateProgress)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "checklist.use")).
					Delete("/checklist/{guide_id}/progress", checklistHandlers.HandleResetProgress)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "checklist.manage")).
					Get("/admin/checklist/progress", checklistHandlers.HandleAdminListProgress)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "checklist.manage")).
					Get("/admin/checklist/completion-stats", checklistHandlers.HandleAdminCompletionStats)
			})

			// Section 79 — Community Story Wall (ADR-087)
			// Feature-flagged via features.Gate (returns 404 when disabled, ADR-042).
			r.With(features.Gate(featureChecker, "story.enabled")).Group(func(r chi.Router) {
				// Public browse (anonymous): list + single story by slug.
				r.Get("/stories", storyHandlers.HandleList)
				r.Get("/stories/{slug}", storyHandlers.HandleGetBySlug)
				// Authenticated: submit, edit own/any, delete own/any.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "story.create")).
					Post("/stories", storyHandlers.HandleSubmit)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "story.edit_own", "story.edit_any")).
					Patch("/stories/{id}", storyHandlers.HandleEdit)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "story.delete_own", "story.delete_any")).
					Delete("/stories/{id}", storyHandlers.HandleDelete)
				// Admin: verify + moderation queue + admin delete.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "story.verify")).
					Post("/admin/stories/{id}/verify", storyHandlers.HandleVerify)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "story.verify")).
					Post("/admin/stories/{id}/unverify", storyHandlers.HandleUnverify)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "story.verify")).
					Get("/admin/stories", storyHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "story.delete_any"), rbac.RequireForceDelete(rbacResolver)).
					Delete("/admin/stories/{id}", storyHandlers.HandleAdminDelete)
			})

			// Section 80 — Destination Wiki (ADR-088)
			// Feature-flagged via features.Gate (returns 404 when disabled, ADR-042).
			r.With(features.Gate(featureChecker, "wiki.enabled")).Group(func(r chi.Router) {
				// Public browse (anonymous): categories, destinations, index, single page, history.
				r.Get("/wiki/categories", wikiHandlers.HandleGetCategories)
				r.Get("/wiki/destinations", wikiHandlers.HandleGetDestinations)
				r.Get("/wiki/destination-regions", wikiHandlers.HandleGetDestinationRegions)
				r.Get("/wiki/featured-destinations", wikiHandlers.HandleListFeaturedDestinations)
				r.Get("/wiki/topics", wikiHandlers.HandleListTopics)
				r.Get("/wiki/topics/{category}/pages", wikiHandlers.HandleListTopicPages)
				// §80 Wiki Types: enabled wiki types for navigation/filters.
				r.Get("/wiki/types", wikiHandlers.HandleListWikiTypes)
				// §80 Entity Directory: kind index + per-kind listing —
				// registered before {space_slug} so 'entity-kinds' wins.
				r.Get("/wiki/entity-kinds", wikiHandlers.HandleListEntityKinds)
				r.Get("/wiki/entity-kinds/{kind}/entities", wikiHandlers.HandleListEntitiesByKind)
				// Entity-bound pages (JCE ↔ wiki mapping): /wiki/e/{type}/{entity}/{page}
				// — registered before {space_slug} so the static 'e' segment wins.
				r.Get("/wiki/e/{type_slug}/{entity}/{page_slug}", wikiHandlers.HandleGetEntityPage)
				// Picker options for entity create forms (universities, countries).
				r.Get("/wiki/pickers/spaces", wikiHandlers.HandleListPickerSpaces)
				// Authenticated: create a page on an entity + submit revision
				// on an entity-bound page (wiki.edit).
				// §80: create an entity instance on its listing — products
				// are excluded (de-wikied; they use the admin product CRUD).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.edit")).
					Post("/wiki/e/{type_slug}", wikiHandlers.HandleCreateEntityInstance)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.edit")).
					Post("/wiki/e/{type_slug}/{entity}", wikiHandlers.HandleCreateEntityPage)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.edit")).
					Post("/wiki/e/{type_slug}/{entity}/{page_slug}/revisions", wikiHandlers.HandleSubmitEntityRevision)
				// §80 Reader UX: authenticated helpful-vote on an entity-bound
				// page — any member may rate (no permission node required).
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Post("/wiki/e/{type_slug}/{entity}/{page_slug}/feedback", wikiHandlers.HandleSubmitEntityPageFeedback)
				r.Get("/wiki/{space_slug}", wikiHandlers.HandleGetIndex)
				// §80 Destination Guide Library Blend: static collection route
				// registered before {page_slug} so it never resolves as a wiki page.
				r.Get("/wiki/{space_slug}/guides", contentHandlers.HandleListWikiSpaceGuides)
				r.Get("/wiki/{space_slug}/{page_slug}", wikiHandlers.HandleGetPage)
				r.Get("/wiki/{space_slug}/{page_slug}/history", wikiHandlers.HandleGetHistory)
				// §80 Reader UX: authenticated helpful-vote — any member
				// may rate a page (no permission node required).
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Post("/wiki/{space_slug}/{page_slug}/feedback", wikiHandlers.HandlePageFeedback)
				// Authenticated: create page + submit revision (wiki.edit permission).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.edit")).
					Post("/wiki/{space_slug}", wikiHandlers.HandleCreatePage)
				// Authenticated: submit revision (wiki.edit permission).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.edit")).
					Post("/wiki/{space_slug}/{page_slug}/revisions", wikiHandlers.HandleSubmitRevision)
				// Admin: review revisions (wiki.review permission).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.review")).
					Post("/admin/wiki/{page_id}/revisions/{id}/approve", wikiHandlers.HandleApproveRevision)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.review")).
					Post("/admin/wiki/{page_id}/revisions/{id}/reject", wikiHandlers.HandleRejectRevision)
				// Admin: manage pages (wiki.manage permission).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Patch("/admin/wiki/{page_id}", wikiHandlers.HandleUpdatePage)
				// §44 amendment 5 parity: clear a page's resolved revision
				// history — pending submissions are never touched.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Delete("/admin/wiki/{page_id}/revisions", wikiHandlers.HandleClearRevisions)
				// Admin: delete pages (wiki.delete permission) — soft delete;
				// ?force=true permanently removes an already-soft-deleted page.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.delete"), rbac.RequireForceDelete(rbacResolver)).
					Delete("/admin/wiki/{page_id}", wikiHandlers.HandleDeletePage)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Post("/admin/wiki/generate", wikiHandlers.HandleGenerate)
				// §80: wiki.review (moderator+) — the admin page list is the
				// review queue's page index; mutating routes stay wiki.manage.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.review")).
					Get("/admin/wiki", wikiHandlers.HandleAdminList)

				// §80 Wiki Types & Field-Group Pages: admin management of
				// wiki types (space types carrying a wiki, with parent
				// edges) and their category templates (wiki.manage).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Get("/admin/wiki/types", wikiHandlers.HandleAdminListWikiTypes)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Post("/admin/wiki/types", wikiHandlers.HandleUpsertWikiType)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Patch("/admin/wiki/types/{space_type_id}", wikiHandlers.HandleUpdateWikiType)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Delete("/admin/wiki/types/{space_type_id}", wikiHandlers.HandleDeleteWikiType)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Get("/admin/wiki/types/{space_type_id}/categories", wikiHandlers.HandleAdminListTypeCategories)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Post("/admin/wiki/types/{space_type_id}/categories", wikiHandlers.HandleCreateWikiCategory)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Patch("/admin/wiki/categories/{id}", wikiHandlers.HandleUpdateWikiCategory)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Delete("/admin/wiki/categories/{id}", wikiHandlers.HandleDeleteWikiCategory)
				// §80 Hierarchical UX: page templates under categories.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Get("/admin/wiki/categories/{id}/page-templates", wikiHandlers.HandleListPageTemplates)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Post("/admin/wiki/categories/{id}/page-templates", wikiHandlers.HandleCreatePageTemplate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Patch("/admin/wiki/page-templates/{id}", wikiHandlers.HandleUpdatePageTemplate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Delete("/admin/wiki/page-templates/{id}", wikiHandlers.HandleDeletePageTemplate)
				// §80 attractions: Wikidata bulk seed — dry_run previews
				// candidates; otherwise enqueues wiki:seed_attractions.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.manage")).
					Post("/admin/wiki/seed/attractions", spaceHandlers.HandleSeedAttractions)

				// §80 Community Field Ops — structured entity-field edits.
				// Nested under wiki.enabled AND wiki.structured_edits (§80:
				// the flag requires wiki.enabled). Chi literal precedence
				// resolves /wiki/suggest and /wiki/entities/... ahead of the
				// {space_slug} wildcard routes.
				r.With(features.Gate(featureChecker, "wiki.structured_edits")).Group(func(r chi.Router) {
					// Authenticated: entity-keyed field-ops suggestion. The
					// per-op wiki.fields.* grant map is enforced in the service.
					r.With(auth.RequireAuth(kr, vkClient.Redis())).
						Post("/wiki/suggest", wikiHandlers.HandleSuggestFields)
					// Proposable field types for the suggest-a-field form
					// (literal segment wins over {space_slug}).
					r.Get("/wiki/field-types", wikiHandlers.HandleGetFieldTypes)
					// Public browse (anonymous), matching the wiki page GETs.
					r.Get("/wiki/entities/{type}/{id}/fields", wikiHandlers.HandleGetEntityFields)
					r.Get("/wiki/entities/{type}/{id}/revisions", wikiHandlers.HandleGetEntityRevisions)
					// Admin: revision-keyed review queue (wiki.review permission).
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.review")).
						Get("/admin/wiki/revisions", wikiHandlers.HandleAdminListRevisions)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.review")).
						Post("/admin/wiki/revisions/{id}/approve", wikiHandlers.HandleApproveRevisionByID)
					r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "wiki.review")).
						Post("/admin/wiki/revisions/{id}/reject", wikiHandlers.HandleRejectRevisionByID)
					// §80 revision deletion: soft delete under wiki.delete;
					// ?force=true additionally requires admin.hard_delete
					// (RequireForceDelete inspects the query flag).
					r.With(
						auth.RequireAuth(kr, vkClient.Redis()),
						rbac.RequirePermission(rbacResolver, "wiki.delete"),
						rbac.RequireForceDelete(rbacResolver),
					).Delete("/admin/wiki/revisions/{id}", wikiHandlers.HandleDeleteWikiRevision)
				})
			})

			// Section 81 — Scam Alert Board (ADR-089)
			r.With(features.Gate(featureChecker, "scam_alert.enabled")).Group(func(r chi.Router) {
				r.Get("/scam-alerts/schema", scamAlertHandlers.HandleSchema)
				r.Get("/scam-alerts", scamAlertHandlers.HandleList)
				r.Get("/scam-alerts/{id}", scamAlertHandlers.HandleGet)
				// Abuse controls mirror content.create: anon stays allowed
				// (OptionalAuth) but the route is tight rate-limited (10/min),
				// censor-checked, posting-IP-block enforced, and operation-ban
				// enforced (OpPost).
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "tight"), spam.CensorMiddleware(database, vkClient), spam.RequireNotIPBlocked(spam.BlockTypePosting), mw.WithOperation(mw.OpPost), opBanEnforce).
					Post("/scam-alerts", scamAlertHandlers.HandleSubmit)
				// §81: edit_own gates route access for authenticated members;
				// ownership vs scam_alert.edit_any is enforced in the service.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scam_alert.edit_own")).
					Patch("/scam-alerts/{id}", scamAlertHandlers.HandleUpdate)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Post("/scam-alerts/{id}/subscribe", scamAlertHandlers.HandleSubscribe)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Delete("/scam-alerts/{id}/subscribe", scamAlertHandlers.HandleUnsubscribe)
				// Reporter tracking + subscription management (BUG-016/BUG-019).
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Get("/me/scam-alerts", scamAlertHandlers.HandleMyReports)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Get("/me/scam-alert-subscriptions", scamAlertHandlers.HandleMySubscriptions)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Post("/me/scam-alert-subscriptions", scamAlertHandlers.HandleSubscribeDest)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Delete("/me/scam-alert-subscriptions/{space_id}", scamAlertHandlers.HandleUnsubscribeDest)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scam_alert.review")).
					Get("/admin/scam-alerts", scamAlertHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scam_alert.review")).
					Patch("/admin/scam-alerts/{id}", scamAlertHandlers.HandleReview)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scam_alert.pin")).
					Post("/admin/scam-alerts/{id}/pin", scamAlertHandlers.HandlePin)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scam_alert.pin")).
					Delete("/admin/scam-alerts/{id}/pin", scamAlertHandlers.HandleUnpin)
			})

			// Section 82 — Japa Planning Groups (ADR-090)
			r.With(features.Gate(featureChecker, "planning_group.enabled")).Group(func(r chi.Router) {
				r.Get("/planning-groups", planningGroupHandlers.HandleList)
				r.Get("/planning-groups/{id}", planningGroupHandlers.HandleGet)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "planning_group.create")).
					Post("/planning-groups", planningGroupHandlers.HandleCreate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "planning_group.create")).
					Post("/planning-groups/{id}/join", planningGroupHandlers.HandleJoin)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "planning_group.manage_own")).
					Post("/planning-groups/{id}/invite", planningGroupHandlers.HandleInvite)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Delete("/planning-groups/{id}/leave", planningGroupHandlers.HandleLeave)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Get("/planning-groups/{id}/members", planningGroupHandlers.HandleGetMembers)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "planning_group.manage_own")).
					Patch("/planning-groups/{id}", planningGroupHandlers.HandleUpdate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "planning_group.manage_own")).
					Delete("/planning-groups/{id}", planningGroupHandlers.HandleDelete)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Get("/planning-groups/{id}/milestones", planningGroupHandlers.HandleListMilestones)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Post("/planning-groups/{id}/milestones", planningGroupHandlers.HandleCreateMilestone)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Patch("/planning-groups/{id}/milestones/{mid}", planningGroupHandlers.HandleUpdateMilestone)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Get("/planning-groups/{id}/checkins", planningGroupHandlers.HandleListCheckins)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Post("/planning-groups/{id}/checkins", planningGroupHandlers.HandleCreateCheckin)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "planning_group.manage_any")).
					Get("/admin/planning-groups", planningGroupHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "planning_group.manage_any")).
					Post("/admin/planning-groups/{id}/extend", planningGroupHandlers.HandleAdminExtend)
			})

			// Section 83 — Visa Timeline Tracker (ADR-091)
			r.With(features.Gate(featureChecker, "visa_timeline.enabled")).Group(func(r chi.Router) {
				r.Get("/visa-timelines/stats", visaTimelineHandlers.HandleStats)
				r.Get("/visa-timelines/stats/trend", visaTimelineHandlers.HandleTrend)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "visa_timeline.create")).
					Get("/me/visa-timelines", visaTimelineHandlers.HandleListOwn)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "visa_timeline.create")).
					Post("/me/visa-timelines", visaTimelineHandlers.HandleCreate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "visa_timeline.manage_own")).
					Patch("/me/visa-timelines/{id}", visaTimelineHandlers.HandleUpdate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "visa_timeline.manage_own")).
					Post("/me/visa-timelines/{id}/milestones", visaTimelineHandlers.HandleAddMilestone)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "visa_timeline.manage_own")).
					Patch("/me/visa-timelines/{id}/milestones/{mid}", visaTimelineHandlers.HandleUpdateMilestone)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "visa_timeline.manage_any")).
					Get("/admin/visa-timelines", visaTimelineHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "visa_timeline.manage_any"), rbac.RequireForceDelete(rbacResolver)).
					Delete("/admin/visa-timelines/{id}", visaTimelineHandlers.HandleAdminDelete)
			})

			// Section 84 — Community Digest Widget (ADR-092)
			r.With(features.Gate(featureChecker, "digest.enabled")).Group(func(r chi.Router) {
				r.Get("/digest/latest", digestHandlers.HandleGetLatest)
				r.Get("/digest/{id}", digestHandlers.HandleGet)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "digest.manage")).
					Get("/admin/digest", digestHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "digest.manage")).
					Get("/admin/digest/{id}", digestHandlers.HandleAdminGet)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "digest.manage")).
					Patch("/admin/digest/{id}", digestHandlers.HandleAdminUpdate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "digest.manage")).
					Post("/admin/digest/{id}/publish", digestHandlers.HandleAdminPublish)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "digest.manage")).
					Post("/admin/digest/{id}/cancel", digestHandlers.HandleAdminCancel)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "digest.manage")).
					Post("/admin/digest/{id}/delay", digestHandlers.HandleAdminDelay)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "digest.manage")).
					Post("/admin/digest/generate", digestHandlers.HandleAdminGenerate)
			})

			// Section 85 — Mutual Aid Board (ADR-093)
			r.With(features.Gate(featureChecker, "mutual_aid.enabled")).Group(func(r chi.Router) {
				r.Get("/mutual-aid/categories", mutualAidHandlers.HandleCategories)
				r.Get("/mutual-aid/post-types", mutualAidHandlers.HandlePostTypes)
				r.Get("/mutual-aid", mutualAidHandlers.HandleList)
				r.Get("/mutual-aid/{id}", mutualAidHandlers.HandleGet)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mutual_aid.create_offer")).
					Post("/mutual-aid", mutualAidHandlers.HandleCreate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mutual_aid.create_offer")).
					Patch("/mutual-aid/{id}", mutualAidHandlers.HandleUpdate)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Post("/mutual-aid/{id}/respond", mutualAidHandlers.HandleRespond)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Post("/mutual-aid/{id}/fulfill", mutualAidHandlers.HandleFulfill)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Post("/mutual-aid/{id}/renew", mutualAidHandlers.HandleRenew)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Delete("/mutual-aid/{id}", mutualAidHandlers.HandleDelete)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mutual_aid.moderate")).
					Get("/admin/mutual-aid", mutualAidHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "mutual_aid.moderate")).
					Patch("/admin/mutual-aid/{id}/status", mutualAidHandlers.HandleAdminModerate)
			})

			// Section 86 — Community Calendar (ADR-094)
			r.With(features.Gate(featureChecker, "calendar.enabled")).Group(func(r chi.Router) {
				r.Get("/calendar/categories", calendarHandlers.HandleCategories)
				r.Get("/calendar", calendarHandlers.HandleList)
				r.Get("/calendar/{id}", calendarHandlers.HandleGet)
				// Public edit route is gated by calendar.edit_own; the service still
				// enforces ownership unless the caller holds calendar.edit_any.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "calendar.edit_own")).
					Patch("/calendar/{id}", calendarHandlers.HandleUpdate)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Post("/calendar/{id}/save", calendarHandlers.HandleSave)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Delete("/calendar/{id}/save", calendarHandlers.HandleUnsave)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Post("/calendar/subscribe", calendarHandlers.HandleSubscribe)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Delete("/calendar/subscribe", calendarHandlers.HandleUnsubscribe)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "calendar.submit")).
					Post("/calendar", calendarHandlers.HandleSubmit)
				// BUG-003: /me/calendar/saved — user dashboard saved entries (§86 Integration).
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Get("/me/calendar/saved", calendarHandlers.HandleListSaved)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "calendar.review")).
					Get("/admin/calendar", calendarHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "calendar.review")).
					Patch("/admin/calendar/{id}", calendarHandlers.HandleAdminUpdate)
					// BUG-001/BUG-008: soft-delete admin endpoint gated by calendar.manage (admin+).
					// Per Rule 11, user content is soft-deleted, never hard-deleted.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "calendar.manage"), rbac.RequireForceDelete(rbacResolver)).
					Delete("/admin/calendar/{id}", calendarHandlers.HandleAdminDelete)
			})

			// Section 87 — Japa Stage Progress Profiles (ADR-095, ADR-122)
			r.With(features.Gate(featureChecker, "japa_stage.enabled")).Group(func(r chi.Router) {
				r.Get("/japa-stage/stages", japaStageHandlers.HandleStages)
				r.Get("/japa-stage/intents", japaStageHandlers.HandleIntents)
				r.Get("/japa-stage/stats", japaStageHandlers.HandleStats)
				r.With(requireVisibleProfileByUsername(usersService)).Get("/users/{username}/japa-stage", japaStageHandlers.HandleGetByUsername)
				r.Get("/members/by-stage", japaStageHandlers.HandleListByStage)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "profile.japa_stage.edit")).
					Get("/me/japa-stage", japaStageHandlers.HandleGetOwn)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "profile.japa_stage.edit")).
					Patch("/me/japa-stage", japaStageHandlers.HandleUpdateOwn)
				// ADR-136: concurrent journey instances beside the primary
				// profile journey. Same permission node; record-only —
				// personalization keys on japa_intent, not these rows.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "profile.japa_stage.edit")).
					Get("/me/japa-stage/journeys", japaStageHandlers.HandleListJourneys)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "profile.japa_stage.edit")).
					Post("/me/japa-stage/journeys", japaStageHandlers.HandleCreateJourney)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "profile.japa_stage.edit")).
					Patch("/me/japa-stage/journeys/{id}", japaStageHandlers.HandleUpdateJourney)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "profile.japa_stage.edit")).
					Delete("/me/japa-stage/journeys/{id}", japaStageHandlers.HandleDeleteJourney)
			})

			// Section 88 — Ask an Expat AMA (ADR-096)
			// AMA routes are registered inside the forum group (before
			// /thread/{slug}) to avoid route shadowing. See line ~2037.

			// Section 89 — Community Achievement Feed (ADR-097)
			r.With(features.Gate(featureChecker, "achievement.enabled")).Group(func(r chi.Router) {
				r.Get("/achievements", achievementHandlers.HandleList)
				r.Get("/achievements/{slug}", achievementHandlers.HandleGet)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "achievement.create")).
					Post("/achievements", achievementHandlers.HandleSubmit)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "achievement.edit_own")).
					Patch("/achievements/{id}", achievementHandlers.HandleEdit)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "achievement.delete_own")).
					Delete("/achievements/{id}", achievementHandlers.HandleDelete)
				r.Get("/spaces/{slug}/achievements", achievementHandlers.HandleListBySpace)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "achievement.moderate")).
					Get("/admin/achievements", achievementHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "achievement.moderate")).
					Patch("/admin/achievements/{id}/status", achievementHandlers.HandleAdminSetStatus)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "achievement.moderate")).
					Delete("/admin/achievements/{id}", achievementHandlers.HandleAdminDelete)
			})

			// Section 98 — Service Directory (ADR-106)
			//
			// 000824 — two flag scopes. Routes that serve mentorship-kind
			// listings/bookings sit under the composite
			// service_directory.enabled OR mentorship.enabled gate so a
			// mentorship-only deployment keeps its unified surfaces; the
			// kind-appropriate flag checks then run inside the handlers
			// (packages can't outlive the directory flag — a non-mentorship
			// listing still 404s while the directory is off). Directory/
			// packages-only routes keep the single-flag gate.
			r.With(features.GateAny(featureChecker, "service_directory.enabled", "mentorship.enabled")).Group(func(r chi.Router) {
				r.Get("/services", serviceDirHandlers.HandleList)
				// Global OptionalAuth already populates the viewer context —
				// ?raw=1 (editor view) reads it; guests get the published-only path.
				r.Get("/services/{slug}", serviceDirHandlers.HandleGet)

				// §111 hardening — categories + reviews sit under the same
				// composite gate so mentorship-only deployments keep the
				// mentor category rail and mentorship-listing reviews. The
				// handlers self-scope: directory off → applies_to='mentorship'
				// categories only / mentorship-kind listings only.
				r.Get("/services/categories", serviceDirHandlers.HandleCategories)
				// Public paginated reviews for a listing (§114) — same
				// anonymous-readable shape as /spaces/{id}/reviews; {id} is
				// the listing's contents id.
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).
					Get("/services/{id}/reviews", serviceDirHandlers.HandleListReviews)

				// Section 111 + 000824 — the unified bookings surfaces.
				// HandleCreateBooking resolves the listing and applies the
				// kind-appropriate gate (mentorship.enabled for mentorship-
				// kind rows, service_packages.enabled otherwise); the
				// /me/service-bookings read/cancel/respond handlers serve
				// both package and mentorship bookings behind the same
				// composite logic. Write routes carry the moderate
				// rate-limit bucket (§111 hardening, ADR-022).
				r.With(auth.RequireAuth(kr, vkClient.Redis()),
					rbac.RequirePermission(rbacResolver, "service.booking.create"),
					mw.RateLimit(vkClient.Redis(), "moderate"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)). // Rule 9: fee checkout is financial
					Post("/services/{id}/bookings", serviceDirHandlers.HandleCreateBooking)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Get("/me/service-bookings", serviceDirHandlers.HandleMyBookings)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Get("/me/service-bookings/{id}", serviceDirHandlers.HandleMyBookingDetail)
				// Cancel/complete/respond mutate booking state and enqueue
				// fee-settle tasks — Rule 9 (same replay class as the
				// create/pay routes): a retried POST must replay, not
				// double-enqueue.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Post("/me/service-bookings/{id}/cancel", serviceDirHandlers.HandleMyBookingCancel)
				// Booker arm of "either party completes" (000824) — the
				// mentee marks a confirmed mentorship booking fulfilled;
				// user-provider rows only, service.booking.create mirrors
				// the mentee-side create permission surface.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.booking.create"), mw.RateLimit(vkClient.Redis(), "moderate"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Post("/me/service-bookings/{id}/complete", serviceDirHandlers.HandleMyBookingComplete)
				// 000824 — provider responds to a user-owned booking:
				// accept|decline|complete|cancel. Route node is
				// service.booking.create — mentorship-kind rows
				// additionally require mentorship.respond, enforced
				// in-handler once the listing kind is known.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.booking.create"), mw.RateLimit(vkClient.Redis(), "moderate"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Post("/me/service-bookings/{id}/respond", serviceDirHandlers.HandleMyBookingRespond)
			})

			r.With(features.Gate(featureChecker, "service_directory.enabled")).Group(func(r chi.Router) {
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.create")).
					Post("/services", serviceDirHandlers.HandleCreate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "service.edit_own", "service.edit_any")).
					Patch("/services/{id}", serviceDirHandlers.HandleEdit)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.claim")).
					Post("/services/{id}/claim", serviceDirHandlers.HandleClaim)
				// Marketplace — listing coupon attach. {id} is the listing
				// content id; handlers self-gate on service_coupons.enabled
				// and re-verify caller ownership in the service layer.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "service.edit_own", "service.edit_any")).
					Get("/services/{id}/coupons", serviceDirHandlers.HandleGetCoupons)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "service.edit_own", "service.edit_any")).
					Put("/services/{id}/coupons", serviceDirHandlers.HandleSetCoupons)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.verify")).
					Get("/admin/services", serviceDirHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.verify")).
					Patch("/admin/services/{id}/verify", serviceDirHandlers.HandleAdminVerify)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.verify")).
					Patch("/admin/services/{id}/unverify", serviceDirHandlers.HandleAdminUnverify)
				// Review-queue publish path — in_review/draft → published.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.verify"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Patch("/admin/services/{id}/publish", serviceDirHandlers.HandleAdminPublish)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.verify"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Patch("/admin/services/{id}/unpublish", serviceDirHandlers.HandleAdminUnpublish)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.verify")).
					Patch("/admin/services/{id}/claim/{claim_id}", serviceDirHandlers.HandleAdminResolveClaim)
				// Marketplace upgrade — dynamic service_categories taxonomy CRUD.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.categories.manage")).
					Get("/admin/service-categories", serviceDirHandlers.HandleAdminListCategories)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.categories.manage")).
					Post("/admin/service-categories", serviceDirHandlers.HandleAdminCreateCategory)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.categories.manage")).
					Patch("/admin/service-categories/{slug}", serviceDirHandlers.HandleAdminUpdateCategory)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.categories.manage")).
					Delete("/admin/service-categories/{slug}", serviceDirHandlers.HandleAdminDeleteCategory)

				// Section 111 — Service Packages & Bookings (ADR-123).
				// The packages-only routes below self-gate on
				// service_packages.enabled in the handler (404 when off);
				// this group keeps the directory flag so packages can't
				// outlive their parent feature. Routes that also serve
				// mentorship-kind rows live in the composite-gate group
				// above.
				// Live quote for the booking modal (?tier_id=&coupon_code=)
				// — read-only; coupon rejections return 200 coupon_valid:false.
				// M4: OptionalAuth so guests can preview tier/coupon quotes;
				// per-user caps are skipped for anonymous previews.
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate")).
					Get("/services/{id}/price-preview", serviceDirHandlers.HandlePricePreview)
				// §111 checkout resume — re-initiates a provider session, so
				// Rule 9 applies: permission node + Idempotency-Key required.
				// pay/dispute are pure-packages surfaces (mentorship bookings
				// are inquiry-only — no fee, no dispute arm), so they stay
				// directory-gated like the other package routes.
				r.With(auth.RequireAuth(kr, vkClient.Redis()),
					rbac.RequirePermission(rbacResolver, "service.booking.create"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Post("/me/service-bookings/{id}/pay", serviceDirHandlers.HandleMyBookingPay)
				// §111 booker dispute — report a problem on a confirmed|fulfilled booking.
				// Rule 9 like every other booking mutation: a retried POST
				// replays instead of double-firing the org notification.
				r.With(auth.RequireAuth(kr, vkClient.Redis()),
					rbac.RequirePermission(rbacResolver, "service.booking.create"), mw.RateLimit(vkClient.Redis(), "moderate"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Post("/me/service-bookings/{id}/dispute", serviceDirHandlers.HandleMyBookingDispute)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.booking.manage")).
					Get("/org/{org_id}/service-bookings", serviceDirHandlers.HandleOrgBookings)
				// §111 — org's package listings. Public: published only;
				// org members see all statuses (OptionalAuth viewer).
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).
					Get("/org/{org_id}/packages", serviceDirHandlers.HandleOrgPackages)
				// §111 — ALL departures (open/past/full/cancelled) for
				// editors: author / owning-org member / service.edit_any.
				// Auth only — the service does the fine-grained gate
				// (org members may lack service.edit_own but still qualify).
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Get("/services/{id}/departures", serviceDirHandlers.HandleListDepartures)
				// Org transition — state change + fee-settle enqueue, so the
				// same Rule 9 replay guarantee as the booker mutations.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.booking.manage"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Patch("/org/{org_id}/service-bookings/{id}", serviceDirHandlers.HandleOrgBookingTransition)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.booking.admin")).
					Get("/admin/service-bookings", serviceDirHandlers.HandleAdminBookings)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.booking.admin")).
					Get("/admin/service-bookings/{id}", serviceDirHandlers.AdminGetBooking)
				// Admin dispute resolution — same Rule 9 guarantee (a retried
				// resolve must not double-enqueue fee_settle).
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "service.booking.admin"),
					mw.IdempotencyMiddleware(vkClient.Redis(), settingsService)).
					Patch("/admin/service-bookings/{id}", serviceDirHandlers.HandleAdminBookingTransition)
			})

			// Section 71 — Japa Readiness Assessment (ADR-071)
			// GET /assessment is public (active form + scoring metadata).
			// POST /assessment/submit and GET /assessment/result/* are public:
			// §71 allows anonymous users to take the assessment; the handlers
			// do optional auth + ownership checks internally. Anonymous results
			// (user_id null) are publicly viewable; user results require the
			// owner (enforced in the handler).
			// Submit is rate-limited to 10 per user (or IP for anonymous) per hour,
			// matching the §06 form_submission limiter (§23 — form-spam prevention).
			// Feature-flagged via features.Gate (returns 404 when disabled, ADR-042).
			r.With(features.Gate(featureChecker, "assessment.enabled")).Group(func(r chi.Router) {
				r.Get("/assessment", assessmentHandlers.HandleGetAssessment)
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "form_submission")).
					Post("/assessment/submit", assessmentHandlers.HandleSubmit)
				r.Get("/assessment/result/by-submission/{submission_id}", assessmentHandlers.HandleGetResultBySubmission)
				r.Get("/assessment/result/{id}", assessmentHandlers.HandleGetResult)
				r.Get("/assessment/result/{id}/roadmap", assessmentHandlers.HandleGetResultRoadmap)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "assessment.take")).
					Get("/assessment/history", assessmentHandlers.HandleHistory)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "assessment.manage")).
					Get("/admin/assessment/form", assessmentHandlers.HandleAdminGetForm)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "assessment.manage")).
					Patch("/admin/assessment/form", assessmentHandlers.HandleAdminUpdateForm)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "assessment.view_results")).
					Get("/admin/assessment/results", assessmentHandlers.HandleAdminListResults)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "assessment.view_results")).
					Get("/admin/assessment/results/{id}", assessmentHandlers.HandleAdminGetResult)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "assessment.view_results")).
					Get("/admin/assessment/stats", assessmentHandlers.HandleAdminStats)
			})

			// Section 72 — Cost of Living Calculator (ADR-072)
			// Public browse routes use OptionalAuth + OptionalPermission so anonymous
			// users can access the calculator (ADR-072 §7: "all users including
			// anonymous") while authed users whose roles have had col_calculator.use
			// revoked are denied (403). This makes the seeded col_calculator.use node
			// a real killswitch instead of dead — same pattern as scholarship.browse.
			// Feature-flagged via features.Gate (returns 404 when disabled, ADR-042).
			r.With(features.Gate(featureChecker, "col_calculator.enabled")).Group(func(r chi.Router) {
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "col_calculator.use")).
					Get("/calculator/cost-of-living/cities", costOfLivingHandlers.HandleListCities)
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "col_calculator.use")).
					Get("/calculator/cost-of-living/compare", costOfLivingHandlers.HandleCompare)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "col_calculator.manage")).
					Get("/admin/calculator/cost-of-living/stats", costOfLivingHandlers.HandleAdminStats)
			})

			// Section 73 — Scholarship Finder (ADR-073)
			// Browse routes use OptionalAuth + OptionalPermission so anonymous
			// users can browse (ADR-073 §7) while authed users whose roles have
			// had scholarship.browse revoked are denied (403). This makes the
			// seeded scholarship.browse node a real killswitch instead of dead.
			// Feature-flagged via features.Gate (returns 404 when disabled, ADR-042).
			r.With(features.Gate(featureChecker, "scholarship_finder.enabled")).Group(func(r chi.Router) {
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "scholarship.browse")).
					Get("/scholarships", scholarshipsHandlers.HandleFindScholarships)
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "scholarship.browse")).
					Get("/scholarships/{id}", scholarshipsHandlers.HandleScholarshipDetail)
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "scholarship.browse")).
					Get("/scholarships/statuses", scholarshipsHandlers.HandleStatuses)
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "scholarship.browse")).
					Get("/scholarships/levels", scholarshipsHandlers.HandleLevels)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scholarship.save")).
					Get("/scholarships/saved", scholarshipsHandlers.HandleListSavedScholarships)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scholarship.save")).
					Post("/scholarships/{id}/save", scholarshipsHandlers.HandleSaveScholarship)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scholarship.save")).
					Patch("/scholarships/{id}/save", scholarshipsHandlers.HandleUpdateSavedScholarship)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scholarship.save")).
					Delete("/scholarships/{id}/save", scholarshipsHandlers.HandleDeleteSavedScholarship)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scholarship.manage")).
					Get("/admin/scholarships/stats", scholarshipsHandlers.HandleAdminStatusDistribution)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scholarship.manage")).
					Get("/admin/scholarships/deadlines", scholarshipsHandlers.HandleAdminUpcomingDeadlines)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scholarship.manage")).
					Get("/admin/scholarships/top-saved", scholarshipsHandlers.HandleAdminTopSaved)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scholarship.manage")).
					Get("/admin/scholarships/reminder-log", scholarshipsHandlers.HandleAdminReminderLog)
				// Admin CRUD for scholarship records — scholarship.manage
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scholarship.manage")).
					Get("/admin/scholarships", scholarshipsHandlers.HandleAdminListScholarships)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scholarship.manage")).
					Post("/admin/scholarships", scholarshipsHandlers.HandleAdminCreateScholarship)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scholarship.manage")).
					Patch("/admin/scholarships/{id}", scholarshipsHandlers.HandleAdminUpdateScholarship)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "scholarship.manage")).
					Delete("/admin/scholarships/{id}", scholarshipsHandlers.HandleAdminDeleteScholarship)
			})

			// Section INTEL — Intelligence System (radar + scholarships + sources)
			// Radar feed + counts use OptionalAuth so anonymous users can
			// browse; follow/unfollow, saved, and save/unsave require auth.
			// The scholarship search + detail routes mirror the §73 browse
			// pattern (OptionalAuth). The source directory is public.
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "intel.radar.view")).
				Get("/intel/radar", intelHandlers.HandleRadarFeed)
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "intel.radar.view")).
				Get("/intel/radar/counts", intelHandlers.HandleRadarCounts)
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.radar.view")).
				Get("/intel/radar/followed", intelHandlers.HandleRadarFollowed)
			r.With(features.Gate(featureChecker, "intel.enabled"), features.Gate(featureChecker, "feature.follow"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.radar.view"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/intel/radar/follow", intelHandlers.HandleRadarFollow)
			r.With(features.Gate(featureChecker, "intel.enabled"), features.Gate(featureChecker, "feature.follow"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.radar.view"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Delete("/intel/radar/follow", intelHandlers.HandleRadarUnfollow)
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "intel.radar.view")).
				Get("/intel/radar/feed/{item_id}", intelHandlers.HandleRadarItemDetail)
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.radar.view")).
				Get("/intel/radar/saved", intelHandlers.HandleRadarSaved)
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.radar.view")).
				Post("/intel/radar/save", intelHandlers.HandleRadarSave)
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.radar.view")).
				Delete("/intel/radar/save/{item_id}", intelHandlers.HandleRadarUnsave)
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "intel.radar.view")).
				Get("/intel/scholarships", intelHandlers.HandleSearchScholarships)
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "intel.radar.view")).
				Get("/intel/scholarships/{id}", intelHandlers.HandleScholarshipDetail)
			// Sources directory — readable with intel.sources.view or
			// intel.sources.manage so view-only reviewers can browse the
			// registry; mutations below stay manage-only.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "intel.sources.manage", "intel.sources.view")).
				Get("/intel/sources", intelHandlers.HandleSourcesDirectory)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequireAnyPermission(rbacResolver, "intel.sources.manage", "intel.sources.view")).
				Get("/intel/sources/{id}", intelHandlers.HandleGetSourceByID)
			// Sources CRUD — RBAC-gated by intel.sources.manage (control panel
			// admin only). BUG-002 fix: the control panel calls these routes but
			// they were not registered, so source create/edit/delete returned 404.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.sources.manage")).
				Post("/intel/sources", intelHandlers.HandleCreateSource)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.sources.manage")).
				Patch("/intel/sources/{id}", intelHandlers.HandleUpdateSource)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.sources.manage")).
				Delete("/intel/sources/{id}", intelHandlers.HandleDeleteSource)
			// Proposed source admin workflow (source.discover).
			// Requires: intel.sources.manage.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.sources.manage")).
				Get("/intel/sources/proposed", intelHandlers.HandleListProposedSources)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.sources.manage")).
				Post("/intel/sources/{id}/approve", intelHandlers.HandleApproveProposedSource)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.sources.manage")).
				Post("/intel/sources/{id}/reject", intelHandlers.HandleRejectProposedSource)

			// Public source directory and source detail.
			// These are intentionally not under /intel/ and are public so they can
			// be linked from tools and external surfaces (Rule 16).
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.OptionalAuth(kr, vkClient.Redis())).
				Get("/sources", intelHandlers.HandlePublicSourcesDirectory)
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.OptionalAuth(kr, vkClient.Redis())).
				Get("/sources/collections", intelHandlers.HandleListSourceCollections)
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.OptionalAuth(kr, vkClient.Redis())).
				Get("/sources/meta", intelHandlers.HandleGetSourcesMeta)
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.OptionalAuth(kr, vkClient.Redis())).
				Get("/sources/{slug}", intelHandlers.HandleGetSource)
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.OptionalAuth(kr, vkClient.Redis())).
				Get("/sources/{slug}/items", intelHandlers.HandleListSourceItems)
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.RequireAuth(kr, vkClient.Redis())).
				Post("/sources/propose", intelHandlers.HandleProposeSource)
			// Live preview probe for the propose form — authenticated and
			// per-user rate-limited inside the handler (intel-channels §2).
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.RequireAuth(kr, vkClient.Redis())).
				Post("/sources/probe", intelHandlers.HandleProbeSource)
			// User-submitted single-URL fetch (share-target/bookmarklet;
			// intel-channels Phase 2 §3 oneshot). Shares the probe quota.
			r.With(features.Gate(featureChecker, "intel.enabled"), auth.RequireAuth(kr, vkClient.Redis())).
				Post("/sources/oneshot", intelHandlers.HandleOneshotSource)

			// Inbound push endpoints (intel-channels Phase 3) —
			// provider-facing and unauthenticated by design: the email
			// endpoint verifies the Mailgun-compatible HMAC triple against
			// intel.email.signing_key; the WebSub endpoints verify
			// hub.topic + X-Hub-Signature per channel. Always-202 so a
			// rejected delivery never retry-loops the provider.
			r.Post("/intel/inbound/email", intelHandlers.HandleInboundEmail)
			r.Get("/intel/inbound/websub/{channel_id}", intelHandlers.HandleWebSubVerify)
			r.Post("/intel/inbound/websub/{channel_id}", intelHandlers.HandleWebSubPush)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/sources/{slug}/block", intelHandlers.HandleToggleSourceBlock)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate")).
				Delete("/sources/{slug}/block", intelHandlers.HandleToggleSourceBlock)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "form_submission"), mw.WithOperation(mw.OpReport), opBanEnforce, rbac.RequirePermission(rbacResolver, "reports.submit")).
				Post("/sources/{slug}/report", intelHandlers.HandleReportSource)
			r.With(auth.RequireAuth(kr, vkClient.Redis())).
				Get("/me/blocked-sources", intelHandlers.HandleListBlockedSources)
			r.With(features.Gate(featureChecker, "intel.enabled"), features.Gate(featureChecker, "feature.follow"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.toggle"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Post("/sources/{slug}/follow", intelHandlers.HandleToggleSourceFollow)
			r.With(features.Gate(featureChecker, "intel.enabled"), features.Gate(featureChecker, "feature.follow"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "follows.toggle"), mw.RateLimit(vkClient.Redis(), "moderate")).
				Delete("/sources/{slug}/follow", intelHandlers.HandleToggleSourceFollow)

			// Crawl-now — triggers an immediate fetch of a source (INTEL-011 fix).
			// RBAC-gated by intel.sources.crawl_now (migration 000431).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.sources.crawl_now")).
				Post("/intel/sources/{id}/crawl-now", intelHandlers.HandleCrawlNow)
			// Disable source from the review queue surface (INTEL-011 fix).
			// RBAC-gated by intel.review.disable_source (migration 000431).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.review.disable_source")).
				Post("/intel/sources/{id}/disable", intelHandlers.HandleDisableSource)

			// Channel admin endpoints — per-channel CRUD + manual crawl
			// trigger on the /admin/intel surface (intel-channels Phase 1,
			// spec §5). Each action is RBAC-gated by its own intel.channels.*
			// node seeded in migration 000684.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.channels.list")).
				Get("/admin/intel/sources/{id}/channels", intelHandlers.HandleAdminListSourceChannels)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.channels.create")).
				Post("/admin/intel/sources/{id}/channels", intelHandlers.HandleAdminCreateChannel)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.channels.view")).
				Get("/admin/intel/channels/{id}", intelHandlers.HandleAdminGetChannel)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.channels.update")).
				Patch("/admin/intel/channels/{id}", intelHandlers.HandleAdminUpdateChannel)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.channels.delete")).
				Delete("/admin/intel/channels/{id}", intelHandlers.HandleAdminDeleteChannel)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.channels.crawl")).
				Post("/admin/intel/channels/{id}/crawl", intelHandlers.HandleAdminCrawlChannel)
			// Inbound-event re-drive — resets a failed/stuck/ignored delivery
			// to 'received' and re-runs its channel pipeline (intel-channels
			// Phase 3). RBAC-gated by intel.inbound.manage (migration 000684).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.inbound.manage")).
				Post("/admin/intel/inbound-events/{id}/redrive", intelHandlers.HandleAdminRedriveInboundEvent)
			// Re-probe — enqueues intel:probe_verify to re-run the deep verify
			// probe and re-materialize channels. RBAC-gated by
			// intel.sources.probe (migration 000684).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.sources.probe")).
				Post("/admin/intel/sources/{id}/reprobe", intelHandlers.HandleAdminReprobeSource)
			// Raw document fetch — RBAC-gated by intel.review.view (control panel
			// four-pane moderation raw content pane). BUG-003 fix.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.review.view")).
				Get("/intel/raw-documents/{id}", intelHandlers.HandleGetRawDocument)
			// Review queue — RBAC-gated by intel.review.* (admin only).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.review.view")).
				Get("/intel/review/queue", intelHandlers.HandleReviewQueue)
			// Intel records list (by status) — used by the control panel
			// review list page (non-review_required statuses) and the
			// intelligence overview page queue counts. BUG-A fix: the prior
			// running binary served this route but it was missing from the
			// source/router, so a rebuild would 404 the status filter.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.review.view")).
				Get("/intel/records", intelHandlers.HandleListIntelRecords)
			// Intel record detail (single, any status) — used by the control
			// panel four-pane moderation detail page. BUG-B fix: the prior
			// approach scanned the review_required queue, so approved/
			// rejected/published records were unreachable from the detail
			// page.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.review.view")).
				Get("/intel/records/{id}", intelHandlers.HandleGetIntelRecord)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.review.approve")).
				Post("/intel/review/{record_id}/approve", intelHandlers.HandleReviewApprove)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.review.reject")).
				Post("/intel/review/{record_id}/reject", intelHandlers.HandleReviewReject)
			// Re-promote — retries the fire-and-forget intel:promote enqueue
			// for records stuck in 'approved' after a queue outage.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.review.approve")).
				Post("/intel/records/{id}/promote", intelHandlers.HandleRequeuePromote)
			// Review edit — saves admin field edits to editorial_overrides.
			// RBAC-gated by intel.review.edit. BUG-004 fix.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "intel.review.edit")).
				Patch("/intel/review/{record_id}/edit", intelHandlers.HandleReviewEdit)

			// Section 74 — Remittance Rate Tracker (ADR-075)
			// Feature-flagged via features.Gate (returns 404 when disabled, ADR-042).
			r.With(features.Gate(featureChecker, "remittance.enabled")).Group(func(r chi.Router) {
				r.Get("/remittance/rates", remittanceHandlers.HandleGetRates)
				r.Get("/remittance/calculate", remittanceHandlers.HandleCalculate)
				r.Get("/remittance/history", remittanceHandlers.HandleGetHistory)
				r.Get("/remittance/providers", remittanceHandlers.HandleGetProviders)
				r.Get("/remittance/corridors", remittanceHandlers.HandleGetCorridors)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "remittance.alert")).
					Get("/remittance/alerts", remittanceHandlers.HandleListAlerts)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "remittance.alert")).
					Post("/remittance/alerts", remittanceHandlers.HandleCreateAlert)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "remittance.alert")).
					Patch("/remittance/alerts/{id}", remittanceHandlers.HandleUpdateAlert)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "remittance.alert")).
					Delete("/remittance/alerts/{id}", remittanceHandlers.HandleDeleteAlert)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "remittance.manage")).
					Get("/admin/remittance/providers", remittanceHandlers.HandleAdminListProviders)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "remittance.manage")).
					Post("/admin/remittance/providers", remittanceHandlers.HandleAdminCreateProvider)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "remittance.manage")).
					Patch("/admin/remittance/providers/{id}", remittanceHandlers.HandleAdminUpdateProvider)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "remittance.manage")).
					Post("/admin/remittance/providers/{id}/rates", remittanceHandlers.HandleAdminInsertManualRate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "remittance.fetch")).
					Post("/admin/remittance/providers/{id}/fetch", remittanceHandlers.HandleAdminTriggerFetch)
			})

			// Section 112 — FX Currency Converter (ADR-125)
			// Feature-flagged via features.Gate (returns 404 when disabled, ADR-042).
			r.With(features.Gate(featureChecker, "fx.enabled")).Group(func(r chi.Router) {
				r.Get("/fx/convert", fxHandlers.HandleConvert)
				r.Get("/fx/rates", fxHandlers.HandleGetRates)
				r.Get("/fx/currencies", fxHandlers.HandleListCurrencies)
			})

			// Phase 49 — V2 Functional Tools (§90–§97, §99–§101)
			// Ref: japaconnect-engineering/sections/90-97,99-101
			// Feature-flagged via features.Gate (returns 404 when disabled, ADR-042).
			// The internal service.Enabled() checks remain as a secondary defense.

			// §90 — Visa Route Comparison (ADR-098)
			// Public routes are feature-flagged (404 when disabled, ADR-042).
			// Admin CRUD routes are NOT gated by the public feature flag so
			// admins can populate route data before enabling the public tool.
			r.With(features.Gate(featureChecker, "visa_routes.enabled")).Group(func(r chi.Router) {
				r.Get("/visa-routes", visaRoutesHandlers.HandleList)
				r.Get("/visa-routes/compare", visaRoutesHandlers.HandleCompare)
				r.Get("/visa-routes/{id}", visaRoutesHandlers.HandleGet)
			})
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "visa_routes.manage")).
				Get("/admin/visa-routes", visaRoutesHandlers.HandleAdminList)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "visa_routes.manage")).
				Post("/admin/visa-routes", visaRoutesHandlers.HandleAdminCreate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "visa_routes.manage")).
				Post("/admin/visa-routes/generate", visaRoutesHandlers.HandleAdminGenerate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "visa_routes.manage")).
				Patch("/admin/visa-routes/{id}", visaRoutesHandlers.HandleAdminUpdate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "visa_routes.manage")).
				Patch("/admin/visa-routes/{id}/approve", visaRoutesHandlers.HandleAdminApprove)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "visa_routes.manage")).
				Delete("/admin/visa-routes/{id}", visaRoutesHandlers.HandleAdminDelete)

			// §91 — Embassy Appointment Alerter (ADR-099)
			r.With(features.Gate(featureChecker, "appointment_alert.enabled")).Group(func(r chi.Router) {
				r.Get("/embassies", appointmentAlertHandlers.HandleListEmbassies)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "appointment_alert.manage_own")).
					Get("/me/appointment-alerts", appointmentAlertHandlers.HandleListMyAlerts)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "appointment_alert.create")).
					Post("/me/appointment-alerts", appointmentAlertHandlers.HandleCreateMyAlert)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "appointment_alert.manage_own")).
					Patch("/me/appointment-alerts/{id}", appointmentAlertHandlers.HandleUpdateMyAlert)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "appointment_alert.manage_own")).
					Delete("/me/appointment-alerts/{id}", appointmentAlertHandlers.HandleDeleteMyAlert)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "embassy_monitor.manage")).
					Get("/admin/embassies", appointmentAlertHandlers.HandleAdminListEmbassies)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "embassy_monitor.manage")).
					Post("/admin/embassies", appointmentAlertHandlers.HandleAdminCreateEmbassy)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "embassy_monitor.manage")).
					Patch("/admin/embassies/{id}", appointmentAlertHandlers.HandleAdminUpdateEmbassy)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "embassy_monitor.manage")).
					Post("/admin/embassies/{id}/poll", appointmentAlertHandlers.HandleAdminPollEmbassy)
			})

			// §92 — Arrival Checklist (ADR-100)
			// Public + user-facing routes are feature-flagged. Admin routes
			// are NOT gated so admins can create/approve guides before the
			// feature goes live (consistent with §90 visa routes pattern).
			r.With(features.Gate(featureChecker, "arrival_checklist.enabled")).Group(func(r chi.Router) {
				r.Get("/arrival-checklist/selector", arrivalChecklistHandlers.HandleSelector)
				r.Get("/arrival-checklist/{guide_id}", arrivalChecklistHandlers.HandleGetGuide)
				// User-facing progress routes (§92 catalog lines 2023-2025)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Get("/me/arrival-checklists", arrivalChecklistHandlers.HandleListMyChecklists)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Get("/me/arrival-checklists/{id}", arrivalChecklistHandlers.HandleGetMyChecklist)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Post("/me/arrival-checklists", arrivalChecklistHandlers.HandleStartChecklist)
				r.With(auth.RequireAuth(kr, vkClient.Redis())).
					Patch("/me/arrival-checklists/{id}/items/{item_id}", arrivalChecklistHandlers.HandleTickItem)
			})
			// Admin management routes — always available to admins with
			// arrival_checklist.manage permission, regardless of the public
			// feature flag (allows content preparation before go-live).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "arrival_checklist.manage")).
				Get("/admin/arrival-checklists", arrivalChecklistHandlers.HandleAdminList)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "arrival_checklist.manage")).
				Post("/admin/arrival-checklists", arrivalChecklistHandlers.HandleAdminCreate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "arrival_checklist.manage")).
				Post("/admin/arrival-checklists/generate", arrivalChecklistHandlers.HandleAdminGenerate)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "arrival_checklist.manage")).
				Patch("/admin/arrival-checklists/{id}/approve", arrivalChecklistHandlers.HandleAdminApprove)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "arrival_checklist.manage")).
				Patch("/admin/arrival-checklists/{id}", arrivalChecklistHandlers.HandleAdminUpdate)

			// §94 — Professional Credential Checker (ADR-102)
			r.With(features.Gate(featureChecker, "credential_checker.enabled")).Group(func(r chi.Router) {
				// Public reads stay open per §94; credential_checker.view is
				// applied as an optional node so a revoked group still 403s
				// for authed members (same pattern as directory.spaces.view).
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "credential_checker.view")).
					Get("/credentials/professions", credentialCheckerHandlers.HandleListProfessions)
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "credential_checker.view")).
					Get("/credentials", credentialCheckerHandlers.HandleListPathways)
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "credential_checker.view")).
					Get("/credentials/{id}", credentialCheckerHandlers.HandleGetPathway)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "form_submission"), rbac.RequirePermission(rbacResolver, "credential_checker.note")).
					Post("/credentials/{id}/notes", credentialCheckerHandlers.HandleCreateNote)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "credential_checker.manage")).
					Get("/admin/credentials", credentialCheckerHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "credential_checker.manage")).
					Post("/admin/credentials", credentialCheckerHandlers.HandleAdminCreate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "credential_checker.manage")).
					Post("/admin/credentials/generate", credentialCheckerHandlers.HandleAdminGenerate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "credential_checker.manage")).
					Get("/admin/credentials/notes", credentialCheckerHandlers.HandleAdminListNotes)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "credential_checker.manage")).
					Patch("/admin/credentials/notes/{id}", credentialCheckerHandlers.HandleAdminModerateNote)
				// §94 — profession catalog CRUD. The service layer already
				// exposed these for agent tools; the admin UI needs HTTP
				// routes to manage the exhaustive profession list.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "credential_checker.manage")).
					Post("/admin/credentials/professions", credentialCheckerHandlers.HandleAdminCreateProfession)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "credential_checker.manage")).
					Patch("/admin/credentials/professions/{id}", credentialCheckerHandlers.HandleAdminUpdateProfession)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "credential_checker.manage")).
					Delete("/admin/credentials/professions/{id}", credentialCheckerHandlers.HandleAdminDeleteProfession)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "credential_checker.manage")).
					Patch("/admin/credentials/{id}", credentialCheckerHandlers.HandleAdminUpdate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "credential_checker.manage")).
					Patch("/admin/credentials/{id}/approve", credentialCheckerHandlers.HandleAdminApprove)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "credential_checker.manage")).
					Patch("/admin/credentials/{id}/reject", credentialCheckerHandlers.HandleAdminReject)
			})

			// §107 — Express Entry CRS Calculator (ADR-118)
			r.With(features.Gate(featureChecker, "crs_calculator.enabled")).Group(func(r chi.Router) {
				r.Get("/crs/factors", crsCalculatorHandlers.HandleGetFactors)
				r.Post("/crs/calculate", crsCalculatorHandlers.HandleCalculate)
				r.Get("/crs/draws", crsCalculatorHandlers.HandleListDraws)
				r.Get("/crs/draws/latest", crsCalculatorHandlers.HandleLatestDraws)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "crs_calculator.history")).
					Get("/me/crs-scores", crsCalculatorHandlers.HandleScoreHistory)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "crs_calculator.manage")).
					Get("/admin/crs/rulesets", crsCalculatorHandlers.HandleAdminListRulesets)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "crs_calculator.manage")).
					Post("/admin/crs/rulesets", crsCalculatorHandlers.HandleAdminCreateRuleset)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "crs_calculator.manage")).
					Post("/admin/crs/rulesets/generate", crsCalculatorHandlers.HandleAdminGenerateRuleset)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "crs_calculator.manage")).
					Patch("/admin/crs/rulesets/{id}/approve", crsCalculatorHandlers.HandleAdminApproveRuleset)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "crs_calculator.manage")).
					Get("/admin/crs/rulesets/{id}", crsCalculatorHandlers.HandleAdminGetRuleset)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "crs_calculator.manage")).
					Patch("/admin/crs/rulesets/{id}", crsCalculatorHandlers.HandleAdminUpdateRuleset)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "crs_calculator.manage")).
					Delete("/admin/crs/rulesets/{id}", crsCalculatorHandlers.HandleAdminDeleteRuleset)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "crs_calculator.manage")).
					Patch("/admin/crs/rulesets/{id}/reject", crsCalculatorHandlers.HandleAdminRejectRuleset)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "crs_calculator.manage")).
					Get("/admin/crs/draws", crsCalculatorHandlers.HandleAdminListDraws)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "crs_calculator.manage")).
					Post("/admin/crs/draws", crsCalculatorHandlers.HandleAdminCreateDraw)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "crs_calculator.manage")).
					Patch("/admin/crs/draws/{id}", crsCalculatorHandlers.HandleAdminUpdateDraw)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "crs_calculator.manage")).
					Delete("/admin/crs/draws/{id}", crsCalculatorHandlers.HandleAdminDeleteDraw)
			})

			// §108 — POF Calculator (ADR-119)
			r.With(features.Gate(featureChecker, "pof_calculator.enabled")).Group(func(r chi.Router) {
				r.Get("/pof/requirements", pofCalculatorHandlers.HandleListRequirements)
				r.Get("/pof/visa-types", pofCalculatorHandlers.HandleVisaTypes)
				r.Get("/pof/calculate", pofCalculatorHandlers.HandleCalculate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pof_calculator.manage")).
					Get("/admin/pof-requirements", pofCalculatorHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pof_calculator.manage")).
					Post("/admin/pof-requirements", pofCalculatorHandlers.HandleAdminCreate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pof_calculator.manage")).
					Post("/admin/pof-requirements/generate", pofCalculatorHandlers.HandleAdminGenerate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pof_calculator.manage")).
					Patch("/admin/pof-requirements/{id}", pofCalculatorHandlers.HandleAdminUpdate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pof_calculator.manage")).
					Patch("/admin/pof-requirements/{id}/approve", pofCalculatorHandlers.HandleAdminApprove)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pof_calculator.manage")).
					Get("/admin/pof-requirements/{id}", pofCalculatorHandlers.HandleAdminGet)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pof_calculator.manage")).
					Delete("/admin/pof-requirements/{id}", pofCalculatorHandlers.HandleAdminDelete)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "pof_calculator.manage")).
					Patch("/admin/pof-requirements/{id}/reject", pofCalculatorHandlers.HandleAdminReject)
			})

			// §109 — ECA Guide (ADR-120)
			r.With(features.Gate(featureChecker, "eca_guide.enabled")).Group(func(r chi.Router) {
				// Public reads stay open per §109; eca_guide.view is applied
				// as an optional node so a revoked group still 403s for
				// authed members (same pattern as directory.spaces.view).
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "eca_guide.view")).
					Get("/eca/providers", ecaGuideHandlers.HandleListProviders)
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "eca_guide.view")).
					Get("/eca/guides", ecaGuideHandlers.HandleListGuides)
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "eca_guide.view")).
					Get("/eca/guides/{id}", ecaGuideHandlers.HandleGetGuide)
				r.With(auth.OptionalAuth(kr, vkClient.Redis()), rbac.OptionalPermission(rbacResolver, "eca_guide.view")).
					Get("/eca/compare", ecaGuideHandlers.HandleCompare)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "form_submission"), rbac.RequirePermission(rbacResolver, "eca_guide.update")).
					Post("/eca/guides/{id}/updates", ecaGuideHandlers.HandleCreateUpdate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "eca_guide.manage")).
					Get("/admin/eca-guides", ecaGuideHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "eca_guide.manage")).
					Post("/admin/eca-guides", ecaGuideHandlers.HandleAdminCreate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "eca_guide.manage")).
					Post("/admin/eca-guides/generate", ecaGuideHandlers.HandleAdminGenerate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "eca_guide.manage")).
					Patch("/admin/eca-guides/{id}", ecaGuideHandlers.HandleAdminUpdate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "eca_guide.manage")).
					Patch("/admin/eca-guides/{id}/approve", ecaGuideHandlers.HandleAdminApprove)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "eca_guide.manage")).
					Delete("/admin/eca-guides/{id}", ecaGuideHandlers.HandleAdminDelete)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "eca_guide.manage")).
					Patch("/admin/eca-guides/{id}/reject", ecaGuideHandlers.HandleAdminReject)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "eca_guide.manage")).
					Get("/admin/eca-providers", ecaGuideHandlers.HandleAdminListProviders)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "eca_guide.manage")).
					Post("/admin/eca-providers", ecaGuideHandlers.HandleAdminCreateProvider)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "eca_guide.manage")).
					Patch("/admin/eca-providers/{id}", ecaGuideHandlers.HandleAdminUpdateProvider)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "eca_guide.manage")).
					Delete("/admin/eca-providers/{id}", ecaGuideHandlers.HandleAdminDeleteProvider)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "eca_guide.manage")).
					Get("/admin/eca-guides/updates", ecaGuideHandlers.HandleAdminListUpdates)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "eca_guide.manage")).
					Patch("/admin/eca-guides/updates/{id}", ecaGuideHandlers.HandleAdminModerateUpdate)
			})

			// §110 — AI SOP Generator (ADR-121)
			r.With(features.Gate(featureChecker, "sop_generator.enabled")).Group(func(r chi.Router) {
				r.Get("/sop/templates", sopGeneratorHandlers.HandleListTemplates)
				r.Get("/sop/samples", sopGeneratorHandlers.HandleListSamples)
				r.Get("/sop/samples/{id}", sopGeneratorHandlers.HandleGetSample)
				r.Get("/sop/fields", sopGeneratorHandlers.HandleListFields)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.generate")).
					Get("/sop/quota", sopGeneratorHandlers.HandleQuota)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.generate")).
					Post("/sop/generate", sopGeneratorHandlers.HandleGenerate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.generate")).
					Get("/sop/drafts", sopGeneratorHandlers.HandleListDrafts)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.generate")).
					Get("/sop/drafts/{id}", sopGeneratorHandlers.HandleGetDraft)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.generate")).
					Patch("/sop/drafts/{id}", sopGeneratorHandlers.HandleUpdateDraft)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.generate")).
					Delete("/sop/drafts/{id}", sopGeneratorHandlers.HandleDeleteDraft)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Get("/admin/sop/templates", sopGeneratorHandlers.HandleAdminListTemplates)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Post("/admin/sop/templates/generate", sopGeneratorHandlers.HandleAdminGenerateTemplate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Patch("/admin/sop/samples/{id}/approve", sopGeneratorHandlers.HandleAdminApproveSample)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Post("/admin/sop/templates", sopGeneratorHandlers.HandleAdminCreateTemplate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Patch("/admin/sop/templates/{id}", sopGeneratorHandlers.HandleAdminUpdateTemplate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Delete("/admin/sop/templates/{id}", sopGeneratorHandlers.HandleAdminDeleteTemplate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Patch("/admin/sop/templates/{id}/approve", sopGeneratorHandlers.HandleAdminApproveTemplate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Patch("/admin/sop/templates/{id}/reject", sopGeneratorHandlers.HandleAdminRejectTemplate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Get("/admin/sop/samples", sopGeneratorHandlers.HandleAdminListSamples)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Post("/admin/sop/samples", sopGeneratorHandlers.HandleAdminCreateSample)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Patch("/admin/sop/samples/{id}", sopGeneratorHandlers.HandleAdminUpdateSample)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Delete("/admin/sop/samples/{id}", sopGeneratorHandlers.HandleAdminDeleteSample)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Patch("/admin/sop/samples/{id}/reject", sopGeneratorHandlers.HandleAdminRejectSample)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Get("/admin/sop/fields", sopGeneratorHandlers.HandleAdminListFields)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Post("/admin/sop/fields", sopGeneratorHandlers.HandleAdminCreateField)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Patch("/admin/sop/fields/{id}", sopGeneratorHandlers.HandleAdminUpdateField)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "sop_generator.manage")).
					Delete("/admin/sop/fields/{id}", sopGeneratorHandlers.HandleAdminDeleteField)
			})

			// §95 — CV Formatter (ADR-103)
			r.With(features.Gate(featureChecker, "cv_formatter.enabled")).Group(func(r chi.Router) {
				r.Get("/cv-formatter/standards", cvFormatterHandlers.HandleListStandards)
				r.Get("/cv-formatter/standards/{dest}", cvFormatterHandlers.HandleGetStandard)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "cv_formatter.use")).
					Post("/cv-formatter/format", cvFormatterHandlers.HandleFormat)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "cv_formatter.use")).
					Get("/cv-formatter/sessions/{id}", cvFormatterHandlers.HandleGetSession)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "cv_formatter.use")).
					Get("/cv-formatter/sessions/{id}/download", cvFormatterHandlers.HandleDownload)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "cv_formatter.manage")).
					Get("/admin/cv-formatter/standards", cvFormatterHandlers.HandleAdminListStandards)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "cv_formatter.manage")).
					Post("/admin/cv-formatter/standards", cvFormatterHandlers.HandleAdminUpsertStandard)
			})

			// §96 — Housing Guide (ADR-104)
			r.With(features.Gate(featureChecker, "housing_guide.enabled")).Group(func(r chi.Router) {
				r.Get("/housing-guide", housingGuideHandlers.HandleList)
				r.Get("/housing-guide/{id}", housingGuideHandlers.HandleGet)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "housing_guide.manage")).
					Get("/admin/housing-guides", housingGuideHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "housing_guide.manage")).
					Post("/admin/housing-guides", housingGuideHandlers.HandleAdminCreate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "housing_guide.manage")).
					Post("/admin/housing-guides/generate", housingGuideHandlers.HandleAdminGenerate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "housing_guide.manage")).
					Patch("/admin/housing-guides/{id}", housingGuideHandlers.HandleAdminUpdate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "housing_guide.manage")).
					Patch("/admin/housing-guides/{id}/approve", housingGuideHandlers.HandleAdminApprove)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "housing_guide.manage")).
					Patch("/admin/housing-guides/{id}/reject", housingGuideHandlers.HandleAdminReject)
			})

			// §97 — Attestation Guide (ADR-105). Public lookup is anonymous
			// per §97; the seeded attestation_guide.view node is reserved for
			// future member-only gating — today the feature flag is the gate.
			r.With(features.Gate(featureChecker, "attestation_guide.enabled")).Group(func(r chi.Router) {
				r.Get("/attestation", attestationGuideHandlers.HandleList)
				r.Get("/attestation/{id}", attestationGuideHandlers.HandleGet)
				r.Get("/attestation/{id}/export/pdf", attestationGuideHandlers.HandleExportPDF)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "attestation_guide.update"), mw.RateLimit(vkClient.Redis(), "moderate")).
					Post("/attestation/{id}/updates", attestationGuideHandlers.HandleSubmitUpdate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "attestation_guide.manage")).
					Get("/admin/attestation", attestationGuideHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "attestation_guide.manage")).
					Get("/admin/attestation/updates", attestationGuideHandlers.HandleAdminListUpdates)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "attestation_guide.manage")).
					Post("/admin/attestation", attestationGuideHandlers.HandleAdminCreate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "attestation_guide.manage")).
					Patch("/admin/attestation/{id}", attestationGuideHandlers.HandleAdminUpdate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "attestation_guide.manage")).
					Post("/admin/attestation/generate", attestationGuideHandlers.HandleAdminGenerate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "attestation_guide.manage")).
					Patch("/admin/attestation/{id}/approve", attestationGuideHandlers.HandleAdminApprove)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "attestation_guide.manage")).
					Patch("/admin/attestation/updates/{id}", attestationGuideHandlers.HandleAdminReviewUpdate)
			})

			// §99 — Language Test Hub (ADR-107)
			r.With(features.Gate(featureChecker, "language_test_hub.enabled")).Group(func(r chi.Router) {
				r.Get("/language-tests", languageTestHubHandlers.HandleListTests)
				r.Get("/language-tests/requirements", languageTestHubHandlers.HandleListRequirements)
				r.Get("/language-tests/{test_slug}", languageTestHubHandlers.HandleGetTest)
				r.Get("/language-tests/{test_slug}/resources", languageTestHubHandlers.HandleListResources)
				r.Get("/language-tests/{test_slug}/stories", languageTestHubHandlers.HandleListStories)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), mw.RateLimit(vkClient.Redis(), "moderate"), rbac.RequirePermission(rbacResolver, "language_test_hub.story")).
					Post("/language-tests/{test_slug}/stories", languageTestHubHandlers.HandleCreateStory)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "language_test_hub.manage")).
					Get("/admin/language-tests/requirements", languageTestHubHandlers.HandleAdminListRequirements)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "language_test_hub.manage")).
					Post("/admin/language-tests/requirements", languageTestHubHandlers.HandleAdminCreateRequirement)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "language_test_hub.manage")).
					Post("/admin/language-tests/requirements/generate", languageTestHubHandlers.HandleAdminGenerateRequirement)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "language_test_hub.manage")).
					Patch("/admin/language-tests/requirements/{id}/approve", languageTestHubHandlers.HandleAdminApproveRequirement)
			})

			// §100 — Tax Calculator (ADR-108)
			r.With(features.Gate(featureChecker, "tax_calculator.enabled")).Group(func(r chi.Router) {
				r.Get("/tax-calculator", taxCalculatorHandlers.HandleList)
				r.Get("/tax-calculator/treaty", taxCalculatorHandlers.HandleTreaty)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tax_calculator.manage")).
					Get("/admin/tax-calculator", taxCalculatorHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tax_calculator.manage")).
					Post("/admin/tax-calculator/guides", taxCalculatorHandlers.HandleCreateGuide)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tax_calculator.manage")).
					Post("/admin/tax-calculator/guides/generate", taxCalculatorHandlers.HandleGenerateGuide)
				// BUG-005: ADR-108 requires the HITL approve endpoint to
				// check tax_content.review (qualified reviewer), not
				// tax_calculator.manage. A user with manage but not
				// review must not be able to publish tax content.
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tax_content.review")).
					Patch("/admin/tax-calculator/guides/{id}/approve", taxCalculatorHandlers.HandleApproveGuide)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "tax_calculator.manage")).
					Post("/admin/tax-calculator/treaties", taxCalculatorHandlers.HandleUpsertTreaty)
			})

			// ADR-141 — OGA9 push intake (machine route, no session auth;
			// Bearer verified per-org inside the service). Outside the feature
			// gate: federation infrastructure must accept receipts even while
			// the user-facing locator is toggled off.
			r.Post("/integrations/oga9/locator-sync", communityLocatorIntake.HandleLocatorSync)

			// §101 — Diaspora Community Locator (ADR-109)
			r.With(features.Gate(featureChecker, "community_locator.enabled")).Group(func(r chi.Router) {
				r.Get("/community-locator", communityLocatorHandlers.HandleList)
				// BUG-005: org-types endpoint must be registered before
				// /{slug} so chi does not match "org-types" as a slug.
				r.Get("/community-locator/org-types", communityLocatorHandlers.HandleOrgTypes)
				r.Get("/community-locator/{slug}", communityLocatorHandlers.HandleGet)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "community_locator.submit")).
					Post("/community-locator", communityLocatorHandlers.HandleSubmit)
				r.With(auth.OptionalAuth(kr, vkClient.Redis())).
					Get("/community-locator/{id}/join-link", communityLocatorIntake.HandleJoinLink)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "community_locator.claim")).
					Post("/community-locator/{id}/claim", communityLocatorHandlers.HandleClaim)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "community_locator.review")).
					Get("/admin/community-locator", communityLocatorHandlers.HandleAdminList)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "community_locator.review")).
					Patch("/admin/community-locator/{id}/approve", communityLocatorHandlers.HandleAdminApprove)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "community_locator.manage")).
					Patch("/admin/community-locator/{id}/verify", communityLocatorHandlers.HandleAdminVerify)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "community_locator.manage")).
					Post("/admin/community-locator/{id}/pairing", communityLocatorIntake.HandleGeneratePairing)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "community_locator.manage")).
					Patch("/admin/community-locator/{id}/claim/{claim_id}", communityLocatorHandlers.HandleAdminResolveClaim)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "community_locator.manage")).
					Post("/admin/community-locator/generate", communityLocatorHandlers.HandleAdminGenerate)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "community_locator.manage")).
					Patch("/admin/community-locator/{id}/archive", communityLocatorHandlers.HandleAdminArchive)
				r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "community_locator.manage")).
					Delete("/admin/community-locator/{id}", communityLocatorHandlers.HandleAdminDelete)
			})

			// Section 61 — Self-Serve Advertising (ADR-079). Whole surface is
			// gated by feature.ads (ADR-042: 404 when disabled).
			r.With(features.Gate(featureChecker, "feature.ads"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ads.self_serve.create")).
				Get("/org/{org_id}/ads/slots", adsSelfServeHandlers.HandleListSlots)
			r.With(features.Gate(featureChecker, "feature.ads"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ads.self_serve.create")).
				Post("/org/{org_id}/ads/campaigns", adsSelfServeHandlers.HandleCreateCampaign)
			r.With(features.Gate(featureChecker, "feature.ads"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ads.self_serve.manage")).
				Get("/org/{org_id}/ads/campaigns", adsSelfServeHandlers.HandleListCampaigns)
			r.With(features.Gate(featureChecker, "feature.ads"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ads.self_serve.manage")).
				Get("/org/{org_id}/ads/campaigns/{id}", adsSelfServeHandlers.HandleGetCampaign)
			r.With(features.Gate(featureChecker, "feature.ads"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ads.self_serve.manage")).
				Patch("/org/{org_id}/ads/campaigns/{id}", adsSelfServeHandlers.HandleUpdateCampaign)
			r.With(features.Gate(featureChecker, "feature.ads"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ads.self_serve.manage")).
				Post("/org/{org_id}/ads/campaigns/{id}/pause", adsSelfServeHandlers.HandlePauseCampaign)
			r.With(features.Gate(featureChecker, "feature.ads"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ads.self_serve.manage")).
				Post("/org/{org_id}/ads/campaigns/{id}/resume", adsSelfServeHandlers.HandleResumeCampaign)
			r.With(features.Gate(featureChecker, "feature.ads"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ads.self_serve.manage")).
				Post("/org/{org_id}/ads/campaigns/{id}/end", adsSelfServeHandlers.HandleEndCampaign)
			r.With(features.Gate(featureChecker, "feature.ads"), auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "ads.self_serve.stats")).
				Get("/org/{org_id}/ads/campaigns/{id}/stats", adsSelfServeHandlers.HandleGetStats)

			// Section 77 — Mobile Push Devices (ADR-074)
			// Device token registration for FCM/APNs push delivery.
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "push.receive")).
				Post("/me/devices", devicesHandlers.HandleRegisterDevice)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "push.receive")).
				Delete("/me/devices/{device_id}", devicesHandlers.HandleDeregisterDevice)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "push.receive")).
				Get("/me/devices", devicesHandlers.HandleListDevices)
			// Admin push test (ADR-074).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "push.manage")).
				Post("/admin/push/test", devicesHandlers.HandleAdminTestPush)

			// Newsletter public routes (Section 62 — ADR-080).
			// Unsubscribe via token (no auth) + subscriber preferences.
			// Rate-limited: the bare ?email= path is unauthenticated and
			// must not be abusable for mass-unsubscription.
			r.With(mw.RateLimit(vkClient.Redis(), "loose")).Delete("/newsletter/unsubscribe", newsletterHandlers.HandleUnsubscribe)
			// RFC 8058 one-click: email clients POST List-Unsubscribe=One-Click
			// (audit NL-04). Same handler — token path is method-agnostic.
			r.With(mw.RateLimit(vkClient.Redis(), "loose")).Post("/newsletter/unsubscribe", newsletterHandlers.HandleUnsubscribe)
			// GET on the same URI is the human-facing path for clients that
			// GET (not POST) the List-Unsubscribe header URI — 302 to the
			// frontend unsubscribe page (§62, self-hosted transport).
			r.With(mw.RateLimit(vkClient.Redis(), "loose")).Get("/newsletter/unsubscribe", newsletterHandlers.HandleUnsubscribeRedirect)
			// Native open/click tracking for self-hosted MTA transport (§62):
			// HMAC-signed URLs injected at send time — provider transports
			// report the same events via /newsletter/webhook instead.
			r.With(mw.RateLimit(vkClient.Redis(), "loose")).Get("/newsletter/track/open", newsletterHandlers.HandleTrackOpen)
			r.With(mw.RateLimit(vkClient.Redis(), "loose")).Get("/newsletter/track/click", newsletterHandlers.HandleTrackClick)
			// Double opt-in confirmation (migration 001170, audit NL-I1) —
			// single-use purpose='confirm' token, public + rate-limited.
			r.With(mw.RateLimit(vkClient.Redis(), "loose")).Get("/newsletter/confirm", newsletterHandlers.HandleConfirm)
			// Provider bounce/complaint webhook (§62 Compliance, ADR-080 §4).
			// Authenticated via X-Webhook-Secret shared secret, not user auth.
			r.Post("/newsletter/webhook", newsletterHandlers.HandleWebhook)
			// Subscriber preferences — gated by newsletter.subscribe (§62 RBAC,
			// ADR-080 §6: "subscribe/unsubscribe own email").
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.subscribe")).
				Get("/newsletter/preferences", newsletterHandlers.HandleGetPreferences)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.subscribe")).
				Patch("/newsletter/preferences", newsletterHandlers.HandleUpdatePreferences)
			// Admin newsletter stats (Section 62).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "newsletter.manage")).
				Get("/admin/newsletter/stats", newsletterHandlers.HandleAdminStats)

			// Section 60 — Referral System (ADR-078) public + me routes.
			// Admin referral/program routes are wired above (referral.manage).
			// /ref/{code} is public; click tracking enqueues referral:record_click.
			// NOTE: /r/{code} is already used by the affiliate redirect (§56),
			// so the referral system uses /ref/{code} to avoid a route collision.
			// The JEOS catalog (§60) lists /r/:code; this is a documented
			// deviation — see the comment in .jeos/sections/60-referral-system.md.
			r.Get("/ref/{code}", referralHandlers.HandleRedirect)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "referral.use")).
				Get("/me/referral", referralHandlers.HandleGetMyCode)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "referral.use")).
				Get("/me/referral/history", referralHandlers.HandleMyHistory)
			// V2 admin referral moderation routes (ADR-078).
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "referral.manage")).
				Get("/admin/referrals", referralHandlers.HandleAdminListReferrals)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "referral.manage")).
				Get("/admin/referrals/stats", referralHandlers.HandleAdminReferralStats)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "referral.manage")).
				Get("/admin/referrals/flagged", referralHandlers.HandleAdminFlagged)
			r.With(auth.RequireAuth(kr, vkClient.Redis()), rbac.RequirePermission(rbacResolver, "referral.manage")).
				Patch("/admin/referrals/{id}/resolve", referralHandlers.HandleAdminResolveFlagged)
		})
	})

	// Payment webhook routes — inside /api/v1 with a tighter rate limit.
	// Payment providers (Paystack, Stripe, NOWPayments) can send
	// high-frequency webhook traffic.
	// NOTE: These are registered inside the existing /api/v1 group above.

	// Super-admin Control Panel routes (Section 21).
	// Platform-scoped, requires auth + control.panel.access permission.
	r.Group(func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler { return next })
		// §123 api_surface lockdown — when feature.control_api_lockdown is
		// enabled every /control/* request answers 503 surface_locked, before
		// auth reveals anything about the surface.
		r.Use(gates.RequireSurfaceOpen(featureChecker, "feature.control_api_lockdown"))
		r.Use(auth.RequireAuth(kr, vkClient.Redis()))
		r.Use(rbac.RequirePermission(rbacResolver, "control.panel.access"))
		// Audit finding C1: enforce double-submit CSRF on all mutating /control/* requests.
		// NOTE: the /control group is mounted at the TOP LEVEL (r.Route("/control", ...)
		// outside the /api/v1 group), so real request paths are "/control/...", NOT
		// "/api/v1/control/...". The prefix MUST be "/control/" or protection is silently
		// never applied.
		// WithOriginCheck adds defense-in-depth Origin validation (see /api/v1 group).
		r.Use(csrf.Middleware([]string{"/control/"}, csrf.IsNonCookieAuthenticated, csrf.WithOriginCheck(mw.IsOriginAllowed), csrf.WithCookiePrefix(cfg.CookiePrefix)))
		// Audit finding M1: (re)issue the csrf_token cookie for control-panel
		// requests so the SPA always has a valid double-submit token available.
		r.Use(csrf.EnsureCookie(cfg.CookieDomain, cfg.IsProduction()))

		// Same JSON-body backstop as /api/v1 — control routes don't carry
		// bulk payloads.
		r.Use(mw.RequestBodyLimit(16 << 20))

		r.Route("/control", func(r chi.Router) {
			// System Settings — canonical RBAC per Section 21.
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.view")).
				Get("/system-settings", controlHandlers.ListSystemSettings)
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.edit")).
				Patch("/system-settings", controlHandlers.UpdateSystemSettings)
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.edit")).
				Patch("/system-settings/{key}", controlHandlers.UpdateSystemSetting)
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.edit")).
				Post("/system-settings/{key}/reset", controlHandlers.ResetSystemSetting)

			// Edge CDN (ADR-134) — status + credential validation for the
			// Settings → Edge CDN category.
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.view")).
				Get("/cdn/status", controlHandlers.CDNStatus)
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.edit")).
				Post("/cdn/test-purge", controlHandlers.CDNTestPurge)

			// Seed / enrichment ops (Control → Seeds) — space creation +
			// population, gated on the spaces management node.
			r.With(rbac.RequirePermission(rbacResolver, "admin.spaces.manage")).
				Get("/seeds", controlHandlers.ListSeedOps)
			r.With(rbac.RequirePermission(rbacResolver, "admin.spaces.manage")).
				Get("/seeds/task-types", controlHandlers.ListSeedTaskTypes)
			r.With(rbac.RequirePermission(rbacResolver, "admin.spaces.manage")).
				Post("/seeds/enqueue", controlHandlers.EnqueueSeed)

			// Infrastructure Health
			r.Get("/health", controlHandlers.HealthCheck)
			// Ref: japaconnect-engineering/sections/21-control-panel.md (Database Health Tooling)
			// DB health and vacuum routes require dedicated permission nodes separate
			// from control.panel.access so access can be delegated narrowly.
			r.With(rbac.RequirePermission(rbacResolver, "platform.db.health_view")).
				Get("/health/db", controlHandlers.DBHealthCheck)
			r.With(rbac.RequirePermission(rbacResolver, "platform.db.vacuum_trigger")).
				Post("/health/db/vacuum", controlHandlers.DBVacuum)

			// Queue Monitor — granular RBAC (platform.queue.*).
			r.With(rbac.RequirePermission(rbacResolver, "platform.queue.view")).
				Get("/queue/stats", controlHandlers.QueueStats)
			r.With(rbac.RequirePermission(rbacResolver, "platform.queue.view")).
				Get("/queue/{queue_name}/tasks", controlHandlers.ListQueueTasks)
			r.With(rbac.RequirePermission(rbacResolver, "platform.queue.manage")).
				Post("/queue/{queue_name}/tasks/{task_id}/retry", controlHandlers.RetryQueueTask)
			r.With(rbac.RequirePermission(rbacResolver, "platform.queue.manage")).
				Post("/queue/{queue_name}/tasks/{task_id}/archive", controlHandlers.ArchiveQueueTask)
			r.With(rbac.RequirePermission(rbacResolver, "platform.queue.manage")).
				Delete("/queue/{queue_name}/tasks/{task_id}", controlHandlers.DeleteQueueTask)
			r.With(rbac.RequirePermission(rbacResolver, "platform.queue.manage")).
				Post("/queue/{queue_name}/archive", controlHandlers.ArchiveAllQueueTasks)
			r.With(rbac.RequirePermission(rbacResolver, "platform.queue.manage")).
				Post("/queue/{queue_name}/requeue", controlHandlers.RequeueAllQueueTasks)
			r.With(rbac.RequirePermission(rbacResolver, "platform.queue.manage")).
				Post("/queue/{queue_name}/purge", controlHandlers.PurgeQueueTasks)
			r.With(rbac.RequirePermission(rbacResolver, "platform.queue.view")).
				Get("/queue/dlq", controlHandlers.ListDLQ)
			r.With(rbac.RequirePermission(rbacResolver, "platform.queue.manage")).
				Post("/queue/dlq/{task_id}/retry", controlHandlers.RetryDLQTask)
			r.With(rbac.RequirePermission(rbacResolver, "platform.queue.manage")).
				Delete("/queue/dlq/{task_id}", controlHandlers.DiscardDLQTask)
			r.With(rbac.RequirePermission(rbacResolver, "platform.queue.manage")).
				Post("/queue/dlq/discard-all", controlHandlers.DiscardAllDLQ)

			// Agent Console (specs/2026-12-19) — operator CLI-session console.
			// Granular RBAC (control.console.*); the group gate remains
			// control.panel.access. POST /console-jobs/clear is registered
			// before /console-jobs/{id} so chi never binds "clear" as an id.
			r.With(rbac.RequirePermission(rbacResolver, "control.console.view")).
				Get("/console-workflows", controlHandlers.ListConsoleWorkflows)
			r.With(rbac.RequirePermission(rbacResolver, "control.console.view")).
				Get("/console-config", controlHandlers.GetConsoleConfig)
			r.With(rbac.RequirePermission(rbacResolver, "control.console.delete")).
				Post("/console-jobs/clear", controlHandlers.ClearConsoleJobs)
			r.With(rbac.RequirePermission(rbacResolver, "control.console.view")).
				Get("/console-jobs", controlHandlers.ListConsoleJobs)
			r.With(rbac.RequirePermission(rbacResolver, "control.console.view")).
				Get("/console-jobs/{id}", controlHandlers.GetConsoleJob)
			r.With(rbac.RequirePermission(rbacResolver, "control.console.create")).
				Post("/console-jobs", controlHandlers.CreateConsoleJob)
			r.With(rbac.RequirePermission(rbacResolver, "control.console.edit")).
				Patch("/console-jobs/{id}", controlHandlers.UpdateConsoleJob)
			r.With(rbac.RequirePermission(rbacResolver, "control.console.delete")).
				Delete("/console-jobs/{id}", controlHandlers.DeleteConsoleJob)

			// Cron / Scheduler jobs (audit C3) — granular RBAC (platform.cron.*).
			r.With(rbac.RequirePermission(rbacResolver, "platform.cron.view")).
				Get("/cron/jobs", controlHandlers.ListCronJobs)
			r.With(rbac.RequirePermission(rbacResolver, "platform.cron.manage")).
				Post("/cron/jobs", controlHandlers.CreateCronJob)
			r.With(rbac.RequirePermission(rbacResolver, "platform.cron.manage")).
				Patch("/cron/jobs/{id}", controlHandlers.UpdateCronJob)
			r.With(rbac.RequirePermission(rbacResolver, "platform.cron.manage")).
				Delete("/cron/jobs/{id}", controlHandlers.DeleteCronJob)
			r.With(rbac.RequirePermission(rbacResolver, "platform.cron.manage")).
				Post("/cron/jobs/{id}/trigger", controlHandlers.TriggerCronJob)
			r.With(rbac.RequirePermission(rbacResolver, "platform.cron.manage")).
				Post("/cron/jobs/{id}/pause", controlHandlers.PauseCronJob)
			r.With(rbac.RequirePermission(rbacResolver, "platform.cron.manage")).
				Post("/cron/jobs/{id}/unpause", controlHandlers.UnpauseCronJob)

			// Cache Management — granular RBAC (platform.cache.*).
			r.With(rbac.RequirePermission(rbacResolver, "platform.cache.view")).
				Get("/cache/stats", controlHandlers.CacheStats)
			r.With(rbac.RequirePermission(rbacResolver, "platform.cache.manage")).
				Post("/cache/flush", controlHandlers.FlushCache)

			// Security — granular RBAC (platform.security.*).
			r.With(rbac.RequirePermission(rbacResolver, "platform.security.view")).
				Get("/security/scan", controlHandlers.ListSecurityScanResults)
			r.With(rbac.RequirePermission(rbacResolver, "platform.security.manage")).
				Post("/security/scan", controlHandlers.TriggerSecurityScan)
			r.With(rbac.RequirePermission(rbacResolver, "platform.security.view")).
				Get("/security", controlHandlers.SecurityOverview)
			r.With(rbac.RequirePermission(rbacResolver, "platform.security.view")).
				Get("/security/ip-blocks", controlHandlers.ListIPBlocks)
			r.With(rbac.RequirePermission(rbacResolver, "platform.security.manage")).
				Post("/security/ip-blocks", controlHandlers.CreateIPBlock)
			r.With(rbac.RequirePermission(rbacResolver, "platform.security.manage")).
				Delete("/security/ip-blocks/{id}", controlHandlers.DeleteIPBlock)
			r.With(rbac.RequirePermission(rbacResolver, "platform.security.manage")).
				Post("/security/{id}/resolve", analyticsHandlers.ResolveSecurityScanResult)
			r.With(rbac.RequirePermission(rbacResolver, "platform.security.manage")).
				Delete("/security/{id}", analyticsHandlers.DeleteSecurityScanResult)

			// API Keys (moved from /admin/api-keys)
			// Granular RBAC per Section 47 lines 233–238 (PUB-007):
			// api.keys.view.all — list/get any key
			// api.keys.manage — create/suspend/revoke/delete/update tier
			// api.keys.analytics.view — usage analytics
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.view.all")).
				Get("/api-keys", publicAPIHandlers.ListAllKeys)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Post("/api-keys", controlHandlers.CreateAPIKey)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Post("/api-keys/batch-delete", controlHandlers.DeleteAPIKeysBatch)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.view.all")).
				Get("/api-keys/{id}", controlHandlers.GetAPIKey)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Patch("/api-keys/{id}", controlHandlers.UpdateAPIKey)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Post("/api-keys/{id}/revoke", publicAPIHandlers.RevokeKey)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Delete("/api-keys/{id}", controlHandlers.DeleteAPIKey)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Post("/api-keys/{id}/suspend", publicAPIHandlers.SuspendKey)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Delete("/api-keys/{id}/suspend", publicAPIHandlers.UnsuspendKey)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.analytics.view")).
				Get("/api-keys/analytics", controlHandlers.GetAPIKeyAnalytics)

			// AI Budget — granular RBAC (BUG-007: previously only control.panel.access).
			// ai.budget.view gates the dashboard; ai.budget.manage gates the threshold update.
			r.With(rbac.RequirePermission(rbacResolver, "ai.budget.view")).
				Get("/ai-budget", controlHandlers.GetAIBudget)
			r.With(rbac.RequirePermission(rbacResolver, "ai.budget.manage")).
				Patch("/ai-budget", controlHandlers.UpdateAIBudget)

			// AI Providers — granular RBAC (BUG-007: previously only control.panel.access).
			// ai.providers.view gates list/get; ai.providers.manage gates create/update/delete/test.
			// Super-admin CRUD for runtime-managed AI provider configs (migration 000269).
			// Changes hot-reload the dispatcher.
			r.With(rbac.RequirePermission(rbacResolver, "ai.providers.view")).
				Get("/ai-providers", controlHandlers.ListAIProviders)
			r.With(rbac.RequirePermission(rbacResolver, "ai.providers.view")).
				Get("/ai-providers/types", controlHandlers.GetAIProviderTypes)
			r.With(rbac.RequirePermission(rbacResolver, "ai.providers.manage")).
				Post("/ai-providers", controlHandlers.CreateAIProvider)
			r.With(rbac.RequirePermission(rbacResolver, "ai.providers.manage")).
				Post("/ai-providers/fetch-models", controlHandlers.FetchAIModels)
			r.With(rbac.RequirePermission(rbacResolver, "ai.providers.view")).
				Get("/ai-providers/{id}", controlHandlers.GetAIProvider)
			r.With(rbac.RequirePermission(rbacResolver, "ai.providers.manage")).
				Patch("/ai-providers/{id}", controlHandlers.UpdateAIProvider)
			r.With(rbac.RequirePermission(rbacResolver, "ai.providers.manage")).
				Delete("/ai-providers/{id}", controlHandlers.DeleteAIProvider)
			r.With(rbac.RequirePermission(rbacResolver, "ai.providers.manage")).
				Post("/ai-providers/{id}/test", controlHandlers.TestAIProvider)

			// Email Providers — granular RBAC (email.providers.* nodes).
			// Super-admin CRUD for runtime-managed email provider configs
			// (migration 001121, ADR-015). Changes hot-reload the dispatcher.
			r.With(rbac.RequirePermission(rbacResolver, "email.providers.view")).
				Get("/email-providers", controlHandlers.ListEmailProviders)
			r.With(rbac.RequirePermission(rbacResolver, "email.providers.view")).
				Get("/email-providers/types", controlHandlers.GetEmailProviderTypes)
			r.With(rbac.RequirePermission(rbacResolver, "email.providers.manage")).
				Post("/email-providers", controlHandlers.CreateEmailProvider)
			r.With(rbac.RequirePermission(rbacResolver, "email.providers.view")).
				Get("/email-providers/{id}", controlHandlers.GetEmailProvider)
			r.With(rbac.RequirePermission(rbacResolver, "email.providers.manage")).
				Patch("/email-providers/{id}", controlHandlers.UpdateEmailProvider)
			r.With(rbac.RequirePermission(rbacResolver, "email.providers.manage")).
				Delete("/email-providers/{id}", controlHandlers.DeleteEmailProvider)
			r.With(rbac.RequirePermission(rbacResolver, "email.providers.manage")).
				Post("/email-providers/{id}/test", controlHandlers.TestEmailProvider)

			// AI BYOK provider allowlist — same ai.providers.* nodes as
			// ai-providers. Rows are the storefront users attach keys against.
			r.With(rbac.RequirePermission(rbacResolver, "ai.providers.view")).
				Get("/ai-byok-providers", controlHandlers.ListByokProviders)
			r.With(rbac.RequirePermission(rbacResolver, "ai.providers.manage")).
				Post("/ai-byok-providers", controlHandlers.CreateByokProvider)
			r.With(rbac.RequirePermission(rbacResolver, "ai.providers.view")).
				Get("/ai-byok-providers/{id}", controlHandlers.GetByokProvider)
			r.With(rbac.RequirePermission(rbacResolver, "ai.providers.manage")).
				Patch("/ai-byok-providers/{id}", controlHandlers.UpdateByokProvider)
			r.With(rbac.RequirePermission(rbacResolver, "ai.providers.manage")).
				Delete("/ai-byok-providers/{id}", controlHandlers.DeleteByokProvider)

			// Audit Log — granular RBAC (audit.logs.*). Viewing is read-only;
			// delete/clear are destructive and gated by audit.logs.delete.
			r.With(rbac.RequirePermission(rbacResolver, "audit.logs.view")).
				Get("/audit-logs", controlHandlers.ListAuditLogs)
			r.With(rbac.RequirePermission(rbacResolver, "audit.logs.view")).
				Get("/audit-logs/filters", controlHandlers.GetAuditLogFilters)
			r.With(rbac.RequirePermission(rbacResolver, "audit.logs.delete")).
				Delete("/audit-logs/{id}", controlHandlers.DeleteAuditLog)
			r.With(rbac.RequirePermission(rbacResolver, "audit.logs.delete")).
				Post("/audit-logs/clear", controlHandlers.ClearAuditLogs)

			// Task types catalog (drives cron job editor type dropdown)
			r.Get("/task-types", controlHandlers.ListTaskTypes)

			// Schedule presets + tier names (drives cron/backup-configs UI dropdowns)
			r.Get("/cron/schedule-presets", controlHandlers.ListSchedulePresets)

			// API scopes catalog (drives API key scope editor dropdown)
			r.Get("/api-scopes", rbacHandlers.ListAllScopes)

			// Deployments
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.view")).
				Get("/deployments", controlHandlers.ListDeployments)

			// Permission Nodes — list all registered permission nodes. Gated
			// on the RBAC view node for parity with the admin roles surface.
			r.With(rbac.RequirePermission(rbacResolver, "admin.roles.view")).
				Get("/permission-nodes", controlHandlers.ListPermissionNodes)

			// Webhook Endpoints — control-panel CRUD. Mutations require
			// api.keys.manage (outbound-integration secrets surface); reads
			// require api.keys.view.all. The /control group gate
			// (control.panel.access) still applies underneath.
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.view.all")).
				Get("/webhooks", webhookHandlers.ListWebhooks)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.view.all")).
				Get("/webhooks/{id}", webhookHandlers.GetWebhook)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Post("/webhooks", webhookHandlers.CreateWebhook)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Patch("/webhooks/{id}", webhookHandlers.UpdateWebhook)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Delete("/webhooks/{id}", webhookHandlers.DeleteWebhook)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Post("/webhooks/{id}/test", webhookHandlers.TestWebhook)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.view.all")).
				Post("/webhooks/{id}/verify", webhookHandlers.VerifyWebhook)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.view.all")).
				Get("/webhooks/{id}/deliveries", webhookHandlers.ListDeliveries)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Post("/webhooks/{id}/deliveries/{delivery_id}/retry", webhookHandlers.RetryDelivery)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.view.all")).
				Get("/webhook-events", webhookHandlers.ListWebhookEvents)

			// OAuth Clients — control-panel CRUD. Client secrets are
			// credential material, so mutations require api.keys.manage and
			// reads require api.keys.view.all.
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.view.all")).
				Get("/oauth-clients", controlHandlers.ListOAuthClients)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.view.all")).
				Get("/oauth-clients/{id}", controlHandlers.GetOAuthClient)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Post("/oauth-clients", controlHandlers.CreateOAuthClient)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Patch("/oauth-clients/{id}", controlHandlers.UpdateOAuthClient)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Delete("/oauth-clients/{id}", controlHandlers.DeleteOAuthClient)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.manage")).
				Post("/oauth-clients/{id}/rotate-secret", controlHandlers.RotateOAuthClientSecret)
			r.With(rbac.RequirePermission(rbacResolver, "api.keys.view.all")).
				Get("/oauth-providers", controlHandlers.ListOAuthProviders)

			// Extensions — control-panel CRUD (feature_flags is the single source of truth).
			// Toggling or re-configuring an extension changes platform behavior,
			// so mutations require system.settings.edit; reads require
			// system.settings.view.
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.view")).
				Get("/extensions", controlHandlers.ListExtensions)
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.edit")).
				Patch("/extensions/{key}", controlHandlers.UpdateExtension)
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.edit")).
				Post("/extensions/{key}/enable", controlHandlers.EnableExtension)
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.edit")).
				Post("/extensions/{key}/disable", controlHandlers.DisableExtension)
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.edit")).
				Patch("/extensions/{key}/rollout", controlHandlers.UpdateExtensionRollout)
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.edit")).
				Delete("/extensions/{key}", controlHandlers.DeleteExtension)

			// Backup Configs — control-panel CRUD. Backups capture full
			// platform data and can trigger expensive jobs, so mutations
			// require system.settings.edit; reads require system.settings.view.
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.view")).
				Get("/backup-configs", controlHandlers.ListBackupConfigs)
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.edit")).
				Post("/backup-configs", controlHandlers.CreateBackupConfig)
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.edit")).
				Patch("/backup-configs/{id}", controlHandlers.UpdateBackupConfig)
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.edit")).
				Delete("/backup-configs/{id}", controlHandlers.DeleteBackupConfig)
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.edit")).
				Post("/backup-configs/{id}/trigger", controlHandlers.TriggerBackup)
			r.With(rbac.RequirePermission(rbacResolver, "system.settings.view")).
				Get("/backup-targets", controlHandlers.ListBackupTargets)

			// Wallet Currencies — super_admin CRUD
			r.With(rbac.RequirePermission(rbacResolver, "wallet.currency.manage")).
				Get("/wallet/currencies", walletHandlers.ControlListCurrencies)
			r.With(rbac.RequirePermission(rbacResolver, "wallet.currency.manage")).
				Post("/wallet/currencies", walletHandlers.ControlCreateCurrency)
			r.With(rbac.RequirePermission(rbacResolver, "wallet.currency.manage")).
				Patch("/wallet/currencies/{code}", walletHandlers.ControlUpdateCurrency)
			r.With(rbac.RequirePermission(rbacResolver, "wallet.currency.manage")).
				Delete("/wallet/currencies/{code}", walletHandlers.ControlDeleteCurrency)

			// AT Protocol (Section 127) — ops surface for the hosted mini-PDS:
			// account inventory, stats, and the appview conformance check that
			// doubles as the release gate. Requires feature.atproto on.
			r.With(features.Gate(featureChecker, "feature.atproto")).Group(func(r chi.Router) {
				r.With(rbac.RequirePermission(rbacResolver, "atproto.accounts.view")).
					Get("/atproto/accounts", atprotoHandlers.ListAccounts)
				r.With(rbac.RequirePermission(rbacResolver, "atproto.accounts.view")).
					Get("/atproto/stats", atprotoHandlers.GetStats)
				r.With(rbac.RequirePermission(rbacResolver, "atproto.accounts.view")).
					Post("/atproto/conformance", atprotoHandlers.RunConformanceCheck)
				r.With(rbac.RequirePermission(rbacResolver, "atproto.accounts.view")).
					Get("/atproto/conformance", atprotoHandlers.ListConformanceRuns)
				// A6-1 lifecycle ops — force-disable holds past member
				// self re-enable; tombstone is terminal erasure.
				r.With(rbac.RequirePermission(rbacResolver, "atproto.accounts.manage")).
					Post("/atproto/accounts/{id}/disable", atprotoHandlers.AdminDisableAccount)
				r.With(rbac.RequirePermission(rbacResolver, "atproto.accounts.manage")).
					Post("/atproto/accounts/{id}/reactivate", atprotoHandlers.AdminReactivateAccount)
				r.With(rbac.RequirePermission(rbacResolver, "atproto.accounts.manage")).
					Post("/atproto/accounts/{id}/tombstone", atprotoHandlers.AdminTombstoneAccount)
				// A6-2 — the did:web→did:plc backfill lever; idempotent
				// enqueue of atproto:plc_migrate.
				r.With(rbac.RequirePermission(rbacResolver, "atproto.accounts.manage")).
					Post("/atproto/accounts/{id}/migrate-plc", atprotoHandlers.AdminMigratePLC)
			})
		})
	})

	return r
}

// ---------------------------------------------------------------------------
// Adapter: literals.Catalog → worker.literalResolver
// ---------------------------------------------------------------------------

// literalResolverAdapter adapts *literals.Catalog to the worker package's
// RenderContext-free literalResolver interface. The worker cannot import
// internal/literals (import cycle via geoip→auth→worker), so the render
// context is bound here: a request-independent context — worker output is
// cached/shared, not per-visitor.
type literalResolverAdapter struct {
	cat *literals.Catalog
}

func (a literalResolverAdapter) ResolveFields(ctx context.Context, v any) {
	a.cat.ResolveFields(ctx, v, literals.NewContext(ctx, ""))
}

func (a literalResolverAdapter) ResolveText(ctx context.Context, s string) string {
	return a.cat.ResolveText(ctx, s, literals.NewContext(ctx, ""))
}

// ---------------------------------------------------------------------------
// Adapter: rbac.RBAC → features.AudienceResolver
// ---------------------------------------------------------------------------

// audienceResolverAdapter adapts rbac.RBAC to the features package's
// AudienceResolver interface so caller-scoped flag evaluation (EvalFlag,
// EvalAll via BuildScope) can apply group/permission/super_admin overlays
// without internal/features importing internal/rbac.
// Ref: docs/superpowers/specs/2026-10-07-unified-feature-rollout-design.md §5.1.
type audienceResolverAdapter struct{ rbac *rbac.RBAC }

func (a audienceResolverAdapter) ResolveScope(ctx context.Context, userID pgtype.UUID) (map[string]bool, map[string]bool, bool, error) {
	uc, err := a.rbac.GetUserContext(ctx, userID)
	if err != nil {
		return nil, nil, false, err
	}

	groups := make(map[string]bool, len(uc.Groups))
	for _, g := range uc.Groups {
		groups[g.Slug] = true
	}

	return groups, uc.Permissions, a.rbac.IsSuperAdmin(ctx, userID), nil
}

// ---------------------------------------------------------------------------
// Adapter: geoip.Reader → control.GeoIPHealthChecker
// ---------------------------------------------------------------------------

// geoIPHealth exposes GeoIP database load status to the Control Panel
// health view (Section 37). The *Pending flags record which database paths
// were configured so each check only appears when an operator asked for
// that database — an unconfigured .mmdb is "not set up", not "down".
type geoIPHealth struct {
	reader      *geoip.Reader
	cityPending bool
	anonPending bool
}

func (g geoIPHealth) IsLoaded() bool            { return g.reader.IsLoaded() }
func (g geoIPHealth) CityConfigured() bool      { return g.cityPending }
func (g geoIPHealth) AnonymousConfigured() bool { return g.anonPending }
func (g geoIPHealth) AnonymousLoaded() bool     { return g.reader.AnonymousLoaded() }

// ---------------------------------------------------------------------------
// Adapter: wallet.Service → payments.CreditSpender
// ---------------------------------------------------------------------------

// walletCreditAdapter adapts wallet.Service to implement payments.CreditSpender.
type walletCreditAdapter struct {
	svc *wallet.Service
}

func (a *walletCreditAdapter) SpendCredits(
	ctx context.Context,

	userID pgtype.UUID,
	input payments.CreditSpendInput,
) (int64, error) {
	return a.svc.SpendCredits(ctx, userID, wallet.SpendCreditsInput{
		Amount:      input.Amount,
		Source:      input.Source,
		Reference:   input.Reference,
		PurposeType: input.PurposeType,
		PurposeID:   input.PurposeID,
	})
}

// walletPaymentAdapter adapts payments.Service to implement wallet.PaymentCreator.
// This lets the wallet create credit-purchase payment rows via the Section 17
// payment provider abstraction without importing the payments package.
type walletPaymentAdapter struct {
	svc *payments.Service
}

func (a *walletPaymentAdapter) CreatePayment(
	ctx context.Context,
	userID pgtype.UUID,
	input wallet.PaymentCreateInput,
) (wallet.PaymentCreateResult, error) {
	createResult, err := a.svc.CreatePayment(ctx, userID, payments.CreatePaymentInput{
		Provider:     input.Provider,
		PurposeType:  input.PurposeType,
		PurposeID:    input.PurposeID,
		Amount:       input.Amount,
		Currency:     input.Currency,
		Metadata:     input.Metadata,
		DiscountCode: input.DiscountCode,
	})
	if err != nil {
		// Payments-layer sentinels translate to wallet ones so the
		// currency handler maps a distinct code rather than the
		// errPaymentInitiation catch-all.
		if errors.Is(err, payments.ErrProviderNotConfigured) {
			return wallet.PaymentCreateResult{}, wallet.ErrProviderNotConfigured
		}
		return wallet.PaymentCreateResult{}, err
	}

	payment := createResult.Payment
	result := wallet.PaymentCreateResult{
		ID:          payment.ID.String(),
		Provider:    payment.Provider,
		Status:      payment.Status,
		Amount:      payment.Amount,
		Currency:    payment.Currency,
		CheckoutURL: createResult.CheckoutURL,
	}

	if payment.ProviderRef != nil {
		result.ProviderRef = *payment.ProviderRef
	}

	return result, nil
}

// commentNotificationAdapter adapts notifications.Service.DispatchNotification
// (returns DispatchResult) to the comments.NotificationDispatcher and
// content.MentionNotifier interfaces (both return only error). The
// DispatchResult is discarded — comment/mention notifications are
// fire-and-forget per Rule 8.
type commentNotificationAdapter struct {
	svc *notifications.Service
}

// gamificationNotifierAdapter adapts notifications.Service.CreateNotification
// to the gamification.Notifier interface (BUG-GAMMA-003, ADR-082 §2).
// Badge-award and challenge-completion notifications are fire-and-forget
// per Rule 8. The actor is the system (zero UUID) and the subject is the
// badge/challenge itself.
// gamificationActivityEmitter adapts *wallet.Service to the
// gamification.ActivityEmitter interface (mirrors the package-local
// EmitActivityInput/EmitActivityEvent types).
type gamificationActivityEmitter struct {
	svc *wallet.Service
}

func (a gamificationActivityEmitter) EmitActivityEvent(ctx context.Context, userID pgtype.UUID, input gamification.EmitActivityInput) (gamification.EmitActivityEvent, error) {
	event, err := a.svc.EmitActivityEvent(ctx, userID, wallet.EmitActivityEventInput{
		ActivityKey: input.ActivityKey,
		Reference:   input.Reference,
		Payload:     input.Payload,
	})
	if err != nil {
		return gamification.EmitActivityEvent{}, err
	}
	return gamification.EmitActivityEvent{ID: event.ID}, nil
}

func (a gamificationActivityEmitter) EnqueueProcessActivityEvent(ctx context.Context, eventID pgtype.UUID) error {
	return a.svc.EnqueueProcessActivityEvent(ctx, eventID)
}

type gamificationNotifierAdapter struct {
	svc *notifications.Service
}

func (a gamificationNotifierAdapter) Notify(ctx context.Context, recipientID pgtype.UUID, nType, title, body, actionURL string) error {
	var zeroUUID pgtype.UUID
	return a.svc.CreateNotification(ctx, recipientID, nType, "system", zeroUUID, nType, zeroUUID, title, body, actionURL)
}

// adsNotificationAdapter adapts notifications.Service.DispatchNotification to
// the adsselfserve.Notifier interface. Campaign status notifications
// (approved/rejected) are fire-and-forget per Rule 8.
// Ref: japaconnect-engineering/sections/61-self-serve-ads.md (Asynq Tasks).
type adsNotificationAdapter struct {
	svc *notifications.Service
}

func (a adsNotificationAdapter) DispatchNotification(
	ctx context.Context,
	recipientID pgtype.UUID,
	nType, subjectTitle string,
	actorID pgtype.UUID,
	subjectType string,
	subjectID pgtype.UUID,
	subjectURL string,
) error {
	_, err := a.svc.DispatchNotification(ctx, recipientID, nType, subjectTitle,
		actorID, subjectType, subjectID, subjectURL)
	return err
}

// sourceTagEnsurerAdapter adapts tags.Service to the worker's
// SourceTagEnsurer port — materializes directory tags for keywords the
// metadata worker writes post-approval. Mirrors handlers.createSourceTags:
// single-token keywords only (multi-word strings are not sluggable chips),
// skip existing tags, swallow per-tag failures.
type sourceTagEnsurerAdapter struct {
	svc *tags.Service
}

func (a sourceTagEnsurerAdapter) EnsureSourceTags(ctx context.Context, keywords []string) {
	for _, kw := range keywords {
		kw = strings.TrimSpace(kw)
		if kw == "" || strings.ContainsAny(kw, " \t\n\r") {
			continue
		}

		slug := content.Slugify(kw)
		if slug == "" || slug == "untitled" {
			continue
		}

		if existing, err := a.svc.ResolveTagSlugs(ctx, []string{slug}); err == nil && len(existing) > 0 {
			continue
		}

		if _, cerr := a.svc.CreateTag(ctx, tags.CreateTagInput{
			Name:     kw,
			Slug:     slug,
			IsSystem: false,
		}); cerr != nil {
			slog.Debug("intel: worker source tag creation failed", "slug", slug, "error", cerr)
		}
	}
}

// sourceDecisionNotifierAdapter adapts notifications.Service to the intel
// handlers' sourceDecisionNotifier port — tells a source's proposer whether
// their submission was approved or rejected. Fire-and-forget per Rule 8.
type sourceDecisionNotifierAdapter struct {
	svc *notifications.Service
}

func (a sourceDecisionNotifierAdapter) NotifySourceDecision(ctx context.Context, proposerID pgtype.UUID, sourceName, slug string, approved bool) {
	var zeroUUID pgtype.UUID
	title := "Source proposal approved"
	body := sourceName + " was approved and is now live in the sources directory."
	actionURL := "/sources/" + slug
	if !approved {
		title = "Source proposal rejected"
		body = sourceName + " was reviewed and rejected."
		actionURL = "/sources/submit"
	}
	if err := a.svc.CreateNotification(ctx, proposerID, "intel.source_decision", "system", zeroUUID, "intel_source", zeroUUID, title, body, actionURL); err != nil {
		slog.Warn("intel: source decision notification failed", "proposer_id", proposerID.String(), "approved", approved, "error", err)
	}
}

// adsBalanceChecker adapts wallet.Service.GetBalance to the
// adsselfserve.BalanceChecker interface. It resolves the org owner's user_id
// and checks whether their credits balance covers the campaign cost.
// Ref: japaconnect-engineering/sections/61-self-serve-ads.md (Payment & Escrow).
type adsBalanceChecker struct {
	wallet *wallet.Service
	db     *db.DB
}

func (c adsBalanceChecker) HasSufficientCredits(ctx context.Context, orgID pgtype.UUID, amount int) (bool, error) {
	queries := gen.New(c.db.Reader)

	org, err := queries.GetOrganizationByIDOnly(ctx, orgID)
	if err != nil {
		return false, fmt.Errorf("ads balance check: resolving org owner: %w", err)
	}

	if !org.OwnerUserID.Valid {
		return false, fmt.Errorf("ads balance check: organization %s has no owner", orgID.String())
	}

	_, credits, err := c.wallet.GetBalance(ctx, org.OwnerUserID)
	if err != nil {
		return false, fmt.Errorf("ads balance check: getting balance: %w", err)
	}

	return credits >= int64(amount), nil
}

// tagSlugResolverAdapter adapts tags.Service.ResolveTagSlugMap to the
// content.TagSlugResolver interface, avoiding an import cycle (tags imports
// content, so content cannot import tags directly).
// Ref: japaconnect-engineering/sections/14-content-type-system.md (bulk tag_slugs).
type tagSlugResolverAdapter struct {
	svc *tags.Service
}

func (a tagSlugResolverAdapter) ResolveTagSlugs(ctx context.Context, slugs []string) (map[string]pgtype.UUID, error) {
	return a.svc.ResolveTagSlugMap(ctx, slugs)
}

func (a tagSlugResolverAdapter) GetOrCreateTagSlugs(ctx context.Context, slugs []string) (map[string]pgtype.UUID, error) {
	return a.svc.GetOrCreateTagSlugs(ctx, slugs)
}

// guideCategoryListerAdapter adapts customfields.Service.ListGuideCategories
// to the content.GuideCategoryLister interface, avoiding an import cycle
// (customfields cannot import content).
type guideCategoryListerAdapter struct {
	svc *customfields.Service
}

func (a guideCategoryListerAdapter) ListGuideCategories(ctx context.Context) ([]content.GuideCategory, error) {
	cats, err := a.svc.ListGuideCategories(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]content.GuideCategory, 0, len(cats))
	for _, c := range cats {
		out = append(out, content.GuideCategory{Slug: c.Slug, Label: c.Label})
	}

	return out, nil
}

// guideCategoryCheckerAdapter adapts customfields.Service.GuideCategoryExists
// to the content.GuideCategoryChecker interface used by create/update
// validation (§14).
type guideCategoryCheckerAdapter struct {
	svc *customfields.Service
}

func (a guideCategoryCheckerAdapter) GuideCategoryExists(ctx context.Context, slug string) (bool, error) {
	return a.svc.GuideCategoryExists(ctx, slug)
}

// followNotificationAdapter adapts notifications.Service.DispatchNotification
// to the follows.NotificationDispatcher interface. Follow notifications
// (type follow.received, Section 35) are fire-and-forget per Rule 8 — the
// adapter discards both the DispatchResult and any error.
// Ref: japaconnect-engineering/sections/31-follow-system.md
// //	japaconnect-engineering/sections/35-notification-system.md.
type followNotificationAdapter struct {
	svc *notifications.Service
}

func (a followNotificationAdapter) DispatchFollowNotification(
	ctx context.Context,
	recipientID, actorID pgtype.UUID,
	entityType string, entityID pgtype.UUID,
) {
	_, _ = a.svc.DispatchNotification(
		ctx, recipientID,
		notifications.TypeNewFollower, "",
		actorID,
		entityType, entityID,
		"",
	)
}

func (a commentNotificationAdapter) DispatchNotification(
	ctx context.Context,
	recipientID pgtype.UUID,
	nType, subjectTitle string,
	actorID pgtype.UUID,
	subjectType string,
	subjectID pgtype.UUID,
	subjectURL string,
) error {
	_, err := a.svc.DispatchNotification(ctx, recipientID, nType, subjectTitle,
		actorID, subjectType, subjectID, subjectURL)
	return err
}

// forumPermCacheInvalidator adapts rbac.InvalidatePermCache to the forum
// service's permCacheInvalidator interface. Ref: Rule 6.
type forumPermCacheInvalidator struct {
	vk valkeycompat.Cmdable
}

func (f *forumPermCacheInvalidator) InvalidatePermCache(ctx context.Context, userID pgtype.UUID) error {
	return rbac.InvalidatePermCache(ctx, f.vk, userID)
}

// forumWebhookEmitter adapts webhooks.Service.EmitEvent to the forum
// service's webhookEmitter interface. Ref: Section 12 + Rule 8.
type forumWebhookEmitter struct {
	svc *webhooks.Service
}

func (f *forumWebhookEmitter) EmitEvent(ctx context.Context, eventType string, payload any) {
	f.svc.EmitEvent(ctx, eventType, payload)
}

// forumSpaceBroadcaster adapts websocket.Hub.BroadcastToSpace to the forum
// service's spaceBroadcaster interface. The wsEvent shape is compatible via
// JSON marshaling. Ref: Section 10.
type forumSpaceBroadcaster struct {
	hub *websocket.Hub
}

func (f *forumSpaceBroadcaster) BroadcastToSpace(spaceID string, event forum.WSEvent) {
	f.hub.BroadcastToSpace(spaceID, websocket.WSEvent{Type: event.Type, Payload: event.Payload})
}

// mediaURLResolver adapts media.Service to the users.MediaResolver
// interface so PATCH /me/profile can resolve avatar_media_id and
// header_media_id to presigned URLs (BUG-004).
// Ref: japaconnect-engineering/sections/50-user-dashboard-settings.md.
type mediaURLResolver struct {
	media *media.Service
}

func (r *mediaURLResolver) ResolveMediaURL(ctx context.Context, mediaID pgtype.UUID) (string, error) {
	m, err := r.media.GetMedia(ctx, mediaID)
	if err != nil {
		return "", err
	}

	return r.media.GetMediaURL(&m, media.ImageProxyOpts{}), nil
}

// ResolveMediaURLs batch-resolves media ids to display URLs — one query for
// the whole set (gamification badge/challenge lists).
func (r *mediaURLResolver) ResolveMediaURLs(ctx context.Context, ids []pgtype.UUID) (map[string]string, error) {
	items, err := r.media.GetMediaByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(items))
	for i := range items {
		out[items[i].ID.String()] = r.media.GetMediaURL(&items[i], media.ImageProxyOpts{})
	}
	return out, nil
}

// ResolveMediaMIME returns the media row's stored MIME type so users.Service
// can enforce users.allowed_avatar_types on avatar_media_id assignments.
func (r *mediaURLResolver) ResolveMediaMIME(ctx context.Context, mediaID pgtype.UUID) (string, error) {
	m, err := r.media.GetMedia(ctx, mediaID)
	if err != nil {
		return "", err
	}

	return m.MimeType, nil
}

// walletCacheInvalidator adapts the Valkey client to the wallet.Service's
// CacheInvalidator interface. It deletes the jc:wallet:currencies:{}
// key after any currency CRUD operation (Section 58, Rule 4).
type walletCacheInvalidator struct {
	vk valkeycompat.Cmdable
}

func (w *walletCacheInvalidator) InvalidateCurrenciesCache(ctx context.Context) error {
	key := valkey.MustKey("wallet:currencies:")
	return w.vk.Del(ctx, key).Err()
}

// stablecoinVK adapts valkeycompat.Cmdable to the stablecoin package's
// narrow cache seam (killswitch flag, webhook dedupe, op idempotency).
type stablecoinVK struct {
	vk valkeycompat.Cmdable
}

func (s stablecoinVK) Exists(ctx context.Context, key string) (bool, error) {
	n, err := s.vk.Exists(ctx, key).Result()
	return n > 0, err
}

func (s stablecoinVK) SetNX(ctx context.Context, key, val string, ttlSeconds int) (bool, error) {
	return s.vk.SetNX(ctx, key, val, time.Duration(ttlSeconds)*time.Second).Result()
}

func (s stablecoinVK) Get(ctx context.Context, key string) (string, error) {
	return s.vk.Get(ctx, key).Result()
}

func (s stablecoinVK) Set(ctx context.Context, key, val string, ttlSeconds int) error {
	return s.vk.Set(ctx, key, val, time.Duration(ttlSeconds)*time.Second).Err()
}

func (s stablecoinVK) Del(ctx context.Context, key string) error {
	return s.vk.Del(ctx, key).Err()
}

// stablecoinAuditor adapts the gdpr audit sink to the stablecoin package's
// narrow auditor seam (killswitch toggles are privileged money-movement
// controls — Rule 10-style logging).
type stablecoinAuditor struct {
	svc *gdpr.Service
}

func (a stablecoinAuditor) LogAction(ctx context.Context, actorUserID pgtype.UUID, action, targetType string, metadata map[string]interface{}) {
	if a.svc == nil {
		return
	}
	if err := a.svc.LogAuditEvent(ctx, gdpr.LogAuditParams{
		ActorUserID: actorUserID,
		ActionType:  action,
		TargetType:  targetType,
		Metadata:    metadata,
	}); err != nil {
		slog.Warn("stablecoin: audit log failed", "action", action, "error", err)
	}
}

// stablecoinTipReader adapts *tips.Service to the stablecoin package's
// tip-reader seam — tips:settle_stablecoin resolves parties + legs this way.
type stablecoinTipReader struct {
	svc *tips.Service
}

func (a stablecoinTipReader) GetTip(ctx context.Context, id pgtype.UUID) (*stablecoin.Tip, error) {
	t, err := a.svc.GetTip(ctx, id)
	if err != nil {
		return nil, err
	}
	return &stablecoin.Tip{
		ID:              t.ID,
		SenderUserID:    t.SenderUserID,
		RecipientType:   t.RecipientType,
		RecipientUserID: t.RecipientWalletUserID,
		NetCredits:      t.NetCredits,
		FeeAmount:       t.FeeAmount,
		Method:          t.Method,
		Status:          t.Status,
	}, nil
}

func (a stablecoinTipReader) ClaimTipSettle(ctx context.Context, id pgtype.UUID) (bool, error) {
	return a.svc.ClaimTipSettle(ctx, id)
}

func (a stablecoinTipReader) MarkSettled(ctx context.Context, id pgtype.UUID, txSig string) error {
	return a.svc.MarkStablecoinSettled(ctx, id, txSig)
}

// stablecoinCreditRater resolves the USD→credits display rate from the
// §58 currencies table (credits_per_unit on the USD row).
type stablecoinCreditRater struct {
	q *gen.Queries
}

func (a stablecoinCreditRater) CreditsPerUnit(ctx context.Context, code string) (float64, error) {
	row, err := a.q.GetCurrencyByCode(ctx, strings.ToUpper(code))
	if err != nil {
		return 0, err
	}
	return row.CreditsPerUnit, nil
}

// stablecoinBonusLedger adapts *wallet.Service to the stablecoin package's
// bonus-ledger read seam — credits-ledger rows for the unified feed.
type stablecoinBonusLedger struct {
	svc *wallet.Service
}

func (a stablecoinBonusLedger) ListCreditEntries(ctx context.Context, userID pgtype.UUID, limit, offset int32) ([]stablecoin.BonusEntry, error) {
	lt := wallet.LedgerTypeCredits
	rows, err := a.svc.ListLedgerEntries(ctx, userID, &lt, limit, offset)
	if err != nil {
		return nil, err
	}
	entries := make([]stablecoin.BonusEntry, 0, len(rows))
	for _, e := range rows {
		entry := stablecoin.BonusEntry{
			ID:        e.ID.String(),
			Operation: e.Operation,
			Amount:    e.Amount,
			Balance:   e.ResultingBalance,
		}
		if e.Source != nil {
			entry.Source = *e.Source
		}
		if e.Reference != nil {
			entry.Reference = *e.Reference
		}
		if e.CreatedAt.Valid {
			entry.OccurredAt = e.CreatedAt.Time
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// achievementActivityEmitter adapts *wallet.Service to the
// achievement.ActivityEmitter interface so the achievement service can fire
// achievement.created activity events for gamification badge counting
// (§64/§89) without importing wallet directly (import cycle).
type achievementActivityEmitter struct {
	svc *wallet.Service
}

func (a *achievementActivityEmitter) EmitActivityEvent(ctx context.Context, userID pgtype.UUID, input achievement.ActivityEventInput) (achievement.ActivityEvent, error) {
	event, err := a.svc.EmitActivityEvent(ctx, userID, wallet.EmitActivityEventInput{
		ActivityKey: input.ActivityKey,
		Reference:   input.Reference,
		Payload:     input.Payload,
	})
	if err != nil {
		return achievement.ActivityEvent{}, err
	}

	return achievement.ActivityEvent{ID: event.ID}, nil
}

func (a *achievementActivityEmitter) EnqueueProcessActivityEvent(ctx context.Context, eventID pgtype.UUID) error {
	return a.svc.EnqueueProcessActivityEvent(ctx, eventID)
}

// authActivityEmitter adapts *wallet.Service to auth.ActivityEmitter (ADR-136).
type authActivityEmitter struct {
	svc *wallet.Service
}

func (a *authActivityEmitter) EmitActivityEvent(ctx context.Context, userID pgtype.UUID, input auth.AuthActivityInput) (auth.AuthActivityEvent, error) {
	event, err := a.svc.EmitActivityEvent(ctx, userID, wallet.EmitActivityEventInput{
		ActivityKey: input.ActivityKey,
		Reference:   input.Reference,
		Payload:     input.Payload,
	})
	if err != nil {
		return auth.AuthActivityEvent{}, err
	}

	return auth.AuthActivityEvent{ID: event.ID}, nil
}

func (a *authActivityEmitter) EnqueueProcessActivityEvent(ctx context.Context, eventID pgtype.UUID) error {
	return a.svc.EnqueueProcessActivityEvent(ctx, eventID)
}

// spamActivityEmitter adapts *wallet.Service to spam.ActivityEmitter (ADR-136).
type spamActivityEmitter struct {
	svc *wallet.Service
}

func (a *spamActivityEmitter) EmitActivityEvent(ctx context.Context, userID pgtype.UUID, input spam.SpamActivityInput) (spam.SpamActivityEvent, error) {
	event, err := a.svc.EmitActivityEvent(ctx, userID, wallet.EmitActivityEventInput{
		ActivityKey: input.ActivityKey,
		Reference:   input.Reference,
		Payload:     input.Payload,
	})
	if err != nil {
		return spam.SpamActivityEvent{}, err
	}

	return spam.SpamActivityEvent{ID: event.ID}, nil
}

// spamNotifierAdapter adapts *notifications.Service to spam.Notifier — warns
// the author with the pipeline's top reason when their content is flagged or
// blocked, so a false positive is actionable instead of a silent penalty.
type spamNotifierAdapter struct {
	svc *notifications.Service
}

func (a *spamNotifierAdapter) NotifySpamFlag(ctx context.Context, userID pgtype.UUID, entityType, entityID string, blocked bool, reasons []string, subjectURL string) error {
	reason := "a safety filter"
	if len(reasons) > 0 {
		reason = reasons[0]
	}
	title := "Your post was flagged by safety filters"
	if blocked {
		title = "Your post was blocked by safety filters"
	}
	if subjectURL == "" {
		subjectURL = "/notifications"
	}
	var subjectID pgtype.UUID
	_ = subjectID.Scan(entityID)
	return a.svc.CreateNotification(ctx, userID, "content.spam_flagged", "", pgtype.UUID{},
		entityType, subjectID, title, "Moderation flagged your content: "+reason, subjectURL)
}

func (a *spamActivityEmitter) EnqueueProcessActivityEvent(ctx context.Context, eventID pgtype.UUID) error {
	return a.svc.EnqueueProcessActivityEvent(ctx, eventID)
}

// csrfExempt reports whether a mutating request is exempt from the
// double-submit CSRF check. Bearer/API-key-authenticated calls are immune
// because a cross-site request cannot set arbitrary headers; the public auth
// entrypoints, anonymous form submissions, payment webhooks, and the public
// content-view ping are also exempt.
func makeCSRFExempt(cookiePrefix string) func(*http.Request) bool {
	return func(r *http.Request) bool {
		return csrfExemptWithPrefix(r, cookiePrefix)
	}
}

// csrfExemptWithPrefix is the csrfExempt logic parameterized on the
// environment's cookie prefix — see cookies.Name (§02).
func csrfExemptWithPrefix(r *http.Request, cookiePrefix string) bool {
	return csrf.IsNonCookieAuthenticated(r) ||
		strings.HasPrefix(r.URL.Path, "/api/v1/auth/") ||
		// POST /consent is a public privacy-rights call (§19): guests posting
		// a banner decision carry the jc_consent cookie but can never hold a
		// csrf_token. The exemption is scoped to requests without a session
		// credential — credentialed posts clear the origin + double-submit
		// checks so a cross-site call can't write consent rows under a
		// member's user_id.
		(r.URL.Path == "/api/v1/consent" && !csrf.HasCredentialedCookie(r, cookiePrefix)) ||
		// POST /newsletter/subscribe is a public signup (§62): guests can carry
		// a stale csrf_token after logout/session expiry even though they no
		// longer hold a session credential. Keep credentialed posts protected.
		(r.URL.Path == "/api/v1/newsletter/subscribe" && !csrf.HasCredentialedCookie(r, cookiePrefix)) ||
		(strings.HasPrefix(r.URL.Path, "/api/v1/forms/") && strings.HasSuffix(r.URL.Path, "/submissions")) ||
		r.URL.Path == "/api/v1/assessment/submit" ||
		strings.HasPrefix(r.URL.Path, "/api/v1/payments/webhook/") ||
		(strings.HasPrefix(r.URL.Path, "/api/v1/content/") && strings.HasSuffix(r.URL.Path, "/view"))
}

// aiDispatcherAdapter adapts *ai.Dispatcher to the narrow aiDispatcher
// interface expected by *jce.Service so the jce package does not depend on
// the full ai package.
// // Ref: docs/superpowers/specs/2026-08-30-jce-subspec-4-design.md §10
// Calls use ai.Dispatcher.Dispatch with prompt/context/max_tokens, not the
// function-calling ChatWithTools path.
type aiDispatcherAdapter struct {
	d *ai.Dispatcher
}

// Generate returns a plain text completion for the given category and prompt.
// systemContext is an optional system prompt. model and maxTokens are passed
// through to the AI gateway; empty model and zero maxTokens leave the gateway's
// configured defaults in place.
func (a *aiDispatcherAdapter) Generate(ctx context.Context, category, prompt, systemContext, model string, maxTokens int) (string, error) {
	if a == nil || a.d == nil {
		return "", errors.New("ai dispatcher not configured")
	}

	payload := map[string]any{
		"prompt":  prompt,
		"context": systemContext,
	}
	if model != "" {
		payload["model"] = model
	}

	if maxTokens > 0 {
		payload["max_tokens"] = maxTokens
	}

	resp, err := a.d.Dispatch(ctx, category, ai.Request{
		Category: category,
		Payload:  payload,
	})
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(extractAIResponseText(resp)), nil
}

// extractAIResponseText extracts the generated text from an ai.Response Raw
// map. Provider Raw payloads are OpenAI-compatible, with choices[0].message.content
// or choices[0].message.reasoning. The concrete choice types are unexported in
// internal/ai, so we use reflection to avoid an import cycle.
func extractAIResponseText(resp ai.Response) string {
	if resp.Raw == nil {
		return ""
	}

	choices, ok := resp.Raw["choices"]
	if !ok {
		return ""
	}

	slice := reflect.ValueOf(choices)
	if slice.Kind() != reflect.Slice || slice.Len() == 0 {
		return ""
	}

	first := slice.Index(0)
	msg := first.FieldByName("Message")

	if !msg.IsValid() {
		// Some providers may put content directly on the choice.
		content := first.FieldByName("Content")
		if content.IsValid() && content.Kind() == reflect.String {
			return content.String()
		}

		return ""
	}

	content := msg.FieldByName("Content")
	if content.IsValid() && content.Kind() == reflect.String {
		if s := content.String(); s != "" {
			return s
		}
	}

	reasoning := msg.FieldByName("Reasoning")
	if reasoning.IsValid() && reasoning.Kind() == reflect.String {
		return reasoning.String()
	}

	return ""
}

// StartWorker creates an Asynq worker server from the provided config,
// registers all task handlers, and starts processing in a background goroutine.
// The returned shutdown function must be called during application shutdown to
// gracefully drain in-flight tasks and close the Valkey connection.
func StartWorker(cfg *worker.Config) (shutdown func(), err error) {
	servers := worker.NewServers(cfg)
	mux := worker.NewMux()

	for _, ts := range servers {
		tier := ts.Tier
		srv := ts.Server

		go func() {
			slog.Info("asynq worker starting", "addr", worker.Addr(cfg), "tier", tier)

			if err := srv.Run(mux); err != nil {
				slog.Error("asynq worker stopped", "error", err, "tier", tier)
			}
		}()
	}

	return func() {
		slog.Info("asynq worker shutting down")

		// Drain all tiers concurrently: srv.Shutdown blocks until its own
		// workers finish, so a sequential loop would leave later tiers
		// consuming new work for the full duration of every earlier tier's
		// slowest in-flight task.
		var wg sync.WaitGroup
		for _, ts := range servers {
			wg.Add(1)

			go func() {
				defer wg.Done()

				ts.Server.Shutdown()
			}()
		}

		wg.Wait()
	}, nil
}

// lookupSystemUserID resolves the platform system bot user ID (seeded in
// migration 001364 as system@bot.internal) — the canonical machine identity
// for pipeline work that needs a valid users(id) row but no human
// principal: media attribution for auto-populated university logos, intel
// auto-promote fallback authorship, composition stock-image uploads. A
// roleless bot passes no permission gates, so machine-stamped rows can
// never borrow human privileges (spec 2026-12-22 §2). Returns the user's
// UUID.
func lookupSystemUserID(ctx context.Context, database *db.DB) (pgtype.UUID, error) {
	id, err := gen.New(database.Reader).GetSystemUserIDByEmail(ctx, "system@bot.internal")
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("looking up platform system bot user: %w", err)
	}

	return id, nil
}

// ── Assessment AI/RAG adapters ───────────────────────────────────────────
// These adapters bridge the concrete ai.Dispatcher and rag.Service to the
// assessment service's minimal AIDispatcher and RAGRetriever interfaces.
// Defined here (not in internal/assessment) to avoid an import cycle and
// keep the assessment package decoupled from concrete ai/rag types.
// Ref: ADR-071 §3 — AI-assisted roadmap generation.

// assessmentAIDispatcher adapts *ai.Dispatcher to assessment.AIDispatcher.
type assessmentAIDispatcher struct {
	dispatcher *ai.Dispatcher
}

func (a *assessmentAIDispatcher) Dispatch(ctx context.Context, category string, req assessment.AIRequest) (assessment.AIResponse, error) {
	resp, err := a.dispatcher.Dispatch(ctx, category, ai.Request{
		Category: category,
		Payload:  req.Payload,
	})
	if err != nil {
		return assessment.AIResponse{}, err
	}

	return assessment.AIResponse{
		ProviderRef: resp.ProviderRef,
		Status:      resp.Status,
		Raw:         resp.Raw,
	}, nil
}

func (a *assessmentAIDispatcher) HasCategory(category string) bool {
	return a.dispatcher.HasCategory(category)
}

// assessmentRAGRetriever adapts *rag.Service to assessment.RAGRetriever.
type assessmentRAGRetriever struct {
	svc *rag.Service
}

func (r *assessmentRAGRetriever) Retrieve(ctx context.Context, query, language string, geoSpaceID *pgtype.UUID, viewerID pgtype.UUID) ([]assessment.RAGChunk, error) {
	chunks, err := r.svc.Retrieve(ctx, query, language, geoSpaceID, viewerID)
	if err != nil {
		return nil, err
	}

	result := make([]assessment.RAGChunk, 0, len(chunks))
	for _, c := range chunks {
		result = append(result, assessment.RAGChunk{
			Content:   c.ChunkText,
			Score:     c.Similarity,
			Source:    c.EntityType,
			ChunkType: c.Tier,
		})
	}

	return result, nil
}

func (r *assessmentRAGRetriever) FormatContext(chunks []assessment.RAGChunk) string {
	ragChunks := make([]rag.RetrievedChunk, 0, len(chunks))
	for _, c := range chunks {
		ragChunks = append(ragChunks, rag.RetrievedChunk{
			EntityType: c.Source,
			ChunkText:  c.Content,
			Similarity: c.Score,
			Tier:       c.ChunkType,
		})
	}

	return r.svc.FormatContext(ragChunks)
}

// couponRenderAdapter adapts coupons.Service to implement the
// renderer.CouponResolver interface for render-time coupon_embed resolution
// (Section 55 P4, BUG-004). This avoids an import cycle: the renderer package
// cannot import coupons (coupons imports worker which imports renderer
// indirectly), so the adapter is wired here in the server package.
type couponRenderAdapter struct {
	svc *coupons.Service
}

func (a *couponRenderAdapter) ResolveCouponForRender(ctx context.Context, id pgtype.UUID) (*renderer.CouponRenderResult, error) {
	c, err := a.svc.ResolveCouponForRender(ctx, id)
	if err != nil {
		return nil, err
	}

	return &renderer.CouponRenderResult{
		ID:            c.ID,
		Title:         c.Title,
		Code:          c.Code,
		DiscountType:  c.DiscountType,
		DiscountValue: c.DiscountValue,
		ProviderName:  c.ProviderName,
		ExpiresAt:     c.ExpiresAt,
		IsExpired:     c.IsExpired,
		ReferralURL:   c.ReferralURL,
		Status:        c.Status,
	}, nil
}

// affiliateLinkRenderAdapter adapts coupons.Service to implement the
// renderer.AffiliateLinkResolver interface for render-time affiliate link
// href rewriting (Section 55 P4, BE-CRITICAL-001). Same adapter pattern as
// couponRenderAdapter — avoids an import cycle between renderer and coupons.
type affiliateLinkRenderAdapter struct {
	svc *coupons.Service
}

func (a *affiliateLinkRenderAdapter) ResolveAffiliateLinkForRender(ctx context.Context, providerID pgtype.UUID, originalURL string) (*renderer.AffiliateLinkRenderResult, error) {
	r, err := a.svc.ResolveAffiliateLinkForRender(ctx, providerID, originalURL)
	if err != nil {
		return nil, err
	}

	return &renderer.AffiliateLinkRenderResult{
		ResolvedURL: r.ResolvedURL,
	}, nil
}

// wsHubWSAdapter adapts *websocket.Hub to the notifications.WSHuber
// interface so the notification service can broadcast real-time `notification`
// WS events without importing the websocket package directly (avoids an
// import cycle). BUG-002: previously the notification service never sent WS
// events. Ref: japaconnect-engineering/sections/35-notification-system.md.
type wsHubWSAdapter struct {
	hub *websocket.Hub
}

func (a wsHubWSAdapter) BroadcastToUser(userID string, event notifications.WSEventPayload) {
	a.hub.BroadcastToUser(userID, websocket.WSEvent{
		Type:    event.Type,
		Payload: event.Payload,
	})
}

// mutualAidDMAdapter wraps websocket.DMService to implement the
// mutualaid.dmInitiator interface. Converts ConversationResult to the
// simpler dmConversationResult struct (avoids importing websocket types
// into the mutualaid package).
type mutualAidDMAdapter struct {
	dm *websocket.DMService
}

func (a *mutualAidDMAdapter) GetOrCreateConversationForInitiator(
	ctx context.Context,
	initiatorID, recipientID pgtype.UUID,
	previewMessage string,
) (mutualaid.DMConversationResult, error) {
	result, err := a.dm.GetOrCreateConversationForInitiator(ctx, initiatorID, recipientID, previewMessage)
	if err != nil {
		return mutualaid.DMConversationResult{}, err
	}

	return mutualaid.DMConversationResult{
		ConversationID: result.Conversation.ID,
		IsNew:          result.IsNew,
	}, nil
}

func (a *mutualAidDMAdapter) SendMessage(
	ctx context.Context,
	conversationID, senderID pgtype.UUID,
	body string,
) error {
	_, err := a.dm.SendMessage(ctx, conversationID, senderID, body)
	return err
}

// personaActionDispatcher adapts the existing action services (comments,
// follows, content, forum, customfields) to the participation.ActionDispatcher
// interface (ADR-077 §5, BUG-010). It is defined here in the server package
// so the participation package does not need to import those five packages —
// the dependency is inverted via the interface.
// personaFormSubmissionStore is the exact shared form-validation/write surface
// persona dispatch uses. Kept narrow so dispatch tests can prove canonical
// validation runs before persistence.
type personaFormSubmissionStore interface {
	GetForm(ctx context.Context, id pgtype.UUID) (gen.GetFormByIDRow, error)
	ValidateFormSubmission(ctx context.Context, form gen.GetFormByIDRow, fieldValues map[string]any) (string, bool, error)
	CreateFormSubmission(ctx context.Context, params gen.CreateFormSubmissionParams) (gen.CreateFormSubmissionRow, error)
}

type personaActionDispatcher struct {
	comments *comments.Service
	follows  *follows.Service
	content  *content.Service
	forum    *forum.Service
	cf       personaFormSubmissionStore
	enqueuer *worker.Enqueuer
}

func (d *personaActionDispatcher) CreateComment(ctx context.Context, personaUserID, targetContentID pgtype.UUID, body []byte) (pgtype.UUID, error) {
	c, err := d.comments.CreateComment(ctx, personaUserID, comments.CreateCommentInput{
		ContentID: targetContentID,
		Body:      body,
	})
	if err != nil {
		return pgtype.UUID{}, err
	}

	return c.ID, nil
}

func (d *personaActionDispatcher) CreateForumThread(ctx context.Context, personaUserID, contentID, spaceID pgtype.UUID, title, slug string, body []byte) (pgtype.UUID, error) {
	// forum_question: the persona starts a new thread. The content row was
	// already published by DispatchAction; pass its ID as ContentID so the
	// forum thread links to it via forum_threads.content_id (BUG-004 —
	// previously content_id was NULL, leaving an orphan content row).
	t, err := d.forum.CreateThread(ctx, personaUserID, forum.CreateThreadInput{
		ContentID: contentID,
		SpaceID:   spaceID,
		Title:     title,
		Slug:      slug,
		Body:      body,
	})
	if err != nil {
		return pgtype.UUID{}, err
	}

	return t.ID, nil
}

func (d *personaActionDispatcher) CreateForumReply(ctx context.Context, personaUserID, threadID pgtype.UUID, body []byte) (pgtype.UUID, error) {
	r, err := d.forum.CreateReply(ctx, threadID, personaUserID, forum.CreateReplyInput{
		Body: body,
	})
	if err != nil {
		return pgtype.UUID{}, err
	}

	return r.ID, nil
}

func (d *personaActionDispatcher) ToggleFollow(ctx context.Context, personaUserID pgtype.UUID, entityType string, entityID pgtype.UUID) error {
	_, err := d.follows.EnsureFollow(ctx, personaUserID, entityType, entityID)
	return err
}

func (d *personaActionDispatcher) AddReaction(ctx context.Context, personaUserID pgtype.UUID, entityType string, entityID pgtype.UUID, reactionKey string) error {
	_, err := d.content.AddReaction(ctx, entityType, entityID, personaUserID, reactionKey)
	return err
}

func (d *personaActionDispatcher) CreateBookmark(ctx context.Context, personaUserID pgtype.UUID, entityType string, entityID pgtype.UUID) error {
	var zeroFolderID pgtype.UUID
	// Empty folder lets content.CreateBookmark resolve the default folder
	// from the entity/content type.
	_, err := d.content.CreateBookmark(ctx, personaUserID, entityType, entityID, "", zeroFolderID)

	return err
}

func (d *personaActionDispatcher) SubmitForm(ctx context.Context, personaUserID, formID pgtype.UUID, fieldValues map[string]any) (pgtype.UUID, error) {
	form, err := d.cf.GetForm(ctx, formID)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("load form for validation: %w", err)
	}

	// Run the exact shared §06 submission validation pipeline as the backing
	// user, not as a guest: field RBAC, ADR-137 visibility, choice canonicalization,
	// type checks, and rich_text sanitization all match public submissions.
	validationCtx := context.WithValue(ctx, auth.UserContextKey, &auth.AuthenticatedUser{UserID: personaUserID})
	msg, valid, validationErr := d.cf.ValidateFormSubmission(validationCtx, form, fieldValues)
	if validationErr != nil {
		return pgtype.UUID{}, fmt.Errorf("validate form submission: %w", validationErr)
	}
	if !valid {
		return pgtype.UUID{}, fmt.Errorf("form submission validation failed: %s", msg)
	}

	valuesJSON, err := json.Marshal(fieldValues)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("marshal field values: %w", err)
	}

	sub, err := d.cf.CreateFormSubmission(ctx, gen.CreateFormSubmissionParams{
		FormID: formID,

		UserID:      personaUserID,
		FieldValues: valuesJSON,
		Status:      "new",
	})
	if err != nil {
		return pgtype.UUID{}, err
	}

	// Match the public submission endpoint's workflow behavior: form
	// triggers are fan-out work and must fire for persona submissions too.
	if d.enqueuer != nil {
		triggerPayload, marshalErr := json.Marshal(struct {
			SubmissionID string `json:"submission_id"`
			FormID       string `json:"form_id"`
			UserID       string `json:"user_id,omitempty"`
			FieldValues  []byte `json:"field_values"`
		}{
			SubmissionID: sub.ID.String(),
			FormID:       formID.String(),
			UserID:       personaUserID.String(),
			FieldValues:  valuesJSON,
		})
		if marshalErr == nil {
			if enqueueErr := d.enqueuer.Enqueue(worker.TypeFormFireSubmissionTriggers, triggerPayload); enqueueErr != nil {
				slog.Warn("participation: enqueue form triggers failed", "submission_id", sub.ID.String(), "error", enqueueErr)
			}
		}
	}

	return sub.ID, nil
}

// studioIntelStatusAdapter adapts the intelligence store's bounded terminal
// publication transition to the studio.IntelRecordStatusUpdater interface, so
// publishing a Studio job cannot revive rejected/off-topic intelligence rows.
type studioIntelStatusAdapter struct {
	store intelRecordStatusStore
}

// intelRecordStatusStore is the subset of *intel_stores.Store the adapter
// needs. Defined here to avoid importing intel_stores in the studio package.
type intelRecordStatusStore interface {
	PublishIntelRecord(ctx context.Context, id pgtype.UUID) (bool, error)
}

func (a *studioIntelStatusAdapter) PublishIntelRecord(ctx context.Context, id pgtype.UUID) (bool, error) {
	return a.store.PublishIntelRecord(ctx, id)
}

// studioContentPublisherAdapter adapts content.Service.UpdateContentStatus
// to the studio.ContentPublisher interface. The concrete method returns
// gen.UpdateContentStatusRow; the adapter widens it to `any` so the studio
// package does not need to import gen.
type studioContentPublisherAdapter struct {
	svc *content.Service
}

func (a *studioContentPublisherAdapter) UpdateContentStatus(ctx context.Context, contentID pgtype.UUID, status string) (any, error) {
	return a.svc.UpdateContentStatus(ctx, contentID, status)
}

// pofFXAdapter adapts remittance.Service.Calculate to the pofcalculator
// FXConverter seam (§108 → §74 shared FX source; no duplicate FX logic).
// Only BestReceiveAmount is mapped — provider ranking is irrelevant here.
type pofFXAdapter struct {
	svc *remittance.Service
}

func (a pofFXAdapter) Calculate(ctx context.Context, sendAmount float64, sendCurrency, receiveCurrency string) (*pofcalculator.CalculateResult, error) {
	res, err := a.svc.Calculate(ctx, sendAmount, sendCurrency, receiveCurrency)
	if err != nil {
		return nil, err
	}

	if res == nil {
		return nil, nil
	}

	return &pofcalculator.CalculateResult{BestReceiveAmount: res.BestReceiveAmount}, nil
}

// serviceEscrowCoordinator bridges §111/§114 booking lifecycle transitions
// to §128 escrow state. Cancellation of a funded full-mode booking records
// the symmetric refund authorization before the booking is allowed to close;
// cancellation remains blocked while release/dispute resolution is live.
type serviceEscrowCoordinator struct {
	svc *stablecoin.Service
}

func (a *serviceEscrowCoordinator) escrowForBooking(ctx context.Context, bookingID pgtype.UUID) (*stablecoin.Escrow, error) {
	e, err := a.svc.GetEscrowByBooking(ctx, bookingID)
	if errors.Is(err, stablecoin.ErrEscrowNotFound) {
		return nil, nil
	}
	return e, err
}

func (a *serviceEscrowCoordinator) PrepareCancellation(ctx context.Context, bookingID, actorID pgtype.UUID, note string) error {
	e, err := a.escrowForBooking(ctx, bookingID)
	if err != nil || e == nil {
		return err
	}
	switch e.State {
	case stablecoin.EscrowFunding, stablecoin.EscrowRefundPending, stablecoin.EscrowRefunded:
		return nil
	case stablecoin.EscrowFunded:
		if note == "" {
			note = "booking cancelled — refund authorized"
		}
		var escrowID pgtype.UUID
		if err := escrowID.Scan(e.ID); err != nil {
			return err
		}
		if err := a.svc.RequestEscrowRefund(ctx, escrowID, actorID, "", note); err != nil {
			if errors.Is(err, stablecoin.ErrEscrowParty) || errors.Is(err, stablecoin.ErrEscrowState) {
				return servicedir.ErrEscrowResolutionRequired
			}
			return err
		}
		return nil
	default:
		return servicedir.ErrEscrowResolutionRequired
	}
}

func (a *serviceEscrowCoordinator) ValidateAdminTransition(ctx context.Context, bookingID pgtype.UUID, targetStatus string) error {
	e, err := a.escrowForBooking(ctx, bookingID)
	if err != nil || e == nil {
		return err
	}
	switch targetStatus {
	case servicedir.BookingStatusCancelled:
		// Cancellation may proceed when no value is proven yet or when the
		// refund path is already authorized/complete. It must not bypass a
		// funded, release-pending, or disputed vault.
		if e.State == stablecoin.EscrowFunding || e.State == stablecoin.EscrowRefundPending || e.State == stablecoin.EscrowRefunded {
			return nil
		}
	case servicedir.BookingStatusRefunded:
		// The booking's financial status must not claim a refund before the
		// vault registry has terminal chain proof.
		if e.State == stablecoin.EscrowRefunded {
			return nil
		}
	case servicedir.BookingStatusDeclined:
		// Escrows are confirmation-gated, so a genuinely pre-confirmation
		// decline normally has no escrow. An unfunded race row is safe; all
		// value-bearing states must resolve through the escrow queue first.
		if e.State == stablecoin.EscrowFunding {
			return nil
		}
	default:
		return nil
	}
	return servicedir.ErrEscrowResolutionRequired
}

func (a *serviceEscrowCoordinator) PrepareDispute(ctx context.Context, bookingID, actorID pgtype.UUID, reason string) error {
	e, err := a.escrowForBooking(ctx, bookingID)
	if err != nil || e == nil {
		return err
	}
	if e.State != stablecoin.EscrowFunded {
		return nil // unfunded/pending/terminal escrows already have their own resolution path
	}
	var escrowID pgtype.UUID
	if err := escrowID.Scan(e.ID); err != nil {
		return err
	}
	if err := a.svc.DisputeEscrow(ctx, escrowID, actorID, reason); err != nil {
		if errors.Is(err, stablecoin.ErrEscrowParty) || errors.Is(err, stablecoin.ErrEscrowState) {
			return servicedir.ErrEscrowResolutionRequired
		}
		return err
	}
	return nil
}

// superAdminPromoter implements auth.SuperAdminPromoter — grants a user
// super_admin group membership and invalidates their permission cache
// (§03 owner amendment).
type superAdminPromoter struct {
	q *gen.Queries
	r *rbac.RBAC
}

func (p *superAdminPromoter) PromoteToSuperAdmin(ctx context.Context, userID pgtype.UUID) error {
	group, err := p.q.GetUserGroupBySlug(ctx, rbac.SystemGroupSuperAdmin)
	if err != nil {
		return err
	}

	if err := p.q.AddUserToGroup(ctx, gen.AddUserToGroupParams{
		UserID:  userID,
		GroupID: group.ID,
	}); err != nil {
		return err
	}

	p.r.InvalidateUserCache(ctx, userID)

	return nil
}

// aiVoicesGate gates GET /ai/voices — the user-facing persona-voice picker.
// Chat/generate permission holders may browse voices without the admin-only
// persona.view node (BUG-AI-004); the route delegates to the personas voice
// list after the OR-gate.
func aiVoicesGate(rbacResolver *rbac.RBAC, personasHandlers *personas.Handlers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := auth.FromContext(r.Context())
		if user == nil {
			errtracking.WriteError(w, http.StatusForbidden, "permission_denied", "Authentication required")
			return
		}

		hasChat := rbacResolver.HasPermission(r.Context(), user.UserID, "ai.context.use")
		hasGen := rbacResolver.HasPermission(r.Context(), user.UserID, "ai.generate")

		if !hasChat && !hasGen {
			errtracking.WriteError(w, http.StatusForbidden, "permission_denied", "ai.context.use or ai.generate required")
			return
		}

		personasHandlers.HandleListVoices(w, r)
	}
}

// parseUUIDString converts the string userID threaded through middleware
// closures into pgtype.UUID for sqlc-typed query params. The pre-conversion
// raw SQL relied on Postgres's implicit text→uuid cast at the protocol layer.
func parseUUIDString(s string) (pgtype.UUID, error) {
	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		return pgtype.UUID{}, err
	}
	return u, nil
}
