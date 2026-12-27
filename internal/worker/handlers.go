package worker

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jedafe/japa/internal/brand"
	"html/template"
	"log/slog"
	"math"
	"math/big"
	"net/smtp"
	"os"
	"sort"
	"strconv"
	"strings"
	texttemplate "text/template"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/jedafe/japa/internal/bots"
	"github.com/jedafe/japa/internal/cdn"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/ledger"
	rssmodel "github.com/jedafe/japa/internal/rss/model"
	"github.com/jedafe/japa/internal/seo"
	"github.com/jedafe/japa/internal/seoderive"
	"github.com/jedafe/japa/internal/valkey"
	"github.com/valkey-io/valkey-go/valkeycompat"

	"github.com/jedafe/japa/internal/email"
)

// paymentPurposeToAffiliateProduct maps a payment purpose_type + purpose_id
// to the corresponding affiliate product_type + product_id used in the
// jc:aff_click attribution key (Section 56).
// // The redirect handler stores the attribution key using the affiliate link's
// product_type vocabulary (pro_subscription, course, general) and the link's
// product_id (NULL for pro_subscription/general → "null", content_id for
// course). The payment webhook, however, works with the payment's
// purpose_type vocabulary (pro_membership, course_access, credit_purchase,
// etc.) and the payment's purpose_id (subscription_id, content_id, etc.).
// // Without this mapping, the attribution key stored by the redirect handler
// (jc:aff_click:{user}:pro_subscription:null) would never match the key
// looked up by the payment webhook (jc:aff_click:{user}:pro_membership:{sub_id}),
// and commission would never be credited (BUG-001/003).
// // Mapping:
// - pro_membership → pro_subscription, product_id = "null" (pro_subscription
// links have no product_id; the subscription_id is not part of the key)
// - course_access → course, product_id = purpose_id (content_id matches)
// - everything else → general, product_id = "null".
func paymentPurposeToAffiliateProduct(purposeType string, purposeID pgtype.UUID) (affProductType, affProductID string) {
	affProductID = "null"

	switch purposeType {
	case "pro_membership":
		affProductType = "pro_subscription"
		// pro_subscription links have NULL product_id — the subscription_id
		// is NOT part of the attribution key.
	case "course_access":
		affProductType = "course"

		if purposeID.Valid {
			affProductID = purposeID.String()
		}
	default:
		affProductType = "general"
	}

	return affProductType, affProductID
}

// ---------------------------------------------------------------------------
// Package-level dependencies for database and cache access.
// Call RegisterDBPool and RegisterRedis at startup before processing tasks.
// ---------------------------------------------------------------------------

const (
	// paymentStatusSucceeded mirrors internal/payments.PaymentStatusSucceeded;
	// inlined to avoid an import cycle (payments imports worker).
	paymentStatusSucceeded = "succeeded"
	// entityTypeContent / entityTypeSpace are search-index entity types.
	entityTypeContent = "content"
	entityTypeSpace   = "space"
	// fanOutSpace is the space-scoped fan-out task variant.
	fanOutSpace = "space"
)

var (
	dbPool   *db.DB
	siteName string

	rdb          redisCache
	taskEnqueuer *Enqueuer
)

// emailGateway holds the email dispatcher for provider-based email sending.
var emailGateway *email.EmailDispatcher

// RegisterEmailGateway sets the email dispatcher for worker handlers.
func RegisterEmailGateway(d *email.EmailDispatcher) {
	emailGateway = d
}

// redisCache is the subset of the valkeycompat.Cmdable API that worker
// handlers need. Used by HandleRSSRegenerate to cache feeds under
// jc:cache:feed:rss (universal) and
// jc:cache:feed:rss:blog (blog-only), and by
// HandleMaintenanceRegenerateLLMsTxt to invalidate llms.txt caches.
// Also used by the intelligence cron handlers for the scheduler leader
// lock (jc:intel:scheduler_leader, BUG-13 fix) and by the Task 10
// relevance gate for verdict caching + the classifier rate-cap counter
// (Incr/Expire, jc:intel:relevance:* keys).
// valkeycompat.Cmdable satisfies this interface.
type redisCache interface {
	Set(ctx context.Context, key string, value interface{}, expiration time.Duration) *valkeycompat.StatusCmd
	Get(ctx context.Context, key string) *valkeycompat.StringCmd
	Del(ctx context.Context, keys ...string) *valkeycompat.IntCmd
	SetNX(ctx context.Context, key string, value interface{}, expiration time.Duration) *valkeycompat.BoolCmd
	Incr(ctx context.Context, key string) *valkeycompat.IntCmd
	Expire(ctx context.Context, key string, expiration time.Duration) *valkeycompat.BoolCmd
}

// RegisterDBPool sets the database connection pool for worker handlers.
func RegisterDBPool(d *db.DB) {
	dbPool = d
}

// RegisterSiteName sets the site name for worker handlers.
func RegisterSiteName(name string) {
	siteName = name
}

// RegisterTaskEnqueuer sets the task enqueuer for worker handlers that need
// to enqueue follow-up tasks (e.g. payment webhook → affiliate commission).
func RegisterTaskEnqueuer(e *Enqueuer) {
	taskEnqueuer = e
}

// SubmissionLinkInput is the §06 paid-form-submission link intent carried in
// payment metadata — it names the business record a paid submission should
// be linked to once the payment webhook confirms it. The worker cannot
// import internal/verification or internal/organizations (import cycle), so
// the server bootstrap registers an adapter via RegisterSubmissionLinker.
type SubmissionLinkInput struct {
	Kind             string `json:"kind"` // "verification_request" | "org_claim"
	EntityType       string `json:"entity_type"`
	OrganizationID   string `json:"organization_id"`
	ServiceListingID string `json:"service_listing_id"`
	SpaceID          string `json:"space_id"`
	RequestedType    string `json:"requested_type"`
}

// submissionLinker creates the business record for a paid submission whose
// payment carried a link intent (§07 verification requests, §07 ownership
// claims). Registered at bootstrap; nil-safe.
var submissionLinker func(ctx context.Context, requesterID, submissionID string, in SubmissionLinkInput) error

// RegisterSubmissionLinker sets the paid-submission link adapter.
func RegisterSubmissionLinker(fn func(ctx context.Context, requesterID, submissionID string, in SubmissionLinkInput) error) {
	submissionLinker = fn
}

// RegisterRedis sets the Valkey/Redis client for worker handlers.
func RegisterRedis(client redisCache) {
	rdb = client
}

// literalResolver resolves {{...}} template literals on row/DTO fields
// (§14 Global Template Literals). The interface is deliberately
// RenderContext-free — the worker package cannot import internal/literals
// (import cycle via geoip→auth→worker), so the render context is bound by
// the adapter wired in server bootstrap. Nil disables resolution.
type literalResolver interface {
	ResolveFields(ctx context.Context, v any)
	ResolveText(ctx context.Context, s string) string
}

// litResolver is the injected literal resolver for worker-generated
// user-facing output (RSS feeds, digest emails). Nil disables resolution.
var litResolver literalResolver

// RegisterLiteralResolver injects the template-literal resolver so worker
// output (cached RSS feeds, digest items) renders {{...}} placeholders.
func RegisterLiteralResolver(l literalResolver) {
	litResolver = l
}

// resolveLiterals resolves {{...}} placeholders on a row slice using the
// injected resolver. The render context is bound at registration time —
// worker output is cached/shared, so geo tokens fall back to each entity's
// own geo metadata or the literal fallback.
func resolveLiterals(ctx context.Context, v any) {
	if litResolver == nil {
		return
	}

	litResolver.ResolveFields(ctx, v)
}

// resolveText resolves {{...}} placeholders in a single string — used for
// strings emitted directly to channels that have no later read-path
// resolution (push notifications, outbound email subject/body).
func resolveText(ctx context.Context, s string) string {
	if litResolver == nil || !strings.Contains(s, "{{") {
		return s
	}

	return litResolver.ResolveText(ctx, s)
}

// settingsReader is the subset of config.Settings the worker needs to read
// hot-reloadable operational limits. Declared as a local interface so the
// worker package does not import config (avoids an import cycle); *config.Settings
// satisfies it structurally.
type settingsReader interface {
	GetIntOr(ctx context.Context, key string, fallback int) int
	GetFloatOr(ctx context.Context, key string, fallback float64) float64
	GetStringOr(ctx context.Context, key, fallback string) string
	GetBoolOr(ctx context.Context, key string, fallback bool) bool
}

// FeatureChecker resolves feature flag state from the feature_flags table —
// the single source of truth for feature reachability. Declared as a local
// interface so the worker package does not import internal/features;
// *features.Checker satisfies it structurally.
type FeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// appSettings holds the injected settings reader. Nil until RegisterSettings is
// called, in which case handlers fall back to their compiled-in defaults.
var appSettings settingsReader

// featureChecker holds the injected feature flag checker. Nil until
// RegisterFeatureChecker is called, in which case reachability checks fall
// back to the legacy system_settings reads.
var featureChecker FeatureChecker

// threadAnchorDeleter drops a content row's canonical /thread page — the
// auto-hide path archives via raw gen queries, so content.Service's
// soft-delete hook never runs. Wired to comments.Service.DeleteAnchor in
// server.go; nil until then (the warn below is the only signal).
var threadAnchorDeleter func(ctx context.Context, contentID pgtype.UUID) error

// RegisterThreadAnchorDeleter injects the anchor deleter so moderation
// auto-hide drops the public /thread page of an archived row — a live
// thread would leak the title and conversation of a hidden post.
func RegisterThreadAnchorDeleter(d func(ctx context.Context, contentID pgtype.UUID) error) {
	threadAnchorDeleter = d
}

// threadAnchorMinter mints the canonical /thread page for a published
// content row — the scheduled-publish worker updates status via raw gen
// queries, so content.Service's mint hook never runs. Wired to
// comments.Service.CreateAnchor in server.go; nil until then.
var threadAnchorMinter func(ctx context.Context, contentID pgtype.UUID) error

// RegisterThreadAnchorMinter injects the anchor minter so scheduled
// publishes mint the discussion thread like every other publish path
// (the minter's describeEntity re-gates status/visibility/space/flags).
func RegisterThreadAnchorMinter(m func(ctx context.Context, contentID pgtype.UUID) error) {
	threadAnchorMinter = m
}

// RegisterSettings injects the hot-reloadable settings reader for worker handlers.
func RegisterSettings(s settingsReader) {
	appSettings = s
}

// RegisterFeatureChecker injects the feature flag checker so worker-side
// reachability toggles (intel.enabled) read from feature_flags instead of
// system_settings. Called once at startup by server.go.
func RegisterFeatureChecker(c FeatureChecker) {
	featureChecker = c
}

// intelEnabled resolves the intel.enabled feature flag; the legacy
// system_settings read is the fallback when no checker is registered.
func intelEnabled(ctx context.Context) bool {
	if featureChecker != nil {
		return featureChecker.IsEnabled(ctx, "intel.enabled")
	}

	if appSettings == nil {
		return true
	}

	return appSettings.GetBoolOr(ctx, "intel.enabled", true)
}

// ScholarshipSyncer derives or updates a scholarships projection row from a
// published guide. Defined as a local interface so the worker package does not
// import the scholarships package (avoids an import cycle: scholarships imports
// worker for task constants, worker uses the adapter for §73 guide-to-scholarship
// sync).
type ScholarshipSyncer interface {
	SyncFromContentGuide(ctx context.Context, contentID pgtype.UUID) error
}

// scholarshipSyncer is the registered implementation. Nil until wired by server.go.
var scholarshipSyncer ScholarshipSyncer

// ScholarshipGuideStubBackfiller is the port the backfill task delegates to;
// the scholarships service implements it.
type ScholarshipGuideStubBackfiller interface {
	BackfillGuideStubs(ctx context.Context, batchSize int32) (int, error)
}

var scholarshipGuideStubBackfiller ScholarshipGuideStubBackfiller

// RegisterScholarshipGuideStubBackfiller injects the adapter for the
// scholarship:backfill_guide_stubs task.
func RegisterScholarshipGuideStubBackfiller(b ScholarshipGuideStubBackfiller) {
	scholarshipGuideStubBackfiller = b
}

// RegisterScholarshipSyncer injects the adapter for the scholarship:sync_from_guide task.
func RegisterScholarshipSyncer(s ScholarshipSyncer) {
	scholarshipSyncer = s
}

// videoImportProcessor holds the bulk video import processor for the
// video:import_bulk task.
var videoImportProcessor interface {
	ProcessBulkImport(ctx context.Context, payload BulkImportPayload) error
}

// RegisterVideoImportProcessor sets the bulk video import processor for the
// video:import_bulk handler.
func RegisterVideoImportProcessor(p interface {
	ProcessBulkImport(ctx context.Context, payload BulkImportPayload) error
},
) {
	videoImportProcessor = p
}

// geoipUpdater holds the GeoIP database updater for the maintenance task.
var geoipUpdater interface{ DownloadAndUpdate() error }

// RegisterGeoIPUpdater sets the GeoIP database updater for the maintenance task.
func RegisterGeoIPUpdater(u interface{ DownloadAndUpdate() error }) {
	geoipUpdater = u
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

// parsePayload unmarshals the task payload into the given struct.
func parsePayload(t *asynq.Task, v any) error {
	return json.Unmarshal(t.Payload(), v)
}

// parsePayloadOrSkip wraps parsePayload and returns asynq.SkipRetry on
// decode failure — malformed payloads are permanent errors that should
// not burn retries.
func parsePayloadOrSkip(t *asynq.Task, v any) error {
	if err := parsePayload(t, v); err != nil {
		return fmt.Errorf("malformed payload: %w: %w", err, asynq.SkipRetry)
	}

	return nil
}

// scanUUID parses a UUID string into a pgtype.UUID.
func scanUUID(s string) (pgtype.UUID, error) {
	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		return pgtype.UUID{}, fmt.Errorf("invalid uuid %q: %w", s, err)
	}

	return u, nil
}

// scanOptionalUUID parses a payload UUID field that may be empty, returning
// an invalid pgtype.UUID for empty input and the scan error otherwise.
func scanOptionalUUID(s string) (pgtype.UUID, error) {
	if s == "" {
		return pgtype.UUID{}, nil
	}

	return scanUUID(s)
}

// parseCreditPurchaseMetadata extracts credits_to_grant and currency_code
// from a credit_purchase payment's metadata JSON (Section 58). The metadata
// is set by wallet.purchaseCredits when creating the payment row.
func parseCreditPurchaseMetadata(metadata []byte) (credits int, currency string) {
	if len(metadata) == 0 {
		return 0, ""
	}

	var m map[string]any
	if err := json.Unmarshal(metadata, &m); err != nil {
		return 0, ""
	}

	if v, ok := m["credits_to_grant"]; ok {
		switch n := v.(type) {
		case float64:
			credits = int(n)
		case int:
			credits = n
		}
	}

	if v, ok := m["currency_code"].(string); ok {
		currency = v
	}

	return credits, currency
}

// scheduleFanOutTask enqueues a content:fan_out_to_feeds task with the given
// fan-out type. Used by the scheduled-publish handler to trigger multi-space
// fan-out (Section 32). Fire-and-forget per Rule 8.
func scheduleFanOutTask(enq *Enqueuer, contentID, authorID, spaceID pgtype.UUID, contentType, fanOutType string) {
	if enq == nil {
		return
	}

	payload, err := json.Marshal(map[string]string{
		"content_id": contentID.String(),

		"author_id":    authorID.String(),
		"space_id":     spaceID.String(),
		"content_type": contentType,
		"fan_out_type": fanOutType,
	})
	if err != nil {
		slog.Warn("scheduleFanOutTask: failed to marshal payload", "error", err)
		return
	}

	if err := enq.Enqueue(TypeContentFanOutToFeeds, payload); err != nil {
		slog.Warn("scheduleFanOutTask: failed to enqueue fan-out", "content_id", contentID.String(), "fan_out_type", fanOutType, "error", err)
	}
}

// scheduleScholarshipSyncFromGuide enqueues the scholarship:sync_from_guide task
// when the published scheduled content is a scholarship guide. The handler is
// idempotent and a no-op for non-scholarship content.
func scheduleScholarshipSyncFromGuide(ctx context.Context, contentID pgtype.UUID, contentIDStr string) {
	if taskEnqueuer == nil {
		return
	}

	published, err := gen.New(dbPool.Reader).GetContentByID(ctx,
		contentID,
	)
	if err != nil {
		slog.Warn("task:content:publish_scheduled: failed to fetch content for scholarship sync", "content_id", contentIDStr, "error", err)
		return
	}

	if published.ContentType != "guide" ||
		(published.GuideCategory == nil || *published.GuideCategory != "scholarship") {
		return
	}

	payload, err := json.Marshal(map[string]string{
		"content_id": contentID.String(),
	})
	if err != nil {
		slog.Warn("scheduleScholarshipSyncFromGuide: failed to marshal payload", "error", err)
		return
	}

	if err := taskEnqueuer.Enqueue(TypeScholarshipSyncFromGuide, payload); err != nil {
		slog.Warn("scheduleScholarshipSyncFromGuide: failed to enqueue", "content_id", contentIDStr, "error", err)
	}
}

// scheduleRSSRegenerate enqueues the rss:regenerate task for a platform so
// RSS feeds reflect newly published content without waiting for the hourly
// cron. Fire-and-forget per Rule 8 (RSS-013).
// // Ref: japaconnect-engineering/sections/26-seo-performance.md
// Ref: japaconnect-engineering/sections/11-job-queue-asynq.md.
func scheduleRSSRegenerate(enq *Enqueuer) {
	if enq == nil {
		return
	}

	payload, err := json.Marshal(map[string]string{})
	if err != nil {
		slog.Warn("scheduleRSSRegenerate: failed to marshal payload", "error", err)
		return
	}

	if err := enq.Enqueue(TypeRSSRegenerate, payload); err != nil {
		slog.Warn("scheduleRSSRegenerate: failed to enqueue rss:regenerate", "error", err)
	}
}

// requireDB returns the query interface or an error if the pool is not registered.
func requireDB() (*gen.Queries, error) {
	if dbPool == nil {
		return nil, errors.New("database pool not registered")
	}

	return gen.New(dbPool.Writer), nil
}

// resolveBaseURL returns the site base URL for a platform by checking
// system_settings first, then falling back to the JC_SITE_URL env var.
func resolveBaseURL(ctx context.Context) string {
	if dbPool == nil {
		return os.Getenv("JC_SITE_URL")
	}

	q := gen.New(dbPool.Reader)

	row, err := q.GetSettingValue(ctx, "site.base_url")
	if err == nil && len(row) > 0 {
		// system_settings stores values as jsonb — a plain string
		// setting arrives with literal quotes ("https://x") and must be
		// unmarshalled, matching config.GetStringOr. Anything that
		// doesn't decode to a non-empty string falls through to env.
		var s string
		if json.Unmarshal(row, &s) == nil && s != "" {
			return s
		}
	}

	return os.Getenv("JC_SITE_URL")
}

// newsletterUnsubscribeLink resolves (or creates) a one-click unsubscribe
// token for the recipient and returns the /unsubscribe?token=TOKEN URL plus
// the SMTP List-Unsubscribe / List-Unsubscribe-Post headers required for
// GDPR one-click unsubscribe (§62, ADR-080 §4). Returns an empty url and
// nil headers (with a warning log) if the subscriber cannot be resolved or
// the token cannot be created — the email is still sent without the link
// rather than dropped, but the failure is visible in logs.
// // Ref: japaconnect-engineering/sections/62-newsletter-digest.md
// //	japaconnect-engineering/adr/ADR-080-newsletter-digest.md.
// scope stamps the token with the stream that is mailing the recipient
// ('campaign' or 'digest') so one-click redemption flips only that stream's
// flag instead of the global subscription (migration 001356, §62).
func newsletterUnsubscribeLink(ctx context.Context, base, apiBase, recipient, scope string) (string, map[string]string) {
	if dbPool == nil {
		return "", nil
	}

	if base == "" {
		// No base URL — emit no link/header at all rather than a relative
		// List-Unsubscribe URI, which is invalid per RFC 2369 and worse
		// than absent (mail clients may surface a broken button).
		slog.Warn("newsletter: no base URL for unsubscribe link — sending without it")
		return "", nil
	}

	// Subscriber lookup on the Writer pool — the send-state pending row
	// was just populated on Writer, and under replica lag a just-subscribed
	// recipient could miss on Reader: the mail would then go out with no
	// unsubscribe link at all (CAN-SPAM/GDPR regression, §62 Compliance).
	q := gen.New(dbPool.Writer)

	sub, err := q.GetSubscriberByEmail(ctx,
		recipient,
	)
	if err != nil {
		slog.Warn("newsletter: resolve subscriber for unsubscribe token failed", "recipient", recipient, "error", err)
		return "", nil
	}

	token, err := newsletterGenerateUnsubscribeToken()
	if err != nil {
		slog.Warn("newsletter: generate unsubscribe token failed", "error", err)
		return "", nil
	}

	if _, err := q.CreateUnsubscribeToken(ctx, gen.CreateUnsubscribeTokenParams{
		Token:        token,
		SubscriberID: sub.ID,
		Scope:        scope,
	}); err != nil {
		slog.Warn("newsletter: persist unsubscribe token failed", "error", err)
		return "", nil
	}

	// The body footer link is the human-facing frontend page; the
	// List-Unsubscribe header URI is the API endpoint so RFC 8058
	// one-click POSTs from mail clients land on the machine route
	// (GETs on it 302 back to the frontend page — §62 Compliance).
	url := strings.TrimRight(base, "/") + "/unsubscribe?token=" + token

	headerURL := url
	if apiBase != "" {
		headerURL = apiBase + "/newsletter/unsubscribe?token=" + token
	}

	headers := map[string]string{
		"List-Unsubscribe":      "<" + headerURL + ">",
		"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
	}

	return url, headers
}

// newsletterAPIBase resolves the public API routes base (origin +
// "/api/v1") for URLs that must reach the API server directly
// (List-Unsubscribe header URI, tracking endpoints): JC_API_PUBLIC_URL
// first, then the already-resolved site base — matching the §62
// self-hosted transport contract. JC_API_PUBLIC_URL holds the API
// origin only (same convention as media.ServeURL), so "/api/v1" is
// appended in both branches.
func newsletterAPIBase(siteBase string) string {
	if v := os.Getenv("JC_API_PUBLIC_URL"); v != "" {
		return strings.TrimRight(v, "/") + "/api/v1"
	}

	if siteBase == "" {
		return ""
	}

	return strings.TrimRight(siteBase, "/") + "/api/v1"
}

// resolveEmailLogoURL resolves the absolute dark-on-light horizontal
// wordmark rendered as {{.LogoURL}} in the white email header. Order:
// appearance.email_logo_url, appearance.logo_url, then the bundled
// /logos/japa-logo-d.png asset. Empty when no base URL can be resolved —
// templates must guard with {{if .LogoURL}}.
// // Ref: conventions/system-settings-catalog.md (appearance.email_logo_url*).
func resolveEmailLogoURL(ctx context.Context, siteBase string) string {
	return resolveEmailLogoVariant(ctx, siteBase,
		[]string{"appearance.email_logo_url", "appearance.logo_url"},
		"/logos/japa-logo-d.png")
}

// resolveEmailLogoDarkURL resolves the white horizontal wordmark rendered
// as {{.LogoDarkURL}} on dark email footer/hero surfaces. Order:
// appearance.email_logo_url_dark, appearance.logo_url_dark, then the
// bundled /logos/japa-logo-w.png asset.
func resolveEmailLogoDarkURL(ctx context.Context, siteBase string) string {
	return resolveEmailLogoVariant(ctx, siteBase,
		[]string{"appearance.email_logo_url_dark", "appearance.logo_url_dark"},
		"/logos/japa-logo-w.png")
}

func resolveEmailLogoVariant(ctx context.Context, siteBase string, keys []string, fallbackPath string) string {
	if siteBase == "" {
		siteBase = resolveBaseURL(ctx)
	}

	var lookup email.SettingLookupFunc
	if dbPool != nil {
		lookup = email.JSONSettingLookup(gen.New(dbPool.Reader).GetSettingValue)
	}

	return email.ResolveLogoVariant(ctx, siteBase, keys, fallbackPath, lookup)
}

// resolveEmailPostalAddress reads the operator-configured sender postal
// address rendered in commercial email footers as {{.PostalAddress}}
// (CAN-SPAM/CASL require a physical postal address on commercial mail).
// Empty when unset — templates guard with {{if .PostalAddress}} so the
// footer omits the line entirely rather than rendering a dangling label.
// // Ref: conventions/system-settings-catalog.md (appearance.email_postal_address).
func resolveEmailPostalAddress(ctx context.Context) string {
	if dbPool == nil {
		return ""
	}

	value, ok := email.JSONSettingLookup(gen.New(dbPool.Reader).GetSettingValue)(ctx, "appearance.email_postal_address")
	if !ok {
		return ""
	}

	return value
}

// newsletterGenerateUnsubscribeToken generates a 32-byte hex token for
// one-click unsubscribe. Mirrors internal/newsletter.GenerateUnsubscribeToken
// without importing the newsletter package (worker uses gen directly).
func newsletterGenerateUnsubscribeToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("newsletter: generate token: %w", err)
	}

	return hex.EncodeToString(b), nil
}

// readDB returns a read-only query interface.

// ---------------------------------------------------------------------------
// Critical tier handlers
// ---------------------------------------------------------------------------

// HandleNotificationDispatchBatch processes a batch notification window from the queue.
// The notification service's DispatchBatch reads the window, builds the aggregated
// notification row, and marks the window dispatched.
func HandleNotificationDispatchBatch(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:notification:dispatch_batch")

	if notificationBatchDispatcher == nil {
		slog.Warn("task:notification:dispatch_batch: no dispatcher registered, skipping")
		return nil
	}

	var payload struct {
		WindowID string `json:"window_id"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:notification:dispatch_batch: invalid payload", "error", err)
		return err
	}

	windowID, err := scanUUID(payload.WindowID)
	if err != nil {
		slog.Error("task:notification:dispatch_batch: invalid window_id", "value", payload.WindowID, "error", err)
		return err
	}

	return notificationBatchDispatcher.DispatchBatch(ctx, windowID)
}

// HandleWebhookDelivery delivers a queued webhook to the registered endpoint.
func HandleWebhookDelivery(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:webhook:deliver")

	if webhookProcessor == nil {
		slog.Warn("task:webhook:deliver: no webhook processor registered, skipping")
		return nil
	}

	var payload struct {
		DeliveryID string `json:"delivery_id"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:webhook:deliver: invalid payload", "error", err)
		return err
	}

	var deliveryID pgtype.UUID
	if err := deliveryID.Scan(payload.DeliveryID); err != nil {
		slog.Error("task:webhook:deliver: invalid delivery_id", "error", err)
		return err
	}

	return webhookProcessor.DeliverWebhook(ctx, deliveryID.Bytes)
}

// HandlePaymentWebhookProcess processes an incoming payment webhook event and updates payment status.
func HandlePaymentWebhookProcess(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:payment:process_webhook")

	queries, err := requireDB()
	if err != nil {
		slog.Warn("task:payment:process_webhook: no database, skipping", "error", err)
		return nil
	}

	var payload struct {
		EventID string `json:"event_id"`

		Status               string `json:"status"` // "succeeded", "failed", "refunded", "disputed"
		EventType            string `json:"event_type"`
		ProviderRef          string `json:"provider_ref"`
		AlternateProviderRef string `json:"alternate_provider_ref"`
		Provider             string `json:"provider"`
	}

	if err := parsePayloadOrSkip(t, &payload); err != nil {
		slog.Error("task:payment:process_webhook: invalid payload", "error", err)
		return err
	}

	// Match the payment by provider_ref (BUG-002/BUG-019).
	p, proceed, err := resolveWebhookPayment(ctx, queries, payload.ProviderRef, payload.AlternateProviderRef, payload.EventID, payload.Status, payload.EventType)
	if err != nil {
		return err
	}

	if !proceed {
		return nil
	}

	// Stripe Checkout starts with the session id as provider_ref. Once the
	// completed session reveals the payment intent, migrate to that canonical
	// reference before status processing so later charge/refund/dispute events
	// resolve the same payment. If a crash happens after this update, retries
	// can still resolve through alternate_provider_ref.
	if payload.AlternateProviderRef != "" && payload.AlternateProviderRef != payload.ProviderRef {
		if _, err := queries.MigratePaymentProviderRefAfterCheckout(ctx, gen.MigratePaymentProviderRefAfterCheckoutParams{
			ID: p.ID, ProviderRef: &payload.AlternateProviderRef,
		}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("migrating payment provider_ref: %w", err)
		}
	}

	// Refund reversal (BUG-003): when a payment is marked refunded, reverse
	// the side effects based on purpose_type per JEOS §17:
	// - credit_purchase: reverse the wallet credit grant
	// - course_access: revoke the course access grant (if table exists)
	// - org_boost: expire the organization boost
	// - pro_membership: refunds affect future renewal only (no reversal)
	if payload.Status == "refunded" {
		if err := reversePaymentSideEffects(ctx, p); err != nil {
			// Refund reversal is part of the financial transition, not a
			// best-effort side effect. Returning the error keeps the payment
			// in its pre-refund state and lets Asynq retry; marking the row
			// refunded first would make resolveWebhookPayment ignore every
			// retry and silently strand the recipient credit (balance inflation).
			return fmt.Errorf("reverse payment side effects: %w", err)
		}
	}

	if _, err := queries.UpdatePaymentStatus(ctx, gen.UpdatePaymentStatusParams{
		Status: payload.Status,
		ID:     p.ID,
	}); err != nil {
		slog.Error("task:payment:process_webhook: failed to update payment", "payment_id", p.ID, "error", err)
		return err
	}

	// A won/reinstated dispute restores the original accounting state without
	// rerunning first-success fulfillment. Donation settlement is the exception:
	// its risk-held task may have no-op'ed while the payment was disputed.
	// Enqueue after the status write so the settlement worker cannot race ahead
	// and still observe "disputed". Resolution retries may reach this branch
	// with p.Status already succeeded if the first attempt failed only at the
	// enqueue step; the transition table intentionally permits that retry.
	if payload.Status == paymentStatusSucceeded && p.PurposeType == "donation" && p.PurposeID.Valid &&
		(p.Status == "disputed" || (p.Status == paymentStatusSucceeded && isDisputeResolutionSuccessEvent(payload.EventType))) {
		if err := enqueueTipsSettleFiatAfterDispute(p.PurposeID, p.ID); err != nil {
			return fmt.Errorf("enqueue reinstated donation settlement: %w", err)
		}
	}

	// Payment-success fulfillment is durable work, not a best-effort inline
	// fan-out. Enqueue the idempotent settlement replay after the status write;
	// same-state success retries are permitted below specifically so an enqueue
	// failure can be repaired instead of losing enrollment/grants/tips.
	if payload.Status == paymentStatusSucceeded && !isDisputeResolutionSuccessEvent(payload.EventType) && taskEnqueuer != nil {
		sp, _ := json.Marshal(map[string]string{"payment_id": p.ID.String()})
		if err := taskEnqueuer.Enqueue(TypePaymentSyncSettlement, sp); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
			return fmt.Errorf("enqueue payment success settlement: %w", err)
		}
	}
	// §125: a failed/expired donation payment marks the pending tip failed —
	// there is no other terminal transition for it.
	if (payload.Status == "failed" || payload.Status == "expired") &&
		p.PurposeType == "donation" && p.PurposeID.Valid && tipSettlement != nil {
		if err := tipSettlement.FailTip(ctx, p.PurposeID, p.ID); err != nil {
			slog.Error("task:payment:process_webhook: failed to mark donation tip failed",
				"payment_id", p.ID, "tip_id", p.PurposeID, "error", err)
		}
	}

	slog.Info("task:payment:process_webhook: payment updated", "payment_id", p.ID, "status", payload.Status)

	return nil
}

// onPaymentSucceeded fires the side effects of a succeeded payment:
// university enrollment, credit-purchase grant, and referral conversion
// fan-out, plus the Section 06 paid-form-submission transition when the
// payment's purpose_type is form_submission (which updates the linked
// submission to 'new' and enqueues its triggers).
func onPaymentSucceeded(ctx context.Context, queries *gen.Queries, p gen.Payment) {
	enqueueAcademyEnrollment(p)
	enqueueCreditPurchaseGrant(p)
	enqueueReferralConversion(p)

	if p.PurposeType == "form_submission" {
		processPaidFormSubmission(ctx, queries, p)
	}

	// §111: a succeeded service_booking_fee payment makes the paid booking
	// visible to the selling org — enqueue the booking_created fan-out.
	// The booking row was created before checkout; org-inbox queries join
	// on the payment status so the org never sees an unpaid reservation.
	// payment_id is carried so the handler can backfill booking.payment_id
	// if the intent-time attach raced/failed.
	if p.PurposeType == "service_booking_fee" && p.PurposeID.Valid {
		payload, _ := json.Marshal(map[string]string{
			"booking_id": p.PurposeID.String(),
			"payment_id": p.ID.String(),
		})
		if err := taskEnqueuer.Enqueue(TypeServiceBookingCreated, payload); err != nil {
			slog.Error("task:payment:process_webhook: booking_created enqueue failed",
				"payment_id", p.ID, "booking_id", p.PurposeID, "error", err)
		}
	}

	// §125: a succeeded donation payment settles the pending tip — the
	// handler converts fiat to recipient credits and marks the tip complete.
	if p.PurposeType == "donation" && p.PurposeID.Valid {
		enqueueTipsSettleFiat(ctx, p.PurposeID, p.ID)
	}
}

// HandlePaymentReconcileCredit sweeps credit payments stuck `pending` — the
// §17 create→debit→status-update path isn't atomic, so a crash between the
// wallet debit and the status update leaves a row that never settles. For
// each stale row we check whether the ledger debit landed:
//   - debit exists → mark succeeded and replay the sync-settlement fan-out
//     (payment_id-keyed, idempotent) so enrollment/credits/tips still fire.
//   - no debit → mark failed; the member was never charged.
//
// §17 / §58.
func HandlePaymentReconcileCredit(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:payments:reconcile_credit")

	queries, err := requireDB()
	if err != nil {
		slog.Warn("task:payments:reconcile_credit: no database, skipping", "error", err)
		return nil
	}

	rows, err := queries.ListStalePendingCreditPayments(ctx, 50)
	if err != nil {
		return fmt.Errorf("task:payments:reconcile_credit: list stale: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}
	slog.Info("task:payments:reconcile_credit: sweeping", "stale", len(rows))

	for _, p := range rows {
		reference := "payment:" + p.PurposeType + ":" + p.PurposeID.String()
		debited, derr := queries.HasCreditDebitForReference(ctx, gen.HasCreditDebitForReferenceParams{
			UserID:    p.UserID,
			Reference: &reference,
		})
		if derr != nil {
			return fmt.Errorf("task:payments:reconcile_credit: debit check %s: %w", p.ID, derr)
		}

		status := "failed"
		if debited {
			status = "succeeded"
		}
		if err := queries.MarkPaymentStatusByID(ctx, gen.MarkPaymentStatusByIDParams{
			ID:     p.ID,
			Status: status,
		}); err != nil {
			return fmt.Errorf("task:payments:reconcile_credit: mark %s %s: %w", p.ID, status, err)
		}

		if debited && taskEnqueuer != nil {
			payload, _ := json.Marshal(map[string]string{"payment_id": p.ID.String()})
			if err := taskEnqueuer.Enqueue(TypePaymentSyncSettlement, payload); err != nil {
				slog.Error("task:payments:reconcile_credit: settlement replay enqueue failed",
					"payment_id", p.ID, "error", err)
			}
		}
		slog.Info("task:payments:reconcile_credit: resolved", "payment_id", p.ID, "status", status)
	}
	return nil
}

// HandlePaymentsExpirePendingCheckouts is the §17 abandoned-checkout sweep
// (hourly, low tier): hosted providers expire their checkout sessions
// within hours, so a paystack/stripe/nowpayments row still 'pending' past
// payments.pending_checkout_ttl_hours (default 48h) can never settle —
// mark it failed. Every use row whose payment is failed is then deleted,
// releasing the consumed max_uses/per-user slots back to the code so a
// declined or abandoned checkout can't permanently burn a discount. The
// delete→release pair stays consistent by construction: each returned
// code_id decrements codes.uses exactly once. Refunded/disputed payments
// keep their use — the discount was consumed in a real settlement.
func HandlePaymentsExpirePendingCheckouts(ctx context.Context, _ *asynq.Task) error {
	slog.Info("task:payments:expire_pending_checkouts")

	queries, err := requireDB()
	if err != nil {
		slog.Warn("task:payments:expire_pending_checkouts: no database, skipping", "error", err)
		return nil
	}

	// TTL is admin-configurable via system_settings
	// 'payments.pending_checkout_ttl_hours' (default 48h).
	ttlHours := int64(48)
	var raw string
	if raw2, err := gen.New(dbPool.Reader).GetSystemSettingValueText(ctx, "payments.pending_checkout_ttl_hours"); err == nil {
		raw = raw2
		raw = strings.Trim(raw, `"`)
		if n, cerr := strconv.ParseInt(raw, 10, 64); cerr == nil && n > 0 {
			ttlHours = n
		}
	}

	expired, err := queries.FailStalePendingCheckoutPayments(ctx,
		pgtype.Timestamptz{Time: time.Now().Add(-time.Duration(ttlHours) * time.Hour), Valid: true})
	if err != nil {
		return fmt.Errorf("task:payments:expire_pending_checkouts: expire stale: %w", err)
	}
	if len(expired) > 0 {
		slog.Info("task:payments:expire_pending_checkouts: expired stale checkouts", "count", len(expired))
	}

	// Reclaim discount uses attached to failed payments — covers both
	// sweep-expired rows and provider-declined failures from the webhook
	// path.
	codeIDs, err := queries.DeleteDiscountUsesForFailedPayments(ctx)
	if err != nil {
		return fmt.Errorf("task:payments:expire_pending_checkouts: reclaim uses: %w", err)
	}
	for _, codeID := range codeIDs {
		if _, rerr := queries.ReleaseDiscountCodeUse(ctx, codeID); rerr != nil {
			slog.Error("task:payments:expire_pending_checkouts: release slot failed", "code_id", codeID, "error", rerr)
		}
	}
	if len(codeIDs) > 0 {
		slog.Info("task:payments:expire_pending_checkouts: reclaimed discount uses", "count", len(codeIDs))
	}

	return nil
}

// HandlePaymentSyncSettlement durably replays the full onPaymentSucceeded
// fan-out. Provider webhook success, credit-wallet debits, and zero-amount
// payments all use this task so enrollment, credit grants, referral conversion,
// and purpose-specific settlement are retryable instead of depending on a
// best-effort inline enqueue.
// Enqueued by payments.Service at settle time; every downstream step is
// idempotent (payment_id-keyed splits, deduped tasks) so it is safe even if
// a provider webhook somehow fires later for the same payment.
func HandlePaymentSyncSettlement(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:payment:sync_settlement")

	queries, err := requireDB()
	if err != nil {
		slog.Warn("task:payment:sync_settlement: no database, skipping", "error", err)
		return nil
	}

	var payload struct {
		PaymentID string `json:"payment_id"`
	}
	if err := parsePayloadOrSkip(t, &payload); err != nil {
		slog.Error("task:payment:sync_settlement: invalid payload", "error", err)
		return err
	}

	var paymentID pgtype.UUID
	if err := paymentID.Scan(payload.PaymentID); err != nil {
		slog.Warn("task:payment:sync_settlement: bad payment_id", "payment_id", payload.PaymentID)
		return nil
	}

	p, err := queries.GetPaymentByID(ctx, paymentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("task:payment:sync_settlement: payment not found", "payment_id", payload.PaymentID)
			return nil
		}
		return fmt.Errorf("task:payment:sync_settlement: load payment: %w", err)
	}

	// Only replay success fan-out for payments whose upstream checkout actually
	// succeeded. A disputed payment still represents captured money until the
	// dispute is decided, so a late original-success webhook may use this task
	// to deliver the purchase without clearing the dispute state. Backed tip
	// sending remains independently paused by the tips settlement guard.
	if p.Status != paymentStatusSucceeded && p.Status != "disputed" {
		slog.Info("task:payment:sync_settlement: payment not succeeded, skipping",
			"payment_id", p.ID, "status", p.Status)
		return nil
	}

	// Affiliate attribution is part of payment success but lives outside
	// onPaymentSucceeded in the provider-webhook path. Include it in the replay
	// too; the commission task itself is payment-id idempotent/deduped.
	if !enqueueAffiliateCommission(ctx, p) {
		return fmt.Errorf("task:payment:sync_settlement: enqueue affiliate commission")
	}

	onPaymentSucceeded(ctx, queries, p)

	return nil
}

// resolveWebhookPayment locates the payment for a webhook event by its
// provider_ref (BUG-002/BUG-019). The provider_ref is the transaction
// reference stored on the payment row at intent time (Stripe pi_.../cs_...,
// Paystack reference, NOWPayments order_id); the event_id is the provider's
// event ID (Stripe evt_...) and must not be used for matching. Returns
// proceed=false for the soft-skip cases: empty provider_ref, no matching
// payment, or a lifecycle transition that is a no-op/not permitted.
func resolveWebhookPayment(ctx context.Context, queries *gen.Queries, providerRef, alternateRef, eventID, newStatus, eventType string) (gen.Payment, bool, error) {
	if providerRef == "" {
		slog.Warn("task:payment:process_webhook: no provider_ref in payload, cannot match", "event_id", eventID)
		return gen.Payment{}, false, nil
	}

	p, err := queries.GetPaymentByProviderRef(ctx, &providerRef)
	if errors.Is(err, pgx.ErrNoRows) && alternateRef != "" && alternateRef != providerRef {
		// A retry can arrive after the checkout-session → payment-intent
		// reference migration has already happened.
		p, err = queries.GetPaymentByProviderRef(ctx, &alternateRef)
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("task:payment:process_webhook: no matching payment found", "provider_ref", providerRef)
			return gen.Payment{}, false, nil
		}

		return gen.Payment{}, false, fmt.Errorf("task:payment:process_webhook: query payment by provider_ref: %w", err)
	}

	if !paymentWebhookTransitionProceeds(p.Status, newStatus, eventType) {
		// If the original success event arrives after dispute creation, the
		// payment must remain disputed, but the genuine upstream success still
		// needs its one-time fulfillment fan-out. The replay task is deduped by
		// payment_id and every downstream side effect is idempotent; backed tip
		// settlement separately refuses to send while the dispute is open.
		if p.Status == "disputed" && newStatus == paymentStatusSucceeded && taskEnqueuer != nil {
			payload, _ := json.Marshal(map[string]string{"payment_id": p.ID.String()})
			if err := taskEnqueuer.Enqueue(TypePaymentSyncSettlement, payload); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
				return gen.Payment{}, false, fmt.Errorf("enqueue disputed success fulfillment replay: %w", err)
			}
		}
		slog.Info("task:payment:process_webhook: skipping invalid/same transition", "payment_id", p.ID, "current_status", p.Status, "new_status", newStatus)
		return gen.Payment{}, false, nil
	}

	return p, true, nil
}

func isDisputeResolutionSuccessEvent(eventType string) bool {
	switch eventType {
	case "charge.dispute.closed", "charge.dispute.funds_reinstated", "charge.dispute.resolve":
		return true
	}
	return false
}

// paymentWebhookTransitionProceeds encodes the §17 dispute lifecycle.
// Dispute creation is reversible evidence state, not a refund; only a lost
// or merchant-accepted dispute follows the refunded reversal path.
func paymentWebhookTransitionProceeds(current, next, eventType string) bool {
	if current == next {
		// Admin refunds are pre-marked refunded before their processing task is
		// enqueued, so the same-state refunded transition must still run its
		// idempotent reversal path. A same-state dispute-resolution success is
		// also allowed so a worker retry can repair the post-update settlement
		// enqueue if the first attempt crashed/failed after marking succeeded.
		if next == "refunded" {
			return true
		}
		return next == paymentStatusSucceeded
	}
	switch current {
	case paymentStatusSucceeded:
		return next == "refunded" || next == "disputed"
	case "disputed":
		if next == "refunded" {
			return true
		}
		if next == paymentStatusSucceeded {
			// Webhook delivery can be out of order: the original charge.success /
			// payment_intent.succeeded event must not make an open dispute look
			// won. Only dispute-resolution events restore succeeded.
			return isDisputeResolutionSuccessEvent(eventType)
		}
		return false
	case "refunded":
		return false
	default:
		// pending/processing may complete or fail; failed/expired checkouts may
		// still be revived by a genuine late success (notably manual transfer).
		return true
	}
}

// enqueueAffiliateCommission enqueues the affiliate commission task for a
// succeeded payment. It resolves the link code from the Valkey
// jc:aff_click:{user_id}:{product_type}:{product_id} attribution key set by
// the redirect handler, NOT from the payer's first active link (Section 56,
// BUG-003). When no attribution key exists, no commission is credited — the
// user reached the purchase without an affiliate redirect.
// // It returns false when the enqueue fails so the caller can defer marking
// the payment as succeeded and let the task retry (AUDIT-BE-006).
func enqueueAffiliateCommission(ctx context.Context, p gen.Payment) bool {
	if taskEnqueuer == nil {
		return true
	}

	var linkCode string

	// Map the payment's purpose_type to the affiliate product_type vocabulary
	// used in the jc:aff_click attribution key (BUG-001/003). The redirect
	// handler stores the key with the affiliate link's product_type
	// (pro_subscription, course, general), not the payment's purpose_type
	// (pro_membership, course_access, etc.).
	affProductType, affProductID := paymentPurposeToAffiliateProduct(p.PurposeType, p.PurposeID)

	attrKey := valkey.MustKey("aff_click:%s:%s:%s",
		p.UserID.String(), affProductType, affProductID)
	if rdb != nil {
		if v, gErr := rdb.Get(ctx, attrKey).Result(); gErr == nil && v != "" {
			linkCode = v
		}
	}

	commissionPayload, _ := json.Marshal(map[string]any{
		"payment_id":   p.ID.String(),
		"user_id":      p.UserID.String(),
		"amount":       p.Amount,
		"link_code":    linkCode,
		"purpose_type": p.PurposeType,
		"product_id":   affProductID,
	})

	if err := taskEnqueuer.Enqueue(TypeAffiliateCreditCommission, commissionPayload); err != nil {
		// A uniqueness conflict means the desired payment-id-keyed commission
		// task is already queued/executing; treating it as failure would make
		// webhook/settlement retry loops impossible until the unique TTL expires.
		if errors.Is(err, asynq.ErrDuplicateTask) {
			return true
		}
		slog.Error("task:payment:process_webhook: failed to enqueue affiliate commission", "payment_id", p.ID, "error", err)

		return false
	}

	return true
}

// enqueueAcademyEnrollment implements ADR-063: when a course_access
// payment succeeds, enqueue the university enrollment processor to credit
// the creator ledger, upsert the enrollment, and bump the track's enrollment
// counter. The purpose_id is the track_id. Fire-and-forget per Rule 8 — the
// payment is already marked succeeded.
func enqueueAcademyEnrollment(p gen.Payment) {
	if p.PurposeType != "course_access" || taskEnqueuer == nil {
		return
	}

	if !p.PurposeID.Valid {
		return
	}

	enrollPayload, _ := json.Marshal(map[string]any{
		"user_id":    p.UserID.String(),
		"track_id":   p.PurposeID.String(),
		"payment_id": p.ID.String(),
		"source":     "purchase",
		"gross_kobo": p.Amount,
	})

	if err := taskEnqueuer.Enqueue(TypeAcademyProcessEnrollment, enrollPayload); err != nil {
		slog.Error("task:payment:process_webhook: failed to enqueue university enrollment", "payment_id", p.ID, "error", err)
	}
}

// enqueueCreditPurchaseGrant implements Section 58: when a credit_purchase
// payment succeeds, enqueue the wallet credit-grant task. The
// credits_to_grant and currency_code are read from the payment metadata (set
// by purchaseCredits when creating the payment row). Fire-and-forget per
// Rule 8.
func enqueueCreditPurchaseGrant(p gen.Payment) {
	if p.PurposeType != "credit_purchase" || taskEnqueuer == nil {
		return
	}

	creditsToGrant, currencyCode := parseCreditPurchaseMetadata(p.Metadata)
	if creditsToGrant <= 0 {
		return
	}

	creditPayload, _ := json.Marshal(map[string]any{
		"payment_id": p.ID.String(),

		"user_id":          p.UserID.String(),
		"credits_to_grant": creditsToGrant,
		"currency_code":    currencyCode,
	})

	if err := taskEnqueuer.Enqueue(TypeWalletProcessCreditPurchase, creditPayload); err != nil {
		slog.Error("task:payment:process_webhook: failed to enqueue credit purchase grant", "payment_id", p.ID, "error", err)
	}
}

// enqueueReferralConversion implements §60: on any successful payment,
// enqueue referral:check_conversion so the referrer's pending referral can
// transition to qualified→credited. The task is idempotent (no-op when no
// referral row exists for the payer). Fire-and-forget per Rule 8.
// Ref: japaconnect-engineering/sections/60-referral-system.md (Attribution).
func enqueueReferralConversion(p gen.Payment) {
	if taskEnqueuer == nil {
		return
	}

	referralPayload, _ := json.Marshal(map[string]any{
		"payer_id":   p.UserID.String(),
		"payment_id": p.ID.String(),
		"session_id": p.UserID.String(), // attribution key is per-user at signup
	})

	if err := taskEnqueuer.Enqueue(TypeReferralCheckConversion, referralPayload); err != nil {
		slog.Error("task:payment:process_webhook: failed to enqueue referral check_conversion", "payment_id", p.ID, "error", err)
	}
}

// pgUUIDString returns the UUID as a string, or "" when invalid.
func pgUUIDString(id pgtype.UUID) string {
	if !id.Valid {
		return ""
	}

	return id.String()
}

// processPaidFormSubmission transitions the linked form_submission from
// 'pending_payment' to 'new' and enqueues form triggers (emails, webhooks,
// tickets) once a form_submission payment succeeds.
func processPaidFormSubmission(ctx context.Context, queries *gen.Queries, p gen.Payment) {
	submission, sErr := queries.GetFormSubmissionByPaymentID(ctx,
		p.ID,
	)
	if sErr != nil {
		slog.Warn("task:payment:process_webhook: no form submission linked to payment", "payment_id", p.ID, "error", sErr)

		return
	}

	// 'expired' is also acceptable: the hourly TTL sweep can fire between a
	// delayed webhook and the checkout — a payment that DID succeed must
	// still deliver the submission it paid for (expiry only guards
	// abandoned checkouts).
	if submission.Status != "pending_payment" && submission.Status != "expired" {
		return
	}

	if err := queries.UpdateFormSubmissionStatus(ctx, gen.UpdateFormSubmissionStatusParams{
		Status: "new",
		ID:     submission.ID,
	}); err != nil {
		slog.Error("task:payment:process_webhook: failed to update form submission status", "submission_id", submission.ID, "error", err)

		return
	}

	// §06 link intent: a paid submission for a system form (verification
	// request / ownership claim) carries the target record in the payment
	// metadata so the record is created even when the submitter never
	// returns from hosted checkout. Fire-and-forget — the adapter applies
	// the same eligibility checks as the public POST route, and failures
	// are logged, not retried here (the submission stays consumable).
	if submissionLinker != nil && submission.UserID.Valid && len(p.Metadata) > 0 {
		var meta struct {
			Link *SubmissionLinkInput `json:"link"`
		}
		if json.Unmarshal(p.Metadata, &meta) == nil && meta.Link != nil && meta.Link.Kind != "" {
			if err := submissionLinker(ctx, pgUUIDString(submission.UserID), submission.ID.String(), *meta.Link); err != nil {
				slog.Error("task:payment:process_webhook: submission link failed",
					"submission_id", submission.ID, "kind", meta.Link.Kind, "error", err)
			}
		}
	}

	if taskEnqueuer == nil {
		return
	}

	// Enqueue form:fire_submission_triggers so the worker dispatches any
	// triggers configured on this form.
	triggerPayload, _ := json.Marshal(struct {
		SubmissionID string `json:"submission_id"`

		FormID      string `json:"form_id"`
		UserID      string `json:"user_id,omitempty"`
		FieldValues []byte `json:"field_values"`
	}{
		SubmissionID: submission.ID.String(),

		FormID:      pgUUIDString(submission.FormID),
		UserID:      pgUUIDString(submission.UserID),
		FieldValues: submission.FieldValues,
	})

	if err := taskEnqueuer.Enqueue(TypeFormFireSubmissionTriggers, triggerPayload); err != nil {
		slog.Error("task:payment:process_webhook: failed to enqueue form triggers", "submission_id", submission.ID, "error", err)
	}
}

// HandleFormExpirePendingSubmissions is the §06 paid-form-submission TTL
// sweep (hourly, low tier): marks submissions still 'pending_payment' past
// forms.pending_payment_ttl_hours as 'expired' so an abandoned hosted
// checkout can never be consumed by a later business record (verification
// request, ownership claim). The linked payment row stays 'pending' for
// reconciliation — only the submission's consumable status changes.
func HandleFormExpirePendingSubmissions(ctx context.Context, _ *asynq.Task) error {
	if dbPool == nil {
		slog.Warn("task:form:expire_pending_submissions: no database, skipping")
		return nil
	}

	// TTL is admin-configurable via system_settings
	// 'forms.pending_payment_ttl_hours' (default 72h).
	ttlHours := 72

	var raw string

	if raw2, err := gen.New(dbPool.Reader).GetSystemSettingValueText(ctx, "forms.pending_payment_ttl_hours"); err == nil {
		raw = raw2
		raw = strings.Trim(raw, `"`)

		if n, cerr := strconv.Atoi(raw); cerr == nil && n > 0 {
			ttlHours = n
		}
	}

	affected, err := gen.New(dbPool.Writer).ExpirePendingPaymentFormSubmissions(ctx, int32(ttlHours))
	if err != nil {
		slog.Error("task:form:expire_pending_submissions: sweep failed", "error", err)
		return err
	}

	if affected > 0 {
		slog.Info("task:form:expire_pending_submissions: expired submissions", "count", affected, "ttl_hours", ttlHours)
	}

	return nil
}

// reversePaymentSideEffects reverses the side effects of a payment based on
// its purpose_type when the payment is refunded (JEOS §17):
// - credit_purchase: enqueue a wallet credit reversal
// - course_access: revoke the course access grant
// - org_boost: expire the organization boost
// - pro_membership: no reversal (refunds affect future renewal only).
func reversePaymentSideEffects(ctx context.Context, p gen.Payment) error {
	switch p.PurposeType {
	case "credit_purchase":
		// Reverse the wallet credit grant by enqueueing a negative grant. The
		// wallet task uses the original payment-linked ledger row as the amount
		// authority; the payload magnitude is only a sign marker, so malformed
		// or missing metadata must not silently skip the reversal.
		if taskEnqueuer != nil {
			creditsToGrant, currencyCode := parseCreditPurchaseMetadata(p.Metadata)
			if creditsToGrant <= 0 {
				creditsToGrant = 1
			}
			reversalPayload, _ := json.Marshal(map[string]any{
				"payment_id": p.ID.String(),

				"user_id":          p.UserID.String(),
				"credits_to_grant": -creditsToGrant, // negative = debit
				"currency_code":    currencyCode,
			})
			if err := taskEnqueuer.Enqueue(TypeWalletProcessCreditPurchase, reversalPayload); err != nil {
				return fmt.Errorf("enqueue credit reversal: %w", err)
			}
		}
	case "course_access":
		// Revoke the course access grant for this payment (refund/chargeback).
		// The academy_course_access_grants table was added in migration 000211.
		slog.Info("task:payment:process_webhook: revoking course access grant", "payment_id", p.ID)

		if p.PurposeID.Valid {
			if err := gen.New(dbPool.Writer).RevokeCourseAccessGrantForPayment(ctx, p.ID); err != nil {
				return fmt.Errorf("revoking course access grant: %w", err)
			}
		}
	case "org_boost":
		// Expire the organization boost immediately (JEOS §17).
		if p.PurposeID.Valid {
			if dbPool != nil {
				if err := gen.New(dbPool.Writer).ExpireOrgBoost(ctx, p.PurposeID); err != nil {
					return fmt.Errorf("expiring org boost: %w", err)
				}
			}
		}
	case "donation":
		// §125: a refunded donation tip claws back the recipient's net
		// credits and marks the tip refunded (idempotent).
		if p.PurposeID.Valid && tipSettlement != nil {
			if err := tipSettlement.ClawbackTip(ctx, p.PurposeID, p.ID); err != nil {
				return fmt.Errorf("clawback donation tip: %w", err)
			}
		}
	case "service_booking_fee":
		// §111: a provider-initiated refund (dashboard refund/chargeback
		// webhook) clawed the platform fee back out-of-band — flip the
		// booking to 'refunded' and release any departure seat it held.
		if p.PurposeID.Valid {
			if err := refundServiceBookingByPayment(ctx, p.ID); err != nil {
				return fmt.Errorf("refund service booking: %w", err)
			}
		}
	// No reversal needed — pro membership refunds affect future
	// renewal only.
	case "pro_membership":
	}

	return nil
}

// refundServiceBookingByPayment is the §17 reversal arm for §111 booking
// fees: the booking attached to a provider-refunded payment flips to
// 'refunded' and — if it was holding a departure seat (confirmed or
// fulfilled) — the seat is released in the same transaction. Idempotent:
// an already-refunded booking (e.g. the fee-settle task already ran for
// an admin-initiated refund) is a no-op.
func refundServiceBookingByPayment(ctx context.Context, paymentID pgtype.UUID) error {
	return db.WithTx(ctx, dbPool.Writer, func(q *gen.Queries) error {
		bk, err := q.GetServiceBookingByPaymentForUpdate(ctx, paymentID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // unattached/orphaned payment — nothing to flip
			}

			return fmt.Errorf("get booking by payment: %w", err)
		}

		if bk.Status == "refunded" {
			return nil
		}

		if _, err := q.MarkServiceBookingRefundedByProvider(ctx, bk.ID); err != nil {
			return fmt.Errorf("mark booking refunded: %w", err)
		}

		if (bk.Status == "confirmed" || bk.Status == "fulfilled") && bk.DepartureID.Valid && bk.PartySize > 0 {
			if _, err := q.DecrementDepartureBookedCount(ctx, gen.DecrementDepartureBookedCountParams{
				ID: bk.DepartureID, PartySize: bk.PartySize,
			}); err != nil {
				return fmt.Errorf("release departure seats: %w", err)
			}
		}

		return nil
	})
}

// HandleGdprRetentionSweep performs two sweeps:
// 1. Re-enqueues stale `pending` deletion/export requests whose enqueue was lost.
// 2. Processes `retention_wait` requests whose retention period has elapsed.
func HandleGdprRetentionSweep(ctx context.Context, _ *asynq.Task) error {
	slog.Info("task:gdpr:retention_sweep: starting sweep")

	if dbPool == nil {
		slog.Warn("task:gdpr:retention_sweep: no database, skipping")
		return nil
	}

	// Sweep 1: Re-enqueue stale pending deletion requests (older than 30 min).
	// These are requests whose initial enqueue was lost (H10).
	reenqueued := reenqueueStaleDeletions(ctx)

	// Sweep 2: Process retention_wait requests whose retention period has elapsed.
	if gdprProcessor == nil {
		slog.Warn("task:gdpr:retention_sweep: no GDPR processor, skipping retention sweep")
		return nil
	}

	rq := gen.New(dbPool.Reader)

	retentionRows, err := rq.ListRetentionWaitElapsed(ctx)
	if err != nil {
		slog.Error("task:gdpr:retention_sweep: query failed", "error", err)
		return err
	}

	var requestIDs [][16]byte
	for _, rr := range retentionRows {
		requestIDs = append(requestIDs, rr.Bytes)
	}

	if len(requestIDs) == 0 && reenqueued == 0 {
		// No retention_wait or stale pending work, but still run the
		// expired export cleanup (BUG-GDPR-005) before exiting.
		cleanupExpiredExports(ctx)

		return nil
	}

	completed := processRetentionDeletions(ctx, requestIDs)

	// Sweep 3: Clean up expired data export files (BUG-GDPR-005, Section 19).
	// Deletes files from storage and nulls download URLs for completed
	// exports whose ExpiresAt has passed.
	cleanupExpiredExports(ctx)

	slog.Info("task:gdpr:retention_sweep: sweep complete", "retention_completed", completed, "pending_reenqueued", reenqueued)

	return nil
}

// reenqueueStaleDeletions re-enqueues stale pending deletion requests (older
// than 30 min) whose initial enqueue was lost (H10). Returns the count
// re-enqueued; query/enqueue failures are logged and skipped.
func reenqueueStaleDeletions(ctx context.Context) int {
	if taskEnqueuer == nil {
		return 0
	}

	pendingRows, err := gen.New(dbPool.Reader).ListStalePendingDeletionRequests(ctx)
	if err != nil {
		slog.Error("task:gdpr:retention_sweep: pending query failed", "error", err)
		return 0
	}

	reenqueued := 0

	for _, pr := range pendingRows {
		payload, _ := json.Marshal(map[string]string{
			"request_id": pr.ID.String(),
			"user_id":    pr.UserID.String(),
		})
		if err := taskEnqueuer.Enqueue(TypeAccountDeletionCleanup, payload); err != nil {
			slog.Error("task:gdpr:retention_sweep: failed to re-enqueue deletion", "request_id", pr.ID.String(), "error", err)
			continue
		}

		reenqueued++
	}

	if reenqueued > 0 {
		slog.Info("task:gdpr:retention_sweep: re-enqueued stale pending requests", "count", reenqueued)
	}

	return reenqueued
}

// processRetentionDeletions processes each retention_wait-elapsed account
// deletion. Per-request failures are captured and skipped. Returns the count
// completed.
func processRetentionDeletions(ctx context.Context, requestIDs [][16]byte) int {
	completed := 0

	for _, reqID := range requestIDs {
		if err := gdprProcessor.ProcessAccountDeletion(ctx, reqID); err != nil {
			errpkg.CaptureException(fmt.Errorf("gdpr retention sweep deletion failed: %w", err))
			continue
		}

		completed++
	}

	return completed
}

// cleanupExpiredExports deletes expired data-export files and nulls their
// download URLs (BUG-GDPR-005, Section 19).
func cleanupExpiredExports(ctx context.Context) {
	if err := gdprProcessor.CleanupExpiredExports(ctx); err != nil {
		slog.Error("task:gdpr:retention_sweep: expired export cleanup failed", "error", err)
	}
}

// ticketSubmitterName resolves the {{.UserName}} value for ticket email
// templates — the linked account's username when the submitter is a
// registered user, or their raw email for anonymous submissions.
func ticketSubmitterName(ctx context.Context, q *gen.Queries, ticket gen.GetTicketByIDRow) string {
	if ticket.SubmitterUserID.Valid {
		if u, err := q.GetUserByID(ctx, ticket.SubmitterUserID); err == nil && u.Username != "" {
			return u.Username
		}
	}
	if ticket.SubmitterEmail != nil {
		return *ticket.SubmitterEmail
	}
	return ""
}

// HandleTicketSendConfirmation sends a confirmation email when a new ticket is created.
func HandleTicketSendConfirmation(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:ticket:send_confirmation")

	queries, err := requireDB()
	if err != nil {
		slog.Warn("task:ticket:send_confirmation: no database, skipping", "error", err)
		return nil
	}

	var payload struct {
		TicketID string `json:"ticket_id"`
	}

	if err := parsePayloadOrSkip(t, &payload); err != nil {
		slog.Error("task:ticket:send_confirmation: invalid payload", "error", err)
		return err
	}

	ticketID, err := scanUUID(payload.TicketID)
	if err != nil {
		return fmt.Errorf("task:ticket:send_confirmation: %w", err)
	}

	ticket, err := queries.GetTicketByID(ctx,
		ticketID,
	)
	if err != nil {
		slog.Error("task:ticket:send_confirmation: ticket not found", "ticket_id", payload.TicketID, "error", err)
		return err
	}

	if ticket.SubmitterEmail == nil || *ticket.SubmitterEmail == "" {
		slog.Warn("task:ticket:send_confirmation: no submitter email, skipping", "ticket_id", payload.TicketID)
		return nil
	}

	ticketTmpl, err := template.New("ticket-confirm").Parse(`<p>Your support ticket "<strong>{{.Subject}}</strong>" has been received.</p>
<p>Ticket ID: <code>{{.TicketID}}</code></p>`)
	if err != nil {
		return fmt.Errorf("parsing ticket template: %w", err)
	}

	// User-facing reference is the JC-<n> ticket number (§38); fall back to
	// the UUID prefix for rows predating the column.
	ticketRef := ticketID.String()
	if ticket.TicketNumber != nil {
		ticketRef = fmt.Sprintf("JC-%d", *ticket.TicketNumber)
	}

	var bodyBuf bytes.Buffer
	if err := ticketTmpl.Execute(&bodyBuf, struct {
		Subject  string
		TicketID string
	}{Subject: ticket.Subject, TicketID: ticketRef}); err != nil {
		return fmt.Errorf("rendering ticket template: %w", err)
	}

	body := bodyBuf.String()

	// ADR-055: resolve the tenant-customizable ticket_confirmation template;
	// the inline body above is the hardcoded fallback when the DB template
	// is absent/inactive.
	subject, resolvedBody, textBody, isHTML := resolveEmailTemplate(ctx, emailSendPayload{
		TemplateSlug: "ticket_confirmation",
		TemplateData: map[string]any{
			"ticket_id": ticketRef,
			"subject":   ticket.Subject,
			"user_name": ticketSubmitterName(ctx, queries, ticket),
		},
	}, "Ticket Confirmation - "+ticket.Subject, body, true)

	// §38: reply-to the support mailbox so user replies thread back onto
	// the ticket via the JC-<n> ref (support:poll_inbox).
	var headers map[string]string
	if rt := supportReplyTo(); rt != "" {
		headers = map[string]string{"Reply-To": rt}
	}

	if err := sendEmailWithCategory(ctx, *ticket.SubmitterEmail, subject, resolvedBody, textBody, isHTML, "transactional", headers); err != nil {
		slog.Error("task:ticket:send_confirmation: email failed", "ticket_id", payload.TicketID, "error", err)
		return err
	}

	slog.Info("task:ticket:send_confirmation: confirmation sent", "ticket_id", payload.TicketID, "email", *ticket.SubmitterEmail)

	return nil
}

// ---------------------------------------------------------------------------
// Default tier handlers
// ---------------------------------------------------------------------------

// emailSendPayload is the payload for the task:email:send task.
// Type carries the producer-side logical type (e.g. "welcome",
// "password_reset") — not used for dispatch, retained in logs for
// observability (BUG-021).
type emailSendPayload struct {
	To           string `json:"to"`
	Subject      string `json:"subject"`
	Body         string `json:"body"`
	HTML         bool   `json:"html"`
	Type         string `json:"type,omitempty"`
	TemplateSlug string `json:"template_slug,omitempty"`
	ReplyTo      string `json:"reply_to,omitempty"`

	TemplateData     map[string]any `json:"template_data,omitempty"`
	TemplateSiteName string         `json:"template_site_name,omitempty"`
}

// HandleEmailSend sends a single transactional email via SMTP.
// When template_slug is provided, the handler looks up the DB-stored email
// template and renders it with html/template (XSS-safe).
// Falls back to raw body/subject when no template is specified (backward compat).
// // Ref: sections/20-email-notification-bugs.md.
func HandleEmailSend(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:email:send")

	var payload emailSendPayload

	if err := parsePayloadOrSkip(t, &payload); err != nil {
		slog.Error("task:email:send: invalid payload", "error", err)
		return err
	}

	if payload.To == "" {
		return fmt.Errorf("task:email:send: to is required: %w", asynq.SkipRetry)
	}

	subject := payload.Subject
	body := payload.Body
	isHTML := payload.HTML

	// When a template_slug is provided, look up the DB-stored template and
	// render it with html/template for XSS safety.
	var textBody string

	subject, body, textBody, isHTML = resolveEmailTemplate(ctx, payload, subject, body, isHTML)

	// §14: resolve {{...}} literals in the final subject/body — notification
	// and digest emails embed entity titles that can carry placeholders.
	// Go-template {{.Var}} syntax is unaffected (it fails literal parsing).
	subject = resolveText(ctx, subject)
	body = resolveText(ctx, body)

	if payload.To == "" || subject == "" {
		return fmt.Errorf("task:email:send: to and subject are required: %w", asynq.SkipRetry)
	}

	// §38 inbound email bridge: ticket mail (confirmation, staff response)
	// must be replyable — a user replying to their ticket email should land
	// in the support IMAP mailbox so support:poll_inbox threads it onto the
	// ticket via the JC-<n> ref in the subject. Explicit reply_to wins;
	// ticket_* templates default to the configured support address.
	replyTo := payload.ReplyTo
	if replyTo == "" && strings.HasPrefix(payload.TemplateSlug, "ticket_") {
		replyTo = supportReplyTo()
	}

	var headers map[string]string
	if replyTo != "" {
		headers = map[string]string{"Reply-To": replyTo}
	}

	if err := sendEmailWithCategory(ctx, payload.To, subject, body, textBody, isHTML, "transactional", headers); err != nil {
		slog.Error("task:email:send: failed", "to", payload.To, "type", payload.Type, "error", err)
		return err
	}

	slog.Info("task:email:send: sent", "to", payload.To, "type", payload.Type)

	return nil
}

// resolveEmailTemplate resolves the email subject/body/isHTML from a DB-stored
// template when payload.TemplateSlug is set. It renders html_body with
// html/template (auto-escaping values for XSS safety) and falls back to the
// caller-supplied subject/body when no template matches or rendering fails.
func resolveEmailTemplate(ctx context.Context, payload emailSendPayload, subject, body string, isHTML bool) (string, string, string, bool) {
	if payload.TemplateSlug == "" || dbPool == nil {
		return subject, body, "", isHTML
	}

	tmpl, err := gen.New(dbPool.Reader).GetEmailTemplateBySlug(ctx,
		payload.TemplateSlug,
	)
	if err != nil {
		return renderEmailTemplateRow(ctx, nil, err, payload, subject, body, isHTML)
	}

	return renderEmailTemplateRow(ctx, &tmpl, nil, payload, subject, body, isHTML)
}

// renderEmailTemplateRow renders a pre-fetched email_templates row (ADR-055).
// Extracted from resolveEmailTemplate so bulk senders can fetch the template
// row once instead of re-querying per recipient (audit NL-16).
// fetchErr/tmpl mirror the GetEmailTemplateBySlug result: a nil row or an
// error takes the builtin/raw fallback chain unchanged.
// The third return is the template's authored plain-text alternative when
// the HTML body renders — empty when the template defines none (the send
// path then derives text from HTML, see EmailRequest.TextAlternative).
func renderEmailTemplateRow(ctx context.Context, tmpl *gen.GetEmailTemplateBySlugRow, fetchErr error, payload emailSendPayload, subject, body string, isHTML bool) (string, string, string, bool) {
	ensureEmailTemplateDataDefaults(ctx, &payload)

	if fetchErr != nil || tmpl == nil {
		slog.Warn("task:email:send: template not found, falling back to builtin/raw body", "template_slug", payload.TemplateSlug, "error", fetchErr)

		// ADR-055 fallback chain: DB template → hardcoded constant →
		// caller-supplied body. The builtin leg ensures known slugs
		// (password_reset, email_verification, welcome) still send a
		// fully-rendered email when the DB row is missing/inactive.
		if s, b, ok := builtinEmailFallback(payload); ok {
			if subject == "" {
				subject = s
			}

			return subject, b, "", true
		}

		return subject, body, "", isHTML
	}

	// The DB template's subject wins over the caller's — admin edits to
	// tmpl.Subject must take effect (ADR-055). Subjects carry the same
	// {{.Var}} placeholders as bodies, so render them too — with
	// text/template, since html/template entity-escapes plain-text subjects
	// (& → &amp; etc.).
	if tmpl.Subject != "" {
		if rendered, ok := renderSubjectTemplate(tmpl.Subject, payload); ok {
			subject = rendered
		} else {
			subject = tmpl.Subject
		}
	}

	// Render the template body with html/template (auto-escapes values).
	if tmpl.HtmlBody != "" {
		if rendered, ok := renderEmailTemplate(tmpl.HtmlBody, payload); ok {
			return subject, rendered, renderAuthoredPlainText(tmpl, payload), true
		}

		return subject, body, "", isHTML
	}

	if tmpl.PlainTextBody != "" {
		// Render through text/template (same mechanics as subjects) — a
		// raw return would ship literal {{.Var}} placeholders to the
		// recipient.
		if rendered, ok := renderSubjectTemplate(tmpl.PlainTextBody, payload); ok {
			return subject, rendered, "", false
		}

		return subject, tmpl.PlainTextBody, "", false
	}

	if s, b, ok := builtinEmailFallback(payload); ok {
		if subject == "" {
			subject = s
		}

		return subject, b, "", true
	}

	return subject, body, "", isHTML
}

// renderAuthoredPlainText renders the template's plain_text_body when
// present — the authored copy is written for the medium, so it wins over
// the HTML-derived alternative the message builder would produce. Empty
// when the template defines no plain body or it fails to render.
func renderAuthoredPlainText(tmpl *gen.GetEmailTemplateBySlugRow, payload emailSendPayload) string {
	if tmpl.PlainTextBody == "" {
		return ""
	}

	if rp, rok := renderSubjectTemplate(tmpl.PlainTextBody, payload); rok {
		return rp
	}

	return ""
}

// ensureEmailTemplateDataDefaults injects platform-owned template values so
// producers do not each need to wire site and brand URLs. Empty strings are
// treated as missing: they are almost always an unresolved producer fallback,
// while a hidden footer link is worse than the canonical default.
func ensureEmailTemplateDataDefaults(ctx context.Context, payload *emailSendPayload) {
	if payload.TemplateData == nil {
		payload.TemplateData = map[string]any{}
	}

	base := resolveBaseURL(ctx)
	setIfMissing := func(key, value string) {
		if value == "" {
			return
		}
		v, ok := payload.TemplateData[key]
		if !ok || v == nil || v == "" {
			payload.TemplateData[key] = value
		}
	}

	setIfMissing("site_url", base)
	setIfMissing("support_url", strings.TrimRight(base, "/")+"/contact")
	setIfMissing("logo_url", resolveEmailLogoURL(ctx, base))
	setIfMissing("logo_dark_url", resolveEmailLogoDarkURL(ctx, base))
	// Empty setting → key never injected → {{if .PostalAddress}} drops the
	// line entirely (setIfMissing skips empty values).
	setIfMissing("postal_address", resolveEmailPostalAddress(ctx))

	// Producers pass in-app deep links ("/me/tips", "/tracks/{slug}") as
	// link values — correct for the notification bell, but a relative href
	// is a dead link inside an email client. Absolutize every *_url value
	// against the site base so rendered CTAs always resolve.
	if base != "" {
		trimmed := strings.TrimRight(base, "/")

		for k, v := range payload.TemplateData {
			if !strings.HasSuffix(k, "_url") {
				continue
			}

			if s, ok := v.(string); ok && strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") {
				payload.TemplateData[k] = trimmed + s
			}
		}
	}
}

// builtinEmailFallback renders the hardcoded Go email templates for the
// slugs that have compiled constants (password_reset, email_verification,
// welcome). It is the middle leg of the ADR-055 fallback chain: DB →
// builtin → caller body. Returns ("", "", false) for unknown slugs.
func builtinEmailFallback(payload emailSendPayload) (string, string, bool) {
	get := func(k string) string {
		if v, ok := payload.TemplateData[k].(string); ok {
			return v
		}

		return ""
	}

	siteName := payload.TemplateSiteName
	if siteName == "" {
		siteName = brand.Get()
	}

	td := email.TemplateData{
		SiteName:    siteName,
		SiteURL:     get("site_url"),
		UserName:    get("user_name"),
		ActionURL:   get("action_url"),
		Expiry:      get("expiry"),
		SupportURL:  get("support_url"),
		LogoURL:     get("logo_url"),
		LogoDarkURL: get("logo_dark_url"),
	}

	var (
		subject string
		render  func(email.TemplateData) (string, error)
	)

	switch payload.TemplateSlug {
	case "password_reset":
		subject, render = "Reset Your Password", email.RenderPasswordResetEmail
	case "email_verification":
		subject, render = "Verify Your Email", email.RenderEmailVerification
	case "welcome":
		subject, render = fmt.Sprintf("Welcome to %s", siteName), email.RenderWelcomeEmail
	default:
		return "", "", false
	}

	body, err := render(td)
	if err != nil {
		slog.Error("task:email:send: builtin template render failed", "template_slug", payload.TemplateSlug, "error", err)
		return "", "", false
	}

	return subject, body, true
}

// renderSubjectTemplate renders a template subject with the payload's
// template_data via text/template (subjects are plain text — no HTML
// entity escaping). Returns ("", false) on parse/execute failure so the
// caller can fall back to the raw subject.
func renderSubjectTemplate(subject string, payload emailSendPayload) (string, bool) {
	tmplParsed, err := texttemplate.New("subject").Parse(subject)
	if err != nil {
		slog.Error("task:email:send: failed to parse subject template", "template_slug", payload.TemplateSlug, "error", err)
		return "", false
	}

	var buf bytes.Buffer
	if err := tmplParsed.Execute(&buf, templateDataFromMap(payload.TemplateSiteName, payload.TemplateSlug, payload.TemplateData)); err != nil {
		slog.Error("task:email:send: failed to render subject template", "template_slug", payload.TemplateSlug, "error", err)
		return "", false
	}

	return buf.String(), true
}

// renderEmailTemplate renders an HTML email template body with the payload's
// template_data. It returns the rendered body and true, or ("", false) when
// the template fails to parse or execute.
func renderEmailTemplate(htmlBody string, payload emailSendPayload) (string, bool) {
	tmplParsed, err := template.New("email").Parse(htmlBody)
	if err != nil {
		slog.Error("task:email:send: failed to parse template", "template_slug", payload.TemplateSlug, "error", err)

		return "", false
	}

	data := templateDataFromMap(payload.TemplateSiteName, payload.TemplateSlug, payload.TemplateData)

	var buf bytes.Buffer
	if err := tmplParsed.Execute(&buf, data); err != nil {
		slog.Error("task:email:send: failed to render template", "template_slug", payload.TemplateSlug, "error", err)

		return "", false
	}

	return buf.String(), true
}

// templateDataFromMap builds a map[string]any for html/template rendering,
// converting snake_case map keys to PascalCase so all 22 template type
// variables (SiteName, UserName, ActionURL, DeviceInfo, Amount, Currency,
// TicketID, etc.) are resolved generically without a fixed struct.
func templateDataFromMap(siteName, slug string, m map[string]any) map[string]any {
	if m == nil {
		m = make(map[string]any)
	}

	if siteName == "" {
		siteName = brand.Get()
	}

	data := make(map[string]any, len(m)+1)
	data["SiteName"] = siteName

	trusted := trustedHTMLKeys(slug)

	for k, v := range m {
		val := pascalizeTemplateValue(v)
		// Convention: trusted keys carry pre-rendered HTML and are marked
		// template.HTML so html/template does not entity-escape the markup —
		// but only for the slugs whose producers are known to pass
		// non-user-input HTML (see trustedHTMLKeys). Every other key renders
		// escaped (XSS-safe by default).
		if trusted[k] {
			if s, ok := v.(string); ok {
				val = template.HTML(s)
			}
		}
		data[snakeToPascal(k)] = val
	}

	return data
}

// digestFallbackBody wraps the minimal digest items list in the shared
// branded shell for the fallback leg. inner is system-generated markup from
// the compiled item list — its titles are already escaped — so marking it
// template.HTML is safe.
func digestFallbackBody(inner, logoURL, logoDarkURL, siteURL, siteName string) string {
	base := strings.TrimRight(siteURL, "/")
	body, err := email.RenderBrandedShell(template.HTML(inner), email.ShellOptions{
		SiteName:    siteName,
		SiteURL:     siteURL,
		SupportURL:  base + "/contact",
		LogoURL:     logoURL,
		LogoDarkURL: logoDarkURL,
		Title:       "Your community digest",
		Badge:       "Digest",
	})
	if err != nil {
		return inner
	}

	return body
}

// trustedHTMLKeys returns the template_data keys that may carry pre-rendered
// HTML for a given template slug. The scope is deliberate: 'digest_content'
// is trusted only inside digest templates (system-generated markup), and
// 'content' only inside the newsletter campaign wrapper (admin-authored
// body sanitized at save with content.SanitizeHTML). Any other slug renders
// these keys escaped like all user data, so a future producer accidentally
// passing user input under a trusted name cannot inject markup.
func trustedHTMLKeys(slug string) map[string]bool {
	switch slug {
	case "newsletter":
		return map[string]bool{"content": true}
	case "daily_digest", "weekly_digest", "community_digest":
		return map[string]bool{"digest_content": true}
	default:
		return nil
	}
}

// pascalizeTemplateValue converts snake_case keys inside nested maps (and
// maps inside slices, e.g. the Items list used by digest templates) to
// PascalCase so {{range .Items}}{{.Title}}{{end}} resolves.
func pascalizeTemplateValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[snakeToPascal(k)] = pascalizeTemplateValue(val)
		}

		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = pascalizeTemplateValue(val)
		}

		return out
	case []map[string]any:
		out := make([]map[string]any, len(t))
		for i, val := range t {
			m := make(map[string]any, len(val))
			for k, item := range val {
				m[snakeToPascal(k)] = pascalizeTemplateValue(item)
			}
			out[i] = m
		}

		return out
	case *string:
		// Producers pass nullable *string fields (device names, submitter
		// emails) — unwrap so templates render the value, not a pointer
		// address; nil renders as an empty string.
		if t == nil {
			return ""
		}
		return *t
	default:
		return v
	}
}

// templateInitialisms are the whole-segment names that must stay fully
// uppercased to match the seeded templates' PascalCase variable names
// (site_url→SiteURL, transaction_id→TransactionID, ticket_id→TicketID).
// Naive title-casing produced SiteUrl/TransactionId — which rendered
// blank because html/template map lookup is exact-match.
var templateInitialisms = map[string]string{
	"url":  "URL",
	"id":   "ID",
	"ip":   "IP",
	"api":  "API",
	"html": "HTML",
	"sms":  "SMS",
	"uuid": "UUID",
}

// snakeToPascal converts a snake_case key (e.g. "user_name") to PascalCase
// (e.g. "UserName") so it matches Go template variable names ({{.UserName}}).
// Whole-segment initialisms map to their canonical casing (url→URL, id→ID).
func snakeToPascal(s string) string {
	parts := strings.Split(s, "_")
	for i, p := range parts {
		if p == "" {
			continue
		}
		if ini, ok := templateInitialisms[strings.ToLower(p)]; ok {
			parts[i] = ini
			continue
		}
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}

	return strings.Join(parts, "")
}

// HandleSearchIndexSync synchronizes an entity to the Meilisearch index.
func HandleSearchIndexSync(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:search:index_entity")

	if searchIndexer == nil {
		slog.Warn("task:search:index_entity: no search indexer registered, skipping")
		return nil
	}

	var payload struct {
		ContentID  string `json:"content_id"`
		EntityID   string `json:"entity_id"`
		EntityType string `json:"entity_type"`

		Operation string `json:"operation"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:search:index_entity: invalid payload", "error", err)
		return err
	}

	// Support both legacy content_id and new entity_id fields.
	entityIDStr := payload.EntityID
	if entityIDStr == "" {
		entityIDStr = payload.ContentID
	}

	if entityIDStr == "" {
		slog.Error("task:search:index_entity: missing entity_id")
		return errors.New("missing entity_id")
	}

	var entityID pgtype.UUID
	if err := entityID.Scan(entityIDStr); err != nil {
		slog.Error("task:search:index_entity: invalid entity_id", "value", entityIDStr, "error", err)
		return err
	}

	entityType := payload.EntityType
	if entityType == "" {
		entityType = entityTypeContent
	}

	handled := false
	var firstErr error

	// Handle delete operation. An unmapped entity_type is skipped with a
	// warning rather than written to a fallback index — silently targeting
	// a nonexistent index is how deleted content stayed searchable (the
	// old "contents" fallback was never a real index).
	if payload.Operation == "delete" {
		indexName := entityTypeIndexNames[entityType]
		if indexName != "" {
			handled = true
			firstErr = searchIndexer.DeleteDocument(ctx, indexName, entityID.Bytes)
		}
	} else if indexFn, ok := entityIndexers(searchIndexer)[entityType]; ok {
		handled = true
		firstErr = indexFn(ctx, entityID.Bytes)
	}

	// Entity-bound wiki pages inherit the backing row's slug, liveness,
	// discriminator, and host space. Most backing kinds are not searchable
	// entities themselves, so this fan-out is the trigger that keeps their
	// dependent wiki documents correct after promoter/admin lifecycle writes.
	if wikiBackingEntityTypes[entityType] {
		handled = true
		if err := resyncWikiPagesForEntity(ctx, searchIndexer, entityType, entityID); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	if !handled {
		slog.Warn("task:search:index_entity: unknown entity type, skipping", "entity_type", entityType, "operation", payload.Operation)
	}

	return firstErr
}

// wikiBackingEntityTypes are the seeded wiki_entity_kinds whose rows can own
// entity-bound wiki pages. They may or may not have a first-class public
// search index; either way a lifecycle mutation must fan out to dependent
// wiki pages because the wiki document denormalizes their canonical URL.
var wikiBackingEntityTypes = map[string]bool{
	"visa_route":   true,
	"organization": true,
	"bank":         true,
	"embassy":      true,
	"course":       true,
	"program":      true,
	"scholarship":  true,
}

// resyncWikiPagesForEntity resyncs every wiki page bound to one backing
// entity. IndexWikiPage reapplies the live-entity gate, so both update and
// delete operations converge here: live rows are corrected and dead rows are
// evicted. Individual page failures are aggregated into one retryable error.
func resyncWikiPagesForEntity(ctx context.Context, ix SearchIndexer, entityType string, entityID pgtype.UUID) error {
	if dbPool == nil {
		return fmt.Errorf("db pool not initialized")
	}

	ids, err := gen.New(dbPool.Writer).ListWikiPageIDsByEntity(ctx, gen.ListWikiPageIDsByEntityParams{
		EntityType: &entityType,
		EntityID:   entityID,
	})
	if err != nil {
		return fmt.Errorf("listing wiki pages for %s %s: %w", entityType, entityID.String(), err)
	}

	failed := 0
	var firstErr error
	for _, id := range ids {
		if err := ix.IndexWikiPage(ctx, id.Bytes); err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
		}
	}

	if firstErr != nil {
		return fmt.Errorf("resyncing %d/%d dependent wiki pages for %s %s: %w", failed, len(ids), entityType, entityID.String(), firstErr)
	}
	return nil
}

// entityTypeIndexNames maps an entity_type value to the search index name
// used for delete operations. Every entity type that enqueues a delete must
// be listed here — unmapped types are skipped (fail-visible, not silent).
var entityTypeIndexNames = map[string]string{
	entityTypeContent:           "posts",
	"forum_thread":              "forum_threads",
	entityTypeSpace:             "spaces",
	"user":                      "users",
	"tag":                       "tags",
	"directory_tag":             "tags",
	"academy_track":             "academy_tracks",
	"doc_page":                  "doc_pages",
	"organization":              "organizations",
	"language_test_requirement": "language_test_requirements",
	"pof_requirement":           "pof_requirements",
	"eca_guide":                 "eca_guides",
	"sop_sample":                "sop_samples",
	"credential_pathway":        "credential_pathways",
	"housing_guide":             "housing_guides",
	"wiki_page":                 "wiki_pages",
	"scholarship":               "scholarships",
}

// entityIndexers maps an entity_type to the matching index method on the
// given indexer. Built per call because searchIndexer is a package global
// registered at startup.
func entityIndexers(ix SearchIndexer) map[string]func(context.Context, [16]byte) error {
	return map[string]func(context.Context, [16]byte) error{
		entityTypeContent:           ix.IndexContent,
		"forum_thread":              ix.IndexForumThread,
		entityTypeSpace:             ix.IndexSpace,
		"user":                      ix.IndexUser,
		"tag":                       ix.IndexTag,
		"directory_tag":             ix.IndexDirectoryTag,
		"academy_track":             ix.IndexAcademyTrack,
		"doc_page":                  ix.IndexDocPage,
		"organization":              ix.IndexOrganization,
		"language_test_requirement": ix.IndexLanguageTestRequirement,
		"pof_requirement":           ix.IndexPofRequirement,
		"eca_guide":                 ix.IndexEcaGuide,
		"sop_sample":                ix.IndexSopSample,
		"credential_pathway":        ix.IndexCredentialPathway,
		"housing_guide":             ix.IndexHousingGuide,
		"wiki_page":                 ix.IndexWikiPage,
		"scholarship":               ix.IndexScholarship,
	}
}

// engagementReindexBatchSize is the max number of content documents re-indexed
// per cron tick. Tunable via the search.engagement_reindex_batch_size system
// setting (§13). A conservative default keeps each tick fast even on large
// platforms.
const engagementReindexBatchSize = 100

// engagementReindexCursorKey is the Valkey key holding the last-swept
// timestamp for the engagement-score re-index cron. The cursor advances
// monotonically so each tick only re-indexes content whose scores changed
// since the previous tick. Ref: conventions/valkey-keys-catalog.md
// (jc:search:engagement_reindex_cursor).
const engagementReindexCursorKey = "jc:search:engagement_reindex_cursor"

// HandleSearchReindexEngagementScores is the §13 batched engagement-score
// re-index cron. It runs every 5 minutes (see NewScheduler), reads a cursor
// from Valkey, finds content whose content_scores.last_scored_at is newer
// than the cursor, and re-indexes those documents so ?sort=top stays fresh
// without re-indexing on every engagement event. The cursor is advanced to
// the newest last_scored_at seen in the batch.
// // On the first run (no cursor), the cursor defaults to now-1h so only
// recently-scored content is indexed, avoiding a full re-index sweep.
// // Failures are logged but do not return an error — the next tick retries
// from the same cursor. A nil search indexer or DB pool is a no-op.
func HandleSearchReindexEngagementScores(ctx context.Context, _ *asynq.Task) error {
	slog.Info("task:search:reindex_engagement_scores")

	if searchIndexer == nil {
		slog.Warn("task:search:reindex_engagement_scores: no search indexer, skipping")
		return nil
	}

	queries, err := requireDB()
	if err != nil {
		slog.Warn("task:search:reindex_engagement_scores: no database, skipping", "error", err)
		return nil
	}

	// Read the cursor from Valkey. Default to now-1h on first run.
	cursor := time.Now().Add(-1 * time.Hour)

	if rdb != nil {
		if v, gErr := rdb.Get(ctx, engagementReindexCursorKey).Result(); gErr == nil && v != "" {
			if parsed, pErr := time.Parse(time.RFC3339Nano, v); pErr == nil {
				cursor = parsed
			}
		}
	}

	rows, err := queries.ListContentIDsScoredSince(ctx, gen.ListContentIDsScoredSinceParams{
		Cursor:    pgtype.Timestamptz{Time: cursor, Valid: true},
		BatchSize: engagementReindexBatchSize,
	})
	if err != nil {
		slog.Error("task:search:reindex_engagement_scores: query failed", "error", err)
		return err
	}

	if len(rows) == 0 {
		slog.Info("task:search:reindex_engagement_scores: no changes since cursor")
		return nil
	}

	reindexed := 0

	var newest time.Time

	for _, row := range rows {
		if iErr := searchIndexer.IndexContent(ctx, row.Bytes); iErr != nil {
			slog.Warn("task:search:reindex_engagement_scores: failed to re-index content", "content_id", row.String(), "error", iErr)
			continue
		}

		reindexed++
	}

	// Advance the cursor to the newest last_scored_at in this batch. We
	// don't have last_scored_at in the row, but since rows are ordered ASC,
	// the last row is the newest. Use time.Now() as a safe upper bound —
	// the next tick will pick up anything scored between now and the next
	// run. This avoids a second query to fetch last_scored_at.
	newest = time.Now()
	if rdb != nil {
		if sErr := rdb.Set(ctx, engagementReindexCursorKey, newest.Format(time.RFC3339Nano), 7*24*time.Hour).Err(); sErr != nil {
			slog.Warn("task:search:reindex_engagement_scores: failed to update cursor", "error", sErr)
		}
	}

	slog.Info("task:search:reindex_engagement_scores: completed", "reindexed", reindexed, "total", len(rows), "cursor", newest.Format(time.RFC3339Nano))

	return nil
}

// HandleSearchReindexAll runs a full bulk resync of every managed search
// index — the worker counterpart of `go run ./cmd/reindex`. Payload:
// {"purge": bool}. With purge=true all documents in the managed indexes are
// deleted first (schemas kept), so stale docs for rows the listing queries
// no longer return — drafts, private content, soft-deleted threads — are
// physically dropped instead of merely filtered at query time.
func HandleSearchReindexAll(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:search:reindex_all")

	if searchIndexer == nil {
		slog.Warn("task:search:reindex_all: no search indexer registered, skipping")
		return nil
	}

	var payload struct {
		Purge bool `json:"purge"`
	}
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		slog.Error("task:search:reindex_all: invalid payload", "error", err)
		return fmt.Errorf("invalid payload: %w", err)
	}

	if payload.Purge {
		if err := searchIndexer.PurgeAll(ctx); err != nil {
			slog.Error("task:search:reindex_all: purge failed", "error", err)
			return fmt.Errorf("purge: %w", err)
		}
	}

	summary, err := searchIndexer.ReindexAll(ctx)
	if err != nil {
		slog.Error("task:search:reindex_all: reindex failed", "error", err)
		return fmt.Errorf("reindex: %w", err)
	}

	summaryJSON, _ := json.Marshal(summary)
	slog.Info("task:search:reindex_all: completed", "purge", payload.Purge, "summary", string(summaryJSON))

	return nil
}

// HandleSearchReindexSpaceEntities resyncs every forum thread, content
// row, and wiki page inside one space. Both inherit space visibility (§05): a space going
// private, deleted, suspended, or back to public changes what its entities
// may expose in the index, so the owning paths enqueue this fan-out and the
// per-entity index gates decide upsert vs. delete. The ID listings
// intentionally include tombstoned rows so their documents are purged too.
func HandleSearchReindexSpaceEntities(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:search:reindex_space_entities")

	if searchIndexer == nil {
		slog.Warn("task:search:reindex_space_entities: no search indexer registered, skipping")
		return nil
	}
	if dbPool == nil {
		return fmt.Errorf("db pool not initialized")
	}

	// Two modes: {"space_id"} lists current entities (visibility/status
	// changes — the space row still exists), or {"thread_ids","content_ids","wiki_page_ids"}
	// resyncs explicit sets (space deletion — space_id is SET NULL by the
	// delete, so the caller must capture IDs beforehand).
	var payload struct {
		SpaceID     string   `json:"space_id"`
		ThreadIDs   []string `json:"thread_ids"`
		ContentIDs  []string `json:"content_ids"`
		WikiPageIDs []string `json:"wiki_page_ids"`
	}
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		slog.Error("task:search:reindex_space_entities: invalid payload", "error", err)
		return fmt.Errorf("invalid payload: %w", err)
	}

	parseIDs := func(raws []string, field string) ([]pgtype.UUID, error) {
		ids := make([]pgtype.UUID, 0, len(raws))
		for _, raw := range raws {
			var id pgtype.UUID
			if err := id.Scan(raw); err != nil || !id.Valid {
				return nil, fmt.Errorf("invalid %s: %q", field, raw)
			}
			ids = append(ids, id)
		}
		return ids, nil
	}

	var threadIDs, contentIDs, wikiPageIDs []pgtype.UUID
	if len(payload.ThreadIDs) > 0 || len(payload.ContentIDs) > 0 || len(payload.WikiPageIDs) > 0 {
		var err error
		threadIDs, err = parseIDs(payload.ThreadIDs, "thread_id")
		if err != nil {
			slog.Error("task:search:reindex_space_entities", "error", err)
			return err
		}
		contentIDs, err = parseIDs(payload.ContentIDs, "content_id")
		if err != nil {
			slog.Error("task:search:reindex_space_entities", "error", err)
			return err
		}
		wikiPageIDs, err = parseIDs(payload.WikiPageIDs, "wiki_page_id")
		if err != nil {
			slog.Error("task:search:reindex_space_entities", "error", err)
			return err
		}
	} else {
		var spaceID pgtype.UUID
		if err := spaceID.Scan(payload.SpaceID); err != nil || !spaceID.Valid {
			slog.Error("task:search:reindex_space_entities: invalid space_id", "space_id", payload.SpaceID)
			return fmt.Errorf("invalid space_id: %q", payload.SpaceID)
		}

		q := gen.New(dbPool.Writer)
		var err error
		threadIDs, err = q.ListForumThreadIDsBySpace(ctx, spaceID)
		if err != nil {
			return fmt.Errorf("listing space threads: %w", err)
		}
		contentIDs, err = q.ListContentIDsBySpace(ctx, spaceID)
		if err != nil {
			return fmt.Errorf("listing space content: %w", err)
		}
		wikiPageIDs, err = q.ListWikiPageIDsBySpace(ctx, spaceID)
		if err != nil {
			return fmt.Errorf("listing space wiki pages: %w", err)
		}
	}

	resynced, failed := 0, 0
	var firstErr error
	sync := func(kind string, id pgtype.UUID, index func(context.Context, [16]byte) error) {
		if err := index(ctx, id.Bytes); err != nil {
			slog.Error("task:search:reindex_space_entities: entity resync failed",
				"space_id", payload.SpaceID, kind+"_id", id.String(), "error", err)
			failed++
			if firstErr == nil {
				firstErr = err
			}
			return
		}
		resynced++
	}

	for _, id := range threadIDs {
		sync("thread", id, searchIndexer.IndexForumThread)
	}
	for _, id := range contentIDs {
		sync("content", id, searchIndexer.IndexContent)
	}
	for _, id := range wikiPageIDs {
		sync("wiki_page", id, searchIndexer.IndexWikiPage)
	}

	slog.Info("task:search:reindex_space_entities: completed",
		"space_id", payload.SpaceID,
		"threads", len(threadIDs), "contents", len(contentIDs), "wiki_pages", len(wikiPageIDs),
		"resynced", resynced, "failed", failed)

	if firstErr != nil {
		return fmt.Errorf("resyncing %d/%d entities: %w", failed, len(threadIDs)+len(contentIDs)+len(wikiPageIDs), firstErr)
	}
	return nil
}

// HandleImageProcessing processes uploaded images through imgproxy for resizing and optimization.
func HandleImageProcessing(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:content:process_image")

	if imageProcessor == nil {
		slog.Warn("task:content:process_image: no image processor registered, skipping")
		return nil
	}

	var payload struct {
		MediaID string `json:"media_id"`

		Operation string `json:"operation"` // "resize", "optimize", "thumbnail"
		Width     int    `json:"width"`
		Height    int    `json:"height"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:content:process_image: invalid payload", "error", err)
		return err
	}

	if payload.MediaID == "" {
		slog.Error("task:content:process_image: missing media_id in payload")
		return errors.New("missing media_id")
	}

	if err := imageProcessor.ProcessImage(ctx, payload.MediaID, payload.Operation, payload.Width, payload.Height); err != nil {
		slog.Error("task:content:process_image: failed", "media_id", payload.MediaID, "operation", payload.Operation, "error", err)
		return err
	}

	slog.Info("task:content:process_image: completed", "media_id", payload.MediaID, "operation", payload.Operation, "width", payload.Width, "height", payload.Height)

	return nil
}

// HandleAITaskProcessing executes an AI task through the configured provider.
func HandleAITaskProcessing(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:ai:process_task")

	return procTask(ctx, t, "ai:process_task", aiProcessor != nil, nil,
		func(ctx context.Context, _ []pgtype.UUID, p map[string]string) error {
			if err := aiProcessor.ProcessAITask(ctx, p["task_type"], p["prompt"], p["model_id"], p["request_id"]); err != nil {
				slog.Error("task:ai:process_task: failed", "task_type", p["task_type"], "request_id", p["request_id"], "error", err)
				return err
			}

			slog.Info("task:ai:process_task: processed", "task_type", p["task_type"], "model_id", p["model_id"], "request_id", p["request_id"])

			return nil
		})
}

// HandleDocsGeneratePage generates a docs page via AI in the background
// (TASK-004). Fire-and-forget: the AI handler enqueues this task and returns
// 202 Accepted immediately; the worker calls the registered DocsPageGenerator
// to dispatch the AI request and persist the result.
func HandleDocsGeneratePage(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:docs:generate_page")

	if docsPageGenerator == nil {
		slog.Warn("task:docs:generate_page: no docs page generator registered, skipping")
		return nil
	}

	var payload struct {
		Prompt string `json:"prompt"`
		Title  string `json:"title"`
		Slug   string `json:"slug"`
		UserID string `json:"user_id"`

		Audience        string   `json:"audience"`
		RelatedFeatures []string `json:"related_features"`
		DocCategory     string   `json:"doc_category"`
		DocSubcategory  string   `json:"doc_subcategory"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:docs:generate_page: invalid payload", "error", err)
		return err
	}

	if payload.Title == "" {
		return errors.New("task:docs:generate_page: title is required")
	}

	if err := docsPageGenerator.GenerateDocsPage(ctx, GenerateDocsPageRequest{
		Prompt:          payload.Prompt,
		Title:           payload.Title,
		Slug:            payload.Slug,
		Audience:        payload.Audience,
		RelatedFeatures: payload.RelatedFeatures,
		DocCategory:     payload.DocCategory,
		DocSubcategory:  payload.DocSubcategory,
		UserID:          payload.UserID,
	}); err != nil {
		slog.Error("task:docs:generate_page: failed", "error", err, "audience", payload.Audience)
		return err
	}

	slog.Info("task:docs:generate_page: completed", "user_id", payload.UserID, "audience", payload.Audience)

	return nil
}

// HandleFormFireSubmissionTriggers fires the triggers configured on a form
// after a submission is created. The customfields service implements the
// actual dispatch logic (assign_user_group / send_email / send_webhook /
// create_ticket / notify_admin); this handler just parses the payload and
// delegates.
// // Ref: japaconnect-engineering/sections/06-custom-field-builder-form-builder.md.
func HandleFormFireSubmissionTriggers(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:form:fire_submission_triggers")

	if formTriggerProcessor == nil {
		slog.Warn("task:form:fire_submission_triggers: no processor registered, skipping")
		return nil
	}

	var payload struct {
		SubmissionID string `json:"submission_id"`

		FormID      string `json:"form_id"`
		UserID      string `json:"user_id"` // empty for anonymous submissions
		FieldValues []byte `json:"field_values"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:form:fire_submission_triggers: invalid payload", "error", err)
		return err
	}

	if payload.SubmissionID == "" || payload.FormID == "" {
		return errors.New("task:form:fire_submission_triggers: submission_id and form_id are required")
	}

	var submissionID, formID pgtype.UUID
	if err := submissionID.Scan(payload.SubmissionID); err != nil {
		return fmt.Errorf("task:form:fire_submission_triggers: invalid submission_id: %w", err)
	}

	if err := formID.Scan(payload.FormID); err != nil {
		return fmt.Errorf("task:form:fire_submission_triggers: invalid form_id: %w", err)
	}

	var submitterUserID *pgtype.UUID

	if payload.UserID != "" {
		var uid pgtype.UUID
		if err := uid.Scan(payload.UserID); err == nil {
			submitterUserID = &uid
		}
	}

	if err := formTriggerProcessor.FireSubmissionTriggers(ctx, submissionID, formID, submitterUserID, payload.FieldValues); err != nil {
		slog.Error("task:form:fire_submission_triggers: failed", "submission_id", payload.SubmissionID, "error", err)
		return err
	}

	slog.Info("task:form:fire_submission_triggers: completed", "submission_id", payload.SubmissionID)

	return nil
}

// engagementIncrements maps each supported engagement type to its atomic
// content_scores increment. Each event touches only its own column, so
// concurrent UPDATEs never interfere (Section 32, Guide §21).
var engagementIncrements = map[string]func(q *gen.Queries, ctx context.Context, delta int32, contentID pgtype.UUID) error{
	"view": func(q *gen.Queries, ctx context.Context, delta int32, contentID pgtype.UUID) error {
		return q.IncrementScoreView(ctx, gen.IncrementScoreViewParams{Delta: delta, ContentID: contentID})
	},
	"comment": func(q *gen.Queries, ctx context.Context, delta int32, contentID pgtype.UUID) error {
		return q.IncrementScoreComment(ctx, gen.IncrementScoreCommentParams{Delta: delta, ContentID: contentID})
	},
	"vote": func(q *gen.Queries, ctx context.Context, delta int32, contentID pgtype.UUID) error {
		// Recomputes from the live vote tables — delta intentionally unused.
		return q.IncrementScoreVote(ctx, contentID)
	},
	"reaction": func(q *gen.Queries, ctx context.Context, delta int32, contentID pgtype.UUID) error {
		// Recomputes from the live reactions table — delta intentionally
		// unused so the denormalized counter can never drift.
		return q.IncrementScoreReaction(ctx, contentID)
	},
	"bookmark": func(q *gen.Queries, ctx context.Context, delta int32, contentID pgtype.UUID) error {
		return q.IncrementScoreBookmark(ctx, gen.IncrementScoreBookmarkParams{Delta: delta, ContentID: contentID})
	},
}

// HandleEngagementCountUpdate recalculates engagement counts for a content entity.
func HandleEngagementCountUpdate(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:content:update_engagement")

	queries, err := requireDB()
	if err != nil {
		slog.Warn("task:content:update_engagement: no database, skipping", "error", err)
		return nil
	}

	var payload struct {
		EntityType     string `json:"entity_type"`
		EntityID       string `json:"entity_id"`
		EngagementType string `json:"engagement_type"` // "view", "comment", "vote", "share", "bookmark"
		Delta          int    `json:"delta"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:content:update_engagement: invalid payload", "error", err)
		return err
	}

	if payload.EntityType != entityTypeContent {
		slog.Info("task:content:update_engagement: non-content entity, skipping", "entity_type", payload.EntityType)
		return nil
	}

	entityID, err := scanUUID(payload.EntityID)
	if err != nil {
		return fmt.Errorf("task:content:update_engagement: %w", err)
	}

	// Ensure a content_scores row exists before incrementing. Without this,
	// content published before the score-row-on-publish fix (or via paths that
	// bypass UpdateContentStatus) would be silently skipped, leaving
	// vote_score/bookmark_count stuck at 0. Idempotent (ON CONFLICT DO NOTHING).
	if err := queries.EnsureContentScore(ctx, entityID); err != nil {
		slog.Error("task:content:update_engagement: failed to ensure content_scores row", "content_id", payload.EntityID, "error", err)
		return err
	}

	// Atomically increment the relevant column. This avoids the read-modify-
	// write race condition where concurrent engagement events (vote, comment,
	// bookmark, view arriving simultaneously) each read the same baseline,
	// add their delta, and write the full row back — overwriting each other's
	// deltas. Each event touches only its own column, so concurrent UPDATEs
	// never interfere. Ref: Section 32, Guide §21.
	// #nosec G115 // value bounded by caller
	delta := int32(payload.Delta)

	increment, ok := engagementIncrements[payload.EngagementType]
	if !ok {
		slog.Warn("task:content:update_engagement: unknown engagement type", "engagement_type", payload.EngagementType)
		return nil
	}

	if err := increment(queries, ctx, delta, entityID); err != nil {
		slog.Error("task:content:update_engagement: failed to increment "+payload.EngagementType, "content_id", payload.EntityID, "error", err)
		return err
	}

	slog.Info("task:content:update_engagement: score updated", "content_id", payload.EntityID, "engagement_type", payload.EngagementType, "delta", payload.Delta)

	return nil
}

// HandleModerationScan runs content through the spam and moderation pipeline.
func HandleModerationScan(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:content:scan_moderation")

	if moderationProcessor == nil {
		slog.Warn("task:content:scan_moderation: no moderation processor registered, skipping")
		return nil
	}

	var payload struct {
		EntityType string `json:"entity_type"`
		EntityID   string `json:"entity_id"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:content:scan_moderation: invalid payload", "error", err)
		return err
	}

	if err := moderationProcessor.ScanContent(ctx, payload.EntityType, payload.EntityID); err != nil {
		slog.Error("task:content:scan_moderation: scan failed", "entity_type", payload.EntityType, "entity_id", payload.EntityID, "error", err)
		return err
	}

	slog.Info("task:content:scan_moderation: scanned", "entity_type", payload.EntityType, "entity_id", payload.EntityID)

	return nil
}

var errInvalidScheduledReview = errors.New("scheduled review is incomplete or invalid")

// validateScheduledReviewPublishable re-checks the §14 structured contract at
// the moment a scheduled review goes live. Product/provider links can change
// after scheduling, so schedule-time validation alone is insufficient. This
// mirrors content.validateReviewFieldValues without importing internal/content
// (content already imports worker for enqueue hooks).
func validateScheduledReviewPublishable(ctx context.Context, q *gen.Queries, contentID pgtype.UUID) error {
	row, err := q.GetContentByID(ctx, contentID)
	if err != nil || row.ContentType != "review" {
		return nil
	}
	var fv map[string]any
	if json.Unmarshal(row.FieldValues, &fv) != nil || fv == nil {
		return errInvalidScheduledReview
	}
	productText, _ := fv["product_id"].(string)
	var productID pgtype.UUID
	if productID.Scan(strings.TrimSpace(productText)) != nil || !productID.Valid {
		return errInvalidScheduledReview
	}
	product, err := q.GetProductByID(ctx, productID)
	if err != nil {
		return errInvalidScheduledReview
	}
	if typeSlug, _ := fv["product_type_slug"].(string); strings.TrimSpace(typeSlug) != "" && product.TypeSlug != strings.TrimSpace(typeSlug) {
		return errInvalidScheduledReview
	}
	rating, _ := fv["rating"].(float64)
	if rating != float64(int(rating)) || rating < 1 || rating > 5 {
		return errInvalidScheduledReview
	}
	providers, _ := fv["providers"].([]any)
	if len(providers) == 0 {
		return errInvalidScheduledReview
	}
	seen := map[string]bool{}
	for _, item := range providers {
		obj, ok := item.(map[string]any)
		if !ok {
			return errInvalidScheduledReview
		}
		providerText, _ := obj["provider_id"].(string)
		var providerID pgtype.UUID
		if providerID.Scan(strings.TrimSpace(providerText)) != nil || seen[providerText] {
			return errInvalidScheduledReview
		}
		seen[providerText] = true
		if _, err := q.GetProductProviderClickTarget(ctx, gen.GetProductProviderClickTargetParams{Slug: product.Slug, ProviderID: providerID}); err != nil {
			return errInvalidScheduledReview
		}
	}
	return nil
}

// publishScheduledRow flips one due scheduled row after revalidating any
// review structured contract. Invalid reviews stay scheduled rather than
// going live with broken product/provider CTAs.
func publishScheduledRow(ctx context.Context, contentID pgtype.UUID) (int64, error) {
	q := gen.New(dbPool.Writer)
	if err := validateScheduledReviewPublishable(ctx, q, contentID); err != nil {
		return 0, err
	}
	return q.PublishScheduledContent(ctx, contentID)
}

// HandleScheduledPublish publishes content that has reached its scheduled publish time.
func HandleScheduledPublish(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:content:publish_scheduled")

	if dbPool == nil {
		slog.Warn("task:content:publish_scheduled: no database, skipping")
		return nil
	}

	var payload struct {
		ContentID string `json:"content_id"`
	}

	if err := parsePayloadOrSkip(t, &payload); err != nil {
		slog.Error("task:content:publish_scheduled: invalid payload", "error", err)
		return err
	}

	contentID, err := scanUUID(payload.ContentID)
	if err != nil {
		return fmt.Errorf("task:content:publish_scheduled: %w", err)
	}

	// Re-validate: only publish if still scheduled and publish_at has passed.
	// Prevents force-publishing canceled or already-published content.
	rowsAffected, err := publishScheduledRow(ctx, contentID)
	if err != nil {
		slog.Error("task:content:publish_scheduled: failed to publish", "content_id", payload.ContentID, "error", err)
		return err
	}

	if rowsAffected == 0 {
		slog.Info("task:content:publish_scheduled: content no longer scheduled or publish_at not reached", "content_id", payload.ContentID)
		return nil
	}

	slog.Info("task:content:publish_scheduled: content published", "content_id", payload.ContentID)

	// §30/§43: this path bypasses content.Service's seo_indexable
	// derivation (raw PublishScheduledContent) — re-derive for comparison
	// rows. Status stays 'published'; the CASE in the query preserves the
	// published_at stamp PublishScheduledContent just set.
	rederiveComparisonSeoIndexable(ctx, contentID, "task:content:publish_scheduled")
	rederiveProseSeoIndexable(ctx, contentID, "task:content:publish_scheduled")

	runScheduledPublishSideEffects(ctx, contentID, "task:content:publish_scheduled")

	return nil
}

func syncScheduledProductReviewStats(ctx context.Context, contentID pgtype.UUID) {
	row, err := gen.New(dbPool.Writer).GetContentByID(ctx, contentID)
	if err != nil || row.ContentType != "review" {
		return
	}
	var fv map[string]any
	if err := json.Unmarshal(row.FieldValues, &fv); err != nil {
		return
	}
	text, _ := fv["product_id"].(string)
	var productID pgtype.UUID
	if productID.Scan(text) != nil {
		return
	}
	EnqueueProductReviewStats(ctx, productID)
}

// runScheduledPublishSideEffects runs the post-publish effect set shared by
// the per-item scheduled-publish task and the periodic sweep: both publish
// via raw PublishScheduledContent, bypassing every content.Service hook, so
// the effects must be replayed here or a sweep-published row would go live
// without a score row, /thread anchor, fan-out, search index, or PDS record.
// Effects are fire-and-forget — individual failures are logged, not fatal.
func runScheduledPublishSideEffects(ctx context.Context, contentID pgtype.UUID, logPrefix string) {
	syncScheduledProductReviewStats(ctx, contentID)

	// Ensure a content_scores row exists so the published content is not
	// excluded from INNER JOIN feed queries (explore/top/rising/space/profile).
	// Ref: Section 32, Guide §21.
	if err := gen.New(dbPool.Writer).EnsureContentScore(ctx, contentID); err != nil {
		slog.Warn(logPrefix+": failed to ensure content_scores row", "content_id", contentID.String(), "error", err)
	}

	// Unified-discussion spec: scheduled publishes mint the canonical
	// /thread page like every other publish path — this worker updates
	// status via raw gen, so content.Service's mint hook never sees it.
	if threadAnchorMinter != nil {
		if err := threadAnchorMinter(ctx, contentID); err != nil {
			slog.Warn(logPrefix+": thread anchor mint failed", "content_id", contentID.String(), "error", err)
		}
	}

	scheduleScheduledPublishFanOut(ctx, contentID, contentID.String())
	scheduleScholarshipSyncFromGuide(ctx, contentID, contentID.String())

	// Scheduled content is excluded from the search index while
	// status='scheduled' — re-index now that it has been published so the
	// post becomes searchable. Fire-and-forget; failure is logged.
	EnqueueSearchIndexSync(ctx, entityTypeContent, contentID)

	// §127 A2: this path bypasses content.Service.UpdateContentStatus
	// (raw PublishScheduledContent), so the mini-PDS projection must be
	// emitted here — otherwise a scheduled post goes live without ever
	// reaching the author's repo (the schedule transition had already
	// tombstoned any prior record). The task re-checks eligibility at
	// write time, so ineligible rows cost only a skipped task.
	EnqueueAtprotoPublishContent(ctx, contentID)
}

// rederiveComparisonSeoIndexable recomputes the stored seo_indexable flag
// on a just-published comparison row (§30/§43): detailed depth + published +
// public + body words >= seo.sitemap.comparison_min_words. The scheduled-
// publish paths (per-item task and periodic sweep) flip status via raw
// PublishScheduledContent, bypassing content.Service.UpdateContentStatus's
// derivation — this restores the invariant. No-op for non-comparison rows.
// Reads go off Writer — a replica can lag the just-committed flip and hand
// back a stale status, writing a wrong durable flag.

// rederiveProseSeoIndexable mirrors rederiveComparisonSeoIndexable for the
// prose types the §43 word-count derivation governs. Rows born scheduled
// derive false at create (status != published); when this raw publish path
// flips them live, the substantial ones must promote — otherwise a
// perfectly good guide stays out of the index until its first edit.
// Manual overrides are respected exactly like the service write paths.
func rederiveProseSeoIndexable(ctx context.Context, contentID pgtype.UUID, logPrefix string) {
	row, rerr := gen.New(dbPool.Writer).GetContentByID(ctx, contentID)
	if rerr != nil || row.ContentType == "comparison" || !seoderive.DerivableContentType(row.ContentType) {
		return
	}
	if seoderive.ManualLocked(row.FieldValues) {
		return
	}

	lookup := func(key string, def int) int { return def }
	if appSettings != nil {
		lookup = func(key string, def int) int { return appSettings.GetIntOr(ctx, key, def) }
	}
	indexable := seoderive.ProseIndexable(row.Status, row.Visibility, row.Body,
		seoderive.MinWordsForType(lookup, row.ContentType))
	if indexable == row.SeoIndexable {
		return
	}
	if _, werr := gen.New(dbPool.Writer).UpdateContentStatus(ctx, gen.UpdateContentStatusParams{
		Status:       row.Status,
		SeoIndexable: &indexable,
		ID:           contentID,
	}); werr != nil {
		slog.Warn(logPrefix+": prose seo_indexable derive failed",
			"content_id", contentID.String(), "error", werr)
	}
}

func rederiveComparisonSeoIndexable(ctx context.Context, contentID pgtype.UUID, logPrefix string) {
	row, rerr := gen.New(dbPool.Writer).GetContentByID(ctx, contentID)
	if rerr != nil || row.ContentType != "comparison" {
		return
	}

	// No metadata row means the comparison is not JCE-registered (legacy
	// wizard comparisons carry no depth) — leave its editorial flag alone.
	meta, merr := gen.New(dbPool.Writer).GetComparisonContentMetadata(ctx, contentID)
	if merr != nil {
		return
	}

	minWords := bots.DefaultSitemapQualityConfig().ComparisonMinWords
	if appSettings != nil {
		minWords = appSettings.GetIntOr(ctx, "seo.sitemap.comparison_min_words", minWords)
	}

	indexable := bots.ComparisonSeoIndexable(
		meta.Depth, row.Status, row.Visibility, len(strings.Fields(row.Body)), minWords)
	if _, werr := gen.New(dbPool.Writer).UpdateContentStatus(ctx, gen.UpdateContentStatusParams{
		Status:       row.Status,
		SeoIndexable: &indexable,
		ID:           contentID,
	}); werr != nil {
		slog.Warn(logPrefix+": seo_indexable derive failed",
			"content_id", contentID.String(), "error", werr)
	}
}

// scheduleScheduledPublishFanOut enqueues feed fan-out for a newly
// published scheduled content (BL-005). Per Section 32, fan-out fires to
// author followers + each assigned space (content_spaces) + bubble to
// parent spaces, then regenerates the RSS feeds (RSS-013).
func scheduleScheduledPublishFanOut(ctx context.Context, contentID pgtype.UUID, contentIDStr string) {
	// Fetch the content to get author_id, space_id and content_type for the
	// fan-out. Read off Writer — the publish commit above this call can
	// outpace the replica, and a lagged miss would silently drop fan-out
	// for a just-published row.
	published, err := gen.New(dbPool.Writer).GetContentByID(ctx,
		contentID,
	)
	if err != nil {
		slog.Warn("task:content:publish_scheduled: failed to fetch published content for fan-out", "content_id", contentIDStr, "error", err)
		return
	}

	// 1. Always fan out to the author's followers.
	scheduleFanOutTask(taskEnqueuer, contentID, published.AuthorID, pgtype.UUID{}, published.ContentType, "followers")

	// 2. Fan out to each assigned space via content_spaces (Section 14).
	// Falls back to the primary contents.space_id if no content_spaces rows.
	spaceIDs := []pgtype.UUID{}

	if rows, err := gen.New(dbPool.Writer).GetContentSpaces(ctx, contentID); err == nil {
		for _, r := range rows {
			spaceIDs = append(spaceIDs, r.SpaceID)
		}
	} else {
		slog.Warn("task:content:publish_scheduled: failed to fetch content_spaces, using primary space_id", "content_id", contentIDStr, "error", err)
	}

	if len(spaceIDs) == 0 && published.SpaceID.Valid {
		spaceIDs = append(spaceIDs, published.SpaceID)
	}

	// ADR-134: the scheduled publish path bypasses content.Service (it uses
	// PublishScheduledContent's conditional UPDATE), so the edge purge must
	// fire here or the detail page stays stale at the CDN until TTL.
	cdn.PurgeContentDetail(ctx, contentIDStr, published.ContentType, published.Slug)

	// 3. Enqueue a "space" task and a "bubble" task per assigned space.
	for _, sid := range spaceIDs {
		scheduleFanOutTask(taskEnqueuer, contentID, published.AuthorID, sid, published.ContentType, fanOutSpace)
		scheduleFanOutTask(taskEnqueuer, contentID, published.AuthorID, sid, published.ContentType, "bubble")
	}

	// RSS-013: regenerate RSS feeds so the newly published scheduled content
	// appears without waiting for the hourly cron. Fire-and-forget.
	scheduleRSSRegenerate(taskEnqueuer)
}

// HandleLinkPreviewFetch fetches and stores OpenGraph metadata for a URL.
func HandleLinkPreviewFetch(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:content:fetch_link_preview")

	if linkPreviewProcessor == nil {
		slog.Warn("task:content:fetch_link_preview: no link preview processor registered, skipping")
		return nil
	}

	var payload struct {
		URL     string `json:"url"`
		BlockID string `json:"block_id"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:content:fetch_link_preview: invalid payload", "error", err)
		return err
	}

	if payload.URL == "" {
		slog.Error("task:content:fetch_link_preview: missing url in payload")
		return errors.New("missing url")
	}

	if err := linkPreviewProcessor.FetchAndStore(ctx, payload.URL, payload.BlockID); err != nil {
		slog.Error("task:content:fetch_link_preview: failed", "url", payload.URL, "error", err)
		return err
	}

	slog.Info("task:content:fetch_link_preview: fetched", "url", payload.URL, "block_id", payload.BlockID)

	return nil
}

// HandleLanguagePackAITranslate translates a language pack using AI.
func HandleLanguagePackAITranslate(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:i18n:translate_language_pack")

	if aiTranslateProcessor == nil {
		slog.Warn("task:i18n:translate_language_pack: no ai translate processor registered, skipping")
		return nil
	}

	var payload struct {
		PackID     string `json:"pack_id"`
		SourceLang string `json:"source_lang"`
		TargetLang string `json:"target_lang"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:i18n:translate_language_pack: invalid payload", "error", err)
		return err
	}

	if err := aiTranslateProcessor.TranslatePack(ctx, payload.PackID, payload.SourceLang, payload.TargetLang); err != nil {
		slog.Error("task:i18n:translate_language_pack: translation failed", "pack_id", payload.PackID, "error", err)
		return err
	}

	slog.Info("task:i18n:translate_language_pack: translation queued", "pack_id", payload.PackID, "source", payload.SourceLang, "target", payload.TargetLang)

	return nil
}

// HandleMediaScan scans uploaded media for viruses and validates file integrity.
func HandleMediaScan(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:content:scan_media")

	if mediaScanProcessor == nil {
		slog.Warn("task:content:scan_media: no media scan processor registered, skipping")
		return nil
	}

	var payload struct {
		MediaID string `json:"media_id"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:content:scan_media: invalid payload", "error", err)
		return err
	}

	if payload.MediaID == "" {
		slog.Error("task:content:scan_media: missing media_id in payload")
		return errors.New("missing media_id")
	}

	return mediaScanProcessor.ProcessMediaScan(ctx, payload.MediaID)
}

// HandleMediaCleanupDeleted is the media:cleanup_deleted sweep — removes
// storage objects and hard-deletes soft-deleted media rows older than
// media.deleted_retention_days (default 30). Soft-deleted rows keep their
// objects for the retention window so restores stay possible; after that
// both are purged (Rule 11 approved hard-delete path).
func HandleMediaCleanupDeleted(ctx context.Context, _ *asynq.Task) error {
	slog.Info("task:media:cleanup_deleted")

	if mediaCleaner == nil {
		slog.Warn("task:media:cleanup_deleted: no media cleaner registered, skipping")
		return nil
	}

	retentionDays := 30
	if appSettings != nil {
		retentionDays = appSettings.GetIntOr(ctx, "media.deleted_retention_days", 30)
	}

	purged, err := mediaCleaner.PurgeDeletedMedia(ctx, retentionDays, 500)
	if err != nil {
		slog.Error("task:media:cleanup_deleted: failed", "error", err)
		return err
	}

	slog.Info("task:media:cleanup_deleted: complete", "purged", purged, "retention_days", retentionDays)

	return nil
}

// HandleMediaReconcileMissing is the media:reconcile_missing sweep —
// stats each media row's storage object and sets/clears missing_at to
// match reality (m000924). Covers rows whose objects went missing before
// the flag existed and abandoned two-step uploads whose PUT never landed;
// loops until the table is exhausted (bounded batches — an S3 deployment
// pays a HEAD request per row).
func HandleMediaReconcileMissing(ctx context.Context, _ *asynq.Task) error {
	slog.Info("task:media:reconcile_missing")

	if mediaCleaner == nil {
		slog.Warn("task:media:reconcile_missing: no media cleaner registered, skipping")
		return nil
	}

	totalChecked, totalMarked, totalCleared := 0, 0, 0

	for {
		checked, marked, cleared, exhausted, err := mediaCleaner.ReconcileMissingObjects(ctx, 5000)
		if err != nil {
			slog.Error("task:media:reconcile_missing: failed", "error", err)
			return err
		}

		totalChecked += checked
		totalMarked += marked
		totalCleared += cleared

		if exhausted {
			break
		}
	}

	slog.Info("task:media:reconcile_missing: complete",
		"checked", totalChecked, "marked", totalMarked, "cleared", totalCleared)

	return nil
}

// defaultScore returns a valid pgtype.Numeric with value 0, suitable for
// feed inserts where the score column is NOT NULL with DEFAULT 0. An
// uninitialized pgtype.Numeric{} sends SQL NULL which violates the constraint.
func defaultScore() pgtype.Numeric {
	return pgtype.Numeric{Int: big.NewInt(0), Exp: 0, Valid: true}
}

// HandleContentFanOutToFeeds fans out a published content item to all relevant user feeds.
func HandleContentFanOutToFeeds(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:content:fan_out_to_feeds")

	queries, err := requireDB()
	if err != nil {
		slog.Warn("task:content:fan_out_to_feeds: no database, skipping", "error", err)
		return nil
	}

	var payload struct {
		ContentID string `json:"content_id"`

		AuthorID    string `json:"author_id"`
		SpaceID     string `json:"space_id"`
		ContentType string `json:"content_type"`
		FanOutType  string `json:"fan_out_type"` // "followers", "space", "bubble"
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:content:fan_out_to_feeds: invalid payload", "error", err)
		return err
	}

	contentID, err := scanUUID(payload.ContentID)
	if err != nil {
		return fmt.Errorf("task:content:fan_out_to_feeds: %w", err)
	}

	// authorID is optional — only required for "followers" fan-out. For
	// "space" and "bubble" tasks it may be empty (zero UUID).
	authorID, err := scanOptionalUUID(payload.AuthorID)
	if err != nil {
		return fmt.Errorf("task:content:fan_out_to_feeds: %w", err)
	}

	// spaceID is optional — only required for "space" and "bubble" fan-out.
	spaceID, err := scanOptionalUUID(payload.SpaceID)
	if err != nil {
		return fmt.Errorf("task:content:fan_out_to_feeds: %w", err)
	}

	// Hot-reloadable fan-out threshold (feed.fanout_threshold). Falls back to
	// 5000 when unset or when settings are not injected. See AUDIT-BE-009.
	maxFanOut := 5000
	if appSettings != nil {
		maxFanOut = appSettings.GetIntOr(ctx, "feed.fanout_threshold", 5000)
	}

	// Push-time relevance snapshot for feeds.score — one lookup per task,
	// shared by every recipient row. Falls back to 0 on lookup failure.
	pushScore := defaultScore()
	if s, serr := queries.GetFeedPushScore(ctx, contentID); serr != nil {
		slog.Warn("task:content:fan_out_to_feeds: push score lookup failed, using 0", "content_id", payload.ContentID, "error", serr)
	} else if s.Valid {
		pushScore = s
	}

	switch payload.FanOutType {
	case "followers":
		if !authorID.Valid {
			slog.Warn("task:content:fan_out_to_feeds: followers fan-out requires author_id", "content_id", payload.ContentID)
			return nil
		}

		return fanOutToFollowers(ctx, queries, contentID, authorID, spaceID, payload.ContentType, maxFanOut, pushScore)

	case fanOutSpace:
		if !spaceID.Valid {
			slog.Warn("task:content:fan_out_to_feeds: space fan-out requires space_id", "content_id", payload.ContentID)
			return nil
		}

		return fanOutToSpace(ctx, queries, contentID, spaceID, payload.ContentType, payload.SpaceID, payload.ContentID, maxFanOut, pushScore)

	case "bubble":
		return fanOutToBubble(ctx, queries, contentID, spaceID, payload.ContentType, payload.ContentID, maxFanOut, pushScore)
	}

	return nil
}

// fanOutToFollowers writes a feed row for each follower of the author, up to
// the feed.follower_fanout_cap (default 1000) — the fetch limit and the cap
// now come from the same setting so admins can actually tune reach
// (ALG-009). The author is skipped.
func fanOutToFollowers(ctx context.Context, queries *gen.Queries, contentID, authorID, spaceID pgtype.UUID, contentType string, maxFanOut int, score pgtype.Numeric) error {
	followerCap := 1000
	if appSettings != nil {
		followerCap = appSettings.GetIntOr(ctx, "feed.follower_fanout_cap", 1000)
	}

	if followerCap <= 0 {
		followerCap = 1000
	}

	followers, err := queries.GetFollowersByEntity(ctx, gen.GetFollowersByEntityParams{
		EntityType: "user",
		EntityID:   authorID,
		PageOffset: 0,
		PageLimit:  int32(followerCap), // #nosec G115
	})
	if err != nil {
		slog.Error("task:content:fan_out_to_feeds: failed to get followers", "author_id", authorID, "error", err)

		return err
	}

	fedCount := 0

	for _, f := range followers {
		if fedCount >= followerCap {
			break
		}

		if f.FollowerID == authorID {
			continue
		}

		if err := insertFeedItem(ctx, queries, f.FollowerID, contentID, spaceID, contentType, score); err != nil {
			slog.Error("task:content:fan_out_to_feeds: failed to insert feed item", "user_id", f.FollowerID, "error", err)
			continue
		}

		fedCount++
	}

	slog.Info("task:content:fan_out_to_feeds: follower fan-out complete", "content_id", contentID, "fed_count", fedCount)

	return nil
}

// fanOutToSpace implements Section 32 hybrid fan-out: push for spaces ≤
// threshold, pull for larger spaces. In pull mode, no feeds rows are written
// — members discover the post via the space feed query (GetSpaceFeed), which
// pulls by space_id at read time. This prevents unbounded feed row writes
// for very large spaces.
func fanOutToSpace(ctx context.Context, queries *gen.Queries, contentID, spaceID pgtype.UUID, contentType, spaceIDStr, contentIDStr string, maxFanOut int, score pgtype.Numeric) error {
	memberCount, err := gen.New(dbPool.Reader).CountSpaceMembers(ctx,
		spaceID,
	)
	if err != nil {
		slog.Error("task:content:fan_out_to_feeds: failed to count space members", "space_id", spaceIDStr, "error", err)

		return err
	}

	if memberCount > int64(maxFanOut) {
		// Pull strategy: skip push fan-out. The space feed query
		// (GetSpaceFeed) already pulls published content by space_id,
		// so members will see this post on their next space feed request
		// without a feeds row. Ref: Section 32 L50–55.
		slog.Info("task:content:fan_out_to_feeds: pull strategy (space over threshold)", "content_id", contentIDStr, "space_id", spaceIDStr, "member_count", memberCount, "threshold", maxFanOut)

		return nil
	}

	// Push strategy: write a feeds row for every member.
	memberIDs, err := gen.New(dbPool.Reader).ListSpaceMemberUserIDs(ctx, gen.ListSpaceMemberUserIDsParams{
		SpaceID: spaceID, LimitVal: int32(maxFanOut), // #nosec
	})
	if err != nil {
		slog.Error("task:content:fan_out_to_feeds: failed to get space members", "space_id", spaceIDStr, "error", err)

		return err
	}

	fedCount := 0

	for _, userID := range memberIDs {
		if err := insertFeedItem(ctx, queries, userID, contentID, spaceID, contentType, score); err != nil {
			slog.Error("task:content:fan_out_to_feeds: failed to insert feed item", "user_id", userID, "error", err)
			continue
		}

		// BUG-016: bump the per-user space unread counter (§05) — reset on
		// the member's next visit to the space (spaces.GetSpace).
		if rdb != nil {
			key := valkey.MustKey("space_unread:%s:%s", userID.String(), spaceID.String())
			if err := rdb.Incr(ctx, key).Err(); err == nil {
				_ = rdb.Expire(ctx, key, 24*time.Hour).Err()
			}
		}

		fedCount++
	}

	slog.Info("task:content:fan_out_to_feeds: space fan-out complete", "content_id", contentIDStr, "space_id", spaceIDStr, "fed_count", fedCount)

	return nil
}

// fanOutToBubble fans out to parent spaces of the current space (bubble
// label). Per Section 05, posts bubble up the space hierarchy based on
// spaces.bubble_depth (default 2). Spaces can have multiple parents via
// space_parent_spaces, so we BFS up the hierarchy.
func fanOutToBubble(ctx context.Context, queries *gen.Queries, contentID, spaceID pgtype.UUID, contentType, contentIDStr string, maxFanOut int, score pgtype.Numeric) error {
	maxDepth := 2
	if appSettings != nil {
		maxDepth = appSettings.GetIntOr(ctx, "spaces.bubble_depth", 2)
	}

	fedCount := 0
	visited := map[pgtype.UUID]bool{spaceID: true}
	currentLevel := []pgtype.UUID{spaceID}

	for range maxDepth {
		if len(currentLevel) == 0 {
			break
		}

		var nextLevel []pgtype.UUID

		for _, currentID := range currentLevel {
			parents, err := gen.New(dbPool.Reader).GetSpaceParentSpaces(ctx, currentID)
			if err != nil {
				continue
			}

			for _, p := range parents {
				if !p.ParentSpaceID.Valid || visited[p.ParentSpaceID] {
					continue
				}

				visited[p.ParentSpaceID] = true

				nextLevel = append(nextLevel, p.ParentSpaceID)
				fedCount += fanOutToSpaceMembers(ctx, queries, contentID, p.ParentSpaceID, contentType, maxFanOut, score)
			}
		}

		currentLevel = nextLevel
	}

	slog.Info("task:content:fan_out_to_feeds: bubble fan-out complete", "content_id", contentIDStr, "fed_count", fedCount, "max_depth", maxDepth)

	return nil
}

// fanOutToSpaceMembers writes a feed row for every member of a space.
// Individual insert failures are skipped (best-effort bubble fan-out).
// The same push/pull threshold as fanOutToSpace applies (ALG-008): a
// parent space over feed.fanout_threshold gets no forced pushes — its
// members pull via the space feed query at read time.
func fanOutToSpaceMembers(ctx context.Context, queries *gen.Queries, contentID, spaceID pgtype.UUID, contentType string, maxFanOut int, score pgtype.Numeric) int {
	memberCount, err := gen.New(dbPool.Reader).CountSpaceMembers(ctx, spaceID)
	if err != nil {
		slog.Warn("task:content:fan_out_to_feeds: bubble member count failed", "space_id", spaceID, "error", err)
		return 0
	}

	if memberCount > int64(maxFanOut) {
		slog.Info("task:content:fan_out_to_feeds: bubble pull strategy (parent space over threshold)", "content_id", contentID, "space_id", spaceID, "member_count", memberCount)
		return 0
	}

	memberIDs, err := gen.New(dbPool.Reader).ListSpaceMemberUserIDs(ctx, gen.ListSpaceMemberUserIDsParams{
		SpaceID: spaceID, LimitVal: int32(maxFanOut), // #nosec
	})
	if err != nil {
		return 0
	}

	fed := 0

	for _, userID := range memberIDs {
		if err := insertFeedItem(ctx, queries, userID, contentID, spaceID, contentType, score); err != nil {
			continue
		}

		// BUG-016: bump the per-user space unread counter (§05) — reset on
		// the member's next visit to the space (spaces.GetSpace).
		if rdb != nil {
			key := valkey.MustKey("space_unread:%s:%s", userID.String(), spaceID.String())
			if err := rdb.Incr(ctx, key).Err(); err == nil {
				_ = rdb.Expire(ctx, key, 24*time.Hour).Err()
			}
		}

		fed++
	}

	return fed
}

// insertFeedItem inserts a single feeds row with the push-time relevance score.
func insertFeedItem(ctx context.Context, queries *gen.Queries, userID, contentID, spaceID pgtype.UUID, contentType string, score pgtype.Numeric) error {
	return queries.InsertFeedItem(ctx, gen.InsertFeedItemParams{
		UserID:      userID,
		ContentID:   contentID,
		SpaceID:     spaceID,
		ContentType: contentType,
		Score:       score,
	})
}

// HandleAIGenerateContentEmbedding generates a vector embedding for content search.
func HandleAIGenerateContentEmbedding(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:content:generate_embedding")

	if contentEmbedder == nil {
		slog.Warn("task:content:generate_embedding: no content embedder registered, skipping")
		return nil
	}

	var payload struct {
		ContentID string `json:"content_id"`
	}

	if err := parsePayloadOrSkip(t, &payload); err != nil {
		slog.Error("task:content:generate_embedding: invalid payload", "error", err)
		return err
	}

	contentID, err := scanUUID(payload.ContentID)
	if err != nil {
		return fmt.Errorf("task:content:generate_embedding: %w", err)
	}

	// Re-fetch content text from database (payload is IDs-only).
	if dbPool == nil {
		slog.Warn("task:content:generate_embedding: no database, skipping")
		return nil
	}

	contentRow, err := gen.New(dbPool.Reader).GetContentTitleAndBody(ctx,
		contentID,
	)
	if err != nil {
		slog.Error("task:content:generate_embedding: content not found", "content_id", payload.ContentID, "error", err)
		return nil
	}

	title, body := contentRow.Title, contentRow.Body

	text := title
	if body != "" {
		if text != "" {
			text += "\n\n"
		}

		text += body
	}

	if text == "" {
		slog.Warn("task:content:generate_embedding: empty text, skipping", "content_id", payload.ContentID)
		return nil
	}

	if err := contentEmbedder.EmbedContent(ctx, contentID.Bytes, text); err != nil {
		return fmt.Errorf("task:content:generate_embedding: %w", err)
	}

	// RAG extension (Section 69, ADR-069): also chunk and upsert into
	// content_embeddings. Best-effort — errors are logged, not propagated.
	ragIndexAfterEmbed(ctx, contentID.Bytes, text)

	return nil
}

// HandleContentGenerateDraft generates a content draft via the AI gateway
// (Section 75, ADR-076). This is the extended content:generate_draft task
// used by the AI Content Studio. It loads the persona voice prompt, content
// type field schema, and topic brief from the studio_jobs row, calls the AI
// gateway, and creates a contents row in 'draft' status.
// // Until the full Studio package is implemented, this handler delegates to
// the registered AIProcessor (same gateway used by ai:process_task). When a
// StudioProcessor is registered, it takes precedence.
func HandleContentGenerateDraft(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:content:generate_draft")

	// If a studio processor is registered, delegate to it — it runs the full
	// §75 single-job pipeline (persona voice, field schema, content creation,
	// review routing).
	if studioProcessor != nil {
		var p struct {
			JobID string `json:"job_id"`
		}

		if err := parsePayloadOrSkip(t, &p); err != nil {
			return fmt.Errorf("task:content:generate_draft: invalid payload: %w", err)
		}

		var id pgtype.UUID
		if err := id.Scan(p.JobID); err != nil {
			return fmt.Errorf("task:content:generate_draft: bad job_id: %w", err)
		}

		if err := studioProcessor.GenerateJob(ctx, id); err != nil {
			return fmt.Errorf("task:content:generate_draft: %w", err)
		}

		return nil
	}

	// Fallback: use the generic AI processor to generate the draft.
	if aiProcessor == nil {
		slog.Warn("task:content:generate_draft: no studio or AI processor registered, skipping")
		return nil
	}

	var payload struct {
		JobID string `json:"job_id"`

		PersonaID   string `json:"persona_id"`
		ContentType string `json:"content_type"`
		TopicPrompt string `json:"topic_prompt"`
	}

	if err := parsePayloadOrSkip(t, &payload); err != nil {
		return fmt.Errorf("task:content:generate_draft: invalid payload: %w", err)
	}

	if payload.TopicPrompt == "" {
		slog.Warn("task:content:generate_draft: empty topic_prompt, skipping", "job_id", payload.JobID)
		return nil
	}

	// Build a structured prompt for the AI gateway.
	prompt := fmt.Sprintf("Generate a %s draft about: %s", payload.ContentType, payload.TopicPrompt)

	if err := aiProcessor.ProcessAITask(ctx, "content_generation", prompt, "", payload.JobID); err != nil {
		return fmt.Errorf("task:content:generate_draft: AI processing failed: %w", err)
	}

	slog.Info("task:content:generate_draft: draft generation dispatched", "job_id", payload.JobID, "content_type", payload.ContentType)

	return nil
}

// contentRegenerateFromSourcePayload is the payload for the
// content:regenerate_from_source task (§75, ADR-076 Amendment 2).
type contentRegenerateFromSourcePayload struct {
	ContentID     string `json:"content_id"`
	IntelRecordID string `json:"intel_record_id"`
	// UserID is the actor who triggered the regeneration (agent tool or
	// admin action). Actors holding agent.skip_hitl bypass the
	// draft-and-review detour and take the in-place update path (§75).
	// System-triggered enqueues leave it empty.
	UserID string `json:"user_id,omitempty"`
}

// HandleContentRegenerateFromSource rewrites an existing contents row from
// the latest linked intel_record extraction. It delegates to the registered
// StudioProcessor (internal/server/agent_adapters.go) so the worker package
// does not import internal/content, internal/ai, or internal/studio.
func HandleContentRegenerateFromSource(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:content:regenerate_from_source")

	if studioProcessor == nil {
		slog.Warn("task:content:regenerate_from_source: no StudioProcessor registered, skipping")
		return nil
	}

	var payload contentRegenerateFromSourcePayload
	if err := parsePayloadOrSkip(t, &payload); err != nil {
		return fmt.Errorf("task:content:regenerate_from_source: invalid payload: %w", err)
	}

	contentID, err := scanUUID(payload.ContentID)
	if err != nil {
		return fmt.Errorf("task:content:regenerate_from_source: bad content_id: %w", err)
	}

	intelRecordID, err := scanUUID(payload.IntelRecordID)
	if err != nil {
		return fmt.Errorf("task:content:regenerate_from_source: bad intel_record_id: %w", err)
	}

	var actorID pgtype.UUID

	if payload.UserID != "" {
		if actorID, err = scanUUID(payload.UserID); err != nil {
			return fmt.Errorf("task:content:regenerate_from_source: bad user_id: %w", err)
		}
	}

	if err := studioProcessor.RegenerateFromSource(ctx, contentID, intelRecordID, actorID); err != nil {
		return fmt.Errorf("task:content:regenerate_from_source: %w", err)
	}

	slog.Info("task:content:regenerate_from_source: completed", "content_id", payload.ContentID, "intel_record_id", payload.IntelRecordID)

	return nil
}

// contentRecomposePayload is the payload for the content:recompose task
// (spec 2026-12-23): regeneration's shape minus the intel record, plus the
// optional editorial direction steering the recomposition.
type contentRecomposePayload struct {
	ContentID string `json:"content_id"`
	// Direction is the caller's editorial steering — angle, emphasis,
	// gaps to close. Empty means recompose the existing topic as-is with
	// fresh research.
	Direction string `json:"direction,omitempty"`
	// UserID mirrors regeneration: actors holding agent.skip_hitl take the
	// in-place update path; system-triggered enqueues leave it empty.
	UserID string `json:"user_id,omitempty"`
}

// HandleContentRecompose rewrites an existing contents row through freeform
// research-grounded composition (spec 2026-12-23). Delegates to the registered
// StudioProcessor so the worker package does not import internal/content,
// internal/ai, or internal/studio.
func HandleContentRecompose(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:content:recompose")

	if studioProcessor == nil {
		slog.Warn("task:content:recompose: no StudioProcessor registered, skipping")
		return nil
	}

	var payload contentRecomposePayload
	if err := parsePayloadOrSkip(t, &payload); err != nil {
		return fmt.Errorf("task:content:recompose: invalid payload: %w", err)
	}

	contentID, err := scanUUID(payload.ContentID)
	if err != nil {
		return fmt.Errorf("task:content:recompose: bad content_id: %w", err)
	}

	var actorID pgtype.UUID

	if payload.UserID != "" {
		if actorID, err = scanUUID(payload.UserID); err != nil {
			return fmt.Errorf("task:content:recompose: bad user_id: %w", err)
		}
	}

	if err := studioProcessor.RecomposeContent(ctx, contentID, actorID, payload.Direction); err != nil {
		return fmt.Errorf("task:content:recompose: %w", err)
	}

	slog.Info("task:content:recompose: completed", "content_id", payload.ContentID)

	return nil
}

// agentDraftRequestPayload is the payload for the agent:create_draft_request
// task (Section 103, Phase 8). It extends content:generate_draft with an
// agent_session_id reference so the worker can persist provenance linking
// the draft back to the agent session that triggered it.
// // The canonical type is worker.AgentDraftPayload (v2_processors.go); this
// alias keeps the handler readable while delegating to the exported type.
// // Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Content Request Flow, Asynq path)
// Ref: japaconnect-engineering/sections/11-job-queue-asynq.md (agent:create_draft_request)
// Ref: japaconnect-engineering/roadmaps/ROADMAP-AI-AGENT.md (Phase 8, task 8.03).
type agentDraftRequestPayload = AgentDraftPayload

// HandleAgentCreateDraftRequest is the worker handler for the
// agent:create_draft_request task (Section 103, Phase 8). It generates a
// draft content row from external search results + the topic prompt, with
// the AI persona as the author, and creates a HITL review with source=
// 'agent_draft_request' so the draft enters the admin review queue.
// // The handler extends the content:generate_draft pipeline (§75) with the
// agent_session_id reference. When a StudioProcessor is registered, it is
// reused for the generation step; otherwise the generic AIProcessor is
// used. The contents row + HITL review are created via the registered
// AgentDraftProcessor (wired in internal/server), which encapsulates the
// content.Service.CreateContent + ai.Store.CreateHITLReview calls so the
// worker package does not import internal/content or internal/ai (avoiding
// a cycle).
// // Until an AgentDraftProcessor is registered (RegisterAgentDraftProcessor),
// this handler logs a warning and returns nil — the task is a no-op. This
// matches the graceful-degradation pattern of HandleContentGenerateDraft.
func HandleAgentCreateDraftRequest(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:agent:create_draft_request")

	var payload agentDraftRequestPayload
	if err := parsePayloadOrSkip(t, &payload); err != nil {
		return fmt.Errorf("task:agent:create_draft_request: invalid payload: %w", err)
	}

	if payload.TopicPrompt == "" {
		slog.Warn("task:agent:create_draft_request: empty topic_prompt, skipping", "agent_session_id", payload.AgentSessionID)
		return nil
	}

	if payload.PersonaID == "" {
		slog.Warn("task:agent:create_draft_request: empty persona_id, skipping", "agent_session_id", payload.AgentSessionID)
		return nil
	}

	if payload.ContentType == "" {
		slog.Warn("task:agent:create_draft_request: empty content_type, skipping", "agent_session_id", payload.AgentSessionID)
		return nil
	}

	if agentDraftProcessor == nil {
		slog.Warn("task:agent:create_draft_request: no agent draft processor registered, skipping", "agent_session_id", payload.AgentSessionID)
		return nil
	}

	if err := agentDraftProcessor.CreateAgentDraft(ctx, payload); err != nil {
		return fmt.Errorf("task:agent:create_draft_request: %w", err)
	}

	slog.Info("task:agent:create_draft_request: draft created for admin review", "agent_session_id", payload.AgentSessionID, "persona_id", payload.PersonaID, "content_type", payload.ContentType)

	return nil
}

// ragIndexAfterEmbed is called after the legacy content_scores embedding is
// written. It extends the embedding task to also chunk and upsert into
// content_embeddings (the RAG knowledge layer, Section 69, ADR-069). Errors
// are logged but never propagated — RAG indexing is a best-effort extension
// that must not break the legacy embedding pipeline.
func ragIndexAfterEmbed(ctx context.Context, contentID [16]byte, text string) {
	if ragIndexer == nil {
		return
	}

	contentUUID := pgtype.UUID{Bytes: contentID, Valid: true}

	// BUG-004 fix: resolve the indexing language from the i18n.default_language
	// system setting (§7 i18n) instead of hardcoding "en". Falls back to "en"
	// when settings are not injected or the key is unset. The language is
	// stored on each content_embeddings row and used by retrieval to filter
	// by the user's locale (ADR-069 §3).
	// Ref: japaconnect-engineering/sections/69-rag-knowledge-layer.md
	// japaconnect-engineering/conventions/system-settings-catalog.md
	language := "en"
	if appSettings != nil {
		language = appSettings.GetStringOr(ctx, "i18n.default_language", "en")
	}

	// Scoped retrieval (§69 amendment): load the content's scope metadata so
	// the embedding rows can be filtered per-viewer at retrieval time. Only
	// published content enters the corpus — the EXISTS guard on retrieval
	// enforces status too, but skipping here avoids wasted embed calls.
	queries, err := requireDB()
	if err != nil {
		slog.Warn("task:content:generate_embedding: no database for RAG meta, skipping", "error", err)
		return
	}

	meta, err := queries.GetContentEmbeddingMeta(ctx, contentUUID)
	if err != nil {
		slog.Warn("task:content:generate_embedding: RAG meta lookup failed, skipping", "content_id", contentUUID.String(), "error", err)
		return
	}

	if meta.Status != "published" {
		if err := ragIndexer.PurgeEntity(ctx, entityTypeContent, contentUUID); err != nil {
			slog.Warn("task:content:generate_embedding: RAG purge failed", "content_id", contentUUID.String(), "error", err)
		}

		return
	}

	if err := ragIndexer.IndexEntity(ctx, entityTypeContent, contentUUID, meta.Visibility, meta.SpaceID, meta.AuthorID, text, language); err != nil {
		if strings.Contains(err.Error(), "no providers registered") {
			// Permanent configuration gap — no embedding provider can be
			// conjured, so don't warn per content (same message check as
			// permanentTaskError).
			slog.Info("task:content:generate_embedding: RAG index skipped, no embedding provider", "content_id", contentUUID.String())
			return
		}

		slog.Warn("task:content:generate_embedding: RAG index failed", "content_id", contentUUID.String(), "error", err)
	}
}

// HandleReviewAggregateRecalc recalculates the aggregate rating for a reviewable entity.
func HandleReviewAggregateRecalc(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:content:recalc_review_aggregate")

	queries, err := requireDB()
	if err != nil {
		slog.Warn("task:content:recalc_review_aggregate: no database, skipping", "error", err)
		return nil
	}

	var payload struct {
		EntityType string `json:"entity_type"`
		EntityID   string `json:"entity_id"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:content:recalc_review_aggregate: invalid payload", "error", err)
		return err
	}

	entityID, err := scanUUID(payload.EntityID)
	if err != nil {
		return fmt.Errorf("task:content:recalc_review_aggregate: %w", err)
	}

	// List published reviews for this entity.
	reviews, err := queries.ListReviewsByEntity(ctx, gen.ListReviewsByEntityParams{
		EntityType: payload.EntityType,
		EntityID:   entityID,
		PageOffset: 0,
		PageLimit:  10000,
	})
	if err != nil {
		slog.Error("task:content:recalc_review_aggregate: failed to list reviews", "entity_type", payload.EntityType, "entity_id", payload.EntityID, "error", err)
		return err
	}

	var totalRating float64

	var publishedCount int32

	for _, r := range reviews {
		if r.Status == "published" {
			totalRating += float64(r.Rating)
			publishedCount++
		}
	}

	avgRating := float64(0)
	if publishedCount > 0 {
		avgRating = math.Round((totalRating/float64(publishedCount))*10) / 10
	}

	// Upsert the aggregate — the SQL query computes count and avg internally.
	_, err = queries.UpsertReviewAggregate(ctx, gen.UpsertReviewAggregateParams{
		EntityType: payload.EntityType,
		EntityID:   entityID,
	})
	if err != nil {
		slog.Error("task:content:recalc_review_aggregate: failed to upsert aggregate", "entity_type", payload.EntityType, "entity_id", payload.EntityID, "error", err)
		return err
	}

	slog.Info("task:content:recalc_review_aggregate: aggregate updated", "entity_type", payload.EntityType, "entity_id", payload.EntityID, "review_count", publishedCount, "avg_rating", fmt.Sprintf("%.1f", avgRating))

	return nil
}

// HandleTicketSendStatusUpdate sends a status update email when a ticket's status changes.
func HandleTicketSendStatusUpdate(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:ticket:send_status_update")

	queries, err := requireDB()
	if err != nil {
		slog.Warn("task:ticket:send_status_update: no database, skipping", "error", err)
		return nil
	}

	var payload struct {
		TicketID string `json:"ticket_id"`

		OldStatus string `json:"old_status"`
		NewStatus string `json:"new_status"`
	}

	if err := parsePayloadOrSkip(t, &payload); err != nil {
		slog.Error("task:ticket:send_status_update: invalid payload", "error", err)
		return err
	}

	ticketID, err := scanUUID(payload.TicketID)
	if err != nil {
		return fmt.Errorf("task:ticket:send_status_update: %w", err)
	}

	ticket, err := queries.GetTicketByID(ctx,
		ticketID,
	)
	if err != nil {
		slog.Error("task:ticket:send_status_update: ticket not found", "ticket_id", payload.TicketID, "error", err)
		return err
	}

	if ticket.SubmitterEmail == nil || *ticket.SubmitterEmail == "" {
		slog.Warn("task:ticket:send_status_update: no submitter email, skipping", "ticket_id", payload.TicketID)
		return nil
	}

	statusTmpl, err := template.New("ticket-status").Parse(`<p>Your ticket "<strong>{{.Subject}}</strong>" status has been updated from <em>{{.OldStatus}}</em> to <em>{{.NewStatus}}</em>.</p>`)
	if err != nil {
		return fmt.Errorf("parsing status template: %w", err)
	}

	var statusBuf bytes.Buffer
	if err := statusTmpl.Execute(&statusBuf, struct {
		Subject   string
		OldStatus string
		NewStatus string
	}{Subject: ticket.Subject, OldStatus: payload.OldStatus, NewStatus: payload.NewStatus}); err != nil {
		return fmt.Errorf("rendering status template: %w", err)
	}

	body := statusBuf.String()

	ticketRef := ticketID.String()
	if ticket.TicketNumber != nil {
		ticketRef = fmt.Sprintf("JC-%d", *ticket.TicketNumber)
	}

	// ADR-055: resolve the tenant-customizable ticket_status_update template;
	// the inline body above is the hardcoded fallback.
	statusMessage := ""
	if ticket.ResolutionNote != nil {
		statusMessage = *ticket.ResolutionNote
	}

	subject, resolvedBody, textBody, isHTML := resolveEmailTemplate(ctx, emailSendPayload{
		TemplateSlug: "ticket_status_update",
		TemplateData: map[string]any{
			"ticket_id":  ticketRef,
			"subject":    ticket.Subject,
			"old_status": payload.OldStatus,
			"new_status": payload.NewStatus,
			"user_name":  ticketSubmitterName(ctx, queries, ticket),
			"message":    statusMessage,
		},
	}, "Ticket Status Update - "+ticket.Subject, body, true)

	if err := sendEmailWithContextText(ctx, *ticket.SubmitterEmail, subject, resolvedBody, textBody, isHTML); err != nil {
		slog.Error("task:ticket:send_status_update: email failed", "ticket_id", payload.TicketID, "error", err)
		return err
	}

	slog.Info("task:ticket:send_status_update: notification sent", "ticket_id", payload.TicketID, "new_status", payload.NewStatus)

	return nil
}

// HandleAcademyUpdateTrackCompletion recalculates a user's progress in a learning track.
func HandleAcademyUpdateTrackCompletion(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:academy:update_track_completion")

	if academyProcessor == nil {
		slog.Warn("task:academy:update_track_completion: no academy processor registered, skipping")
		return nil
	}

	var payload struct {
		UserID  string `json:"user_id"`
		TrackID string `json:"track_id"`

		Progress int `json:"progress"` // percentage 0-100
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:academy:update_track_completion: invalid payload", "error", err)
		return err
	}

	if err := academyProcessor.UpdateTrackCompletion(ctx, payload.UserID, payload.TrackID); err != nil {
		slog.Error("task:academy:update_track_completion: failed", "user_id", payload.UserID, "track_id", payload.TrackID, "error", err)
		return err
	}

	slog.Info("task:academy:update_track_completion: progress updated", "user_id", payload.UserID, "track_id", payload.TrackID, "progress", payload.Progress)

	// ADR-055: on first 100% completion notify via the course_completed
	// template. The email:send Unique dedup prevents repeat sends across
	// the hourly re-dedup window; repeat completions thereafter send again
	// which is acceptable for a rare event.
	if payload.Progress >= 100 && dbPool != nil {
		if uid, uerr := scanUUID(payload.UserID); uerr == nil {
			q := gen.New(dbPool.Reader)
			if u, eerr := q.GetUserByID(ctx, uid); eerr == nil && u.Email != "" {
				data := map[string]any{
					"user_name":  u.Username,
					"site_url":   resolveBaseURL(ctx),
					"action_url": resolveBaseURL(ctx) + "/academy",
				}
				if tid, terr := scanUUID(payload.TrackID); terr == nil {
					if tr, gerr := q.GetAcademyTrackByID(ctx, tid); gerr == nil {
						data["course_name"] = tr.Title
					}
				}
				enqueueTemplatedEmail(u.Email, "course_completed", data)
			}
		}
	}

	return nil
}

// HandleVideoProcessing processes uploaded video files via the registered
// MediaVideoProcessor (media package) — the storage_path column holds a
// storage key, not a filesystem path, so object fetch/store and the media
// row update must happen inside the media service, not here.
func HandleVideoProcessing(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:content:process_video")

	var payload struct {
		MediaID string `json:"media_id"`

		Operation string `json:"operation"` // "transcode", "compress"
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:content:process_video: invalid payload", "error", err)
		return err
	}

	if mediaVideoProcessor == nil {
		slog.Warn("task:content:process_video: no video processor registered, skipping")
		return nil
	}

	if payload.MediaID == "" {
		slog.Error("task:content:process_video: missing media_id in payload")
		return errors.New("missing media_id")
	}

	if err := mediaVideoProcessor.ProcessMediaVideo(ctx, payload.MediaID, payload.Operation); err != nil {
		slog.Error("task:content:process_video: failed",
			"media_id", payload.MediaID, "operation", payload.Operation, "error", err)
		return err
	}

	return nil
}

// HandleWalletProcessActivityEvent processes a wallet activity event and updates the ledger.
func HandleWalletProcessActivityEvent(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:wallet:process_activity_event")

	if walletProcessor == nil {
		slog.Warn("task:wallet:process_activity_event: no processor registered, skipping")
		return nil
	}

	return walletProcessor.ProcessActivityEventTask(ctx, t.Payload())
}

// HandleWalletProcessCreditPurchase credits the user's wallet after a
// credit_purchase payment webhook confirms success (Section 58). The task is
// enqueued by HandlePaymentWebhookProcess when purpose_type="credit_purchase"
// and status="succeeded". Idempotent via the ledger's idempotency_key.
func HandleWalletProcessCreditPurchase(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:wallet:process_credit_purchase")

	if walletProcessor == nil {
		slog.Warn("task:wallet:process_credit_purchase: no processor registered, skipping")
		return nil
	}

	return walletProcessor.ProcessCreditPurchaseTask(ctx, t.Payload())
}

// HandleWalletAwardPoints awards points (or credits) to a user's wallet.
// Enqueued fire-and-forget by checklist completion, referral conversion,
// assessment scoring, and scholarship save (Sections 28, 60, 70, 71, 73).
// Delegates to the wallet processor; nil-safe if no processor is registered.
func HandleWalletAwardPoints(ctx context.Context, t *asynq.Task) error {
	if walletProcessor == nil {
		slog.Warn("task:wallet:award_points — no processor registered, skipping")
		return nil
	}

	return walletProcessor.AwardPointsTask(ctx, t.Payload())
}

// HandleWalletDeductCredits deducts credits from a user's wallet for ad
// campaign funding, or refunds credits on campaign rejection/early end
// (Section 61 — Self-Serve Ads). Delegates to the wallet processor; nil-safe.
func HandleWalletDeductCredits(ctx context.Context, t *asynq.Task) error {
	if walletProcessor == nil {
		slog.Warn("task:wallet:deduct_credits — no processor registered, skipping")
		return nil
	}

	return walletProcessor.DeductCreditsTask(ctx, t.Payload())
}

// HandleWalletReconcilePayouts settles in-flight withdrawals against provider
// status (ALG-005): completed → mark completed, failed → mark failed + refund.
func HandleWalletReconcilePayouts(ctx context.Context, _ *asynq.Task) error {
	slog.Info("task:wallet:reconcile_payouts")

	if walletProcessor == nil {
		slog.Warn("task:wallet:reconcile_payouts: no processor registered, skipping")
		return nil
	}

	return walletProcessor.ReconcilePayoutsTask(ctx, nil)
}

// HandleWalletReconcileSolvency runs the platform-wide credits-ledger
// integrity probes (SEC-W-012): divergent balances and unbacked purchase
// credits are paged via the error tracker.
func HandleWalletReconcileSolvency(ctx context.Context, _ *asynq.Task) error {
	slog.Info("task:wallet:reconcile_solvency")

	if walletProcessor == nil {
		slog.Warn("task:wallet:reconcile_solvency: no processor registered, skipping")
		return nil
	}

	return walletProcessor.ReconcileSolvencyTask(ctx, nil)
}

// HandleWalletReprocessEvents re-enqueues stranded unprocessed
// activity_events (PTS-024): tasks that exhausted retries, failed inline
// fallbacks, or undoes-dependents orphaned when their award event died.
// Safe to run repeatedly — processing is idempotent by event id.
func HandleWalletReprocessEvents(ctx context.Context, _ *asynq.Task) error {
	slog.Info("task:wallet:reprocess_events")

	if walletProcessor == nil {
		slog.Warn("task:wallet:reprocess_events: no processor registered, skipping")
		return nil
	}

	return walletProcessor.ReprocessEventsTask(ctx, nil)
}

// HandleNewsletterSend sends a newsletter campaign to all subscribers
// matching the campaign's segment. Uses the marketing-category email
// provider (ADR-015/ADR-080), batches sends by newsletter.batch_size
// (§62/§22 fan-out pattern), and generates a per-recipient one-click
// unsubscribe token + List-Unsubscribe header (§62 Compliance, ADR-080 §4).
func HandleNewsletterSend(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:newsletter:send")

	if dbPool == nil {
		slog.Warn("task:newsletter:send: no database, skipping")
		return nil
	}

	var payload struct {
		NewsletterID string `json:"newsletter_id"`
		ScheduledAt  string `json:"scheduled_at"`
		SendID       string `json:"send_id"`
	}

	if err := parsePayloadOrSkip(t, &payload); err != nil {
		return err
	}

	campaignID, err := scanUUID(payload.NewsletterID)
	if err != nil {
		return fmt.Errorf("task:newsletter:send: %w", err)
	}

	// Honor the feature.newsletter kill-switch: when the flag is off no
	// campaign mail may leave the platform — including a queued send.
	// Skipping BEFORE the claim means a disabled platform never lands in
	// 'sending'; a flag flip mid-send is re-checked per page below.
	if featureChecker != nil && !featureChecker.IsEnabled(ctx, "feature.newsletter") {
		slog.Info("task:newsletter:send: feature.newsletter disabled, skipping", "newsletter_id", payload.NewsletterID)
		return nil
	}

	writer := gen.New(dbPool.Writer)

	// Fetch the campaign row — needed for the claim check, subject/body,
	// and the segment that drives send-state population (§62/ADR-080 §3).
	// All reads in this task go through the WRITER pool on purpose: the
	// claim decision and the pending-row consume are causally after our
	// own writes, so a replica-lagged Reader could show a stale status
	// (wrong claim outcome) or an empty pending set (silent no-send).
	campaign, err := writer.GetNewsletterCampaignForSend(ctx, campaignID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Campaign was deleted after the task was queued — nothing to
			// send; returning an error would spin pointless retries.
			slog.Info("task:newsletter:send: campaign deleted, skipping", "newsletter_id", payload.NewsletterID)
			return nil
		}

		return fmt.Errorf("task:newsletter:send: fetch campaign %s: %w", payload.NewsletterID, err)
	}

	// Atomically claim the send — the first writer to flip the campaign to
	// 'sending' owns it and stamps send_id as the lease identity (§62).
	// Two lease shapes:
	//
	//   scheduled task — the task's own asynq ID is the lease: it claims
	//     while the campaign is still 'scheduled' for exactly the payload's
	//     slot (cancels, unschedules, reschedules, and prior send-now
	//     claims all lose), and the sending-leg (status='sending' AND
	//     send_id=taskID) makes a crashed attempt's retry a self-resume —
	//     no separate retry bookkeeping needed.
	//   send-now task — the send endpoint generates the lease, claims
	//     draft|scheduled→sending with it BEFORE enqueueing, and carries it
	//     in the payload. A losing endpoint claim is a 409, not a second
	//     queued task; the worker proceeds only while the lease still
	//     matches the payload's ID, so a re-claimed campaign can't be
	//     double-mailed by a stale task. Directly-enqueued tasks with no
	//     payload lease self-claim under their task ID — the same
	//     claim/resume semantics as scheduled.
	taskID, _ := asynq.GetTaskID(ctx)
	if taskID == "" {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		taskID = "local-" + hex.EncodeToString(b) // non-asynq callers (tests)
	}

	var mySendID string
	claimed := false
	if payload.ScheduledAt != "" {
		if want, perr := time.Parse(time.RFC3339, payload.ScheduledAt); perr == nil {
			if sid, cerr := writer.ClaimNewsletterScheduledSend(ctx, gen.ClaimNewsletterScheduledSendParams{
				ID: campaignID, ScheduledAt: pgtype.Timestamptz{Time: want, Valid: true}, SendID: &taskID,
			}); cerr == nil && sid != nil {
				claimed, mySendID = true, *sid
			} else if cerr != nil && !errors.Is(cerr, pgx.ErrNoRows) {
				return fmt.Errorf("task:newsletter:send: claim scheduled send: %w", cerr)
			}
		}
	} else if payload.SendID != "" {
		// Endpoint-claimed send: verify the lease still matches our
		// payload's ID rather than claiming — a re-claimed campaign (reset
		// or cancelled, then re-sent) must not run under a stale task.
		if lease, lerr := writer.GetNewsletterSendLease(ctx, campaignID); lerr != nil {
			return fmt.Errorf("task:newsletter:send: fetch send lease: %w", lerr)
		} else if lease.Status == "sending" && lease.SendID != nil && *lease.SendID == payload.SendID {
			claimed, mySendID = true, payload.SendID
		}
	} else if row, cerr := writer.ClaimNewsletterSendNow(ctx, gen.ClaimNewsletterSendNowParams{
		ID: campaignID, SendID: &taskID,
	}); cerr == nil && row.SendID != nil {
		claimed, mySendID = true, *row.SendID
	} else if cerr != nil && !errors.Is(cerr, pgx.ErrNoRows) {
		return fmt.Errorf("task:newsletter:send: claim send: %w", cerr)
	}

	if !claimed {
		slog.Info("task:newsletter:send: send not claimable — stale, terminal, or owned by another task; skipping", "newsletter_id", payload.NewsletterID, "status", campaign.Status, "task_scheduled_at", payload.ScheduledAt)
		return nil
	}

	subject, htmlBody := campaign.Subject, campaign.Html
	campaignBase := resolveBaseURL(ctx)

	// The raw campaign body is sanitized editor content, not a complete
	// document. Keep even the no-template fallback inside the shared branded
	// shell so a missing/inactive newsletter row cannot degrade to unbranded
	// fragments in subscribers' inboxes.
	if fallback, ferr := email.RenderBrandedShell(template.HTML(campaign.Html), email.ShellOptions{
		SiteName:    brand.Get(),
		SiteURL:     campaignBase,
		SupportURL:  strings.TrimRight(campaignBase, "/") + "/contact",
		LogoURL:     resolveEmailLogoURL(ctx, campaignBase),
		LogoDarkURL: resolveEmailLogoDarkURL(ctx, campaignBase),
		Title:       campaign.Subject,
		Preheader:   campaign.Subject,
		Badge:       "Newsletter",
	}); ferr == nil {
		htmlBody = fallback
	}

	// ADR-055: render the campaign body inside the seeded `newsletter`
	// email_templates row ({{.Subject}} + {{.Content}}) so the branded
	// shell — logo header, footer — wraps admin-authored campaign HTML
	// and the template's own subject applies when present. The raw
	// campaign.Html/subject remain the fallback when the row is missing,
	// has no html_body, or fails to render.
	var textBody string
	if tmplRow, terr := gen.New(dbPool.Reader).GetEmailTemplateBySlug(ctx, "newsletter"); terr == nil && tmplRow.HtmlBody != "" {
		tmplPayload := emailSendPayload{
			TemplateSlug: "newsletter",
			TemplateData: map[string]any{
				"subject":       campaign.Subject,
				"content":       campaign.Html,
				"site_url":      campaignBase,
				"support_url":   strings.TrimRight(campaignBase, "/") + "/contact",
				"logo_url":      resolveEmailLogoURL(ctx, campaignBase),
				"logo_dark_url": resolveEmailLogoDarkURL(ctx, campaignBase),
			},
		}
		if rendered, ok := renderEmailTemplate(tmplRow.HtmlBody, tmplPayload); ok {
			htmlBody = rendered

			if tmplRow.PlainTextBody != "" {
				if rp, rok := renderSubjectTemplate(tmplRow.PlainTextBody, tmplPayload); rok {
					textBody = rp
				}
			}
			if tmplRow.Subject != "" {
				if rs, sok := renderSubjectTemplate(tmplRow.Subject, tmplPayload); sok && rs != "" {
					subject = rs
				}
			}
		} else {
			slog.Warn("task:newsletter:send: newsletter template render failed — sending raw campaign body", "newsletter_id", payload.NewsletterID)
		}
	}

	// Resolve the batch size from system_settings (§62, default 500).
	batchSize := newsletterBatchSize(ctx)

	// Populate send-state 'pending' rows ONCE before the send loop, from
	// the campaign's own segment — the upsert is the single source of truth
	// for segment membership at send time and makes crash-resume exact for
	// every segment (no more approximate 'all'-set bookkeeping for scoped
	// sends). A failure is fatal to the task: sending without send-state
	// rows means sending without resume bookkeeping.
	if err := upsertNewsletterSendState(ctx, writer, campaign); err != nil {
		return fmt.Errorf("task:newsletter:send: populate send state: %w", err)
	}

	// Consume send-state 'pending' rows in batches (LIMIT without OFFSET —
	// marked rows leave the set, so each fetch returns the next unmailed
	// batch). A crash-retry re-mails only recipients that never got a
	// 'sent' mark instead of double-mailing the whole list — uniform for
	// every segment now that population is segment-aware.
	sent := 0
	failed := 0
	total := 0

	for {
		// Per-page lease check: this task proceeds only while the campaign
		// is still 'sending' under OUR send_id. A PATCH cancel, a
		// sending→draft reset, or a newer claim all supersede the lease —
		// the superseded task exits at the next boundary instead of
		// mailing (or stamping 'sent') for an abandoned send.
		lease, serr := writer.GetNewsletterSendLease(ctx, campaignID)
		if serr != nil {
			return fmt.Errorf("task:newsletter:send: send lease check: %w", serr)
		}

		if lease.Status != "sending" || lease.SendID == nil || *lease.SendID != mySendID {
			slog.Info("task:newsletter:send: send superseded (cancelled, reset, or newer claim) — stopping", "newsletter_id", payload.NewsletterID, "status", lease.Status, "sent", sent)
			return nil
		}

		// The feature kill-switch is also fenced per page — disabling
		// newsletter mid-send stops mail at the next page boundary rather
		// than only on the next task.
		if featureChecker != nil && !featureChecker.IsEnabled(ctx, "feature.newsletter") {
			slog.Info("task:newsletter:send: feature.newsletter disabled mid-send — stopping", "newsletter_id", payload.NewsletterID, "sent", sent)
			return nil
		}

		recipients, err := writer.ListPendingNewsletterRecipients(ctx, gen.ListPendingNewsletterRecipientsParams{
			CampaignID: campaignID, PageLimit: batchSize,
		})
		if err != nil {
			return fmt.Errorf("task:newsletter:send: resolve pending recipients: %w", err)
		}

		if len(recipients) == 0 {
			break
		}

		s, f := sendNewsletterPage(ctx, writer, campaignID, subject, htmlBody, textBody, recipients)
		sent += s
		failed += f
		total += len(recipients)
	}

	// Only stamp 'sent' when at least one recipient actually received the
	// campaign (Section 62). An empty segment reverts the campaign to draft
	// so admins see it never delivered; a total delivery failure returns an
	// error so asynq retries instead of falsely reporting success.
	// recipient_count is the send_state 'sent' total — this task's `sent`
	// counter only covers what THIS attempt delivered, so a resumed send
	// would otherwise undercount (e.g. 10 of 500 after a crash-retry).
	switch {
	case sent > 0:
		delivered := sent
		if states, cerr := writer.CountNewsletterRecipientStates(ctx, campaignID); cerr == nil && int(states.Sent) > delivered {
			delivered = int(states.Sent)
		}

		_ = writer.MarkCampaignSent(ctx, gen.MarkCampaignSentParams{
			ID:             campaignID,
			SendID:         &mySendID,
			RecipientCount: int32(delivered), // #nosec
		})
	case total == 0:
		// Pending set is empty. Two cases: the segment never had
		// recipients (revert to draft — §62), or a prior run already
		// delivered everything and died before stamping 'sent' — the
		// send-state rows survive, so complete the bookkeeping instead of
		// reverting a delivered campaign to draft.
		states, cerr := writer.CountNewsletterRecipientStates(ctx, campaignID)
		if cerr == nil && states.Sent > 0 {
			slog.Info("task:newsletter:send: prior run delivered all recipients — marking sent", "newsletter_id", payload.NewsletterID, "sent", states.Sent)
			_ = writer.MarkCampaignSent(ctx, gen.MarkCampaignSentParams{
				ID:             campaignID,
				SendID:         &mySendID,
				RecipientCount: int32(states.Sent), // #nosec
			})
			break
		}

		slog.Warn("task:newsletter:send: segment resolved zero recipients, reverting to draft", "newsletter_id", payload.NewsletterID, "segment", campaign.Segment)
		// Guarded by status + send_id — only undo our own send, never
		// clobber a claim that arrived after ours.
		if err := gen.New(dbPool.Writer).RevertNewsletterCampaignSend(ctx, gen.RevertNewsletterCampaignSendParams{
			ID:     campaignID,
			SendID: &mySendID,
		}); err != nil {
			slog.Warn("task:newsletter:send: revert to draft failed", "error", err)
		}
	default:
		return fmt.Errorf("task:newsletter:send: all %d deliveries failed for campaign %s", failed, payload.NewsletterID)
	}

	slog.Info("task:newsletter:send: batch complete", "newsletter_id", payload.NewsletterID, "segment", campaign.Segment, "sent", sent, "failed", failed, "total", total)

	return nil
}

// HandleScholarshipSyncFromGuide derives or updates a scholarships projection
// row from a guide with content_type='guide' and guide_category='scholarship'.
// It is a no-op for other content types and is idempotent by ( guide_id).
func HandleScholarshipSyncFromGuide(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:scholarship:sync_from_guide")

	if scholarshipSyncer == nil {
		slog.Warn("task:scholarship:sync_from_guide: no syncer registered, skipping")
		return nil
	}

	var payload struct {
		ContentID string `json:"content_id"`
	}

	if err := parsePayload(t, &payload); err != nil {
		return err
	}

	contentID, err := scanUUID(payload.ContentID)
	if err != nil {
		return fmt.Errorf("task:scholarship:sync_from_guide: %w", err)
	}

	if err := scholarshipSyncer.SyncFromContentGuide(ctx, contentID); err != nil {
		return fmt.Errorf("task:scholarship:sync_from_guide: %w", err)
	}

	return nil
}

// HandleScholarshipBackfillGuideStubs creates draft editorial wrappers for
// scholarship projections that predate the stub invariant. Processes one
// batch per invocation; re-enqueue until the sweep reports zero remaining.
func HandleScholarshipBackfillGuideStubs(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:scholarship:backfill_guide_stubs")

	if scholarshipGuideStubBackfiller == nil {
		slog.Warn("task:scholarship:backfill_guide_stubs: no backfiller registered, skipping")
		return nil
	}

	var payload struct {
		BatchSize int32 `json:"batch_size"`
	}

	if err := parsePayload(t, &payload); err != nil {
		return err
	}

	created, err := scholarshipGuideStubBackfiller.BackfillGuideStubs(ctx, payload.BatchSize)
	if err != nil {
		return fmt.Errorf("task:scholarship:backfill_guide_stubs: %w", err)
	}

	slog.Info("task:scholarship:backfill_guide_stubs: batch complete", "created", created)

	return nil
}

// sendNewsletterPage sends the campaign to one page of recipients, marking
// each recipient sent/failed for resumability. Returns (sent, failed).
func sendNewsletterPage(ctx context.Context, writer *gen.Queries, campaignID pgtype.UUID, subject, htmlBody, textBody string, recipients []string) (sent, failed int) {
	// Base URLs are page-invariant — resolving once avoids a
	// system_settings read per recipient (500 rows/page).
	base := resolveBaseURL(ctx)
	apiBase := newsletterAPIBase(base)

	for _, r := range recipients {
		// Generate a per-recipient one-click unsubscribe token + headers.
		unsubURL, headers := newsletterUnsubscribeLink(ctx, base, apiBase, r, "campaign")

		// Native open/click tracking for self-hosted MTA transport
		// (§62) — injected BEFORE the unsubscribe footer so the
		// one-click unsubscribe link is never wrapped by the click
		// tracker (a wrapped POST would miss the unsubscribe endpoint).
		body := injectNewsletterTracking(apiBase, campaignID, r, htmlBody)

		plain := textBody
		if unsubURL != "" {
			body = appendUnsubscribeLink(body, unsubURL)
			if plain != "" {
				plain += "\n\nUnsubscribe: " + unsubURL + "\n"
			}
		}

		if err := sendMarketingEmailText(ctx, r, subject, body, plain, true, headers); err != nil {
			slog.Error("task:newsletter:send: email failed", "recipient", r, "error", err)
			errMsg := err.Error()
			_ = writer.MarkNewsletterRecipientFailed(ctx, gen.MarkNewsletterRecipientFailedParams{
				Error: &errMsg, CampaignID: campaignID, Recipient: r,
			})
			failed++

			continue
		}

		_ = writer.MarkNewsletterRecipientSent(ctx, gen.MarkNewsletterRecipientSentParams{
			CampaignID: campaignID, Recipient: r,
		})
		sent++
	}

	return sent, failed
}

// upsertNewsletterSendState populates send-state 'pending' rows from the
// campaign's own segment (§62, ADR-080 §3). Each upsert mirrors one
// segment's membership rules, so this dispatch is the single source of
// truth for who the campaign mails — and the pending-consume loop gives
// exact crash-resume for every segment. Scoped segments must never fall
// back to 'all' (NL-01); an unknown segment fails the task loudly rather
// than silently broadcasting or silently mailing nobody.
func upsertNewsletterSendState(ctx context.Context, q *gen.Queries, campaign gen.GetNewsletterCampaignForSendRow) error {
	switch campaign.Segment {
	case "all":
		return q.UpsertNewsletterSendState(ctx, campaign.ID)
	case "pro_subscribers":
		return q.UpsertNewsletterSendStatePro(ctx, campaign.ID)
	case "space":
		if !campaign.SegmentID.Valid {
			return fmt.Errorf("segment=space requires segment_id")
		}

		return q.UpsertNewsletterSendStateBySpace(ctx, gen.UpsertNewsletterSendStateBySpaceParams{
			CampaignID: campaign.ID, SegmentID: campaign.SegmentID,
		})
	case "tag":
		if !campaign.SegmentID.Valid {
			return fmt.Errorf("segment=tag requires segment_id")
		}

		return q.UpsertNewsletterSendStateByTag(ctx, gen.UpsertNewsletterSendStateByTagParams{
			CampaignID: campaign.ID, SegmentID: campaign.SegmentID,
		})
	default:
		return fmt.Errorf("unknown segment %q", campaign.Segment)
	}
}

// newsletterBatchSize reads the newsletter.batch_size system_setting
// (§62, default 500). Falls back to 500 on any error.
func newsletterBatchSize(ctx context.Context) int32 {
	if dbPool == nil {
		return 500
	}

	row, err := gen.New(dbPool.Reader).GetSettingValue(ctx, "newsletter.batch_size")
	if err != nil || len(row) == 0 {
		return 500
	}

	n, err := strconv.Atoi(strings.Trim(string(row), `"`))
	if err != nil || n <= 0 {
		return 500
	}

	if n > 5000 {
		n = 5000
	}

	// #nosec G109 // value bounded by MaxPageSize check
	return int32(n) //nolint:gosec // bounded by 5000 cap above
}

// appendUnsubscribeLink appends a one-click unsubscribe footer to the HTML
// body if not already present. The link uses the /unsubscribe?token=TOKEN
// page on the main app (§62 Compliance, ADR-080 §4).
func appendUnsubscribeLink(htmlBody, unsubURL string) string {
	footer := `<p style="margin-top:24px;font-size:11px;color:#888;"><a href="` + unsubURL + `">Unsubscribe</a></p>`

	if strings.Contains(htmlBody, unsubURL) {
		return htmlBody
	}

	if strings.Contains(htmlBody, "</body>") {
		return strings.Replace(htmlBody, "</body>", footer+"</body>", 1)
	}

	return htmlBody + footer
}

// ---------------------------------------------------------------------------
// Low tier handlers
// ---------------------------------------------------------------------------

// HandleDigestEmail sends a digest email summarizing recent activity to a user.
// When called by the cron scheduler with an empty payload, iterates all active users.
func HandleDigestEmail(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:email:send_digest")

	if dbPool == nil {
		slog.Warn("task:email:send_digest: no database, skipping")
		return nil
	}

	var payload struct {
		UserID string `json:"user_id"`

		Email  string `json:"email"`
		Period string `json:"period"` // "daily", "weekly"
	}

	_ = parsePayload(t, &payload) // tolerate empty payload from cron scheduler

	// When a specific user is targeted, send only to that user.
	if payload.UserID != "" && payload.Email != "" {
		period := payload.Period
		if period == "" {
			period = "daily"
		}
		slug := "daily_digest"
		if period == "weekly" {
			slug = "weekly_digest"
		}
		var tmpl *gen.GetEmailTemplateBySlugRow
		tmplRow, tmplErr := gen.New(dbPool.Reader).GetEmailTemplateBySlug(ctx, slug)
		if tmplErr == nil {
			tmpl = &tmplRow
		}
		r := digestRecipient{userID: payload.UserID, email: payload.Email}
		singleBase := resolveBaseURL(ctx)
		return sendDigestToUser(ctx, r, period, tmpl, tmplErr, singleBase, resolveEmailLogoURL(ctx, singleBase))
	}

	// Bulk cron path: when feature.newsletter is live, §62 owns digest
	// delivery (newsletter:digest, weekly — matching the "Weekly digest"
	// settings toggle). This legacy daily task then skips so the same
	// subscriber pool isn't double-mailed (audit NL-15). The §84 Community
	// Digest (digest.enabled → digest:send_email, platform-wide editions)
	// mails that same subscriber pool, so it supersedes the legacy pass
	// identically (audit BUG-022). The task only still serves platforms
	// where both successor pipelines are disabled.
	if featureChecker != nil &&
		(featureChecker.IsEnabled(ctx, "feature.newsletter") ||
			featureChecker.IsEnabled(ctx, "digest.enabled")) {
		slog.Info("task:email:send_digest: successor digest pipeline enabled, skipping bulk pass")
		return nil
	}

	// Cron mode: iterate subscribed users only. §11 catalogs this task as
	// "periodic digest email to subscribed users" — mailing every verified
	// account ignores per-user opt-out (CAN-SPAM/GDPR). Recipients are
	// verified users whose email also has an active, digest-enabled
	// newsletter subscription.
	period := payload.Period
	if period == "" {
		period = "daily"
	}

	digestUsers, err := listDigestSubscribedUsers(ctx)
	if err != nil {
		slog.Error("task:email:send_digest: list users failed", "error", err)
		return err
	}

	// Hoist per-run constants out of the recipient loop (audit NL-16): the
	// DB template row and site base URL are identical for every recipient —
	// fetching them per user was 2 extra queries × N recipients.
	slug := "daily_digest"
	if period == "weekly" {
		slug = "weekly_digest"
	}

	var tmpl *gen.GetEmailTemplateBySlugRow
	tmplRow, tmplErr := gen.New(dbPool.Reader).GetEmailTemplateBySlug(ctx, slug)
	if tmplErr == nil {
		tmpl = &tmplRow
	}
	siteBase := resolveBaseURL(ctx)
	// Per-run constant (audit NL-16): resolve the brand logo once — a
	// per-recipient resolveEmailLogoURL would be 1–2 settings reads × N.
	logoURL := resolveEmailLogoURL(ctx, siteBase)

	sentCount := 0

	for _, u := range digestUsers {
		if err := sendDigestToUser(ctx, u, period, tmpl, tmplErr, siteBase, logoURL); err != nil {
			slog.Error("task:email:send_digest: failed for user", "user_id", u.userID, "error", err)
			continue
		}

		sentCount++
	}

	slog.Info("task:email:send_digest: complete", "sent", sentCount)

	return nil
}

// sendDigestToUser sends a digest email to a single user. tmpl/tmplErr are
// the pre-fetched DB template row for the period (fetched once per bulk run);
// siteBase and logoURL are per-run invariants, likewise hoisted (audit NL-16).
func sendDigestToUser(ctx context.Context, r digestRecipient, period string, tmpl *gen.GetEmailTemplateBySlugRow, tmplErr error, siteBase, logoURL string) error {
	userID, email := r.userID, r.email
	if period == "" {
		period = "daily"
	}

	uid, err := scanUUID(userID)
	if err != nil {
		return fmt.Errorf("invalid user_id: %w", err)
	}

	feedItems, err := gen.New(dbPool.Reader).ListDigestFeedItems(ctx,
		uid,
	)
	if err != nil {
		return fmt.Errorf("fetching feed: %w", err)
	}

	// §14: resolve {{...}} placeholders on digest item titles before
	// template rendering so outbound email never contains raw literals.
	resolveLiterals(ctx, &feedItems)

	// Build digest HTML using html/template for XSS safety.
	digestTmpl, err := template.New("digest").Parse(`<h2>{{.Period}} Digest</h2>
<ul>
{{range .Items}}  <li><strong>{{.Title}}</strong></li>
{{end}}</ul>`)
	if err != nil {
		return fmt.Errorf("parsing digest template: %w", err)
	}

	type digestData struct {
		Period string
		Items  []struct{ Title string }
	}

	var items []struct{ Title string }

	itemCount := 0

	for _, fi := range feedItems {
		items = append(items, struct{ Title string }{Title: fi.Title})
		itemCount++
	}

	if itemCount == 0 {
		return nil
	}

	var body strings.Builder
	if err := digestTmpl.Execute(&body, digestData{
		Period: cases.Title(language.English).String(period),
		Items:  items,
	}); err != nil {
		return fmt.Errorf("rendering digest template: %w", err)
	}

	// ADR-055: render against the pre-fetched daily_digest/weekly_digest DB
	// template — the seeded layout wraps {{.DigestContent}} around the items
	// list. The inline list above becomes the fallback body when the
	// template is absent/inactive. (Slug kept for fallback/builtin lookup.)
	slug := "daily_digest"
	if period == "weekly" {
		slug = "weekly_digest"
	}

	logoDarkURL := resolveEmailLogoDarkURL(ctx, siteBase)
	templateVars := map[string]any{
		"digest_content": body.String(),
		"site_url":       siteBase,
		"support_url":    strings.TrimRight(siteBase, "/") + "/contact",
		"logo_url":       logoURL,
		"logo_dark_url":  logoDarkURL,
		"period":         period,
	}
	// The bulk path supplies the username from the recipients join; a
	// targeted single-user send may not — resolve lazily only then.
	if r.username != "" {
		templateVars["user_name"] = r.username
	} else if dbPool != nil {
		if u, gerr := gen.New(dbPool.Reader).GetUserByID(ctx, uid); gerr == nil {
			templateVars["user_name"] = u.Username
		}
	}

	subject, htmlBody, textBody, isHTML := renderEmailTemplateRow(ctx, tmpl, tmplErr, emailSendPayload{
		TemplateSlug: slug,
		TemplateData: templateVars,
	}, fmt.Sprintf("Your %s Digest", cases.Title(language.English).String(period)), digestFallbackBody(body.String(), logoURL, logoDarkURL, siteBase, brand.Get()), true)

	// Bulk subscriber digest is marketing-category mail (ADR-015/ADR-080)
	// and must carry List-Unsubscribe headers. The HTML <a> footer only
	// applies to HTML bodies; a plain-text template override gets a bare
	// URL line instead.
	unsubURL, unsubHeaders := newsletterUnsubscribeLink(ctx, siteBase, newsletterAPIBase(siteBase), email, "digest")
	if unsubURL != "" {
		if isHTML {
			htmlBody = appendUnsubscribeLink(htmlBody, unsubURL)
			if textBody != "" {
				textBody += "\n\nUnsubscribe: " + unsubURL + "\n"
			}
		} else {
			htmlBody += "\n\nUnsubscribe: " + unsubURL + "\n"
		}
	}

	if err := sendMarketingEmailText(ctx, email, subject, htmlBody, textBody, isHTML, unsubHeaders); err != nil {
		return fmt.Errorf("sending email: %w", err)
	}

	slog.Info("task:email:send_digest: sent", "user_id", userID, "items", itemCount)

	return nil
}

func baseURLFromTask(t *asynq.Task) string {
	var payload struct {
		BaseURL string `json:"base_url"`
	}

	_ = parsePayload(t, &payload)

	if payload.BaseURL != "" {
		return payload.BaseURL
	}

	return resolveBaseURL(context.Background())
}

// HandleSitemapGenerate invalidates the cached sitemap XML for the platform.
// The live HTTP handlers (internal/seo) render the sitemap index and every
// sub-sitemap on demand and cache them in Valkey (jc:cache:sitemap:{}:{type},
// 1h TTL). This task's only job is to drop the stale cache so the next
// crawler request re-renders fresh XML — run daily and on significant content
// events. The previous static-file write to JC_SITEMAP_DIR was removed: no
// route served that directory and its flat urlset had drifted from the live
// sitemapindex (missing SkipWordGate and every non-content sub-sitemap).
// Ref: japaconnect-engineering/sections/26-seo-performance.md.
func HandleSitemapGenerate(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:sitemap:generate")

	seo.InvalidateSitemapCache(ctx, rdb)

	return nil
}

// HandleRSSRegenerate regenerates the RSS feed for published content.
func HandleRSSRegenerate(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:rss_regenerate")

	if dbPool == nil {
		slog.Warn("task:rss_regenerate: no database, skipping")
		return nil
	}

	baseURL := baseURLFromTask(t)
	if baseURL == "" {
		slog.Warn("task:rss_regenerate: no base_url, skipping")
		return nil
	}

	generateRSSForPlatform(ctx, baseURL)

	return nil
}

// rssFeedLimit is the number of items returned per feed. Matches
// internal/rss.defaultFeedLimit. RSS-008: previously hardcoded as 20 inline.
const rssFeedLimit = 20

// generateRSSForPlatform generates the RSS feed for a single platform using the
// shared sqlc query (ListRSSFeedItems — the same one internal/rss uses for
// live requests) and caches the rendered XML in Valkey under
// jc:cache:feed:rss with a 1-hour TTL (VALKEY-002 compliance).
// The live /feed.xml route can read from this cache to avoid a DB hit on
// every request. Writing to a local file is removed — it was not
// multi-platform safe.
// // RSS-001: also generates a blog-only feed (ListPublishedPostsForRSS) into
// jc:cache:feed:rss:blog so /api/v1/blog/feed.xml doesn't serve
// non-blog content from the universal cache.
// // RSS-011: uses the shared internal/rss/model subpackage for the XML model
// and rendering helpers — no more local copies that can drift (this drift
// caused RSS-003: the old local formatRSSTime didn't check IsZero).
func generateRSSForPlatform(ctx context.Context, baseURL string) {
	q := gen.New(dbPool.Reader)

	rows, err := q.ListRSSFeedItems(ctx,

		rssFeedLimit,
	)
	if err != nil {
		slog.Error("task:rss_regenerate: failed to list content", "error", err)
		return
	}

	// §14: resolve {{...}} placeholders on titles/bodies before item mapping
	// so the cached feed never contains raw literals.
	resolveLiterals(ctx, &rows)

	items := make([]rssmodel.Item, 0, len(rows))
	for _, row := range rows {
		// §42: drop content types whose feature flag is off — the cached
		// universal feed is a shared document, so a disabled feature must
		// not keep advertising content whose routes 404.
		if flag, ok := rssmodel.ContentTypeFeatureFlag[row.ContentType]; ok && featureChecker != nil && !featureChecker.IsEnabled(ctx, flag) {
			continue
		}
		items = append(items, rssmodel.ItemFromRow(
			row.ID, row.Title, row.Slug, row.BodyHtml, row.Body,
			row.Username, row.PublishedAt, row.CreatedAt, baseURL, rssmodel.LinkPathFor(row.ContentType),
		))
	}

	xmlBytes := rssmodel.Render(siteName, baseURL, siteName+" — latest content", "en", baseURL+"/feed.xml", items)

	cacheKey := valkey.MustKey("cache:feed:rss")
	if rdb != nil {
		if err := rdb.Set(ctx, cacheKey, string(xmlBytes), time.Hour).Err(); err != nil {
			slog.Error("task:rss_regenerate: failed to cache feed", "error", err)
		}
	} else {
		slog.Warn("task:rss_regenerate: no redis client, feed not cached")
	}

	slog.Info("task:rss_regenerate: feed cached", "item_count", len(items), "cache_key", cacheKey)

	// RSS-001: generate the blog-only feed into a separate cache key so
	// /api/v1/blog/feed.xml doesn't serve non-blog content from the
	// universal cache. Uses ListPublishedPostsForRSS (content_type=blog_post,
	// auto_hidden=false) — the same query the live blog handler falls back
	// to on a cache miss.
	generateBlogRSSForPlatform(ctx, q, baseURL)

	// Also warm the forum feed — it's a singleton like universal/blog, so
	// readers never pay the write-on-miss DB cost after each TTL expiry and
	// deletions drop out on schedule, not just on the next request.
	generateForumRSSForPlatform(ctx, q, baseURL)

	// And every per-content-type feed (model.TypeFeeds registry).
	for _, tf := range rssmodel.TypeFeeds() {
		generateTypeRSSForPlatform(ctx, q, baseURL, tf)
	}
}

// generateTypeRSSForPlatform generates one per-type feed
// (ListRSSFeedItemsByContentType — the same query the live
// /{prefix}/feed.xml handler uses) and caches it under
// jc:cache:feed:rss:type:{content_type} (1hr TTL).
func generateTypeRSSForPlatform(ctx context.Context, q *gen.Queries, baseURL string, tf rssmodel.TypeFeed) {
	rows, err := q.ListRSSFeedItemsByContentType(ctx, gen.ListRSSFeedItemsByContentTypeParams{
		ContentType: tf.ContentType,
		PageLimit:   rssFeedLimit,
	})
	if err != nil {
		slog.Error("task:rss_regenerate: failed to list type feed items", "content_type", tf.ContentType, "error", err)
		return
	}

	// §14: resolve {{...}} placeholders before item mapping.
	resolveLiterals(ctx, &rows)

	items := make([]rssmodel.Item, 0, len(rows))
	for _, row := range rows {
		items = append(items, rssmodel.ItemFromRow(
			row.ID, row.Title, row.Slug, row.BodyHtml, row.Body,
			row.Username, row.PublishedAt, row.CreatedAt, baseURL, rssmodel.LinkPathFor(row.ContentType),
		))
	}

	xmlBytes := rssmodel.Render(
		siteName+" — "+tf.Label,
		baseURL+"/"+tf.Prefix,
		"Latest "+strings.ToLower(tf.Label)+" on "+siteName+".",
		"en",
		baseURL+"/"+tf.Prefix+"/feed.xml",
		items,
	)

	cacheKey := valkey.MustKey("cache:feed:rss:type:%s", tf.ContentType)
	if rdb != nil {
		if err := rdb.Set(ctx, cacheKey, string(xmlBytes), time.Hour).Err(); err != nil {
			slog.Error("task:rss_regenerate: failed to cache type feed", "content_type", tf.ContentType, "error", err)
		}
	}

	slog.Info("task:rss_regenerate: type feed cached", "content_type", tf.ContentType, "item_count", len(items), "cache_key", cacheKey)
}

// generateForumRSSForPlatform generates the forum feed
// (ListRSSForumFeedItems — the same query the live /forum/feed.xml handler
// uses) and caches it under jc:cache:feed:rss:forum (1hr TTL).
func generateForumRSSForPlatform(ctx context.Context, q *gen.Queries, baseURL string) {
	rows, err := q.ListRSSForumFeedItems(ctx, rssFeedLimit)
	if err != nil {
		slog.Error("task:rss_regenerate: failed to list forum threads", "error", err)
		return
	}

	// §14: resolve {{...}} placeholders before item mapping.
	resolveLiterals(ctx, &rows)

	items := make([]rssmodel.Item, 0, len(rows))
	for _, row := range rows {
		items = append(items, rssmodel.ItemFromRow(
			row.ID, row.Title, row.Slug, row.BodyHtml, row.Body,
			row.Username, row.PublishedAt, row.CreatedAt, baseURL, "/thread/",
		))
	}

	xmlBytes := rssmodel.Render(
		siteName+" — Forum",
		baseURL+"/thread",
		"Latest discussions from the "+siteName+" community forum.",
		"en",
		baseURL+"/thread/feed.xml",
		items,
	)

	cacheKey := valkey.MustKey("cache:feed:rss:forum")
	if rdb != nil {
		if err := rdb.Set(ctx, cacheKey, string(xmlBytes), time.Hour).Err(); err != nil {
			slog.Error("task:rss_regenerate: failed to cache forum feed", "error", err)
		}
	}

	slog.Info("task:rss_regenerate: forum feed cached", "item_count", len(items), "cache_key", cacheKey)
}

// generateBlogRSSForPlatform generates the blog-only RSS feed and caches it
// under jc:cache:feed:rss:blog (1hr TTL).
func generateBlogRSSForPlatform(ctx context.Context, q *gen.Queries, baseURL string) {
	rows, err := q.ListPublishedPostsForRSS(ctx,

		rssFeedLimit,
	)
	if err != nil {
		slog.Error("task:rss_regenerate: failed to list blog posts", "error", err)
		return
	}

	// §14: resolve {{...}} placeholders on titles/bodies before item mapping.
	resolveLiterals(ctx, &rows)

	items := make([]rssmodel.Item, 0, len(rows))

	for _, p := range rows {
		pubDate := rssmodel.FormatTime(p.PublishedAt)
		if pubDate == "" {
			pubDate = rssmodel.FormatTime(p.CreatedAt)
		}

		desc := rssmodel.HTMLToTextExcerpt(p.BodyHtml, rssmodel.ExcerptMaxRunes)
		if desc == "" && p.Body != "" {
			desc = rssmodel.ExcerptFromBody(p.Body)
		}

		items = append(items, rssmodel.Item{
			Title:       p.Title,
			Link:        baseURL + "/blog/" + p.Slug,
			GUID:        rssmodel.NewGUID(rssmodel.GUIDFromID(p.ID), false),
			Description: desc,
			PubDate:     pubDate,
		})
	}

	xmlBytes := rssmodel.Render(
		siteName+" Blog",
		baseURL+"/blog",
		siteName+" Blog — latest posts",
		"en-us",
		baseURL+"/blog/feed.xml",
		items,
	)

	cacheKey := valkey.MustKey("cache:feed:rss:blog")
	if rdb != nil {
		if err := rdb.Set(ctx, cacheKey, string(xmlBytes), time.Hour).Err(); err != nil {
			slog.Error("task:rss_regenerate: failed to cache blog feed", "error", err)
		}
	}

	slog.Info("task:rss_regenerate: blog feed cached", "item_count", len(items), "cache_key", cacheKey)
}

// runProcWithCapture is the shared skeleton for the GDPR / platform-data
// tasks: skip when the processor is unregistered, parse the payload into a
// string map, scan the named UUID field, then invoke fn with the scanned ID
// and its raw string. fn is responsible for errpkg.CaptureException on
// processor failure.
func runProcWithCapture(ctx context.Context, t *asynq.Task, taskName string, registered bool, idField, idLabel string, fn func(ctx context.Context, id pgtype.UUID, raw string) error) error {
	if !registered {
		slog.Warn("task:" + taskName + ": no processor registered, skipping")
		return nil
	}

	var p map[string]string
	if err := parsePayload(t, &p); err != nil {
		slog.Error("task:"+taskName+": invalid payload", "error", err)
		return err
	}

	raw := p[idField]

	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		slog.Error("task:"+taskName+": invalid "+idLabel, "error", err)
		return err
	}

	return fn(ctx, id, raw)
}

// HandleDataExport generates a GDPR data export archive for a user.
func HandleDataExport(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:data:export_user_data")

	return runProcWithCapture(ctx, t, "data:export_user_data", gdprProcessor != nil, "request_id", "request_id",
		func(ctx context.Context, id pgtype.UUID, raw string) error {
			if err := gdprProcessor.ProcessDataExport(ctx, id.Bytes); err != nil {
				errpkg.CaptureException(fmt.Errorf("gdpr data export failed (request=%s): %w", raw, err))
				return err
			}

			return nil
		})
}

// HandlePlatformDataExport generates a platform-wide data export file
// (Section 67). The payload carries export_id + .
func HandlePlatformDataExport(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:platform:data_export")

	return runProcWithCapture(ctx, t, "platform:data_export", platformDataExportProcessor != nil, "export_id", "export_id",
		func(ctx context.Context, id pgtype.UUID, raw string) error {
			if err := platformDataExportProcessor.ProcessExport(ctx, id); err != nil {
				errpkg.CaptureException(fmt.Errorf("platform data export failed (export=%s): %w", raw, err))
				return err
			}

			return nil
		})
}

// HandlePlatformDataImport processes a platform-wide data import file
// (Section 67). The payload carries import_id + .
func HandlePlatformDataImport(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:platform:data_import")

	return runProcWithCapture(ctx, t, "platform:data_import", platformDataImportProcessor != nil, "import_id", "import_id",
		func(ctx context.Context, id pgtype.UUID, raw string) error {
			if err := platformDataImportProcessor.ProcessImport(ctx, id); err != nil {
				errpkg.CaptureException(fmt.Errorf("platform data import failed (import=%s): %w", raw, err))
				return err
			}

			return nil
		})
}

// HandleAccountDeletionCleanup performs the final cleanup after an account deletion request.
func HandleAccountDeletionCleanup(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:account:deletion_cleanup")

	return runProcWithCapture(ctx, t, "account:deletion_cleanup", gdprProcessor != nil, "request_id", "request_id",
		func(ctx context.Context, id pgtype.UUID, raw string) error {
			if err := gdprProcessor.ProcessAccountDeletion(ctx, id.Bytes); err != nil {
				errpkg.CaptureException(fmt.Errorf("gdpr account deletion failed (request=%s): %w", raw, err))
				return err
			}

			return nil
		})
}

// HandleAdEventIngest ingests an ad impression or click event for analytics.
func HandleAdEventIngest(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:ad:ingest_event_batch")

	queries, err := requireDB()
	if err != nil {
		slog.Warn("task:ad:ingest_event_batch: no database, skipping", "error", err)
		return nil
	}

	var payload struct {
		CampaignID string `json:"campaign_id"`
		UserID     string `json:"user_id"`    // may be empty for guest events
		EventType  string `json:"event_type"` // "impression", "click", "conversion"
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:ad:ingest_event_batch: invalid payload", "error", err)
		return err
	}

	// Drop unknown event types instead of letting them fail the
	// ad_events_event_type_check constraint and retry to dead-letter.
	switch payload.EventType {
	case "impression", "click", "conversion":
	default:
		slog.Warn("task:ad:ingest_event_batch: unknown event_type, dropping", "event_type", payload.EventType)
		return nil
	}

	campaignID, err := scanUUID(payload.CampaignID)
	if err != nil {
		return fmt.Errorf("task:ad:ingest_event_batch: %w", err)
	}

	// user_id is nullable — guest events have no user_id in the payload.
	var userID pgtype.UUID
	if payload.UserID != "" {
		userID, err = scanUUID(payload.UserID)
		if err != nil {
			return fmt.Errorf("task:ad:ingest_event_batch: %w", err)
		}
	}

	if _, err := queries.InsertAdEvent(ctx, gen.InsertAdEventParams{
		CampaignID: campaignID,
		UserID:     userID,
		EventType:  payload.EventType,
		OccurredAt: pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true},
	}); err != nil {
		// FK violation (deleted or bogus campaign_id) — dropping is correct;
		// retrying can never succeed and only fills the dead-letter queue.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			slog.Warn("task:ad:ingest_event_batch: dropping event for unknown campaign", "campaign_id", payload.CampaignID)
			return nil
		}

		slog.Error("task:ad:ingest_event_batch: failed to insert event", "campaign_id", payload.CampaignID, "error", err)

		return err
	}

	// Ref: sections/25-ad-placement.md (Amendment) — daily rollup written at
	// ingest time so ad_analytics_daily is populated. Conversion events stay
	// in ad_events only (ad_analytics_daily has no conversions column; they
	// are counted by GetCampaignStats). Rollup failures are logged, never
	// fatal — the raw event is already stored.
	if payload.EventType == "impression" || payload.EventType == "click" {
		campaign, err := queries.GetAdCampaignByID(ctx, campaignID)
		if err != nil {
			slog.Warn("task:ad:ingest_event_batch: campaign lookup for rollup failed", "campaign_id", payload.CampaignID, "error", err)
			return nil
		}

		var impressions, clicks int32
		switch payload.EventType {
		case "impression":
			impressions = 1
		case "click":
			clicks = 1
		}

		if _, err := queries.UpsertAdAnalyticsDaily(ctx, gen.UpsertAdAnalyticsDailyParams{
			CampaignID:  campaignID,
			SlotTypeID:  campaign.SlotTypeID,
			Date:        pgtype.Date{Time: time.Now().UTC(), Valid: true},
			Impressions: impressions,
			Clicks:      clicks,
			Spent:       0,
		}); err != nil {
			slog.Warn("task:ad:ingest_event_batch: rollup upsert failed", "campaign_id", payload.CampaignID, "error", err)
		}
	}

	slog.Info("task:ad:ingest_event_batch: event recorded", "campaign_id", payload.CampaignID, "event_type", payload.EventType)

	return nil
}

// HandleAdsAccrueSpendDaily accrues daily flat-rate spend for active ad
// campaigns and auto-ends campaigns that are exhausted or past end_date
// (§25 amendment). Idempotency is per-campaign via
// ad_campaigns.last_accrual_date — a retried run no-ops only on campaigns
// already accrued today (AccrueCampaignSpend returns ErrNoRows) and still
// runs the end-of-campaign check for them, so a partial earlier run is
// completed rather than skipped. Org-owned (self-serve) campaigns get their
// unused escrow refunded through the existing ads:refund_campaign_credits
// task.
func HandleAdsAccrueSpendDaily(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:ad:accrue_spend_daily")

	queries, err := requireDB()
	if err != nil {
		slog.Warn("task:ad:accrue_spend_daily: no database, skipping", "error", err)
		return nil
	}

	now := time.Now().UTC()

	campaigns, err := queries.ListActiveFlatRateCampaigns(ctx)
	if err != nil {
		return fmt.Errorf("task:ad:accrue_spend_daily: %w", err)
	}

	for _, c := range campaigns {
		updated, err := queries.AccrueCampaignSpend(ctx, c.ID)

		switch {
		case errors.Is(err, pgx.ErrNoRows):
			// Already accrued today — the end check still runs with the
			// freshly listed row in case an earlier partial run accrued
			// without reaching it.
			updated = c
		case err != nil:
			slog.Warn("task:ad:accrue_spend_daily: accrual failed", "campaign_id", c.ID.String(), "error", err)
			continue
		default:
			// Record the accrued spend in the daily rollup (flat_rate=0
			// accrues nothing — those rows are only listed for the
			// end-date sweep).
			if updated.FlatRate > 0 {
				if _, err := queries.UpsertAdAnalyticsDaily(ctx, gen.UpsertAdAnalyticsDailyParams{
					CampaignID:  c.ID,
					SlotTypeID:  updated.SlotTypeID,
					Date:        pgtype.Date{Time: now, Valid: true},
					Impressions: 0,
					Clicks:      0,
					Spent:       int64(updated.FlatRate),
				}); err != nil {
					slog.Warn("task:ad:accrue_spend_daily: rollup upsert failed", "campaign_id", c.ID.String(), "error", err)
				}
			}
		}

		expired := updated.EndDate.Valid && updated.EndDate.Time.Before(now)
		exhausted := (updated.BudgetCredits > 0 && updated.Spent >= int64(updated.BudgetCredits)) ||
			(updated.Budget != nil && updated.Spent >= *updated.Budget)

		if !expired && !exhausted {
			continue
		}

		if _, err := queries.UpdateAdCampaignStatus(ctx, gen.UpdateAdCampaignStatusParams{ID: c.ID, Status: "ended"}); err != nil {
			slog.Warn("task:ad:accrue_spend_daily: end failed", "campaign_id", c.ID.String(), "error", err)
			continue
		}

		// Self-serve campaigns refund unused escrow via the existing task
		// (§61). Fire-and-forget per Rule 8.
		if updated.OrganizationID.Valid && taskEnqueuer != nil {
			payload, _ := json.Marshal(map[string]string{"campaign_id": c.ID.String()})
			if err := taskEnqueuer.Enqueue(TypeAdsRefundCampaignCredits, payload); err != nil {
				slog.Warn("task:ad:accrue_spend_daily: refund enqueue failed", "campaign_id", c.ID.String(), "error", err)
			}
		}
	}

	return nil
}

// HandleMaintenanceUpdateVelocityScores recalculates spam velocity scores for recent content.
func HandleMaintenanceUpdateVelocityScores(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:maintenance:update_velocity_scores")

	if dbPool == nil {
		slog.Warn("task:maintenance:update_velocity_scores: no database, skipping")
		return nil
	}

	var payload struct{}

	// Payload is optional — scheduler sends nil. Parse without failing.
	_ = parsePayload(t, &payload)

	// Update velocity scores for recently active content.
	// Velocity = (reaction_count * 2 + comment_count + view_count / 100) /
	// (hours_since_publish + 2 ^ gravity) — +2 smoothing per §32 (ALG-001).
	// gravity is hot-reloadable via feed.velocity.gravity (default 1.8);
	// window via feed.velocity_window_days (default 30).
	gravity := 1.8
	windowDays := int32(30)
	if appSettings != nil {
		gravity = appSettings.GetFloatOr(ctx, "feed.velocity.gravity", 1.8)
		windowDays = int32(appSettings.GetIntOr(ctx, "feed.velocity_window_days", 30)) // #nosec G115
	}

	q := gen.New(dbPool.Writer)
	if err := q.UpdateVelocityScores(ctx, gen.UpdateVelocityScoresParams{
		Gravity:    gravity,
		WindowDays: windowDays,
	}); err != nil {
		slog.Error("task:maintenance:update_velocity_scores: failed to update scores", "error", err)
	}

	slog.Info("task:maintenance:update_velocity_scores: complete")

	return nil
}

// HandleMaintenanceCheckSLABreaches checks for tickets that have breached their SLA deadlines.
func HandleMaintenanceCheckSLABreaches(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:maintenance:check_sla_breaches")

	if dbPool == nil {
		slog.Warn("task:maintenance:check_sla_breaches: no database, skipping")
		return nil
	}

	var payload struct{}

	// Payload is optional — scheduler sends nil. Parse without failing.
	_ = parsePayload(t, &payload)

	breachCount := 0
	autoClosedCount := 0

	// Find tickets where SLA has been breached.
	breaches, err := gen.New(dbPool.Reader).ListSLABreachedTickets(ctx)
	if err != nil {
		slog.Error("task:maintenance:check_sla_breaches: query failed", "error", err)
		return err
	}

	for _, b := range breaches {
		slog.Warn("task:maintenance:check_sla_breaches: SLA breach detected", "ticket_id", b.ID.String(), "subject", b.Subject, "sla_breach_at", b.SlaBreachAt.Time)

		breachCount++

		// Create an in-app notification for the assigned agent.
		// Ref: japaconnect-engineering/sections/38-ticket-system.md (SLA Tracking)
		if b.AssignedTo.Valid {
			title := "SLA breached: " + b.Subject
			bodyStr := fmt.Sprintf("Ticket %s has breached its SLA deadline.", b.ID.String())
			actionURL := "/admin/tickets/" + b.ID.String()
			actorType := "system"
			subjectType := "ticket"

			// The sweep runs every 15 minutes — dedup on the breach itself:
			// skip when an alert for this ticket already exists inside the
			// window since sla_breach_at (an sla_breach_at update starts a
			// new window → a fresh breach re-alerts). Days=ceil(age), min 1.
			daysSinceBreach := int32(math.Ceil(time.Since(b.SlaBreachAt.Time).Hours() / 24))
			if daysSinceBreach < 1 {
				daysSinceBreach = 1
			}

			notified, nErr := gen.New(dbPool.Reader).ExistsRecentNotificationBySubject(ctx, gen.ExistsRecentNotificationBySubjectParams{
				RecipientID:      b.AssignedTo,
				NotificationType: "ticket_sla_breached",
				SubjectType:      &subjectType,
				SubjectID:        b.ID,
				Days:             daysSinceBreach,
			})
			if nErr != nil {
				slog.Error("task:maintenance:check_sla_breaches: dedup check failed", "ticket_id", b.ID.String(), "error", nErr)
			} else if notified {
				continue
			}

			// BUG-030: route through NotificationCreator so the effective
			// preference gate, WS event, badge invalidation, and push/email
			// fan-out apply — a bare insert silently delivered none of them.
			if notificationCreator != nil {
				if nErr := notificationCreator.CreateNotification(ctx, b.AssignedTo,
					"ticket_sla_breached", actorType, pgtype.UUID{},
					subjectType, b.ID, title, bodyStr, actionURL); nErr != nil {
					slog.Error("task:maintenance:check_sla_breaches: failed to create notification", "ticket_id", b.ID.String(), "error", nErr)
				}
			}
		}
	}

	// Auto-close resolved tickets older than tickets.auto_close_resolved_days
	// (system_settings, default 7). Ref: conventions/system-settings-catalog.md.
	autoCloseDays := 7
	if appSettings != nil {
		autoCloseDays = appSettings.GetIntOr(ctx, "tickets.auto_close_resolved_days", 7)
	}

	daysStr := strconv.Itoa(autoCloseDays)

	closed, err := gen.New(dbPool.Writer).AutoCloseResolvedTickets(ctx,

		&daysStr,
	)
	if err != nil {
		slog.Error("task:maintenance:check_sla_breaches: auto-close failed", "error", err)
	} else if closed > 0 {
		slog.Info("task:maintenance:check_sla_breaches: auto-closed resolved tickets", "count", closed, "days_threshold", autoCloseDays)

		autoClosedCount += int(closed)
	}

	slog.Info("task:maintenance:check_sla_breaches: complete", "breached_count", breachCount, "auto_closed_count", autoClosedCount)

	return nil
}

// HandleMaintenanceUpdateGeoIPDB downloads and updates the GeoIP database.
func HandleMaintenanceUpdateGeoIPDB(_ context.Context, _ *asynq.Task) error {
	slog.Info("task:maintenance:update_geoip_db")

	if geoipUpdater == nil {
		slog.Warn("task:maintenance:update_geoip_db: updater not registered, skipping")
		return nil
	}

	if err := geoipUpdater.DownloadAndUpdate(); err != nil {
		// JC_MAXMIND_LICENSE_KEY not set is a config issue, not a task failure.
		// Skip gracefully to avoid burning retries in the DLQ.
		if strings.Contains(err.Error(), "JC_MAXMIND_LICENSE_KEY is not set") {
			slog.Warn("task:maintenance:update_geoip_db: license key not configured, skipping")
			return nil
		}

		slog.Error("task:maintenance:update_geoip_db: update failed", "error", err)

		return fmt.Errorf("geoip database update: %w", err)
	}

	slog.Info("task:maintenance:update_geoip_db: update complete")

	return nil
}

// HandleSpaceAutoPopulate auto-populates a space with recommended content based on its tags.
func HandleSpaceAutoPopulate(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:space:auto_populate")

	if spaceAutoPopulateProcessor == nil {
		slog.Warn("task:space:auto_populate: no space auto-populate processor registered, skipping")
		return nil
	}

	var payload struct {
		SpaceID string `json:"space_id"`
	}

	if err := parsePayloadOrSkip(t, &payload); err != nil {
		slog.Error("task:space:auto_populate: invalid payload", "error", err)
		return err
	}

	if err := spaceAutoPopulateProcessor.AutoPopulateSpace(ctx, payload.SpaceID); err != nil {
		slog.Error("task:space:auto_populate: failed", "space_id", payload.SpaceID, "error", err)
		return err
	}

	slog.Info("task:space:auto_populate: completed", "space_id", payload.SpaceID)

	return nil
}

// HandleAnalyticsRefreshViews refreshes the materialized analytics view counts.
func HandleAnalyticsRefreshViews(ctx context.Context, _ *asynq.Task) error {
	slog.Info("task:analytics:refresh_views")

	if analyticsProcessor == nil {
		slog.Warn("task:analytics:refresh_views: no analytics processor registered, skipping")
		return nil
	}

	return analyticsProcessor.RefreshViews(ctx)
}

// HandleSecurityScan runs a periodic security scan on uploaded media and
// triggers the analytics security scan (failed-login spikes, SLA breaches,
// stale tokens) that populates security_scan_results for the control panel.
func HandleSecurityScan(ctx context.Context, t *asynq.Task) error {
	_ = t

	slog.Info("task:security:scan")

	if dbPool == nil {
		slog.Warn("task:security:scan: no database, skipping")
		return nil
	}

	scanPlatformSecurity(ctx)

	slog.Info("task:security:scan: complete")

	return nil
}

// scanPlatformSecurity runs the security scan for a single platform: the
// analytics scan (populating security_scan_results) then the ClamAV media
// scan via the moderation processor. Per-platform failures are logged and do
// not abort the sweep.
func scanPlatformSecurity(ctx context.Context) {
	// 1. Run the analytics security scan (populates security_scan_results).
	if analyticsProcessor != nil {
		if err := analyticsProcessor.RunSecurityScan(ctx); err != nil {
			slog.Error("task:security:scan: analytics scan failed", "error", err)
		}
	}

	// 2. Scan uploaded media via ClamAV (existing behaviour).
	mediaRows, err := gen.New(dbPool.Reader).ListMediaForScanning(ctx)
	if err != nil {
		slog.Error("task:security:scan: media query failed", "error", err)
		return
	}

	scanCount := 0

	for _, mr := range mediaRows {
		if moderationProcessor != nil {
			if err := moderationProcessor.ScanContent(ctx, "media", mr.ID.String()); err != nil {
				slog.Error("task:security:scan: media scan enqueue failed", "media_id", mr.ID.String(), "error", err)
			} else {
				scanCount++
			}
		}
	}

	slog.Info("task:security:scan: platform complete", "media_scanned", scanCount)
}

// HandleMaintenanceRegenerateLLMsTxt regenerates the llms.txt file for the platform.
// The handler invalidates the Valkey cache keys (jc:llms_txt and
// jc:llms_full_txt) so the next request to /llms.txt or /llms-full.txt
// regenerates the content from the database via bots.LLMsHandler.
// Ref: japaconnect-engineering/sections/43-bot-crawler-management.md.
func HandleMaintenanceRegenerateLLMsTxt(ctx context.Context, _ *asynq.Task) error {
	slog.Info("task:maintenance:regenerate_llms_txt")

	if rdb == nil {
		slog.Warn("task:maintenance:regenerate_llms_txt: no redis client, skipping")
		return nil
	}

	keys := []string{
		valkey.MustKey("llms_txt"),
		valkey.MustKey("llms_full_txt"),
		valkey.MustKey("robots_txt"),
	}

	for _, key := range keys {
		if err := rdb.Del(ctx, key).Err(); err != nil {
			slog.Warn("task:maintenance:regenerate_llms_txt: failed to delete cache key", "key", key, "error", err)
		}
	}

	slog.Info("task:maintenance:regenerate_llms_txt: invalidated caches")

	return nil
}

// HandleAcademyIssueCertificate issues a completion certificate for a learning track.
func HandleAcademyIssueCertificate(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:academy:issue_certificate")

	return procTask(ctx, t, "academy:issue_certificate", academyProcessor != nil, nil,
		func(ctx context.Context, _ []pgtype.UUID, p map[string]string) error {
			if err := academyProcessor.IssueCertificate(ctx, p["user_id"], p["track_id"], p["course_name"]); err != nil {
				slog.Error("task:academy:issue_certificate: failed", "user_id", p["user_id"], "track_id", p["track_id"], "error", err)
				return err
			}

			slog.Info("task:academy:issue_certificate: certificate issued", "user_id", p["user_id"], "track_id", p["track_id"], "course_name", p["course_name"])

			// ADR-055: notify the recipient via the certificate_issued
			// template. Best-effort — a lookup/enqueue failure does not
			// fail the certificate task.
			if uid, uerr := scanUUID(p["user_id"]); uerr == nil && dbPool != nil {
				if u, eerr := gen.New(dbPool.Reader).GetUserByID(ctx, uid); eerr == nil && u.Email != "" {
					// Deep-link the issued certificate itself rather than
					// the certificates index — the recipient's first click
					// should land on their credential.
					certURL := resolveBaseURL(ctx) + "/academy/certificates"
					if tkid, terr := scanUUID(p["track_id"]); terr == nil {
						if cert, cerr := gen.New(dbPool.Reader).GetAcademyCertificate(ctx, gen.GetAcademyCertificateParams{
							UserID: uid, TrackID: tkid,
						}); cerr == nil && cert.ID.Valid {
							certURL = resolveBaseURL(ctx) + "/academy/certificates/" + cert.ID.String()
						}
					}
					enqueueTemplatedEmail(u.Email, "certificate_issued", map[string]any{
						"user_name":       u.Username,
						"course_name":     p["course_name"],
						"certificate_url": certURL,
					})
				}
			}

			return nil
		})
}

// enqueueTemplatedEmail enqueues an email:send task resolved through the
// ADR-055 DB-template chain (slug + template_data). Fire-and-forget —
// failures are logged by the enqueuer call site. No subject/body is passed:
// the worker resolves them from the template (or its builtin fallback).
func enqueueTemplatedEmail(to, slug string, data map[string]any) {
	if taskEnqueuer == nil {
		return
	}

	payload, _ := json.Marshal(map[string]any{
		"to":            to,
		"template_slug": slug,
		"template_data": data,
	})
	if err := taskEnqueuer.Enqueue(TypeEmailSend, payload); err != nil {
		slog.Error("enqueueTemplatedEmail: failed", "slug", slug, "to", to, "error", err)
	}
}

// HandleDBManualVacuum runs a manual VACUUM on high-churn database tables.
func HandleDBManualVacuum(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:db:manual_vacuum")

	if dbPool == nil {
		slog.Warn("task:db:manual_vacuum: no database, skipping")
		return nil
	}

	// Versioned payload: Version 1 is the current shape. A Version of 0
	// is accepted for backward compatibility with any in-flight tasks
	// queued before the version field was added.
	var payload struct {
		Version   int    `json:"version"`    // payload schema version (current: 1)
		TableName string `json:"table_name"` // optional: specific table to vacuum
		Full      bool   `json:"full"`       // VACUUM FULL vs regular
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:db:manual_vacuum: invalid payload", "error", err)
		return err
	}

	if err := dbPool.Vacuum(ctx, payload.TableName, payload.Full); err != nil {
		slog.Error("task:db:manual_vacuum: vacuum failed", "error", err)
		return err
	}

	slog.Info("task:db:manual_vacuum: vacuum complete", "table", payload.TableName, "full", payload.Full, "version", payload.Version)

	return nil
}

// HandleNewsletterDigest compiles and sends a weekly newsletter digest to all
// active subscribers for the platform. Fetches recently published content, builds
// an HTML digest, and sends via the registered email gateway or SMTP fallback.
func HandleNewsletterDigest(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:newsletter:digest")

	if dbPool == nil {
		slog.Warn("task:newsletter:digest: no database, skipping")
		return nil
	}

	// Honor the feature.newsletter kill-switch: when the flag is off no
	// newsletter mail may leave the platform — including a queued digest.
	if featureChecker != nil && !featureChecker.IsEnabled(ctx, "feature.newsletter") {
		slog.Info("task:newsletter:digest: feature.newsletter disabled, skipping")
		return nil
	}

	var payload struct{}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:newsletter:digest: invalid payload", "error", err)
		return err
	}

	// Fetch recent published content for the digest.
	digestItems, err := gen.New(dbPool.Reader).ListPublishedContentForDigest(ctx)
	if err != nil {
		slog.Error("task:newsletter:digest: failed to list content", "error", err)
		return err
	}

	if len(digestItems) == 0 {
		slog.Info("task:newsletter:digest: no recent content, skipping")
		return nil
	}

	// Resolve the site name for the email subject.
	name := siteName
	if name == "" {
		name = brand.Get()
	}

	subject := "Weekly Digest — " + name
	body := buildDigestBody(ctx, subject, digestItems)

	// ADR-055: render the digest items inside the seeded `weekly_digest`
	// email_templates row ({{.DigestContent}}) so the branded shell —
	// logo header, footer — wraps the list and admin edits take effect
	// without a deploy. The inline body stays the fallback when the row
	// is missing or fails to render.
	digestBase := resolveBaseURL(ctx)

	var digestTextBody string

	if tmplRow, terr := gen.New(dbPool.Reader).GetEmailTemplateBySlug(ctx, "weekly_digest"); terr == nil && tmplRow.HtmlBody != "" {
		tmplPayload := emailSendPayload{
			TemplateSlug: "weekly_digest",
			TemplateData: map[string]any{
				"digest_content": digestItemsHTML(digestBase, digestItems),
				"site_url":       digestBase,
				"support_url":    strings.TrimRight(digestBase, "/") + "/contact",
				"logo_url":       resolveEmailLogoURL(ctx, digestBase),
				"logo_dark_url":  resolveEmailLogoDarkURL(ctx, digestBase),
			},
		}
		if rendered, ok := renderEmailTemplate(tmplRow.HtmlBody, tmplPayload); ok {
			body = rendered

			if tmplRow.PlainTextBody != "" {
				if rp, rok := renderSubjectTemplate(tmplRow.PlainTextBody, tmplPayload); rok {
					digestTextBody = rp
				}
			}
			if tmplRow.Subject != "" {
				if rs, sok := renderSubjectTemplate(tmplRow.Subject, tmplPayload); sok && rs != "" {
					subject = rs
				}
			}
		} else {
			slog.Warn("task:newsletter:digest: weekly_digest template render failed — sending inline body")
		}
	}

	// Weekly GC of spent unsubscribe/confirm tokens (§62 Compliance):
	// unsubscribe tokens >90d, confirm tokens >7d — without a sweep the
	// table grows unboundedly.
	if err := gen.New(dbPool.Writer).DeleteOldUnsubscribeTokens(ctx); err != nil {
		slog.Warn("task:newsletter:digest: token GC failed", "error", err)
	}

	// Page recipients (audit DG-11) — the full digest-enabled list is
	// never materialized at once, matching newsletter:send's fan-out.
	const pageSize = int32(500)
	sent := 0
	failed := 0
	total := 0
	q := gen.New(dbPool.Reader)

	// Base URLs are invariant for the whole run — resolve once rather
	// than per recipient (system_settings read each call). digestBase was
	// already resolved above for the template render.
	digestAPIBase := newsletterAPIBase(digestBase)

	for lastEmail := ""; ; {
		subscribers, err := q.ListDigestSubscriberEmailsPage(ctx, gen.ListDigestSubscriberEmailsPageParams{
			PageLimit: pageSize, AfterEmail: lastEmail,
		})
		if err != nil {
			slog.Error("task:newsletter:digest: failed to list subscribers", "error", err)
			return err
		}

		if len(subscribers) == 0 {
			break
		}

		lastEmail = subscribers[len(subscribers)-1]
		total += len(subscribers)

		for _, recipient := range subscribers {
			// Generate a per-recipient one-click unsubscribe token +
			// headers (§62 Compliance, ADR-080 §4) and send via the
			// marketing-category provider (ADR-015/ADR-080).
			unsubURL, headers := newsletterUnsubscribeLink(ctx, digestBase, digestAPIBase, recipient, "digest")
			htmlBody := body
			plain := digestTextBody

			if unsubURL != "" {
				htmlBody = appendUnsubscribeLink(htmlBody, unsubURL)
				if plain != "" {
					plain += "\n\nUnsubscribe: " + unsubURL + "\n"
				}
			}

			if err := sendMarketingEmailText(ctx, recipient, subject, htmlBody, plain, true, headers); err != nil {
				slog.Error("task:newsletter:digest: email failed", "recipient", recipient, "error", err)

				failed++

				continue
			}

			sent++
		}
	}

	if total == 0 {
		slog.Info("task:newsletter:digest: no digest subscribers, skipping")
		return nil
	}

	slog.Info("task:newsletter:digest: digest sent", "item_count", len(digestItems), "subscribers", total, "sent", sent, "failed", failed)

	return nil
}

// digestRecipient pairs a user's ID with their email for personalized
// digest delivery.
type digestRecipient struct {
	userID   string
	email    string
	username string
}

// listDigestSubscribedUsers returns verified, active users whose email is
// also a subscribed, digest-enabled newsletter_subscribers row. This is the
// §11 "subscribed users" population for email:send_digest — every verified
// account is NOT the recipient set. (BUG-028: sqlc ListDigestSubscribedUsers.)
func listDigestSubscribedUsers(ctx context.Context) ([]digestRecipient, error) {
	rows, err := gen.New(dbPool.Reader).ListDigestSubscribedUsers(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]digestRecipient, 0, len(rows))
	for _, r := range rows {
		out = append(out, digestRecipient{userID: r.UserID, email: r.Email, username: r.Username})
	}

	return out, nil
}

// digestContentRoutePrefix maps content_type to its canonical detail path,
// mirroring apps/main's contentHref() (§62 weekly digest — links must land).
var digestContentRoutePrefix = map[string]string{
	"blog_post":       "/blog",
	"guide":           "/guide",
	"discussion":      "/thread",
	"forum_thread":    "/thread",
	"comparison":      "/comparisons",
	"story":           "/story",
	"achievement":     "/achievements",
	"page":            "/pages",
	"job_listing":     "/jobs",
	"service_listing": "/services",
	"video":           "/video",
	"list":            "/list",
}

// digestItemsHTML renders the weekly-digest item list as an HTML <ul> —
// used as {{.DigestContent}} inside the seeded weekly_digest template.
// Rendered via html/template — titles are user-generated and must be
// escaped (audit NL-06).
func digestItemsHTML(base string, digestItems []gen.ListPublishedContentForDigestRow) string {
	type item struct {
		Title string
		URL   string
	}

	var items []item
	for _, it := range digestItems {
		prefix := digestContentRoutePrefix[it.ContentType]
		if prefix == "" {
			prefix = "/content"
		}
		items = append(items, item{Title: it.Title, URL: base + prefix + "/" + it.Slug})
	}

	tmpl, err := template.New("digest_items").Parse(`<ul>
{{range .Items}}  <li><a href="{{.URL}}">{{.Title}}</a></li>
{{end}}</ul>`)
	if err != nil {
		slog.Error("task:newsletter:digest: items template parse failed", "error", err)
		return ""
	}

	var out strings.Builder
	if err := tmpl.Execute(&out, struct{ Items []item }{Items: items}); err != nil {
		slog.Error("task:newsletter:digest: items template render failed", "error", err)
		return ""
	}

	return out.String()
}

// buildDigestBody renders the HTML weekly-digest body listing each recent
// content item as a link. Rendered via html/template — titles are
// user-generated and must be escaped (audit NL-06).
func buildDigestBody(ctx context.Context, subject string, digestItems []gen.ListPublishedContentForDigestRow) string {
	base := resolveBaseURL(ctx)

	items := digestItemsHTML(base, digestItems)

	tmpl, err := template.New("weekly_digest").Parse(`<div style="font-family: sans-serif; max-width: 600px; margin: 0 auto;">
<h2>{{.Subject}}</h2>
<p>Here's a roundup of recent content you might have missed:</p>
{{.Items}}
</div>`)
	if err != nil {
		slog.Error("task:newsletter:digest: template parse failed", "error", err)
		return ""
	}

	var body strings.Builder
	if err := tmpl.Execute(&body, struct {
		Subject string
		Items   template.HTML
	}{Subject: subject, Items: template.HTML(items)}); err != nil {
		slog.Error("task:newsletter:digest: template render failed", "error", err)
		return ""
	}

	fragment := body.String()
	branded, err := email.RenderBrandedShell(template.HTML(fragment), email.ShellOptions{
		SiteName:    brand.Get(),
		SiteURL:     base,
		SupportURL:  strings.TrimRight(base, "/") + "/contact",
		LogoURL:     resolveEmailLogoURL(ctx, base),
		LogoDarkURL: resolveEmailLogoDarkURL(ctx, base),
		Title:       subject,
		Preheader:   subject,
		Badge:       "Digest",
	})
	if err != nil {
		return fragment
	}

	return branded
}

// ---------------------------------------------------------------------------
// Trending & Discovery handlers
// ---------------------------------------------------------------------------

// HandleComputeTrending recomputes trending snapshots for all platforms.
func HandleComputeTrending(ctx context.Context, _ *asynq.Task) error {
	slog.Info("task:maintenance:compute_trending")

	if trendingProcessor == nil {
		slog.Warn("task:maintenance:compute_trending: no trending processor registered, skipping")
		return nil
	}

	return trendingProcessor.ComputeTrending(ctx)
}

// HandleComputeSuggestions recomputes suggestion data freshness.
func HandleComputeSuggestions(ctx context.Context, _ *asynq.Task) error {
	slog.Info("task:maintenance:compute_suggestions")

	if trendingProcessor == nil {
		slog.Warn("task:maintenance:compute_suggestions: no trending processor registered, skipping")
		return nil
	}

	return trendingProcessor.ComputeSuggestions(ctx)
}

// ---------------------------------------------------------------------------
// Push notification handler
// ---------------------------------------------------------------------------

// HandlePushDelivery delivers a push notification to a user's registered device.
func HandlePushDelivery(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:push:deliver")

	if pushDelivery == nil {
		slog.Warn("task:push:deliver: no push delivery registered, skipping")
		return nil
	}

	if !pushDelivery.IsEnabled() {
		slog.Warn("task:push:deliver: VAPID keys not configured, skipping")
		return nil
	}

	var payload struct {
		UserID    string `json:"user_id"`
		Title     string `json:"title"`
		Body      string `json:"body"`
		ActionURL string `json:"action_url"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:push:deliver: invalid payload", "error", err)
		return err
	}

	userID, err := scanUUID(payload.UserID)
	if err != nil {
		return fmt.Errorf("task:push:deliver: %w", err)
	}

	if dbPool == nil {
		slog.Warn("task:push:deliver: no database, skipping")
		return nil
	}

	// Fetch user's push subscriptions.
	subs, err := gen.New(dbPool.Reader).ListPushSubscriptionsByUser(ctx, userID)
	if err != nil {
		slog.Error("task:push:deliver: failed to query subscriptions", "user_id", payload.UserID, "error", err)
		return fmt.Errorf("task:push:deliver: query subscriptions: %w", err)
	}

	// §14: resolve {{...}} literals — push text is delivered straight to the
	// device and has no later read-path resolution.
	payload.Title = resolveText(ctx, payload.Title)
	payload.Body = resolveText(ctx, payload.Body)

	// Build the push payload.
	type pushPayload struct {
		Title     string `json:"title"`
		Body      string `json:"body"`
		ActionURL string `json:"action_url,omitempty"`
	}

	pushJSON, err := json.Marshal(pushPayload{
		Title:     payload.Title,
		Body:      payload.Body,
		ActionURL: payload.ActionURL,
	})
	if err != nil {
		return fmt.Errorf("task:push:delivery: marshal payload: %w", err)
	}

	sent := 0
	failed := 0

	for _, sub := range subs {
		if err := pushDelivery.Send(ctx, sub.Endpoint, sub.P256dh, sub.AuthKey, pushJSON); err != nil {
			slog.Error("task:push:deliver: send failed", "user_id", payload.UserID, "endpoint", sub.Endpoint[:min(30, len(sub.Endpoint))], "error", err)

			failed++
			// If subscription expired (410), remove it.
			if isSubscriptionExpired(err) {
				slog.Info("task:push:deliver: removing expired subscription", "user_id", payload.UserID)

				_ = gen.New(dbPool.Writer).DeletePushSubscription(ctx, sub.ID)
			}

			continue
		}

		sent++
	}

	slog.Info("task:push:deliver: complete", "user_id", payload.UserID, "sent", sent, "failed", failed)

	return nil
}

// isSubscriptionExpired checks if an error indicates a 410 Gone response.
func isSubscriptionExpired(err error) bool {
	return err != nil && errors.Is(err, errpkg.ErrExpired)
}

// pushDelivery holds the push notification delivery dependency.
// Set via RegisterPushDelivery before task processing starts.
var pushDelivery interface {
	IsEnabled() bool
	Send(ctx context.Context, endpoint, p256dh, auth string, payload []byte) error
}

// RegisterPushDelivery sets the push delivery implementation for the worker.
func RegisterPushDelivery(d interface {
	IsEnabled() bool
	Send(ctx context.Context, endpoint, p256dh, auth string, payload []byte) error
},
) {
	pushDelivery = d
}

// ---------------------------------------------------------------------------
// DM notification handlers (critical tier — push notifications for DM events)
// ---------------------------------------------------------------------------

// HandleDMNotifyRequest creates the in-app dm.request notification for a new
// DM request. Payload: { recipient_id, sender_id, sender_username, conversation_id }.
// BUG-005: previously only enqueued web push — no notification-centre row was
// ever written and user preferences were bypassed. CreateNotification writes
// the row, broadcasts the WS event, and fans out push/email per prefs.
// BUG-006: action_url now targets the frontend route (/messages/requests),
// not the API path /dm/conversations/{id} which 404s on tap.
func HandleDMNotifyRequest(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:dm:notify_request")

	var payload struct {
		RecipientID    string `json:"recipient_id"`
		SenderID       string `json:"sender_id"`
		SenderUsername string `json:"sender_username"`
		ConversationID string `json:"conversation_id"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:dm:notify_request: invalid payload", "error", err)
		return err
	}

	if notificationCreator == nil {
		slog.Warn("task:dm:notify_request: no notification creator registered, skipping")
		return nil
	}

	recipientID, err := scanUUID(payload.RecipientID)
	if err != nil {
		return fmt.Errorf("task:dm:notify_request: invalid recipient_id: %w", err)
	}

	senderID, _ := scanUUID(payload.SenderID)

	var convID pgtype.UUID
	if payload.ConversationID != "" {
		convID, _ = scanUUID(payload.ConversationID)
	}

	title := "New message request"
	body := payload.SenderUsername + " wants to send you a message"

	// Dedup: an unread dm.request for this conversation already covers the
	// alert — deliver push only, don't stack a second in-app row.
	if has, err := notificationCreator.HasUnreadNotification(ctx, recipientID,
		"dm.request", "dm_conversation", convID); err == nil && has {
		dmPushOnly(ctx, payload.RecipientID, title, body, "/messages/requests")
		return nil
	}

	if err := notificationCreator.CreateNotification(ctx, recipientID,
		"dm.request", "user", senderID,
		"dm_conversation", convID,
		title, body, "/messages/requests"); err != nil {
		slog.Error("task:dm:notify_request: notification failed", "error", err)
		return err
	}

	slog.Info("task:dm:notify_request: notification created", "recipient_id", payload.RecipientID)

	return nil
}

// HandleDMNotifyMessage creates the in-app dm.message notification for a new
// DM message. Payload:
// { recipient_id, sender_id, sender_username, conversation_id, body_preview }.
// BUG-005/006: same fix as HandleDMNotifyRequest — real in-app row +
// preference-aware delivery + a deep link that resolves to a frontend route.
func HandleDMNotifyMessage(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:dm:notify_message")

	var payload struct {
		RecipientID    string `json:"recipient_id"`
		SenderID       string `json:"sender_id"`
		SenderUsername string `json:"sender_username"`
		ConversationID string `json:"conversation_id"`
		BodyPreview    string `json:"body_preview"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:dm:notify_message: invalid payload", "error", err)
		return err
	}

	if notificationCreator == nil {
		slog.Warn("task:dm:notify_message: no notification creator registered, skipping")
		return nil
	}

	recipientID, err := scanUUID(payload.RecipientID)
	if err != nil {
		return fmt.Errorf("task:dm:notify_message: invalid recipient_id: %w", err)
	}

	senderID, _ := scanUUID(payload.SenderID)

	var convID pgtype.UUID
	if payload.ConversationID != "" {
		convID, _ = scanUUID(payload.ConversationID)
	}

	title := payload.SenderUsername

	body := payload.BodyPreview
	if body == "" {
		body = "Sent you a message"
	}

	actionURL := "/messages"
	if payload.ConversationID != "" {
		actionURL = "/messages?c=" + payload.ConversationID
	}

	// Dedup: an unread dm.message for this conversation already covers the
	// alert — deliver push only so an active chat doesn't flood the
	// notification centre with one row per message.
	if has, err := notificationCreator.HasUnreadNotification(ctx, recipientID,
		"dm.message", "dm_conversation", convID); err == nil && has {
		dmPushOnly(ctx, payload.RecipientID, title, body, actionURL)
		return nil
	}

	if err := notificationCreator.CreateNotification(ctx, recipientID,
		"dm.message", "user", senderID,
		"dm_conversation", convID,
		title, body, actionURL); err != nil {
		slog.Error("task:dm:notify_message: notification failed", "error", err)
		return err
	}

	slog.Info("task:dm:notify_message: notification created", "recipient_id", payload.RecipientID)

	return nil
}

// dmPushOnly enqueues push delivery for a DM event whose in-app row already
// exists unread — keeps per-message push delivery without stacking rows.
// Covers web push (push:deliver) and §77 mobile push (notification:send_push
// with inline content — the covering row's id isn't needed).
func dmPushOnly(ctx context.Context, recipientID, title, body, actionURL string) {
	if taskEnqueuer == nil {
		return
	}

	pushPayload, _ := json.Marshal(map[string]string{
		"user_id":    recipientID,
		"title":      title,
		"body":       body,
		"action_url": actionURL,
	})
	if err := taskEnqueuer.Enqueue(TypePushDelivery, pushPayload); err != nil {
		slog.Warn("task:dm: push-only enqueue failed", "error", err)
	}

	if dbPool == nil {
		return
	}

	uid, err := scanUUID(recipientID)
	if err != nil {
		return
	}

	tokens, err := gen.New(dbPool.Reader).GetActiveDeviceTokensForUser(ctx, uid)
	if err != nil || len(tokens) == 0 {
		return
	}

	mobilePayload, _ := json.Marshal(map[string]string{
		"device_token_id": tokens[0].ID.String(),
		"title":           title,
		"body":            body,
		"action_url":      actionURL,
	})
	if err := taskEnqueuer.Enqueue(TypeNotificationSendPush, mobilePayload); err != nil {
		slog.Warn("task:dm: mobile push-only enqueue failed", "error", err)
	}
}

// ---------------------------------------------------------------------------
// Periodic sweep handlers (enqueued by Asynq scheduler)
// ---------------------------------------------------------------------------

// HandleScheduledPublishSweep sweeps for content past its scheduled publish time and publishes it.
func HandleScheduledPublishSweep(ctx context.Context, _ *asynq.Task) error {
	slog.Info("task:content:publish_sweep: starting sweep")

	if dbPool == nil {
		slog.Warn("task:content:publish_sweep: no database, skipping")
		return nil
	}

	// Find scheduled content ready to publish.
	pending, err := gen.New(dbPool.Reader).ListScheduledContentReady(ctx)
	if err != nil {
		slog.Error("task:content:publish_sweep: query failed", "error", err)
		return err
	}

	if len(pending) == 0 {
		slog.Info("task:content:publish_sweep: no content ready to publish")
		return nil
	}

	published := 0

	for _, pc := range pending {
		rowsAffected, err := publishScheduledRow(ctx, pc)
		if err != nil {
			slog.Error("task:content:publish_sweep: failed to publish", "content_id", pc.String(), "error", err)
			continue
		}

		if rowsAffected == 0 {
			continue
		}

		published++

		// §30/§43: same raw-publish bypass as HandleScheduledPublish —
		// re-derive the flag for comparison rows the sweep just published,
		// then run the full post-publish effect set so a sweep-published row
		// is indistinguishable from a task-published one (score row, /thread
		// anchor, fan-out, scholarship sync, search index, PDS record).
		rederiveComparisonSeoIndexable(ctx, pc, "task:content:publish_sweep")
		rederiveProseSeoIndexable(ctx, pc, "task:content:publish_sweep")
		runScheduledPublishSideEffects(ctx, pc, "task:content:publish_sweep")

		slog.Info("task:content:publish_sweep: content published", "content_id", pc.String())
	}

	slog.Info("task:content:publish_sweep: sweep complete", "published", published, "total", len(pending))

	return nil
}

// HandleBlogReconcileDecidedReviews reopens decided blog reviews whose post
// is still in_review — the decide saga's crash-window safety net (§24). A
// kill between the won pending→decided claim and the post transition leaves
// the review decided on an untransitioned post; the sweep returns it to
// pending so the queue (and a human) can re-decide. The reopen is
// idempotent — decided posts that legitimately moved on never sit at
// in_review, so the UPDATE only catches crashed or failed decides.
func HandleBlogReconcileDecidedReviews(ctx context.Context, _ *asynq.Task) error {
	if dbPool == nil {
		slog.Warn("task:blog:reconcile_decided_reviews: no database, skipping")
		return nil
	}

	ids, err := gen.New(dbPool.Writer).ReopenStaleDecidedBlogReviews(ctx)
	if err != nil {
		slog.Error("task:blog:reconcile_decided_reviews: sweep failed", "error", err)
		return err
	}

	if len(ids) > 0 {
		slog.Info("task:blog:reconcile_decided_reviews: reopened stale decided reviews", "count", len(ids), "review_ids", ids)
	}

	return nil
}

// HandleOnboardingReminderSweep nudges newly registered users who have not
// finished the onboarding wizard (§09). Runs daily via the Asynq scheduler.
// Sends are bounded by onboarding.reminder_max_count (default 5) and only
// apply within onboarding.reminder_window_days of registration (default 14);
// onboarding.reminder_min_interval_hours (default 20) prevents double-sends
// if the cron fires twice in a day.
// Ref: japaconnect-engineering/sections/09-onboarding-flow.md.
func HandleOnboardingReminderSweep(ctx context.Context, _ *asynq.Task) error {
	slog.Info("task:onboarding:reminder_sweep: starting sweep")

	if dbPool == nil {
		slog.Warn("task:onboarding:reminder_sweep: no database, skipping")
		return nil
	}

	if !onboardingReminderEnabled(ctx) {
		slog.Info("task:onboarding:reminder_sweep: disabled via onboarding.reminder_enabled")
		return nil
	}

	q := gen.New(dbPool.Reader)
	minInterval := onboardingReminderIntSetting(ctx, "onboarding.reminder_min_interval_hours", 20)

	candidates, err := q.ListOnboardingReminderCandidates(ctx, gen.ListOnboardingReminderCandidatesParams{
		WindowDays:       onboardingReminderIntSetting(ctx, "onboarding.reminder_window_days", 14),
		MaxCount:         onboardingReminderIntSetting(ctx, "onboarding.reminder_max_count", 5),
		MinIntervalHours: minInterval,
		BatchLimit:       onboardingReminderIntSetting(ctx, "onboarding.reminder_batch_limit", 2000),
	})
	if err != nil {
		slog.Error("task:onboarding:reminder_sweep: candidate query failed", "error", err)
		return err
	}

	if len(candidates) == 0 {
		return nil
	}

	wq := gen.New(dbPool.Writer)
	actorType := "system"
	subjectType := "onboarding"
	actionURL := "/onboarding"
	title := "Finish setting up your account"
	body := "You're almost there — finish the setup steps to get the most out of " + brand.Get() + "."
	sent := 0

	for _, userID := range candidates {
		// Mark first: a failed insert must not allow the next sweep to
		// re-send unboundedly — reminder_count is the global cap. The mark
		// is a conditional upsert guarded by the min-interval: when an
		// overlapping sweep instance already marked this user it affects 0
		// rows, closing the select→mark race without row locks.
		marked, err := wq.MarkOnboardingReminded(ctx, gen.MarkOnboardingRemindedParams{
			UserID:           userID,
			MinIntervalHours: minInterval,
		})
		if err != nil {
			slog.Error("task:onboarding:reminder_sweep: mark failed", "user_id", userID.String(), "error", err)
			continue
		}

		if marked == 0 {
			continue // already marked by a concurrent sweep — no duplicate send
		}

		// BUG-030: full §35 pipeline (pref gate, WS, badge, channels).
		if notificationCreator == nil {
			slog.Warn("task:onboarding:reminder_sweep: no notification creator registered, skipping")
			continue
		}

		if err := notificationCreator.CreateNotification(ctx, userID,
			"onboarding_reminder", actorType, pgtype.UUID{},
			subjectType, userID, title, body, actionURL); err != nil {
			slog.Error("task:onboarding:reminder_sweep: insert failed", "user_id", userID.String(), "error", err)
			continue
		}

		sent++
	}

	slog.Info("task:onboarding:reminder_sweep: complete", "sent", sent, "candidates", len(candidates))

	return nil
}

// onboardingReminderEnabled reads the onboarding.reminder_enabled setting
// (§09, default true). Missing/malformed values fall back to true.
func onboardingReminderEnabled(ctx context.Context) bool {
	if dbPool == nil {
		return true
	}

	row, err := gen.New(dbPool.Reader).GetSettingValue(ctx, "onboarding.reminder_enabled")
	if err != nil || len(row) == 0 {
		return true
	}

	return strings.Trim(string(row), `"`) != "false"
}

// onboardingReminderIntSetting reads an integer onboarding.reminder_*
// setting (§09) with clamping — invalid or non-positive values fall back.
func onboardingReminderIntSetting(ctx context.Context, key string, fallback int32) int32 {
	if dbPool == nil {
		return fallback
	}

	row, err := gen.New(dbPool.Reader).GetSettingValue(ctx, key)
	if err != nil || len(row) == 0 {
		return fallback
	}

	// ParseInt with bitSize 32 rejects out-of-range values — the int32
	// conversion below cannot overflow (gosec G109/G115).
	n, err := strconv.ParseInt(strings.Trim(string(row), `"`), 10, 32)
	if err != nil || n <= 0 {
		return fallback
	}

	if n > 10000 {
		n = 10000
	}

	return int32(n)
}

// ---------------------------------------------------------------------------
// Email helper
// ---------------------------------------------------------------------------

// wrapHTMLEmail wraps an HTML body in a minimal responsive email template.
func wrapHTMLEmail(body string) string {
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title></title>
<style>
  body { margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; }
  .wrapper { width: 100%%; background-color: #f4f4f7; padding: 40px 0; }
  .container { max-width: 600px; margin: 0 auto; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06); }
  .content { padding: 32px; color: #333333; font-size: 15px; line-height: 1.6; }
  .footer { padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; }
  a { color: #2563eb; text-decoration: none; }
  @media only screen and (max-width: 600px) {
    .container { margin: 0 16px; }
    .content { padding: 24px 20px; }
  }
</style>
</head>
<body>
<div class="wrapper">
  <div class="container">
    <div class="content">%s</div>
    <div class="footer">%s &mdash; Your journey, connected.</div>
  </div>
</div>
</body>
</html>`, body, siteName)
}

// smtpConfig holds parsed SMTP configuration from environment variables.
type smtpConfig struct {
	Host         string
	Port         string
	User         string
	Pass         string
	From         string
	EnvelopeFrom string
	Addr         string
}

// readSMTPConfig reads SMTP settings from environment variables.
// Returns nil if JC_SMTP_HOST is not set (SMTP not configured).
func readSMTPConfig() *smtpConfig {
	host := os.Getenv("JC_SMTP_HOST")
	if host == "" {
		return nil
	}

	port := os.Getenv("JC_SMTP_PORT")
	if port == "" {
		port = "587"
	}

	user := os.Getenv("JC_SMTP_USER")
	pass := os.Getenv("JC_SMTP_PASS")

	from := os.Getenv("JC_SMTP_FROM")
	if from == "" {
		from = user
	}

	return &smtpConfig{
		Host:         host,
		Port:         port,
		User:         user,
		Pass:         pass,
		From:         from,
		EnvelopeFrom: os.Getenv("JC_SMTP_ENVELOPE_FROM"),
		Addr:         host + ":" + port,
	}
}

// sendEmailWithContext sends an email using the provided context for the
// gateway dispatch path. The legacy SMTP fallback does not support context
// cancellation (net/smtp has no context API).
func sendEmailWithContext(ctx context.Context, to, subject, body string, isHTML bool) error {
	return sendEmailWithCategory(ctx, to, subject, body, "", isHTML, "transactional", nil)
}

// sendEmailWithContextText is sendEmailWithContext carrying the template's
// authored plain-text alternative (ADR-055). An empty textBody falls back
// to HTML-derived text in the message builder.
func sendEmailWithContextText(ctx context.Context, to, subject, body, textBody string, isHTML bool) error {
	return sendEmailWithCategory(ctx, to, subject, body, textBody, isHTML, "transactional", nil)
}

// sendMarketingEmail sends a marketing-category email (newsletter campaigns
// and digest) via the ADR-015 marketing provider, with optional extra SMTP
// headers (e.g. List-Unsubscribe for GDPR one-click unsubscribe).
// Ref: japaconnect-engineering/adr/ADR-015-multi-provider-email.md
// //	japaconnect-engineering/adr/ADR-080-newsletter-digest.md.
func sendMarketingEmail(ctx context.Context, to, subject, body string, isHTML bool, headers map[string]string) error {
	return sendEmailWithCategory(ctx, to, subject, body, "", isHTML, "marketing", headers)
}

// sendMarketingEmailText is sendMarketingEmail carrying the template's
// authored plain-text alternative (ADR-055).
func sendMarketingEmailText(ctx context.Context, to, subject, body, textBody string, isHTML bool, headers map[string]string) error {
	return sendEmailWithCategory(ctx, to, subject, body, textBody, isHTML, "marketing", headers)
}

// sendEmailWithCategory is the shared dispatch path. category is
// "transactional" or "marketing" (ADR-015). headers is an optional set of
// extra SMTP headers merged into the message by providers that support them.
func sendEmailWithCategory(ctx context.Context, to, subject, body, textBody string, isHTML bool, category string, headers map[string]string) error {
	// If dispatcher is available, use it
	if emailGateway != nil {
		req := email.EmailRequest{
			To:       to,
			Subject:  subject,
			Body:     body,
			TextBody: textBody,
			IsHTML:   isHTML,
			Category: category,
			Headers:  headers,
		}
		_, err := emailGateway.Dispatch(ctx, req)
		// ErrNoProviders is a permanent configuration error — retrying
		// cannot conjure a provider (ADR-015).
		if errors.Is(err, email.ErrNoProviders) {
			return fmt.Errorf("%w: %w", err, asynq.SkipRetry)
		}

		return err
	}

	// Fallback to direct SMTP (legacy path)
	cfg := readSMTPConfig()
	if cfg == nil {
		return errors.New("no email provider configured: email gateway is nil and SMTP config is missing")
	}

	contentType := "text/plain; charset=UTF-8"
	contentBody := body

	if isHTML {
		contentType = "text/html; charset=UTF-8"
		contentBody = wrapHTMLEmail(body)
	}

	// CWE-113: strip CR/LF from every value written into the SMTP header
	// block, mirroring SMTPProvider's sanitization so a \r\n in a header
	// value cannot inject additional headers.
	sanitize := func(s string) string {
		return strings.NewReplacer("\r", "", "\n", "").Replace(s)
	}

	// Build the message, merging any extra headers in a stable order.
	var hdr strings.Builder

	// Subject goes through the shared RFC 2047 encoder (email package) so
	// non-ASCII subjects stay RFC 5322-legal on this legacy path too.
	hdr.WriteString(fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: %s\r\n",
		sanitize(cfg.From), sanitize(to), email.EncodeSubjectHeader(subject), contentType))

	if len(headers) > 0 {
		keys := make([]string, 0, len(headers))
		for k := range headers {
			keys = append(keys, k)
		}

		sort.Strings(keys)

		for _, k := range keys {
			hdr.WriteString(sanitize(k) + ": " + sanitize(headers[k]) + "\r\n")
		}
	}

	msg := hdr.String() + "\r\n" + contentBody

	var auth smtp.Auth
	if cfg.User != "" && cfg.Pass != "" {
		auth = smtp.PlainAuth("", cfg.User, cfg.Pass, cfg.Host)
	}

	// The envelope MAIL FROM may differ from the header From when a bounce
	// mailbox is configured (JC_SMTP_ENVELOPE_FROM, §62 self-hosted
	// transport) — DSNs then return to the polled bounce address.
	envFrom := cfg.From
	if cfg.EnvelopeFrom != "" {
		envFrom = cfg.EnvelopeFrom
	}

	// Try TLS first for port 465, otherwise use STARTTLS or plain.
	if cfg.Port == "465" {
		return sendSMTPTLS(cfg, auth, envFrom, to, msg)
	}

	// STARTTLS or plain SMTP.
	// #nosec G707 // pending recipient validation
	if err := smtp.SendMail(cfg.Addr, auth, envFrom, []string{to}, []byte(msg)); err != nil {
		slog.Error("email_send: SMTP send failed", "to", to, "addr", cfg.Addr, "error", err)
		return fmt.Errorf("smtp send to %s: %w", to, err)
	}

	return nil
}

// sendSMTPTLS delivers a message over implicit TLS (port 465): it dials a TLS
// connection, authenticates, runs the SMTP transaction, and quits. envFrom is
// the envelope MAIL FROM (return-path) — may differ from the header From.
func sendSMTPTLS(cfg *smtpConfig, auth smtp.Auth, envFrom, to, msg string) error {
	tlsConfig := &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}

	conn, err := tls.Dial("tcp", cfg.Addr, tlsConfig)
	if err != nil {
		slog.Error("email_send: TLS dial failed", "addr", cfg.Addr, "error", err)

		return fmt.Errorf("TLS dial %s: %w", cfg.Addr, err)
	}

	defer func() { _ = conn.Close() }()

	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return fmt.Errorf("smtp client: %w", err)
	}

	defer func() { _ = client.Close() }()

	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}

	// #nosec G707 // pending recipient validation
	if err := client.Mail(envFrom); err != nil {
		return fmt.Errorf("smtp mail: %w", err)
	}

	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("smtp rcpt: %w", err)
	}

	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}

	if _, err := w.Write([]byte(msg)); err != nil {
		return fmt.Errorf("smtp write: %w", err)
	}

	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp close: %w", err)
	}

	return client.Quit()
}

// ── Missing Phase 31 Task Handlers (stub implementations) ───────────

// HandleMaintenanceCheckExpiredBans lifts expired user_moderation_actions with action='ban'.
func HandleMaintenanceCheckExpiredBans(ctx context.Context, _ *asynq.Task) error {
	slog.Info("maintenance:check_expired_bans — lifting expired bans")

	if dbPool == nil {
		return errors.New("maintenance:check_expired_bans: database pool not registered")
	}
	// Mark expired bans as 'unban' actions.
	if err := gen.New(dbPool.Writer).ExpireModerationBans(ctx); err != nil {
		slog.Error("maintenance:check_expired_bans failed", "error", err)
		return err
	}

	return nil
}

// HandleMaintenanceCheckExpiredBoosts expires organization_boosts past end_date.
func HandleMaintenanceCheckExpiredBoosts(ctx context.Context, _ *asynq.Task) error {
	slog.Info("maintenance:check_expired_boosts — expiring boosts")

	if dbPool == nil {
		return errors.New("maintenance:check_expired_boosts: database pool not registered")
	}

	if err := gen.New(dbPool.Writer).ExpireOrganizationBoosts(ctx); err != nil {
		slog.Error("maintenance:check_expired_boosts failed", "error", err)
		return err
	}

	return nil
}

// HandleMaintenancePruneOldFeeds deletes feeds rows older than the
// per-platform 'feed.prune_interval_days' system_settings value (default 30).
// Ref: conventions/system-settings-catalog.md (feed.prune_interval_days).
func HandleMaintenancePruneOldFeeds(ctx context.Context, _ *asynq.Task) error {
	slog.Info("maintenance:prune_old_feeds — pruning old feed entries")

	if dbPool == nil {
		return errors.New("maintenance:prune_old_feeds: database pool not registered")
	}

	days := int32(30)
	if appSettings != nil {
		if v := appSettings.GetIntOr(ctx, "feed.prune_interval_days", 30); v > 0 {
			days = int32(v) // #nosec G115
		}
	}

	if err := gen.New(dbPool.Writer).PruneOldFeeds(ctx, days); err != nil {
		slog.Error("maintenance:prune_old_feeds failed", "error", err)
		return err
	}

	return nil
}

// HandleMaintenancePruneAuditLogs deletes audit_logs rows older than the
// per-platform 'audit.log_retention_days' system_settings value (default 365).
// Ref: conventions/system-settings-catalog.md (audit.log_retention_days).
func HandleMaintenancePruneAuditLogs(ctx context.Context, _ *asynq.Task) error {
	slog.Info("maintenance:prune_audit_logs — pruning old audit logs")

	if dbPool == nil {
		return errors.New("maintenance:prune_audit_logs: database pool not registered")
	}

	if err := gen.New(dbPool.Writer).PruneAuditLogs(ctx); err != nil {
		slog.Error("maintenance:prune_audit_logs failed", "error", err)
		return err
	}

	return nil
}

// HandleMaintenancePruneTravelResults deletes travel_search_results rows,
// inventory offer rows, and coverage rows whose expiry is more than
// 'travel.results_retention_days' in the past (default 30) — expired rows
// exist only for stale-fallback, and month-old offers are useless even as a
// fallback (§67, ADR-124).
func HandleMaintenancePruneTravelResults(ctx context.Context, _ *asynq.Task) error {
	slog.Info("maintenance:prune_travel_results — pruning expired travel search results")

	if dbPool == nil {
		return errors.New("maintenance:prune_travel_results: database pool not registered")
	}

	q := gen.New(dbPool.Writer)

	if err := q.PruneTravelSearchResults(ctx); err != nil {
		slog.Error("maintenance:prune_travel_results failed", "error", err)
		return err
	}

	for _, prune := range []struct {
		name string
		fn   func(context.Context) error
	}{
		{"flight_offers", q.PruneTravelFlightOffers},
		{"hotel_offers", q.PruneTravelHotelOffers},
		{"coverage", q.PruneTravelSearchCoverage},
	} {
		if err := prune.fn(ctx); err != nil {
			slog.Error("maintenance:prune_travel_results failed", "table", prune.name, "error", err)
			return err
		}
	}

	return nil
}

// HandleMaintenancePruneAgentIdempotency deletes terminal
// agent_operation_idempotency rows older than
// agent.idempotency_retention_days (default 30, <=0 disables) — the
// retention half of the §103 idempotency design. in_progress rows older
// than the same window are swept too: a row that old was never retried,
// so the operation is certainly dead (inline minute-scale reclamation in
// TryStartOperation covers the hot retry path; this is the backstop).
// // Ref: .jeos/sections/103-ai-agent-executor.md (Executor-Level Write
// Idempotency)
func HandleMaintenancePruneAgentIdempotency(ctx context.Context, _ *asynq.Task) error {
	slog.Info("maintenance:prune_agent_idempotency — pruning terminal idempotency rows")

	if dbPool == nil {
		return errors.New("maintenance:prune_agent_idempotency: database pool not registered")
	}

	days := 30
	if appSettings != nil {
		days = appSettings.GetIntOr(ctx, "agent.idempotency_retention_days", 30)
	}
	if days <= 0 {
		slog.Info("maintenance:prune_agent_idempotency — disabled by retention setting", "days", days)
		return nil
	}

	tag, err := gen.New(dbPool.Writer).SweepAgentOperationIdempotency(ctx, int32(days))
	if err != nil {
		return fmt.Errorf("maintenance:prune_agent_idempotency: %w", err)
	}

	slog.Info("maintenance:prune_agent_idempotency — sweep complete", "deleted", tag, "retention_days", days)

	return nil
}

// HandleMaintenancePruneOAuthRecords deletes OAuth rows past their retention
// window (§120): expired authorization codes and expired-but-unrevoked tokens
// after mcp.oauth_record_retention_days (default 30), revoked token rows
// after mcp.oauth_revoked_retention_days (default 90), and client
// registrations with no token or code rows after mcp.oauth_client_idle_days
// (default 30). Revoked refresh rows are kept longer because the
// reuse-detection path needs the row to exist to distinguish a replayed
// token from an unknown one; idle-client pruning bounds DCR spam. A setting
// <= 0 skips that sweep (keep forever).
func HandleMaintenancePruneOAuthRecords(ctx context.Context, _ *asynq.Task) error {
	slog.Info("maintenance:prune_oauth_records — pruning expired OAuth records")

	if dbPool == nil {
		return errors.New("maintenance:prune_oauth_records: database pool not registered")
	}

	recordDays := 30
	revokedDays := 90
	idleDays := 30

	if appSettings != nil {
		recordDays = appSettings.GetIntOr(ctx, "mcp.oauth_record_retention_days", 30)
		revokedDays = appSettings.GetIntOr(ctx, "mcp.oauth_revoked_retention_days", 90)
		idleDays = appSettings.GetIntOr(ctx, "mcp.oauth_client_idle_days", 30)
	}

	// The four sweep statements are compile-time constants — they unroll
	// into generated queries carrying the same make_interval(days) shape.
	qw := gen.New(dbPool.Writer)

	sweeps := []struct {
		name string
		days int
		exec func(context.Context, int32) (int64, error)
	}{
		{"authorization_codes", recordDays, qw.PruneOAuthAuthorizationCodes},
		{"expired_tokens", recordDays, qw.PruneExpiredOAuthTokens},
		{"revoked_tokens", revokedDays, qw.PruneRevokedOAuthTokens},
		{"idle_clients", idleDays, qw.PruneIdleOAuthClients},
	}

	for _, s := range sweeps {
		if s.days <= 0 {
			continue
		}

		affected, err := s.exec(ctx, int32(s.days))
		if err != nil {
			slog.Error("maintenance:prune_oauth_records failed", "sweep", s.name, "error", err)
			return err
		}

		if affected > 0 {
			slog.Info("maintenance:prune_oauth_records swept", "sweep", s.name, "deleted", affected)
		}
	}

	return nil
}

// HotelDirectorySyncer pulls active hotel providers' content feeds into
// travel_hotels (§67, ADR-124). Local interface so worker does not import the
// travel package's service surface.
type HotelDirectorySyncer interface {
	SyncHotelDirectory(ctx context.Context) error
}

// hotelDirectorySyncer is the registered implementation. Nil until wired by
// server.go.
var hotelDirectorySyncer HotelDirectorySyncer

// RegisterHotelDirectorySyncer injects the adapter for the
// travel:sync_hotel_directory task.
func RegisterHotelDirectorySyncer(s HotelDirectorySyncer) {
	hotelDirectorySyncer = s
}

// HandleTravelSyncHotelDirectory runs the daily hotel-directory feed sync —
// providers without extra.hotels_endpoint are skipped inside the service.
func HandleTravelSyncHotelDirectory(ctx context.Context, _ *asynq.Task) error {
	slog.Info("travel:sync_hotel_directory — syncing provider hotel feeds")

	if hotelDirectorySyncer == nil {
		return errors.New("travel:sync_hotel_directory: service not registered")
	}

	if err := hotelDirectorySyncer.SyncHotelDirectory(ctx); err != nil {
		slog.Error("travel:sync_hotel_directory failed", "error", err)
		return err
	}

	return nil
}

// CouponFeedSyncer imports external deal feeds into coupons (§55 Deal Feed
// Import). Local interface so worker does not import the coupons package's
// service surface — mirrors HotelDirectorySyncer.
type CouponFeedSyncer interface {
	// SyncEnabledFeeds fans out coupon:import_feed per enabled source.
	SyncEnabledFeeds(ctx context.Context) error
	// SyncFeedSource imports one feed source by ID.
	SyncFeedSource(ctx context.Context, feedID pgtype.UUID) error
}

// couponFeedSyncer is the registered implementation. Nil until wired by
// server.go.
var couponFeedSyncer CouponFeedSyncer

// RegisterCouponFeedSyncer injects the adapter for the coupon:sync_feeds and
// coupon:import_feed tasks.
func RegisterCouponFeedSyncer(s CouponFeedSyncer) {
	couponFeedSyncer = s
}

// HandleCouponSyncFeeds is the hourly cron fan-out: one coupon:import_feed
// task per enabled coupon_feed_sources row (§55).
func HandleCouponSyncFeeds(ctx context.Context, _ *asynq.Task) error {
	slog.Info("coupon:sync_feeds — fanning out to enabled feed sources")

	if couponFeedSyncer == nil {
		return errors.New("coupon:sync_feeds: service not registered")
	}

	if err := couponFeedSyncer.SyncEnabledFeeds(ctx); err != nil {
		slog.Error("coupon:sync_feeds failed", "error", err)
		return err
	}

	return nil
}

// HandleCouponImportFeed imports one feed source; payload {"feed_id":"uuid"}.
func HandleCouponImportFeed(ctx context.Context, task *asynq.Task) error {
	if couponFeedSyncer == nil {
		return errors.New("coupon:import_feed: service not registered")
	}

	var payload struct {
		FeedID string `json:"feed_id"`
	}

	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("coupon:import_feed: bad payload: %w", err)
	}

	feedID, err := scanUUID(payload.FeedID)
	if err != nil {
		return fmt.Errorf("coupon:import_feed: %w", err)
	}

	slog.Info("coupon:import_feed — syncing feed source", "feed_id", payload.FeedID)

	if err := couponFeedSyncer.SyncFeedSource(ctx, feedID); err != nil {
		slog.Error("coupon:import_feed failed", "feed_id", payload.FeedID, "error", err)
		return err
	}

	return nil
}

// HandleMaintenancePrunePushTokens deletes stale/unresponsive push tokens older than 90 days.
func HandleMaintenancePrunePushTokens(ctx context.Context, _ *asynq.Task) error {
	slog.Info("maintenance:prune_push_tokens — pruning stale push tokens")

	if dbPool == nil {
		return errors.New("maintenance:prune_push_tokens: database pool not registered")
	}

	if err := gen.New(dbPool.Writer).PruneStalePushTokens(ctx); err != nil {
		slog.Error("maintenance:prune_push_tokens failed", "error", err)
		return err
	}

	return nil
}

// HandleModerationAutoHide checks if a reported entity has reached the
// auto-hide threshold and archives it. Enqueued after each report is created.
func HandleModerationAutoHide(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:moderation:auto_hide")

	if dbPool == nil {
		slog.Warn("task:moderation:auto_hide: no database, skipping")
		return nil
	}

	var payload struct {
		EntityType string `json:"entity_type"`
		EntityID   string `json:"entity_id"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:moderation:auto_hide: invalid payload", "error", err)
		return err
	}

	entityID, err := scanUUID(payload.EntityID)
	if err != nil {
		return fmt.Errorf("task:moderation:auto_hide: %w", err)
	}

	// Read the auto-hide threshold from system settings.
	// Default: 5 reports per system-settings-catalog.md.
	threshold := 5
	if appSettings != nil {
		threshold = appSettings.GetIntOr(ctx, "moderation.auto_hide_report_count", 5)
	}

	// Count pending reports for this entity.
	reportCount, err := gen.New(dbPool.Reader).CountPendingReportsByEntity(ctx, gen.CountPendingReportsByEntityParams{
		EntityType: payload.EntityType, EntityID: entityID,
	})
	if err != nil {
		slog.Error("task:moderation:auto_hide: failed to count reports", "entity_type", payload.EntityType, "entity_id", payload.EntityID, "error", err)
		return err
	}

	if int(reportCount) < threshold {
		slog.Info("task:moderation:auto_hide: below threshold, skipping", "entity_type", payload.EntityType, "entity_id", payload.EntityID, "report_count", reportCount, "threshold", threshold)

		return nil
	}

	// Archive the entity based on its type.
	return archiveReportedEntity(ctx, payload.EntityType, payload.EntityID, entityID, reportCount)
}

// archiveReportedEntity auto-hides a reported entity once it crosses the
// report threshold. content is archived, comments and DM messages are
// soft-deleted; user/space reports require human review and are only logged.
func archiveReportedEntity(ctx context.Context, entityType, entityIDStr string, entityID pgtype.UUID, reportCount int64) error {
	switch entityType {
	case "content":
		n, err := gen.New(dbPool.Writer).ArchiveContent(ctx,
			entityID,
		)
		if err != nil {
			slog.Error("task:moderation:auto_hide: failed to archive content", "content_id", entityIDStr, "error", err)
			return err
		}

		if n > 0 {
			slog.Info("task:moderation:auto_hide: content archived", "content_id", entityIDStr, "report_count", reportCount)
			// RSS-013: drop the auto-hidden item from cached feeds without
			// waiting for the hourly cron.
			scheduleRSSRegenerate(taskEnqueuer)
			// The indexer's published+public gate removes the archived row
			// from the posts index (its indexed status would otherwise stay
			// 'published' and keep surfacing in search results).
			EnqueueSearchIndexSync(ctx, entityTypeContent, entityID)
			// Unified-discussion spec: the public /thread page dies with the
			// archived row — this path bypasses content.Service's soft-delete
			// hook, so the anchor drop fires here instead.
			if threadAnchorDeleter != nil {
				if err := threadAnchorDeleter(ctx, entityID); err != nil {
					slog.Warn("task:moderation:auto_hide: thread anchor delete failed", "content_id", entityIDStr, "error", err)
				}
			}
		}

	case "comment":
		if err := gen.New(dbPool.Writer).SoftDeleteCommentByID(ctx, entityID); err != nil {
			slog.Error("task:moderation:auto_hide: failed to hide comment", "comment_id", entityIDStr, "error", err)
			return err
		}

		slog.Info("task:moderation:auto_hide: comment hidden", "comment_id", entityIDStr, "report_count", reportCount)

	case "message":
		if err := gen.New(dbPool.Writer).SoftDeleteDMMessageByID(ctx, entityID); err != nil {
			slog.Error("task:moderation:auto_hide: failed to hide message", "message_id", entityIDStr, "error", err)
			return err
		}

		slog.Info("task:moderation:auto_hide: message hidden", "message_id", entityIDStr, "report_count", reportCount)

	case "forum_reply":
		if err := gen.New(dbPool.Writer).SoftDeleteForumReply(ctx, entityID); err != nil {
			slog.Error("task:moderation:auto_hide: failed to hide forum reply", "reply_id", entityIDStr, "error", err)
			return err
		}

		slog.Info("task:moderation:auto_hide: forum reply hidden", "reply_id", entityIDStr, "report_count", reportCount)

	default:
		// user/space reports require human review — log but don't auto-hide.
		slog.Info("task:moderation:auto_hide: entity type requires human review", "entity_type", entityType, "entity_id", entityIDStr, "report_count", reportCount)
	}

	return nil
}

// HandleReportNotifyAdmin notifies the moderation team (every user holding
// the reports.review permission) that a new content report was submitted.
// For each recipient it inserts an in-app notification and enqueues a push
// delivery. Idempotent on report_id — duplicate deliveries are acceptable
// (the notification insert has no unique constraint, but the Asynq task
// dedup window + retry backoff prevents spam).
// // Ref: japaconnect-engineering/sections/51-content-reports-flagging.md.
func HandleReportNotifyAdmin(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:report:notify_admin")

	if dbPool == nil {
		slog.Warn("task:report:notify_admin: no database, skipping")
		return nil
	}

	var payload struct {
		ReportID string `json:"report_id"`

		EntityType     string `json:"entity_type"`
		EntityID       string `json:"entity_id"`
		Reason         string `json:"reason"`
		ReporterUserID string `json:"reporter_user_id"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:report:notify_admin: invalid payload", "error", err)
		return err
	}

	reportID, err := scanUUID(payload.ReportID)
	if err != nil {
		return fmt.Errorf("task:report:notify_admin: %w", err)
	}

	// Resolve every user with the reports.review permission for this platform.
	q := gen.New(dbPool.Reader)

	// Reporter identity for the admin_content_reported email template —
	// resolved once here rather than per recipient.
	reporterUsername := ""
	if rid, rerr := scanUUID(payload.ReporterUserID); rerr == nil {
		if u, uerr := q.GetUserByID(ctx, rid); uerr == nil {
			reporterUsername = u.Username
		}
	}

	recipients, err := q.ListUserIDsByPermissionKey(ctx,

		"reports.review",
	)
	if err != nil {
		slog.Error("task:report:notify_admin: failed to list recipients", "error", err)
		return err
	}

	if len(recipients) == 0 {
		slog.Info("task:report:notify_admin: no recipients with reports.review, skipping")
		return nil
	}

	// Build the notification content.
	title := "New content report"

	body := fmt.Sprintf("%s reported (%s)", payload.EntityType, payload.Reason)
	if payload.Reason == "" {
		body = payload.EntityType + " reported"
	}

	// /studio/moderation is the main-app moderator workbench — recipients with
	// reports.review resolve there with platform scope. The admin panel's
	// /reports path only exists on the admin app domain.
	actionURL := "/studio/moderation"
	subjectType := "content_report"
	actorType := "system"

	for _, recipientID := range recipients {
		// BUG-030: route the in-app row through NotificationCreator — the
		// effective pref gate, WS event, badge invalidation, and pref-gated
		// web+mobile push all apply. The hand-rolled push:deliver enqueue
		// below was removed: it duplicated the service's push for pref-on
		// reviewers and pushed to reviewers who disabled the channel.
		if notificationCreator == nil {
			slog.Warn("task:report:notify_admin: no notification creator registered, skipping")
			break
		}

		if err := notificationCreator.CreateNotification(ctx, recipientID,
			"report.new", actorType, pgtype.UUID{},
			subjectType, reportID, title, body, actionURL); err != nil {
			slog.Error("task:report:notify_admin: failed to insert notification", "error", err, "recipient_id", recipientID.String())
			continue
		}

		// ADR-055: admin_content_reported email alert for this reviewer.
		if to, eerr := q.GetUserEmailByID(ctx, recipientID); eerr == nil && to != "" {
			enqueueTemplatedEmail(to, "admin_content_reported", map[string]any{
				"reporter_username": reporterUsername,
				"entity_type":       payload.EntityType,
				"reason":            payload.Reason,
				"report_id":         payload.ReportID,
				"content_url":       resolveBaseURL(ctx) + actionURL,
			})
		}
	}

	slog.Info("task:report:notify_admin: notifications dispatched", "report_id", payload.ReportID, "recipients", len(recipients))

	return nil
}

// HandleDMCleanupDeclinedRequests purges dm_requests declined > 90 days ago.
func HandleDMCleanupDeclinedRequests(ctx context.Context, _ *asynq.Task) error {
	slog.Info("dm:cleanup_declined_requests — purging old declined requests")

	if dbPool == nil {
		return errors.New("dm:cleanup_declined_requests: database pool not registered")
	}

	if err := gen.New(dbPool.Writer).CleanupDeclinedDMRequests(ctx); err != nil {
		slog.Error("dm:cleanup_declined_requests failed", "error", err)
		return err
	}

	return nil
}

// HandleCouponTrackEvents flushes coupon_events to aggregate counters.
// Recounts total_clicks and total_copies from the events table into the
// coupons table. The coupon_events table is append-only so a full recount
// is safe and idempotent.
func HandleCouponTrackEvents(ctx context.Context, _ *asynq.Task) error {
	slog.Info("coupon:track_events — flushing coupon event counters")

	if dbPool == nil {
		return errors.New("coupon:track_events: database pool not registered")
	}

	w := gen.New(dbPool.Writer)

	// Update total_clicks from click events.
	if err := w.UpdateCouponClickCounts(ctx); err != nil {
		slog.Error("coupon:track_events: failed to update click counts", "error", err)
		return err
	}

	// Update total_copies from copy events.
	if err := w.UpdateCouponCopyCounts(ctx); err != nil {
		slog.Error("coupon:track_events: failed to update copy counts", "error", err)
		return err
	}

	return nil
}

// HandleCouponExpireCheck marks past-expiry coupons as expired.
func HandleCouponExpireCheck(ctx context.Context, _ *asynq.Task) error {
	slog.Info("coupon:expire_check — checking for expired coupons")

	if dbPool == nil {
		return errors.New("coupon:expire_check: database pool not registered")
	}

	if err := gen.New(dbPool.Writer).ExpireCoupons(ctx); err != nil {
		slog.Error("coupon:expire_check failed", "error", err)
		return err
	}

	return nil
}

// HandleAffiliateRecordClick persists click event to affiliate_link_events
// and increments denormalized click counters on the link and member rows.
// // The payload carries pre-hashed ip_hash and ua_hash (SHA-256 hex) from the
// redirect handler — raw PII never transits Asynq/Valkey (Section 56).
func HandleAffiliateRecordClick(ctx context.Context, t *asynq.Task) error {
	slog.Info("affiliate:record_click — persisting click event")

	var payload struct {
		LinkID      string `json:"link_id"`
		IPHash      string `json:"ip_hash"`
		UAHash      string `json:"ua_hash"`
		ReferrerURL string `json:"referrer_url"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("affiliate:record_click: invalid payload", "error", err)
		return err
	}

	_, err := requireDB()
	if err != nil {
		return err
	}

	linkID, err := scanUUID(payload.LinkID)
	if err != nil {
		return fmt.Errorf("affiliate:record_click: %w", err)
	}

	// Look up the link to get (required for the event row).
	link, err := gen.New(dbPool.Reader).GetAffiliateLinkByIDOnly(ctx, linkID)
	if err != nil {
		slog.Error("affiliate:record_click: link not found", "link_id", payload.LinkID, "error", err)
		return err
	}

	// Use the pre-hashed values directly (already SHA-256 hex from the
	// redirect handler). Re-hashing would hash the empty string since the
	// old payload field names didn't match.
	ipHashStr := payload.IPHash
	uaHashStr := payload.UAHash

	var referrerURL *string
	if payload.ReferrerURL != "" {
		referrerURL = &payload.ReferrerURL
	}

	if _, err := gen.New(dbPool.Writer).CreateAffiliateLinkEvent(ctx, gen.CreateAffiliateLinkEventParams{
		LinkID:        linkID,
		EventType:     "click",
		IpHash:        &ipHashStr,
		UserAgentHash: &uaHashStr,
		ReferrerUrl:   referrerURL,
	}); err != nil {
		slog.Error("affiliate:record_click failed", "error", err)
		return err
	}

	// Increment denormalized click counters (Section 56).
	if err := gen.New(dbPool.Writer).IncrementAffiliateLinkClicks(ctx, linkID); err != nil {
		slog.Error("affiliate:record_click: failed to increment link clicks", "link_id", payload.LinkID, "error", err)
	}

	if err := gen.New(dbPool.Writer).IncrementAffiliateMemberClicks(ctx, link.UserID); err != nil {
		slog.Error("affiliate:record_click: failed to increment member clicks", "user_id", link.UserID, "error", err)
	}

	slog.Info("affiliate:record_click — recorded", "link_id", payload.LinkID)

	return nil
}

// HandleTipsRecordLinkClick persists a click event to
// tip_external_link_clicks and increments the denormalized click_count on
// tip_external_links (§125 external link tracking). The payload carries
// pre-hashed ip_hash/ua_hash (SHA-256 hex) from the /out redirect handler —
// raw PII never transits Asynq/Valkey (§56 pattern).
func HandleTipsRecordLinkClick(ctx context.Context, t *asynq.Task) error {
	var payload struct {
		LinkID      string `json:"link_id"`
		IPHash      string `json:"ip_hash"`
		UAHash      string `json:"ua_hash"`
		ReferrerURL string `json:"referrer_url"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("tips:record_link_click: invalid payload", "error", err)
		return err
	}

	if _, err := requireDB(); err != nil {
		return err
	}

	linkID, err := scanUUID(payload.LinkID)
	if err != nil {
		return fmt.Errorf("tips:record_link_click: %w", err)
	}

	// Link may have been deleted between redirect and task run — clicks on
	// dead links are dropped, not retried.
	if _, err := gen.New(dbPool.Reader).GetTipExternalLinkByID(ctx, linkID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("tips:record_link_click: %w", err)
	}

	ipHashStr := payload.IPHash
	uaHashStr := payload.UAHash
	var referrerURL *string
	if payload.ReferrerURL != "" {
		referrerURL = &payload.ReferrerURL
	}

	if err := gen.New(dbPool.Writer).InsertTipLinkClick(ctx, gen.InsertTipLinkClickParams{
		LinkID:        linkID,
		IpHash:        &ipHashStr,
		UserAgentHash: &uaHashStr,
		ReferrerUrl:   referrerURL,
	}); err != nil {
		slog.Error("tips:record_link_click failed", "error", err)
		return err
	}

	if err := gen.New(dbPool.Writer).IncrementTipLinkClickCount(ctx, linkID); err != nil {
		slog.Error("tips:record_link_click: failed to increment click_count", "link_id", payload.LinkID, "error", err)
	}

	return nil
}

// HandleRedirectRecordHit increments hit_count/last_hit_at for a redirect rule.
// Moved off the request path (was a per-request goroutine in redirects.Service).
func HandleRedirectRecordHit(ctx context.Context, t *asynq.Task) error {
	var payload struct {
		RedirectID string `json:"redirect_id"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("redirect:record_hit: invalid payload", "error", err)
		return err
	}

	q, err := requireDB()
	if err != nil {
		return err
	}

	redirectID, err := scanUUID(payload.RedirectID)
	if err != nil {
		return fmt.Errorf("redirect:record_hit: %w", err)
	}

	if err := q.RecordRedirectHit(ctx,
		redirectID,
	); err != nil {
		slog.Error("redirect:record_hit failed", "redirect_id", payload.RedirectID, "error", err)
		return err
	}

	return nil
}

// HandleAffiliateCreditCommission credits commission after payment succeeds.
// // Per Section 56 Commission Crediting, this handler:
// 1. Looks up the affiliate link by code and resolves the commission rate.
// 2. Calculates commission using integer math (amount in kobo × rate in basis
// points / 10000) — never float (Bug Hunter's Guide §1.3).
// 3. Credits the wallet via the immutable ledger inside a transaction holding
// pg_advisory_xact_lock to prevent double-spend (§13).
// 4. Inserts a conversion event in affiliate_link_events.
// 5. Increments denormalized counters on the link and member rows.
// 6. Deletes the jc:aff_click attribution key to prevent double-crediting.
func HandleAffiliateCreditCommission(ctx context.Context, t *asynq.Task) error {
	slog.Info("affiliate:credit_commission — crediting commission")

	var payload struct {
		PaymentID   string `json:"payment_id"`
		UserID      string `json:"user_id"`
		Amount      int64  `json:"amount"`
		LinkCode    string `json:"link_code"`
		PurposeType string `json:"purpose_type"`
		ProductID   string `json:"product_id"`
	}

	if err := parsePayloadOrSkip(t, &payload); err != nil {
		slog.Error("affiliate:credit_commission: invalid payload", "error", err)
		return err
	}

	if payload.LinkCode == "" {
		slog.Info("affiliate:credit_commission: no affiliate link, skipping")
		return nil
	}

	if _, err := requireDB(); err != nil {
		return err
	}

	// Look up the affiliate link by code (needed for link_id, ,
	// and user_id for counter increments and conversion event).
	link, err := gen.New(dbPool.Reader).GetAffiliateLinkByCode(ctx, payload.LinkCode)
	if err != nil {
		slog.Warn("affiliate:credit_commission: link not found or inactive", "link_code", payload.LinkCode, "error", err)
		return nil
	}

	// Resolve the commission rate from system_settings via the join query.
	commissionInfo, err := gen.New(dbPool.Reader).GetAffiliateCommissionInfo(ctx, payload.LinkCode)
	if err != nil {
		slog.Warn("affiliate:credit_commission: commission info not found", "link_code", payload.LinkCode, "error", err)
		return nil
	}

	memberUserID := commissionInfo.UserID

	if commissionInfo.CommissionRate <= 0 {
		slog.Info("affiliate:credit_commission: no commission rate configured")
		return nil
	}

	// Integer math: convert rate to basis points (1% = 100 bps) and compute
	// commission = amount_kobo * rate_bps / 10000. This avoids float
	// precision loss (Bug Hunter's Guide §1.3).
	rateBps := int64(math.Round(commissionInfo.CommissionRate * 100))

	commission := payload.Amount * rateBps / 10000
	if commission <= 0 {
		return nil
	}

	paymentID, err := scanUUID(payload.PaymentID)
	if err != nil {
		return fmt.Errorf("affiliate:credit_commission: %w", err)
	}

	// Credit the wallet via the immutable ledger inside a transaction holding
	// pg_advisory_xact_lock(user_id) to serialize concurrent balance
	// mutations (Bug Hunter's Guide §13 — double-spend prevention).
	tx, err := dbPool.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("affiliate:credit_commission: beginning tx: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	done, err := creditCommissionTx(ctx, tx, memberUserID, link.ID, paymentID, commission, payload.PaymentID)
	if done || err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("affiliate:credit_commission: committing tx: %w", err)
	}

	deleteAttributionKey(ctx, payload.ProductID, payload.PurposeType, payload.UserID)

	slog.Info("affiliate:credit_commission — credited", "amount", commission, "link_code", payload.LinkCode)

	return nil
}

// creditCommissionTx runs the wallet-credit transaction body: advisory lock,
// ledger insert, conversion event, and counter increments. It returns
// done=true when the commission was already credited (idempotent) so the
// caller can return early without committing.
func creditCommissionTx(ctx context.Context, tx pgx.Tx, memberUserID, linkID, paymentID pgtype.UUID, commission int64, paymentIDStr string) (bool, error) {
	qtx := ledger.New(gen.New(tx))

	// Lock key MUST match the wallet package's "wallet::<user>" form (double
	// colon) — a single-colon key hashes to a different advisory lock and the
	// two paths would run concurrently, corrupting resulting_balance (ALG-023).
	lockKey := "wallet::" + memberUserID.String()
	if err := qtx.WalletAdvisoryXactLock(ctx, lockKey); err != nil {
		return false, fmt.Errorf("affiliate:credit_commission: acquiring wallet lock: %w", err)
	}

	currentBalance, err := qtx.GetLatestBalance(ctx, gen.GetLatestBalanceParams{
		UserID:     memberUserID,
		LedgerType: "credits",
	})
	if err != nil {
		// No rows = zero balance; a real error must propagate rather than
		// write a ledger row with a wrong resulting_balance.
		if !errors.Is(err, pgx.ErrNoRows) {
			return false, fmt.Errorf("affiliate:credit_commission: reading credits balance: %w", err)
		}

		currentBalance = 0
	}

	newBalance := currentBalance + commission

	source := "affiliate_commission"
	refStr := paymentID.String()
	idempotencyKey := "commission:" + paymentIDStr
	reason := "Affiliate commission"

	if _, err := qtx.InsertLedgerEntry(ctx, gen.InsertLedgerEntryParams{
		UserID:           memberUserID,
		LedgerType:       "credits",
		Operation:        "earn",
		Amount:           commission,
		ResultingBalance: newBalance,
		Source:           &source,
		ActorUserID:      memberUserID,
		Reference:        &refStr,
		IdempotencyKey:   &idempotencyKey,
		Reason:           &reason,
	}); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			slog.Info("affiliate:credit_commission: already credited (idempotent)", "payment_id", paymentIDStr)

			return true, nil
		}

		slog.Error("affiliate:credit_commission: failed to credit wallet", "error", err)

		return false, err
	}

	// Insert the conversion event (Section 56 Commission Crediting).
	commissionNumeric := pgtype.Numeric{}
	if err := commissionNumeric.Scan(strconv.FormatInt(commission, 10)); err != nil {
		slog.Warn("affiliate:credit_commission: failed to scan commission numeric", "error", err)

		return false, nil
	}

	if _, err := qtx.CreateAffiliateLinkEvent(ctx, gen.CreateAffiliateLinkEventParams{
		LinkID:             linkID,
		EventType:          "conversion",
		ConvertedPaymentID: paymentID,
		CommissionAmount:   commissionNumeric,
	}); err != nil {
		slog.Error("affiliate:credit_commission: failed to create conversion event", "link_id", linkID, "error", err)
	}

	// Increment denormalized counters (link + member).
	if err := qtx.IncrementAffiliateLinkConversions(ctx, gen.IncrementAffiliateLinkConversionsParams{
		Commission: commissionNumeric, LinkID: linkID,
	}); err != nil {
		slog.Error("affiliate:credit_commission: failed to increment link conversions", "link_id", linkID, "error", err)
	}

	if err := qtx.IncrementAffiliateMemberConversions(ctx, gen.IncrementAffiliateMemberConversionsParams{
		Commission: commissionNumeric, UserID: memberUserID,
	}); err != nil {
		slog.Error("affiliate:credit_commission: failed to increment member conversions", "user_id", memberUserID, "error", err)
	}

	return false, nil
}

// deleteAttributionKey deletes the jc:aff_click:* attribution key so the same
// click can't be double-credited (Section 56 Commission Crediting). Uses the
// same purpose_type→product_type mapping as the payment webhook (BUG-004) —
// the key was stored with the affiliate product_type, not the payment
// purpose_type.
func deleteAttributionKey(ctx context.Context, productID, purposeType, userID string) {
	if rdb == nil {
		return
	}

	var purposeID pgtype.UUID
	if productID != "null" {
		_ = purposeID.Scan(productID)
	}

	affProductType, affProductID := paymentPurposeToAffiliateProduct(purposeType, purposeID)

	attrKey := valkey.MustKey("aff_click:%s:%s:%s", userID, affProductType, affProductID)
	if err := rdb.Del(ctx, attrKey).Err(); err != nil {
		slog.Warn("affiliate:credit_commission: failed to delete attribution key", "key", attrKey, "error", err)
	}
}

// HandleAffiliateExpireCheck deactivates links for suspended/banned members.
func HandleAffiliateExpireCheck(ctx context.Context, _ *asynq.Task) error {
	slog.Info("affiliate:expire_check — deactivating links for suspended members")

	if dbPool == nil {
		return errors.New("affiliate:expire_check: database pool not registered")
	}

	if err := gen.New(dbPool.Writer).DeactivateLinksForSuspendedMembers(ctx); err != nil {
		slog.Error("affiliate:expire_check failed", "error", err)
		return err
	}

	return nil
}

// HandleWikiRefreshPage composes one wiki page revision through the grounded
// pipeline (spec 2026-12-23 amendment 2). Enqueued in batches by the
// wiki.refresh_space agent tool — one task per page so per-page failures
// retry independently and never block the batch.
func HandleWikiRefreshPage(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:wiki:refresh_page")

	if wikiRefreshProcessor == nil {
		slog.Warn("task:wiki:refresh_page: no wiki refresh processor registered, skipping")
		return nil
	}

	var payload struct {
		SpaceSlug   string `json:"space_slug"`
		PageSlug    string `json:"page_slug"`
		Direction   string `json:"direction"`
		ActorUserID string `json:"actor_user_id"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:wiki:refresh_page: invalid payload", "error", err)
		return errors.Join(fmt.Errorf("wiki:refresh_page: %w", err), asynq.SkipRetry)
	}

	if payload.SpaceSlug == "" || payload.PageSlug == "" {
		return fmt.Errorf("wiki:refresh_page: space_slug and page_slug are required: %w", asynq.SkipRetry)
	}

	if err := wikiRefreshProcessor.RefreshPage(ctx, payload.SpaceSlug, payload.PageSlug, payload.Direction, payload.ActorUserID); err != nil {
		slog.Error("task:wiki:refresh_page: failed", "space", payload.SpaceSlug, "page", payload.PageSlug, "error", err)
		return err
	}

	slog.Info("task:wiki:refresh_page: completed", "space", payload.SpaceSlug, "page", payload.PageSlug)

	return nil
}

// HandleWikiSeedStubPages auto-seeds the 7 default wiki sub-pages for a
// Country Space when wiki.enabled is activated (§80, ADR-088).
// The task is idempotent: if the stub pages already exist (matched by
// + space_id + slug), the processor skips them.
func HandleWikiSeedStubPages(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:wiki:seed_stub_pages")

	if wikiSeedStubPagesProcessor == nil {
		slog.Warn("task:wiki:seed_stub_pages: no wiki seed processor registered, skipping")
		return nil
	}

	var payload struct {
		SpaceID string `json:"space_id"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:wiki:seed_stub_pages: invalid payload", "error", err)
		return err
	}

	if payload.SpaceID == "" {
		return errors.New("wiki:seed_stub_pages: space_id is required")
	}

	if err := wikiSeedStubPagesProcessor.SeedStubPages(ctx, payload.SpaceID); err != nil {
		slog.Error("task:wiki:seed_stub_pages: failed", "space_id", payload.SpaceID, "error", err)
		return err
	}

	slog.Info("task:wiki:seed_stub_pages: completed", "space_id", payload.SpaceID)

	return nil
}

// HandleWikiSeedAttractions bulk-seeds attraction wiki spaces under a geo
// parent from Wikidata (§80 attractions amendment). The task is idempotent:
// the processor dedups on the wikidata_id custom field / wiki_content stamp
// and slug, so retries never double-create.
func HandleWikiSeedAttractions(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:wiki:seed_attractions")

	if wikiSeedAttractionsProcessor == nil {
		slog.Warn("task:wiki:seed_attractions: no seed processor registered, skipping")
		return nil
	}

	var payload struct {
		ParentSpaceID string `json:"parent_space_id"`
		Limit         int    `json:"limit"`
		DryRun        bool   `json:"dry_run"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:wiki:seed_attractions: invalid payload", "error", err)
		return err
	}

	if payload.ParentSpaceID == "" {
		return errors.New("wiki:seed_attractions: parent_space_id is required")
	}

	if err := wikiSeedAttractionsProcessor.SeedAttractions(ctx, payload.ParentSpaceID, payload.Limit, payload.DryRun); err != nil {
		slog.Error("task:wiki:seed_attractions: failed", "parent_space_id", payload.ParentSpaceID, "error", err)
		return err
	}

	slog.Info("task:wiki:seed_attractions: completed", "parent_space_id", payload.ParentSpaceID)

	return nil
}

// HandleWikiPopulateFacts enriches a space's wiki page custom fields with
// Wikidata general-info facts (§11 task catalog). Delegates to the registered
// WikiFactsProcessor (spaces.ProcessorAdapter).
func HandleWikiPopulateFacts(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:wiki:populate_facts")

	if wikiFactsProcessor == nil {
		slog.Warn("task:wiki:populate_facts: no facts processor registered, skipping")
		return nil
	}

	var payload struct {
		SpaceID   string `json:"space_id"`
		DryRun    bool   `json:"dry_run"`
		Overwrite bool   `json:"overwrite"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:wiki:populate_facts: invalid payload", "error", err)
		return err
	}

	if payload.SpaceID == "" {
		return errors.New("wiki:populate_facts: space_id is required")
	}

	if err := wikiFactsProcessor.PopulateWikiFacts(ctx, payload.SpaceID, payload.DryRun, payload.Overwrite); err != nil {
		slog.Error("task:wiki:populate_facts: failed", "space_id", payload.SpaceID, "error", err)
		return err
	}

	slog.Info("task:wiki:populate_facts: completed", "space_id", payload.SpaceID)

	return nil
}

// HandleWikiFieldsPropagate busts JCE comparison caches for one entity after a
// wiki fields/mixed revision containing value-affecting ops (set_value,
// upsert_field) is approved (§80 Community Field Ops, §30 Sub-spec 5).
// The task is idempotent: entities referenced by no comparison are a no-op and
// cache deletion is best-effort, so retries are safe.
func HandleWikiFieldsPropagate(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:wiki:fields_propagate")

	if wikiFieldsPropagator == nil {
		slog.Warn("task:wiki:fields_propagate: no propagator registered, skipping")
		return nil
	}

	var payload struct {
		EntityType string `json:"entity_type"`
		EntityID   string `json:"entity_id"`
	}

	if err := parsePayload(t, &payload); err != nil {
		slog.Error("task:wiki:fields_propagate: invalid payload", "error", err)
		return err
	}

	if payload.EntityType == "" || payload.EntityID == "" {
		return errors.New("wiki:fields_propagate: entity_type and entity_id are required")
	}

	if err := wikiFieldsPropagator.PropagateFields(ctx, payload.EntityType, payload.EntityID); err != nil {
		slog.Error("task:wiki:fields_propagate: failed",
			"entity_type", payload.EntityType, "entity_id", payload.EntityID, "error", err)
		return err
	}

	slog.Info("task:wiki:fields_propagate: completed",
		"entity_type", payload.EntityType, "entity_id", payload.EntityID)

	return nil
}

// HandleBroadcastDispatchScheduled dispatches due admin_broadcasts rows:
// a broadcast notification for every user in the stored target scope,
// then sent_at + recipient_count stamped. §35 — runs every minute via
// the Asynq scheduler (empty payload = sweep all due rows) and is also
// enqueued with {broadcast_id} by the immediate-send paths (POST
// /admin/broadcast without a schedule, POST /admin/broadcasts/:id/send)
// to kick a targeted dispatch — Rule 8 keeps the per-recipient fan-out
// off the request path.
func HandleBroadcastDispatchScheduled(ctx context.Context, t *asynq.Task) error {
	if dbPool == nil {
		slog.Warn("task:broadcast:dispatch_scheduled: no database, skipping")
		return nil
	}

	var p struct {
		BroadcastID string `json:"broadcast_id"`
	}
	if len(t.Payload()) > 0 {
		_ = json.Unmarshal(t.Payload(), &p)
	}

	q := gen.New(dbPool.Writer)

	// Targeted kick: dispatch one due row (the immediate-send paths make
	// the row due before enqueueing, so the same due/claim semantics
	// apply — a row that's already sent, claimed, or not yet due is a
	// no-op). Writer pool avoids replica lag: the row was just written.
	if p.BroadcastID != "" {
		var id pgtype.UUID
		if err := id.Scan(p.BroadcastID); err != nil {
			return fmt.Errorf("task:broadcast:dispatch_scheduled: bad broadcast_id: %w: %w", err, asynq.SkipRetry)
		}

		b, err := q.GetAdminBroadcastByID(ctx, id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // row deleted between enqueue and dispatch
			}
			return fmt.Errorf("task:broadcast:dispatch_scheduled: load broadcast: %w", err)
		}

		if b.SentAt.Valid || !b.ScheduledAt.Valid || b.ScheduledAt.Time.After(time.Now()) {
			return nil
		}

		dispatchBroadcast(ctx, q, b.ID, b.Title, b.Body, b.Target, b.TargetID)

		return nil
	}

	due, err := gen.New(dbPool.Reader).ListDueScheduledBroadcasts(ctx)
	if err != nil {
		slog.Error("task:broadcast:dispatch_scheduled: query failed", "error", err)
		return err
	}

	for _, b := range due {
		dispatchBroadcast(ctx, q, b.ID, b.Title, b.Body, b.Target, b.TargetID)
	}

	return nil
}

// dispatchBroadcast delivers one due admin_broadcasts row: claim → scope
// resolve → pref-filtered insert → unread invalidation → channel fan-out
// → mark sent. Transient failures roll the claim back for retry; a
// stored target outside {all, user_group, geo_space} is a permanent data
// error and reverts the row to draft (otherwise the sweep would retry it
// every minute forever — reachable only via direct DB writes since the
// API whitelists targets).
func dispatchBroadcast(ctx context.Context, q *gen.Queries, id pgtype.UUID, title, body, target string, targetID pgtype.UUID) {
	// Claim the row atomically before dispatch — closes the race where a
	// manual send (or a second worker) could double-insert notifications
	// for a due scheduled broadcast. 0 rows = already claimed/sent.
	claimed, err := q.ClaimBroadcast(ctx, id)
	if err != nil {
		slog.Error("task:broadcast:dispatch_scheduled: claim failed", "id", id, "error", err)
		return
	}

	if claimed == 0 {
		return
	}

	var recipients []pgtype.UUID

	switch target {
	case "geo_space":
		recipients, err = q.ListActiveUserIDsByGeoSpace(ctx, targetID)
	case "user_group":
		recipients, err = q.ListActiveUserIDsByGroup(ctx, targetID)
	case "all", "":
		recipients, err = q.ListActiveUserIDs(ctx)
	default:
		// Unknown scope — never fall through to "all" (BUG-031): a bad
		// stored row must not mass-notify every active user.
		slog.Error("task:broadcast:dispatch_scheduled: invalid target — reverted to draft", "id", id, "target", target)
		_ = q.ResetBroadcastToDraft(ctx, id)
		return
	}
	if err != nil {
		slog.Error("task:broadcast:dispatch_scheduled: scope resolve failed", "id", id, "error", err)
		_ = q.UnclaimBroadcast(ctx, id)
		return
	}

	delivered := 0

	if len(recipients) > 0 {
		// BUG-001: param order — Column1 is the recipients array.
		// BUG-027: the INSERT filters on each recipient's effective
		// in-app preference for 'broadcast' and returns the delivered
		// (id, recipient_id) set.
		inserted, err := q.CreateBroadcastNotifications(ctx, gen.CreateBroadcastNotificationsParams{
			Column1:   recipients,
			Title:     title,
			Body:      &body,
			CreatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
		})
		if err != nil {
			slog.Error("task:broadcast:dispatch_scheduled: notify failed", "id", id, "error", err)
			_ = q.UnclaimBroadcast(ctx, id)
			return
		}

		// BUG-027: invalidate the unread-count cache for inserted
		// recipients so the badge reflects the broadcast.
		if rdb != nil {
			for _, row := range inserted {
				if err := rdb.Del(ctx, valkey.MustKey("notif_unread:%s", row.RecipientID.String())).Err(); err != nil {
					slog.Warn("task:broadcast:dispatch_scheduled: unread invalidation failed", "user_id", row.RecipientID.String(), "error", err)
				}
			}
		}

		// BUG-027: fan out email/web-push/mobile-push to recipients
		// whose effective preferences enable them (the 'broadcast'
		// type seeds default_email=true). recipient_count is the
		// distinct set reached on any channel.
		delivered = enqueueBroadcastChannels(ctx, q, recipients, title, body, inserted)
	}

	// #nosec G115 // recipient count bounded by user table size
	if err := q.MarkBroadcastSent(ctx, gen.MarkBroadcastSentParams{ID: id, RecipientCount: int32(delivered)}); err != nil {
		slog.Error("task:broadcast:dispatch_scheduled: mark sent failed", "id", id, "error", err)
		return
	}

	slog.Info("task:broadcast:dispatch_scheduled: sent", "id", id, "recipients", delivered)
}

// enqueueBroadcastChannels fans out the non-in-app broadcast channels —
// email, web push, and §77 mobile push — to every targeted recipient
// whose effective preference enables them. inserted carries the
// (notification_id, recipient_id) rows actually created; recipients
// without a row (in-app pref off) get inline-content send_push payloads
// instead. Returns the distinct set of users reached on ANY channel for
// the broadcast record.
// BUG-027: previously broadcasts were in-app only regardless of the
// 'broadcast' type's default_email=true and any per-user overrides.
func enqueueBroadcastChannels(ctx context.Context, q *gen.Queries, recipients []pgtype.UUID, title, body string, inserted []gen.CreateBroadcastNotificationsRow) int {
	notifByUser := make(map[pgtype.UUID]pgtype.UUID, len(inserted))
	reached := make(map[pgtype.UUID]struct{}, len(inserted))
	for _, row := range inserted {
		notifByUser[row.RecipientID] = row.ID
		reached[row.RecipientID] = struct{}{}
	}

	if taskEnqueuer == nil || len(recipients) == 0 {
		return len(reached)
	}

	channels, err := q.ListBroadcastChannelRecipients(ctx, recipients)
	if err != nil {
		slog.Error("broadcast: resolve channel recipients failed", "error", err)
		return len(reached)
	}

	for _, r := range channels {
		if r.WantsEmail {
			payload, mErr := json.Marshal(map[string]any{
				"to":            r.Email,
				"subject":       title,
				"body":          body,
				"type":          "broadcast",
				"template_slug": "broadcast",
				"template_data": map[string]any{
					"title":      title,
					"body":       body,
					"type_label": "Announcement",
					"cta_label":  "Read announcement",
					// Broadcasts have no canonical public URL — the CTA opens
					// the recipient's notification inbox where the broadcast
					// is pinned. Sent relative; the email pipeline absolutizes.
					"action_url": "/notifications",
				},
			})
			if mErr == nil {
				if err := taskEnqueuer.Enqueue(TypeEmailSend, payload); err != nil {
					slog.Warn("broadcast: enqueue email failed", "user_id", r.UserID.String(), "error", err)
				} else {
					reached[r.UserID] = struct{}{}
				}
			}
		}

		if r.WantsPush {
			payload, mErr := json.Marshal(map[string]string{
				"user_id": r.UserID.String(),
				"title":   title,
				"body":    body,
			})
			if mErr == nil {
				if err := taskEnqueuer.Enqueue(TypePushDelivery, payload); err != nil {
					slog.Warn("broadcast: enqueue push failed", "user_id", r.UserID.String(), "error", err)
				} else {
					reached[r.UserID] = struct{}{}
				}
			}
		}
	}

	// §77 mobile push: one notification:send_push per push-enabled
	// recipient with an active FCM/APNs device token (PushAdapter fans
	// out to all tokens). Recipients that got an in-app row key the push
	// on notification_id; push-only recipients (in-app pref off) carry
	// inline title/body — the send_push contract accepts either.
	pushTargets, err := q.ListBroadcastPushTargets(ctx, recipients)
	if err != nil {
		slog.Error("broadcast: resolve push targets failed", "error", err)
		return len(reached)
	}

	for _, t := range pushTargets {
		p := map[string]string{"device_token_id": t.DeviceTokenID.String()}
		if notifID, ok := notifByUser[t.UserID]; ok {
			p["notification_id"] = notifID.String()
		} else {
			p["title"] = title
			p["body"] = body
		}

		payload, mErr := json.Marshal(p)
		if mErr == nil {
			if err := taskEnqueuer.Enqueue(TypeNotificationSendPush, payload); err != nil {
				slog.Warn("broadcast: enqueue mobile push failed", "user_id", t.UserID.String(), "error", err)
			} else {
				reached[t.UserID] = struct{}{}
			}
		}
	}

	return len(reached)
}

// HandleHonchoRetentionSweep prunes Honcho context entries older than
// JC_HONCHO_RETENTION_DAYS (default 90; 0 disables). Iterates users in
// batches of 500 and calls DeleteEntry on expired entries. No-op when no
// Honcho deployment exists. Daily via the Asynq scheduler (§11).
func HandleHonchoRetentionSweep(ctx context.Context, _ *asynq.Task) error {
	if honchoSweeper == nil || dbPool == nil {
		return nil
	}

	days := 90
	if v := os.Getenv("JC_HONCHO_RETENTION_DAYS"); v != "" {
		// #nosec G109 // env var, parse error falls through to default
		if n, err := strconv.Atoi(v); err == nil {
			days = n
		}
	}

	if days <= 0 {
		slog.Info("task:honcho:retention_sweep: disabled (retention_days <= 0)")
		return nil
	}

	cutoff := time.Now().AddDate(0, 0, -days)
	deleted := 0

	for offset := 0; ; offset += 500 {
		ids, err := gen.New(dbPool.Reader).ListUserIDsForRetentionSweep(ctx, int32(offset))
		if err != nil {
			slog.Error("task:honcho:retention_sweep: user page failed", "offset", offset, "error", err)
			return err
		}

		if len(ids) == 0 {
			break
		}

		for _, uid := range ids {
			entries, err := honchoSweeper.GetContext(ctx, uid.String())
			if err != nil {
				slog.Warn("task:honcho:retention_sweep: fetch failed", "user_id", uid, "error", err)
				continue
			}

			for _, e := range entries {
				if e.CreatedAt.After(cutoff) {
					continue
				}

				if err := honchoSweeper.DeleteEntry(ctx, uid.String(), e.ID); err != nil {
					slog.Warn("task:honcho:retention_sweep: delete failed", "user_id", uid, "entry", e.ID, "error", err)
					continue
				}

				deleted++
			}
		}
	}

	slog.Info("task:honcho:retention_sweep: complete", "entries_deleted", deleted, "cutoff", cutoff)
	return nil
}

// HandleGeoPopulateScope fans out space:auto_populate to spaces inside a
// scope — driven from Control → Seeds. Payload: {geo_code, level?, limit?}.
// Selects spaces in the country at the given level that still lack header
// media, then enqueues a populate task per space (deduped by the enqueuer's
// per-space collapse).
func HandleGeoPopulateScope(ctx context.Context, t *asynq.Task) error {
	var p struct {
		GeoCode string `json:"geo_code"`
		Level   string `json:"level"`
		Limit   int    `json:"limit"`
	}
	if err := json.Unmarshal(t.Payload(), &p); err != nil || p.GeoCode == "" {
		return fmt.Errorf("geo:populate_scope: bad payload: %w", err)
	}
	if dbPool == nil || taskEnqueuer == nil {
		return nil
	}
	if p.Level == "" {
		p.Level = "city"
	}
	if p.Limit <= 0 || p.Limit > 500 {
		p.Limit = 200
	}
	spaceIDs, err := gen.New(dbPool.Reader).ListSpaceIDsMissingHeaderImage(ctx, gen.ListSpaceIDsMissingHeaderImageParams{
		GeoCode:   &p.GeoCode,
		Level:     p.Level,
		LimitRows: int32(p.Limit),
	})
	if err != nil {
		return err
	}

	n := 0

	for _, id := range spaceIDs {
		if !id.Valid {
			continue
		}
		payload, _ := json.Marshal(map[string]string{"version": "1", "space_id": id.String()})
		if err := taskEnqueuer.Enqueue(TypeSpaceAutoPopulate, payload); err != nil {
			slog.Warn("geo:populate_scope: enqueue failed", "space_id", id, "error", err)
			continue
		}
		n++
	}
	slog.Info("geo:populate_scope complete", "geo_code", p.GeoCode, "level", p.Level, "enqueued", n)
	return nil
}

// HandleProductSyncReviewStats recomputes the denormalized product review
// rollup from live published review rows (§14 review amendment). Returning the
// DB error keeps the task retryable; a malformed payload is a data bug and is
// surfaced through Asynq's normal retry/DLQ path.
func HandleProductSyncReviewStats(ctx context.Context, t *asynq.Task) error {
	var payload map[string]string
	if err := parsePayload(t, &payload); err != nil {
		return err
	}
	if _, err := requireDB(); err != nil {
		return err
	}
	var productID pgtype.UUID
	if err := productID.Scan(payload["product_id"]); err != nil {
		return fmt.Errorf("product:sync_review_stats: invalid product_id: %w", err)
	}
	if !productID.Valid {
		return fmt.Errorf("product:sync_review_stats: missing product_id")
	}
	if err := gen.New(dbPool.Writer).SyncProductReviewStats(ctx, productID); err != nil {
		slog.Error("product:sync_review_stats failed", "product_id", productID.String(), "error", err)
		return err
	}
	return nil
}

// HandleAffiliateRecordProviderClick persists a product/provider CTA click
// (ADR-142). Payload ip/ua values are already SHA-256 hashes from the public
// redirect; raw clicker PII never transits Asynq.
func HandleAffiliateRecordProviderClick(ctx context.Context, t *asynq.Task) error {
	var payload map[string]string
	if err := parsePayload(t, &payload); err != nil {
		slog.Error("affiliate:record_provider_click: invalid payload", "error", err)
		return err
	}
	if _, err := requireDB(); err != nil {
		return err
	}
	if payload["destination_url"] == "" {
		return fmt.Errorf("affiliate:record_provider_click: missing destination_url")
	}
	var productID, providerID, contentID, authorID pgtype.UUID
	if err := productID.Scan(payload["product_id"]); err != nil {
		return fmt.Errorf("affiliate:record_provider_click: invalid product_id: %w", err)
	}
	if err := providerID.Scan(payload["provider_id"]); err != nil {
		return fmt.Errorf("affiliate:record_provider_click: invalid provider_id: %w", err)
	}
	if payload["content_id"] != "" {
		if err := contentID.Scan(payload["content_id"]); err != nil {
			return fmt.Errorf("affiliate:record_provider_click: invalid content_id: %w", err)
		}
	}
	if payload["author_user_id"] != "" {
		if err := authorID.Scan(payload["author_user_id"]); err != nil {
			return fmt.Errorf("affiliate:record_provider_click: invalid author_user_id: %w", err)
		}
	}
	var referrer, ipHash, uaHash *string
	if payload["referrer_url"] != "" {
		v := payload["referrer_url"]
		referrer = &v
	}
	if payload["ip_hash"] != "" {
		v := payload["ip_hash"]
		ipHash = &v
	}
	if payload["ua_hash"] != "" {
		v := payload["ua_hash"]
		uaHash = &v
	}
	if err := gen.New(dbPool.Writer).InsertAffiliateProviderClick(ctx, gen.InsertAffiliateProviderClickParams{
		ProductID: productID, ProviderID: providerID, ContentID: contentID,
		AuthorUserID: authorID, DestinationUrl: payload["destination_url"],
		ReferrerUrl: referrer, IpHash: ipHash, UserAgentHash: uaHash,
	}); err != nil {
		slog.Error("affiliate:record_provider_click failed", "error", err)
		return err
	}
	return nil
}
