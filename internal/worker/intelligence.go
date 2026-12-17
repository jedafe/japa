package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/changedetector"
	"github.com/jedafe/japa/internal/intelligence/dedup"
	"github.com/jedafe/japa/internal/intelligence/events"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/fetcher"
	"github.com/jedafe/japa/internal/intelligence/pipeline"
	"github.com/jedafe/japa/internal/intelligence/probe"
	"github.com/jedafe/japa/internal/intelligence/relevance"
	"github.com/jedafe/japa/internal/intelligence/reviewerctx"
	"github.com/jedafe/japa/internal/intelligence/scheduler"
	"github.com/jedafe/japa/internal/intelligence/services"
	"github.com/jedafe/japa/internal/intelligence/sources"
	"github.com/jedafe/japa/internal/intelligence/stores"
	"github.com/jedafe/japa/internal/intelligence/textprep"
	rssmodel "github.com/jedafe/japa/internal/rss/model"
)

// ---------------------------------------------------------------------------
// Intelligence System (Section INTEL) — Asynq task handlers for the
// ingestion spine. The 11 handlers below implement the task chain defined in
// Section 4 of the intelligence-system design spec:
// //	schedule_crawls → fetch_source → detect_changes → extract → dedup
// → publish_gate → promote → post_publish → notify_discoveries
// // plus the two maintenance tasks refresh_freshness (cron) and
// retry_failed_source (manual control-panel trigger).
// // Dependency injection follows the existing worker pattern: package-level
// variables are set once at startup via RegisterIntelDependencies (called from
// server.go in Task 23) and each handler is nil-safe — when a dependency is
// not wired it logs a warning and returns nil so the worker still boots in
// development and tests.
// // Import-cycle note: the extractor and promoter packages cannot be imported
// here because they transitively pull internal/ai → internal/auth →
// internal/worker (auth/handlers.go enqueues email tasks via worker constants).
// To break that cycle the extractor and promoter dependencies are declared as
// local port interfaces (intelExtractorPort / intelPromoterPort) whose result
// types are mirrored locally. Task 23's server.go registers thin adapters
// that wrap the concrete *extractor.Extractor and *promoter.ScholarshipPromoter
// so the cycle is confined to the wiring layer.
// // The service-call bodies are intentionally stubbed where the concrete wiring
// (Meilisearch indexing, RAG embedding, gate classification, freshness decay)
// is completed in Task 23's server.go alongside the DI registration. The task
// chain enqueue logic is in place so the spine is end-to-end runnable once the
// dependencies are injected.
// // Ref: docs/superpowers/specs/2026-08-12-japa-intelligence-system-design.md
// ---------------------------------------------------------------------------

// IntelPromoterPort mirrors the subset of promoter.Promoter the worker needs,
// declared locally to avoid the import cycle
// (worker → promoter → extractor → ai → auth → worker). server.go registers
// one adapter per domain (scholarship, job, visa, housing, remittance,
// cost_of_living, and the 7 guide content types), keyed by Entity() in the
// promoter map so HandleIntelPromote dispatches to the correct domain
// promoter by the record's entity_type. Exported so the server package can
// build the promoter map from outside the worker package.
type IntelPromoterPort interface {
	Promote(ctx context.Context, recordID uuid.UUID) (IntelPromoteResult, error)
	Entity() string
}

// RouteToReviewError wraps a promoter data-level failure — the extraction is
// missing something the projection requires (e.g. a resolvable geo space for
// a NOT NULL FK), so retrying can never succeed. Adapters map
// promoter.ErrRouteToReview to this type at the port boundary (the worker
// cannot import promoter — same import cycle the port interface dodges).
// HandleIntelPromote matches it with errors.As, flips the record to
// 'review_required' with a review-log note, and completes the task.
type RouteToReviewError struct{ Reason error }

func (e *RouteToReviewError) Error() string { return e.Reason.Error() }
func (e *RouteToReviewError) Unwrap() error { return e.Reason }

// IntelPromoteResult mirrors promoter.PromoteResult. Exported so the
// server package can build port adapters that satisfy intelPromoterPort
// from outside the worker package.
type IntelPromoteResult struct {
	DomainID      uuid.UUID
	ContentID     uuid.UUID
	Action        string
	ChangedFields []string
}

// intelExtractorPort mirrors the subset of *extractor.Extractor the worker
// needs, declared locally to avoid the import cycle
// (worker → extractor → ai → auth → worker). server.go registers an
// adapter wrapping the concrete *extractor.Extractor that selects the entity
// schema by entityType and returns one or more marshalled extractions +
// per-record aggregate confidence + stable external key. entityType is
// derived by the worker via resolveSourceEntityTypes — the source's
// provider_config.entity_types override first, then the category via
// schemas.CategoryToEntityType.
type intelExtractorPort interface {
	Extract(ctx context.Context, entityType, sourceURL, sourceType, sourceText string) ([]IntelExtractResult, error)
	// SupportsPrompt reports whether an extraction prompt template exists
	// for entityType — a schema-registered type with no template can never
	// extract, so the task skips to a review stub instead of failing on
	// buildPrompt's deterministic error (worker → extractor import cycle
	// keeps the registry check behind this port).
	SupportsPrompt(entityType string) bool
}

// intelExtractionAssistBudgeter is an optional production-adapter hook that
// scopes extraction-assessment spend to the whole raw document rather than to
// each entity-type pass. Test adapters are not required to implement it.
type intelExtractionAssistBudgeter interface {
	WithExtractionAssistBudget(ctx context.Context) context.Context
}

// IntelExtractResult mirrors the fields the worker persists from one record
// of an extractor.ExtractResult. Exported so the server package can build port
// adapters that satisfy intelExtractorPort from outside the worker package.
type IntelExtractResult struct {
	RawExtraction     []byte
	ConfidenceOverall float32
	ExternalKey       string
	// Confidence and Evidence carry the optional extraction-time System One
	// diagnostic envelopes (specs/2026-12-16-intel-systemone-extraction-assist.md).
	// They are empty for unassisted records and preserve the historical '{}'
	// column behavior.
	Confidence []byte
	Evidence   []byte
	// RequiresReview is the extraction-assist routing signal. When true the
	// worker persists the row for inspection, marks it review_required, and
	// stops before dedup so uncertain machine extraction cannot auto-publish
	// or auto-reject. ReviewReason carries stable machine-readable flags for
	// the review log.
	RequiresReview bool
	ReviewReason   string
}

// ErrIntelExtractionRetriesExhausted is the port-level sentinel returned by
// the extractor adapter when the AI gateway returns malformed JSON on every
// attempt up to maxRetries. The worker's HandleIntelExtract checks for this
// and routes the record to REVIEW_REQUIRED instead of failing the task
// (BUG-16 fix). The adapter wraps extractor.ErrExtractionRetriesExhausted
// with this sentinel so the worker can detect it without importing the
// extractor package.
var ErrIntelExtractionRetriesExhausted = errors.New("intel: extraction retries exhausted")

// intelCuratorPort mirrors the curator.Registry dispatch the worker needs,
// declared locally to avoid the import cycle (worker → curator → extractor
// → ai → auth → worker). server.go registers an adapter wrapping the
// concrete *curator.Registry; the adapter dispatches on the channel's
// crawl_method internally so the worker only passes the raw doc body.
type intelCuratorPort interface {
	Curate(ctx context.Context, body []byte, contentType string, ch sources.Channel) ([]IntelCuratedRecord, error)
}

// IntelCuratedRecord mirrors one curator.Record as persisted by the worker:
// the marshalled extraction, its aggregate confidence, the stable
// external_key, and the record's entity type (the curator's per-item
// override — e.g. a ld+json @type mapping — or "" for the channel default).
// Exported so the server package can build port adapters that satisfy
// intelCuratorPort from outside the worker package.
type IntelCuratedRecord struct {
	RawExtraction     []byte
	ConfidenceOverall float32
	ExternalKey       string
	EntityType        string
}

// ErrIntelNoCurator is the port-level sentinel returned by the curator
// adapter when no deterministic curator exists for the channel's crawl
// method (sitemap, git, api, …). HandleIntelCurateChannel falls back to the
// intel:extract pipeline for those channels.
var ErrIntelNoCurator = errors.New("intel: no curator for crawl method")

// IntelStudioAutoPromoter is the port through which the intelligence spine
// auto-creates Studio jobs for high-confidence extracted records (ADR-076
// Amendment 1). Declared locally to avoid the worker → studio import cycle.
// server.go registers an adapter wrapping *studio.Service.
// // Ref: japaconnect-engineering/sections/75-ai-content-studio.md.
type IntelStudioAutoPromoter interface {
	// AutoPromoteIntelRecord creates a Studio job grounded by the given
	// intel_record_id. extractedJSON is the raw intel_records.extracted
	// payload (used to derive a topic prompt). entityType maps to the
	// Studio content_type.
	AutoPromoteIntelRecord(ctx context.Context, recordID pgtype.UUID, entityType string, extractedJSON []byte) error
}

// Package-level dependencies for the intelligence handlers. All are nil until
// RegisterIntelDependencies is called at server startup (Task 23).
var (
	intelSourcesStore      *sources.Store
	intelStores            *stores.Store
	intelScheduler         *scheduler.Scheduler
	intelExtractor         intelExtractorPort
	intelCurator           intelCuratorPort
	intelDedupService      *dedup.Service
	intelPromoters         map[string]IntelPromoterPort // keyed by entity_type
	intelEventPublisher    events.DomainEventPublisher
	intelFetcher           fetcher.Fetcher
	intelPreflight         *fetcher.PreflightChecker
	intelAsynqClient       *asynq.Client
	intelStudioAutoPromote IntelStudioAutoPromoter
)

// RegisterIntelDependencies wires the intelligence spine services into the
// worker package. Called once from server.go before the Asynq server starts
// processing tasks. Any nil argument leaves that dependency unwired, in which
// case the relevant handler logs a warning and skips.
// // The extractor argument is the local port interface; server.go constructs an
// adapter around the concrete *extractor.Extractor to break the import cycle.
// promoters is a map keyed by entity_type → promoter port adapter; server.go
// registers one adapter per domain (scholarship, job, visa, fx, remittance,
// cost_of_living, housing). HandleIntelPromote dispatches by the record's
// entity_type.
// // prober is the verify-configured probe.Prober (safetransport client,
// larger request budget) used by HandleIntelProbeVerify — nil leaves the
// verify task a logged skip.
func RegisterIntelDependencies(
	srcStore *sources.Store,
	store *stores.Store,
	sched *scheduler.Scheduler,
	ext intelExtractorPort,
	dedupSvc *dedup.Service,
	promoters map[string]IntelPromoterPort,
	pub events.DomainEventPublisher,
	f fetcher.Fetcher,
	preflight *fetcher.PreflightChecker,
	client *asynq.Client,
	prober *probe.Prober,
) {
	intelSourcesStore = srcStore
	intelStores = store
	intelScheduler = sched
	intelExtractor = ext
	intelDedupService = dedupSvc
	intelPromoters = promoters
	intelEventPublisher = pub
	intelFetcher = f
	intelPreflight = preflight
	intelAsynqClient = client
	intelProber = prober

	// Install the production relevance gate (Task 10). It reads the
	// intel.relevance.* settings live and uses the registered classifier
	// port + Valkey cache; both may be nil → deterministic-only gating.
	// Tests override via RegisterIntelRelevanceGate.
	intelRelevanceGate = intelEvaluateRelevance
}

// RegisterIntelStudioAutoPromoter wires the Studio auto-promote port so
// HandleIntelPromote can auto-create Studio jobs for high-confidence
// extracted records when studio.auto_promote_intel_records is true
// (ADR-076 Amendment 1). Called from server.go after RegisterIntelDependencies.
// Pass nil to disable auto-promote (the default).
func RegisterIntelStudioAutoPromoter(p IntelStudioAutoPromoter) {
	intelStudioAutoPromote = p
}

// RegisterIntelCurator wires the curator port so HandleIntelCurateChannel
// can dispatch raw doc bodies to the deterministic curators
// (intel-channels Phase 1). Called from server.go after
// RegisterIntelDependencies. Pass nil to leave the curate pipeline
// unwired — HandleIntelCurateChannel then falls back to intel:extract.
func RegisterIntelCurator(c intelCuratorPort) {
	intelCurator = c
}

// intelDiscoveryFanoutDeps is the read surface HandleIntelDiscoveryFanout
// needs — implemented by *intel_stores.Store. Kept as an interface so the
// handler is unit-testable without a database.
type intelDiscoveryFanoutDeps interface {
	ListSpaceFollowerIDs(ctx context.Context, entityType string, entityID pgtype.UUID, limit int32) ([]pgtype.UUID, error)
	GetContentByID(ctx context.Context, id pgtype.UUID) (gen.GetContentByIDRow, error)
}

// intelDiscoveryNotifier creates the per-follower in-app notification and
// dedupes on an existing unread row. Implemented by
// notifications.Service — the signatures mirror CreateNotification /
// HasUnreadNotification.
type intelDiscoveryNotifier interface {
	CreateNotification(ctx context.Context, recipientID pgtype.UUID, nType, actorType string, actorID pgtype.UUID, subjectType string, subjectID pgtype.UUID, title, body, actionURL string) error
	HasUnreadNotification(ctx context.Context, recipientID pgtype.UUID, nType, subjectType string, subjectID pgtype.UUID) (bool, error)
}

var (
	intelDiscoveryDeps   intelDiscoveryFanoutDeps
	intelDiscoveryNotify intelDiscoveryNotifier
)

// RegisterIntelDiscoveryFanout wires the .discovered consumer dependencies:
// the store (follower resolution + slug lookup) and the notifications
// service (row creation + unread dedup). Called from server.go after
// RegisterIntelDependencies. Pass nil to leave the fan-out a logged skip.
func RegisterIntelDiscoveryFanout(deps intelDiscoveryFanoutDeps, notifier intelDiscoveryNotifier) {
	intelDiscoveryDeps = deps
	intelDiscoveryNotify = notifier
}

// intelRelevanceGate is the per-item relevance-gate seam (Task 10). It
// supersedes Task 9's bool-returning intelCurateRelevanceGate hook: the
// verdict is returned so the caller can persist an 'off_topic'
// intel_records row (external_key preserved for re-crawl dedup) instead
// of silently dropping the item. The signature mirrors
// relevance.Evaluate — item carries the title/summary/url the scorer
// sees, mapTopics the resolved category-map topics. nil → the gate is
// disabled and every item passes; RegisterIntelDependencies installs the
// production implementation (intelEvaluateRelevance).
var intelRelevanceGate func(ctx context.Context, item relevance.ItemInput, ch sources.Channel, mapTopics []string) (relevance.Verdict, error)

// intelRelevanceClassifier is the borderline-band classifier port (§20 AI
// gateway, category="classification"). Nil → borderline items stay
// Borderline and pass through (deterministic gating only). Registered
// from server.go via RegisterIntelRelevanceClassifier — the worker cannot
// import internal/ai (cycle through auth).
var intelRelevanceClassifier relevance.Classifier

// RegisterIntelRelevanceGate installs the per-item relevance gate
// consulted by HandleIntelCurateChannel (pre-persist) and
// HandleIntelExtract (post-extraction). Pass nil to disable gating;
// RegisterIntelDependencies installs intelEvaluateRelevance by default.
func RegisterIntelRelevanceGate(fn func(ctx context.Context, item relevance.ItemInput, ch sources.Channel, mapTopics []string) (relevance.Verdict, error)) {
	intelRelevanceGate = fn
}

// RegisterIntelRelevanceClassifier wires the borderline-band classifier
// port (server.go registers the AI-gateway adapter). Pass nil to run the
// deterministic gate only.
func RegisterIntelRelevanceClassifier(c relevance.Classifier) {
	intelRelevanceClassifier = c
}

// enqueueIntelE enqueues a follow-up intelligence task on the shared Asynq
// client, routing it to the queue tier inferred from the task type. Duplicate
// submissions for task types registered with asynq.Unique are success: they
// mean the pipeline side effect already exists. Other enqueue failures are
// returned so pipeline-critical callers can retry instead of stranding rows.
func enqueueIntelStrictE(taskType string, payload []byte) error {
	if intelAsynqClient == nil {
		return errors.New("intel: asynq client not configured")
	}

	// TaskOpts applies the queue tier + per-task Timeout/MaxRetry declared
	// in enqueuer.go — without it, follow-up enqueues silently fell back
	// to asynq's global defaults.
	_, err := intelAsynqClient.Enqueue(
		asynq.NewTask(taskType, payload),
		TaskOpts(taskType)...,
	)

	return err
}

func enqueueIntelE(taskType string, payload []byte) error {
	err := enqueueIntelStrictE(taskType, payload)
	if errors.Is(err, asynq.ErrDuplicateTask) {
		return nil
	}

	return err
}

// enqueueIntel enqueues a non-critical follow-up task fire-and-forget.
// Pipeline chain edges whose loss would strand a database row call
// enqueueIntelE and propagate the error instead.
func enqueueIntel(taskType string, payload []byte) {
	if err := enqueueIntelE(taskType, payload); err != nil {
		slog.Error("intel: failed to enqueue follow-up task", "task", taskType, "error", err)
	}
}

// marshalPayload marshals v to JSON or returns nil on error (logged). Used by
// handlers when building follow-up task payloads.
func marshalPayload(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		slog.Error("intel: failed to marshal payload", "error", err)
		return nil
	}

	return b
}

// recoverPanic is a shared defer helper for intelligence task handlers
// (INTEL-020 fix). It logs the panic with the task type for greppability,
// then re-panics so asynq's processor-level recoverer converts it into a
// task failure — the retry policy applies instead of the task silently
// succeeding mid-pipeline (which could also strand the channel crawl lock
// until TTL).
func recoverPanic(taskType string) {
	if r := recover(); r != nil {
		slog.Error("intel: task handler panicked", "task", taskType, "panic", r)
		panic(r)
	}
}

// ---------------------------------------------------------------------------
// Payload structs (Section INTEL §11 catalog).
// ---------------------------------------------------------------------------
// All payloads carry a Version field (INTEL-015 fix, §10 payload versioning).
// Version is set to "v1" on enqueue and checked on decode; an empty string
// is treated as legacy "v1" for backward compatibility with queued tasks.

const intelPayloadVersion = pipeline.PayloadVersion

// Intel lifecycle states. These mirror the intel_records.status CHECK
// constraint; centralizing them keeps the state-machine branches explicit.
const (
	intelStatusExtracted      = "extracted"
	intelStatusDeduped        = "deduped"
	intelStatusAutoPublished  = "auto_published"
	intelStatusReviewRequired = "review_required"
	intelStatusApproved       = "approved"
	intelStatusPublished      = "published"
	intelStatusRejected       = "rejected"
	intelStatusStale          = "stale"
	intelStatusOffTopic       = "off_topic"

	// Entity-type literals shared by the pipeline dispatch/mapping logic and
	// the worker test fixtures (goconst).
	intelEntityScholarship             = "scholarship"
	intelEntityVisa                    = "visa"
	intelEntityWikiPage                = "wiki_page"
	intelEntityCredentialPathway       = "credential_pathway" //nolint:gosec // G101: entity-type name, not a credential
	intelEntityLanguageTestRequirement = "language_test_requirement"
	intelEntityNews                    = "news"
	intelEntityRemittance              = "remittance"
)

type intelSourcePayload struct {
	Version  string `json:"version"`
	SourceID string `json:"source_id"`
}

// intelChannelPayload is the intel:fetch_channel task payload (intel-channels
// Phase 1). source_id is advisory — the channel row's source_id is
// authoritative and is re-resolved at handling time.
type intelChannelPayload struct {
	Version   string `json:"version"`
	ChannelID string `json:"channel_id"`
	SourceID  string `json:"source_id"`
	// URLOverride + ParentDocID implement the Phase-2 manifest fan-out:
	// a changed sitemap/wayback manifest enqueues one fetch per new or
	// changed URL. The child fetch uses the static adapter on the
	// override URL and the persisted raw doc stamps parent_document_id =
	// the manifest doc — detect_changes treats stamped docs as content
	// (normal pipeline dispatch), not manifests.
	URLOverride string `json:"url_override,omitempty"`
	ParentDocID string `json:"parent_document_id,omitempty"`
	// SitemapChild marks a derived fetch of a sitemapindex member: the
	// child is itself a sitemap, so it fetches via the sitemap adapter
	// (producing a nested manifest doc) instead of the static adapter.
	SitemapChild bool `json:"sitemap_child,omitempty"`
	// SpiderChild + SpiderDepth implement the Phase-4 spider fan-out: a
	// spider manifest's changed child below max_depth fetches via the
	// spider adapter (producing a nested manifest) at depth SpiderDepth.
	// Children at the ceiling fetch static instead — they are content
	// pages, not indexes.
	SpiderChild bool `json:"spider_child,omitempty"`
	SpiderDepth int  `json:"spider_depth,omitempty"`
}

type intelDetectChangesPayload struct {
	Version   string `json:"version"`
	SourceID  string `json:"source_id"`
	RawDocID  string `json:"raw_doc_id"`
	PriorHash string `json:"prior_hash"`
	// ChannelID scopes the crawl outcome bookkeeping to the channel that
	// produced the raw doc. Empty on legacy fetch_source enqueues — the
	// handler falls back to source-level behaviour.
	ChannelID string `json:"channel_id,omitempty"`
}

type intelExtractPayload struct {
	Version  string `json:"version"`
	RecordID string `json:"record_id"`
	RawDocID string `json:"raw_doc_id"`
	// ChannelID lets the extract handler apply the channel-first entity-type
	// precedence (channel.entity_types → provider_config → category).
	// Empty on legacy enqueues; raw_doc.channel_id is the fallback source.
	ChannelID string `json:"channel_id,omitempty"`
	// SkipItemURLs carries the canonical item URLs the curate pass already
	// claimed for this raw doc. The hybrid pipeline's extract fallback
	// re-derives the whole document, and extractor keys
	// (sourceURL|application_url|hash) never collide with curator keys
	// (feed GUID/link) — without this suppression the already-persisted
	// items double-persist as duplicate intel_records. Empty on
	// non-hybrid enqueues.
	SkipItemURLs []string `json:"skip_item_urls,omitempty"`
}

// intelCurateChannelPayload is the intel:curate_channel task payload
// (intel-channels Phase 1). channel_id selects the crawl-method curator and
// the channel-first entity-type contract; raw_doc_id carries the body.
type intelCurateChannelPayload struct {
	Version   string `json:"version"`
	SourceID  string `json:"source_id"`
	ChannelID string `json:"channel_id"`
	RawDocID  string `json:"raw_doc_id"`
}

// The durable pipeline package owns the canonical payload shapes so the
// stores layer, agent tools, and worker relay cannot drift apart. Type aliases
// keep the existing worker-local names without copying the struct definitions.
type intelRecordPayload = pipeline.RecordPayload

type intelPostPublishPayload = pipeline.PostPublishPayload

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

// HandleIntelScheduleCrawls is the cron entry point for the ingestion spine.
// It selects due channels via the scheduler and enqueues a fetch_channel
// task per due channel (Section 4, step 1; intel-channels Phase 1 moved the
// scheduling granularity from source to channel — ListDueIntelChannels
// already excludes manual/inbound channels and disabled/inactive parents).
// // BUG-11/12 fix: the batch size is read from system_settings
// (intel.schedule_batch_size, default 50) instead of being hardcoded to 100.
// The intel.enabled toggle is checked before any work — when false, the
// handler returns nil immediately.
// // BUG-13 fix: a distributed leader lock (jc:intel:scheduler_leader, SET NX
// EX) prevents duplicate cron runs across multiple worker instances. Only
// the instance that acquires the lock proceeds; others skip. The lock TTL
// (5 minutes) is longer than the cron interval (15 minutes is the spec
// default, but the actual interval is set by the Asynq scheduler config).
func HandleIntelScheduleCrawls(ctx context.Context, _ *asynq.Task) error {
	defer recoverPanic("TypeIntelScheduleCrawls")
	slog.Info("task:intel:schedule_crawls")

	if intelScheduler == nil {
		slog.Warn("task:intel:schedule_crawls: scheduler not wired, skipping")
		return nil
	}

	// BUG-12 fix: check intel.enabled toggle. Since Task 13 this is a
	// feature flag — read from feature_flags when a checker is registered
	// (system_settings read is the fallback). Flags are platform-scoped
	// per ADR-112 Amendment 2; the default platform is used for the cron.
	if !intelEnabled(ctx) {
		slog.Info("task:intel:schedule_crawls: intel.enabled=false, skipping")
		return nil
	}

	// BUG-13 fix: acquire leader lock to prevent duplicate cron runs across
	// worker instances. The lock TTL (5 min) is shorter than the typical
	// cron interval (15 min) so a crashed leader releases the lock quickly.
	if rdb != nil {
		leaderKey := "jc:intel:scheduler_leader"

		locked, err := rdb.SetNX(ctx, leaderKey, "1", 5*time.Minute).Result()
		if err != nil {
			return fmt.Errorf("task:intel:schedule_crawls: leader lock: %w", err)
		}

		if !locked {
			slog.Info("task:intel:schedule_crawls: another instance holds the leader lock, skipping")
			return nil
		}

		defer rdb.Del(ctx, leaderKey)
	}

	// BUG-11 fix: read batch size from system_settings (default 50 per
	// system-settings-catalog Section INTEL) instead of hardcoding 100.
	batchSize := 50
	if appSettings != nil {
		batchSize = appSettings.GetIntOr(ctx, "intel.schedule_batch_size", 50)
	}

	due, err := intelScheduler.SelectDueChannels(ctx, int32(batchSize)) // #nosec
	if err != nil {
		return fmt.Errorf("task:intel:schedule_crawls: select due channels: %w", err)
	}

	for _, ch := range due {
		if !ch.ID.Valid {
			continue
		}

		payload := marshalPayload(intelChannelPayload{
			Version:   intelPayloadVersion,
			ChannelID: ch.ID.String(),
			SourceID:  ch.SourceID.String(),
		})
		if payload != nil {
			enqueueIntel(TypeIntelFetchChannel, payload)
		}
	}

	return nil
}

// HandleIntelFetchSource is the legacy per-source fetch entry point
// (Section 4, step 2). Intel-channels Phase 1 moved fetching to
// intel:fetch_channel; this handler remains for queued legacy tasks and the
// admin/AI "crawl now" triggers — it resolves the source's default channel
// (GetIntelSourceDefaultChannel: oldest enabled channel, i.e. the backfilled
// 'admin' row) and delegates to the shared channel fetch path.
func HandleIntelFetchSource(ctx context.Context, t *asynq.Task) error {
	defer recoverPanic("TypeIntelFetchSource")
	slog.Info("task:intel:fetch_source")

	if intelFetcher == nil || intelStores == nil || intelSourcesStore == nil {
		slog.Warn("task:intel:fetch_source: dependencies not wired, skipping")
		return nil
	}

	var p intelSourcePayload
	if err := parsePayloadOrSkip(t, &p); err != nil {
		return err
	}

	sourceID, src, proceed, err := resolveIntelFetchSource(ctx, p)
	if err != nil {
		return err
	}

	if !proceed {
		return nil // source gone or disabled — nothing to do
	}

	ch, err := intelSourcesStore.GetDefaultChannel(ctx, sourceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Info("task:intel:fetch_source: source has no enabled channel, skipping", "source_id", sourceID.String())
			return nil
		}

		return fmt.Errorf("task:intel:fetch_source: resolve default channel: %w", err)
	}

	return intelFetchChannel(ctx, "task:intel:fetch_source", src, ch, intelFetchOpts{})
}

