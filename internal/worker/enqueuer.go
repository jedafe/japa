package worker

import (
	"log/slog"
	"context"
	"errors"
	"time"

	"github.com/hibiken/asynq"
)

// Enqueuer adapts *asynq.Client to the string/[]byte enqueue interface used by
// the feature services (gdpr, affiliate, coupons, tickets, analytics), whose
// Enqueuer interfaces all have the shape:
//
//	Enqueue(taskType string, payload []byte, opts ...interface{}) error
//
// In development those services fall back to a per-package noopEnqueuer that
// silently drops every task. Wiring this adapter in server setup makes their
// background jobs actually run (e.g. GDPR account-deletion cleanup + Honcho
// erasure, affiliate commission crediting, coupon expiry, ticket status
// emails, analytics event flushing).
type Enqueuer struct {
	client *asynq.Client
}

// NewEnqueuer wraps an *asynq.Client so it satisfies the feature-service
// Enqueuer interfaces via structural typing.
func NewEnqueuer(client *asynq.Client) *Enqueuer {
	return &Enqueuer{client: client}
}

// Enqueue builds an asynq.Task from the task type and payload and enqueues it
// on the shared client. Queue tier is inferred from the task type via the
// tier lookup table. High-risk tasks get asynq.Unique() idempotency by
// default. Any variadic opts that are asynq.Option values are forwarded to the
// client; any other values are ignored so callers that pass nothing (the
// common case) work unchanged.
func (e *Enqueuer) Enqueue(taskType string, payload []byte, opts ...interface{}) error {
	if e == nil {
		return nil // not wired — graceful degradation (tests, development)
	}

	if e.client == nil {
		return errors.New("worker: asynq client not configured — task " + taskType + " dropped")
	}

	asynqOpts := TaskOpts(taskType)

	for _, o := range opts {
		if opt, ok := o.(asynq.Option); ok {
			asynqOpts = append(asynqOpts, opt)
		}
	}

	info, err := e.client.Enqueue(asynq.NewTask(taskType, payload), asynqOpts...)
	if err == nil && info != nil && (taskType == TypeContentRecompose) {
		// AI-009 instrumentation: pin the valkey-side write so a task that
		// never fires can be attributed — write confirmed vs never written.
		// Scoped to the compose family under active investigation; a blanket
		// log would spam per-notification volume.
		slog.Info("worker: task enqueued", "type", taskType, "id", info.ID, "queue", info.Queue)
	}

	return err
}

// EnqueueContext is Enqueue with the caller's context propagated into the
// Redis write — pipeline edges use it so a canceled worker task does not
// block on an unreachable queue past its own deadline.
func (e *Enqueuer) EnqueueContext(ctx context.Context, taskType string, payload []byte, opts ...interface{}) error {
	if e == nil {
		return nil // not wired — graceful degradation (tests, development)
	}

	if e.client == nil {
		return errors.New("worker: asynq client not configured — task " + taskType + " dropped")
	}

	asynqOpts := TaskOpts(taskType)

	for _, o := range opts {
		if opt, ok := o.(asynq.Option); ok {
			asynqOpts = append(asynqOpts, opt)
		}
	}

	_, err := e.client.EnqueueContext(ctx, asynq.NewTask(taskType, payload), asynqOpts...)

	return err
}

// TaskOpts returns the queue tier + per-type timeout/retry defaults for a
// task — the same options enqueueIntel and Enqueue apply. Callers that
// must EnqueueContext directly (HTTP handlers enqueuing intel tasks)
// spread this so direct enqueues honor the documented tiers instead of
// silently landing on the default queue.
func TaskOpts(taskType string) []asynq.Option {
	return append([]asynq.Option{asynq.Queue(QueueForTask(taskType))}, taskDefaults(taskType)...)
}

// taskDefaults returns default asynq options for a given task type. High-risk
// tasks that would cause user-visible damage on duplicate processing get a
// Unique() key. One-shot tasks (publish, newsletter sends, commission credits)
// get a 24h TTL; notification/email tasks get a 1h TTL via this method plus a
// shorter TTL via the task-level Unique call.
var idempotentTasks = map[string]bool{
	TypeIntelDedup:                      true, // extraction/curate pipeline edge — collapse duplicate record deductions for retry recovery
	TypeIntelPublishGate:                true, // collapse duplicate automated routing decisions for the same record payload
	TypeIntelPromote:                    true, // promotion fans out domain writes — collapse duplicate deliveries while pending
	TypeIntelPostPublish:                true, // collapse duplicate index/event fan-out for the same projection payload
	TypeIntelPipelineOutbox:             true, // payload-empty relay sweep — one pending drain is enough
	TypeEmailSend:                       true,
	TypePushDelivery:                    true,
	TypeScheduledPublish:                true,
	TypeNewsletterSend:                  true,
	TypeDigestSendEmail:                 true, // §84 — same one-shot email fan-out shape as newsletter:send; payload is {edition_id} so Unique collapses re-enqueues
	TypeAffiliateCreditCommission:       true,
	TypeAffiliateCreditAuthorCommission: true, // TASK-005: defense-in-depth for author commission
	TypeWalletProcessActivityEvent:      true,
	TypeWalletAwardPoints:               true,
	TypePaymentWebhookProcess:           true,
	TypePaymentSyncSettlement:           true, // §17 — collapse duplicate success fan-out replays per payment_id
	TypeSubscriptionWebhookProcess:      true,
	TypeAcademyProcessEnrollment:        true, // AUDIT-BE-005: double-credit guard
	TypeWalletProcessCreditPurchase:     true, // Section 58: double-credit guard
	TypeServiceBookingFeeSettle:         true, // §111 — refund/settle is money-moving; dedupe by task+payload
	TypeServiceBookingCreated:           true, // §111 — one org notification fan-out per booking
	TypeServiceBookingStatusChanged:     true, // §111 — dedupe same-status transitions
	TypeSpaceAutoPopulate:               true, // enrichment fan-out — collapse repeat enqueues for the same space_id
	TypeTipsSettleFiat:                  true, // §125 — dedupe settle by tip_id payload
	TypeTipsSettleStablecoin:            true, // §128 — dedupe onchain settle by tip_id payload
	TypeStablecoinProvisionWallet:       true, // §128 — one provision task per user
	TypeStablecoinSyncActivity:          true, // §128 — collapse duplicate mirror syncs per user
	TypeTipsNotifyReceived:              true, // §125 — one receipt notification per tip
	TypeTipsOCSync:                      true, // §125 — collapse duplicate sweep enqueues
	TypeTipsStaleSweep:                  true, // §125 — collapse duplicate stale sweeps
	TypeWikiPopulateFacts:               true, // enrichment — collapse repeat fact-fetches for the same space_id
	TypeSearchReindexAll:                true, // collapse repeat full-resync enqueues (same payload)
	TypeRAGReindexSpecs:                 true, // §121 — same full-resync shape, but duplication costs embedding-provider spend
	TypeSearchReindexSpaceEntities:      true, // collapse repeat fan-outs for the same space_id
	TypeMaintenanceUpdateGeoIPDB:        true, // §37 — multi-replica boots each enqueue a DB-missing update; one download is enough and both targets share a .tmp path
	TypeFormFireSubmissionTriggers:      true, // §06 — collapse duplicate workflow fan-outs for the same submission payload
}

