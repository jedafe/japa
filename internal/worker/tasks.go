package worker

import (
	"context"

	"github.com/hibiken/asynq"

	intelpipeline "github.com/jedafe/japa/internal/intelligence/pipeline"
)

// Task type constants for all V1 background jobs. Each constant maps to a
// unique Asynq task type string. The grouping comments indicate which tier
// the task belongs to by default.
//
// When adding a new task type:
//  1. Add the constant here
//  2. Add the handler function in handlers.go
//  3. Register it in RegisterHandlers
//  4. Enqueue from the relevant service with the matching constant
const (
	// ---- Critical tier (immediate processing, highest concurrency) ----.

	TypeNotificationDispatchBatch      = "notification:dispatch_batch"
	TypeWebhookDelivery                = "webhook:deliver"
	TypePaymentWebhookProcess          = "payment:process_webhook"
	TypePaymentSyncSettlement          = "payment:sync_settlement"           // replay onPaymentSucceeded fan-out for synchronous (credit/zero-amount) settlements
	TypePaymentReconcileCredit         = "payments:reconcile_credit"         // §17 — recover credit payments stuck pending between debit and status update
	TypePaymentsExpirePendingCheckouts = "payments:expire_pending_checkouts" // §17 — expire abandoned hosted-checkout pendings + reclaim discount uses
	TypeSubscriptionWebhookProcess     = "subscription:webhook_process"      // §17 recurring billing lifecycle
	TypePaymentRefundProcess           = "payment:process_refund"            // §17 provider refund retry (kept pending until provider confirms)
	TypeTicketSendConfirmation         = "ticket:send_confirmation"
	TypePushDelivery                   = "push:deliver"
	TypeDMNotifyRequest                = "dm:notify_request"
	TypeDMNotifyMessage                = "dm:notify_message"

	// ---- Default tier (standard background processing) ----.

	TypeEmailSend                     = "email:send"
	TypeSearchIndexSync               = "search:index_entity"
	TypeSearchReindexEngagementScores = "search:reindex_engagement_scores"
	// search:reindex_all — full bulk resync of every managed index; payload
	// {"purge": true} clears the indexes' documents first (clean rebuild).
	TypeSearchReindexAll = "search:reindex_all"
	// search:reindex_space_entities — fan-out resync of every forum thread
	// and content row in one space (both inherit space visibility, §05);
	// payload {"space_id"} or explicit {"thread_ids","content_ids"}.
	TypeSearchReindexSpaceEntities   = "search:reindex_space_entities"
	TypeImageProcessing              = "content:process_image"
	TypeAITaskProcessing             = "ai:process_task"
	TypeAIMigrateConversations       = "ai:migrate_conversations" // ADR-130 Phase 4: Honcho → ai_conversations backfill for one user
	TypeEngagementCountUpdate        = "content:update_engagement"
	TypeModerationScan               = "content:scan_moderation"
	TypeScheduledPublish             = "content:publish_scheduled"
	TypeLinkPreviewFetch             = "content:fetch_link_preview"
	TypeLanguagePackAITranslate      = "i18n:translate_language_pack"
	TypeMediaScan                    = "content:scan_media"
	TypeMediaCleanupDeleted          = "media:cleanup_deleted"
	TypeMediaReconcileMissing        = "media:reconcile_missing"
	TypeContentFanOutToFeeds         = "content:fan_out_to_feeds"
	TypeAIGenerateContentEmbedding   = "content:generate_embedding"
	TypeRAGReindexSpecs              = "rag:reindex_specs"
	TypeContentGenerateDraft         = "content:generate_draft"
	TypeContentRegenerateFromSource  = "content:regenerate_from_source"
	TypeContentRecompose             = "content:recompose"
	TypeAgentCreateDraftRequest      = "agent:create_draft_request"
	TypeReviewAggregateRecalc        = "content:recalc_review_aggregate"
	TypeTicketSendStatusUpdate       = "ticket:send_status_update"
	TypeAcademyUpdateTrackCompletion = "academy:update_track_completion"
	TypeJCERefreshValues             = "jce:refresh_values"
	TypeVideoProcessing              = "content:process_video"
	TypeVideoImportBulk              = "video:import_bulk"
	TypeVideoGenerateSummary         = "video:generate_summary"
	TypeVideoSyncChannels            = "video:sync_channels"
	TypeWalletProcessActivityEvent   = "wallet:process_activity_event"
	TypeWalletProcessCreditPurchase  = "wallet:process_credit_purchase"
	TypeWalletAwardPoints            = "wallet:award_points"
	TypeWalletDeductCredits          = "wallet:deduct_credits" // #nosec
	TypeWalletReconcilePayouts       = "wallet:reconcile_payouts"
	TypeWalletReconcileSolvency      = "wallet:reconcile_solvency"
	TypeWalletReprocessEvents        = "wallet:reprocess_events"
	TypeNewsletterSend               = "newsletter:send"
	TypeNewsletterPollBounces        = "newsletter:poll_bounces" // §62 self-hosted MTA transport — IMAP DSN/ARF ingestion
	TypeSupportPollInbox             = "support:poll_inbox"      // §38 inbound email bridge — IMAP support mailbox → tickets
	TypeScholarshipSyncFromGuide     = "scholarship:sync_from_guide"
	// scholarship:backfill_guide_stubs — one-shot/resumable sweep creating
	// draft editorial wrappers for projection rows that predate the stub
	// invariant (spec §73). Idempotent; safe to re-run until zero remain.
	TypeScholarshipBackfillGuideStubs = "scholarship:backfill_guide_stubs"
	TypeDocsGeneratePage              = "docs:generate_page"
	TypeFormFireSubmissionTriggers    = "form:fire_submission_triggers"
	// §06 Paid Form Submissions — expires submissions stuck at
	// 'pending_payment' past forms.pending_payment_ttl_hours (abandoned
	// checkouts), so they can never be consumed by a late business record.
	TypeFormExpirePendingSubmissions = "form:expire_pending_submissions"
	// §113 Public Product Roadmap (ADR-127) — notification fan-out when an
	// item transitions to shipped; enqueued fire-and-forget by
	// PATCH /admin/roadmap/items/{id}/status.
	TypeRoadmapShipNotify = "roadmap:ship_notify"

	// ---- Service Packages & Bookings (§111, ADR-123) ----.
	// booking_created/status_changed fan out org/booker notifications on the
	// default tier; fee_settle is a financial side effect → critical;
	// expire_pending is the hourly pending-SLA sweep → low tier.
	// §125 Tips & Donations
	TypeTipsSettleFiat      = "tips:settle_fiat"       // credit recipient after donation payment success
	TypeTipsNotifyReceived  = "tips:notify_received"   // fan-out tip.received notification
	TypeTipsOCSync          = "tips:oc_sync"           // poll Open Collective collectives for new contributions
	TypeTipsStaleSweep      = "tips:stale_sweep"       // fail stale pending fiat tips past the checkout TTL
	TypeTipsRecordLinkClick = "tips:record_link_click" // persist external link click + increment click_count
	TypeTipsBMCSync         = "tips:bmc_sync"          // poll Buy Me a Coffee supporters and import donations

	TypeServiceBookingCreated       = "service:booking_created"
	TypeServiceBookingStatusChanged = "service:booking_status_changed"
	TypeServiceBookingFeeSettle     = "service:booking_fee_settle"
	TypeServiceBookingExpirePending = "service:booking_expire_pending"

	// ---- Japa Academy creator economy (ADR-063) ----.
	// Critical: paid enrollment must credit the creator ledger immediately.
	TypeAcademyProcessEnrollment        = "academy:process_enrollment"
	TypeAcademyNotifyInstructorApproved = "academy:notify_instructor_approved"
	TypeAcademyNotifyCourseApproved     = "academy:notify_course_approved"
	TypeAcademySendInstructorPayout     = "academy:send_instructor_payout"
	TypeAcademyCalculatePeriodPayouts   = "academy:calculate_period_payouts"
	TypeUniversityFetchLogo             = "university:fetch_logo"

	// ---- Low tier (background maintenance, lowest concurrency) ----.

	TypeDigestEmail                     = "email:send_digest"
	TypeSitemapGenerate                 = "sitemap:generate"
	TypeRSSRegenerate                   = "rss:regenerate"
	TypeDataExport                      = "data:export_user_data"
	TypeAccountDeletionCleanup          = "account:deletion_cleanup"
	TypePlatformDataExport              = "platform:data_export"
	TypePlatformDataImport              = "platform:data_import"
	TypeAdEventIngest                   = "ad:ingest_event_batch"
	TypeMaintenanceUpdateVelocityScores = "maintenance:update_velocity_scores"
	TypeMaintenanceCheckSLABreaches     = "maintenance:check_sla_breaches"
	TypeMaintenanceUpdateGeoIPDB        = "maintenance:update_geoip_db"
	TypeSpaceAutoPopulate               = "space:auto_populate"
	TypeAnalyticsRefreshViews           = "analytics:refresh_views"
	TypeSecurityScan                    = "security:scan"
	TypeMaintenanceRegenerateLLMsTxt    = "maintenance:regenerate_llms_txt"
	TypeAcademyIssueCertificate         = "academy:issue_certificate"
	TypeDBManualVacuum                  = "db:manual_vacuum"
	TypeNewsletterDigest                = "newsletter:digest"
	TypeComputeTrending                 = "maintenance:compute_trending"
	TypeComputeSuggestions              = "maintenance:compute_suggestions"

	// ---- Missing Phase 31 tasks (catalog amendments) ----.

	TypeMaintenanceCheckExpiredBans     = "maintenance:check_expired_bans"
	TypeMaintenanceCheckExpiredBoosts   = "maintenance:check_expired_boosts"
	TypeMaintenancePruneOldFeeds        = "maintenance:prune_old_feeds"
	TypeMaintenancePruneAuditLogs       = "maintenance:prune_audit_logs"
	TypeMaintenancePrunePushTokens      = "maintenance:prune_push_tokens"
	TypeMaintenancePruneTravelResults   = "maintenance:prune_travel_results"
	TypeMaintenancePruneOAuthRecords    = "maintenance:prune_oauth_records"
	TypeMaintenancePruneAgentIdem       = "maintenance:prune_agent_idempotency"
	TypeTravelSyncHotelDirectory        = "travel:sync_hotel_directory"
	TypeModerationAutoHide              = "moderation:auto_hide"
	TypeReportNotifyAdmin               = "report:notify_admin"
	TypeDMCleanupDeclinedRequests       = "dm:cleanup_declined_requests"
	TypeCouponTrackEvents               = "coupon:track_events"
	TypeCouponExpireCheck               = "coupon:expire_check"
	TypeCouponSyncFeeds                 = "coupon:sync_feeds"
	TypeCouponImportFeed                = "coupon:import_feed"
	TypeAffiliateRecordClick            = "affiliate:record_click"
	TypeAffiliateRecordProviderClick    = "affiliate:record_provider_click"
	TypeProductSyncReviewStats          = "product:sync_review_stats"
	TypeAffiliateCreditCommission       = "affiliate:credit_commission"
	TypeAffiliateExpireCheck            = "affiliate:expire_check"
	TypeAffiliateCreditAuthorCommission = "affiliate:credit_author_commission"
	TypeContentScanAffiliateLinks       = "content:scan_affiliate_links"
	TypeRedirectRecordHit               = "redirect:record_hit"

	// ---- Destination Wiki (§80, ADR-088) ----.

	TypeWikiSeedStubPages   = "wiki:seed_stub_pages"
	TypeWikiRefreshPage     = "wiki:refresh_page"
	TypeWikiFieldsPropagate = "wiki:fields_propagate"
	// TypeWikiSeedAttractions bulk-seeds attraction wiki spaces under a geo
	// parent from Wikidata (§80 attractions amendment).
	TypeWikiSeedAttractions = "wiki:seed_attractions"
	// TypeWikiPopulateFacts enriches a space's wiki page custom fields with
	// Wikidata general-info facts (population, languages, currency, postal
	// codes, calling code, capital, founded, head of government, time zone;
	// universities: founded year, students, website, initials).
	TypeWikiPopulateFacts = "wiki:populate_facts"

	// ---- Periodic sweep tasks (enqueued by scheduler, not API) ----.

	TypeScheduledPublishSweep = "content:publish_sweep"
	TypeBroadcastDispatch     = "broadcast:dispatch_scheduled" // §35 scheduled admin broadcasts
	// TypeBlogReconcileDecidedReviews reopens decided blog reviews whose
	// post is still in_review — the decide saga's crash-window safety net
	// (§24): a kill between the won claim and the post transition leaves
	// the review decided on an untransitioned post.
	TypeBlogReconcileDecidedReviews = "blog:reconcile_decided_reviews"
	TypeHonchoRetentionSweep        = "honcho:retention_sweep" // daily Honcho memory retention
	TypeGeoPopulateScope            = "geo:populate_scope"     // Control → Seeds fan-out
	TypeGdprRetentionSweep          = "gdpr:retention_sweep"
	TypeJceRefreshStale             = "jce:refresh_stale"
	TypeSubscriptionExpirySweep     = "subscription:expiry_sweep" // §17 webhook-miss safety net
	TypeOnboardingReminderSweep     = "onboarding:reminder_sweep" // §09: nudge users who haven't finished onboarding
	TypeNextActionsSweep            = "nextactions:sweep"         // §122: materialize suggestions + §35 dispatch

	// ---- Intelligence System (Section INTEL) ----.

	TypeIntelScheduleCrawls       = "intel:schedule_crawls"          // critical (cron)
	TypeIntelFetchSource          = "intel:fetch_source"             // default
	TypeIntelFetchChannel         = "intel:fetch_channel"            // default
	TypeIntelDetectChanges        = "intel:detect_changes"           // default
	TypeIntelCurateChannel        = "intel:curate_channel"           // default
	TypeIntelExtract              = "intel:extract"                  // default
	TypeIntelDedup                = intelpipeline.TaskDedup          // default
	TypeIntelPublishGate          = intelpipeline.TaskPublishGate    // default
	TypeIntelPromote              = intelpipeline.TaskPromote        // default
	TypeIntelPostPublish          = intelpipeline.TaskPostPublish    // default
	TypeIntelPipelineOutbox       = intelpipeline.TaskPipelineOutbox // default (durable edge relay)
	TypeIntelNotifyDiscoveries    = "intel:notify_discoveries"       // default
	TypeIntelDiscoveryFanout      = "intel:discovery_fanout"         // default
	TypeIntelRefreshFreshness     = "intel:refresh_freshness"        // low (daily cron)
	TypeIntelRetryFailedSource    = "intel:retry_failed_source"      // default
	TypeIntelSourceMetadata       = "intel:source_metadata"          // default
	TypeIntelProbeVerify          = "intel:probe_verify"             // default
	TypeIntelXHRSniff             = "intel:xhr_sniff"                // low (intel-channels Phase 2)
	TypeIntelInboundEmail         = "intel:inbound_email"            // critical (intel-channels Phase 3)
	TypeIntelWebSubSubscribe      = "intel:websub_subscribe"         // low (intel-channels Phase 3)
	TypeIntelWebSubRenew          = "intel:websub_renew"             // low (intel-channels Phase 3)
	TypeIntelSearchPoll           = "intel:search_poll"              // default (intel-channels Phase 3)
	TypeIntelPurgeInboundEvents   = "intel:purge_inbound_events"     // low (daily retention sweep)
	TypeIntelPruneRejectedRecords = "intel:prune_rejected_records"   // low (daily retention sweep)
	TypeIntelHarvestOutbound      = "intel:harvest_outbound"         // low (intel-channels Phase 4)
	TypeIntelReprobeDeadChannels  = "intel:reprobe_dead_channels"    // low (intel bot-wall hardening cron)

	// ---- Native AT Protocol mini-PDS (§127, ADR-139) ----.

	TypeAtprotoPublishRecord    = "atproto:publish_record"    // default (§127 A2)
	TypeAtprotoDeleteRecord     = "atproto:delete_record"     // default (§11: tombstone/unpublish)
	TypeAtprotoRequestCrawl     = "atproto:request_crawl"     // default (§127 A3: relay requestCrawl on activation)
	TypeAtprotoLifecycleSync    = "atproto:lifecycle_sync"    // default (§127 lifecycle: users.status → account freeze/reactivate)
	TypeAtprotoReconcileRepo    = "atproto:reconcile_repo"    // default (§127 A4: converge indexed records to eligibility on reactivation)
	TypeAtprotoReconcileSweep   = "atproto:reconcile_sweep"   // low (§127 projection floor: daily probe → reconcile_repo for divergent repos, paged self-continue)
	TypeAtprotoJetstreamConsume = "atproto:jetstream_consume" // daemon (§127 A5) — not an asynq task; runs as a supervised goroutine in the server process
	TypeAtprotoPlcMigrate       = "atproto:plc_migrate"       // default (§127 A6-2: provision did:plc for one account — rotation key, genesis op, did swap)
	TypeFederationAutoOptin     = "federation:auto_optin"     // default (§126 auto opt-in: provision federated identity at registration)
	TypeFederationBackfillOptin = "federation:backfill_optin" // default (§126 backfill: converge existing members, paged)
	// §126 M2 — two-way federation.
	TypeFederationFanout          = "federation:fanout"           // default (§126 M2: content publish/update/delete → per-inbox delivery rows)
	TypeFederationDeliverActivity = "federation:deliver_activity" // default (§126 M2: one signed POST attempt, ledger-owned backoff)
	TypeFederationProcessInbound  = "federation:process_inbound"  // default (§126 M2: verified inbox activity → dispatch)
	TypeFederationResolveActor    = "federation:resolve_actor"    // low (§126 M2: fetch + upsert a remote_actors row)
	TypeFederationPruneDeliveries = "federation:prune_deliveries" // low (§126 M2: daily delivered/dead sweep, 30d)

	// ADR-141 — OGA9 federation (§101). Catalogued in §11 before use (Rule 7).
	TypeOGA9LocatorPull = "integrations:oga9_locator_pull" // low (ADR-141: scheduled directory pull + reconcile)
	TypeOGA9ProcessPing = "integrations:oga9_process_ping" // default (ADR-141: verified push triggers refresh)
)