// HandleIntelFetchChannel fetches the raw document for a single channel and
// enqueues detect_changes carrying channel_id (intel-channels Phase 1,
// Section 4 step 2). It resolves the channel row and its parent source,
// then delegates to the shared intelFetchChannel core.
func HandleIntelFetchChannel(ctx context.Context, t *asynq.Task) error {
	defer recoverPanic("TypeIntelFetchChannel")
	slog.Info("task:intel:fetch_channel")

	if intelFetcher == nil || intelStores == nil || intelSourcesStore == nil {
		slog.Warn("task:intel:fetch_channel: dependencies not wired, skipping")
		return nil
	}

	var p intelChannelPayload
	if err := parsePayloadOrSkip(t, &p); err != nil {
		return err
	}

	channelID, err := scanUUID(p.ChannelID)
	if err != nil {
		return fmt.Errorf("task:intel:fetch_channel: %w", err)
	}

	ch, err := intelSourcesStore.GetChannel(ctx, channelID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Info("task:intel:fetch_channel: channel no longer exists, skipping", "channel_id", channelID.String())
			return nil
		}

		return fmt.Errorf("task:intel:fetch_channel: load channel: %w", err)
	}

	if !ch.Enabled {
		slog.Info("task:intel:fetch_channel: channel is disabled, skipping", "channel_id", channelID.String())
		return nil
	}

	method := sources.CrawlMethod(ch.CrawlMethod)

	switch {
	case sources.InboundMethod(method):
		// Push channels ingest via the inbound endpoints — a stray enqueue
		// must skip cleanly instead of erroring into the circuit-breaker.
		slog.Info("task:intel:fetch_channel: inbound channel, skipping", "channel_id", channelID.String(), "crawl_method", ch.CrawlMethod)
		return nil
	case method == sources.CrawlMethodManual:
		slog.Info("task:intel:fetch_channel: manual channel, skipping", "channel_id", channelID.String())
		return nil
	case method == sources.CrawlMethodXHRSniff:
		// xhr_sniff channels are task-owned — a crawl request (admin
		// crawl-now) enqueues the headless sniff instead of a fetch; the
		// task discovers and materializes api channels.
		slog.Info("task:intel:fetch_channel: xhr_sniff channel, enqueuing sniff task", "channel_id", channelID.String())

		payload := marshalPayload(intelXHRSniffPayload{
			Version:   intelPayloadVersion,
			SourceID:  ch.SourceID.String(),
			ChannelID: ch.ID.String(),
		})
		if payload != nil {
			enqueueIntel(TypeIntelXHRSniff, payload)
		}

		return nil
	case method == sources.CrawlMethodSearch:
		// search channels poll the configured SERP provider via their own
		// task (queue tier + observability per the Phase-3 plan); the task
		// re-enters the shared fetch core below.
		slog.Info("task:intel:fetch_channel: search channel, enqueuing search poll", "channel_id", channelID.String())

		payload := marshalPayload(intelChannelPayload{
			Version:   intelPayloadVersion,
			SourceID:  ch.SourceID.String(),
			ChannelID: ch.ID.String(),
		})
		if payload != nil {
			enqueueIntel(TypeIntelSearchPoll, payload)
		}

		return nil
	}

	// Load the parent source for trust_level/license context and the
	// enabled/active gate. The payload's source_id is advisory; the channel
	// row's source_id is authoritative.
	if p.SourceID != "" && p.SourceID != ch.SourceID.String() {
		slog.Warn("task:intel:fetch_channel: payload source_id disagrees with channel row, using channel's", "channel_id", channelID.String(), "payload_source_id", p.SourceID, "channel_source_id", ch.SourceID.String())
	}

	src, err := intelSourcesStore.Get(ctx, ch.SourceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Info("task:intel:fetch_channel: parent source no longer exists, skipping", "channel_id", channelID.String())
			return nil
		}

		return fmt.Errorf("task:intel:fetch_channel: load parent source: %w", err)
	}

	if !src.Enabled || src.Status != "active" {
		slog.Info("task:intel:fetch_channel: parent source not active, skipping", "channel_id", channelID.String(), "source_id", ch.SourceID.String(), "enabled", src.Enabled, "status", src.Status)
		return nil
	}

	var opts intelFetchOpts

	// Derived-fetch overrides (Phase-2 manifest fan-out): the child URL
	// came from a fetched manifest — validate it like any entry point
	// (http/https, no private literal) since manifests are
	// attacker-controlled content.
	if p.URLOverride != "" {
		u, uerr := url.Parse(p.URLOverride)
		if uerr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || sources.IsPrivateIPLiteral(u.Hostname()) {
			slog.Warn("task:intel:fetch_channel: rejecting invalid url_override", "channel_id", channelID.String(), "url_override", p.URLOverride)
			return nil
		}

		opts.URLOverride = p.URLOverride
	}

	if p.ParentDocID != "" {
		parentID, perr := scanUUID(p.ParentDocID)
		if perr != nil {
			return fmt.Errorf("task:intel:fetch_channel: parent_document_id: %w", perr)
		}

		opts.ParentDocID = parentID
	}

	opts.SitemapChild = p.SitemapChild
	opts.SpiderChild = p.SpiderChild
	opts.SpiderDepth = p.SpiderDepth

	return intelFetchChannel(ctx, "task:intel:fetch_channel", src, ch, opts)
}

// intelFetchOpts carries the Phase-2 derived-fetch overrides: URLOverride
// replaces the channel's entry point for this fetch (manifest child URL —
// fetched via the static adapter, or the sitemap adapter when SitemapChild
// marks a sitemapindex member) and ParentDocID stamps the raw doc's
// parent_document_id so detect_changes dispatches it to the channel's
// pipeline instead of treating it as a manifest.
type intelFetchOpts struct {
	URLOverride  string
	ParentDocID  pgtype.UUID
	SitemapChild bool
	// SpiderChild marks a derived fetch of a spider manifest's same-host
	// link below max_depth — fetched via the spider adapter with
	// SpiderDepth injected into provider_config so the produced manifest
	// records where the page sat in the crawl.
	SpiderChild bool
	SpiderDepth int
}

// intelFetchChannel is the shared fetch core for intel:fetch_channel and the
// legacy intel:fetch_source delegation path: channel config check →
// channel-scoped preflight (crawl lock jc:intel:channel_lock:{id}) →
// Composite.Fetch(src, ch) → persist raw doc with channel_id stamped →
// UpdateChannelCrawlStatus → enqueue detect_changes. logPrefix lets the two
// callers keep their own log/error namespaces.
func intelFetchChannel(ctx context.Context, logPrefix string, src gen.IntelSource, ch gen.IntelSourceChannel, opts intelFetchOpts) error {
	channelIDStr := ch.ID.String()

	// API channels require a provider_config with a non-empty endpoint —
	// resolved channel-first so a backfilled default channel inherits the
	// source's config (intelSourceConfigured's channel-level equivalent).
	// Skip unconfigured channels gracefully: mark the row with the
	// configuration error and return nil so the task is not retried.
	if !intelChannelConfigured(ctx, ch, src) {
		return nil
	}

	// Derived fetch (Phase-2 manifest fan-out): the effective channel
	// points at the child URL via the static adapter — or the sitemap
	// adapter when the child is a sitemapindex member (nested manifest) —
	// robots/rate-limit preflight and the raw doc's url field must reflect
	// the page actually fetched. The channel row itself is untouched.
	effCh := ch
	if opts.URLOverride != "" {
		effCh.EntryUrl = opts.URLOverride

		switch {
		case opts.SitemapChild:
			effCh.CrawlMethod = string(sources.CrawlMethodSitemap)
		case opts.SpiderChild:
			// A spider manifest child below max_depth is itself a link
			// index — spider fetch produces a nested manifest stamped
			// with its depth (provider_config.spider_depth). Inject into
			// the RESOLVED config: channel provider_config is winner-take-
			// all over the source's, so writing spider_depth into an empty
			// '{}' channel config would silently drop source-level
			// max_urls/max_outbound/url_filter on every derived fetch.
			effCh.CrawlMethod = string(sources.CrawlMethodSpider)
			effCh.ProviderConfig = intelInjectSpiderDepth(
				fetcher.ResolveChannelProviderConfig(effCh, src), opts.SpiderDepth)
		default:
			effCh.CrawlMethod = string(sources.CrawlMethodStatic)
		}
	}

	// Pre-flight checks: channel crawl lock, rate limit, license, robots.txt.
	// The channel lock is acquired inside CheckChannel; on success the caller
	// must release it after the fetch completes. Derived fetches lock on
	// channel+child URL so fanned-out siblings don't starve each other.
	if err := intelChannelPreflightCheck(ctx, effCh, src, opts); err != nil {
		return err
	}

	// Capture the prior content hash BEFORE inserting the new raw doc so
	// detect_changes compares against this channel's previous crawl, not
	// the doc we just persisted (and not a sibling channel's doc). An error
	// here (no prior doc) degrades to empty string → DecisionFirstCrawl.
	// Derived fetches compare per-URL — a child page's previous capture,
	// not the manifest's hash.
	var priorHash string

	switch {
	case opts.URLOverride != "":
		priorHash, _ = intelStores.GetLatestIntelRawDocHashForChannelURL(ctx, ch.ID, opts.URLOverride)
	case intelManifestMethod(ch.CrawlMethod):
		// Manifest channels compare against the previous MANIFEST doc —
		// a fallback-ladder doc (e.g. static fetch covering a failed
		// sitemap crawl) must not become the diff baseline.
		priorHash, _ = intelStores.GetLatestIntelManifestDocHashByChannel(ctx, ch.ID)
	default:
		priorHash, _ = intelStores.GetLatestIntelRawDocHashForChannel(ctx, ch.ID)
	}

	// Conditional-GET validators from the previous capture: forwarding
	// ETag/Last-Modified lets an unchanged upstream answer 304 instead of
	// re-shipping the page — fewer upstream hits (fewer wall/429 triggers)
	// and no document churn. Top-level fetches only; derived children
	// compare per-URL and rarely repeat within a crawl window.
	if opts.URLOverride == "" {
		ctx = intelWithConditionalHeaders(ctx, ch.ID)
	}

	// Dispatch to the composite fetcher (selects adapter by channel crawl_method).
	result, err := intelFetcher.Fetch(ctx, src, effCh)
	if err != nil {
		if errors.Is(err, fetcher.ErrAdapterDisabled) {
			// Adapter present but not configured (render service URL
			// unset, social provider not enabled): not a source failure —
			// release the lock and skip without touching
			// consecutive_failures, like ErrCrawlLocked.
			intelReleaseChannelLock(ctx, channelIDStr, opts.URLOverride)
			slog.Info(logPrefix+": adapter disabled, skipping", "channel_id", channelIDStr, "crawl_method", ch.CrawlMethod)

			return nil
		}

		if opts.URLOverride != "" {
			// Derived manifest child: a gone/erroring page is not the
			// channel's failure — release the scoped lock and return the
			// error for the task's retry policy without touching
			// consecutive_failures or auto-disable.
			intelReleaseChannelLock(ctx, channelIDStr, opts.URLOverride)
			slog.Warn(logPrefix+": derived fetch failed", "channel_id", channelIDStr, "url", opts.URLOverride, "error", err)

			return fmt.Errorf("%s: derived fetch: %w", logPrefix, err)
		}

		if errors.Is(err, fetcher.ErrMethodNotImplemented) {
			// A method with no fetch adapter: the failure is recorded so
			// the channel still auto-disables, but retrying cannot change
			// the outcome — no adapter is coming mid-flight.
			handleChannelFetchFailure(ctx, ch, err)
			return nil
		}

		return classifyChannelFetchFailure(ctx, logPrefix, ch, err)
	}

	// 304 Not Modified: a successful crawl producing no document — release
	// the lock, stamp the channel's success, and skip persistence +
	// detect_changes entirely.
	if result.NotModified {
		intelReleaseChannelLock(ctx, channelIDStr, opts.URLOverride)

		if opts.URLOverride == "" {
			_ = intelSourcesStore.UpdateChannelCrawlStatus(ctx, gen.UpdateIntelChannelCrawlStatusParams{
				ID:      ch.ID,
				Success: true,
			})
		}

		slog.Info(logPrefix+": not modified", "channel_id", channelIDStr)

		return nil
	}

	// Content-collapse poison guard (top-level fetches with a prior HTML
	// baseline): a page that shrank past the collapse bounds is most
	// likely a wall variant the signature scan can't see — persist nothing
	// and flag the channel blocked rather than poisoning the raw-doc
	// baseline and the extraction queue. When the render adapter is
	// configured the page is re-fetched once through the headless path
	// first: a legitimately thin page renders thin again, a wall renders
	// its real DOM.
	if opts.URLOverride == "" && intelLooksCollapsed(ctx, ch.ID, result) {
		if rendered, rerr := intelRenderRefetch(ctx, src, ch); rerr == nil && !intelLooksCollapsed(ctx, ch.ID, rendered) {
			result = rendered
			slog.Info(logPrefix+": collapse refetch via render succeeded", "channel_id", channelIDStr)
		} else {
			intelReleaseChannelLock(ctx, channelIDStr, opts.URLOverride)

			msg := fmt.Sprintf("content collapsed vs prior capture (%d bytes — suspected bot wall)", len(result.Body))
			_ = intelSourcesStore.NoteChannelWall(ctx, ch.ID, msg, int32(min(appSettings.GetIntOr(ctx, "intel.wall_episode_secs", 21600), math.MaxInt32))) // #nosec G115 -- clamped to MaxInt32
			slog.Warn(logPrefix+": "+msg, "channel_id", channelIDStr)

			return fmt.Errorf("%s: fetch: %w: %w", logPrefix, fetcher.ErrContentCollapsed, asynq.SkipRetry)
		}
	}

	// Release the crawl lock after a successful fetch.
	intelReleaseChannelLock(ctx, channelIDStr, opts.URLOverride)

	// Persist the raw document (headers + body + hash + channel stamp).
	// Derived docs record the fetched child URL and the manifest parent.
	headersJSON, _ := json.Marshal(result.Headers)

	rawDoc, err := intelStores.CreateIntelRawDocument(ctx, gen.CreateIntelRawDocumentParams{
		SourceID:         ch.SourceID,
		ChannelID:        ch.ID,
		Url:              effCh.EntryUrl,
		HttpStatus:       int32(result.HTTPStatus), // #nosec
		HttpHeaders:      headersJSON,
		ContentType:      strPtr(result.ContentType),
		Body:             result.Body,
		ContentHash:      result.ContentHash,
		ParentDocumentID: opts.ParentDocID,
	})
	if err != nil {
		return fmt.Errorf("%s: persist raw doc: %w", logPrefix, err)
	}

	// Stamp the channel's crawl status as successful — but not for derived
	// fetches: a manifest child stamping last_crawled_at would push the
	// channel's next scheduled manifest crawl forward on every fan-out.
	if opts.URLOverride == "" {
		_ = intelSourcesStore.UpdateChannelCrawlStatus(ctx, gen.UpdateIntelChannelCrawlStatusParams{
			ID:      ch.ID,
			Success: true,
		})
	}

	slog.Info(logPrefix+": fetched", "channel_id", channelIDStr, "source_id", ch.SourceID.String(), "raw_doc_id", rawDoc.ID.String(), "hash", result.ContentHash)

	payload := marshalPayload(intelDetectChangesPayload{
		Version:   intelPayloadVersion,
		SourceID:  ch.SourceID.String(),
		ChannelID: channelIDStr,
		RawDocID:  rawDoc.ID.String(),
		PriorHash: priorHash,
	})
	if payload != nil {
		if err := enqueueIntelE(TypeIntelDetectChanges, payload); err != nil {
			return fmt.Errorf("%s: enqueue detect-changes edge: %w", logPrefix, err)
		}
	}

	return nil
}

// resolveIntelFetchSource resolves the source row for a fetch task: parses
// the payload's source_id + , loads the source, and reports
// proceed=false for the soft-skip cases (source deleted or disabled).
func resolveIntelFetchSource(ctx context.Context, p intelSourcePayload) (sourceID pgtype.UUID, src gen.IntelSource, proceed bool, err error) {
	sourceID, err = scanUUID(p.SourceID)
	if err != nil {
		return sourceID, src, false, fmt.Errorf("task:intel:fetch_source: %w", err)
	}

	// Load the source row to resolve crawl_method, source_url, and trust_level.
	src, err = intelSourcesStore.Get(ctx, sourceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Info("task:intel:fetch_source: source no longer exists, skipping", "source_id", sourceID.String())
			return sourceID, src, false, nil
		}

		return sourceID, src, false, fmt.Errorf("task:intel:fetch_source: load source: %w", err)
	}

	if !src.Enabled {
		slog.Info("task:intel:fetch_source: source is disabled, skipping", "source_id", sourceID.String())
		return sourceID, src, false, nil
	}

	// Same active-status gate HandleIntelFetchChannel applies — a stray
	// enqueue on a proposed/rejected source must not crawl it.
	if src.Status != "active" {
		slog.Info("task:intel:fetch_source: source not active, skipping", "source_id", sourceID.String(), "status", src.Status)
		return sourceID, src, false, nil
	}

	// Manual sources (§106 video channels, entity-linked rows) carry no
	// crawlable config — a stray enqueue must skip cleanly instead of
	// erroring and tripping the consecutive-failures circuit-breaker.
	if src.CrawlMethod == "manual" {
		slog.Info("task:intel:fetch_source: manual source, skipping", "source_id", sourceID.String())
		return sourceID, src, false, nil
	}

	return sourceID, src, true, nil
}

// intelChannelConfigured is the channel-level equivalent of the retired
// source-level intelSourceConfigured check: API channels need a
// provider_config with a non-empty endpoint. The effective config is
// resolved channel-first via
// fetcher.ResolveChannelProviderConfig — a channel carrying its own API
// config uses it; a backfilled default channel ('{}' config) falls back to
// the parent source's provider_config. On a config error the channel row is
// marked with the failure and the task is skipped rather than retried.
func intelChannelConfigured(ctx context.Context, ch gen.IntelSourceChannel, src gen.IntelSource) bool {
	if sources.CrawlMethod(ch.CrawlMethod) != sources.CrawlMethodAPI {
		return true
	}

	if _, err := fetcher.ParseProviderConfig(fetcher.ResolveChannelProviderConfig(ch, src)); err != nil {
		_ = intelSourcesStore.UpdateChannelCrawlStatus(ctx, gen.UpdateIntelChannelCrawlStatusParams{
			ID:               ch.ID,
			Success:          false,
			LastErrorMessage: strPtr(err.Error()),
		})

		return false
	}

	return true
}

// intelChannelPreflightCheck runs the channel-scoped preflight gate (crawl
// lock jc:intel:channel_lock:{id} — or the derived
// jc:intel:channel_lock:{id}:{url_hash} scope when opts.URLOverride is a
// manifest child — rate limit, license, robots.txt).
// Non-lock failures are recorded on the channel row; ErrCrawlLocked is a
// transient "another worker is crawling this channel" signal that does not
// increment consecutive_failures. The lock is acquired inside CheckChannel;
// on success the caller must release it via intelReleaseChannelLock.
func intelChannelPreflightCheck(ctx context.Context, ch gen.IntelSourceChannel, src gen.IntelSource, opts intelFetchOpts) error {
	if intelPreflight == nil {
		return nil
	}

	var err error
	if opts.URLOverride != "" {
		err = intelPreflight.CheckChannelDerived(ctx, src, ch, opts.URLOverride)
	} else {
		err = intelPreflight.CheckChannel(ctx, src, ch)
	}

	if err != nil {
		licenseBlocked := errors.Is(err, fetcher.ErrLicenseRepublish)

		// Rate-limit is self-imposed pacing — the per-domain budget or the
		// upstream cool-off stamped after a 429 — not a source failure.
		// Note it for observability but never let it burn the
		// consecutive_failures circuit-breaker. The error is tagged so
		// RetryDelayFunc backs off to the upstream-rate-limit delay.
		if errors.Is(err, fetcher.ErrRateLimited) {
			if opts.URLOverride == "" {
				_ = intelSourcesStore.NoteChannelError(ctx, gen.NoteIntelChannelErrorParams{
					ID:               ch.ID,
					LastErrorMessage: strPtr(err.Error()),
				})
			}

			return fmt.Errorf("task:intel:fetch_channel: preflight: %w: %w", err, ErrUpstreamRateLimited)
		}

		if !errors.Is(err, fetcher.ErrCrawlLocked) && opts.URLOverride == "" {
			// Derived-child preflight failures (robots, rate limit) are the
			// child URL's problem — recording them on the channel row would
			// let 5 dead manifest URLs auto-disable a healthy channel.
			_ = intelSourcesStore.UpdateChannelCrawlStatus(ctx, gen.UpdateIntelChannelCrawlStatusParams{
				ID:               ch.ID,
				Success:          false,
				LastErrorMessage: strPtr(err.Error()),
			})

			if licenseBlocked {
				// The source's republish license is a legal fact — it
				// cannot change mid-retry, so the channel can never crawl.
				// Disable immediately instead of waiting out the
				// consecutive-failure threshold. disabled_by='license'
				// keeps the channel out of the re-probe sweep — a legal
				// block must not be re-fetched on a schedule.
				if disableErr := intelSourcesStore.DisableChannelMarked(ctx, ch.ID, "license"); disableErr != nil {
					slog.Warn("task:intel:fetch_channel: failed to disable license-blocked channel", "channel_id", ch.ID.String(), "error", disableErr)
				} else {
					slog.Warn("task:intel:fetch_channel: disabled license-blocked channel", "channel_id", ch.ID.String())
				}
			} else {
				maybeAutoDisableChannel(ctx, ch)
			}
		}

		if licenseBlocked || errors.Is(err, fetcher.ErrRobotsDisallowed) {
			// Permanent gating failures — the crawl schedule, not asynq
			// retries, is the right re-check cadence.
			return fmt.Errorf("task:intel:fetch_channel: preflight: %w: %w", err, asynq.SkipRetry)
		}

		return fmt.Errorf("task:intel:fetch_channel: preflight: %w", err)
	}

	return nil
}

// intelReleaseChannelLock releases the crawl lock acquired by
// intelChannelPreflightCheck — the derived (channel+URL) scope when
// urlOverride is set, else the plain channel scope.
func intelReleaseChannelLock(ctx context.Context, channelID, urlOverride string) {
	if intelPreflight == nil {
		return
	}

	if urlOverride != "" {
		intelPreflight.ReleaseChannelCrawlLockScoped(ctx, channelID, urlOverride)
		return
	}

	intelPreflight.ReleaseChannelCrawlLock(ctx, channelID)
}

// handleChannelFetchFailure is the channel-scoped counterpart of the retired
// source-level handleFetchFailure: releases the channel crawl lock, records
// the failure on the channel row so consecutive_failures increments, and
// auto-disables the channel via DisableChannelMarked('circuit_breaker')
// once it crosses the intel.consecutive_failure_disable_threshold
// (default 5).
func handleChannelFetchFailure(ctx context.Context, ch gen.IntelSourceChannel, fetchErr error) {
	channelIDStr := ch.ID.String()

	// Release the crawl lock so the channel is not blocked until TTL expiry.
	intelReleaseChannelLock(ctx, channelIDStr, "")
	// Record the failure on the channel row.
	_ = intelSourcesStore.UpdateChannelCrawlStatus(ctx, gen.UpdateIntelChannelCrawlStatusParams{
		ID:               ch.ID,
		Success:          false,
		LastErrorMessage: strPtr(fetchErr.Error()),
	})

	maybeAutoDisableChannel(ctx, ch)
}

// classifyChannelFetchFailure routes a primary-channel fetch failure by
// FailureClass — the taxonomy that decides whether the failure counts
// against consecutive_failures. In every case the crawl lock is released;
// the class decides the rest:
//
//	throttled (HTTP 429): stamps the shared domain cool-off (sized by the
//	  site's Retry-After when sent), notes the error, and returns tagged
//	  ErrUpstreamRateLimited so RetryDelayFunc backs off hard instead of
//	  retry-storming a site that asked us to slow down.
//	blocked (bot wall / access denied): notes the error for ops triage
//	  and waits for the next schedule — the implicit render/wayback
//	  escalation already ran inside the fetch; retries can't beat a wall
//	  and a wall is not a source-content failure, so the counter is
//	  untouched.
//	gone (404/410/other-4xx/DNS NXDOMAIN): counts toward auto-disable at
//	  the tighter intel.gone_failure_disable_threshold — a dead URL does
//	  not deserve the full five strikes; no retry mid-flight.
//	transient (network/5xx/timeout): notes the error and returns the raw
//	  failure for asynq retry — consecutive_failures stays untouched; a
//	  flap cannot burn a channel toward auto-disable.
func classifyChannelFetchFailure(ctx context.Context, logPrefix string, ch gen.IntelSourceChannel, fetchErr error) error {
	channelIDStr := ch.ID.String()

	intelReleaseChannelLock(ctx, channelIDStr, "")

	noteErr := func() {
		_ = intelSourcesStore.NoteChannelFetchAttemptError(ctx, gen.NoteIntelChannelFetchAttemptErrorParams{
			ID:               ch.ID,
			LastErrorMessage: strPtr(fetchErr.Error()),
		})
	}

	switch fetcher.ClassifyFetchError(fetchErr) {
	case fetcher.FailureThrottled:
		noteErr()

		cooloffSecs := 600
		if appSettings != nil {
			cooloffSecs = appSettings.GetIntOr(ctx, "intel.domain_cooloff_secs", 600)
		}

		var throttled *fetcher.ThrottledError
		// A parsed Retry-After overrides the default only when it resolves
		// to at least one second — a sub-second/zero hint (HTTP-date ~now)
		// must not erase the cool-off entirely.
		if errors.As(fetchErr, &throttled) && throttled.RetryAfter > 0 {
			if secs := int(throttled.RetryAfter / time.Second); secs > 0 {
				cooloffSecs = secs
			}
		}

		if intelPreflight != nil {
			intelPreflight.SetDomainCooloff(ctx, intelEntryURLHost(ch.EntryUrl), time.Duration(cooloffSecs)*time.Second)
		}

		slog.Warn(logPrefix+": upstream throttled, domain cool-off set", "channel_id", channelIDStr, "cooloff_secs", cooloffSecs)

		return fmt.Errorf("%s: fetch: %w: %w", logPrefix, fetchErr, ErrUpstreamRateLimited)

	case fetcher.FailureBlocked:
		// Stamp the wall sighting (blocked_reason + wall_seen_count) so the
		// control panel can distinguish "walled" from "erroring" channels —
		// noteErr alone would flatten the wall into a generic error string.
		wallEpisodeSecs := int32(min(appSettings.GetIntOr(ctx, "intel.wall_episode_secs", 21600), math.MaxInt32)) // #nosec G115 -- clamped to MaxInt32
		_ = intelSourcesStore.NoteChannelWall(ctx, ch.ID, fetchErr.Error(), wallEpisodeSecs)
		slog.Warn(logPrefix+": fetch blocked (bot wall/access denied), waiting for next schedule", "channel_id", channelIDStr, "error", fetchErr)

		return fmt.Errorf("%s: fetch: %w: %w", logPrefix, fetchErr, asynq.SkipRetry)

	case fetcher.FailureGone:
		// Gone counts on the channel row like any content failure — but
		// at the tighter gone threshold a dead URL disables fast.
		_ = intelSourcesStore.UpdateChannelCrawlStatus(ctx, gen.UpdateIntelChannelCrawlStatusParams{
			ID:               ch.ID,
			Success:          false,
			LastErrorMessage: strPtr(fetchErr.Error()),
		})
		maybeAutoDisableChannelThreshold(ctx, ch, "intel.gone_failure_disable_threshold", 2)
		slog.Warn(logPrefix+": fetch gone, channel counted toward disable", "channel_id", channelIDStr, "error", fetchErr)

		return fmt.Errorf("%s: fetch: %w: %w", logPrefix, fetchErr, asynq.SkipRetry)

	default: // FailureTransient
		noteErr()
		slog.Warn(logPrefix+": transient fetch failure, retrying", "channel_id", channelIDStr, "error", fetchErr)

		return fmt.Errorf("%s: fetch: %w", logPrefix, fetchErr)
	}
}

// intelLooksCollapsed applies the fetcher.CollapseConfig guard against the
// channel's previous top-level HTML capture: a body that shrank below the
// bounds reads as a wall stub, not editorial change. Only HTMLish captures
// can collapse — a manifest, feed, or JSON body is legitimately small —
// and only when a substantial baseline exists. Bounds come from
// system_settings (intel.collapse_min_prev_bytes / collapse_ratio_pct /
// collapse_max_bytes).
func intelLooksCollapsed(ctx context.Context, channelID pgtype.UUID, result fetcher.FetchResult) bool {
	// Cheap pre-filter before the baseline query: a capture whose content
	// type can never be HTML skips the DB read entirely.
	ct := strings.ToLower(result.ContentType)
	if ct != "" && !strings.Contains(ct, "html") && !strings.Contains(ct, "text/plain") {
		return false
	}

	prevLen, err := intelStores.GetLatestIntelRawDocBodyLenByChannel(ctx, channelID)
	if err != nil || prevLen <= 0 {
		return false
	}

	cfg := fetcher.DefaultCollapseConfig
	if appSettings != nil {
		cfg.MinPrevBytes = int64(appSettings.GetIntOr(ctx, "intel.collapse_min_prev_bytes", int(cfg.MinPrevBytes)))
		cfg.RatioPct = int64(appSettings.GetIntOr(ctx, "intel.collapse_ratio_pct", int(cfg.RatioPct)))
		cfg.MaxBytes = int64(appSettings.GetIntOr(ctx, "intel.collapse_max_bytes", int(cfg.MaxBytes)))
	}

	return cfg.LooksCollapsed(prevLen, result.ContentType, result.Body)
}

