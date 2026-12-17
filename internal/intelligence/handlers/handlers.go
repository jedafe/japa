// Package handlers implements the 12 HTTP handlers for the Intelligence
// System API surface (/api/v1/intel/*). The handlers are thin: read
// operations call the intelligence stores directly, while write operations
// (follow/unfollow, save/unsave) delegate to the existing follows and
// scholarships services so the radar reuses the established polymorphic
// follow table and saved-scholarship tracker rather than introducing
// parallel tables.
// // Ref: docs/superpowers/specs/2026-08-12-japa-intelligence-system-design.md
package handlers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"sync/atomic"

	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/valkey-io/valkey-go/valkeycompat"

	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/follows"
	"github.com/jedafe/japa/internal/intelligence/pipeline"
	"github.com/jedafe/japa/internal/intelligence/probe"
	"github.com/jedafe/japa/internal/intelligence/sources"
	"github.com/jedafe/japa/internal/intelligence/stores"
	"github.com/jedafe/japa/internal/literals"
	"github.com/jedafe/japa/internal/reports"
	"github.com/jedafe/japa/internal/scholarships"
	"github.com/jedafe/japa/internal/tags"
	"github.com/jedafe/japa/internal/worker"
)

// TaskIntelPromote is the Asynq task name the review-approve handler
// enqueues to promote an approved record (spec §647, route catalog §2237).
const TaskIntelPromote = worker.TypeIntelPromote

// TaskIntelFetchSource is the Asynq task name the crawl-now handler
// enqueues to trigger an immediate fetch of a source (INTEL-011 fix).
// Mirrors worker.TypeIntelFetchSource without importing the worker package.
const TaskIntelFetchSource = "intel:fetch_source"

// TaskVideoSyncChannels is the Asynq task name enqueued when a video_channel
// source is approved so the first channel sync runs immediately rather than
// waiting for the hourly cron (§106 channel-sync amendment).
// Mirrors worker.TypeVideoSyncChannels without importing the worker package.
const TaskVideoSyncChannels = "video:sync_channels"

// TaskIntelFetchChannel is the Asynq task name the admin channel-crawl
// endpoint enqueues to trigger an immediate fetch of a single channel
// (intel-channels Phase 1, spec §5). Mirrors worker.TypeIntelFetchChannel
// without importing the worker package.
const TaskIntelFetchChannel = "intel:fetch_channel"

// TaskIntelProbeVerify is the Asynq task name the admin re-probe endpoint
// enqueues to re-run the deep verify probe and re-materialize a source's
// channels (intel-channels Phase 1, spec §5). Mirrors
// worker.TypeIntelProbeVerify without importing the worker package.
const TaskIntelProbeVerify = "intel:probe_verify"

// TaskReportNotifyAdmin is the Asynq task name the source-report handler
// enqueues so moderators with reports.review are notified of a new report —
// the same fan-out the content/comment/user report handlers run (Section 51).
// Mirrors worker.TypeReportNotifyAdmin without importing the worker package.
const TaskReportNotifyAdmin = "report:notify_admin"

// SettingsReader is the minimal interface the handlers need to read
// system_settings at runtime (Rule 3, INTEL-016). Defining it locally
// avoids an import cycle on internal/config.
type SettingsReader interface {
	GetIntOr(ctx context.Context, key string, fallback int) int
	GetStringOr(ctx context.Context, key, fallback string) string
}

// videoStore is the small surface of the video store needed for source item
// feeds that include linked video sources (v2 source directory, Task 3).
type videoStore interface {
	ListBySourceID(ctx context.Context, sourceID pgtype.UUID, limit, offset int32) ([]gen.VideoSource, int64, error)
	// ListItemsBySourceID returns the same rows enriched with the author's
	// username and the published content slug, so item cards link to the
	// in-app video page (/video/{slug} or /video/{id}) instead of the raw
	// external video URL (§106). sortMode is the source item feed sort
	// (latest|popular|discussed|upvoted).
	ListItemsBySourceID(ctx context.Context, sourceID pgtype.UUID, sortMode string, limit, offset int32) ([]gen.ListVideoSourceItemsBySourceIDRow, int64, error)
	// GetChannelUsernameBySourceID returns the channel account username
	// behind a video_channel source (used to link the claim form, §106).
	GetChannelUsernameBySourceID(ctx context.Context, sourceID pgtype.UUID) (string, error)
}