// RegisterHandlers wires every task type constant to its handler function.
// Call this once on the Asynq ServeMux before starting the server.
// handlerRegistry maps every task type constant to its handler function,
// preserving the domain grouping comments from the original RegisterHandlers.
var handlerRegistry = []struct {
	taskType string
	handler  func(context.Context, *asynq.Task) error
}{
	// Critical handlers
	{TypeNotificationDispatchBatch, HandleNotificationDispatchBatch},
	{TypeWebhookDelivery, HandleWebhookDelivery},
	{TypePaymentWebhookProcess, HandlePaymentWebhookProcess},
	{TypeSubscriptionWebhookProcess, HandleSubscriptionWebhookProcess},
	{TypeTicketSendConfirmation, HandleTicketSendConfirmation},
	{TypePushDelivery, HandlePushDelivery},
	{TypeDMNotifyRequest, HandleDMNotifyRequest},
	{TypeDMNotifyMessage, HandleDMNotifyMessage},
	// Default handlers
	{TypeEmailSend, HandleEmailSend},
	{TypeSearchIndexSync, HandleSearchIndexSync},
	{TypeSearchReindexEngagementScores, HandleSearchReindexEngagementScores},
	{TypeSearchReindexAll, HandleSearchReindexAll},
	{TypeSearchReindexSpaceEntities, HandleSearchReindexSpaceEntities},
	{TypeImageProcessing, HandleImageProcessing},
	{TypeAITaskProcessing, HandleAITaskProcessing},
	{TypeAIMigrateConversations, HandleAIMigrateConversations},
	{TypeEngagementCountUpdate, HandleEngagementCountUpdate},
	{TypeModerationScan, HandleModerationScan},
	{TypeScheduledPublish, HandleScheduledPublish},
	{TypeLinkPreviewFetch, HandleLinkPreviewFetch},
	{TypeLanguagePackAITranslate, HandleLanguagePackAITranslate},
	{TypeMediaScan, HandleMediaScan},
	{TypeMediaCleanupDeleted, HandleMediaCleanupDeleted},
	{TypeMediaReconcileMissing, HandleMediaReconcileMissing},
	{TypeContentFanOutToFeeds, HandleContentFanOutToFeeds},
	{TypeAIGenerateContentEmbedding, HandleAIGenerateContentEmbedding},
	{TypeRAGReindexSpecs, HandleRAGReindexSpecs},
	{TypeContentGenerateDraft, HandleContentGenerateDraft},
	{TypeContentRegenerateFromSource, HandleContentRegenerateFromSource},
	{TypeContentRecompose, HandleContentRecompose},
	{TypeAgentCreateDraftRequest, HandleAgentCreateDraftRequest},
	{TypeReviewAggregateRecalc, HandleReviewAggregateRecalc},
	{TypeTicketSendStatusUpdate, HandleTicketSendStatusUpdate},
	{TypeAcademyUpdateTrackCompletion, HandleAcademyUpdateTrackCompletion},
	{TypeJCERefreshValues, HandleJceRefreshValues},
	{TypeVideoProcessing, HandleVideoProcessing},
	{TypeVideoImportBulk, HandleVideoImportBulk},
	{TypeVideoGenerateSummary, HandleVideoGenerateSummary},
	{TypeVideoSyncChannels, HandleVideoSyncChannels},
	{TypeWalletProcessActivityEvent, HandleWalletProcessActivityEvent},
	{TypeWalletProcessCreditPurchase, HandleWalletProcessCreditPurchase},
	{TypeWalletAwardPoints, HandleWalletAwardPoints},
	{TypeWalletDeductCredits, HandleWalletDeductCredits},
	{TypeWalletReconcilePayouts, HandleWalletReconcilePayouts},
	{TypeWalletReconcileSolvency, HandleWalletReconcileSolvency},
	{TypeWalletReprocessEvents, HandleWalletReprocessEvents},
	{TypeNewsletterSend, HandleNewsletterSend},
	{TypeScholarshipSyncFromGuide, HandleScholarshipSyncFromGuide},
	{TypeScholarshipBackfillGuideStubs, HandleScholarshipBackfillGuideStubs},
	{TypeDocsGeneratePage, HandleDocsGeneratePage},
	{TypeFormFireSubmissionTriggers, HandleFormFireSubmissionTriggers},
	{TypeFormExpirePendingSubmissions, HandleFormExpirePendingSubmissions},
	// §113 Public Product Roadmap (ADR-127)
	{TypeRoadmapShipNotify, HandleRoadmapShipNotify},

	// §111 Service Packages & Bookings (ADR-123)
	{TypeServiceBookingCreated, HandleServiceBookingCreated},
	{TypeServiceBookingStatusChanged, HandleServiceBookingStatusChanged},
	{TypeServiceBookingFeeSettle, HandleServiceBookingFeeSettle},
	{TypeServiceBookingExpirePending, HandleServiceBookingExpirePending},
	// §125 Tips & Donations
	{TypeTipsSettleFiat, HandleTipsSettleFiat},
	{TypeTipsNotifyReceived, HandleTipsNotifyReceived},
	{TypeTipsOCSync, HandleTipsOCSync},
	{TypeTipsStaleSweep, HandleTipsStaleSweep},
	{TypeTipsRecordLinkClick, HandleTipsRecordLinkClick},
	{TypeTipsBMCSync, HandleTipsBMCSync},
	// Japa Academy creator economy (ADR-063)
	{TypeAcademyProcessEnrollment, HandleAcademyProcessEnrollment},
	{TypeAcademyNotifyInstructorApproved, HandleAcademyNotifyInstructorApproved},
	{TypeAcademyNotifyCourseApproved, HandleAcademyNotifyCourseApproved},
	{TypeAcademySendInstructorPayout, HandleAcademySendInstructorPayout},
	{TypeAcademyCalculatePeriodPayouts, HandleAcademyCalculatePeriodPayouts},
	{TypeUniversityFetchLogo, HandleUniversityFetchLogo},
	// Low handlers
	{TypeDigestEmail, HandleDigestEmail},
	{TypeSitemapGenerate, HandleSitemapGenerate},
	{TypeRSSRegenerate, HandleRSSRegenerate},
	{TypeDataExport, HandleDataExport},
	{TypeAccountDeletionCleanup, HandleAccountDeletionCleanup},
	{TypePlatformDataExport, HandlePlatformDataExport},
	{TypePlatformDataImport, HandlePlatformDataImport},
	{TypeAdEventIngest, HandleAdEventIngest},
	{TypeMaintenanceUpdateVelocityScores, HandleMaintenanceUpdateVelocityScores},
	{TypeMaintenanceCheckSLABreaches, HandleMaintenanceCheckSLABreaches},
	{TypeMaintenanceUpdateGeoIPDB, HandleMaintenanceUpdateGeoIPDB},
	{TypeSpaceAutoPopulate, HandleSpaceAutoPopulate},
	{TypeAnalyticsRefreshViews, HandleAnalyticsRefreshViews},
	{TypeSecurityScan, HandleSecurityScan},
	{TypeMaintenanceRegenerateLLMsTxt, HandleMaintenanceRegenerateLLMsTxt},
	{TypeAcademyIssueCertificate, HandleAcademyIssueCertificate},
	{TypeDBManualVacuum, HandleDBManualVacuum},
	{TypeNewsletterDigest, HandleNewsletterDigest},
	{TypeNewsletterPollBounces, HandleNewsletterPollBounces},
	{TypeSupportPollInbox, HandleSupportPollInbox},
	{TypeComputeTrending, HandleComputeTrending},
	{TypeComputeSuggestions, HandleComputeSuggestions},
	// Missing Phase 31 task handlers (catalog amendments)
	{TypeMaintenanceCheckExpiredBans, HandleMaintenanceCheckExpiredBans},
	{TypeMaintenanceCheckExpiredBoosts, HandleMaintenanceCheckExpiredBoosts},
	{TypeMaintenancePruneOldFeeds, HandleMaintenancePruneOldFeeds},
	{TypeMaintenancePruneAuditLogs, HandleMaintenancePruneAuditLogs},
	{TypeMaintenancePrunePushTokens, HandleMaintenancePrunePushTokens},
	{TypeMaintenancePruneTravelResults, HandleMaintenancePruneTravelResults},
	{TypeMaintenancePruneOAuthRecords, HandleMaintenancePruneOAuthRecords},
	{TypeMaintenancePruneAgentIdem, HandleMaintenancePruneAgentIdempotency},
	{TypeTravelSyncHotelDirectory, HandleTravelSyncHotelDirectory},
	{TypeModerationAutoHide, HandleModerationAutoHide},
	{TypeReportNotifyAdmin, HandleReportNotifyAdmin},
	{TypeDMCleanupDeclinedRequests, HandleDMCleanupDeclinedRequests},
	{TypeCouponTrackEvents, HandleCouponTrackEvents},
	{TypeCouponExpireCheck, HandleCouponExpireCheck},
	{TypeCouponSyncFeeds, HandleCouponSyncFeeds},
	{TypeCouponImportFeed, HandleCouponImportFeed},
	{TypeSubscriptionExpirySweep, HandleSubscriptionExpirySweep},
	{TypeAffiliateRecordClick, HandleAffiliateRecordClick},
	{TypeAffiliateRecordProviderClick, HandleAffiliateRecordProviderClick},
	{TypeProductSyncReviewStats, HandleProductSyncReviewStats},
	{TypeAffiliateCreditCommission, HandleAffiliateCreditCommission},
	{TypeAffiliateExpireCheck, HandleAffiliateExpireCheck},
	{TypeAffiliateCreditAuthorCommission, HandleAffiliateCreditAuthorCommission},
	{TypeContentScanAffiliateLinks, HandleContentScanAffiliateLinks},
	{TypeRedirectRecordHit, HandleRedirectRecordHit},
	{TypeWikiSeedStubPages, HandleWikiSeedStubPages},
	{TypeWikiRefreshPage, HandleWikiRefreshPage},
	{TypeWikiFieldsPropagate, HandleWikiFieldsPropagate},
	{TypeWikiSeedAttractions, HandleWikiSeedAttractions},
	{TypeWikiPopulateFacts, HandleWikiPopulateFacts},
	// Periodic sweep handlers
	{TypeScheduledPublishSweep, HandleScheduledPublishSweep},
	{TypeBlogReconcileDecidedReviews, HandleBlogReconcileDecidedReviews},
	{TypeBroadcastDispatch, HandleBroadcastDispatchScheduled},
	{TypeHonchoRetentionSweep, HandleHonchoRetentionSweep},
	{TypeGeoPopulateScope, HandleGeoPopulateScope},
	{TypeGdprRetentionSweep, HandleGdprRetentionSweep},
	{TypeOnboardingReminderSweep, HandleOnboardingReminderSweep},
	{TypeNextActionsSweep, HandleNextActionsSweep},
	{TypeJceRefreshStale, HandleJceRefreshStale},
	// V2 feature handlers (Sections 60–77, ADRs 068, 070–085).
	// Each delegates to a registered processor; nil-safe if unregistered.
	{TypeJobsExpireListings, HandleJobsExpireListings},
	{TypeJobsNotifyApplicationStatus, HandleJobsNotifyApplicationStatus},
	{TypeGamificationExpireChallenges, HandleGamificationExpireChallenges},
	{TypeImportProcessSource, HandleImportProcessSource},
	{TypeImportFetchMedia, HandleImportFetchMedia},
	{TypeAssessmentScoreSubmission, HandleAssessmentScoreSubmission},
	{TypeAssessmentCleanupAnonymous, HandleAssessmentCleanupAnonymous},
	{TypeScholarshipCheckDeadlines, HandleScholarshipCheckDeadlines},
	{TypeRemittanceFetchRates, HandleRemittanceFetchRates},
	{TypeRemittanceCheckAlerts, HandleRemittanceCheckAlerts},
	{TypeRemittancePruneOldRates, HandleRemittancePruneOldRates},
	{TypeFxPruneRates, HandleFxPruneRates},
	{TypeReferralRecordClick, HandleReferralRecordClick},
	{TypeReferralCheckConversion, HandleReferralCheckConversion},
	{TypeReferralReviewFlagged, HandleReferralReviewFlagged},
	{TypePaymentSyncSettlement, HandlePaymentSyncSettlement},
	{TypePaymentReconcileCredit, HandlePaymentReconcileCredit},
	{TypePaymentsExpirePendingCheckouts, HandlePaymentsExpirePendingCheckouts},
	{TypeAdsRefundCampaignCredits, HandleAdsRefundCampaignCredits},
	{TypeAdsNotifyCampaignStatus, HandleAdsNotifyCampaignStatus},
	{TypeAdsAccrueSpend, HandleAdsAccrueSpendDaily},
	{TypeNotificationSendPush, HandleNotificationSendPush},
	{TypePersonaRunActivity, HandlePersonaRunActivity},
	{TypePersonaDispatchAction, HandlePersonaDispatchAction},
	{TypeStudioRunBatch, HandleStudioRunBatch},
	{TypeStudioReclaimStale, HandleStudioReclaimStale},
	{TypeStudioRetryFailed, HandleStudioRetryFailed},
	// §102 Mentorship Matching handlers (ADR-110).
	{TypeMentorGenerateEmbedding, HandleMentorGenerateEmbedding},
	{TypeMentorUpdateMeilisearch, HandleMentorUpdateMeilisearch},
	{TypeMentorshipNotifyApplicationDecision, HandleMentorshipNotifyApplicationDecision},
	// §91 Embassy Appointment Alerter handlers (ADR-099).
	{TypeEmbassyPoll, HandleEmbassyPoll},
	{TypeEmbassyDispatchAlerts, HandleEmbassyDispatchAlerts},
	{TypeEmbassyExpireChecks, HandleEmbassyExpireChecks},
	{TypeEmbassySchedulePolls, HandleEmbassySchedulePolls},
	// §86 Community Calendar handlers (ADR-094).
	{TypeCalendarStalenessCheck, HandleCalendarStalenessCheck},
	{TypeCalendarSendReminders, HandleCalendarSendReminders},
	// §85 Mutual Aid Board handlers (ADR-093).
	{TypeMutualAidExpire, HandleMutualAidExpire},
	// §94 Professional Credential Checker handlers (ADR-102).
	{TypeCredentialsCheckLinks, HandleCredentialsCheckLinks},
	// §90 Visa Route Comparison handlers (ADR-098).
	{TypeVisaRoutesCheckLinks, HandleVisaRoutesCheckLinks},
	// §95 CV Formatter handlers (ADR-103).
	{TypeCvFormatProcess, HandleCvFormatProcess},
	{TypeCvFormatSessionsPurge, HandleCvFormatSessionsPurge},
	// §110 AI SOP Generator handlers (ADR-121).
	{TypeSopGenerate, HandleSopGenerate},
	// §§107–110 SEO growth tools — Content Agent draft generation (ADR-118..121).
	{TypeToolGenerateDraft, HandleToolGenerateDraft},
	// §84 Community Digest Widget handlers (ADR-092).
	{TypeDigestGenerate, HandleDigestGenerate},
	{TypeDigestAutoPublish, HandleDigestAutoPublish},
	{TypeDigestSendEmail, HandleDigestSendEmail},
	{TypeJapaStageRecommend, HandleJapaStageRecommend},
	// §82 Japa Planning Groups handlers (ADR-090).
	{TypePlanningGroupExpire, HandlePlanningGroupExpire},
	{TypePlanningGroupCheckinReminder, HandlePlanningGroupCheckinReminder},
	// §81 Scam Alert Board handlers (ADR-089).
	{TypeScamAlertNotifySubscribers, HandleScamAlertNotifySubscribers},
	// §83 Visa Timeline Tracker handlers (ADR-091).
	{TypeVisaTimelineRefreshStats, HandleVisaTimelineRefreshStats},
	{TypeVisaTimelinePromptUpdate, HandleVisaTimelinePromptUpdate},
	// Intelligence System (Section INTEL) handlers — ingestion spine.
	{TypeIntelScheduleCrawls, HandleIntelScheduleCrawls},
	{TypeIntelFetchSource, HandleIntelFetchSource},
	{TypeIntelFetchChannel, HandleIntelFetchChannel},
	{TypeIntelDetectChanges, HandleIntelDetectChanges},
	{TypeIntelCurateChannel, HandleIntelCurateChannel},
	{TypeIntelExtract, HandleIntelExtract},
	{TypeIntelDedup, HandleIntelDedup},
	{TypeIntelPublishGate, HandleIntelPublishGate},
	{TypeIntelPromote, HandleIntelPromote},
	{TypeIntelPostPublish, HandleIntelPostPublish},
	{TypeIntelPipelineOutbox, HandleIntelPipelineOutbox},
	{TypeIntelNotifyDiscoveries, HandleIntelNotifyDiscoveries},
	{TypeIntelDiscoveryFanout, HandleIntelDiscoveryFanout},
	{TypeIntelRefreshFreshness, HandleIntelRefreshFreshness},
	{TypeIntelRetryFailedSource, HandleIntelRetryFailedSource},
	{TypeIntelSourceMetadata, HandleSourceMetadata},
	{TypeIntelProbeVerify, HandleIntelProbeVerify},
	{TypeIntelXHRSniff, HandleIntelXHRSniff},
	{TypeIntelInboundEmail, HandleIntelInboundEmail},
	{TypeIntelWebSubSubscribe, HandleIntelWebSubSubscribe},
	{TypeIntelWebSubRenew, HandleIntelWebSubRenew},
	{TypeIntelSearchPoll, HandleIntelSearchPoll},
	{TypeIntelPurgeInboundEvents, HandleIntelPurgeInboundEvents},
	{TypeIntelPruneRejectedRecords, HandleIntelPruneRejectedRecords},
	{TypeIntelHarvestOutbound, HandleIntelHarvestOutbound},
	{TypeIntelReprobeDeadChannels, HandleIntelReprobeDeadChannels},
	// §127 AT Protocol
	{TypeAtprotoPublishRecord, HandleAtprotoPublishRecord},
	{TypeAtprotoDeleteRecord, HandleAtprotoDeleteRecord},
	{TypeAtprotoRequestCrawl, HandleAtprotoRequestCrawl},
	{TypeAtprotoLifecycleSync, HandleAtprotoLifecycleSync},
	{TypeAtprotoReconcileRepo, HandleAtprotoReconcileRepo},
	{TypeAtprotoReconcileSweep, HandleAtprotoReconcileSweep},
	{TypeAtprotoPlcMigrate, HandleAtprotoPlcMigrate},
	{TypeFederationAutoOptin, HandleFederationAutoOptin},
	{TypeFederationBackfillOptin, HandleFederationBackfillOptin},
	{TypeFederationFanout, HandleFederationFanout},
	{TypeFederationDeliverActivity, HandleFederationDeliverActivity},
	{TypeFederationProcessInbound, HandleFederationProcessInbound},
	{TypeFederationResolveActor, HandleFederationResolveActor},
	{TypeFederationPruneDeliveries, HandleFederationPruneDeliveries},
	{TypeOGA9LocatorPull, HandleOGA9LocatorPull},
	{TypeOGA9ProcessPing, HandleOGA9ProcessPing},
	// §128 stablecoin wallets
	{TypeStablecoinProvisionWallet, handleStablecoinProvisionWallet},
	{TypeStablecoinSyncActivity, handleStablecoinSyncActivity},
	{TypeStablecoinReconcileWallets, handleStablecoinReconcileWallets},
	{TypeStablecoinSignerScopeRenew, handleStablecoinSignerScopeRenew},
	{TypeStablecoinEscrowTimeout, handleStablecoinEscrowTimeout},
	{TypeStablecoinTreasurySweep, handleStablecoinTreasurySweep},
	{TypeStablecoinProcessOfframp, handleStablecoinProcessOfframp},
	{TypeTipsSettleStablecoin, handleTipsSettleStablecoin},
}

// RegisterHandlers wires every task type constant to its handler function.
// Call this once on the Asynq ServeMux before starting the server.
func RegisterHandlers(mux *asynq.ServeMux) {
	for _, h := range handlerRegistry {
		mux.HandleFunc(h.taskType, h.handler)
	}
}