// intelRenderRefetch retries a collapse-suspect capture through the render
// adapter — the headless DOM proves whether the thin body was a wall
// (renders real content) or a legitimately thin page (renders thin again).
// The render adapter answers ErrAdapterDisabled when no render service is
// configured; the caller treats any error as "still collapsed".
func intelRenderRefetch(ctx context.Context, src gen.IntelSource, ch gen.IntelSourceChannel) (fetcher.FetchResult, error) {
	effCh := ch
	effCh.CrawlMethod = string(sources.CrawlMethodRender)

	return intelFetcher.Fetch(ctx, src, effCh)
}

// intelWithConditionalHeaders loads the channel's previous top-level
// capture headers and attaches ETag/Last-Modified to the fetch context so
// plain-GET adapters send If-None-Match/If-Modified-Since. Missing prior
// docs, absent validators, or a lookup error all degrade to "send an
// unconditional request" — the conditional is an optimization, never a
// hard requirement.
func intelWithConditionalHeaders(ctx context.Context, channelID pgtype.UUID) context.Context {
	headers, err := intelStores.GetLatestIntelRawDocHTTPHeadersByChannel(ctx, channelID)
	if err != nil || len(headers) == 0 {
		return ctx
	}

	var etag, lastModified string
	for k, v := range headers {
		switch strings.ToLower(k) {
		case "etag":
			etag = v
		case "last-modified":
			lastModified = v
		}
	}

	return fetcher.WithConditionals(ctx, etag, lastModified)
}

// intelEntryURLHost returns the entry URL's host — the domain scope the
// shared cool-off keys on (matching CheckChannel's domain derivation).
func intelEntryURLHost(entryURL string) string {
	if u, err := url.Parse(entryURL); err == nil && u.Host != "" {
		return u.Host
	}

	return ""
}

// maybeAutoDisableChannel auto-disables a channel once consecutive_failures
// crosses the intel.consecutive_failure_disable_threshold (default 5).
// Called after the failure has been recorded on the channel row — the row
// value stashed on `ch` is the pre-increment count, hence the +1.
func maybeAutoDisableChannel(ctx context.Context, ch gen.IntelSourceChannel) {
	maybeAutoDisableChannelThreshold(ctx, ch, "intel.consecutive_failure_disable_threshold", 5)
}

// maybeAutoDisableChannelThreshold is maybeAutoDisableChannel with a
// caller-chosen threshold key — gone-class failures (404/410/DNS) disable
// at the tighter intel.gone_failure_disable_threshold since a dead URL
// does not deserve the full five strikes.
func maybeAutoDisableChannelThreshold(ctx context.Context, ch gen.IntelSourceChannel, settingKey string, fallback int) {
	threshold := fallback
	if appSettings != nil {
		threshold = appSettings.GetIntOr(ctx, settingKey, fallback)
	}

	if threshold <= 0 || int64(ch.ConsecutiveFailures+1) < int64(threshold) {
		return
	}

	slog.Warn("task:intel:fetch_channel: disabling channel after consecutive failures", "channel_id", ch.ID.String(), "consecutive_failures", ch.ConsecutiveFailures+1, "threshold", threshold)

	// disabled_by='circuit_breaker' marks the row as an automatic disable —
	// the intel:reprobe_dead_channels sweep re-checks exactly this class,
	// while 'admin' and 'license' disables stay off until an operator acts.
	if disableErr := intelSourcesStore.DisableChannelMarked(ctx, ch.ID, "circuit_breaker"); disableErr != nil {
		slog.Warn("task:intel:fetch_channel: failed to disable channel", "channel_id", ch.ID.String(), "error", disableErr)
	}
}

// strPtr returns a pointer to s. Used for nullable text columns
// (last_error_message, content_type).
func strPtr(s string) *string {
	if s == "" {
		return nil
	}

	return &s
}

// HandleIntelDetectChanges compares the freshly fetched content hash against
// the prior crawl. If the content changed it enqueues extract; otherwise it
// only updates last_crawled_at (Section 4, step 3).
func HandleIntelDetectChanges(ctx context.Context, t *asynq.Task) error {
	defer recoverPanic("TypeIntelDetectChanges")
	slog.Info("task:intel:detect_changes")

	if intelStores == nil {
		slog.Warn("task:intel:detect_changes: store not wired, skipping")
		return nil
	}

	var p intelDetectChangesPayload
	if err := parsePayloadOrSkip(t, &p); err != nil {
		return err
	}

	sourceID, err := scanUUID(p.SourceID)
	if err != nil {
		return fmt.Errorf("task:intel:detect_changes: %w", err)
	}
	// channel_id is optional — absent on legacy fetch_source enqueues.
	channelID, err := scanOptionalUUID(p.ChannelID)
	if err != nil {
		return fmt.Errorf("task:intel:detect_changes: channel_id: %w", err)
	}
	// Load the freshly persisted raw document to get its content_hash.
	rawDocID, err := scanUUID(p.RawDocID)
	if err != nil {
		return fmt.Errorf("task:intel:detect_changes: raw_doc_id: %w", err)
	}

	rawDoc, err := intelStores.GetIntelRawDocument(ctx, rawDocID)
	if err != nil {
		return fmt.Errorf("task:intel:detect_changes: load raw doc: %w", err)
	}

	// Compare the new hash to the prior hash (passed from fetch_channel).
	decision := changedetector.Compare(rawDoc.ContentHash, p.PriorHash)
	slog.Info("task:intel:detect_changes: decision", "source_id", p.SourceID, "channel_id", p.ChannelID, "decision", decision.String(), "new_hash", rawDoc.ContentHash, "prior_hash", p.PriorHash)

	// Derived manifest children (Phase-2 fan-out) must not feed the
	// channel's adaptive-interval signal or mark it changed — the manifest
	// crawl owns the channel's volatility bookkeeping, and a 25-URL fan-out
	// would otherwise skew it 25:1 toward "changed".
	derived := rawDoc.ParentDocumentID.Valid

	switch decision {
	case changedetector.DecisionUnchanged:
		// Content unchanged — the crawl status was already stamped by
		// fetch_channel; stop the chain. No extraction needed.
		if !derived {
			intelRecordChannelCrawlOutcome(ctx, sourceID, channelID, false)
		}

		return nil
	case changedetector.DecisionChanged:
		// Mark the crawl unit as having changed content so the promoter can
		// detect re-extraction of an already-promoted record. Channel path
		// stamps the channel row; the legacy path stamps the source.
		if !derived {
			if channelID.Valid {
				_ = intelSourcesStore.MarkChannelChanged(ctx, channelID)
			} else {
				_ = intelSourcesStore.MarkLastChanged(ctx, sourceID)
			}

			intelRecordChannelCrawlOutcome(ctx, sourceID, channelID, true)
		}
	// First crawl — no prior content to mark as changed.
	case changedetector.DecisionFirstCrawl:
	}

	// Pipeline routing (intel-channels Phase 1): the channel's pipeline field
	// selects the processing path — 'extract' enqueues intel:extract (LLM),
	// 'curate'/'hybrid' enqueue intel:curate_channel (deterministic
	// curators). Legacy payloads without channel_id resolve the source's
	// default channel; when no channel resolves the path is 'extract',
	// preserving the pre-channels behaviour.
	ch, chResolved := resolveIntelPipelineChannel(ctx, sourceID, channelID)

	// Manifest documents (sitemap/wayback fetchers stamp the
	// application/x-intel-manifest marker) are change-detection signal,
	// not content — dispatching one onward would spend an LLM pass on a
	// URL list and could only fabricate records from slugs. The marker
	// (not the channel's crawl_method) identifies a manifest so the guard
	// still holds if the channel row was deleted or repurposed between
	// fetch and detect. Instead the changed/new URLs fan out as derived
	// fetches (Phase 2). Raw docs stamped with parent_document_id are
	// those derived pages — real content that dispatches to the channel's
	// pipeline normally. The crawl outcome was already recorded above, so
	// the chain ends here either way.
	if intelIsManifestDoc(rawDoc) {
		// Fan-out only when the resolved channel is itself a manifest
		// channel — a deleted/repurposed channel resolves to the source's
		// default, and fanning children out under a foreign channel's
		// config would be wrong. The doc still stops here either way.
		if chResolved && intelManifestMethod(ch.CrawlMethod) &&
			(decision == changedetector.DecisionChanged || decision == changedetector.DecisionFirstCrawl) {
			if err := intelExpandManifest(ctx, ch, rawDoc); err != nil {
				return err
			}

			// Spider manifests carry the page's outbound link set —
			// harvest them into source candidates even when the internal
			// URL diff produced no children.
			if intelManifestKind(rawDoc) == fetcher.ManifestKindSpider {
				intelEnqueueHarvestOutbound(ctx, rawDoc)
			}
		}

		return nil
	}

	// Content docs: harvest external links into proposed sources before
	// pipeline dispatch (Phase 4 outbound discovery). Manifest-shaped
	// docs already returned above; everything else is a content page —
	// the handler skips non-HTML bodies itself.
	intelEnqueueHarvestOutbound(ctx, rawDoc)

	pipeline := sources.PipelineExtract

	if chResolved {
		if p2 := sources.Pipeline(ch.Pipeline); p2.IsValid() {
			pipeline = p2
		}
	}

	// Derived children of manifest channels (sitemap/wayback/spider) keep
	// the channel's declared pipeline: they're fetched via the static
	// adapter and HandleIntelCurateChannel re-dispatches the curator on
	// that effective method, so curate/hybrid channels get deterministic
	// extraction (e.g. JobPosting ld+json on listing pages) while extract
	// channels keep their LLM path.
	channelIDStr := p.ChannelID
	if channelIDStr == "" && chResolved {
		channelIDStr = ch.ID.String()
	}

	if pipeline == sources.PipelineCurate || pipeline == sources.PipelineHybrid {
		payload := marshalPayload(intelCurateChannelPayload{
			Version:   intelPayloadVersion,
			SourceID:  p.SourceID,
			ChannelID: channelIDStr,
			RawDocID:  p.RawDocID,
		})
		if payload != nil {
			if err := enqueueIntelE(TypeIntelCurateChannel, payload); err != nil {
				return fmt.Errorf("task:intel:detect_changes: enqueue curate edge: %w", err)
			}
		}

		return nil
	}

	// Enqueue extract with the raw doc id. The extract handler will load the
	// raw doc text, run AI extraction, persist the intel_record, and pass the
	// record id forward to dedup.
	payload := marshalPayload(intelExtractPayload{
		Version:   intelPayloadVersion,
		RawDocID:  p.RawDocID,
		ChannelID: channelIDStr,
	})
	if payload != nil {
		if err := enqueueIntelE(TypeIntelExtract, payload); err != nil {
			return fmt.Errorf("task:intel:detect_changes: enqueue extract edge: %w", err)
		}
	}

	return nil
}

// intelManifestMethod reports whether m produces a url<TAB>stamp manifest
// rather than page content — sitemap and wayback (Phase 2), spider
// (Phase 4: same-host link walk).
func intelManifestMethod(method string) bool {
	m := sources.CrawlMethod(method)
	return m == sources.CrawlMethodSitemap || m == sources.CrawlMethodWayback ||
		m == sources.CrawlMethodSpider
}

// intelSchedulableMethod mirrors the method exclusion in
// ListDueIntelChannels — manual, inbound (email/webhook), oneshot, and
// xhr_sniff channels are never scheduled crawls, so an enabled channel of
// those types doesn't count as a live crawlable surface when the
// re-probe sweep decides whether a source is fully dead.
func intelSchedulableMethod(method string) bool {
	m := sources.CrawlMethod(method)
	switch m {
	case sources.CrawlMethodManual, sources.CrawlMethodOneshot, sources.CrawlMethodXHRSniff:
		return false
	}

	return !sources.InboundMethod(m)
}

// intelIsManifestDoc reports whether a raw document is a sitemap/wayback
// manifest — change-detection signal only, never pipeline content. The
// content-type marker (not the channel's crawl_method) is authoritative so
// the check survives channel deletion/repurposing. A derived doc can still
// be a manifest: sitemapindex members fetched via the sitemap adapter
// produce nested manifest docs (parent_document_id set) that expand again.
func intelIsManifestDoc(doc gen.IntelRawDocument) bool {
	return doc.ContentType != nil && *doc.ContentType == fetcher.ManifestContentType
}

// intelExpandManifest fans out a changed manifest (Phase-2 manifest
// fan-out): diffs the new url<TAB>stamp body against the previous manifest
// and enqueues one derived intel:fetch_channel per new/changed URL —
// bounded by provider_config.max_urls then the per-kind setting
// (intel.spider.max_children_per_crawl for spider manifests,
// intel.sitemap.max_children_per_crawl otherwise; default 25), filtered by
// provider_config.url_filter glob on the URL path. Derived fetches stamp
// parent_document_id so their docs dispatch to the channel's pipeline.
// Invalid child URLs (non-http, private literals) are skipped — manifests
// are attacker-controlled content.
//
// The diff baseline depends on the manifest's position: top-level docs
// compare against the channel's previous manifest; derived manifests
// (sitemapindex members) compare against the previous capture of their own
// URL. Children of a sitemapindex are themselves sitemaps — they enqueue
// with sitemap_child so the fetch produces a nested manifest doc that
// expands again instead of a static page body that can only extract junk.
// provider_config is resolved channel-first (same as fetch time) so a
// '{}' channel still honours the source's max_urls/url_filter.
func intelExpandManifest(ctx context.Context, ch gen.IntelSourceChannel, manifestDoc gen.IntelRawDocument) error {
	prevBody := intelPrevManifestBody(ctx, ch, manifestDoc)

	changed := fetcher.DiffManifest(manifestDoc.Body, prevBody)
	if len(changed) == 0 {
		return nil
	}

	fanout := resolveIntelManifestFanout(ctx, ch, manifestDoc)
	enqueued := 0

	for _, u := range changed {
		if enqueued >= fanout.maxChildren {
			slog.Info("task:intel:detect_changes: manifest fan-out capped", "channel_id", ch.ID.String(), "max", fanout.maxChildren, "changed_total", len(changed))
			break
		}

		if !fanout.childEligible(ch.ID, u) {
			continue
		}

		// Fail-fast: a lost child enqueue must not complete silently — the
		// URL entered the manifest with this capture, so the next diff
		// baseline already contains it and no future crawl would ever
		// redispatch it. Returning the error retries the idempotent
		// detect edge; children already enqueued re-enqueue as cheap
		// unchanged-content no-ops or dedupe at the extraction insert.
		ok, err := fanout.enqueueChild(ch, manifestDoc, u)
		if err != nil {
			return err
		}

		if ok {
			enqueued++
		}
	}

	slog.Info("task:intel:detect_changes: manifest fan-out", "channel_id", ch.ID.String(), "raw_doc_id", manifestDoc.ID.String(), "changed", len(changed), "enqueued", enqueued, "sitemap_children", fanout.sitemapChild, "spider_child", fanout.spiderChild, "spider_depth", fanout.spiderDepth)

	return nil
}

// intelManifestFanout is the resolved fan-out configuration for one manifest
// expansion — provider_config merged channel-first, per-kind child caps, and
// the spider scope/depth shape for nested walks.
type intelManifestFanout struct {
	kind         string
	filter       string
	maxChildren  int
	sitemapChild bool
	spiderChild  bool
	spiderDepth  int
	spiderScope  string
}

// intelPrevManifestBody loads the diff baseline for a manifest doc: derived
// manifests (sitemapindex members) compare against the previous capture of
// their own URL, top-level manifests against the channel's previous one. A
// lookup failure other than no-rows degrades to an empty baseline — every
// URL then counts as changed, matching the pre-refactor behavior.
func intelPrevManifestBody(ctx context.Context, ch gen.IntelSourceChannel, manifestDoc gen.IntelRawDocument) []byte {
	var prevErr error

	var prev gen.IntelRawDocument

	if manifestDoc.ParentDocumentID.Valid {
		prev, prevErr = intelStores.GetPrevIntelRawDocForChannelURL(ctx, ch.ID, manifestDoc.Url, manifestDoc.ID)
	} else {
		prev, prevErr = intelStores.GetPrevIntelRawDocByChannel(ctx, ch.ID, manifestDoc.ID)
	}

	if prevErr == nil {
		return prev.Body
	}

	if !errors.Is(prevErr, pgx.ErrNoRows) {
		slog.Warn("task:intel:detect_changes: prev manifest lookup failed, treating all URLs as changed", "channel_id", ch.ID.String(), "error", prevErr)
	}

	return nil
}

// resolveIntelManifestFanout merges the channel/provider configuration into
// the fan-out shape for one manifest expansion. provider_config is resolved
// channel-first (same as fetch time) so a '{}' channel still honours the
// source's max_urls/url_filter.
func resolveIntelManifestFanout(ctx context.Context, ch gen.IntelSourceChannel, manifestDoc gen.IntelRawDocument) intelManifestFanout {
	providerConfig := ch.ProviderConfig

	if intelSourcesStore != nil {
		if src, err := intelSourcesStore.Get(ctx, ch.SourceID); err == nil {
			providerConfig = fetcher.ResolveChannelProviderConfig(ch, src)
		}
	}

	var cfg map[string]any
	_ = json.Unmarshal(providerConfig, &cfg)

	fanout := intelManifestFanout{
		kind:   intelManifestKind(manifestDoc),
		filter: intelCfgString(cfg, "url_filter"),
	}

	maxChildren := intelCfgInt(cfg, "max_urls", 0)

	if fanout.kind == fetcher.ManifestKindSpider {
		// max_children overrides max_urls for spider manifests —
		// max_urls also caps the manifest's breadth at fetch time, so a
		// channel wanting a wide link index but a tight crawl needs the
		// separate key.
		if n := intelCfgInt(cfg, "max_children", 0); n > 0 {
			maxChildren = n
		}
	}

	if maxChildren <= 0 && appSettings != nil {
		if fanout.kind == fetcher.ManifestKindSpider {
			maxChildren = appSettings.GetIntOr(ctx, "intel.spider.max_children_per_crawl", 25)
		} else {
			maxChildren = appSettings.GetIntOr(ctx, "intel.sitemap.max_children_per_crawl", 25)
		}
	}

	if maxChildren <= 0 {
		maxChildren = 25
	}

	fanout.maxChildren = maxChildren

	// Sitemapindex children are member sitemaps — fetch them as nested
	// manifests (sitemap adapter), not static pages. The shape rides the
	// manifest doc's recorded headers (X-Intel-Manifest-Kind).
	fanout.sitemapChild = fanout.kind == fetcher.ManifestKindIndex

	// Spider manifests (Phase-4): children at depth+1 stay under the same
	// host and fetch as nested spider manifests while inside the channel's
	// max_depth bound; at the ceiling they are content pages (static).
	// Scope checks run against the recorded scope URL — the post-redirect
	// page address — because the doc's url field is the entry URL and a
	// cross-host redirect (example.com → www.example.com) must not drop
	// every child.
	if fanout.kind == fetcher.ManifestKindSpider {
		fanout.spiderDepth = fetcher.SpiderManifestDepth(intelDocHeaders(manifestDoc))
		spiderMaxDepth := fetcher.SpiderMaxDepth(providerConfig)
		fanout.spiderChild = fanout.spiderDepth+1 < spiderMaxDepth

		fanout.spiderScope = intelDocHeaders(manifestDoc)[fetcher.SpiderScopeHeader]
		if fanout.spiderScope == "" {
			fanout.spiderScope = manifestDoc.Url
		}
	}

	return fanout
}

// childEligible reports whether a manifest child URL may fan out: absolute
// http(s), not a private literal, inside the spider scope, and matching the
// optional url_filter glob. Manifests are attacker-controlled content, so
// invalid children are skipped with a warning rather than failing the crawl.
func (f intelManifestFanout) childEligible(channelID pgtype.UUID, u string) bool {
	parsed, err := url.Parse(u)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || sources.IsPrivateIPLiteral(parsed.Hostname()) {
		slog.Warn("task:intel:detect_changes: skipping invalid manifest URL", "channel_id", channelID.String(), "url", u)
		return false
	}

	if f.kind == fetcher.ManifestKindSpider && !fetcher.SpiderSameScope(u, f.spiderScope) {
		// Defense in depth — the fetcher already scoped extraction to
		// the page's host+port origin, but a replayed/hand-edited
		// manifest must never fan a fetch out of scope.
		slog.Warn("task:intel:detect_changes: skipping out-of-scope spider URL", "channel_id", channelID.String(), "url", u)
		return false
	}

	if f.filter != "" && !intelManifestURLMatch(f.filter, u) {
		return false
	}

	return true
}

// enqueueChild builds and dispatches one derived intel:fetch_channel for a
// manifest child URL. The bool reports whether a task was actually accepted
// (a nil payload marshal skips without counting against the fan-out cap).
func (f intelManifestFanout) enqueueChild(ch gen.IntelSourceChannel, manifestDoc gen.IntelRawDocument, u string) (bool, error) {
	payload := marshalPayload(intelChannelPayload{
		Version:      intelPayloadVersion,
		ChannelID:    ch.ID.String(),
		SourceID:     ch.SourceID.String(),
		URLOverride:  u,
		ParentDocID:  manifestDoc.ID.String(),
		SitemapChild: f.sitemapChild,
		SpiderChild:  f.spiderChild,
		SpiderDepth:  f.spiderDepth + 1,
	})
	if payload == nil {
		return false, nil
	}

	if err := enqueueIntelE(TypeIntelFetchChannel, payload); err != nil {
		return false, fmt.Errorf("task:intel:detect_changes: enqueue manifest child fetch: %w", err)
	}

	return true, nil
}

// intelManifestKind reads the manifest shape marker the fetch adapter
// stamped into the raw doc's http_headers (fetcher.ManifestKindHeader) —
// "index" for sitemapindex documents, "urlset" for plain urlsets, "" when
// absent (wayback manifests and pre-marker docs).
func intelManifestKind(doc gen.IntelRawDocument) string {
	return intelDocHeaders(doc)[fetcher.ManifestKindHeader]
}

// intelDocHeaders decodes the raw doc's recorded http_headers — empty map
// on absent/malformed values.
func intelDocHeaders(doc gen.IntelRawDocument) map[string]string {
	var headers map[string]string
	if err := json.Unmarshal(doc.HttpHeaders, &headers); err != nil || headers == nil {
		return map[string]string{}
	}

	return headers
}

// intelInjectSpiderDepth merges "spider_depth" into a provider_config
// document — the depth stamp a derived spider fetch must record on the
// manifest it produces (mirrors injectWaybackSince in the fetcher).
func intelInjectSpiderDepth(providerConfig []byte, depth int) []byte {
	var m map[string]any
	if err := json.Unmarshal(providerConfig, &m); err != nil || m == nil {
		m = map[string]any{}
	}

	m["spider_depth"] = depth

	b, err := json.Marshal(m)
	if err != nil {
		return providerConfig
	}

	return b
}

// intelEnqueueHarvestOutbound queues the Phase-4 outbound-discovery task
// for a changed/first-crawl raw doc. Skipped when the discovery feature is
// disabled; the handler re-checks the flag plus the trust/dedupe gates.
func intelEnqueueHarvestOutbound(ctx context.Context, rawDoc gen.IntelRawDocument) {
	if appSettings != nil && !appSettings.GetBoolOr(ctx, "intel.discovery.enabled", true) {
		return
	}

	payload := marshalPayload(intelHarvestOutboundPayload{
		Version:   intelPayloadVersion,
		SourceID:  rawDoc.SourceID.String(),
		ChannelID: rawDoc.ChannelID.String(),
		RawDocID:  rawDoc.ID.String(),
	})
	if payload != nil {
		enqueueIntel(TypeIntelHarvestOutbound, payload)
	}
}

// intelManifestURLMatch applies provider_config.url_filter — a single glob
// pattern (path.Match-style, '*'/'?' wildcards, no '**') matched against
// the URL's path. A malformed pattern matches nothing (fail closed — the
// admin sees no fan-out rather than an unbounded one).
func intelManifestURLMatch(pattern, rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}

	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}

	matched, err := path.Match(pattern, p)

	return err == nil && matched
}

// intelCfgString / intelCfgInt read loosely-typed channel provider_config
// keys (worker-side counterpart of the fetcher cfg helpers — kept local to
// avoid coupling worker to fetcher internals).
func intelCfgString(cfg map[string]any, key string) string {
	if s, ok := cfg[key].(string); ok {
		return s
	}

	return ""
}

func intelCfgInt(cfg map[string]any, key string, fallback int) int {
	switch v := cfg[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}

	return fallback
}

// resolveIntelPipelineChannel loads the channel that produced a raw doc for
// pipeline routing: the payload's channel_id first, then — for legacy
// enqueues or a deleted channel row — the source's default channel
// (GetIntelSourceDefaultChannel: oldest enabled, i.e. the backfilled
// 'admin' row). ok=false means no channel exists and the caller uses the
// default 'extract' path.
func resolveIntelPipelineChannel(ctx context.Context, sourceID, channelID pgtype.UUID) (gen.IntelSourceChannel, bool) {
	if intelSourcesStore == nil {
		return gen.IntelSourceChannel{}, false
	}

	if channelID.Valid {
		if ch, err := intelSourcesStore.GetChannel(ctx, channelID); err == nil {
			return ch, true
		}
		// Channel row gone — fall through to the default channel.
	}

	if ch, err := intelSourcesStore.GetDefaultChannel(ctx, sourceID); err == nil {
		return ch, true
	}

	return gen.IntelSourceChannel{}, false
}

// intelRecordChannelCrawlOutcome feeds the volatility auto-tuner after a
// crawl outcome is known (detect_changes). The tuning key is the channel_id
// when present (jc:intel:effective_interval::{channel_id}) and falls back to
// source_id for legacy enqueues; the base interval comes from the channel's
// crawl_frequency_mins, else the source's. Best-effort — resolution or
// Valkey errors are logged, never fail the task.
func intelRecordChannelCrawlOutcome(ctx context.Context, sourceID, channelID pgtype.UUID, changed bool) {
	if intelScheduler == nil || intelSourcesStore == nil {
		return
	}

	key := sourceID.String()
	base := int32(0)

	if channelID.Valid {
		key = channelID.String()

		if ch, err := intelSourcesStore.GetChannel(ctx, channelID); err == nil {
			base = ch.CrawlFrequencyMins
		}
	}

	if base <= 0 {
		if src, err := intelSourcesStore.Get(ctx, sourceID); err == nil {
			base = src.CrawlFrequencyMins
		}
	}

	if base <= 0 {
		return
	}

	if err := intelScheduler.RecordCrawlOutcome(ctx, key, base, changed); err != nil {
		slog.Warn("task:intel:detect_changes: record crawl outcome failed", "key", key, "changed", changed, "error", err)
	}
}