func taskDefaults(taskType string) []asynq.Option {
	// Platform retry ceiling (§11 DLQ Behaviour): the spec decides max 6
	// retries as the default; asynq's own library default is 25, calibrated
	// for zero-cost work. Retries on this platform are rarely free — and for
	// metered-generation work they are never free. The ceiling is prepended
	// so every per-task case below overrides it by append order (asynq
	// applies options last-write-wins per field).
	opts := []asynq.Option{asynq.MaxRetry(6)}

	// Idempotency keys for high-risk tasks.
	if idempotentTasks[taskType] {
		ttl := 1 * time.Hour

		switch taskType {
		case TypeScheduledPublish, TypeNewsletterSend, TypeDigestSendEmail, TypeAffiliateCreditCommission, TypeAffiliateCreditAuthorCommission, TypeFormFireSubmissionTriggers, TypeIntelDedup, TypeIntelPublishGate, TypeIntelPromote, TypeIntelPostPublish:
			ttl = 24 * time.Hour
		}

		opts = append(opts, asynq.Unique(ttl))
	}

	// Per-task timeout and retry limits.
	switch taskType {
	// External-service tasks: short timeout, more retries.
	case TypeEmailSend, TypeTicketSendConfirmation, TypeTicketSendStatusUpdate,
		TypePushDelivery, TypeDMNotifyRequest, TypeDMNotifyMessage:
		opts = append(opts, asynq.Timeout(30*time.Second), asynq.MaxRetry(10))
	// Webhook delivery: moderate timeout.
	case TypeWebhookDelivery, TypePaymentWebhookProcess, TypeSubscriptionWebhookProcess:
		opts = append(opts, asynq.Timeout(60*time.Second), asynq.MaxRetry(15))
	// DB-only tasks: standard timeout.
	case TypeScheduledPublish, TypeScheduledPublishSweep:
		opts = append(opts, asynq.Timeout(1*time.Minute), asynq.MaxRetry(5))
	// §35 broadcast dispatch: per-recipient insert + email/push fan-out
	// is the longest-running task class — a target=all dispatch enqueues
	// up to 3N tasks. Generous timeout; bounded retries since a killed
	// task's row re-arms via the 10-minute claim lease.
	case TypeBroadcastDispatch:
		opts = append(opts, asynq.Timeout(10*time.Minute), asynq.MaxRetry(3))
	// Assessment scoring: pure computation + DB writes. Generous timeout
	// for DB contention headroom; 5 retries with exponential backoff
	// ensures a submission is eventually scored even if the worker is
	// temporarily unavailable (§71, ADR-071).
	case TypeAssessmentScoreSubmission:
		opts = append(opts, asynq.Timeout(2*time.Minute), asynq.MaxRetry(5))
	// Source metadata enrichment: external HTTP fetch, short timeout,
	// limited retries because failures are often site-side and permanent.
	// Channel curation shares the shape: local parse + DB writes, and a
	// deterministic parse failure should not burn many retries.
	case TypeIntelSourceMetadata, TypeIntelCurateChannel:
		opts = append(opts, asynq.Timeout(2*time.Minute), asynq.MaxRetry(3))
	// Metered generation (§11 DLQ amendment 2026-12-27): every retry of
	// these tasks re-runs billable provider generation — agent-platform or
	// API sessions are never free. Persistent generation failure modes are
	// quasi-deterministic, so the 25/6-retry postures multiply spend
	// without changing outcomes; three attempts cover the genuinely
	// transient class, and deliberate regeneration has operator paths
	// (studio:retry_failed, tool re-invocation, record re-approval). The
	// 30-minute timeout only bounds worker-slot occupancy: generation turns
	// are internally bounded well below it, so it never fires healthy.
	case TypeContentGenerateDraft, TypeContentRegenerateFromSource, TypeContentRecompose,
		TypeWikiRefreshPage, TypeIntelPromote, TypePersonaRunActivity, TypePersonaDispatchAction,
		TypeAITaskProcessing, TypeDocsGeneratePage, TypeToolGenerateDraft, TypeSopGenerate, TypeCvFormatProcess,
		TypeVideoGenerateSummary:
		opts = append(opts, asynq.Timeout(30*time.Minute), asynq.MaxRetry(2))
	// Channel sync: external fetches (channel page + Atom feed + per-video
	// oEmbed) across a batch of sources — generous timeout, few retries.
	case TypeVideoSyncChannels:
		opts = append(opts, asynq.Timeout(10*time.Minute), asynq.MaxRetry(3))
	// Verify probe: bounded external fetches (up to
	// intel.probe.verify_max_requests) plus channel materialization.
	case TypeIntelProbeVerify:
		opts = append(opts, asynq.Timeout(5*time.Minute), asynq.MaxRetry(2))
	// XHR sniff: one headless HAR capture + channel materialization;
	// bounded like the verify probe but lighter.
	case TypeIntelXHRSniff:
		opts = append(opts, asynq.Timeout(2*time.Minute), asynq.MaxRetry(2))
	// Inbound email: MIME parse + raw doc + detect_changes enqueue — all
	// local work, short timeout; retries cover transient DB failures.
	case TypeIntelInboundEmail:
		opts = append(opts, asynq.Timeout(1*time.Minute), asynq.MaxRetry(3))
	// WebSub subscribe/renew: one hub POST + self re-enqueue.
	case TypeIntelWebSubSubscribe, TypeIntelWebSubRenew:
		opts = append(opts, asynq.Timeout(1*time.Minute), asynq.MaxRetry(3))
	// Intel channel/source fetches: one bounded external retrieval. Without
	// explicit limits these inherit asynq's 25-retry/no-timeout defaults, so
	// a hung or persistently unreachable upstream can occupy a worker and
	// retry-storm for hours (observed as repeated stream-error fetch tasks).
	case TypeIntelFetchChannel, TypeIntelFetchSource:
		opts = append(opts, asynq.Timeout(2*time.Minute), asynq.MaxRetry(3))
	// Search poll: one SERP request + the shared fetch bookkeeping.
	case TypeIntelSearchPoll:
		opts = append(opts, asynq.Timeout(2*time.Minute), asynq.MaxRetry(3))
	// Outbound harvest: HTML parse + per-domain dedupe + source inserts —
	// all local DB work, short timeout.
	case TypeIntelHarvestOutbound:
		opts = append(opts, asynq.Timeout(1*time.Minute), asynq.MaxRetry(3))
	// Space auto-population: external Wikidata/Wikipedia calls with a
	// process-wide 2s pacing limiter — bounded retries so a sustained
	// upstream rate limit does not keep one task cycling forever.
	case TypeSpaceAutoPopulate:
		opts = append(opts, asynq.Timeout(2*time.Minute), asynq.MaxRetry(10))
	// Wiki facts enrichment: 2 wbgetentities calls (claims + label resolution)
	// behind the same pacing limiter — same bounded-retry posture as
	// space:auto_populate against sustained upstream 429s.
	case TypeWikiPopulateFacts:
		opts = append(opts, asynq.Timeout(2*time.Minute), asynq.MaxRetry(10))
	// Full search reindex (optionally purge-first): iterates every managed
	// entity type — generous timeout; a single retry since a second full
	// sweep is expensive and a persistent failure won't self-heal.
	case TypeSearchReindexAll:
		opts = append(opts, asynq.Timeout(30*time.Minute), asynq.MaxRetry(1))
	// Per-space entity resync — ID listings plus an index op per
	// thread/content; bounded timeout, retries so a transient Meilisearch
	// blip doesn't leave docs stale after a space visibility change.
	case TypeSearchReindexSpaceEntities:
		opts = append(opts, asynq.Timeout(10*time.Minute), asynq.MaxRetry(3))
	// ADR-130 Phase 4 conversation backfill: one Honcho HTTP fetch plus a
	// transaction per thread group — bounded timeout, few retries since a
	// persistent Honcho/DB failure won't self-heal faster than that.
	case TypeAIMigrateConversations:
		opts = append(opts, asynq.Timeout(2*time.Minute), asynq.MaxRetry(3))
	// §126 backfill page — keygen per user in the page; bounded timeout,
	// a retried page re-checks row existence so progress isn't lost.
	case TypeFederationBackfillOptin:
		opts = append(opts, asynq.Timeout(5*time.Minute), asynq.MaxRetry(3))
	// §126 M2 deliver_activity — remote POST with the ledger owning
	// attempts/backoff; asynq retry is only the safety net for failures
	// before the stamp lands (row load, transient DB).
	case TypeFederationDeliverActivity:
		opts = append(opts, asynq.Timeout(1*time.Minute), asynq.MaxRetry(5))
	// §126 M2 process_inbound — remote-actor resolution may fetch; a few
	// retries cover transient fetch/DB failures before terminal states.
	case TypeFederationProcessInbound:
		opts = append(opts, asynq.Timeout(2*time.Minute), asynq.MaxRetry(5))
	// §126 M2 fanout — DB expansion + per-inbox inserts; bounded retries.
	case TypeFederationFanout:
		opts = append(opts, asynq.Timeout(2*time.Minute), asynq.MaxRetry(3))
	}
	// Default: no explicit timeout/retry — asynq defaults apply.

	return opts
}