// contentStore is the small surface of the content service needed for source
// item feeds that include linked comparison contents. sortMode is the source
// item feed sort (latest|popular|discussed|upvoted).
type contentStore interface {
	ListComparisonContentsBySourceID(ctx context.Context, sourceID pgtype.UUID, sortMode string, limit, offset int32) ([]gen.ListComparisonContentsBySourceIDRow, int64, error)
}

// reportService creates a user report for an entity (content, source, etc).
// *reports.Service satisfies this interface.
type reportService interface {
	CreateReport(ctx context.Context, reporterUserID pgtype.UUID, input reports.CreateReportInput) (gen.ContentReport, error)
}

// tagService resolves and creates directory tags from source keywords so
// keyword chips can link to /tags/{slug} without 404ing.
type tagService interface {
	ResolveTagSlugs(ctx context.Context, slugs []string) ([]gen.GetTagsBySlugsRow, error)
	CreateTag(ctx context.Context, input tags.CreateTagInput) (gen.CreateTagRow, error)
}

// previewProber is the surface of *probe.Prober the probe endpoint needs —
// satisfied by the concrete Prober (wired via SetProber) and by test stubs
// injected directly in package tests.
type previewProber interface {
	Preview(ctx context.Context, rawURL, kind string, categories []string) (probe.Report, error)
}

// sourceDecisionNotifier notifies a source's proposer of the approve/reject
// verdict so a public proposal is not a dead end for the submitter.
// Implemented by an adapter over notifications.Service at server wiring;
// nil disables proposer notifications (tests).
type sourceDecisionNotifier interface {
	NotifySourceDecision(ctx context.Context, proposerID pgtype.UUID, sourceName, slug string, approved bool)
}

// Handlers exposes the /api/v1/intel/* HTTP routes.
type Handlers struct {
	intelStores  *stores.Store
	intelSources *sources.Service
	followsSvc   *follows.Service
	scholarSvc   *scholarships.Service
	asynqClient  *asynq.Client          // enqueues intel:promote on review approve (BUG-003)
	settings     SettingsReader         // system_settings reader (INTEL-016); nil → hardcoded defaults
	videos       videoStore             // optional; enables video source item feeds
	contents     contentStore           // optional; enables comparison source item feeds
	reportSvc    reportService          // optional; creates source reports from the detail page
	tagSvc       tagService             // optional; ensures source keyword tags exist
	prober       previewProber          // optional; enables POST /sources/probe (intel-channels §2)
	rdb          valkeycompat.Cmdable   // optional; probe quota counter (jc:intel:probe_quota:{user_id})
	lit          literalResolver        // nil disables literal resolution (§14)
	decisionNtf  sourceDecisionNotifier // optional; notifies proposers of review verdicts

	// quotaFailOpenTotal counts quota-store failures where a request was
	// allowed through without quota accounting. Logged on every occurrence
	// so a sustained Valkey outage shows a rising total rather than a
	// stream of indistinguishable warnings.
	quotaFailOpenTotal atomic.Int64
}

// noteQuotaFailOpen records a quota-store fail-open event and returns the
// running process total for structured log output.
func (h *Handlers) noteQuotaFailOpen() int64 {
	return h.quotaFailOpenTotal.Add(1)
}

// literalResolver resolves {{...}} template literals in user-facing text
// fields (§14). Implemented by *literals.Catalog; nil disables resolution.
type literalResolver interface {
	ResolveFields(ctx context.Context, v any, rc literals.RenderContext)
}

// SetLiteralResolver injects the template-literal catalog so source/radar
// titles and descriptions render {{...}} placeholders (§14).
func (h *Handlers) SetLiteralResolver(l literalResolver) { h.lit = l }