// HandleIntelExtract runs AI extraction over the raw document and enqueues
// dedup once a validated intel_record exists (Section 4, step 4).
// // If the extractor returns ErrIntelExtractionRetriesExhausted (malformed
// JSON on every attempt), the record is routed to REVIEW_REQUIRED status
// and the task chain stops — the task returns nil (success) so Asynq does
// not retry it and waste tokens. The record is visible in the review queue
// for human inspection (BUG-16 fix).
func HandleIntelExtract(ctx context.Context, t *asynq.Task) error {
	defer recoverPanic("TypeIntelExtract")
	slog.Info("task:intel:extract")

	if intelExtractor == nil || intelStores == nil || intelSourcesStore == nil {
		slog.Warn("task:intel:extract: dependencies not wired, skipping")
		return nil
	}

	var p intelExtractPayload
	if err := parsePayloadOrSkip(t, &p); err != nil {
		return err
	}

	rawDocID, err := scanUUID(p.RawDocID)
	if err != nil {
		return fmt.Errorf("task:intel:extract: raw_doc_id: %w", err)
	}
	// Load the raw document to get the source text (body) and source id.
	rawDoc, err := intelStores.GetIntelRawDocument(ctx, rawDocID)
	if err != nil {
		return fmt.Errorf("task:intel:extract: load raw doc: %w", err)
	}

	// Skip documents that cannot produce data: hard HTTP errors, soft-404
	// error pages served with 200, and JS-shell/blank pages with no visible
	// text. None of them contain an extractable entity — running the LLM on
	// them only produces all-null records that pollute the review queue.
	rawBody := string(rawDoc.Body)

	contentType := ""
	if rawDoc.ContentType != nil {
		contentType = *rawDoc.ContentType
	}

	if textprep.IsSoft404(rawBody, contentType, int(rawDoc.HttpStatus)) {
		slog.Warn("task:intel:extract: document is an error page, skipping extraction", "raw_doc_id", p.RawDocID, "url", rawDoc.Url, "http_status", rawDoc.HttpStatus)

		return nil
	}

	if !textprep.HasExtractableText(rawBody, contentType) {
		slog.Warn("task:intel:extract: document has no extractable text, skipping extraction", "raw_doc_id", p.RawDocID, "url", rawDoc.Url)

		return nil
	}

	// Reduce HTML to visible text before the prompt — raw markup (scripts,
	// styles, navigation boilerplate, hundreds of KB) both wastes tokens and
	// pushes weaker models toward all-null responses. Non-HTML bodies
	// (RSS/XML, JSON) pass through untouched for the rule-based extractors.
	sourceText := textprep.SourceText(rawBody, contentType, textprep.DefaultMaxSourceChars)

	// Load the source to resolve source_url and source_type for the extractor.
	src, err := intelSourcesStore.Get(ctx, rawDoc.SourceID)
	if err != nil {
		return fmt.Errorf("task:intel:extract: load source: %w", err)
	}

	// Run AI extraction over the raw document body. The extractor adapter
	// selects the schema by entityType and returns one or more marshalled
	// extractions + per-record metadata. Entity-type resolution is
	// channel-first when the raw doc was produced by a channel
	// (channel.entity_types → source.provider_config.entity_types →
	// category-derived type); resolveSourceEntityTypes covers the last two
	// legs for legacy documents with no channel stamped.
	entityTypes := resolveIntelEntityTypes(ctx, p.ChannelID, rawDoc, src)
	if len(entityTypes) == 0 {
		// Unknown / unsupported source category — route to review so an
		// admin can reclassify the source. No extraction attempted. The
		// raw category is stored on the record for the moderation surface.
		slog.Warn("task:intel:extract: unsupported source category, routing to review", "raw_doc_id", p.RawDocID, "category", src.Category)

		return intelCreateReviewStub(ctx, rawDoc.SourceID, rawDocID, src.Category,
			"unsupported_entity_type", "no entity type resolved for source category "+strconv.Quote(src.Category))
	}

	// Relevance gate (Task 10, extract path): the raw body is not itemized
	// pre-LLM, so gating runs post-extraction per returned record on its
	// title/summary/article_url fields. Channel context resolves
	// payload.channel_id → raw doc stamp → source default channel; with no
	// channel the record is treated as 'filtered' on category topics only.
	// nil when the gate is not wired.
	rel := intelRelevanceCallFor(ctx, p.ChannelID, rawDoc, src)

	// Hybrid-fallback suppression (intel-channels Phase 1): when the curate
	// pass routed this doc to extract because a record was missing required
	// fields, it also persisted the doc's well-formed items under curator
	// keys (feed GUID/link). Extract re-derives the whole doc under
	// extractor keys (sourceURL|application_url|hash) that never collide —
	// so the claimed item URLs ride the payload and matching results are
	// skipped before insert. Empty on every non-hybrid enqueue.
	skipItems := intelNormalizeItemURLSet(p.SkipItemURLs)

	var persisted int

	var retriesExhausted, curateOnly, noTemplate bool

	var lastEntityErr error

	// The extraction assist cap is per raw document, not per entity type.
	// Production adapters install a shared budget here; test/simple adapters
	// that do not implement the optional hook keep their per-pass behavior.
	if budgeted, ok := intelExtractor.(intelExtractionAssistBudgeter); ok {
		ctx = budgeted.WithExtractionAssistBudget(ctx)
	}

	for _, entityType := range entityTypes {
		// Curate-only entity types (article, event, dataset) have no LLM
		// prompt template — a dispatch here means a curate/hybrid channel
		// was misrouted to intel:extract. Skip the type instead of burning
		// an LLM call on a guaranteed failure; when every resolved type is
		// curate-only the doc routes to the review queue below.
		if schemas.IsCurateOnly(entityType) {
			slog.Warn("task:intel:extract: curate-only entity type reached extract, skipping", "raw_doc_id", p.RawDocID, "entity_type", entityType)

			curateOnly = true

			continue
		}

		// Schema-registered types without a prompt template can never
		// extract — buildPrompt's "no prompt template" error is
		// deterministic, so failing the task on it just burns asynq
		// retries. Skip to the review stub instead (no_prompt_template).
		if !intelExtractor.SupportsPrompt(entityType) {
			slog.Warn("task:intel:extract: no prompt template for entity type, skipping", "raw_doc_id", p.RawDocID, "entity_type", entityType)

			noTemplate = true
			lastEntityErr = fmt.Errorf("extractor: no prompt template for entity type %q", entityType)

			continue
		}

		var results []IntelExtractResult

		var extErr error

		// Deterministic extractor (provider_config.deterministic): maps the
		// raw body to extraction triples in Go — no LLM call, no token cost.
		// Once declared, it OWNS the extraction: a declared mapper that
		// fails propagates the error — silently falling through to the LLM
		// path would burn the tokens the source was configured to avoid.
		if detName := sources.DeterministicFromProviderConfig(src.ProviderConfig); detName != "" {
			results, extErr = intelDeterministicExtract(detName, entityType, sourceText)
		} else {
			results, extErr = intelExtractor.Extract(ctx, entityType, src.SourceUrl, src.SourceType, sourceText)
		}

		if errors.Is(extErr, errDeterministicUnsupported) {
			slog.Warn("task:intel:extract: deterministic extractor cannot handle entity type, skipping", "raw_doc_id", p.RawDocID, "entity_type", entityType)

			curateOnly = true

			continue
		}

		if extErr != nil {
			if errors.Is(extErr, ErrIntelExtractionRetriesExhausted) {
				// Per-type tolerance: a mixed source loses only this type's
				// pass — other types' records are still persisted.
				slog.Warn("task:intel:extract: retries exhausted for entity type", "raw_doc_id", p.RawDocID, "entity_type", entityType)

				retriesExhausted = true
				lastEntityErr = extErr

				continue
			}

			if errors.Is(extErr, schemas.ErrCurateOnlyEntityType) {
				// Defense-in-depth: the adapter refused a curate-only type
				// the worker-side guard missed.
				slog.Warn("task:intel:extract: adapter refused curate-only entity type", "raw_doc_id", p.RawDocID, "entity_type", entityType)

				curateOnly = true

				continue
			}

			return fmt.Errorf("task:intel:extract: %w", extErr)
		}

		n, perr := intelPersistExtractedRecords(ctx, rawDoc.SourceID, rawDocID, rawDoc.ChannelID, entityType, "", results, rel, skipItems)
		if perr != nil {
			return perr
		}

		persisted += n
	}

	if persisted == 0 {
		if retriesExhausted || curateOnly || noTemplate {
			slog.Warn("task:intel:extract: no extractable entity types, routing to review", "raw_doc_id", p.RawDocID, "retries_exhausted", retriesExhausted, "curate_only", curateOnly, "no_template", noTemplate)

			reason, detail := "curate_only_entity_type", "resolved entity types have no extraction path"
			if retriesExhausted {
				reason = "extraction_retries_exhausted"
			}

			if noTemplate {
				reason = "no_prompt_template"
			}

			if lastEntityErr != nil {
				detail = lastEntityErr.Error()
			}

			return intelCreateReviewStub(ctx, rawDoc.SourceID, rawDocID, entityTypes[0], reason, detail)
		}

		// Terminal non-failure: the extractor ran clean but yielded zero
		// records (empty listing page, or every result deduped on the
		// 23505 unique key / hybrid skip-set). Retrying the same body
		// cannot produce records — it would only burn an LLM call per
		// asynq retry — so report success. The next changed document gets
		// its own extraction pass.
		slog.Warn("task:intel:extract: extraction produced no records", "raw_doc_id", p.RawDocID)

		return nil
	}

	return nil
}

// resolveIntelEntityTypes applies the intel-channels Phase 1 entity-type
// precedence for an extracted document: channel.entity_types →
// source.provider_config.entity_types → category-derived type. The channel
// id comes from the extract payload first, then the raw doc's stamped
// channel_id; when neither resolves to a channel row the source-level
// resolution runs unchanged (legacy documents keep their behaviour).
func resolveIntelEntityTypes(ctx context.Context, payloadChannelID string, rawDoc gen.IntelRawDocument, src gen.IntelSource) []string {
	channelID, err := scanOptionalUUID(payloadChannelID)
	if err != nil || !channelID.Valid {
		channelID = rawDoc.ChannelID
	}

	if channelID.Valid && intelSourcesStore != nil {
		if ch, gerr := intelSourcesStore.GetChannel(ctx, channelID); gerr == nil {
			return resolveChannelEntityTypes(ch, src)
		}
		// Channel gone or unreadable — fall through to source resolution.
	}

	return resolveSourceEntityTypes(src)
}

// resolveChannelEntityTypes returns the extraction entity types for a
// channel: the channel's entity_types array first (each value must map to a
// registered extraction schema — unregistered values are dropped with a
// warning), otherwise the source-level resolution (provider_config override,
// then category). Backfilled channels carry entity_types='{}' and flow
// straight to the source fallback.
func resolveChannelEntityTypes(ch gen.IntelSourceChannel, src gen.IntelSource) []string {
	if len(ch.EntityTypes) > 0 {
		out := make([]string, 0, len(ch.EntityTypes))
		seen := make(map[string]struct{}, len(ch.EntityTypes))

		for _, et := range ch.EntityTypes {
			if et == "" {
				continue
			}

			if _, ok := schemas.ForEntityType(et); !ok {
				slog.Warn("task:intel:extract: channel entity type has no registered schema, skipping", "entity_type", et)
				continue
			}

			if _, dup := seen[et]; dup {
				continue
			}

			seen[et] = struct{}{}

			out = append(out, et)
		}

		if len(out) > 0 {
			return out
		}
	}

	return resolveSourceEntityTypes(src)
}

// resolveSourceEntityTypes returns the extraction entity types for a source:
// the provider_config.entity_types override when declared (each value must
// map to a registered extraction schema — unregistered values are dropped
// with a warning), otherwise the single type derived from the source's
// category. An empty result means the source has no extractable domain and
// the caller routes the document to the review queue.
func resolveSourceEntityTypes(src gen.IntelSource) []string {
	declared := sources.EntityTypesFromProviderConfig(src.ProviderConfig)
	if len(declared) > 0 {
		out := make([]string, 0, len(declared))
		seen := make(map[string]struct{}, len(declared))

		for _, et := range declared {
			if et == "" {
				continue
			}

			if _, ok := schemas.ForEntityType(et); !ok {
				slog.Warn("task:intel:extract: provider_config entity type has no registered schema, skipping", "entity_type", et)
				continue
			}

			if _, dup := seen[et]; dup {
				continue
			}

			seen[et] = struct{}{}

			out = append(out, et)
		}

		if len(out) > 0 {
			return out
		}
	}

	if et := schemas.CategoryToEntityType(src.Category); et != "" {
		return []string{et}
	}

	return nil
}

// intelPersistExtractedRecords persists one intel_record per extraction
// result and enqueues a dedup task for each. Returns the number of records
// created. A (source_id, external_key) unique-violation is skipped rather
// than failing the task — a multi-type extraction pass can legitimately
// re-derive a record that already exists under another entity type.
// // channelID is the raw doc's stamped channel (invalid for legacy
// documents); it rides the dedup payload so Task 9 can route the record
// through the channel's pipeline.
// // rel is the resolved relevance-gate context (Task 10, spec §4 — the
// extract pipeline gates post-extraction per record). An off_topic verdict
// keeps the row (status 'off_topic', external_key preserved for dedup) but
// skips the dedup enqueue; nil disables gating.
// // skipItems is the canonical item-URL set carried by the hybrid extract
// fallback — results matching a URL the doc's curate pass already
// persisted are skipped BEFORE insert, since extractor keys never collide
// with curator keys and would otherwise double-persist the same item.
// errDeterministicUnsupported marks a deterministic extractor that cannot
// handle the entity type — the extract loop skips the type like a
// curate-only dispatch rather than aborting the whole task (a mixed source
// keeps its other types).
var errDeterministicUnsupported = errors.New("intel: deterministic extractor does not handle entity type")

// intelDeterministicExtract runs a provider_config-declared deterministic
// extractor over the raw body, bypassing the LLM entirely. Returns
// errDeterministicUnsupported for name/type pairs it can't map, and a real
// error when the mapper itself fails.
func intelDeterministicExtract(name, entityType, body string) ([]IntelExtractResult, error) {
	if name != schemas.DeterministicExtractorHipolabs || entityType != schemas.EntityTypeUniversity {
		return nil, fmt.Errorf("%w: %q for entity %q", errDeterministicUnsupported, name, entityType)
	}

	exs, err := schemas.ExtractHipolabs(body)
	if err != nil {
		return nil, err
	}

	results := make([]IntelExtractResult, 0, len(exs))
	for _, ex := range exs {
		results = append(results, IntelExtractResult{RawExtraction: ex.Extracted, ConfidenceOverall: 1, ExternalKey: ex.ExternalKey})
	}

	return results, nil
}

// intelRecrawlRoute is the lifecycle decision for an existing
// (source_id, external_key) row. edgeTaskType empty means no automated edge
// should exist after the update (human-owned, terminal, or review-routed).
type intelRecrawlRoute struct {
	Skip             bool
	SkipReason       string
	Changed          bool
	Projected        bool
	TargetStatus     string
	EdgeTaskType     string
	ReviewTransition bool
}

// intelRecrawlOwnershipSkip returns the terminal/human ownership decision
// that must precede every automated re-crawl classification.
func intelRecrawlOwnershipSkip(existing gen.IntelRecord, entityType string) (intelRecrawlRoute, bool) {
	if existing.EntityType != entityType {
		return intelRecrawlRoute{Skip: true, SkipReason: "entity_type_mismatch"}, true
	}

	switch existing.Status {
	case intelStatusReviewRequired, intelStatusApproved:
		return intelRecrawlRoute{Skip: true, SkipReason: "human_owned"}, true
	case intelStatusRejected, intelStatusOffTopic:
		return intelRecrawlRoute{Skip: true, SkipReason: "terminal"}, true
	default:
		return intelRecrawlRoute{}, false
	}
}

// intelRecrawlReviewPressure reports whether the fresh or historical System
// One diagnostic envelope requires the updated payload to park in review.
func intelRecrawlReviewPressure(existingConfidence, newConfidence []byte, reviewRequired bool) bool {
	newAssessmentRequires, newAssessmentPresent := extractionAssistDiagnosticsReviewState(newConfidence)
	historicalRequires, _ := extractionAssistDiagnosticsReviewState(existingConfidence)
	unassessedHistoricalPressure := historicalRequires && !newAssessmentPresent

	return reviewRequired || newAssessmentRequires || unassessedHistoricalPressure
}

func intelProjectedRecrawlRoute(existing gen.IntelRecord, changed bool) intelRecrawlRoute {
	targetStatus := existing.Status
	if targetStatus == intelStatusStale {
		// Stale is a freshness-decay state of a published projection. A
		// successful same-key re-crawl verifies it back into the published
		// lifecycle before the idempotent promoter applies any field diff.
		targetStatus = intelStatusPublished
	}

	return intelRecrawlRoute{
		Changed:      changed,
		Projected:    true,
		TargetStatus: targetStatus,
		EdgeTaskType: TypeIntelPromote,
	}
}

func intelMachineRecrawlRoute(existing gen.IntelRecord, changed bool, inputStatus, firstEdge string) intelRecrawlRoute {
	if changed {
		return intelRecrawlRoute{
			Changed:      true,
			TargetStatus: inputStatus,
			EdgeTaskType: firstEdge,
		}
	}

	route := intelRecrawlRoute{
		TargetStatus: existing.Status,
	}

	switch existing.Status {
	case intelStatusExtracted:
		route.EdgeTaskType = TypeIntelDedup
	case intelStatusDeduped:
		route.EdgeTaskType = TypeIntelPublishGate
	case intelStatusAutoPublished:
		route.EdgeTaskType = TypeIntelPromote
	}

	return route
}

// intelClassifyExistingRecrawl applies the lifecycle contract in
// specs/2026-12-17-intel-pipeline-lifecycle-outbox.md. Human-owned and
// terminal rows are hard boundaries; projected rows re-enter promotion;
// machine-owned pre-projection rows either resume the edge appropriate to
// their current state or, when their payload changed, restart at the lane's
// first edge. An off-topic relevance decision terminally closes an
// unprojected machine row; it does not unpublish a row that already has a
// projection. A System One review decision takes precedence over both machine
// and projected automation for the updated payload.
func intelClassifyExistingRecrawl(ctx context.Context, store *stores.Store, existing gen.IntelRecord, newExtracted, newConfidence []byte, entityType, inputStatus, firstEdge string, reviewRequired bool) (intelRecrawlRoute, error) {
	if route, done := intelRecrawlOwnershipSkip(existing, entityType); done {
		return route, nil
	}

	changed := !pipeline.JSONEqual(existing.Extracted, newExtracted)

	projected, err := intelHasProjectionLink(ctx, store, existing.ID)
	if err != nil {
		return intelRecrawlRoute{}, err
	}

	// Legacy rows can predate the projection-link table. published/stale are
	// post-projection lifecycle states in practice, so treat them as projected
	// even when their marker row still needs repair.
	if existing.Status == intelStatusPublished || existing.Status == intelStatusStale {
		projected = true
	}

	// Relevance is terminal only before projection. There is no projection-
	// demotion lifecycle in this pass, so an already-projected row continues
	// through re-promotion even when the latest item verdict is off-topic.
	if inputStatus == intelStatusOffTopic && !projected {
		return intelRecrawlRoute{
			Changed:      changed,
			TargetStatus: intelStatusOffTopic,
		}, nil
	}

	// A historical assisted row whose diagnostic envelope required review must
	// never be repaired back into automation merely because a later extraction
	// pass did not repeat the assessment. Treat the persisted diagnostic as
	// continuing review pressure until either a human resolves it or a fresh
	// valid assessment explicitly passes the updated payload.
	if intelRecrawlReviewPressure(existing.Confidence, newConfidence, reviewRequired) {
		return intelRecrawlRoute{
			Changed:          changed,
			TargetStatus:     intelStatusReviewRequired,
			ReviewTransition: true,
		}, nil
	}

	if projected {
		return intelProjectedRecrawlRoute(existing, changed), nil
	}

	switch existing.Status {
	case intelStatusExtracted, intelStatusDeduped, intelStatusAutoPublished:
		return intelMachineRecrawlRoute(existing, changed, inputStatus, firstEdge), nil
	default:
		return intelRecrawlRoute{Skip: true, SkipReason: "unroutable_status"}, nil
	}
}

// intelApplyExistingRecrawl atomically refreshes an existing natural-key row
// and commits the lifecycle edge implied by its current state. The row is
// locked and re-classified inside the transaction so a concurrent human
// transition cannot be overwritten by a stale preflight decision.
func intelApplyExistingRecrawl(ctx context.Context, existing gen.IntelRecord, params gen.CreateIntelRecordParams, inputStatus, firstEdge, channelIDStr string, reviewRequired bool, reviewReason string) (intelRecrawlRoute, error) {
	var route intelRecrawlRoute

	err := intelStores.WithTx(ctx, func(tx *stores.Store) error {
		locked, err := tx.GetIntelRecordForUpdate(ctx, existing.ID)
		if err != nil {
			return err
		}

		route, err = intelClassifyExistingRecrawl(ctx, tx, locked, params.Extracted, params.Confidence, params.EntityType, inputStatus, firstEdge, reviewRequired)
		if err != nil {
			return err
		}

		if route.Skip {
			return nil
		}

		if err := tx.UpdateIntelRecordRecrawl(ctx, gen.UpdateIntelRecordRecrawlParams{
			ID:                locked.ID,
			RawDocumentID:     params.RawDocumentID,
			Extracted:         params.Extracted,
			Confidence:        params.Confidence,
			Evidence:          params.Evidence,
			ConfidenceOverall: params.ConfidenceOverall,
			Status:            route.TargetStatus,
		}); err != nil {
			return err
		}

		if route.ReviewTransition {
			if strings.TrimSpace(reviewReason) == "" {
				reviewReason = "unspecified"
			}

			note := "systemone extraction assessment re-crawl: " + reviewReason
			if err := tx.CreateIntelReviewLog(ctx, gen.CreateIntelReviewLogParams{
				IntelRecordID: locked.ID,
				ActorUserID:   pgtype.UUID{}, // machine-generated transition
				Action:        "route_to_review",
				FieldChanges:  []byte(`[]`),
				Note:          &note,
			}); err != nil {
				return err
			}
		}

		if route.EdgeTaskType == "" {
			return nil
		}

		generation := locked.PipelineGeneration
		if route.Changed {
			generation++
		}

		return intelPipelineOutboxRecordEdgeTx(ctx, tx, route.EdgeTaskType, locked.ID.String(), channelIDStr, "", generation)
	})
	if err != nil {
		return route, err
	}

	if route.EdgeTaskType != "" && !route.Skip {
		intelTriggerPipelineOutbox()
	}

	return route, nil
}

func intelPersistExtractedRecords(ctx context.Context, sourceID, rawDocID, channelID pgtype.UUID, entityType, platformStr string, results []IntelExtractResult, rel *intelRelevanceCall, skipItems map[string]struct{}) (int, error) {
	persisted := 0

	channelIDStr := ""
	if channelID.Valid {
		channelIDStr = channelID.String()
	}

	for i, result := range results {
		if len(skipItems) > 0 {
			if u := intelNormalizeItemURL(intelItemFromExtraction(result.RawExtraction).URL); u != "" {
				if _, dup := skipItems[u]; dup {
					slog.Info("task:intel:extract: item already claimed by curate pass, skipping", "source_id", sourceID.String(), "external_key", result.ExternalKey, "url", u, "entity_type", entityType)
					continue
				}
			}
		}

		// An extraction where every field is null carries no data — the
		// document contained nothing for this entity type (index page,
		// navigation-only content, or a model that returned the schema
		// skeleton). Persisting it only floods the review queue with empty
		// records a reviewer cannot repair.
		if !schemas.HasExtractedValues(result.RawExtraction) {
			slog.Info("task:intel:extract: extraction returned no field values, skipping", "source_id", sourceID.String(), "external_key", result.ExternalKey, "entity_type", entityType)

			continue
		}

		confidence := result.Confidence
		if len(confidence) == 0 {
			confidence = []byte(`{}`)
		}

		evidence := result.Evidence
		if len(evidence) == 0 {
			evidence = []byte(`{}`)
		}

		// Extraction-assist review routing is atomic with record insertion.
		// Evaluate only the review decision here; topicality is evaluated after
		// the duplicate preflight below so retrying an already-claimed item does
		// not spend another classifier call.
		assistReviewReason := ""

		if result.RequiresReview {
			assistReviewReason = result.ReviewReason
			if assistReviewReason == "" {
				assistReviewReason = "unspecified"
			}
		}

		createParams := gen.CreateIntelRecordParams{
			SourceID:          sourceID,
			RawDocumentID:     rawDocID,
			EntityType:        entityType,
			ExternalKey:       result.ExternalKey,
			Extracted:         result.RawExtraction,
			Confidence:        confidence,
			Evidence:          evidence,
			ConfidenceOverall: result.ConfidenceOverall,
			GeoSpaceIds:       []pgtype.UUID{},
		}

		// Assisted rows stop before the dedup task, so the dedup task's normal
		// cross-source conflict branch never runs for them. Detect the same
		// condition before either insert or same-key update and persist it as
		// reviewer-visible diagnostic pressure. This is deliberately a warning
		// only: approval remains the human override, and a lookup failure must
		// not turn the optional review path into an extraction outage.
		if result.RequiresReview && intelDedupService != nil {
			crossResult, crossErr := intelDedupService.CheckAcrossSources(ctx, sourceID, result.ExternalKey)
			if crossErr != nil {
				slog.Warn("task:intel:extract: assisted cross-source conflict check failed", "source_id", sourceID.String(), "external_key", result.ExternalKey, "error", crossErr)
			} else if crossResult == dedup.CheckResultConflict {
				assistReviewReason = appendIntelReviewReason(assistReviewReason, "cross_source_conflict")
				confidence = intelConfidenceWithCrossSourceConflict(confidence)
				createParams.Confidence = confidence

				slog.Info("task:intel:extract: assisted record has cross-source conflict", "source_id", sourceID.String(), "external_key", result.ExternalKey)
			}
		}

		// Duplicate preflight: the natural key identifies the upstream object,
		// so a re-crawl updates the existing row instead of inserting a second
		// one. The lifecycle classifier decides whether that means restarting
		// dedup, resuming the current edge, re-promoting a projection, parking
		// for System One review, or leaving a human/terminal row untouched.
		existing, lookupErr := intelStores.GetIntelRecordByExternalKey(ctx, gen.GetIntelRecordByExternalKeyParams{
			SourceID:    sourceID,
			ExternalKey: result.ExternalKey,
		})
		if lookupErr != nil && !errors.Is(lookupErr, pgx.ErrNoRows) {
			return persisted, fmt.Errorf("task:intel:extract: check existing record %d: %w", i, lookupErr)
		}

		// Relevance can change the lifecycle decision only for a new row or an
		// unprojected machine-owned row. Human-owned, terminal, and projected
		// rows ignore the verdict by contract, so do not spend a classifier
		// call on them. The locked classifier rechecks projection ownership in
		// the update transaction; this precheck is purely a cost guard.
		evaluateRelevance := errors.Is(lookupErr, pgx.ErrNoRows)

		if lookupErr == nil {
			switch existing.Status {
			case intelStatusExtracted, intelStatusDeduped, intelStatusAutoPublished:
				projected, projectionErr := intelHasProjectionLink(ctx, intelStores, existing.ID)
				if projectionErr != nil {
					return persisted, fmt.Errorf("task:intel:extract: check projection link %d: %w", i, projectionErr)
				}

				evaluateRelevance = !projected
			}
		}

		offTopic := false

		if evaluateRelevance && rel != nil {
			offTopic = rel.verdict(ctx, intelItemFromExtraction(result.RawExtraction), "task:intel:extract") == relevance.VerdictOffTopic
		}

		inputStatus := intelStatusExtracted
		firstEdge := TypeIntelDedup

		if offTopic {
			inputStatus = intelStatusOffTopic
			firstEdge = ""
		}

		if lookupErr == nil {
			route, updateErr := intelApplyExistingRecrawl(ctx, existing, createParams, inputStatus, firstEdge, channelIDStr, result.RequiresReview, assistReviewReason)
			if updateErr != nil {
				return persisted, fmt.Errorf("task:intel:extract: update existing record %d: %w", i, updateErr)
			}

			// The extractor did produce a usable upstream item, even when its
			// lifecycle owner caused the update to be skipped. Count it as
			// handled so a mixed-type pass does not mistake "all items were
			// re-crawls" for "extraction yielded nothing".
			persisted++

			if route.Skip {
				slog.Info("task:intel:extract: existing record left unchanged", "source_id", sourceID.String(), "external_key", result.ExternalKey, "entity_type", entityType, "reason", route.SkipReason)
			} else {
				slog.Info("task:intel:extract: existing record re-crawl applied", "record_id", existing.ID.String(), "source_id", sourceID.String(), "external_key", result.ExternalKey, "entity_type", entityType, "changed", route.Changed, "projected", route.Projected, "status", route.TargetStatus, "edge", route.EdgeTaskType)
			}

			continue
		}

		var record gen.IntelRecord

		var err error
		if result.RequiresReview {
			record, err = intelCreateExtractionAssistRecord(ctx, createParams, offTopic, assistReviewReason)
		} else {
			record, err = intelCreateExtractionRecord(ctx, createParams, offTopic, channelIDStr)
		}
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				// A concurrent extraction raced the preflight. The unique natural
				// key still identifies the upstream object, so apply the same
				// locked re-crawl lifecycle update to the winning row.
				existing, lookupErr := intelStores.GetIntelRecordByExternalKey(ctx, gen.GetIntelRecordByExternalKeyParams{
					SourceID:    sourceID,
					ExternalKey: result.ExternalKey,
				})
				if lookupErr != nil {
					return persisted, fmt.Errorf("task:intel:extract: load raced duplicate record %d: %w", i, lookupErr)
				}

				if _, updateErr := intelApplyExistingRecrawl(ctx, existing, createParams, inputStatus, firstEdge, channelIDStr, result.RequiresReview, assistReviewReason); updateErr != nil {
					return persisted, fmt.Errorf("task:intel:extract: update raced duplicate record %d: %w", i, updateErr)
				}

				persisted++

				slog.Info("task:intel:extract: raced duplicate re-crawl applied", "source_id", sourceID.String(), "external_key", result.ExternalKey, "entity_type", entityType)
				continue
			}

			return persisted, fmt.Errorf("task:intel:extract: create record %d: %w", i, err)
		}

		persisted++

		if offTopic {
			slog.Info("task:intel:extract: record off-topic", "record_id", record.ID.String(), "index", i, "entity_type", entityType, "external_key", result.ExternalKey)

			continue
		}

		// System One extraction assist (ADR-145): decisive evidence/enum
		// contradictions park the row in review_required before dedup. The
		// transition and audit entry committed with the insert transaction;
		// reaching this branch means the row remained a topical candidate.
		if result.RequiresReview {
			slog.Info("task:intel:extract: extraction assist routed record to review", "record_id", record.ID.String(), "index", i, "entity_type", entityType, "external_key", result.ExternalKey, "reason", assistReviewReason)

			continue
		}

		slog.Info("task:intel:extract: extracted", "record_id", record.ID.String(), "index", i, "entity_type", entityType, "confidence", result.ConfidenceOverall)

	}

	return persisted, nil
}