// taskTier maps each task type string to its queue tier. Entries are explicit
// per JEOS asynq-tasks.md so the Control Panel cron editor and QueueForTask
// reflect the documented tier for every registered task. Unknown task types
// fall back to QueueDefault.
var taskTier = func() map[string]string {
	m := make(map[string]string, 70)

	// Critical tier
	for _, t := range []string{
		TypeNotificationDispatchBatch, TypeWebhookDelivery, TypePaymentWebhookProcess,
		TypeSubscriptionWebhookProcess, // §17 — subscription activation is entitlement-critical
		TypeTicketSendConfirmation, TypePushDelivery, TypeDMNotifyRequest, TypeDMNotifyMessage,
		TypeAcademyProcessEnrollment, TypeAcademySendInstructorPayout,
		TypeAffiliateCreditCommission, // BUG-012: financial side effect → critical (§56)
		TypeNotificationSendPush,      // §77 V2 — push delivery is user-facing-critical
		TypeEmbassyDispatchAlerts,     // §91 — time-sensitive slot availability (ADR-099)
		TypeIntelScheduleCrawls,       // §INTEL — cron entry point, must fire immediately (ADR-112)
		TypeTipsSettleFiat,            // §125 — credit grant on donation payment success
		TypePaymentSyncSettlement,     // money-moving fan-out for synchronous settlements
		TypePaymentReconcileCredit,    // §17 — credit-payment recovery sweep is money-moving
		// §128 — money-moving / member-facing wallet tasks run critical-tier so a
		// saturated default queue can't starve settlements or offramp confirms.
		TypeStablecoinProvisionWallet, TypeStablecoinSyncActivity,
		TypeTipsSettleStablecoin, TypeStablecoinProcessOfframp,
		TypeIntelInboundEmail,       // §INTEL Phase 3 — provider push deliveries are time-sensitive
		TypeServiceBookingFeeSettle, // §111 — platform-fee recognize/refund is money-moving (ADR-123)
	} {
		m[t] = QueueCritical
	}

	// Default tier (explicit entries for tasks documented as default in JEOS
	// asynq-tasks.md — the fallback in QueueForTask is also default, but
	// listing them here keeps the tier map authoritative and auditable).
	for _, t := range []string{
		TypeEmailSend, TypeSearchIndexSync, TypeSearchReindexEngagementScores,
		TypeImageProcessing,
		TypeAITaskProcessing, TypeAIMigrateConversations, TypeEngagementCountUpdate, TypeModerationScan,
		TypeScheduledPublish, TypeLinkPreviewFetch, TypeLanguagePackAITranslate,
		TypeMediaScan, TypeContentFanOutToFeeds, TypeAIGenerateContentEmbedding,
		TypeRAGReindexSpecs,
		TypeContentGenerateDraft,
		TypeContentRegenerateFromSource,
		TypeContentRecompose,
		TypeAgentCreateDraftRequest,
		TypeJCERefreshValues,
		TypeReviewAggregateRecalc, TypeTicketSendStatusUpdate,
		TypeAcademyUpdateTrackCompletion, TypeVideoProcessing, TypeVideoImportBulk,
		TypeWalletProcessActivityEvent, TypeNewsletterSend,
		TypeScholarshipSyncFromGuide,
		TypeAffiliateCreditAuthorCommission,
		TypeDocsGeneratePage,
		TypeAtprotoPublishRecord, TypeAtprotoDeleteRecord, TypeAtprotoRequestCrawl,
		TypeAtprotoLifecycleSync, TypeFederationAutoOptin, TypeFederationBackfillOptin,
		// §126 M2 — two-way federation, default tier.
		TypeFederationFanout, TypeFederationDeliverActivity, TypeFederationProcessInbound,
		TypeAtprotoReconcileRepo,
		TypeFormFireSubmissionTriggers,
		TypeWalletProcessCreditPurchase,
		TypeWalletAwardPoints, TypeWalletDeductCredits,
		TypeAcademyNotifyInstructorApproved, TypeAcademyNotifyCourseApproved,
		// V2 default-tier tasks (§§60-76)
		TypeAssessmentScoreSubmission,
		TypeAssessmentCleanupAnonymous,
		TypeStudioRunBatch,
		TypePersonaRunActivity,
		TypePersonaDispatchAction,
		TypeRemittanceFetchRates,
		TypeRemittanceCheckAlerts,
		TypeReferralRecordClick,
		TypeReferralCheckConversion,
		TypeAdsRefundCampaignCredits,
		TypeAdsNotifyCampaignStatus,
		TypeJobsNotifyApplicationStatus,
		TypeImportProcessSource,
		TypeAffiliateRecordClick,
		TypeAffiliateRecordProviderClick,
		TypeProductSyncReviewStats,
		// §91 Embassy Appointment Alerter (ADR-099) — default tier per spec.
		TypeEmbassyPoll,
		// §86 Community Calendar (ADR-094) — daily reminders on default tier.
		TypeCalendarSendReminders,
		// §95 CV Formatter (ADR-103) — AI formatting on default tier.
		TypeCvFormatProcess,
		// §110 AI SOP Generator (ADR-121) — draft generation on default tier.
		TypeSopGenerate,
		// §§107–110 SEO growth tools (ADR-118..121) — Content Agent drafts, default tier.
		TypeToolGenerateDraft,
		// §84 Community Digest Widget (ADR-092) — email send on publish, default tier.
		TypeDigestSendEmail,
		// §87 Japa Stage Profiles (ADR-095) — stage-change recommendation fan-out, default tier.
		TypeJapaStageRecommend,
		// §82 Japa Planning Groups (ADR-090) — weekly check-in reminder, default tier.
		TypePlanningGroupCheckinReminder,
		// §81 Scam Alert Board (ADR-089) — confirm-event notification fan-out, default tier.
		TypeScamAlertNotifySubscribers,
		// §51 Content Reports — notify moderation team of a new report, default tier.
		TypeReportNotifyAdmin,
		// §INTEL — ingestion spine tasks, default tier (ADR-112).
		TypeIntelFetchSource,
		// §intel-channels Phase 1 — per-channel fetch, default tier.
		TypeIntelFetchChannel,
		TypeIntelDetectChanges,
		// §intel-channels Phase 1 — deterministic curate pipeline, default tier.
		TypeIntelCurateChannel,
		TypeIntelExtract,
		TypeIntelDedup,
		TypeIntelPublishGate,
		TypeIntelPromote,
		TypeIntelPostPublish,
		TypeIntelNotifyDiscoveries,
		TypeIntelRetryFailedSource,
		// §INTEL — source metadata enrichment, default tier.
		TypeIntelSourceMetadata,
		// §intel-channels — deep verify probe on approval, default tier.
		TypeIntelProbeVerify,
		// §intel-channels Phase 3 — SERP provider poll, default tier.
		TypeIntelSearchPoll,
		// §111 Service Packages & Bookings (ADR-123) — notification fan-outs, default tier.
		TypeServiceBookingCreated,
		TypeServiceBookingStatusChanged,
		// §113 Public Product Roadmap (ADR-127) — ship notification fan-out, default tier.
		TypeRoadmapShipNotify,
		// §125 — pending-tip TTL janitor, default tier per §11 task catalog.
		TypeTipsStaleSweep,
	} {
		m[t] = QueueDefault
	}

	// Low tier
	for _, t := range []string{
		TypeDigestEmail, TypeSitemapGenerate, TypeRSSRegenerate,
		TypeDataExport, TypeAccountDeletionCleanup, TypeAdEventIngest,
		TypeAdsAccrueSpend,
		TypeMaintenanceUpdateVelocityScores, TypeMaintenanceCheckSLABreaches,
		TypeMaintenanceUpdateGeoIPDB, TypeSpaceAutoPopulate, TypeWikiSeedAttractions,
		TypeAnalyticsRefreshViews, TypeSecurityScan,
		TypeMaintenanceRegenerateLLMsTxt, TypeAcademyIssueCertificate,
		TypeDBManualVacuum, TypeNewsletterDigest, TypeVideoGenerateSummary,
		TypeNewsletterPollBounces, // §62 self-hosted transport — IMAP bounce mailbox poll
		TypeComputeTrending, TypeComputeSuggestions,
		// Full Meilisearch resync — heavy sweep, low tier.
		TypeSearchReindexAll,
		TypeMaintenanceCheckExpiredBans, TypeMaintenanceCheckExpiredBoosts,
		TypeMaintenancePruneOAuthRecords,
		TypeMaintenancePruneAgentIdem,
		TypeMaintenancePruneOldFeeds, TypeMaintenancePruneAuditLogs,
		TypeMaintenancePrunePushTokens, TypeModerationAutoHide,
		TypeMediaCleanupDeleted, TypeMediaReconcileMissing,
		TypeDMCleanupDeclinedRequests, TypeCouponTrackEvents, TypeTipsOCSync,
		TypeCouponExpireCheck,
		TypeSubscriptionExpirySweep, // §17 — webhook-miss safety net
		TypeAffiliateExpireCheck,
		TypeRedirectRecordHit,
		TypeScheduledPublishSweep, TypeGdprRetentionSweep, TypeJceRefreshStale,
		TypeBlogReconcileDecidedReviews,
		TypeAcademyCalculatePeriodPayouts, TypeUniversityFetchLogo,
		TypeContentScanAffiliateLinks,
		TypePlatformDataExport, TypePlatformDataImport,
		// V2 low-tier tasks (§§60-76)
		TypeStudioRetryFailed,
		TypeRemittancePruneOldRates,
		// §112 FX Currency Converter (ADR-125) — weekly matrix prune, low tier.
		TypeFxPruneRates,
		TypeReferralReviewFlagged,
		TypeScholarshipCheckDeadlines,
		TypeJobsExpireListings,
		TypeGamificationExpireChallenges,
		TypeImportFetchMedia,
		// §102 Mentorship Matching (ADR-110) — low queue per spec.
		TypeMentorGenerateEmbedding,
		TypeMentorUpdateMeilisearch,
		TypeMentorshipNotifyApplicationDecision,
		// §91 Embassy Appointment Alerter (ADR-099) — nightly sweep, low tier.
		TypeEmbassyExpireChecks,
		// §91 Embassy Appointment Alerter (ADR-099) — recurring poll
		// scheduler runs every 5 min, low tier (enqueues default-tier
		// embassy:poll tasks per embassy).
		TypeEmbassySchedulePolls,
		// §86 Community Calendar (ADR-094) — nightly staleness check, low tier.
		TypeCalendarStalenessCheck,
		// §85 Mutual Aid Board (ADR-093) — nightly expiry sweep, low tier.
		TypeMutualAidExpire,
		// §94 Professional Credential Checker (ADR-102) — weekly link check, low tier.
		TypeCredentialsCheckLinks,
		// §90 Visa Route Comparison (ADR-098) — weekly link check, low tier.
		TypeVisaRoutesCheckLinks,
		// §95 CV Formatter (ADR-103) — nightly purge of expired sessions, low tier.
		TypeCvFormatSessionsPurge,
		// §84 Community Digest Widget (ADR-092) — weekly generation +
		// hourly auto-publish of editions past the 1-hour review window,
		// low tier.
		TypeDigestGenerate,
		TypeDigestAutoPublish,
		// §82 Japa Planning Groups (ADR-090) — nightly expiry sweep, low tier.
		TypePlanningGroupExpire,
		// §83 Visa Timeline Tracker (ADR-091) — nightly stats refresh +
		// weekly update prompt, low tier.
		TypeVisaTimelineRefreshStats,
		TypeVisaTimelinePromptUpdate,
		// §INTEL — daily freshness decay cron, low tier (ADR-112).
		TypeIntelRefreshFreshness,
		// §106 channel-sync amendment — hourly Atom-feed poll, low tier.
		TypeVideoSyncChannels,
		// §intel-channels Phase 2 — headless XHR sniff, low tier.
		TypeIntelXHRSniff,
		// §intel-channels Phase 3 — hub subscription lifecycle, low tier.
		TypeIntelWebSubSubscribe,
		TypeIntelWebSubRenew,
		// §intel-channels — daily inbound-event retention sweep, low tier.
		TypeIntelPurgeInboundEvents,
		// Daily rejected-record retention sweep, low tier.
		TypeIntelPruneRejectedRecords,
		// §intel-channels Phase 4 — outbound source discovery, low tier.
		TypeIntelHarvestOutbound,
		// §111 — hourly pending-booking SLA sweep, low tier (ADR-123).
		TypeServiceBookingExpirePending,
		// §126 M2 — remote actor resolution + delivery ledger hygiene, low tier.
		TypeFederationResolveActor,
		TypeFederationPruneDeliveries,
		// §127 projection floor — daily drift probe, low tier.
		TypeAtprotoReconcileSweep,
		// §38 inbound email bridge — 5-min support mailbox poll, low tier.
		TypeSupportPollInbox,
	} {
		m[t] = QueueLow
	}

	return m
}()