// resolveLiterals resolves {{...}} placeholders on a response DTO or slice.
// Best-effort — failures are logged inside the resolver.
func (h *Handlers) resolveLiterals(r *http.Request, v any) {
	if literals.IsRawRequest(r) {
		return
	}

	if h.lit == nil {
		return
	}

	h.lit.ResolveFields(r.Context(), v, literals.NewRequestContext(r, ""))
}

// NewHandlers creates intelligence handlers. The followsSvc and scholarSvc
// are required for the radar follow/unfollow and save/unsave routes; the
// radar feed, counts, and source directory read directly from the
// intelligence stores. asynqClient is used by HandleReviewApprove to enqueue
// intel:promote (spec §647); a nil client degrades to a logged warning
// (BUG-003 fix).
func NewHandlers(
	intelStores *stores.Store,
	intelSources *sources.Service,
	followsSvc *follows.Service,
	scholarSvc *scholarships.Service,
	asynqClient *asynq.Client,
	settings SettingsReader,
) *Handlers {
	return &Handlers{
		intelStores:  intelStores,
		intelSources: intelSources,
		followsSvc:   followsSvc,
		scholarSvc:   scholarSvc,
		asynqClient:  asynqClient,
		settings:     settings,
	}
}

// SetVideoStore links the source directory item feed to the video store so
// linked video sources can be surfaced as source items (v2 Task 3).
func (h *Handlers) SetVideoStore(v videoStore) { h.videos = v }

// SetContentStore links the source directory item feed to the content service
// so linked comparison contents can be surfaced as source items.
func (h *Handlers) SetContentStore(c contentStore) { h.contents = c }

// SetReportService wires the report service so source detail can accept
// user reports.
func (h *Handlers) SetReportService(rs reportService) { h.reportSvc = rs }

// SetTagService wires the tag service so source keywords can be auto-created
// as directory tags and linked from the source header.
func (h *Handlers) SetTagService(ts tagService) { h.tagSvc = ts }

// SetProber wires the source auto-detection prober behind
// POST /sources/probe (intel-channels design §2 preview stage). The prober
// must be constructed with the fetcher package's SSRF-safe client —
// probe.NewProber(fetcher.NewSafeClient(...), budget).
func (h *Handlers) SetProber(p *probe.Prober) { h.prober = p }

// SetValkey wires the Valkey client used for the per-user probe quota
// counter (jc:intel:probe_quota:{user_id}, 1h window). A nil client leaves
// the quota check disabled (fail-open; the probe's SSRF guard still applies).
func (h *Handlers) SetValkey(rdb valkeycompat.Cmdable) { h.rdb = rdb }

// SetSourceDecisionNotifier injects the proposer-notification adapter used
// by the approve/reject proposed-source handlers.
func (h *Handlers) SetSourceDecisionNotifier(n sourceDecisionNotifier) { h.decisionNtf = n }

// notifyProposer fires the approve/reject verdict notification to the
// source's proposer. Fire-and-forget per Rule 8 — a notification failure
// must not fail the moderation action.
func (h *Handlers) notifyProposer(ctx context.Context, src sources.Source, approved bool) {
	if h.decisionNtf == nil || !src.ProposedBy.Valid {
		return
	}
	slug := ""
	if src.Slug != nil {
		slug = *src.Slug
	}
	h.decisionNtf.NotifySourceDecision(ctx, src.ProposedBy, src.Name, slug, approved)
}

// triggerIntelPipelineOutbox gives a committed durable pipeline edge a
// low-latency relay hint. The minutely sweep is the correctness backstop, so
// a failed or duplicate trigger is intentionally non-fatal.
func (h *Handlers) triggerIntelPipelineOutbox(ctx context.Context) {
	if h.asynqClient == nil {
		return
	}

	if _, err := h.asynqClient.EnqueueContext(ctx,
		asynq.NewTask(worker.TypeIntelPipelineOutbox, []byte(`{}`)),
		worker.TaskOpts(worker.TypeIntelPipelineOutbox)...,
	); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
		slog.Warn("intel: pipeline outbox relay trigger failed", "error", err)
	}
}