func appendIntelReviewReason(existing, addition string) string {
	addition = strings.TrimSpace(addition)
	if addition == "" {
		return existing
	}

	parts := make([]string, 0, 4)

	for _, part := range strings.Split(existing, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}

		if part == addition {
			return existing
		}

		parts = append(parts, part)
	}

	parts = append(parts, addition)

	return strings.Join(parts, ",")
}

// intelConfidenceWithCrossSourceConflict annotates the machine diagnostic
// envelope without touching extraction values. It is intentionally tolerant:
// malformed or non-SystemOne confidence JSON is left unchanged because the
// review queue must never lose the original extractor metadata.
func intelConfidenceWithCrossSourceConflict(confidence []byte) []byte {
	var payload map[string]any
	if err := json.Unmarshal(confidence, &payload); err != nil || payload == nil {
		return confidence
	}

	if payload["schema"] != "intel.systemone_extraction_assist/v1" {
		return confidence
	}

	payload["cross_source_conflict"] = true
	// Cross-source conflict is decisive review pressure even when the typed
	// assessment otherwise passed: the envelope must agree with the row's
	// review_required routing instead of displaying "no review required".
	payload["requires_review"] = true

	reasons := make([]string, 0, 4)

	if raw, ok := payload["review_reasons"].([]any); ok {
		for _, value := range raw {
			if reason, ok := value.(string); ok && reason != "" {
				reasons = append(reasons, reason)
			}
		}
	}

	found := false

	for _, reason := range reasons {
		if reason == "cross_source_conflict" {
			found = true
			break
		}
	}

	if !found {
		reasons = append(reasons, "cross_source_conflict")
	}

	payload["review_reasons"] = reasons

	out, err := json.Marshal(payload)
	if err != nil {
		return confidence
	}

	return out
}

// intelCreateExtractionRecord atomically inserts an ordinary extraction row
// and, when relevance has already judged it off-topic, its terminal status.
// Without the transaction a crash between insert and UpdateIntelRecordStatus
// could leave a known off-topic row visible as extracted for a retry to
// misinterpret as a lost dedup enqueue.
func intelCreateExtractionRecord(ctx context.Context, params gen.CreateIntelRecordParams, offTopic bool, channelIDStr string) (gen.IntelRecord, error) {
	var record gen.IntelRecord

	err := intelStores.WithTx(ctx, func(tx *stores.Store) error {
		created, err := tx.CreateIntelRecord(ctx, params)
		if err != nil {
			return err
		}

		record = created

		if offTopic {
			return tx.UpdateIntelRecordStatus(ctx, gen.UpdateIntelRecordStatusParams{
				ID:     record.ID,
				Status: intelStatusOffTopic,
			})
		}

		// The record and its first downstream edge commit together. The relay
		// performs the actual Asynq enqueue after commit, so a crash or queue
		// outage cannot strand this row in extracted state.
		return intelPipelineOutboxRecordEdgeTx(ctx, tx, TypeIntelDedup, record.ID.String(), channelIDStr, "", record.PipelineGeneration)
	})
	if err != nil {
		return gen.IntelRecord{}, err
	}

	if !offTopic {
		intelTriggerPipelineOutbox()
	}

	return record, nil
}

// extractionAssistDiagnosticsReviewState parses the extraction-assist
// diagnostic envelope. present=false means the payload is absent, malformed,
// or belongs to another schema and therefore is not a fresh assessment. A
// valid envelope missing requires_review is conservatively treated as
// review-required.
func extractionAssistDiagnosticsReviewState(confidence []byte) (requiresReview, present bool) {
	var envelope struct {
		Schema         string `json:"schema"`
		RequiresReview *bool  `json:"requires_review"`
	}

	if json.Unmarshal(confidence, &envelope) != nil || envelope.Schema != "intel.systemone_extraction_assist/v1" {
		return false, false
	}

	return envelope.RequiresReview == nil || *envelope.RequiresReview, true
}

func extractionAssistDiagnosticsRequireReview(confidence []byte) bool {
	requiresReview, _ := extractionAssistDiagnosticsReviewState(confidence)
	return requiresReview
}

// intelCreateExtractionAssistRecord atomically inserts an assisted record
// and its terminal pre-dedup routing. Off-topic rows commit directly as
// off_topic; topical review candidates commit as review_required with the
// machine-generated audit entry. Keeping all three writes in one transaction
// means an asynq retry can never find a machine-owned row stranded in the
// intermediate extracted state.
func intelCreateExtractionAssistRecord(ctx context.Context, params gen.CreateIntelRecordParams, offTopic bool, reason string) (gen.IntelRecord, error) {
	var record gen.IntelRecord

	err := intelStores.WithTx(ctx, func(tx *stores.Store) error {
		created, err := tx.CreateIntelRecord(ctx, params)
		if err != nil {
			return err
		}

		record = created

		if offTopic {
			return tx.UpdateIntelRecordStatus(ctx, gen.UpdateIntelRecordStatusParams{
				ID:     record.ID,
				Status: intelStatusOffTopic,
			})
		}

		return intelRouteExtractionAssistReviewTx(ctx, tx, record.ID, reason)
	})
	if err != nil {
		return gen.IntelRecord{}, err
	}

	return record, nil
}

// intelRouteExtractionAssistReviewTx parks a newly inserted record in
// review_required and writes the machine-generated audit entry in the caller's
// transaction. A missed transition is impossible for the just-inserted row in
// normal operation; treat it as an invariant violation and roll back rather
// than commit a machine-owned row stranded in extracted state.
func intelRouteExtractionAssistReviewTx(ctx context.Context, tx *stores.Store, recordID pgtype.UUID, reason string) error {
	note := "systemone extraction assessment: " + reason

	transitioned, err := tx.TransitionIntelRecordStatus(ctx, recordID, intelStatusExtracted, intelStatusReviewRequired)
	if err != nil {
		return err
	}

	if !transitioned {
		return fmt.Errorf("task:intel:extract: extraction assist review transition missed new record %s", recordID.String())
	}

	return tx.CreateIntelReviewLog(ctx, gen.CreateIntelReviewLogParams{
		IntelRecordID: recordID,
		ActorUserID:   pgtype.UUID{}, // NULL denotes a system-generated entry; see migration 000747.
		Action:        "route_to_review",
		FieldChanges:  []byte(`[]`),
		Note:          &note,
	})
}

// intelCreateReviewStub creates a stub intel_record in review_required when
// extraction retries are exhausted so the moderation queue surfaces it. When
// a record already exists for the (source_id, external_key) pair — e.g. from
// a prior failed extraction — the task is a no-op rather than a failure.
//
// reason/detail ride the record's evidence blob ({stub_reason, detail}) so the
// moderation surface can show WHY the stub exists — a provider outage and a
// deterministic-parse failure look identical without it (audit BUG-002).
func intelCreateReviewStub(ctx context.Context, sourceID, rawDocID pgtype.UUID, entityType, reason, detail string) error {
	evidence, _ := json.Marshal(map[string]string{
		"stub_reason": reason,
		"detail":      detail,
	})

	params := gen.CreateIntelRecordParams{
		SourceID:          sourceID,
		RawDocumentID:     rawDocID,
		EntityType:        entityType,
		ExternalKey:       "raw:" + rawDocID.String(),
		Extracted:         []byte(`{}`),
		Confidence:        []byte(`{}`),
		Evidence:          evidence,
		ConfidenceOverall: 0,
		GeoSpaceIds:       []pgtype.UUID{},
	}

	// Insert and review transition are one transaction. The previous two-write
	// sequence had a crash window that could leave an invisible extracted stub
	// with no downstream edge and no review-queue membership.
	cErr := intelStores.WithTx(ctx, func(tx *stores.Store) error {
		record, err := tx.CreateIntelRecord(ctx, params)
		if err != nil {
			return err
		}

		return tx.UpdateIntelRecordStatus(ctx, gen.UpdateIntelRecordStatusParams{
			ID:     record.ID,
			Status: intelStatusReviewRequired,
		})
	})
	if cErr != nil {
		var pgErr *pgconn.PgError
		if !errors.As(cErr, &pgErr) || pgErr.Code != "23505" {
			return fmt.Errorf("task:intel:extract: create review stub: %w", cErr)
		}

		// Unique-violation — a record already exists for this source +
		// external_key. If it is still an empty extracted stub, it is exactly
		// the pre-transaction crash/recovery shape and can safely resume its
		// review transition. Do not touch a non-empty row: external extraction
		// may already have repaired it into an extracted machine record.
		existing, lookupErr := intelStores.GetIntelRecordByExternalKey(ctx, gen.GetIntelRecordByExternalKeyParams{
			SourceID:    sourceID,
			ExternalKey: params.ExternalKey,
		})
		if lookupErr != nil {
			return fmt.Errorf("task:intel:extract: load existing review stub: %w", lookupErr)
		}

		if existing.Status == intelStatusExtracted && pipeline.JSONEqual(existing.Extracted, params.Extracted) {
			moved, transitionErr := intelStores.TransitionIntelRecordStatus(ctx, existing.ID, intelStatusExtracted, intelStatusReviewRequired)
			if transitionErr != nil {
				return fmt.Errorf("task:intel:extract: recover review stub status: %w", transitionErr)
			}

			if moved {
				slog.Warn("task:intel:extract: recovered stranded review stub", "raw_doc_id", rawDocID.String(), "record_id", existing.ID.String())
			}
		}

		return nil
	}

	return nil // do NOT retry — record is in the review queue
}

// ---------------------------------------------------------------------------
// intel:curate_channel (intel-channels Phase 1)
// ---------------------------------------------------------------------------

// intelShouldEvaluateCurateRelevance applies the same ownership-first cost
// guard used by extraction re-crawls. Relevance cannot affect human-owned,
// terminal, or already-projected rows, so the classifier is not invoked for
// them. New rows and unprojected machine rows still require the verdict.
func intelShouldEvaluateCurateRelevance(ctx context.Context, sourceID pgtype.UUID, externalKey, entityType string) (bool, error) {
	if externalKey == "" {
		return true, nil
	}

	existing, err := intelStores.GetIntelRecordByExternalKey(ctx, gen.GetIntelRecordByExternalKeyParams{
		SourceID:    sourceID,
		ExternalKey: externalKey,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}

	if err != nil {
		return false, err
	}

	if existing.EntityType != entityType {
		return false, nil
	}

	switch existing.Status {
	case intelStatusExtracted, intelStatusDeduped, intelStatusAutoPublished:
		projected, err := intelHasProjectionLink(ctx, intelStores, existing.ID)
		if err != nil {
			return false, err
		}

		return !projected, nil
	default:
		return false, nil
	}
}

// HandleIntelCurateChannel runs the deterministic curator for a channel's
// raw document: the curator registry dispatches on channel.crawl_method
// (rss → feed items, jsonld → ld+json nodes, ical → VEVENTs, tabular →
// rows) and each produced record is persisted as an intel_record with the
// curator's stable external_key, then routed onward — trusted sources
// (trust_level <= intel.curate.auto_publish_trust_max, default 2) go
// straight to intel:promote as 'auto_published', everything else to
// intel:dedup.
// // Crawl methods with no curator (sitemap, git, api, static, …) fall back
// to intel:extract so a curate/hybrid pipeline never dead-ends. Each
// curated record runs the Task 10 relevance gate (intelRelevanceGate) on
// its title/summary/url before persistence — off_topic records are kept
// as 'off_topic' intel_records rows for audit + re-crawl dedup; a nil
// gate passes everything.
func HandleIntelCurateChannel(ctx context.Context, t *asynq.Task) error {
	defer recoverPanic("TypeIntelCurateChannel")
	slog.Info("task:intel:curate_channel")

	if intelStores == nil || intelSourcesStore == nil {
		slog.Warn("task:intel:curate_channel: dependencies not wired, skipping")
		return nil
	}

	var p intelCurateChannelPayload
	if err := parsePayloadOrSkip(t, &p); err != nil {
		return err
	}

	rawDocID, err := scanUUID(p.RawDocID)
	if err != nil {
		return fmt.Errorf("task:intel:curate_channel: raw_doc_id: %w", err)
	}

	rawDoc, err := intelStores.GetIntelRawDocument(ctx, rawDocID)
	if err != nil {
		return fmt.Errorf("task:intel:curate_channel: load raw doc: %w", err)
	}

	// The raw doc's stamped source/channel are authoritative — payload
	// fields are advisory. channel_id falls back to the raw doc's stamp,
	// then to the source's default channel for legacy enqueues.
	channelID, err := scanOptionalUUID(p.ChannelID)
	if err != nil {
		return fmt.Errorf("task:intel:curate_channel: channel_id: %w", err)
	}

	if !channelID.Valid {
		channelID = rawDoc.ChannelID
	}

	ch, chResolved := resolveIntelPipelineChannel(ctx, rawDoc.SourceID, channelID)
	if !chResolved {
		// No channel exists to route by — treat the doc like a legacy
		// source-level fetch and send it through the extract pipeline.
		slog.Info("task:intel:curate_channel: no channel resolved, falling back to extract", "raw_doc_id", p.RawDocID)

		if err := intelEnqueueExtractFallback(p.RawDocID, p.ChannelID, nil); err != nil {
			return fmt.Errorf("task:intel:curate_channel: enqueue extract fallback: %w", err)
		}

		return nil
	}

	src, err := intelSourcesStore.Get(ctx, rawDoc.SourceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Info("task:intel:curate_channel: source no longer exists, skipping", "source_id", rawDoc.SourceID.String())
			return nil
		}

		return fmt.Errorf("task:intel:curate_channel: load source: %w", err)
	}

	if intelCurator == nil {
		// Curator port not wired (dev/test) — degrade to the extract path
		// rather than dropping the document.
		slog.Warn("task:intel:curate_channel: curator not wired, falling back to extract", "channel_id", ch.ID.String())

		if err := intelEnqueueExtractFallback(p.RawDocID, ch.ID.String(), nil); err != nil {
			return fmt.Errorf("task:intel:curate_channel: enqueue extract fallback: %w", err)
		}

		return nil
	}

	contentType := ""
	if rawDoc.ContentType != nil {
		contentType = *rawDoc.ContentType
	}

	// Manifest-channel derived children are fetched via the static adapter
	// (intelFetchChannel's default URLOverride path), but the curator
	// registry dispatches on the channel's crawl_method — 'sitemap',
	// 'wayback', and 'spider' have no curator. Re-dispatch on the effective
	// fetch method so StaticHTML picks up embedded ld+json (JobPosting,
	// Article, …) deterministically instead of burning the extract
	// fallback. Nested-manifest children never reach this handler —
	// detect_changes returns before pipeline dispatch for manifest docs.
	curateCh := ch
	if rawDoc.ParentDocumentID.Valid && intelManifestMethod(ch.CrawlMethod) {
		curateCh.CrawlMethod = string(sources.CrawlMethodStatic)
		// The channel's entry_url is the manifest URL — derived docs must
		// key off the page actually fetched, or every child page without
		// its own canonical/article_url would share one external_key and
		// dedup into a single record.
		curateCh.EntryUrl = rawDoc.Url
	}

	records, err := intelCurator.Curate(ctx, rawDoc.Body, contentType, curateCh)
	if err != nil {
		if errors.Is(err, ErrIntelNoCurator) {
			// A manifest doc's body is a url<TAB>stamp list —
			// change-detection signal only (derived fetches carry the
			// content), so there is nothing for extract to parse. The
			// content-type marker is authoritative — the check holds even
			// if the channel row was repurposed. Derived docs still reach
			// extract — they hold real page content. Other curator-less
			// methods (api, static, git, …) carry real page content too
			// and fall through to the extract pipeline.
			if intelIsManifestDoc(rawDoc) {
				slog.Info("task:intel:curate_channel: manifest body, skipping extract fallback", "channel_id", ch.ID.String())
				return nil
			}

			slog.Info("task:intel:curate_channel: no curator for method, falling back to extract", "channel_id", ch.ID.String(), "crawl_method", ch.CrawlMethod)

			if err := intelEnqueueExtractFallback(p.RawDocID, ch.ID.String(), nil); err != nil {
				return fmt.Errorf("task:intel:curate_channel: enqueue extract fallback: %w", err)
			}

			return nil
		}

		// A parse failure on a deterministic document will not heal on
		// retry — park the doc in the review queue instead of burning
		// retries.
		slog.Warn("task:intel:curate_channel: curator failed, routing to review", "channel_id", ch.ID.String(), "crawl_method", ch.CrawlMethod, "error", err)

		return intelCreateReviewStub(ctx, rawDoc.SourceID, rawDocID, intelCurateDefaultEntityType(ch, src),
			"curate_parse_failure", err.Error())
	}

	if len(records) == 0 {
		slog.Info("task:intel:curate_channel: curator produced no records", "channel_id", ch.ID.String())
		return nil
	}

	defaultEntityType := intelCurateDefaultEntityType(ch, src)
	hybrid := ch.Pipeline == string(sources.PipelineHybrid)

	channelIDStr := ch.ID.String()

	// Relevance gate (Task 10): resolve the category-map topic vocabulary
	// once per task when the gate is wired; each curated record is then
	// evaluated on its title/summary/url before persistence. off_topic
	// records are persisted with status 'off_topic' (external_key kept for
	// re-crawl dedup) and never reach dedup/publish_gate.
	var rel *intelRelevanceCall
	if intelRelevanceGate != nil {
		rel = &intelRelevanceCall{ch: ch, mapTopics: intelRelevanceMapTopics(ctx, ch, src)}
	}

	var persisted, gated, skipped int

	extractEnqueued := false

	// claimedURLs tracks the canonical item URL of every record this pass
	// persisted (or found already persisted — a 23505 re-crawl). The
	// hybrid extract fallback re-derives the WHOLE doc under extractor
	// keys that never collide with curator keys, so the extract persist
	// loop suppresses these URLs — otherwise each already-curated item
	// would double-persist under a second external_key.
	var claimedURLs []string

	for _, rec := range records {
		entityType := rec.EntityType
		if entityType == "" {
			entityType = defaultEntityType
		}

		if entityType == "" {
			slog.Warn("task:intel:curate_channel: record has no resolvable entity type, skipping", "channel_id", channelIDStr, "external_key", rec.ExternalKey)

			skipped++

			continue
		}

		item := intelItemFromExtraction(rec.RawExtraction)
		claimItem := func() {
			if u := intelNormalizeItemURL(item.URL); u != "" {
				claimedURLs = append(claimedURLs, u)
			}
		}

		// Relevance gate — an off_topic verdict persists the row as
		// 'off_topic' (auditable + dedupes on re-crawl) and skips the
		// downstream chain entirely. Existing-row ownership is checked first:
		// human, terminal, and projected rows do not pay for a verdict that
		// cannot change their lifecycle decision.
		evaluateRelevance, relevanceErr := intelShouldEvaluateCurateRelevance(ctx, rawDoc.SourceID, rec.ExternalKey, entityType)
		if relevanceErr != nil {
			return fmt.Errorf("task:intel:curate_channel: check existing record lifecycle: %w", relevanceErr)
		}

		if rel != nil && evaluateRelevance && rel.verdict(ctx, item, "task:intel:curate_channel") == relevance.VerdictOffTopic {
			gated++

			outcome, perr := intelPersistOffTopicRecord(ctx, rawDoc, ch, rec, entityType, "task:intel:curate_channel")
			if perr != nil {
				return fmt.Errorf("task:intel:curate_channel: persist off-topic record: %w", perr)
			}

			if outcome != intelPersistFailed {
				claimItem()
			}

			continue
		}

		// Hybrid pipeline: a curated record missing required schema fields
		// can't stand on the deterministic fields alone. Extractable
		// entity types route the whole doc to intel:extract (once — the
		// task is per-document); curate-only types can never be
		// LLM-extracted, so they park in review_required.
		if hybrid && intelMissingRequiredFields(rec.RawExtraction, entityType) {
			if schemas.IsCurateOnly(entityType) {
				_, outcome, perr := intelInsertCuratedReviewRecord(ctx, rawDoc, ch, rec, entityType)
				if perr != nil {
					return fmt.Errorf("task:intel:curate_channel: persist curate-only review record: %w", perr)
				}

				if outcome != intelPersistInserted {
					// An already-existing row still claims the item for
					// the extract fallback's skip set.
					if outcome == intelPersistExists {
						claimItem()
					}

					skipped++

					continue
				}

				persisted++

				claimItem()

				continue
			}

			if !extractEnqueued {
				slog.Info("task:intel:curate_channel: hybrid record missing required fields, routing doc to extract", "raw_doc_id", p.RawDocID, "entity_type", entityType, "external_key", rec.ExternalKey)

				extractEnqueued = true
			}

			continue
		}

		// Trust gate (Task 11): sources at or below
		// intel.curate.auto_publish_trust_max (default 2) skip
		// dedup+publish_gate and promote directly as 'auto_published' —
		// UNLESS the record's entity type is high-stakes: ADR-088 makes the
		// immigration/financial/grants/health review gate unconditional, so
		// those records always take the dedup → publish_gate path where
		// services.Classify routes them to review regardless of trust.
		initialStatus := intelStatusExtracted
		firstEdge := TypeIntelDedup

		if intelCurateShouldAutoPublish(ctx, src, entityType) {
			initialStatus = intelStatusAutoPublished
			firstEdge = TypeIntelPromote
		}

		_, outcome, perr := intelUpsertTopicalCuratedRecord(ctx, rawDoc, ch, rec, entityType, initialStatus, firstEdge, channelIDStr)
		if perr != nil {
			return fmt.Errorf("task:intel:curate_channel: persist curated record: %w", perr)
		}

		if outcome != intelPersistInserted {
			if outcome == intelPersistExists {
				claimItem()
			}

			skipped++

			continue
		}

		persisted++

		claimItem()
	}

	// Deferred hybrid enqueue — the payload must carry the COMPLETE
	// claimed-item URL set, so it fires only after every record has been
	// evaluated.
	if extractEnqueued {
		if err := intelEnqueueExtractFallback(p.RawDocID, channelIDStr, claimedURLs); err != nil {
			return fmt.Errorf("task:intel:curate_channel: enqueue hybrid extract fallback: %w", err)
		}
	}

	slog.Info("task:intel:curate_channel: done", "channel_id", channelIDStr, "raw_doc_id", p.RawDocID, "records", len(records), "persisted", persisted, "gated", gated, "skipped", skipped, "extract_fallback", extractEnqueued)

	return nil
}

// intelEnqueueExtractFallback enqueues an intel:extract task for the raw
// doc — the shared fallback when a curate-routed document has no usable
// curator path. skipItemURLs lists the canonical item URLs the curate pass
// already persisted for the doc (hybrid missing-fields routing only —
// nil everywhere else); the extract persist loop suppresses those items
// so they do not double-persist under extractor-derived external keys.
func intelEnqueueExtractFallback(rawDocID, channelID string, skipItemURLs []string) error {
	payload := marshalPayload(intelExtractPayload{
		Version:      intelPayloadVersion,
		RawDocID:     rawDocID,
		ChannelID:    channelID,
		SkipItemURLs: skipItemURLs,
	})
	if payload == nil {
		return errors.New("marshal extract fallback payload")
	}

	// This is a pipeline edge, not telemetry. Returning enqueue failure makes
	// the curate task retry; persisted rows are idempotently re-crawl-updated
	// on that retry instead of being stranded without the extract pass.
	return enqueueIntelE(TypeIntelExtract, payload)
}

// intelCurateDefaultEntityType resolves the record entity type when a
// curator record carries no per-item override: the channel's first declared
// entity_type, then the full channel-first resolution (provider_config →
// category). "" means nothing is resolvable and the record is skipped.
func intelCurateDefaultEntityType(ch gen.IntelSourceChannel, src gen.IntelSource) string {
	for _, et := range ch.EntityTypes {
		if et != "" {
			return et
		}
	}

	if types := resolveChannelEntityTypes(ch, src); len(types) > 0 {
		return types[0]
	}

	return ""
}

// intelMissingRequiredFields reports whether the marshalled extraction is
// missing any field the entity schema declares Required — the hybrid
// pipeline's "route to extract" trigger. An unregistered entity type or a
// malformed payload cannot be checked and reports false (the record stands
// as curated).
func intelMissingRequiredFields(rawExtraction []byte, entityType string) bool {
	schema, ok := schemas.ForEntityType(entityType)
	if !ok {
		return false
	}

	var fields map[string]struct {
		Value any `json:"value"`
	}

	if err := json.Unmarshal(rawExtraction, &fields); err != nil {
		return false
	}

	for _, f := range schema.Fields {
		if !f.Required {
			continue
		}

		fe, ok := fields[f.Name]
		if !ok || fe.Value == nil {
			return true
		}

		if s, ok := fe.Value.(string); ok && strings.TrimSpace(s) == "" {
			return true
		}
	}

	return false
}

// intelPersistOutcome reports how intelPersistCuratedRecord resolved an
// insert. The distinction matters for the hybrid extract fallback's
// claimed-item suppression: inserted and exists both mean a row covers
// the item (claim it), while failed means nothing was persisted (the
// extract pass may still recover it).
type intelPersistOutcome int

const (
	intelPersistFailed   intelPersistOutcome = iota // insert error — no row exists
	intelPersistInserted                            // new row created
	intelPersistExists                              // 23505 — a prior crawl's row already claims the key
)

// intelCuratedCreateParams builds the common intel_record insert payload for
// one curated record. The boolean is false when the extraction carries no
// field values and must not be persisted at all.
func intelCuratedCreateParams(rawDoc gen.IntelRawDocument, ch gen.IntelSourceChannel, rec IntelCuratedRecord, entityType string) (gen.CreateIntelRecordParams, bool) {
	if !schemas.HasExtractedValues(rec.RawExtraction) {
		slog.Info("task:intel:curate_channel: curated record has no field values, skipping", "source_id", rawDoc.SourceID.String(), "external_key", rec.ExternalKey, "entity_type", entityType)

		return gen.CreateIntelRecordParams{}, false
	}

	confidence := rec.ConfidenceOverall
	if confidence <= 0 {
		confidence = 1.0 // curated fields are deterministic — full confidence
	}

	evidence, _ := json.Marshal(map[string]string{
		"origin":       "curator",
		"crawl_method": ch.CrawlMethod,
		"channel_id":   ch.ID.String(),
	})

	return gen.CreateIntelRecordParams{
		SourceID:          rawDoc.SourceID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        entityType,
		ExternalKey:       rec.ExternalKey,
		Extracted:         rec.RawExtraction,
		Confidence:        []byte(`{}`),
		Evidence:          evidence,
		ConfidenceOverall: confidence,
		GeoSpaceIds:       []pgtype.UUID{},
	}, true
}

// intelInsertCuratedRecord atomically inserts one curated row, its initial
// lifecycle status, and its first pipeline edge. This replaces the former
// insert → status update → fire-and-forget enqueue sequence whose crash
// windows could strand trusted rows in extracted/auto_published states.
func intelInsertCuratedRecord(ctx context.Context, params gen.CreateIntelRecordParams, initialStatus, edgeTaskType, channelIDStr string) (pgtype.UUID, error) {
	var recordID pgtype.UUID

	err := intelStores.WithTx(ctx, func(tx *stores.Store) error {
		record, err := tx.CreateIntelRecord(ctx, params)
		if err != nil {
			return err
		}

		recordID = record.ID

		if initialStatus != "" && initialStatus != intelStatusExtracted {
			if err := tx.UpdateIntelRecordStatus(ctx, gen.UpdateIntelRecordStatusParams{
				ID:     record.ID,
				Status: initialStatus,
			}); err != nil {
				return err
			}
		}

		if edgeTaskType == "" {
			return nil
		}

		return intelPipelineOutboxRecordEdgeTx(ctx, tx, edgeTaskType, record.ID.String(), channelIDStr, "", record.PipelineGeneration)
	})
	if err != nil {
		return pgtype.UUID{}, err
	}

	if edgeTaskType != "" {
		intelTriggerPipelineOutbox()
	}

	return recordID, nil
}