// QueueForTask returns the Asynq queue tier name for a given task type string.
// Default tier tasks and unknown task types return QueueDefault.
func QueueForTask(taskType string) string {
	if q, ok := taskTier[taskType]; ok {
		return q
	}

	return QueueDefault
}

// taskTypeCatalog is the full Asynq task type catalog (name, tier, description)
// backing TaskTypeCatalog.
var taskTypeCatalog = []struct {
	Name        string
	Tier        string
	Description string
}{
	// Critical tier
	{TypeNotificationDispatchBatch, "critical", "Batch send notifications"},
	{TypeWebhookDelivery, "critical", "Deliver outbound webhook events"},
	{TypePaymentWebhookProcess, "critical", "Process inbound payment webhook"},
	{TypeAcademyProcessEnrollment, "critical", "Credit creator ledger for a paid course enrollment"},
	{TypeAcademySendInstructorPayout, "critical", "Execute a single instructor payout transfer"},
	{TypeTicketSendConfirmation, "critical", "Send ticket confirmation email"},
	{TypePushDelivery, "critical", "Send push notifications"},
	{TypeDMNotifyRequest, "critical", "Notify DM request received"},
	{TypeDMNotifyMessage, "critical", "Notify new DM message"},
	{TypeNotificationSendPush, "critical", "Dispatch push notification to FCM/APNs for a device token (§77, ADR-074)"},
	// §INTEL — cron entry point for intelligence crawl scheduling, critical tier (ADR-112).
	{TypeIntelScheduleCrawls, "critical", "Cron entry point for intelligence crawl scheduling"},
	// Default tier
	{TypeEmailSend, "default", "Send transactional email"},
	{TypeSearchIndexSync, "default", "Index entity in Meilisearch"},
	{TypeAtprotoPublishRecord, "default", "Write one record into an atproto repo (MST + signed commit, §127 A2)"},
	{TypeAtprotoDeleteRecord, "default", "Delete one atproto record by at:// URI (tombstone/unpublish, §127 A2)"},
	{TypeAtprotoRequestCrawl, "default", "Announce the PDS host to the configured relay (§127 A3)"},
	{TypeAtprotoLifecycleSync, "default", "Reconcile atproto account status with users.status (§127 lifecycle)"},
	{TypeAtprotoReconcileRepo, "default", "Converge an account's indexed records to canonical eligibility on reactivation (§127 A4)"},
	{TypeAtprotoReconcileSweep, "low", "Daily projection-floor divergence probe → reconcile_repo for divergent repos (§127, paged self-continue)"},
	{TypeFederationAutoOptin, "default", "Provision a new member's federated identity when auto opt-in is on (§126)"},
	{TypeFederationBackfillOptin, "default", "Paged backfill of federated identities for existing members (§126)"},
	{TypeSearchReindexAll, "low", "Full bulk resync of every managed Meilisearch index (optional purge-first)"},
	{TypeSearchReindexSpaceEntities, "default", "Resync all threads + content in one space after a visibility/status change"},
	{TypeSearchReindexEngagementScores, "default", "Batched re-index of content whose engagement_score changed (§13)"},
	{TypeImageProcessing, "default", "Resize/optimize uploaded images"},
	{TypeAITaskProcessing, "default", "Process AI task"},
	{TypeAIMigrateConversations, "default", "Backfill Honcho conversations into ai_conversations (ADR-130 Phase 4)"},
	{TypeEngagementCountUpdate, "default", "Update engagement counters"},
	{TypeModerationScan, "default", "Run moderation scan on content"},
	{TypeScheduledPublish, "default", "Publish scheduled content"},
	{TypeLinkPreviewFetch, "default", "Fetch link preview metadata"},
	{TypeLanguagePackAITranslate, "default", "AI-translate language pack"},
	{TypeMediaScan, "default", "Scan uploaded media for policy violations"},
	{TypeMediaCleanupDeleted, "low", "Purge soft-deleted media objects and rows past retention"},
	{TypeMediaReconcileMissing, "low", "Reconcile media.missing_at against object storage (m000924)"},
	{TypeContentFanOutToFeeds, "default", "Fan out content to follower feeds"},
	{TypeAIGenerateContentEmbedding, "default", "Generate vector embedding for content"},
	{TypeRAGReindexSpecs, "default", "Reindex the JEOS spec corpus into content_embeddings (§121)"},
	{TypeAgentCreateDraftRequest, "default", "Create draft content from external sources for admin review (Section 103, Phase 8)"},
	{TypeJCERefreshValues, "default", "Refresh stale/missing comparison values for a JCE comparison"},
	{TypeReviewAggregateRecalc, "default", "Recalculate review aggregate scores"},
	{TypeTicketSendStatusUpdate, "default", "Send ticket status change email"},
	{TypeAcademyUpdateTrackCompletion, "default", "Update learning track completion"},
	{TypeVideoProcessing, "default", "Process uploaded video files"},
	{TypeVideoImportBulk, "default", "Bulk import YouTube channel, playlist, or keyword results as video sources"},
	{TypeVideoGenerateSummary, "low", "AI-generated title/body draft from video metadata (§106, ADR-117)"},
	{TypeVideoSyncChannels, "low", "Hourly poll of video_channel sources' YouTube Atom feeds; imports new uploads as video_sources + contents (§106, ADR-117)"},
	{TypeWalletProcessActivityEvent, "default", "Process wallet activity event"},
	{TypeWalletProcessCreditPurchase, "default", "Credit wallet on credit purchase payment success"},
	{TypeWalletAwardPoints, "default", "Award points or credits to a user wallet (checklist, referral, assessment, scholarship)"},
	{TypeWalletDeductCredits, "default", "Deduct or refund credits for self-serve ad campaign funding"},
	{TypeNewsletterSend, "default", "Send newsletter to subscribers"},
	{TypeScholarshipSyncFromGuide, "default", "Derive or update a scholarships projection row from a published scholarship guide (§73)"},
	{TypeDocsGeneratePage, "default", "Generate a docs page via AI (fire-and-forget)"},
	{TypeAffiliateCreditAuthorCommission, "default", "Credit author revenue share for an external affiliate commission earned on their content"},
	// Japa Academy (ADR-063)
	{TypeAcademyNotifyInstructorApproved, "default", "Notify creator their instructor application was approved"},
	{TypeAcademyNotifyCourseApproved, "default", "Notify creator their track was approved to the marketplace"},
	// V2 default-tier tasks (§§60-76, ADRs 068-085)
	{TypeContentGenerateDraft, "default", "Generate a draft content item via the AI Gateway (studio/persona/agent)"},
	{TypeContentRegenerateFromSource, "default", "Rewrite an existing content row from a linked intelligence extraction (§75, ADR-076 Amendment 2)"},
	{TypeContentRecompose, "default", "Rewrite an existing content row through freeform research-grounded composition (spec 2026-12-23)"},
	{TypeFormFireSubmissionTriggers, "default", "Fire form submission triggers (assign_user_group / send_email / send_webhook / create_ticket / notify_admin)"},
	{TypeFormExpirePendingSubmissions, "low", "Hourly sweep — expire paid form submissions whose hosted checkout was abandoned (pending_payment TTL)"},
	{TypePaymentsExpirePendingCheckouts, "low", "Hourly sweep — expire abandoned hosted-checkout payments past TTL and reclaim discount-code uses on failed payments (§17)"},
	// §111 Service Packages & Bookings (ADR-123)
	{TypeServiceBookingCreated, "default", "Notify org members of a new service booking/inquiry"},
	{TypeServiceBookingStatusChanged, "default", "Notify booker of a service booking status transition"},
	{TypeServiceBookingFeeSettle, "critical", "Recognize or refund the platform fee for a service booking (idempotent by booking_id)"},
	{TypeServiceBookingExpirePending, "low", "Hourly sweep — expire pending bookings past their response SLA"},
	// §125 Tips & Donations
	{TypeTipsSettleFiat, "critical", "Credit recipient wallet when a donation payment succeeds"},
	{TypePaymentSyncSettlement, "critical", "Replay payment-success fan-out for synchronous (credit/zero-amount) settlements"},
	{TypeTipsNotifyReceived, "default", "Notify recipient that a tip was received"},
	{TypeTipsOCSync, "low", "Scheduled poll — import new Open Collective contributions"},
	{TypeTipsStaleSweep, "default", "Fail pending fiat tips past the checkout TTL"},
	{TypeTipsRecordLinkClick, "default", "Persist external tip link click event + increment click_count"},
	{TypeTipsBMCSync, "low", "Poll Buy Me a Coffee supporters and import donations"},
	// §113 Public Product Roadmap (ADR-127)
	{TypeRoadmapShipNotify, "default", "Notify roadmap voters + submitter that an item shipped"},
	{TypeAssessmentScoreSubmission, "default", "Score a completed readiness assessment, generate roadmap, notify (§71, ADR-071)"},
	{TypeAssessmentCleanupAnonymous, "default", "Hourly cleanup of anonymous assessment_results older than 24h (§71)"},
	{TypeStudioRunBatch, "default", "Enqueue individual content.generate_draft jobs for a studio batch (§75, ADR-076)"},
	{TypeStudioReclaimStale, "low", "Reclaim orphaned generating studio jobs past the staleness threshold (ADR-076 final hardening)"},
	{TypePersonaRunActivity, "default", "Persona orchestration loop — select, generate, dispatch or queue actions (§76, ADR-077)"},
	{TypePersonaDispatchAction, "default", "Execute a single approved queued persona action (§76)"},
	{TypeRemittanceFetchRates, "default", "Fetch live rates from API-sourced remittance providers (§74, ADR-075)"},
	{TypeRemittanceCheckAlerts, "default", "Check rate alerts against current best rate, dispatch notifications (§74)"},
	{TypeReferralRecordClick, "default", "Persist referral click + set Valkey attribution key (§60, ADR-078)"},
	{TypeReferralCheckConversion, "default", "On payment — fraud check, status transition, credit award (§60)"},
	{TypeAdsRefundCampaignCredits, "default", "Refund unused credits on campaign rejection or early end (§61, ADR-079)"},
	{TypeAdsNotifyCampaignStatus, "default", "Notify org of self-serve campaign review decision (§61)"},
	{TypeJobsNotifyApplicationStatus, "default", "Notify applicant of job application status change (§63, ADR-081)"},
	{TypeImportProcessSource, "default", "Parse import source, create draft contents rows (§65, ADR-083)"},
	// §86 Community Calendar (ADR-094) — daily reminders on default tier.
	{TypeCalendarSendReminders, "default", "Dispatch notifications to subscribers at 90/30/7-day marks before each published entry (§86)"},
	// §87 Japa Stage Profiles (ADR-095) — stage-change recommendation fan-out, default tier.
	{TypeJapaStageRecommend, "default", "Generate stage-transition recommendations on PATCH /me/japa-stage event (§87)"},
	// §INTEL — intelligence pipeline tasks, default tier (ADR-112).
	{TypeIntelFetchSource, "default", "Fetch raw document from a single intelligence source"},
	{TypeIntelFetchChannel, "default", "Fetch raw document for a single intel source channel (§intel-channels Phase 1)"},
	{TypeIntelDetectChanges, "default", "Detect content changes vs prior crawl hash"},
	{TypeIntelCurateChannel, "default", "Deterministic no-LLM curation of a channel's raw document into intel records (§intel-channels Phase 1)"},
	{TypeIntelExtract, "default", "AI extraction of structured fields from raw document"},
	{TypeIntelDedup, "default", "Dedup check via (source_id, external_key) uniqueness"},
	{TypeIntelPublishGate, "default", "Confidence x trust-tier routing decision"},
	{TypeIntelPromote, "default", "Promote intel record to scholarships + contents projection"},
	{TypeIntelPostPublish, "default", "Post-publish fan-out: Meilisearch index + RAG embedding + event publish"},
	{TypeIntelPipelineOutbox, "default", "Drain durable intelligence pipeline edge intents"},
	{TypeIntelNotifyDiscoveries, "default", "Fan-out discovery notifications to country space followers"},
	{TypeIntelDiscoveryFanout, "default", "Create intel.discovery notifications for space followers (consumes .discovered events)"},
	{TypeIntelRetryFailedSource, "default", "Manual retry trigger for a failed intelligence source"},
	{TypeIntelSourceMetadata, "default", "Fetch and store public-site metadata for a source"},
	{TypeIntelProbeVerify, "default", "Deep verify probe for an approved intel source; writes probe_report and materializes channels"},
	{TypeIntelXHRSniff, "low", "Headless XHR/fetch capture; materializes discovered api channels (§intel-channels Phase 2)"},
	// §intel-channels Phase 3 — push adapters + SERP poll.
	{TypeIntelInboundEmail, "critical", "Process a persisted intel_inbound_events email delivery into a raw doc + detect_changes (§intel-channels Phase 3)"},
	{TypeIntelWebSubSubscribe, "low", "POST hub.mode=subscribe for a webhook channel; the hub's verify callback arms renewal (§intel-channels Phase 3)"},
	{TypeIntelWebSubRenew, "low", "Re-subscribe a webhook channel before the hub-granted lease lapses (§intel-channels Phase 3)"},
	{TypeIntelSearchPoll, "default", "Poll the configured SERP provider for a search channel; stores the result page as NDJSON (§intel-channels Phase 3)"},
	{TypeIntelPurgeInboundEvents, "low", "Daily sweep deleting intel_inbound_events rows older than intel.inbound.retention_days (§intel-channels)"},
	{TypeIntelPruneRejectedRecords, "low", "Daily sweep deleting rejected intel_records older than intel.rejected_retention_days"},
	// §intel-channels Phase 4 — domain-scoped spider + outbound discovery.
	{TypeIntelHarvestOutbound, "low", "Harvest a raw doc's external links into proposed intel_sources rows (§intel-channels Phase 4)"},
	// Low tier
	{TypeDigestEmail, "low", "Send digest email"},
	{TypeSitemapGenerate, "low", "Generate sitemap XML"},
	{TypeRSSRegenerate, "low", "Regenerate RSS feed XML"},
	{TypeDataExport, "low", "Generate GDPR data export"},
	{TypeAccountDeletionCleanup, "low", "GDPR account deletion cleanup"},
	{TypeAdEventIngest, "low", "Ingest ad impression/click events"},
	{TypeAdsAccrueSpend, "low", "Daily flat-rate ad spend accrual + auto-end (§25)"},
	{TypeMaintenanceUpdateVelocityScores, "low", "Update velocity scores"},
	{TypeMaintenanceCheckSLABreaches, "low", "Check ticket SLA breaches"},
	{TypeMaintenanceUpdateGeoIPDB, "low", "Update GeoIP database"},
	{TypeSpaceAutoPopulate, "low", "Auto-populate space content"},
	{TypeGeoPopulateScope, "low", "Fan out auto_populate to a geo scope"},
	{TypeWikiSeedAttractions, "low", "Bulk-seed attraction spaces from Wikidata"},
	{TypeWikiPopulateFacts, "low", "Enrich space wiki fields from Wikidata facts"},
	{TypeAnalyticsRefreshViews, "low", "Refresh analytics view counts"},
	{TypeSecurityScan, "low", "Run security scan"},
	{TypeMaintenanceRegenerateLLMsTxt, "low", "Regenerate llms.txt file"},
	{TypeAcademyIssueCertificate, "low", "Issue learning certificate"},
	{TypeDBManualVacuum, "low", "Run database VACUUM"},
	{TypeNewsletterDigest, "low", "Send newsletter digest"},
	{TypeNewsletterPollBounces, "low", "Poll IMAP bounce mailbox — mark subscribers bounced/complained (§62 self-hosted transport)"},
	{TypeComputeTrending, "low", "Compute trending content"},
	{TypeComputeSuggestions, "low", "Compute content suggestions"},
	{TypeMaintenanceCheckExpiredBans, "low", "Check and lift expired user bans"},
	{TypeMaintenanceCheckExpiredBoosts, "low", "Check and expire content boosts"},
	{TypeMaintenancePruneOldFeeds, "low", "Prune old feed entries"},
	{TypeMaintenancePruneAuditLogs, "low", "Prune old audit logs"},
	{TypeMaintenancePruneOAuthRecords, "low", "Prune expired/revoked OAuth records"},
	{TypeMaintenancePruneAgentIdem, "low", "Prune terminal agent idempotency rows past retention"},
	{TypeMaintenancePrunePushTokens, "low", "Prune stale push tokens"},
	{TypeModerationAutoHide, "low", "Auto-hide heavily reported content"},
	{TypeReportNotifyAdmin, "default", "Notify moderation team of a new report"},
	{TypeDMCleanupDeclinedRequests, "low", "Clean up declined DM requests"},
	{TypeCouponTrackEvents, "low", "Track coupon usage events"},
	{TypeCouponExpireCheck, "low", "Expire outdated coupons"},
	{TypeSubscriptionWebhookProcess, "critical", "Process subscription lifecycle webhook (activate/renew/past_due/cancel)"},
	{TypeSubscriptionExpirySweep, "low", "Expire subscriptions past entitlement window + downgrade tier"},
	{TypeAffiliateRecordClick, "default", "Record affiliate link click"},
	{TypeAffiliateRecordProviderClick, "default", "Record product provider click-through"},
	{TypeProductSyncReviewStats, "default", "Recompute product review rating/count rollup"},
	{TypeAffiliateCreditCommission, "critical", "Credit affiliate commission (financial side effect — §56, BUG-012)"},
	{TypeAffiliateExpireCheck, "low", "Expire stale affiliate links"},
	{TypeContentScanAffiliateLinks, "low", "Scan content for unregistered affiliate links and record results for moderation"},
	{TypeRedirectRecordHit, "low", "Record URL redirect hit"},
	{TypeScheduledPublishSweep, "low", "Sweep and publish due scheduled content"},
	{TypeBlogReconcileDecidedReviews, "low", "Reopen decided blog reviews stuck on in_review posts (crash-window sweep)"},
	{TypeGdprRetentionSweep, "low", "Process GDPR retention-wait deletions"},
	{TypeJceRefreshStale, "low", "Enqueue refresh tasks for stale JCE comparisons"},
	{TypeAcademyCalculatePeriodPayouts, "low", "Roll open revenue splits into instructor payouts for a period"},
	{TypeUniversityFetchLogo, "low", "Fetch and store a university logo from a remote URL during space auto-seeding"},
	{TypePlatformDataExport, "low", "Generate platform data export file (CSV/JSON/XLSX) from platform data (Section 67)"},
	{TypePlatformDataImport, "low", "Parse platform data import file and insert/update rows (Section 67)"},
	// §102 Mentorship Matching (ADR-110) — low queue per spec.
	{TypeMentorGenerateEmbedding, "low", "Generate pgvector embedding for a mentor's bio"},
	{TypeMentorUpdateMeilisearch, "low", "Sync a mentor's profile to the Meilisearch mentors index"},
	{TypeMentorshipNotifyApplicationDecision, "low", "Notify applicant on mentor-application approve/decline"},
	// §91 Embassy Appointment Alerter (ADR-099)
	{TypeEmbassyPoll, "default", "Poll a monitored embassy booking page for open appointment slots"},
	{TypeEmbassyDispatchAlerts, "critical", "Dispatch notifications to users with a matching active appointment alert"},
	{TypeEmbassyExpireChecks, "low", "Expire appointment alerts past their expires_at date"},
	{TypeEmbassySchedulePolls, "low", "Enqueue embassy:poll tasks for active embassies whose poll interval has elapsed"},
	{TypeCredentialsCheckLinks, "low", "HEAD-check regulatory_body_url on active credential pathways for 404s"},
	// §90 Visa Route Comparison (ADR-098)
	{TypeVisaRoutesCheckLinks, "low", "HEAD-check gov_source_url on active+published visa routes for 404s"},
	// §95 CV Formatter (ADR-103)
	{TypeCvFormatProcess, "default", "Process a pending CV format session via the AI Gateway"},
	{TypeCvFormatSessionsPurge, "low", "Purge expired CV format sessions past their expires_at"},
	// §110 AI SOP Generator (ADR-121)
	{TypeSopGenerate, "default", "Generate a queued SOP draft via the AI Gateway"},
	// §§107–110 SEO growth tools (ADR-118..121)
	{TypeToolGenerateDraft, "default", "Generate a Content Agent draft row for a tool entity via the AI Gateway"},
	// §84 Community Digest Widget (ADR-092)
	{TypeDigestGenerate, "low", "Assemble a new community digest edition from platform analytics"},
	{TypeDigestAutoPublish, "low", "Publish draft/review digest editions past their 1-hour review window and enqueue email send (§84)"},
	{TypeDigestSendEmail, "default", "Send a published digest edition to subscribed members"},
	// §82 Japa Planning Groups (ADR-090)
	{TypePlanningGroupExpire, "low", "Soft-delete planning groups past their expires_at date"},
	{TypePlanningGroupCheckinReminder, "default", "Send weekly check-in reminders to planning group members who haven't checked in"},
	// §81 Scam Alert Board (ADR-089)
	{TypeScamAlertNotifySubscribers, "default", "Fan out scam-alert notifications to subscribers on report confirmation + award Community Guardian badge"},
	// §83 Visa Timeline Tracker (ADR-091)
	{TypeVisaTimelineRefreshStats, "low", "Recompute visa_processing_stats aggregate from shared timelines + milestones (nightly)"},
	{TypeVisaTimelinePromptUpdate, "low", "Prompt members with in-progress visa timelines to add a milestone (weekly)"},
	// V2 low-tier tasks (§§60-76, ADRs 078-085)
	{TypeStudioRetryFailed, "low", "Retry all failed jobs in a studio batch (§75)"},
	{TypeRemittancePruneOldRates, "low", "Weekly — daily-downsample + delete rate rows past retention (§74)"},
	{TypeFxPruneRates, "low", "Weekly — delete fx_rates matrix rows past fx.history_retention_days (§112)"},
	{TypeReferralReviewFlagged, "low", "Daily sweep — surface flagged referrals in admin queue (§60)"},
	{TypeScholarshipCheckDeadlines, "low", "Daily — check saved scholarship deadlines, send reminders (§73, ADR-073)"},
	{TypeJobsExpireListings, "low", "Daily — archive job listings past application_deadline (§63)"},
	{TypeGamificationExpireChallenges, "low", "Daily — deactivate challenges past ends_at (§64, ADR-082)"},
	{TypeImportFetchMedia, "low", "Fetch + store external images referenced in imported content (§65)"},
	// §86 Community Calendar (ADR-094) — nightly staleness check, low tier.
	{TypeCalendarStalenessCheck, "low", "Mark recurring calendar entries as unverified when their staleness_check_due date has passed (§86)"},
	// §85 Mutual Aid Board (ADR-093) — nightly expiry sweep, low tier.
	{TypeMutualAidExpire, "low", "Expire mutual aid posts past their 30-day expires_at and notify owners 3 days before (§85)"},
	// §INTEL — daily freshness decay cron, low tier (ADR-112).
	{TypeWalletReconcilePayouts, "low", "Every 15m — settle in-flight withdrawals via provider status (§58, ALG-005)"},
	{TypeWalletReconcileSolvency, "low", "Hourly — credits-ledger integrity sweep: divergent balances + unbacked purchases (SEC-W-012)"},
	{TypeWalletReprocessEvents, "low", "Every 10m — re-enqueue stranded unprocessed activity_events (§28, PTS-024)"},
	{TypeIntelRefreshFreshness, "low", "Daily freshness decay + stale re-crawl enqueue"},
}

// TaskTypeCatalog returns the full Asynq task type catalog with name, tier, and
// description for use by the control panel cron job editor UI.
func TaskTypeCatalog() []map[string]string {
	result := make([]map[string]string, len(taskTypeCatalog))
	for i, t := range taskTypeCatalog {
		result[i] = map[string]string{
			"value":       t.Name,
			"label":       t.Name,
			"tier":        t.Tier,
			"description": t.Description,
		}
	}

	return result
}