// enqueueIntelPromote directly enqueues intel:promote for the operator's
// explicit requeue action. Approval itself uses the durable outbox edge. The
// payload carries the ingestion generation read with the operator's row. If a
// review edit wins the race afterwards, this direct delivery correctly becomes
// a stale no-op and the edit transaction's durable replacement edge performs
// the current-generation promotion. The reviewer user ID is passed so the
// promoter can stamp hitl_reviewed_by on the contents row.
func (h *Handlers) enqueueIntelPromote(ctx context.Context, recordID, reviewerUserID pgtype.UUID, generation int64) error {
	if h.asynqClient == nil {
		return errors.New("intel: asynq client not configured")
	}

	payload, err := pipeline.MarshalRecordPayload(recordID.String(), "", reviewerUserID.String(), generation)
	if err != nil {
		return fmt.Errorf("intel: marshal promote payload: %w", err)
	}

	if _, err := h.asynqClient.EnqueueContext(ctx, asynq.NewTask(TaskIntelPromote, payload), worker.TaskOpts(worker.TypeIntelPromote)...); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
		return fmt.Errorf("intel: enqueue promote: %w", err)
	}

	return nil
}

// --- shared helpers ---

func requireUser(w http.ResponseWriter, r *http.Request) (pgtype.UUID, bool) {
	u := auth.FromContext(r.Context())
	if u == nil || !u.UserID.Valid {
		errpkg.WriteError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return pgtype.UUID{}, false
	}

	return u.UserID, true
}

func optionalUser(_ http.ResponseWriter, r *http.Request) (pgtype.UUID, bool) {
	u := auth.FromContext(r.Context())
	if u == nil || !u.UserID.Valid {
		return pgtype.UUID{}, false
	}

	return u.UserID, true
}

func scanUUIDParam(w http.ResponseWriter, r *http.Request, param string) (pgtype.UUID, bool) {
	raw := chi.URLParam(r, param)
	if raw == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_param", param+" is required")
		return pgtype.UUID{}, false
	}

	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_uuid", "Invalid "+param)
		return pgtype.UUID{}, false
	}

	return id, true
}

// parsePagination reads the offset-pagination convention params
// (`page_size` + `page_offset`) per conventions/api-response-format.md, with
// back-compat for the legacy `limit` + `page` (1-based) pair. Returns a
// 1-based page and a clamped page size so callers can compute
// `offset = (page-1) * limit` unchanged.
// // INTEL-016 fix: default and max page sizes are read from system_settings
// (intel.radar.default_page_size, intel.radar.max_page_size) when the
// handler has a settings reader; otherwise falls back to 20/100.
func (h *Handlers) parsePagination(r *http.Request) (int, int) {
	defaultSize := 20
	maxSize := 100

	if h.settings != nil {
		defaultSize = h.settings.GetIntOr(r.Context(), "intel.radar.default_page_size", 20)
		maxSize = h.settings.GetIntOr(r.Context(), "intel.radar.max_page_size", 100)
	}

	q := r.URL.Query()
	pageSize, _ := strconv.Atoi(q.Get("page_size"))

	if pageSize <= 0 {
		pageSize, _ = strconv.Atoi(q.Get("limit"))
	}

	if pageSize <= 0 || pageSize > maxSize {
		pageSize = defaultSize
	}

	pageOffset, _ := strconv.Atoi(q.Get("page_offset"))
	if pageOffset < 0 {
		page, _ := strconv.Atoi(q.Get("page"))
		if page <= 0 {
			page = 1
		}

		pageOffset = (page - 1) * pageSize
	}

	page := (pageOffset / pageSize) + 1

	return page, pageSize
}

// clampInt32 safely converts an int to int32, clamping to math.MaxInt32
// to prevent integer overflow (gosec G115). All pagination values from
// parsePagination are already bounded (pageSize <= 100, page >= 1), but
// the product (page-1)*pageSize can still exceed int32 on pathological
// inputs — clamp to be safe.
func clampInt32(v int) int32 {
	if v > math.MaxInt32 {
		return math.MaxInt32
	}

	if v < 0 {
		return 0
	}

	return int32(v)
}