// intelApplyCuratedRecrawlByKey loads the natural-key winner and applies the
// shared locked re-crawl lifecycle update. found=false means no row exists.
func intelApplyCuratedRecrawlByKey(ctx context.Context, params gen.CreateIntelRecordParams, inputStatus, firstEdge, channelIDStr string) (pgtype.UUID, bool, error) {
	existing, err := intelStores.GetIntelRecordByExternalKey(ctx, gen.GetIntelRecordByExternalKeyParams{
		SourceID:    params.SourceID,
		ExternalKey: params.ExternalKey,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, false, nil
	}

	if err != nil {
		return pgtype.UUID{}, false, err
	}

	if _, err := intelApplyExistingRecrawl(ctx, existing, params, inputStatus, firstEdge, channelIDStr, false, ""); err != nil {
		return pgtype.UUID{}, true, err
	}

	return existing.ID, true, nil
}

// intelUpsertTopicalCuratedRecord creates or re-crawl-updates one topical
// curated row. initialStatus/firstEdge encode the lane decision already made
// by the caller: trusted low-risk rows enter as auto_published+promote;
// ordinary rows enter as extracted+dedup.
func intelUpsertTopicalCuratedRecord(ctx context.Context, rawDoc gen.IntelRawDocument, ch gen.IntelSourceChannel, rec IntelCuratedRecord, entityType, initialStatus, firstEdge, channelIDStr string) (pgtype.UUID, intelPersistOutcome, error) {
	params, ok := intelCuratedCreateParams(rawDoc, ch, rec, entityType)
	if !ok {
		return pgtype.UUID{}, intelPersistFailed, nil
	}

	if existingID, found, err := intelApplyCuratedRecrawlByKey(ctx, params, initialStatus, firstEdge, channelIDStr); found || err != nil {
		return existingID, intelPersistExists, err
	}

	recordID, err := intelInsertCuratedRecord(ctx, params, initialStatus, firstEdge, channelIDStr)
	if err == nil {
		slog.Info("task:intel:curate_channel: curated", "record_id", recordID.String(), "entity_type", entityType, "external_key", rec.ExternalKey, "confidence", params.ConfidenceOverall, "status", initialStatus, "edge", firstEdge)

		return recordID, intelPersistInserted, nil
	}

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return pgtype.UUID{}, intelPersistFailed, fmt.Errorf("insert curated record: %w", err)
	}

	existingID, found, lookupErr := intelApplyCuratedRecrawlByKey(ctx, params, initialStatus, firstEdge, channelIDStr)
	if lookupErr != nil {
		return pgtype.UUID{}, intelPersistFailed, fmt.Errorf("apply raced curated duplicate: %w", lookupErr)
	}

	if !found {
		return pgtype.UUID{}, intelPersistFailed, errors.New("curated duplicate vanished after unique violation")
	}

	return existingID, intelPersistExists, nil
}

// intelInsertCuratedReviewRecord atomically creates a curate-only incomplete
// row directly in review_required. Existing natural-key rows pass through the
// same lifecycle classifier as every other re-crawl: human/terminal owners
// are left untouched, projected rows re-enter promotion, and changed machine
// rows are rewritten into review rather than silently keeping stale data.
func intelInsertCuratedReviewRecord(ctx context.Context, rawDoc gen.IntelRawDocument, ch gen.IntelSourceChannel, rec IntelCuratedRecord, entityType string) (pgtype.UUID, intelPersistOutcome, error) {
	params, ok := intelCuratedCreateParams(rawDoc, ch, rec, entityType)
	if !ok {
		return pgtype.UUID{}, intelPersistFailed, nil
	}

	if existingID, found, err := intelApplyCuratedRecrawlByKey(ctx, params, intelStatusReviewRequired, "", ch.ID.String()); found || err != nil {
		return existingID, intelPersistExists, err
	}

	recordID, err := intelInsertCuratedRecord(ctx, params, intelStatusReviewRequired, "", ch.ID.String())
	if err == nil {
		return recordID, intelPersistInserted, nil
	}

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return pgtype.UUID{}, intelPersistFailed, err
	}

	existingID, found, applyErr := intelApplyCuratedRecrawlByKey(ctx, params, intelStatusReviewRequired, "", ch.ID.String())
	if applyErr != nil {
		return pgtype.UUID{}, intelPersistFailed, applyErr
	}

	if !found {
		return pgtype.UUID{}, intelPersistFailed, errors.New("curated review duplicate vanished after unique violation")
	}

	return existingID, intelPersistExists, nil
}

// intelCurateAutoPublish reports whether the source's trust level clears
// the curated auto-publish gate: trust_level <=
// intel.curate.auto_publish_trust_max. The spec default is 2 — trusted
// sources (trust 1–2) promote directly while aggregators take the
// dedup → publish_gate review path. An admin can raise the ceiling or
// set the setting to 0 to disable auto-publish entirely (Rule 3). A nil
// settings reader still applies the spec default, matching the relevance
// gate's nil→defaults convention.
func intelCurateAutoPublish(ctx context.Context, src gen.IntelSource) bool {
	maxTrust := 2
	if appSettings != nil {
		maxTrust = appSettings.GetIntOr(ctx, "intel.curate.auto_publish_trust_max", 2)
	}

	return maxTrust > 0 && int64(src.TrustLevel) <= int64(maxTrust)
}

// intelCurateShouldAutoPublish is the full auto-publish decision for a
// curated record: trust within the ceiling AND the entity type NOT in the
// ADR-088 high-stakes set (services.IsHighStakes — the same unconditional
// set services.Classify enforces). High-stakes curated records route to
// dedup → publish_gate regardless of source trust so they always land in
// the review queue; the gate cannot be bypassed by raising the trust max.
func intelCurateShouldAutoPublish(ctx context.Context, src gen.IntelSource, entityType string) bool {
	return intelCurateAutoPublish(ctx, src) && !services.IsHighStakes(entityType)
}

// ---------------------------------------------------------------------------
// Relevance gate (Task 10, spec §4)
// ---------------------------------------------------------------------------

// intelRelevanceCall bundles the resolved channel and category-map topics
// so the per-item gate calls inside one task share a single resolution.
// Built once per handler invocation by intelRelevanceCallFor (extract
// path) or inline in HandleIntelCurateChannel.
type intelRelevanceCall struct {
	ch        sources.Channel
	mapTopics []string
}

// verdict evaluates one item through the registered gate. Gate errors
// fail open — a broken gate must never silently drop records, so the item
// passes with a warning.
func (rc *intelRelevanceCall) verdict(ctx context.Context, item relevance.ItemInput, logPrefix string) relevance.Verdict {
	v, err := intelRelevanceGate(ctx, item, rc.ch, rc.mapTopics)
	if err != nil {
		slog.Warn(logPrefix+": relevance gate error, passing item", "channel_id", rc.ch.ID.String(), "error", err)

		return relevance.VerdictOnTopic
	}

	return v
}

// intelRelevanceCallFor resolves the gate context for the extract path:
// the payload's channel_id first, then the raw doc's stamped channel, then
// the source's default channel (resolveIntelPipelineChannel already covers
// all three legs). When no channel row exists at all the spec treats the
// evaluation as 'filtered' with category topics only — the synthetic
// channel carries the source id so the classifier rate-cap key stays
// per-source. Returns nil when the gate is not wired (dev/test).
func intelRelevanceCallFor(ctx context.Context, payloadChannelID string, rawDoc gen.IntelRawDocument, src gen.IntelSource) *intelRelevanceCall {
	if intelRelevanceGate == nil {
		return nil
	}

	channelID, err := scanOptionalUUID(payloadChannelID)
	if err != nil || !channelID.Valid {
		channelID = rawDoc.ChannelID
	}

	ch, resolved := resolveIntelPipelineChannel(ctx, rawDoc.SourceID, channelID)
	if !resolved {
		ch = sources.Channel{RelevanceMode: string(sources.RelevanceFiltered)}
		ch.ID = src.ID // crawl-scope fallback for the rate-cap key
	}

	return &intelRelevanceCall{ch: ch, mapTopics: intelRelevanceMapTopics(ctx, ch, src)}
}

// intelEvaluateRelevance is the production gate installed by
// RegisterIntelDependencies: a relevance.Gate built per call so the
// hot-reloadable intel.relevance.* settings apply to every item, backed
// by the registered classifier port and the shared Valkey client.
func intelEvaluateRelevance(ctx context.Context, item relevance.ItemInput, ch sources.Channel, mapTopics []string) (relevance.Verdict, error) {
	g := relevance.Gate{
		OnTopicThreshold:  relevance.DefaultOnTopicThreshold,
		OffTopicThreshold: relevance.DefaultOffTopicThreshold,
		ClassifierEnabled: true,
		BorderlineRateCap: relevance.DefaultBorderlineRateCap,
		Classifier:        intelRelevanceClassifier,
		Cache:             intelRelevanceCache(),
	}

	if appSettings != nil {
		g.OnTopicThreshold = appSettings.GetFloatOr(ctx, "intel.relevance.on_topic_threshold", g.OnTopicThreshold)
		g.OffTopicThreshold = appSettings.GetFloatOr(ctx, "intel.relevance.off_topic_threshold", g.OffTopicThreshold)
		g.ClassifierEnabled = appSettings.GetBoolOr(ctx, "intel.relevance.classifier_enabled", true)
		g.BorderlineRateCap = appSettings.GetIntOr(ctx, "intel.relevance.borderline_rate_cap", g.BorderlineRateCap)
	}

	return g.Evaluate(ctx, item, ch, mapTopics)
}

// intelRelevanceCache adapts the worker's shared Valkey client to the
// relevance.Cache port; nil when Valkey is not wired (the gate then runs
// deterministic-only — the classifier cap cannot be enforced without a
// counter store).
func intelRelevanceCache() relevance.Cache {
	if rdb == nil {
		return nil
	}

	return relevance.ValkeyCache{Rdb: rdb}
}

// intelRelevanceMapTopics resolves the category-map topic vocabulary for a
// channel's parent source: the source's categories (multi-category array
// first, legacy scalar fallback) are resolved against
// system_settings.intel.category_method_map (empty/malformed → embedded
// default via sources.ResolveCategoryMap). Custom-mode channels ignore
// category topics entirely — nil is returned without a settings read.
func intelRelevanceMapTopics(ctx context.Context, ch sources.Channel, src gen.IntelSource) []string {
	if sources.RelevanceMode(ch.RelevanceMode) == sources.RelevanceCustom {
		return nil
	}

	cats := src.Categories
	if len(cats) == 0 && src.Category != "" {
		cats = []string{src.Category}
	}

	if len(cats) == 0 {
		return nil
	}

	var mapJSON []byte

	if appSettings != nil {
		if s := appSettings.GetStringOr(ctx, "intel.category_method_map", ""); s != "" {
			mapJSON = []byte(s)
		}
	}

	return sources.ResolveCategoryMap(mapJSON, cats).Topics
}

// intelItemFromExtraction derives the gate's ItemInput from a marshalled
// extraction payload (field → {value, confidence, evidence}). Field names
// fall back across the schema vocabulary: title|name|headline,
// summary|description, article_url|url|link|application_url|source_url.
func intelItemFromExtraction(raw []byte) relevance.ItemInput {
	var fields map[string]struct {
		Value any `json:"value"`
	}

	if err := json.Unmarshal(raw, &fields); err != nil {
		return relevance.ItemInput{}
	}

	pick := func(names ...string) string {
		for _, n := range names {
			f, ok := fields[n]
			if !ok {
				continue
			}

			if s, ok := f.Value.(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}

		return ""
	}

	return relevance.ItemInput{
		Title:   pick("title", "name", "headline"),
		Summary: pick("summary", "description"),
		URL:     pick("article_url", "url", "link", "application_url", "source_url"),
	}
}

// intelNormalizeItemURL canonicalizes an item URL for cross-path identity
// matching — the hybrid extract fallback suppresses items the curate pass
// already persisted, and curator keys (feed GUID/link) never collide with
// extractor keys (sourceURL|application_url), so the canonical URL is the
// shared identity. Conservative: lowercase scheme/host, fragment dropped,
// one trailing slash trimmed; query params are kept since they can carry
// identity (…?id=123). "" on empty/unparseable input — never matches.
func intelNormalizeItemURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}

	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	u.Path = strings.TrimSuffix(u.Path, "/")

	return u.String()
}

// intelNormalizeItemURLSet builds the canonical-URL lookup the extract
// persist loop uses to suppress items the curate pass already claimed.
// Empty/nil input yields nil — the skip check is then fully disabled.
func intelNormalizeItemURLSet(raw []string) map[string]struct{} {
	if len(raw) == 0 {
		return nil
	}

	out := make(map[string]struct{}, len(raw))

	for _, u := range raw {
		if n := intelNormalizeItemURL(u); n != "" {
			out[n] = struct{}{}
		}
	}

	return out
}

// intelPersistOffTopicRecord persists a gated-out record directly as
// 'off_topic' in one transaction so a failure cannot leave an unrouted
// extracted row behind. Existing natural-key rows stay under their current
// lifecycle owner; the outcome still claims the item for hybrid suppression.
func intelPersistOffTopicRecord(ctx context.Context, rawDoc gen.IntelRawDocument, ch sources.Channel, rec IntelCuratedRecord, entityType, logPrefix string) (intelPersistOutcome, error) {
	params, ok := intelCuratedCreateParams(rawDoc, ch, rec, entityType)
	if !ok {
		return intelPersistFailed, nil
	}

	if _, found, err := intelApplyCuratedRecrawlByKey(ctx, params, intelStatusOffTopic, "", ch.ID.String()); err != nil {
		slog.Error(logPrefix+": update existing off-topic record failed", "external_key", rec.ExternalKey, "entity_type", entityType, "error", err)

		return intelPersistFailed, err
	} else if found {
		return intelPersistExists, nil
	}

	if _, err := intelInsertCuratedRecord(ctx, params, intelStatusOffTopic, "", ch.ID.String()); err != nil {
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
			slog.Error(logPrefix+": persist off-topic record failed", "external_key", rec.ExternalKey, "entity_type", entityType, "error", err)

			return intelPersistFailed, err
		}

		_, found, applyErr := intelApplyCuratedRecrawlByKey(ctx, params, intelStatusOffTopic, "", ch.ID.String())
		if applyErr != nil || !found {
			slog.Error(logPrefix+": update raced off-topic record failed", "external_key", rec.ExternalKey, "entity_type", entityType, "error", applyErr)

			if applyErr != nil {
				return intelPersistFailed, applyErr
			}

			return intelPersistFailed, errors.New("raced off-topic record vanished")
		}

		return intelPersistExists, nil
	}

	return intelPersistInserted, nil
}

// ---------------------------------------------------------------------------
// intel:pipeline_outbox — durable pipeline-edge relay
// ---------------------------------------------------------------------------

func intelPipelineOutboxRecordEdgeTx(ctx context.Context, tx *stores.Store, taskType, recordID, channelID, reviewerUserID string, generation int64) error {
	payload, err := pipeline.MarshalRecordPayload(recordID, channelID, reviewerUserID, generation)
	if err != nil {
		return err
	}

	return tx.UpsertIntelPipelineOutbox(ctx, gen.UpsertIntelPipelineOutboxParams{
		DedupKey: pipeline.RecordEdgeKey(taskType, recordID),
		TaskType: taskType,
		Payload:  payload,
	})
}

func intelPipelineOutboxPostPublishEdgeTx(ctx context.Context, tx *stores.Store, recordID, domainID, entityType, contentID string) error {
	payload, err := pipeline.MarshalPostPublishPayload(recordID, domainID, entityType, contentID)
	if err != nil {
		return err
	}

	return tx.UpsertIntelPipelineOutbox(ctx, gen.UpsertIntelPipelineOutboxParams{
		DedupKey: pipeline.PostPublishEdgeKey(recordID, domainID),
		TaskType: TypeIntelPostPublish,
		Payload:  payload,
	})
}

// intelTriggerPipelineOutbox is the low-latency producer hint. It is
// deliberately best-effort: the durable row plus the scheduler sweep are
// the correctness mechanism, not this enqueue.
func intelTriggerPipelineOutbox() {
	if err := enqueueIntelE(TypeIntelPipelineOutbox, []byte(`{}`)); err != nil {
		slog.Warn("intel: pipeline outbox relay enqueue failed; scheduler sweep will retry", "error", err)
	}
}

func intelValidPipelineOutboxTask(taskType string) bool {
	switch taskType {
	case TypeIntelDedup, TypeIntelPublishGate, TypeIntelPromote, TypeIntelPostPublish:
		return true
	default:
		return false
	}
}

func intelPipelineOutboxBatchSize(ctx context.Context) int32 {
	batchSize := 100
	if appSettings != nil {
		batchSize = appSettings.GetIntOr(ctx, "intel.pipeline_outbox_batch", 100)
	}

	if batchSize < 1 {
		batchSize = 1
	}

	if batchSize > 500 {
		batchSize = 500
	}

	return int32(batchSize) // #nosec G115 — clamped to 1–500 above
}

func intelMarkPipelineOutboxRetry(ctx context.Context, row gen.IntelPipelineOutbox, errMsg string) {
	if runes := []rune(errMsg); len(runes) > 1000 {
		errMsg = string(runes[:1000])
	}

	if err := intelStores.MarkIntelPipelineOutboxRetry(ctx, gen.MarkIntelPipelineOutboxRetryParams{ID: row.ID, LastError: &errMsg}); err != nil {
		slog.Error("task:intel:pipeline_outbox: mark retry failed", "outbox_id", row.ID.String(), "error", err)
	}
}

// intelRelayPipelineOutboxRow dispatches one durable edge. The exact payload
// generation read by the relay is deleted only after the queue accepts it.
func intelRelayPipelineOutboxRow(ctx context.Context, row gen.IntelPipelineOutbox) error {
	if !intelValidPipelineOutboxTask(row.TaskType) {
		err := errors.New("unsupported pipeline outbox task type: " + row.TaskType)
		slog.Error("task:intel:pipeline_outbox: invalid edge intent", "outbox_id", row.ID.String(), "task_type", row.TaskType)
		intelMarkPipelineOutboxRetry(ctx, row, err.Error())

		return err
	}

	// PostgreSQL jsonb does not preserve byte-level representation (notably
	// whitespace), while Asynq uniqueness hashes the exact payload bytes.
	// Re-marshal the versioned edge struct so the relay produces the same
	// canonical bytes as the producer paths it may deduplicate against.
	payload, err := intelCanonicalPipelineOutboxPayload(row.TaskType, row.Payload)
	if err != nil {
		slog.Error("task:intel:pipeline_outbox: invalid edge payload", "outbox_id", row.ID.String(), "task_type", row.TaskType, "error", err)
		intelMarkPipelineOutboxRetry(ctx, row, err.Error())

		return err
	}

	// A duplicate rejection is not proof of eventual successful delivery —
	// only that the uniqueness lease is currently held. Keep the durable row
	// so the sweep can recreate the edge after that lease is released.
	if err := enqueueIntelStrictE(row.TaskType, payload); err != nil {
		intelMarkPipelineOutboxRetry(ctx, row, err.Error())
		slog.Warn("task:intel:pipeline_outbox: enqueue edge failed", "outbox_id", row.ID.String(), "task_type", row.TaskType, "error", err)

		return err
	}

	if err := intelStores.DeleteIntelPipelineOutbox(ctx, gen.DeleteIntelPipelineOutboxParams{ID: row.ID, Payload: row.Payload}); err != nil {
		slog.Error("task:intel:pipeline_outbox: delete dispatched row failed", "outbox_id", row.ID.String(), "task_type", row.TaskType, "error", err)

		return err
	}

	return nil
}

// intelCanonicalPipelineOutboxPayload round-trips a durable edge payload
// through its versioned task struct. jsonb storage is semantic, not byte
// preserving; this function restores the compact producer encoding used as
// Asynq's uniqueness identity.
func intelCanonicalPipelineOutboxPayload(taskType string, payload []byte) ([]byte, error) {
	switch taskType {
	case TypeIntelDedup, TypeIntelPublishGate, TypeIntelPromote:
		var edge intelRecordPayload
		if err := json.Unmarshal(payload, &edge); err != nil {
			return nil, fmt.Errorf("decode record edge payload: %w", err)
		}

		if edge.Version != intelPayloadVersion {
			return nil, fmt.Errorf("unsupported record edge payload version %q", edge.Version)
		}

		if _, err := scanUUID(edge.RecordID); err != nil {
			return nil, fmt.Errorf("invalid record edge payload record_id: %w", err)
		}

		canonical, err := json.Marshal(edge)
		if err != nil {
			return nil, fmt.Errorf("encode record edge payload: %w", err)
		}

		return canonical, nil
	case TypeIntelPostPublish:
		var edge intelPostPublishPayload
		if err := json.Unmarshal(payload, &edge); err != nil {
			return nil, fmt.Errorf("decode post-publish edge payload: %w", err)
		}

		if edge.Version != intelPayloadVersion {
			return nil, fmt.Errorf("unsupported post-publish edge payload version %q", edge.Version)
		}

		if _, err := scanUUID(edge.RecordID); err != nil {
			return nil, fmt.Errorf("invalid post-publish edge payload record_id: %w", err)
		}

		if _, err := scanUUID(edge.DomainID); err != nil {
			return nil, fmt.Errorf("invalid post-publish edge payload domain_id: %w", err)
		}

		if edge.EntityType == "" {
			return nil, errors.New("post-publish edge payload missing entity_type")
		}

		canonical, err := json.Marshal(edge)
		if err != nil {
			return nil, fmt.Errorf("encode post-publish edge payload: %w", err)
		}

		return canonical, nil
	default:
		return nil, errors.New("unsupported pipeline outbox task type: " + taskType)
	}
}

// HandleIntelPipelineOutbox drains persisted pipeline-edge intents. A row is
// deleted only after its stored Asynq task has been accepted; failed enqueues
// remain in PostgreSQL for the next minutely sweep.
func HandleIntelPipelineOutbox(ctx context.Context, _ *asynq.Task) error {
	defer recoverPanic("TypeIntelPipelineOutbox")

	slog.Info("task:intel:pipeline_outbox")

	if intelStores == nil {
		slog.Warn("task:intel:pipeline_outbox: store not wired, skipping")
		return nil
	}

	rows, err := intelStores.ListDueIntelPipelineOutbox(ctx, intelPipelineOutboxBatchSize(ctx))
	if err != nil {
		return fmt.Errorf("task:intel:pipeline_outbox: list due rows: %w", err)
	}

	if len(rows) == 0 {
		return nil
	}

	dispatched := 0
	failures := 0

	for _, row := range rows {
		if err := intelRelayPipelineOutboxRow(ctx, row); err != nil {
			failures++
		} else {
			dispatched++
		}
	}

	slog.Info("task:intel:pipeline_outbox: drain complete", "rows", len(rows), "dispatched", dispatched, "failures", failures)

	if failures > 0 {
		return fmt.Errorf("task:intel:pipeline_outbox: %d of %d rows not dispatched", failures, len(rows))
	}

	return nil
}

// intelDedupInputStatus reports whether dedup automation may still act.
// Dedup is idempotent and accepts either pre-gate machine state. Once a row
// enters human review, approval, publication, rejection, staleness, or
// topical death, stale duplicate tasks must leave its state alone.
func intelDedupInputStatus(status string) bool {
	return status == intelStatusExtracted || status == intelStatusDeduped
}

// intelPublishGateInputStatus is deliberately narrower than the dedup input
// set: the publish gate may run only after this lifecycle generation has
// stamped deduped. Accepting extracted here would let a stale gate delivery
// overtake a same-key re-crawl that has just restarted the dedup edge.
func intelPublishGateInputStatus(status string) bool {
	return status == intelStatusDeduped
}

// intelHasProjectionLink reports whether the record has already been
// projected at least once. pgx.ErrNoRows is the normal negative case.
func intelHasProjectionLink(ctx context.Context, store *stores.Store, recordID pgtype.UUID) (bool, error) {
	_, err := store.GetIntelProjectionLink(ctx, recordID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	return true, nil
}

// errIntelPipelineStateChanged is internal control flow for a locked
// transition transaction whose row became ineligible before the lock was
// acquired. It is a successful stale-task no-op, not a retryable failure.
var errIntelPipelineStateChanged = errors.New("intel: pipeline record state changed")

// intelPromotableStatus reports whether a record may still enter promotion.
// auto_published is the machine input state; approved is the human-review
// input state. extracted/deduped remain valid both for legacy direct
// deliveries and for crash recovery before the projection link commits;
// ingestion-generation validation, not the overloaded status alone, is what
// prevents stale queue deliveries from overtaking a re-crawl. published and
// stale remain valid re-promotion inputs for same-key source updates —
// promotion is idempotent and respects editorial overrides — while rejected,
// review_required, and off_topic rows remain protected.
func intelPromotableStatus(status string) bool {
	switch status {
	case intelStatusExtracted, intelStatusDeduped, intelStatusAutoPublished, intelStatusApproved, intelStatusPublished, intelStatusStale:
		return true
	default:
		return false
	}
}

// HandleIntelDedup checks (source_id, external_key) uniqueness and enqueues
// publish_gate for the routing decision (Section 4, step 5).
func HandleIntelDedup(ctx context.Context, t *asynq.Task) error {
	defer recoverPanic("TypeIntelDedup")

	slog.Info("task:intel:dedup")

	if intelDedupService == nil || intelStores == nil {
		slog.Warn("task:intel:dedup: dependencies not wired, skipping")
		return nil
	}

	var p intelRecordPayload
	if err := parsePayloadOrSkip(t, &p); err != nil {
		return err
	}

	recordID, err := scanUUID(p.RecordID)
	if err != nil {
		return fmt.Errorf("task:intel:dedup: %w", err)
	}

	record, skip, err := intelDedupAdmission(ctx, p, recordID)
	if err != nil {
		return err
	}

	if skip {
		return nil
	}

	result, err := intelDedupService.CheckForRecord(ctx, record.ID, record.SourceID, record.ExternalKey)
	if err != nil {
		return fmt.Errorf("task:intel:dedup: check: %w", err)
	}

	slog.Info("task:intel:dedup: result", "record_id", p.RecordID, "result", result.String())

	// BUG-014 fix: cross-source conflict detection. When Check() returns
	// New (no same-source record), also check whether a DIFFERENT source
	// already claims the same external_key. If so, this is a cross-source
	// conflict — route the record to review_required and stop the chain
	// instead of silently creating a duplicate projection row.
	// Ref: docs/superpowers/specs/2026-08-12-japa-intelligence-system-design.md §5 Conflict detection
	if result == dedup.CheckResultNew {
		handled, err := intelHandleCrossSourceConflict(ctx, recordID, record)
		if handled || err != nil {
			return err
		}
	}

	if err := intelCommitDedupGateEdge(ctx, p, recordID); err != nil {
		return fmt.Errorf("task:intel:dedup: commit publish-gate edge: %w", err)
	}

	intelTriggerPipelineOutbox()

	return nil
}

// intelDedupAdmission applies the stale-delivery skip rules before the dedup
// check runs: the row must still exist at the payload's generation, still be
// in a pre-automation status, and still be unprojected. A concurrent
// transition since enqueue makes the delivery a no-op rather than an error.
func intelDedupAdmission(ctx context.Context, p intelRecordPayload, recordID pgtype.UUID) (gen.IntelRecord, bool, error) {
	record, err := intelStores.GetIntelRecord(ctx, recordID)
	if errors.Is(err, pgx.ErrNoRows) {
		slog.Info("task:intel:dedup: record no longer exists, skipping stale edge", "record_id", p.RecordID)
		return gen.IntelRecord{}, true, nil
	}

	if err != nil {
		return gen.IntelRecord{}, false, fmt.Errorf("task:intel:dedup: get record: %w", err)
	}

	if !pipeline.GenerationMatches(p.Generation, record.PipelineGeneration) {
		slog.Info("task:intel:dedup: stale ingestion generation, skipping", "record_id", p.RecordID, "payload_generation", p.Generation, "current_generation", record.PipelineGeneration)
		return gen.IntelRecord{}, true, nil
	}

	if !intelDedupInputStatus(record.Status) {
		slog.Info("task:intel:dedup: record no longer in pre-automation state, skipping", "record_id", p.RecordID, "status", record.Status)
		return gen.IntelRecord{}, true, nil
	}

	projected, err := intelHasProjectionLink(ctx, intelStores, recordID)
	if err != nil {
		return gen.IntelRecord{}, false, fmt.Errorf("task:intel:dedup: check projection link: %w", err)
	}

	if projected {
		slog.Info("task:intel:dedup: record already projected, skipping stale pre-projection task", "record_id", p.RecordID, "status", record.Status)
		return gen.IntelRecord{}, true, nil
	}

	return record, false, nil
}

// intelCommitDedupGateEdge marks the dedup stage explicitly and commits the
// downstream gate edge in the same transaction. Retrying an already-deduped
// row simply refreshes the durable edge; it must not duplicate audit rows or
// require the original direct enqueue to have survived. A row that became
// ineligible before the edge commit is a logged no-op, not an error.
func intelCommitDedupGateEdge(ctx context.Context, p intelRecordPayload, recordID pgtype.UUID) error {
	err := intelStores.WithTx(ctx, func(tx *stores.Store) error {
		locked, err := tx.GetIntelRecordForUpdate(ctx, recordID)
		if err != nil {
			return err
		}

		if !pipeline.GenerationMatches(p.Generation, locked.PipelineGeneration) {
			return errIntelPipelineStateChanged
		}

		if !intelDedupInputStatus(locked.Status) {
			return errIntelPipelineStateChanged
		}

		projected, err := intelHasProjectionLink(ctx, tx, recordID)
		if err != nil {
			return err
		}

		if projected {
			return errIntelPipelineStateChanged
		}

		if locked.Status == intelStatusExtracted {
			if err := tx.UpdateIntelRecordStatus(ctx, gen.UpdateIntelRecordStatusParams{
				ID:     recordID,
				Status: intelStatusDeduped,
			}); err != nil {
				return err
			}
		}

		return intelPipelineOutboxRecordEdgeTx(ctx, tx, TypeIntelPublishGate, p.RecordID, p.ChannelID, "", locked.PipelineGeneration)
	})
	if errors.Is(err, errIntelPipelineStateChanged) {
		slog.Info("task:intel:dedup: record became ineligible before edge commit, skipping", "record_id", p.RecordID)
		return nil
	}

	return err
}

// errIntelConflictTransitionLost is internal control flow for the conflict
// transaction: another state transition won while we were routing the row, so
// the retry must stop without writing a duplicate audit entry.
var errIntelConflictTransitionLost = errors.New("intel: conflict transition lost to concurrent state change")

// intelHandleCrossSourceConflict checks whether a different source already
// claims the record's external_key. On conflict it atomically annotates the
// diagnostic envelope, conditionally routes the record to review_required,
// and writes exactly one conflict review log. A retry after the transaction
// commits loses the conditional transition and becomes a no-op.
func intelHandleCrossSourceConflict(ctx context.Context, recordID pgtype.UUID, record gen.IntelRecord) (bool, error) {
	crossResult, err := intelDedupService.CheckAcrossSources(ctx, record.SourceID, record.ExternalKey)
	if err != nil {
		return false, fmt.Errorf("task:intel:dedup: cross-source check: %w", err)
	}

	if crossResult != dedup.CheckResultConflict {
		return false, nil
	}

	slog.Info("task:intel:dedup: cross-source conflict detected", "record_id", recordID.String(), "external_key", record.ExternalKey)

	conflictNote := "cross-source conflict: same external_key from a different source"

	err = intelStores.WithTx(ctx, func(tx *stores.Store) error {
		locked, err := tx.GetIntelRecordForUpdate(ctx, recordID)
		if err != nil {
			return err
		}

		// The conflict query ran before this lock was acquired. Revalidate the
		// ingestion generation and lifecycle ownership against the locked row so
		// a same-key re-crawl or projection cannot be routed by a stale delivery.
		if !pipeline.GenerationMatches(record.PipelineGeneration, locked.PipelineGeneration) ||
			!intelDedupInputStatus(locked.Status) {
			return errIntelConflictTransitionLost
		}

		projected, err := intelHasProjectionLink(ctx, tx, recordID)
		if err != nil {
			return err
		}

		if projected {
			return errIntelConflictTransitionLost
		}

		annotatedConfidence := intelConfidenceWithCrossSourceConflict(locked.Confidence)

		transitioned, err := tx.TransitionIntelRecordStatus(ctx, recordID, locked.Status, intelStatusReviewRequired)
		if err != nil {
			return err
		}

		if !transitioned {
			return errIntelConflictTransitionLost
		}

		if !bytes.Equal(annotatedConfidence, locked.Confidence) {
			if err := tx.UpdateIntelRecordConfidence(ctx, gen.UpdateIntelRecordConfidenceParams{
				ID:         recordID,
				Confidence: annotatedConfidence,
			}); err != nil {
				return err
			}
		}

		return tx.CreateIntelReviewLog(ctx, gen.CreateIntelReviewLogParams{
			IntelRecordID: recordID,
			ActorUserID:   pgtype.UUID{}, // system-generated, no human actor
			Action:        "conflict_detected",
			FieldChanges:  []byte(`[]`),
			Note:          &conflictNote,
		})
	})
	if errors.Is(err, errIntelConflictTransitionLost) {
		slog.Info("task:intel:dedup: conflict routing already superseded, skipping duplicate write", "record_id", recordID.String())
		return true, nil
	}

	if err != nil {
		return false, fmt.Errorf("task:intel:dedup: route conflict to review: %w", err)
	}

	return true, nil
}

// HandleIntelPublishGate applies the confidence × trust-tier routing
// decision. Auto-publish records enqueue promote; review-bound records get
// their status set to 'review_required' and stop here; rejected records get
// their status set to 'rejected' and stop here (Section 4, step 6).
// // The confidence thresholds are read from system_settings per Rule 3:
// - intel.extraction_confidence_auto (default 0.85)
// - intel.extraction_confidence_review (default 0.50)
// - intel.extraction_confidence_reject (default 0.50)
// // The trust tier comes from the intel_source associated with the record.
func HandleIntelPublishGate(ctx context.Context, t *asynq.Task) error {
	defer recoverPanic("TypeIntelPublishGate")
	slog.Info("task:intel:publish_gate")

	if intelStores == nil {
		slog.Warn("task:intel:publish_gate: store not wired, skipping")
		return nil
	}

	var p intelRecordPayload
	if err := parsePayloadOrSkip(t, &p); err != nil {
		return err
	}

	recordID, err := scanUUID(p.RecordID)
	if err != nil {
		return fmt.Errorf("task:intel:publish_gate: %w", err)
	}

	record, err := intelStores.GetIntelRecord(ctx, recordID)
	if errors.Is(err, pgx.ErrNoRows) {
		slog.Info("task:intel:publish_gate: record no longer exists, skipping stale edge", "record_id", p.RecordID)
		return nil
	}

	if err != nil {
		return fmt.Errorf("task:intel:publish_gate: get record: %w", err)
	}

	if !pipeline.GenerationMatches(p.Generation, record.PipelineGeneration) {
		slog.Info("task:intel:publish_gate: stale ingestion generation, skipping", "record_id", p.RecordID, "payload_generation", p.Generation, "current_generation", record.PipelineGeneration)
		return nil
	}

	if !intelPublishGateInputStatus(record.Status) {
		slog.Info("task:intel:publish_gate: record no longer in pre-automation state, skipping", "record_id", p.RecordID, "status", record.Status)
		return nil
	}

	projected, err := intelHasProjectionLink(ctx, intelStores, recordID)
	if err != nil {
		return fmt.Errorf("task:intel:publish_gate: check projection link: %w", err)
	}

	if projected {
		slog.Info("task:intel:publish_gate: record already projected, skipping stale pre-projection task", "record_id", p.RecordID, "status", record.Status)
		return nil
	}

	// Resolve the source to get its trust_level for the gate decision.
	source, err := intelStores.GetIntelSource(ctx, record.SourceID)
	if err != nil {
		return fmt.Errorf("task:intel:publish_gate: get source: %w", err)
	}

	// Read confidence thresholds from system_settings (Rule 3, BUG-07
	// subagent finding). Defaults match system-settings-catalog Section
	// INTEL.
	autoThreshold := 0.85
	reviewThreshold := 0.50

	if appSettings != nil {
		autoThreshold = appSettings.GetFloatOr(ctx, "intel.extraction_confidence_auto", 0.85)
		reviewThreshold = appSettings.GetFloatOr(ctx, "intel.extraction_confidence_review", 0.50)
	}

	var finalDecision services.GateDecision

	edgeCommitted := false

	// Lock the row, re-read the latest confidence/extraction state, make the
	// routing decision, stamp the resulting state, and write the downstream
	// edge intent atomically. Re-reading inside the lock matters because a
	// same-key re-crawl may replace the payload while this task is in flight.
	err = intelStores.WithTx(ctx, func(tx *stores.Store) error {
		locked, err := tx.GetIntelRecordForUpdate(ctx, recordID)
		if err != nil {
			return err
		}

		if !pipeline.GenerationMatches(p.Generation, locked.PipelineGeneration) {
			return errIntelPipelineStateChanged
		}

		if !intelPublishGateInputStatus(locked.Status) {
			return errIntelPipelineStateChanged
		}

		projected, err := intelHasProjectionLink(ctx, tx, recordID)
		if err != nil {
			return err
		}

		if projected {
			return errIntelPipelineStateChanged
		}

		finalDecision = services.Classify(services.GateInput{
			EntityType:        locked.EntityType,
			ConfidenceOverall: float64(locked.ConfidenceOverall),
			TrustLevel:        source.TrustLevel,
			AutoThreshold:     autoThreshold,
			ReviewThreshold:   reviewThreshold,
		})

		switch finalDecision {
		case services.GateAutoPublish:
			if locked.Status != intelStatusAutoPublished {
				if err := tx.UpdateIntelRecordStatus(ctx, gen.UpdateIntelRecordStatusParams{
					ID:     recordID,
					Status: intelStatusAutoPublished,
				}); err != nil {
					return err
				}
			}

			if err := intelPipelineOutboxRecordEdgeTx(ctx, tx, TypeIntelPromote, p.RecordID, p.ChannelID, "", locked.PipelineGeneration); err != nil {
				return err
			}

			edgeCommitted = true
		case services.GateReviewRequired:
			return tx.UpdateIntelRecordStatus(ctx, gen.UpdateIntelRecordStatusParams{
				ID:     recordID,
				Status: intelStatusReviewRequired,
			})
		case services.GateReject:
			return tx.UpdateIntelRecordStatus(ctx, gen.UpdateIntelRecordStatusParams{
				ID:     recordID,
				Status: intelStatusRejected,
			})
		}

		return nil
	})
	if errors.Is(err, errIntelPipelineStateChanged) {
		slog.Info("task:intel:publish_gate: record became ineligible before routing commit, skipping", "record_id", p.RecordID, "status", record.Status)
		return nil
	}

	if err != nil {
		return fmt.Errorf("task:intel:publish_gate: commit routing decision: %w", err)
	}

	switch finalDecision {
	case services.GateAutoPublish:
		slog.Info("task:intel:publish_gate: auto-publish", "record_id", p.RecordID, "confidence", record.ConfidenceOverall, "trust_level", source.TrustLevel)
	case services.GateReviewRequired:
		slog.Info("task:intel:publish_gate: review-required", "record_id", p.RecordID, "confidence", record.ConfidenceOverall, "trust_level", source.TrustLevel)
	case services.GateReject:
		slog.Info("task:intel:publish_gate: rejected", "record_id", p.RecordID, "confidence", record.ConfidenceOverall, "trust_level", source.TrustLevel)
	}

	if edgeCommitted {
		intelTriggerPipelineOutbox()
	}

	return nil
}

// errIntelReviewTransitionLost is internal control flow for promote-time
// review routing: the row's state changed after the task loaded it, so the
// stale delivery must stop instead of overwriting the winning transition.
var errIntelReviewTransitionLost = errors.New("intel: review transition lost to concurrent state change")

// intelRoutePromoteRecordToReview atomically moves a promotable row to
// review_required and optionally writes the machine route_to_review audit
// entry. The transition is conditional on the status read at task start; a
// retry or concurrent human action that already changed the row returns
// routed=false rather than clobbering it or duplicating the audit entry.
func intelRoutePromoteRecordToReview(ctx context.Context, recordID pgtype.UUID, expectedStatus string, expectedGeneration int64, note string, writeLog bool) (bool, error) {
	err := intelStores.WithTx(ctx, func(tx *stores.Store) error {
		locked, err := tx.GetIntelRecordForUpdate(ctx, recordID)
		if err != nil {
			return err
		}

		// The promoter prefatory checks run after the row lock from the initial
		// read has been released. Revalidate the delivery generation and state
		// under this lock so a same-key re-crawl cannot inherit a review route
		// decision made for the replaced extraction.
		if !pipeline.GenerationMatches(expectedGeneration, locked.PipelineGeneration) || locked.Status != expectedStatus {
			return errIntelReviewTransitionLost
		}

		transitioned, err := tx.TransitionIntelRecordStatus(ctx, recordID, locked.Status, intelStatusReviewRequired)
		if err != nil {
			return err
		}

		if !transitioned {
			return errIntelReviewTransitionLost
		}

		if !writeLog {
			return nil
		}

		return tx.CreateIntelReviewLog(ctx, gen.CreateIntelReviewLogParams{
			IntelRecordID: recordID,
			ActorUserID:   pgtype.UUID{}, // system-generated, no human actor
			Action:        "route_to_review",
			FieldChanges:  []byte(`[]`),
			Note:          &note,
		})
	})
	if errors.Is(err, errIntelReviewTransitionLost) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	return true, nil
}

// intelCommitProjectionLifecycleTx is the row-locking transactional half of
// the projection lifecycle commit. Keeping it separate makes the serialization
// rule explicit: ingestion, projection-marker repair, and generation-recovery
// edge creation all observe the same locked row state.
func intelCommitProjectionLifecycleTx(ctx context.Context, tx *stores.Store, recordID pgtype.UUID, recordIDStr string, record gen.IntelRecord, result IntelPromoteResult, domainID pgtype.UUID, contentID, channelID, reviewerUserID string) (bool, error) {
	locked, err := tx.GetIntelRecordForUpdate(ctx, recordID)
	if err != nil {
		return false, err
	}

	// A verified/skipped action normally means unchanged content and does not
	// fan out. The exception is a missing projection link: that means either a
	// legacy row predates the marker table or a previous delivery crashed after
	// the promoter committed but before lifecycle metadata committed. In that
	// case this re-run is the recovery delivery and must recreate the fan-out
	// edge even though the promoter correctly reports no field diff.
	linkExists, err := intelHasProjectionLink(ctx, tx, recordID)
	if err != nil {
		return false, err
	}

	projectionWriteNeedsFanout := result.Action == "created" || result.Action == "updated" || !linkExists
	stillPromotable := intelPromotableStatus(locked.Status)
	generationCurrent := locked.PipelineGeneration == record.PipelineGeneration

	// The promoter may have been working from an extraction that ingestion
	// replaced while the domain write was in flight. Do not fan that stale
	// projection into search/embeddings/events: the recovery promote below is
	// the durable path that will fan out the current payload. Likewise, a row
	// now owned by human review or a terminal state must not leak into public
	// fan-out merely because the older promoter transaction already committed.
	needsPostPublish := projectionWriteNeedsFanout && stillPromotable && generationCurrent

	if err := tx.UpsertIntelProjectionLink(ctx, gen.UpsertIntelProjectionLinkParams{
		IntelRecordID: recordID,
		EntityType:    locked.EntityType,
		DomainID:      domainID,
	}); err != nil {
		return false, err
	}

	if needsPostPublish {
		if err := intelPipelineOutboxPostPublishEdgeTx(ctx, tx, recordIDStr, result.DomainID.String(), locked.EntityType, contentID); err != nil {
			return false, err
		}
	}

	// Ingestion increments pipeline_generation while holding this same row
	// lock. A mismatch therefore proves a re-crawl committed after this promote
	// delivery read the row. The promoter write is still useful (the next pass
	// is idempotent), but the fresh generation must receive its own promote
	// edge now that the projection marker exists.
	if !generationCurrent && stillPromotable {
		if err := intelWriteRecoveryPromoteEdgeTx(ctx, tx, locked, recordIDStr, channelID, reviewerUserID); err != nil {
			return false, err
		}
	}

	return needsPostPublish, nil
}

// intelWriteRecoveryPromoteEdgeTx writes the durable promote edge that
// re-drives a row whose generation advanced while a stale promote delivery
// was in flight. The re-crawl may also have replaced the raw document while
// the stale promoter was running, so the channel comes from the locked row's
// current raw document rather than the older edge payload's channel.
func intelWriteRecoveryPromoteEdgeTx(ctx context.Context, tx *stores.Store, locked gen.IntelRecord, recordIDStr, channelID, reviewerUserID string) error {
	recoveryChannelID := channelID

	if locked.RawDocumentID.Valid {
		rawDoc, rawErr := tx.GetIntelRawDocument(ctx, locked.RawDocumentID)
		if rawErr != nil && !errors.Is(rawErr, pgx.ErrNoRows) {
			return fmt.Errorf("load recovery raw document: %w", rawErr)
		}

		if rawErr == nil && rawDoc.ChannelID.Valid {
			recoveryChannelID = rawDoc.ChannelID.String()
		}
	}

	if err := intelPipelineOutboxRecordEdgeTx(ctx, tx, TypeIntelPromote, recordIDStr, recoveryChannelID, reviewerUserID, locked.PipelineGeneration); err != nil {
		return err
	}

	return nil
}

// intelCommitProjectionLifecycle persists the projection marker and any
// post-publish fan-out intent in one transaction before firing best-effort
// adjacent work. Even a verified/skipped result can repair a missing legacy
// projection link; only created/updated projections normally need fan-out.
//
// The transaction locks the intel record before writing the marker. That
// serializes the marker against same-key ingestion: if a re-crawl won the
// lock first and restarted upstream edges, this commit observes the newer
// ingestion generation and writes a recovery promote edge for it instead of
// leaving the fresh payload stranded behind the just-created projection link.
func intelCommitProjectionLifecycle(ctx context.Context, recordID pgtype.UUID, recordIDStr string, record gen.IntelRecord, result IntelPromoteResult, channelID, reviewerUserID string) (bool, error) {
	if result.DomainID == uuid.Nil {
		return false, nil
	}

	domainID, err := scanUUID(result.DomainID.String())
	if err != nil {
		return false, fmt.Errorf("task:intel:promote: parse domain uuid: %w", err)
	}

	contentID := ""
	if result.ContentID != uuid.Nil {
		contentID = result.ContentID.String()
	}

	needsPostPublish := false

	err = intelStores.WithTx(ctx, func(tx *stores.Store) error {
		var err error

		needsPostPublish, err = intelCommitProjectionLifecycleTx(ctx, tx, recordID, recordIDStr, record, result, domainID, contentID, channelID, reviewerUserID)

		return err
	})
	if err != nil {
		return false, fmt.Errorf("task:intel:promote: commit projection lifecycle metadata: %w", err)
	}

	return needsPostPublish, nil
}

// HandleIntelPromote maps the intel_record to its domain projection
// (scholarships + contents guide, or the equivalent for jobs/visa/fx/
// remittance/cost_of_living/housing) and enqueues post_publish
// (Section 4, step 7). The promoter is selected from the intelPromoters
// registry by the record's entity_type.
func HandleIntelPromote(ctx context.Context, t *asynq.Task) error {
	defer recoverPanic("TypeIntelPromote")
	slog.Info("task:intel:promote")

	if intelPromoters == nil {
		slog.Warn("task:intel:promote: promoters not wired, skipping")
		return nil
	}

	var p intelRecordPayload
	if err := parsePayloadOrSkip(t, &p); err != nil {
		return err
	}

	recordID, err := scanUUID(p.RecordID)
	if err != nil {
		return fmt.Errorf("task:intel:promote: %w", err)
	}
	// Load the record through a short row-locking transaction. Ingestion
	// increments pipeline_generation while holding the same lock, so this
	// read cannot slip between an already-started re-crawl write and its
	// commit and then act on the pre-write generation. The lock is released
	// before the promoter runs; the projection-lifecycle commit revalidates
	// the generation and writes recovery edges for any later re-crawl.
	var record gen.IntelRecord

	err = intelStores.WithTx(ctx, func(tx *stores.Store) error {
		var err error

		record, err = tx.GetIntelRecordForUpdate(ctx, recordID)

		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		slog.Info("task:intel:promote: record no longer exists, skipping stale edge", "record_id", p.RecordID)
		return nil
	}

	if err != nil {
		return fmt.Errorf("task:intel:promote: load record: %w", err)
	}

	if !pipeline.GenerationMatches(p.Generation, record.PipelineGeneration) {
		slog.Info("task:intel:promote: stale ingestion generation, skipping", "record_id", p.RecordID, "payload_generation", p.Generation, "current_generation", record.PipelineGeneration)
		return nil
	}

	if !intelPromotableStatus(record.Status) {
		slog.Info("task:intel:promote: record not in promotable state, skipping", "record_id", p.RecordID, "status", record.Status)
		return nil
	}

	// Refuse to promote a record whose extraction carries no field values
	// (empty {} stubs and all-null skeletons). Promoters fall back to the
	// source name as title, so an empty record would publish a content row
	// full of nulls — irreversible damage vs. a queue round-trip. The
	// reviewer must edit extracted data in first (or reject the record).
	if !schemas.HasExtractedValues(record.Extracted) {
		slog.Warn("task:intel:promote: record has no extracted values, routing to review", "record_id", p.RecordID, "entity_type", record.EntityType)

		note := "promote refused: record has no extracted field values — edit the extraction or reject the record"

		routed, rerr := intelRoutePromoteRecordToReview(ctx, recordID, record.Status, p.Generation, note, true)
		if rerr != nil {
			return fmt.Errorf("task:intel:promote: route empty record to review: %w", rerr)
		}

		if !routed {
			slog.Info("task:intel:promote: empty-record review transition superseded, stopping stale task", "record_id", p.RecordID, "status", record.Status)
		}

		return nil
	}

	// Per-domain kill switch (audit B12): a disabled domain
	// (intel.<domain>.enabled=false) routes records to the human review
	// queue instead of auto-promoting into the domain projection table.
	if !intelDomainEnabled(ctx, record.EntityType) {
		slog.Info("task:intel:promote: domain disabled, routing to review", "record_id", p.RecordID, "entity_type", record.EntityType)

		routed, rerr := intelRoutePromoteRecordToReview(ctx, recordID, record.Status, p.Generation, "", false)
		if rerr != nil {
			return fmt.Errorf("task:intel:promote: route disabled-domain record to review: %w", rerr)
		}

		if !routed {
			slog.Info("task:intel:promote: disabled-domain review transition superseded, stopping stale task", "record_id", p.RecordID, "status", record.Status)
		}

		return nil
	}

	prom, ok := intelPromoters[record.EntityType]
	if !ok {
		slog.Warn("task:intel:promote: no promoter registered for entity type, routing to review", "record_id", p.RecordID, "entity_type", record.EntityType)

		routed, rerr := intelRoutePromoteRecordToReview(ctx, recordID, record.Status, p.Generation, "", false)
		if rerr != nil {
			return fmt.Errorf("task:intel:promote: route missing-promoter record to review: %w", rerr)
		}

		if !routed {
			slog.Info("task:intel:promote: missing-promoter review transition superseded, stopping stale task", "record_id", p.RecordID, "status", record.Status)
		}

		return nil
	}

	uid, err := uuid.Parse(recordID.String())
	if err != nil {
		return fmt.Errorf("task:intel:promote: parse record uuid: %w", err)
	}

	// INTEL-026 fix: pass the reviewer user ID via context so the promoter
	// can stamp hitl_reviewed_by on the contents row. Empty = auto-publish.
	if p.ReviewerUserID != "" {
		var reviewerID pgtype.UUID
		if err := reviewerID.Scan(p.ReviewerUserID); err == nil {
			ctx = reviewerctx.WithReviewerID(ctx, reviewerID)
		}
	}

	result, err := prom.Promote(ctx, uid)
	if err != nil {
		// RouteToReviewError is a data-level failure (e.g. no resolvable geo
		// space for a NOT NULL FK) — retrying can never fix it. Flip the
		// record to review_required with a note so it lands in the human
		// queue, and complete the task (same shape as the dedup
		// cross-source-conflict path).
		var rte *RouteToReviewError
		if errors.As(err, &rte) {
			slog.Warn("task:intel:promote: unresolvable record data, routing to review",
				"record_id", p.RecordID, "entity_type", record.EntityType, "reason", err)

			note := err.Error()

			routed, rerr := intelRoutePromoteRecordToReview(ctx, recordID, record.Status, p.Generation, note, true)
			if rerr != nil {
				return fmt.Errorf("task:intel:promote: route unresolvable record to review: %w", rerr)
			}

			if !routed {
				slog.Info("task:intel:promote: unresolvable-record review transition superseded, stopping stale task", "record_id", p.RecordID, "status", record.Status)
			}

			return nil
		}

		return fmt.Errorf("task:intel:promote: %w", err)
	}

	slog.Info("task:intel:promote: promoted", "record_id", p.RecordID, "entity_type", record.EntityType, "action", result.Action, "domain_id", result.DomainID)

	_, err = intelCommitProjectionLifecycle(ctx, recordID, p.RecordID, record, result, p.ChannelID, p.ReviewerUserID)
	if err != nil {
		return err
	}

	// The lifecycle transaction can write a recovery promote edge even when
	// this particular projection was verified and needs no post-publish
	// fan-out, so give the relay one best-effort hint after every successful
	// metadata commit.
	intelTriggerPipelineOutbox()

	intelMaybeAutoPromoteStudio(ctx, recordID, p.RecordID, record, result)
	intelMaybeEnqueueRegeneration(ctx, record, result)

	return nil
}

// intelMaybeAutoPromoteStudio implements ADR-076 Amendment 1: auto-promote
// high-confidence extracted records to Studio jobs for editorial generation.
// Gated by the studio.auto_promote_intel_records system setting (default
// false) and the intel.extraction_confidence_auto threshold. Only records
// whose promoter returned ContentID=uuid.Nil are eligible — that signals a
// projection-table write (Approach B) where Studio owns the editorial
// contents row. The guide_content promoter returns a real ContentID (it
// writes contents directly) and is skipped.
func intelMaybeAutoPromoteStudio(ctx context.Context, recordID pgtype.UUID, recordIDStr string, record gen.IntelRecord, result IntelPromoteResult) {
	if intelStudioAutoPromote == nil || result.ContentID != uuid.Nil {
		return
	}

	if appSettings == nil || !appSettings.GetBoolOr(ctx, "studio.auto_promote_intel_records", false) {
		return
	}

	autoThreshold := appSettings.GetFloatOr(ctx, "intel.extraction_confidence_auto", 0.85)
	if float64(record.ConfidenceOverall) < autoThreshold {
		return
	}

	if err := intelStudioAutoPromote.AutoPromoteIntelRecord(ctx, recordID, record.EntityType, record.Extracted); err != nil {
		// Non-fatal: the record is already 'extracted' and can be manually
		// promoted via the admin review UI.
		slog.Warn("task:intel:promote: auto-promote to studio failed", "record_id", recordIDStr, "entity_type", record.EntityType, "error", err)

		return
	}

	slog.Info("task:intel:promote: auto-promoted to studio", "record_id", recordIDStr, "entity_type", record.EntityType, "confidence", record.ConfidenceOverall)
}

// intelMaybeEnqueueRegeneration implements ADR-076 Amendment 2: when a
// promoter returned an existing ContentID (guide_content direct promotion or
// a projection table with a guide_id link), request a content body
// regeneration from the latest extraction so the narrative content stays in
// sync with the structured data.
func intelMaybeEnqueueRegeneration(ctx context.Context, record gen.IntelRecord, result IntelPromoteResult) {
	if result.ContentID == uuid.Nil || (result.Action != "created" && result.Action != "updated") {
		return
	}

	if appSettings == nil || !appSettings.GetBoolOr(ctx, "agent.regenerate_content_on_promote", false) {
		return
	}

	if taskEnqueuer == nil {
		return
	}

	regenPayload, err := json.Marshal(map[string]string{
		"content_id":      result.ContentID.String(),
		"intel_record_id": record.ID.String(),
	})
	if err != nil {
		return
	}

	if qerr := taskEnqueuer.Enqueue(TypeContentRegenerateFromSource, regenPayload); qerr != nil {
		slog.Warn("task:intel:promote: enqueue content regeneration failed", "record_id", record.ID, "content_id", result.ContentID, "error", qerr)
	}
}

// intelPostPublishSearchEntityType maps an intelligence entity type to the
// search-index entity type owned by its projection. The empty string means
// the projection has no first-class/backing search synchronization beyond a
// content-backed row. Visa and university-course rows are not first-class
// search documents, but the search task treats those backing entity types as
// wiki-dependent fan-out triggers.
func intelPostPublishSearchEntityType(entityType string) string {
	switch entityType {
	case intelEntityScholarship, intelEntityWikiPage, intelEntityCredentialPathway, intelEntityLanguageTestRequirement:
		return entityType
	case intelEntityVisa:
		return "visa_route"
	case "university_course":
		return "course"
	case "university":
		return entityTypeSpace
	case "housing":
		return "housing_guide"
	default:
		return ""
	}
}

// HandleIntelPostPublish performs the post-promotion fan-out: Meilisearch
// indexing, RAG embedding generation, and domain event publication
// (Section 4, step 8). The event type and entity_type are derived from
// the payload's EntityType field so the same handler serves all domains.
func HandleIntelPostPublish(ctx context.Context, t *asynq.Task) error {
	defer recoverPanic("TypeIntelPostPublish")
	slog.Info("task:intel:post_publish")

	if intelEventPublisher == nil {
		// The durable edge promises domain-event fan-out as well as indexing.
		// Treat missing wiring as retryable misconfiguration rather than
		// silently dropping the entire post-publish edge.
		return errors.New("task:intel:post_publish: event publisher not wired")
	}

	var p intelPostPublishPayload
	if err := parsePayloadOrSkip(t, &p); err != nil {
		return err
	}

	domainID, err := scanUUID(p.DomainID)
	if err != nil {
		return fmt.Errorf("task:intel:post_publish: domain_id: %w", err)
	}

	// Publish the {entity_type}.published domain event. Downstream consumers
	// (Meilisearch indexer, RAG embedding generator, notification fan-out)
	// subscribe to this event and perform their respective side-effects.
	evtType := p.EntityType + ".published"
	evtPayload, _ := json.Marshal(map[string]interface{}{
		"domain_id":   domainID.String(),
		"entity_type": p.EntityType,
		"record_id":   p.RecordID,
		"content_id":  p.ContentID,
	})

	if err := intelEventPublisher.Publish(ctx, events.DomainEvent{
		Type:       evtType,
		EntityType: p.EntityType,
		EntityID:   uuidPtr(domainID),
		Payload:    evtPayload,
		OccurredAt: time.Now().UTC(),
	}); err != nil {
		return fmt.Errorf("task:intel:post_publish: publish event: %w", err)
	}

	slog.Info("task:intel:post_publish: event published", "entity_type", p.EntityType, "domain_id", domainID.String())

	// Index the projection through the durable post-publish edge rather than
	// inside the promoter. This keeps fire-and-forget search writes from
	// leaking a stale intermediate projection when ingestion advanced while
	// the promoter was running. Search-index tasks are idempotent because the
	// indexer re-reads canonical row state, so retry duplication converges.
	var fanoutErr error

	if searchEntityType := intelPostPublishSearchEntityType(p.EntityType); searchEntityType != "" {
		if err := EnqueueSearchIndexSyncE(ctx, searchEntityType, domainID); err != nil {
			fanoutErr = errors.Join(fanoutErr, err)
		}
	}

	// When the promoter wrote a real contents row (guide_content domains or
	// a scholarship guide), sync it into the content side-effects — §69
	// scoped-retrieval amendment: every publish transition must re-index,
	// not just those flowing through the HTTP update handler. Without this,
	// intel-promoted contents never reach Meilisearch, the RAG embedding
	// store, or the author's AT-protocol projection. Projection-table domains
	// without a contents row (ContentID unset) skip this half — Studio owns
	// their contents row lifecycle.
	if p.ContentID != "" && p.ContentID != uuid.Nil.String() {
		if contentID, cerr := scanUUID(p.ContentID); cerr == nil {
			if err := EnqueueSearchIndexSyncE(ctx, entityTypeContent, contentID); err != nil {
				fanoutErr = errors.Join(fanoutErr, err)
			}

			if err := EnqueueContentEmbeddingE(ctx, contentID); err != nil {
				fanoutErr = errors.Join(fanoutErr, err)
			}

			if err := EnqueueAtprotoPublishContentE(ctx, contentID); err != nil {
				fanoutErr = errors.Join(fanoutErr, err)
			}
		} else {
			slog.Warn("task:intel:post_publish: bad content_id, skipping index fan-out", "content_id", p.ContentID, "error", cerr)
		}
	}

	if fanoutErr != nil {
		return fmt.Errorf("task:intel:post_publish: enqueue fan-out: %w", fanoutErr)
	}

	return nil
}

// uuidPtr converts a pgtype.UUID to a google/uuid.UUID for the DomainEvent
// EntityID field. Returns uuid.Nil if the input is invalid.
func uuidPtr(id pgtype.UUID) uuid.UUID {
	if !id.Valid {
		return uuid.Nil
	}

	u, err := uuid.FromBytes(id.Bytes[:])
	if err != nil {
		return uuid.Nil
	}

	return u
}

// HandleIntelNotifyDiscoveries fans out discovery notifications to followers
// of the promoted entity's geo spaces (Section 4, step 9). The entity_type
// from the payload determines which domain table to load from to resolve
// the geo space id. For domains without a country_space_id (e.g. pure
// guide content types), the discovery event is still emitted with an
// empty geo_space_id so the notification system can decide whether to
// fan out.
func HandleIntelNotifyDiscoveries(ctx context.Context, t *asynq.Task) error {
	defer recoverPanic("TypeIntelNotifyDiscoveries")
	slog.Info("task:intel:notify_discoveries")

	if intelStores == nil || intelEventPublisher == nil {
		slog.Warn("task:intel:notify_discoveries: dependencies not wired, skipping")
		return nil
	}

	// Two payload shapes arrive on this task type:
	//   - legacy direct-enqueue tasks {domain_id, entity_type}
	//   - DomainEvent {entity_id, entity_type, type} — the AsynqEventPublisher
	//     bridge translates every published domain event into a notify task
	// The handler resolves the domain id from whichever field is populated.
	var p struct {
		DomainID   string          `json:"domain_id"`
		EntityID   string          `json:"entity_id"`
		EntityType string          `json:"entity_type"`
		EventType  string          `json:"type"`
		Payload    json.RawMessage `json:"payload"`
	}

	if err := parsePayloadOrSkip(t, &p); err != nil {
		return err
	}
	// .discovered events are this handler's own output — re-fanning them
	// out would loop the task on itself. The AsynqEventPublisher bridge
	// routes them to intel:discovery_fanout instead, but guard anyway in
	// case one is enqueued directly.
	if strings.HasSuffix(p.EventType, ".discovered") {
		return nil
	}

	// Forward content_id from the .published event payload so the
	// .discovered event carries the slug-resolvable row the fan-out
	// notification links to. Absent on legacy direct-enqueue payloads.
	contentID := ""
	if len(p.Payload) > 0 {
		var inner struct {
			ContentID string `json:"content_id"`
		}
		if err := json.Unmarshal(p.Payload, &inner); err == nil {
			contentID = inner.ContentID
		}
	}

	domainIDStr := p.DomainID
	if domainIDStr == "" {
		domainIDStr = p.EntityID
	}

	if domainIDStr == "" {
		// An entity-less event has nothing to resolve — nothing a retry
		// can heal, so this is a skip, not a failure.
		slog.Warn("task:intel:notify_discoveries: payload has no domain_id/entity_id, skipping")
		return nil
	}

	domainID, err := scanUUID(domainIDStr)
	if err != nil {
		return fmt.Errorf("task:intel:notify_discoveries: domain_id: %w: %w", err, asynq.SkipRetry)
	}
	// Resolve the geo space id for the promoted entity. For scholarships
	// (and other domains with a country_space_id column), load the row
	// and extract the space id. For domains without a structured table
	// (pure guide content types), the geo space is not directly available
	// — the discovery event is emitted with an empty geo_space_id and the
	// notification system can resolve followers via the country field in
	// the payload if needed.
	geoSpaceID := ""
	country := ""

	switch p.EntityType {
	case intelEntityScholarship:
		s, err := intelStores.GetScholarship(ctx, domainID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				// Entity was deleted between publish and notify — nothing
				// to fan out on, and retries won't heal it.
				slog.Warn("task:intel:notify_discoveries: scholarship no longer exists, skipping", "domain_id", domainID.String())
				return nil
			}

			return fmt.Errorf("task:intel:notify_discoveries: load scholarship: %w", err)
		}

		if s.CountrySpaceID.Valid {
			geoSpaceID = s.CountrySpaceID.String()
		}

		country = s.Country
	default:
		// For non-scholarship domains, the discovery event is emitted
		// without a geo space id. The notification system can resolve
		// followers via the country in the payload if the domain promoter
		// stamps it. This is a graceful degradation — notifications are
		// best-effort, not a hard dependency.
		slog.Info("task:intel:notify_discoveries: no geo space resolver for entity type, emitting generic discovery", "entity_type", p.EntityType, "domain_id", domainID.String())
	}

	// Publish the {entity_type}.discovered event with the geo space id and
	// content id so the discovery fan-out can resolve space followers and
	// link the notification to the published content row.
	evtPayload, _ := json.Marshal(map[string]interface{}{
		"domain_id":        domainID.String(),
		"entity_type":      p.EntityType,
		"country_space_id": geoSpaceID,
		"country":          country,
		"content_id":       contentID,
	})
	if err := intelEventPublisher.Publish(ctx, events.DomainEvent{
		Type:       p.EntityType + ".discovered",
		EntityType: p.EntityType,
		EntityID:   uuidPtr(domainID),
		Payload:    evtPayload,
		OccurredAt: time.Now().UTC(),
	}); err != nil {
		return fmt.Errorf("task:intel:notify_discoveries: publish event: %w", err)
	}

	slog.Info("task:intel:notify_discoveries: discovery event published", "entity_type", p.EntityType, "domain_id", domainID.String(), "country_space_id", geoSpaceID)

	return nil
}

// HandleIntelDiscoveryFanout consumes {entity}.discovered DomainEvents and
// creates intel.discovery notifications for followers of the entity's geo
// space (§35, CAVEAT-016 fix). It is the terminal consumer the
// AsynqEventPublisher bridge routes .discovered events to —
// notify_discoveries cannot consume its own output without looping, so the
// bridge directs them here. Recipients are deduped on an existing unread
// notification for the same entity and capped by
// intel.discovery_fanout.max_recipients.
func HandleIntelDiscoveryFanout(ctx context.Context, t *asynq.Task) error {
	defer recoverPanic("TypeIntelDiscoveryFanout")
	slog.Info("task:intel:discovery_fanout")

	if intelDiscoveryDeps == nil || intelDiscoveryNotify == nil {
		slog.Warn("task:intel:discovery_fanout: dependencies not wired, skipping")
		return nil
	}

	var evt events.DomainEvent
	if err := parsePayloadOrSkip(t, &evt); err != nil {
		return err
	}

	var p struct {
		DomainID       string `json:"domain_id"`
		CountrySpaceID string `json:"country_space_id"`
		Country        string `json:"country"`
		ContentID      string `json:"content_id"`
	}
	if err := json.Unmarshal(evt.Payload, &p); err != nil {
		return fmt.Errorf("task:intel:discovery_fanout: event payload: %w", err)
	}

	// Resolve the follower cohort's space. Projection-table domains carry
	// country_space_id in the event; content-projection domains leave it
	// empty and we fall back to the contents row's geo_space_id.
	var spaceID pgtype.UUID

	if p.CountrySpaceID != "" {
		var serr error
		if spaceID, serr = scanUUID(p.CountrySpaceID); serr != nil {
			slog.Warn("task:intel:discovery_fanout: bad country_space_id, ignoring", "value", p.CountrySpaceID, "error", serr)
		}
	}

	actionURL := "/sources"

	if p.ContentID != "" && p.ContentID != uuid.Nil.String() {
		if cid, cerr := scanUUID(p.ContentID); cerr == nil {
			if row, rerr := intelDiscoveryDeps.GetContentByID(ctx, cid); rerr == nil {
				if row.Slug != "" {
					actionURL = rssmodel.LinkPathFor(row.ContentType) + row.Slug
				}

				if !spaceID.Valid && row.GeoSpaceID.Valid {
					spaceID = row.GeoSpaceID
				}
			}
		}
	}

	if !spaceID.Valid {
		slog.Info("task:intel:discovery_fanout: no geo space resolved, nothing to fan out", "entity_type", evt.EntityType, "domain_id", p.DomainID)
		return nil
	}

	domainID, err := scanUUID(p.DomainID)
	if err != nil {
		return fmt.Errorf("task:intel:discovery_fanout: domain_id: %w", err)
	}

	maxRecipients := int32(200)
	if appSettings != nil {
		maxRecipients = int32(appSettings.GetIntOr(ctx, "intel.discovery_fanout.max_recipients", 200)) // #nosec G115 — bounded by the settings Min/Max
	}

	followerIDs, err := intelDiscoveryDeps.ListSpaceFollowerIDs(ctx, "space", spaceID, maxRecipients)
	if err != nil {
		return fmt.Errorf("task:intel:discovery_fanout: list followers: %w", err)
	}

	if len(followerIDs) == 0 {
		return nil
	}

	label := strings.ReplaceAll(evt.EntityType, "_", " ")
	title := "New " + label
	if p.Country != "" {
		title += " in " + p.Country
	}

	body := "A new " + label + " was discovered"
	if p.Country != "" {
		body += " for " + p.Country
	}
	body += "."

	zero := pgtype.UUID{}
	notified := 0

	for _, recipient := range followerIDs {
		// Dedup: a re-crawl that re-publishes the same entity must not spam
		// a follower who still has the earlier notification unread.
		unread, uerr := intelDiscoveryNotify.HasUnreadNotification(ctx, recipient, "intel.discovery", evt.EntityType, domainID)
		if uerr == nil && unread {
			continue
		}

		if cerr := intelDiscoveryNotify.CreateNotification(ctx, recipient, "intel.discovery", "system", zero, evt.EntityType, domainID, title, body, actionURL); cerr != nil {
			slog.Warn("task:intel:discovery_fanout: create notification failed", "recipient", recipient, "error", cerr)

			continue
		}

		notified++
	}

	slog.Info("task:intel:discovery_fanout: notified followers", "entity_type", evt.EntityType, "domain_id", p.DomainID, "followers", len(followerIDs), "notified", notified)

	return nil
}

// HandleIntelRefreshFreshness is the cron entry point for freshness decay.
// It decays freshness scores for stale intel records based on their
// last_verified_at timestamp and re-enqueues fetch_source for sources
// whose content is overdue (Section 4, maintenance).
// // The freshness score is computed via services.FreshnessScore based on the
// record's last_verified_at age. When the score drops to 40 or below, the
// record is marked stale and the source is re-enqueued for a re-crawl.
func HandleIntelRefreshFreshness(ctx context.Context, _ *asynq.Task) error {
	defer recoverPanic("TypeIntelRefreshFreshness")
	slog.Info("task:intel:refresh_freshness")

	if intelStores == nil {
		slog.Warn("task:intel:refresh_freshness: store not wired, skipping")
		return nil
	}

	// No payload — processes all stale records for the default platform.
	// Per ADR-112 Amendment 2, all intelligence data is platform-scoped. The
	// cron runs per-platform; in a single-platform deployment the default platform
	// is used. Multi-platform deployments would enqueue one refresh task per
	// platform.
	stale, err := intelStores.ListStaleIntelRecords(ctx, 500)
	if err != nil {
		return fmt.Errorf("task:intel:refresh_freshness: list stale: %w", err)
	}

	now := time.Now()
	reEnqueuedSources := make(map[string]bool) // dedup channel/source re-enqueue
	policies := make(map[string]string)        // per-entity-type decay policy cache

	for _, record := range stale {
		if !record.SourceID.Valid {
			continue
		}

		// Compute the decayed freshness score from last_verified_at, using
		// the record's domain decay policy (audit B11: the seeded
		// intel.<domain>.freshness_decay_policy settings were previously
		// dead config — every record decayed on the same hardcoded curve).
		policy, ok := policies[record.EntityType]
		if !ok {
			policy = intelFreshnessPolicy(ctx, record.EntityType)
			policies[record.EntityType] = policy
		}

		newScore := int32(services.FreshnessScoreWithPolicy(record.LastVerifiedAt.Time, now, policy)) // #nosec

		// Update the record's freshness score. The store method
		// automatically transitions status to 'stale' when score <= 40.
		if err := intelStores.UpdateIntelRecordFreshness(ctx, gen.UpdateIntelRecordFreshnessParams{
			ID:             record.ID,
			FreshnessScore: newScore,
		}); err != nil {
			slog.Error("task:intel:refresh_freshness: update freshness failed", "record_id", record.ID.String(), "error", err)
			continue
		}

		// Re-enqueue the crawl that owns the stale record (deduped — only
		// once per channel/source per freshness cycle, even when multiple
		// records are stale). Channel-stamped raw documents must refresh their
		// own channel: falling back to the source's default channel would crawl
		// the wrong document for multi-channel sources. Legacy rows without a
		// channel stamp keep the fetch_source compatibility path.
		crawlKey := "source:" + record.SourceID.String()
		taskType := TypeIntelFetchSource

		var payload []byte

		if record.RawDocumentID.Valid {
			rawDoc, docErr := intelStores.GetIntelRawDocument(ctx, record.RawDocumentID)
			if docErr != nil && !errors.Is(docErr, pgx.ErrNoRows) {
				slog.Warn("task:intel:refresh_freshness: load raw document for channel resolution failed", "record_id", record.ID.String(), "raw_doc_id", record.RawDocumentID.String(), "error", docErr)
			}

			if docErr == nil && rawDoc.ChannelID.Valid {
				crawlKey = "channel:" + rawDoc.ChannelID.String()
				taskType = TypeIntelFetchChannel
				payload = marshalPayload(intelChannelPayload{
					Version:   intelPayloadVersion,
					SourceID:  record.SourceID.String(),
					ChannelID: rawDoc.ChannelID.String(),
				})
			}
		}

		if payload == nil {
			taskType = TypeIntelFetchSource
			payload = marshalPayload(intelSourcePayload{
				Version:  intelPayloadVersion,
				SourceID: record.SourceID.String(),
			})
		}

		if payload != nil && !reEnqueuedSources[crawlKey] {
			reEnqueuedSources[crawlKey] = true

			enqueueIntel(taskType, payload)
		}
	}

	slog.Info("task:intel:refresh_freshness: processed", "stale_records", len(stale), "re-enqueued_sources", len(reEnqueuedSources))

	return nil
}

// HandleIntelRetryFailedSource is the manual control-panel trigger that
// re-enqueues fetch_source for a source whose last crawl failed
// (Section 4, maintenance).
func HandleIntelRetryFailedSource(ctx context.Context, t *asynq.Task) error {
	defer recoverPanic("TypeIntelRetryFailedSource")
	slog.Info("task:intel:retry_failed_source")

	if intelSourcesStore == nil {
		slog.Warn("task:intel:retry_failed_source: source store not wired, skipping")
		return nil
	}

	var p intelSourcePayload
	if err := parsePayloadOrSkip(t, &p); err != nil {
		return err
	}

	sourceID, err := scanUUID(p.SourceID)
	if err != nil {
		return fmt.Errorf("task:intel:retry_failed_source: %w", err)
	}
	// Verify the source exists before re-enqueuing the fetch.
	if _, err := intelSourcesStore.Get(ctx, sourceID); err != nil {
		return fmt.Errorf("task:intel:retry_failed_source: get source: %w", err)
	}

	payload := marshalPayload(intelSourcePayload{
		Version:  intelPayloadVersion,
		SourceID: p.SourceID,
	})
	if payload != nil {
		enqueueIntel(TypeIntelFetchSource, payload)
	}

	return nil
}

// HandleIntelReprobeDeadChannels is the periodic dead-channel re-check
// (Section 11, intel:reprobe_dead_channels — every 6h). It selects
// circuit-breaker-disabled channels (enabled=false AND
// disabled_by='circuit_breaker' — operator ('admin') and legal ('license')
// disables are never touched), re-runs the real fetch path under the
// standard preflight gate, and re-enables the channel on success. A lifted
// bot wall, a restored feed, or a revived endpoint resurrects the channel
// instead of leaving it dead until manual resubmission; a still-dead
// channel is left disabled with its error noted.
// // The re-check is a health probe, not a crawl — no raw document is
// persisted, so the changed-content baseline and next scheduled crawl are
// untouched. Batch bounded by intel.reprobe_dead_channels_batch (default
// 10); 0 disables the sweep.
func HandleIntelReprobeDeadChannels(ctx context.Context, _ *asynq.Task) error {
	defer recoverPanic("TypeIntelReprobeDeadChannels")
	slog.Info("task:intel:reprobe_dead_channels")

	if intelSourcesStore == nil || intelFetcher == nil || intelPreflight == nil {
		slog.Warn("task:intel:reprobe_dead_channels: dependencies not wired, skipping")
		return nil
	}

	batchSize := 10
	if appSettings != nil {
		batchSize = appSettings.GetIntOr(ctx, "intel.reprobe_dead_channels_batch", 10)
	}
	if batchSize <= 0 {
		return nil
	}

	dead, err := intelSourcesStore.ListDisabledChannels(ctx, int32(batchSize)) // #nosec
	if err != nil {
		return fmt.Errorf("task:intel:reprobe_dead_channels: list disabled: %w", err)
	}

	revived, stillDead := 0, 0
	deadSources := make(map[string]bool)

	for _, ch := range dead {
		src, err := intelSourcesStore.Get(ctx, ch.SourceID)
		if err != nil || !src.Enabled || src.Status != "active" || verifySkipSource(src) {
			// Same gate as ListDueChannels + probe_verify: the channel's
			// fate follows its parent. Inactive/disabled sources stay
			// out of the crawl set entirely; verify-exempt types
			// (video_channel, non-auto manual) own their channels'
			// lifecycle outside the intel fetch path.
			continue
		}

		if !intelChannelConfigured(ctx, ch, src) {
			// A breaker-disabled channel whose provider_config can't produce
			// a working fetch can't prove liveness either way — mark the
			// source so a fully-dead source still gets probe_verify, which
			// materializes a correctly-configured replacement channel.
			deadSources[ch.SourceID.String()] = true
			continue
		}

		// Health probe through the same gate a scheduled crawl would hit:
		// crawl lock, rate limit, license, robots.txt. Preflight records
		// its own failures on the channel row; the fetch failure is noted
		// via classifyChannelFetchFailure's no-counter branches — the
		// channel stays disabled but keeps a fresh last_error_message.
		if err := intelChannelPreflightCheck(ctx, ch, src, intelFetchOpts{}); err != nil {
			// Preflight blocks (rate limit, robots, license) are "couldn't
			// try", not proof of death — they don't feed the source-level
			// re-probe set.
			stillDead++
			slog.Info("task:intel:reprobe_dead_channels: preflight blocked", "channel_id", ch.ID.String(), "error", err)
			continue
		}

		result, err := intelFetcher.Fetch(ctx, src, ch)
		if err != nil {
			stillDead++
			deadSources[ch.SourceID.String()] = true
			intelReleaseChannelLock(ctx, ch.ID.String(), "")
			if fetcher.ClassifyFetchError(err) == fetcher.FailureBlocked {
				wallSecs := 21600
				if appSettings != nil {
					wallSecs = appSettings.GetIntOr(ctx, "intel.wall_episode_secs", 21600)
				}
				_ = intelSourcesStore.NoteChannelWall(ctx, ch.ID, "reprobe: "+err.Error(), int32(min(wallSecs, math.MaxInt32))) // #nosec G115 -- clamped to MaxInt32
			} else {
				_ = intelSourcesStore.NoteChannelError(ctx, gen.NoteIntelChannelErrorParams{
					ID:               ch.ID,
					LastErrorMessage: strPtr(fmt.Sprintf("reprobe: %v", err)),
				})
			}
			slog.Info("task:intel:reprobe_dead_channels: still dead", "channel_id", ch.ID.String(), "error", err)
			continue
		}

		intelReleaseChannelLock(ctx, ch.ID.String(), "")

		// Any completed fetch — including a conditional-GET 304 — proves
		// the endpoint is alive. Stamp the success first (resets the
		// circuit-breaker, clears blocked_reason), then flip enabled — a
		// crash between the two leaves a disabled-but-healthy row the next
		// sweep retries, not an enabled row carrying stale failure state.
		_ = intelSourcesStore.UpdateChannelCrawlStatus(ctx, gen.UpdateIntelChannelCrawlStatusParams{
			ID:      ch.ID,
			Success: true,
		})

		if err := intelSourcesStore.UpdateChannelEnabled(ctx, ch.ID, true); err != nil {
			slog.Warn("task:intel:reprobe_dead_channels: re-enable failed", "channel_id", ch.ID.String(), "error", err)
			continue
		}

		revived++
		slog.Info("task:intel:reprobe_dead_channels: channel revived", "channel_id", ch.ID.String(), "via", result.ViaMethod)
	}

	// Self-heal, second stage: a still-dead channel re-checks its *existing*
	// method — but a dead RSS channel whose site now serves JSON-LD (or a
	// sitemap, or a feed under a new path) needs method re-detection, which
	// only the probe knows. When a source has zero enabled channels left,
	// enqueue intel:probe_verify: the deep verify re-detects what the site
	// offers and materializes replacement channels (deduped on entry_url —
	// idempotent, so re-runs create nothing).
	for sourceIDStr := range deadSources {
		sourceID, err := scanUUID(sourceIDStr)
		if err != nil {
			continue
		}

		siblings, err := intelSourcesStore.ListChannels(ctx, sourceID)
		if err != nil {
			slog.Warn("task:intel:reprobe_dead_channels: list siblings failed", "source_id", sourceIDStr, "error", err)
			continue
		}

		enabled := 0
		for _, s := range siblings {
			// Only schedulable channels count — an enabled manual/email/
			// oneshot channel ingests nothing by itself, so a source whose
			// only live channel is manual still has a dead crawlable
			// surface and deserves the method re-detection probe. Same
			// method exclusion as ListDueIntelChannels.
			if s.Enabled && intelSchedulableMethod(s.CrawlMethod) {
				enabled++
			}
		}
		if enabled > 0 {
			continue
		}

		payload := marshalPayload(intelSourcePayload{
			Version:  intelPayloadVersion,
			SourceID: sourceIDStr,
		})
		if payload != nil {
			enqueueIntel(TypeIntelProbeVerify, payload)
			slog.Info("task:intel:reprobe_dead_channels: enqueued source re-probe", "source_id", sourceIDStr)
		}
	}

	slog.Info("task:intel:reprobe_dead_channels: done", "candidates", len(dead), "revived", revived, "still_dead", stillDead, "reprobed_sources", len(deadSources))

	return nil
}

// EnqueueIntelFetchChannel builds and enqueues an intel:fetch_channel task
// for a single channel — used by the admin channel-crawl endpoint and any
// future control-panel trigger that needs an immediate per-channel fetch.
// Mirrors EnqueueIntelProbeVerify (intel_probe.go).
func (e *Enqueuer) EnqueueIntelFetchChannel(channelID, sourceID string) error {
	payload, err := json.Marshal(intelChannelPayload{
		Version:   intelPayloadVersion,
		ChannelID: channelID,
		SourceID:  sourceID,
	})
	if err != nil {
		return err
	}

	return e.Enqueue(TypeIntelFetchChannel, payload)
}

// ---------------------------------------------------------------------------
// Per-domain settings helpers (audit B11/B12)
// ---------------------------------------------------------------------------

// intelEntityDomainAliases maps intel_records.entity_type values to the
// domain key used by the seeded per-domain settings when they differ
// (e.g. records store 'job'/'credential_pathways' but the seeds are
// 'intel.jobs.*' / 'intel.credential.*').
var intelEntityDomainAliases = map[string]string{
	"credential_pathways": "credential",
}

// intelDomainKeyCandidates returns the domain-key candidates for an
// entity_type, in precedence order: the entity_type itself, a known alias,
// then the naive plural ('job' → 'jobs', matching the intel.jobs.* seeds).
func intelDomainKeyCandidates(entityType string) []string {
	out := []string{entityType}

	if alias, ok := intelEntityDomainAliases[entityType]; ok {
		out = append(out, alias)
	}

	out = append(out, entityType+"s")

	return out
}

// intelDomainEnabled reports whether promotion is enabled for the record's
// domain. A domain is disabled when ANY candidate key is explicitly false;
// missing keys default to enabled so un-seeded entity types keep working.
func intelDomainEnabled(ctx context.Context, entityType string) bool {
	if appSettings == nil {
		return true
	}

	for _, domain := range intelDomainKeyCandidates(entityType) {
		if !appSettings.GetBoolOr(ctx, "intel."+domain+".enabled", true) {
			return false
		}
	}

	return true
}

// intelFreshnessPolicy resolves the record's domain decay policy
// (slow/normal/fast). It tries the canonical per-domain key
// 'intel.<domain>.freshness_decay_policy' first, then the legacy
// 'intel.freshness_decay_<domain>' form (the seeded scholarship key uses
// it). Returns "normal" when unset.
func intelFreshnessPolicy(ctx context.Context, entityType string) string {
	if appSettings == nil {
		return "normal"
	}

	for _, domain := range intelDomainKeyCandidates(entityType) {
		if v := appSettings.GetStringOr(ctx, "intel."+domain+".freshness_decay_policy", ""); v != "" {
			return v
		}
	}

	for _, domain := range intelDomainKeyCandidates(entityType) {
		if v := appSettings.GetStringOr(ctx, "intel.freshness_decay_"+domain, ""); v != "" {
			return v
		}
	}

	return "normal"
}
