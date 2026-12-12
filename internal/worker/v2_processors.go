// Package worker — v2_processors.go defines the processor interfaces and
// Asynq task handlers for the V2 feature program (Sections 60–76, ADRs
// 068, 070–085). Each V2 service implements the relevant interface and
// registers itself at startup via the Register* functions, mirroring the
// AIProcessor / RAGIndexer / ContentEmbedder patterns used by V1 tasks.
// // Registered handlers:
// - jobs:expire_listings, jobs:notify_application_status (§63, ADR-081)
// - gamification:expire_challenges (§64, ADR-082)
// - import:process_source, import:fetch_media (§65, ADR-083)
// - assessment:score_submission (§71, ADR-071)
// - scholarship:check_deadlines (§73, ADR-073)
// - remittance:fetch_rates, remittance:check_alerts,
// remittance:prune_old_rates (§74, ADR-075)
// - referral:record_click, referral:check_conversion,
// referral:review_flagged (§60, ADR-078)
// - ads:refund_campaign_credits, ads:notify_campaign_status(§61, ADR-079)
// - notification:send_push (§77, ADR-074)
// - persona:run_activity, persona:dispatch_action (§76, ADR-077)
// - studio:run_batch, studio:retry_failed (§75, ADR-076)
// // Ref: japaconnect-engineering/sections/11-job-queue-asynq.md (catalog)
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/ssrfguard"
)

// ---------------------------------------------------------------------------
// Processor interfaces — each V2 service implements the subset it needs.
// ---------------------------------------------------------------------------

// JobsProcessor handles jobs-board background tasks (Section 63, ADR-081).
type JobsProcessor interface {
	ExpireListingsPastDeadline(ctx context.Context) (int, error)
	NotifyApplicationStatus(ctx context.Context, applicationID pgtype.UUID) error
}

// GamificationProcessor handles gamification background tasks (§64, ADR-082).
type GamificationProcessor interface {
	ExpireChallenges(ctx context.Context) (int, error)
}

// ImportProcessor handles content-import background tasks (§65, ADR-083).
type ImportProcessor interface {
	ProcessSource(ctx context.Context, importID pgtype.UUID) error
	FetchMedia(ctx context.Context, userID, contentID pgtype.UUID) error
}

// AssessmentProcessor handles assessment background tasks (§71, ADR-071).
type AssessmentProcessor interface {
	ScoreSubmission(ctx context.Context, submissionID pgtype.UUID) error
	CleanupAnonymousResults(ctx context.Context, retentionHours int32) (int64, error)
	RescoreStaleSubmissions(ctx context.Context, staleMinutes int32) (int, error)
}

// ScholarshipProcessor handles scholarship background tasks (§73, ADR-073).
type ScholarshipProcessor interface {
	CheckDeadlines(ctx context.Context) (int, error)
}

// RemittanceProcessor handles remittance background tasks (§74, ADR-075).
type RemittanceProcessor interface {
	// FetchRates fetches rates for a single provider (admin-triggered).
	FetchRates(ctx context.Context, providerID pgtype.UUID) error
	// FetchAllRates iterates all active API-sourced providers across all
	// platforms (scheduler-triggered sweep). Returns the number of providers
	// processed.
	FetchAllRates(ctx context.Context) (int, error)
	CheckAlerts(ctx context.Context) (int, error)
	PruneOldRates(ctx context.Context) (int, error)
}

// FxProcessor handles FX converter background tasks (§112, ADR-125).
type FxProcessor interface {
	PruneRates(ctx context.Context) (int, error)
}

// ReferralProcessor handles referral background tasks (§60, ADR-078).
type ReferralProcessor interface {
	RecordClick(ctx context.Context, code, sessionID, ip, userAgent string) error
	CheckConversion(ctx context.Context, payerID, paymentID pgtype.UUID, sessionID string) error
	ReviewFlagged(ctx context.Context, referralID pgtype.UUID) error
	// ReviewFlaggedSweep is the daily cron path (empty payload): returns the
	// number of referrals currently in the flagged queue, surfaced for admin
	// review (the queue itself is GET /admin/referrals/flagged).
	ReviewFlaggedSweep(ctx context.Context) (int, error)
}

// AdsSelfServeProcessor handles self-serve ads background tasks (§61, ADR-079).
type AdsSelfServeProcessor interface {
	RefundCampaignCredits(ctx context.Context, campaignID pgtype.UUID) error
	NotifyCampaignStatus(ctx context.Context, campaignID pgtype.UUID) error
}

// PushProcessor handles mobile push delivery (§77, ADR-074).
// notificationID keys the canonical path — title/body load from the
// notifications row. When invalid (push-only prefs, dedup'd alerts, no
// persisted row), the inline title/body/actionURL carry the content.
type PushProcessor interface {
	SendPush(ctx context.Context, notificationID, deviceTokenID pgtype.UUID, title, body, actionURL string) error
}

// PersonaProcessor handles participation orchestration tasks (§76, ADR-077).
type PersonaProcessor interface {
	RunActivity(ctx context.Context, personaID pgtype.UUID) error
	DispatchAction(ctx context.Context, actionID pgtype.UUID) error
	SweepActivePersonas(ctx context.Context) error
}

// StudioProcessor handles AI Content Studio tasks (§75, ADR-076).
type StudioProcessor interface {
	RunBatch(ctx context.Context, batchID pgtype.UUID) error
	// ReclaimStaleGenerations resets orphaned generating jobs back to queued
	// and re-triggers the fan-out — the studio:reclaim_stale sweep body
	// (ADR-076 final hardening).
	ReclaimStaleGenerations(ctx context.Context) (int, error)
	RetryFailed(ctx context.Context, jobID pgtype.UUID) error
	// RetryBatchFailed retries all failed jobs in a batch asynchronously.
	// Called by the studio:retry_failed task handler (ADR-076 §7).
	RetryBatchFailed(ctx context.Context, batchID pgtype.UUID) (int, error)
	// GenerateJob generates the draft for a single studio job: it loads the
	// job, resolves its persona, invokes the AI gateway for the body, creates
	// the draft contents row and routes it to the HITL review queue (or
	// auto-publishes low-stakes types per studio.auto_publish_types). This is
	// the actual payload of the extended content:generate_draft task.
	GenerateJob(ctx context.Context, jobID pgtype.UUID) error
	// RegenerateFromSource rewrites the body of an existing contents row from
	// the latest intel_record extraction, preserving its identity and status
	// unless HITL is required (§75, ADR-076 Amendment 2). actorID carries the
	// triggering user so agent.skip_hitl holders bypass the review detour;
	// an invalid actorID (system-triggered runs) keeps full HITL protection.
	RegenerateFromSource(ctx context.Context, contentID, intelRecordID, actorID pgtype.UUID) error
}

// AgentDraftProcessor handles the agent:create_draft_request task
// (Section 103, Phase 8). It creates a draft content row with the AI
// persona as author + a HITL review with source='agent_draft_request'.
// The interface is defined here (in the worker package) so the handler in
// handlers.go can call it without importing internal/ai or internal/content
// (which would create a cycle). The wiring layer (internal/server) provides
// a concrete implementation that closes over the content.Service + ai.Store.
// // Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Content Request Flow, Asynq path)
// Ref: japaconnect-engineering/roadmaps/ROADMAP-AI-AGENT.md (Phase 8, task 8.03).
type AgentDraftProcessor interface {
	CreateAgentDraft(ctx context.Context, payload AgentDraftPayload) error
}

// AgentDraftPayload is the worker-package mirror of agentDraftRequestPayload
// (handlers.go). It is exported so the AgentDraftProcessor implementation
// in internal/server can receive it without re-decoding the JSON.
type AgentDraftPayload struct {
	AgentSessionID  string `json:"agent_session_id"`
	UserID          string `json:"user_id"`
	PersonaID       string `json:"persona_id"`
	ContentType     string `json:"content_type"`
	TopicPrompt     string `json:"topic_prompt"`
	ExternalResults string `json:"external_results,omitempty"`
	GeoSpaceID      string `json:"geo_space_id,omitempty"`
}

// MentorProcessor handles mentorship matching background tasks (§102, ADR-110).
type MentorProcessor interface {
	GenerateEmbedding(ctx context.Context, userID pgtype.UUID) error
	UpdateMeilisearch(ctx context.Context, userID pgtype.UUID) error
	// NotifyApplicationDecisionDispatch sends the in-app notification for
	// a decided mentor application (§102 2026-11-28 member applications).
	NotifyApplicationDecisionDispatch(ctx context.Context, applicationID pgtype.UUID) error
}

// EmbassyAlerterProcessor handles Embassy Appointment Alerter background
// tasks (§91, ADR-099). PollEmbassy scrapes a monitored embassy's booking
// page for open slots and, if availability is detected, enqueues
// embassy:dispatch_alerts. DispatchAlerts notifies all users with a
// matching active alert.
// Ref: japaconnect-engineering/sections/91-embassy-appointment-alerter.md.
type EmbassyAlerterProcessor interface {
	PollEmbassy(ctx context.Context, embassyID pgtype.UUID) error
	DispatchAlerts(ctx context.Context, embassySlug string) error
	ExpireAlerts(ctx context.Context) (int, error)
	ScheduleDuePolls(ctx context.Context) (int, error)
}

// CalendarProcessor handles Community Calendar background tasks (§86, ADR-094).
// FlagStaleEntries marks recurring entries as 'unverified' when their
// staleness_check_due date has passed (nightly). SendReminders dispatches
// notifications to subscribers at 90/30/7-day marks before each entry (daily).
// Ref: japaconnect-engineering/sections/86-community-calendar.md.
// CalendarStaleEntry is one entry flipped to 'unverified' by the staleness
// sweep. Declared here rather than reusing calendar.StaleEntry because the
// calendar package transitively imports this one (calendar → ai → worker),
// so the registration site adapts between the two identical shapes.
type CalendarStaleEntry struct {
	ID    pgtype.UUID
	Title string
}

type CalendarProcessor interface {
	FlagStaleEntries(ctx context.Context) ([]CalendarStaleEntry, error)
	SendReminders(ctx context.Context) (int, error)
}

// MutualAidProcessor handles Mutual Aid Board background tasks (§85, ADR-093).
// ExpirePosts marks active posts past their 30-day expires_at as 'expired'
// and sends a 3-day-prior notification to owners whose posts are about to
// expire. Nightly sweep on the low queue.
// Ref: japaconnect-engineering/sections/85-mutual-aid-board.md.
type MutualAidProcessor interface {
	ExpirePosts(ctx context.Context) (int64, error)
}

// CvFormatterProcessor handles CV Formatter background tasks (§95, ADR-103).
// ProcessSession calls the AI Gateway with the destination's cv_standards
// system prompt + the user's input_text, stores the output, and marks the
// session complete. PurgeExpiredSessions deletes cv_format_sessions rows
// past their expires_at (nightly, low queue).
// Ref: japaconnect-engineering/sections/95-cv-formatter.md.
type CvFormatterProcessor interface {
	ProcessSession(ctx context.Context, sessionID pgtype.UUID) error
	PurgeExpiredSessions(ctx context.Context) (int64, error)
}

// SopProcessor handles the AI SOP Generator background task (§110,
// ADR-121). ProcessDraft loads a queued draft, dispatches to the AI
// Gateway, and marks it generated/failed. Idempotent on draft_id.
type SopProcessor interface {
	ProcessDraft(ctx context.Context, draftID pgtype.UUID) error
}

// ToolDraftProcessor fans the tool:generate_draft task out to the
// §§107–110 tool services. entity_type selects the branch
// (crs_ruleset|pof_requirement|eca_guide|sop_template); params carry the
// admin form hints (destination_space_id, provider_id, purpose, notes).
type ToolDraftProcessor interface {
	GenerateDraft(ctx context.Context, entityType string, params map[string]string) error
}

// DigestProcessor handles Community Digest Widget background tasks (§84,
// ADR-092). GenerateEdition assembles a new digest edition from platform
// analytics (top threads, new members, events, featured story, poll) and
// stores it in draft/review status for the 1-hour admin review window.
// AutoPublishDueEditions is the hourly cron that publishes editions whose
// review window has elapsed and enqueues digest:send_email per edition.
// SendEditionEmail sends the published digest to members with the digest
// notification preference enabled, reusing §62 Newsletter infrastructure.
// Ref: japaconnect-engineering/sections/84-community-digest-widget.md.
type DigestProcessor interface {
	GenerateEdition(ctx context.Context, spaceID pgtype.UUID) error
	AutoPublishDueEditions(ctx context.Context) (int64, error)
	SendEditionEmail(ctx context.Context, editionID pgtype.UUID) error
}

// JapaStageProcessor handles the japa_stage:recommend fan-out (§87, ADR-095).
// On a successful PATCH /me/japa-stage the handler enqueues the task; the
// processor dispatches tool recommendations, updates the JapaBot peer card
// via Honcho, and prompts a Readiness Assessment when stage=planning and the
// member has no completed assessment.
type JapaStageProcessor interface {
	RecommendForStage(ctx context.Context, userID pgtype.UUID, stage, intent, destSpaceID string) error
}

// PlanningGroupProcessor handles Planning Groups background tasks (§82,
// ADR-090). ExpireGroups soft-deletes groups past their expires_at (nightly,
// low queue). SendCheckinReminders identifies members who haven't checked in
// this week and dispatches reminder notifications (weekly, default queue).
// Ref: japaconnect-engineering/sections/82-japa-planning-groups.md.
type PlanningGroupProcessor interface {
	ExpireGroups(ctx context.Context) (int64, error)
	SendCheckinReminders(ctx context.Context) (int64, error)
}

// ScamAlertProcessor handles Scam Alert Board background tasks (§81, ADR-089).
// NotifySubscribers fans out notifications to subscribers of the report's
// destination space when a report is confirmed, awards the Community Guardian
// badge to the reporter (§64), and enqueues wallet:award_points for the
// reporter's contribution. Called fire-and-forget from the Review handler.
// Ref: japaconnect-engineering/sections/81-scam-alert-board.md.
type ScamAlertProcessor interface {
	NotifySubscribers(ctx context.Context, reportID pgtype.UUID, prevStatus string) error
}

// VisaTimelineProcessor handles Visa Timeline Tracker background tasks (§83,
// ADR-091). RefreshStats recomputes the visa_processing_stats aggregate
// table from shared, non-deleted visa_timelines + their milestones (nightly,
// low queue). PromptUpdate sends a weekly nudge to members with in-progress
// timelines (weekly, low queue). Both run in cron mode (no payload) and
// iterate all platforms inside the processor.
// Ref: japaconnect-engineering/sections/83-visa-timeline-tracker.md.
type VisaTimelineProcessor interface {
	RefreshStats(ctx context.Context) (int64, error)
	PromptUpdate(ctx context.Context) (int64, error)
}

// ---------------------------------------------------------------------------
// Global processor slots — nil-safe (graceful degradation when unregistered).
// ---------------------------------------------------------------------------

var (
	jobsProcessor           JobsProcessor
	gamificationProcessor   GamificationProcessor
	importProcessor         ImportProcessor
	assessmentProcessor     AssessmentProcessor
	scholarshipProcessor    ScholarshipProcessor
	remittanceProcessor     RemittanceProcessor
	fxProcessor             FxProcessor
	referralProcessor       ReferralProcessor
	adsSelfServeProcessor   AdsSelfServeProcessor
	pushProcessor           PushProcessor
	personaProcessor        PersonaProcessor
	studioProcessor         StudioProcessor
	mentorProcessor         MentorProcessor
	embassyAlerterProcessor EmbassyAlerterProcessor
	calendarProcessor       CalendarProcessor
	mutualAidProcessor      MutualAidProcessor
	cvFormatterProcessor    CvFormatterProcessor
	sopProcessor            SopProcessor
	toolDraftProcessor      ToolDraftProcessor
	digestProcessor         DigestProcessor
	agentDraftProcessor     AgentDraftProcessor
	japaStageProcessor      JapaStageProcessor
	planningGroupProcessor  PlanningGroupProcessor
	scamAlertProcessor      ScamAlertProcessor
	visaTimelineProcessor   VisaTimelineProcessor
)

// Register functions — call once at startup before the worker serves.

// RegisterJobsProcessor is an exported function.
func RegisterJobsProcessor(p JobsProcessor) { jobsProcessor = p }

// RegisterGamificationProcessor is an exported function.
func RegisterGamificationProcessor(p GamificationProcessor) { gamificationProcessor = p }

// RegisterImportProcessor is an exported function.
func RegisterImportProcessor(p ImportProcessor) { importProcessor = p }

// RegisterAssessmentProcessor is an exported function.
func RegisterAssessmentProcessor(p AssessmentProcessor) { assessmentProcessor = p }

// RegisterScholarshipProcessor is an exported function.
func RegisterScholarshipProcessor(p ScholarshipProcessor) { scholarshipProcessor = p }

// RegisterRemittanceProcessor is an exported function.
func RegisterRemittanceProcessor(p RemittanceProcessor) { remittanceProcessor = p }

// RegisterFxProcessor is an exported function.
func RegisterFxProcessor(p FxProcessor) { fxProcessor = p }

// RegisterReferralProcessor is an exported function.
func RegisterReferralProcessor(p ReferralProcessor) { referralProcessor = p }

// RegisterAdsSelfServeProcessor is an exported function.
func RegisterAdsSelfServeProcessor(p AdsSelfServeProcessor) { adsSelfServeProcessor = p }

// RegisterPushProcessor is an exported function.
func RegisterPushProcessor(p PushProcessor) { pushProcessor = p }

// RegisterPersonaProcessor is an exported function.
func RegisterPersonaProcessor(p PersonaProcessor) { personaProcessor = p }

// RegisterStudioProcessor is an exported function.
func RegisterStudioProcessor(p StudioProcessor) { studioProcessor = p }

// RegisterMentorProcessor is an exported function.
func RegisterMentorProcessor(p MentorProcessor) { mentorProcessor = p }

// RegisterEmbassyAlerterProcessor is an exported function.
func RegisterEmbassyAlerterProcessor(p EmbassyAlerterProcessor) { embassyAlerterProcessor = p }

// RegisterCalendarProcessor is an exported function.
func RegisterCalendarProcessor(p CalendarProcessor) { calendarProcessor = p }

// RegisterMutualAidProcessor is an exported function.
func RegisterMutualAidProcessor(p MutualAidProcessor) { mutualAidProcessor = p }

// RegisterCvFormatterProcessor is an exported function.
func RegisterCvFormatterProcessor(p CvFormatterProcessor) { cvFormatterProcessor = p }

// RegisterSopProcessor is an exported function.
func RegisterSopProcessor(p SopProcessor) { sopProcessor = p }

// RegisterToolDraftProcessor is an exported function.
func RegisterToolDraftProcessor(p ToolDraftProcessor) { toolDraftProcessor = p }

// RegisterDigestProcessor is an exported function.
func RegisterDigestProcessor(p DigestProcessor) { digestProcessor = p }

// RegisterAgentDraftProcessor is an exported function.
func RegisterAgentDraftProcessor(p AgentDraftProcessor) { agentDraftProcessor = p }

// RegisterJapaStageProcessor is an exported function.
func RegisterJapaStageProcessor(p JapaStageProcessor) { japaStageProcessor = p }

// RegisterPlanningGroupProcessor is an exported function.
func RegisterPlanningGroupProcessor(p PlanningGroupProcessor) { planningGroupProcessor = p }

// RegisterScamAlertProcessor is an exported function.
func RegisterScamAlertProcessor(p ScamAlertProcessor) { scamAlertProcessor = p }

// RegisterVisaTimelineProcessor is an exported function.
func RegisterVisaTimelineProcessor(p VisaTimelineProcessor) { visaTimelineProcessor = p }

// ---------------------------------------------------------------------------
// Task type constants (V2 — Sections 60–77).
// ---------------------------------------------------------------------------

// Exported const values.
const (
	// TypeJobsExpireListings is an exported constant.
	TypeJobsExpireListings           = "jobs:expire_listings"
	TypeJobsNotifyApplicationStatus  = "jobs:notify_application_status"
	TypeGamificationExpireChallenges = "gamification:expire_challenges"
	TypeImportProcessSource          = "import:process_source"
	TypeImportFetchMedia             = "import:fetch_media"
	TypeAssessmentScoreSubmission    = "assessment:score_submission"
	TypeAssessmentCleanupAnonymous   = "assessment:cleanup_anonymous"
	TypeScholarshipCheckDeadlines    = "scholarship:check_deadlines"
	TypeRemittanceFetchRates         = "remittance:fetch_rates"
	TypeRemittanceCheckAlerts        = "remittance:check_alerts"
	TypeRemittancePruneOldRates      = "remittance:prune_old_rates"
	// TypeFxPruneRates — §112 FX Currency Converter (ADR-125).
	// fx:prune_rates runs weekly on the low queue, deleting fx_rates matrix
	// rows past fx.history_retention_days (default 90) with daily downsampling.
	TypeFxPruneRates             = "fx:prune_rates"
	TypeReferralRecordClick      = "referral:record_click"
	TypeReferralCheckConversion  = "referral:check_conversion"
	TypeReferralReviewFlagged    = "referral:review_flagged"
	TypeAdsRefundCampaignCredits = "ads:refund_campaign_credits" // #nosec
	TypeAdsNotifyCampaignStatus  = "ads:notify_campaign_status"
	// TypeAdsAccrueSpend — §25 amendment: daily flat-rate spend accrual +
	// auto-end for exhausted/expired campaigns (scheduler, low tier).
	TypeAdsAccrueSpend        = "ad:accrue_spend_daily"
	TypeNotificationSendPush  = "notification:send_push"
	TypePersonaRunActivity    = "persona:run_activity"
	TypePersonaDispatchAction = "persona:dispatch_action"
	TypeStudioRunBatch        = "studio:run_batch"
	TypeStudioReclaimStale    = "studio:reclaim_stale"
	TypeStudioRetryFailed     = "studio:retry_failed"

	// TypeMentorGenerateEmbedding — §102 Mentorship Matching (ADR-110).
	TypeMentorGenerateEmbedding = "mentor:generate_embedding"
	TypeMentorUpdateMeilisearch = "mentor:update_meilisearch"
	// TypeMentorshipNotifyApplicationDecision — §102 2026-11-28 member
	// mentor applications: in-app notification on admin approve/decline.
	TypeMentorshipNotifyApplicationDecision = "mentorship:notify_application_decision"

	// TypeEmbassyPoll — §91 Embassy Appointment Alerter (ADR-099).
	// The asynq-tasks catalog lists `embassy:poll_{slug}` as the logical
	// per-embassy task; the registered handler type is `embassy:poll` with
	// the embassy slug carried in the JSON payload (asynq HandleFunc
	// matches exact task-type strings, so the slug is not embedded in the
	// type name). `embassy:dispatch_alerts` fires notifications when
	// availability is detected.
	TypeEmbassyPoll           = "embassy:poll"
	TypeEmbassyDispatchAlerts = "embassy:dispatch_alerts"
	TypeEmbassyExpireChecks   = "embassy:expire_checks"
	TypeEmbassySchedulePolls  = "embassy:schedule_polls"

	// TypeCalendarStalenessCheck — §86 Community Calendar (ADR-094).
	// calendar:staleness_check runs nightly on the low queue, marking
	// recurring entries as 'unverified' when their staleness_check_due date
	// has passed. calendar:send_reminders runs daily on the default queue,
	// dispatching notifications to subscribers at 90/30/7-day marks.
	TypeCalendarStalenessCheck = "calendar:staleness_check"
	TypeCalendarSendReminders  = "calendar:send_reminders"

	// TypeMutualAidExpire — §85 Mutual Aid Board (ADR-093).
	// mutual_aid:expire runs nightly on the low queue, expiring posts
	// past their 30-day expires_at and notifying owners 3 days before.
	TypeMutualAidExpire = "mutual_aid:expire"

	// TypeCredentialsCheckLinks — §94 Professional Credential Checker (ADR-102).
	// credentials:check_links runs weekly on the low queue, HEAD-checking
	// regulatory_body_url on active pathways and logging pathways whose
	// URLs return 404 so admins can review and update them.
	TypeCredentialsCheckLinks = "credentials:check_links"

	// TypeVisaRoutesCheckLinks — §90 Visa Route Comparison (ADR-098).
	// visa_routes:check_links runs weekly on Sunday 01:00 UTC on the low
	// queue, HEAD-checking gov_source_url on active+published visa routes
	// and logging routes whose URLs return 404 so admins can review and
	// update them. Also updates source_url_last_checked to today.
	TypeVisaRoutesCheckLinks = "visa_routes:check_links"

	// TypeCvFormatProcess — §95 CV Formatter (ADR-103).
	// cv_format:process runs on the default queue, processing a single
	// pending session via the AI Gateway. cv_format_sessions:purge runs
	// nightly on the low queue, deleting sessions past their expires_at.
	TypeCvFormatProcess       = "cv_format:process"
	TypeCvFormatSessionsPurge = "cv_format_sessions:purge"

	// TypeSopGenerate — §110 AI SOP Generator (ADR-121).
	// sop:generate runs on the default queue, generating a single queued
	// draft via the AI Gateway.
	TypeSopGenerate = "sop:generate"

	// TypeToolGenerateDraft — §§107–110 SEO growth tools (ADR-118..121).
	// tool:generate_draft runs on the default queue on
	// POST /admin/{crs-rulesets,pof-requirements,eca-guides,sop-templates}/generate
	// — Content Agent draft via the AI Gateway, written as an ai_draft row
	// for HITL review (ADR-088). Payload: {entity_type, ...params}.
	TypeToolGenerateDraft = "tool:generate_draft"

	// TypeDigestGenerate — §84 Community Digest Widget (ADR-092).
	// digest:generate runs weekly on Sunday 22:00 UTC on the low queue,
	// assembling a new digest edition from platform analytics (top threads,
	// new members, events, featured story, poll). digest:auto_publish runs
	// hourly on the low queue, publishing draft/review editions whose 1-hour
	// admin review window has elapsed and enqueuing digest:send_email per
	// edition. digest:send_email runs on the default queue when an edition
	// is published, sending the digest to members with the digest
	// notification preference enabled (reuses §62 Newsletter infrastructure).
	TypeDigestGenerate    = "digest:generate"
	TypeDigestAutoPublish = "digest:auto_publish"
	TypeDigestSendEmail   = "digest:send_email"

	// TypeJapaStageRecommend — §87 Japa Stage Progress Profiles (ADR-095).
	// japa_stage:recommend runs on the default queue after a successful
	// PATCH /me/japa-stage, dispatching tool recommendations for the new
	// stage, updating the JapaBot peer card via Honcho, and prompting a
	// Readiness Assessment when stage=planning and the member has none.
	// Idempotent on (user_id, stage, set_at) — enqueued with a 1-minute
	// Unique window so a duplicate PATCH does not double-dispatch.
	TypeJapaStageRecommend = "japa_stage:recommend"

	// TypePlanningGroupExpire — §82 Japa Planning Groups (ADR-090).
	// planning_group:expire runs nightly on the low queue, soft-deleting
	// groups whose expires_at has passed. planning_group:checkin_reminder
	// runs weekly on the default queue, sending check-in reminders to
	// members who haven't checked in this week.
	TypePlanningGroupExpire          = "planning_group:expire"
	TypePlanningGroupCheckinReminder = "planning_group:checkin_reminder"

	// TypeVisaTimelineRefreshStats — §83 Visa Timeline Tracker (ADR-091).
	// visa_timeline:refresh_stats runs nightly on the low queue,
	// recomputing the visa_processing_stats aggregate table from shared,
	// non-deleted visa_timelines and their milestones (avg/median/p10/p90
	// processing days per origin × destination × visa_category × consulate
	// × month bucket). visa_timeline:prompt_update runs weekly on the low
	// queue, nudging members with in-progress timelines (no decision/
	// visa_issued milestone) to add a milestone.
	TypeVisaTimelineRefreshStats = "visa_timeline:refresh_stats"
	TypeVisaTimelinePromptUpdate = "visa_timeline:prompt_update"

	// TypeScamAlertNotifySubscribers — §81 Scam Alert Board (ADR-089).
	// scam_alert:notify_subscribers runs on the default queue after a
	// moderator confirms a scam report. It fans out notifications to all
	// users subscribed to the report's destination space, awards the
	// Community Guardian badge to the reporter (§64), and enqueues a
	// wallet:award_points task for the reporter's contribution.
	// Idempotent via jc:scam_alert:notified:{user_id}:{report_id} Valkey
	// dedup guard (24h TTL).
	TypeScamAlertNotifySubscribers = "scam_alert:notify_subscribers"
)

// ---------------------------------------------------------------------------
// Shared task-dispatch helpers.
// ---------------------------------------------------------------------------

// procTask runs the shared processor-task skeleton: skip when the processor
// is unregistered, decode the JSON payload into a string map, scan each
// listed UUID field (in the order the processor method expects them), then
// invoke fn with the scanned UUIDs and the decoded fields. uuidFields may be
// empty for handlers that only need string fields.
func procTask(ctx context.Context, t *asynq.Task, taskName string, registered bool, uuidFields []string, fn func(ctx context.Context, ids []pgtype.UUID, fields map[string]string) error) error {
	if !registered {
		slog.Warn("task:" + taskName + ": no processor registered, skipping")
		return nil
	}

	var p map[string]string
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("task:%s: invalid payload: %w", taskName, err)
	}

	ids := make([]pgtype.UUID, len(uuidFields))
	for i, f := range uuidFields {
		if err := ids[i].Scan(p[f]); err != nil {
			return fmt.Errorf("task:%s: bad %s: %w", taskName, f, err)
		}
	}

	if err := fn(ctx, ids, p); err != nil {
		return fmt.Errorf("task:%s: %w", taskName, err)
	}

	return nil
}

// countTask runs a processor task that returns a row count, logging the
// count on success. Skips when the processor is unregistered. Generic over
// int/int64 since different processors return different count widths.
func countTask[N ~int | ~int64](ctx context.Context, taskName, doneMsg string, registered bool, fn func(ctx context.Context) (N, error)) error {
	if !registered {
		slog.Warn("task:" + taskName + ": no processor registered, skipping")
		return nil
	}

	n, err := fn(ctx)
	if err != nil {
		return fmt.Errorf("task:%s: %w", taskName, err)
	}

	slog.Info("task:"+taskName+": "+doneMsg, "count", n)

	return nil
}

// ---------------------------------------------------------------------------
// Asynq handler functions.
// ---------------------------------------------------------------------------

// HandleJobsExpireListings expires job listings past their deadline (§63).
func HandleJobsExpireListings(ctx context.Context, _ *asynq.Task) error {
	return countTask(ctx, "jobs:expire_listings", "expired listings", jobsProcessor != nil,
		func(ctx context.Context) (int, error) { return jobsProcessor.ExpireListingsPastDeadline(ctx) })
}

// HandleJobsNotifyApplicationStatus notifies an applicant of a status change (§63).
func HandleJobsNotifyApplicationStatus(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "jobs:notify_application_status", jobsProcessor != nil, []string{"application_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			return jobsProcessor.NotifyApplicationStatus(ctx, ids[0])
		})
}

// HandleGamificationExpireChallenges expires ended challenges (§64).
func HandleGamificationExpireChallenges(ctx context.Context, _ *asynq.Task) error {
	return countTask(ctx, "gamification:expire_challenges", "expired challenges", gamificationProcessor != nil,
		func(ctx context.Context) (int, error) { return gamificationProcessor.ExpireChallenges(ctx) })
}

// HandleImportProcessSource processes a content import source (§65).
func HandleImportProcessSource(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "import:process_source", importProcessor != nil, []string{"import_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			return importProcessor.ProcessSource(ctx, ids[0])
		})
}

// HandleImportFetchMedia fetches media for an import (§65).
func HandleImportFetchMedia(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "import:fetch_media", importProcessor != nil, []string{"user_id", "content_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			return importProcessor.FetchMedia(ctx, ids[0], ids[1])
		})
}

// HandleAssessmentScoreSubmission scores an assessment submission (§71).
// The payload is enqueued by assessment.Service.SubmitAssessment and carries
// the submission_id + (the result row does not exist yet — scoring
// creates it).
func HandleAssessmentScoreSubmission(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "assessment:score_submission", assessmentProcessor != nil, []string{"submission_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			return assessmentProcessor.ScoreSubmission(ctx, ids[0])
		})
}

// HandleAssessmentCleanupAnonymous deletes anonymous assessment_results
// older than the retention window (§71, ADR-071 §5). Scheduled hourly.
func HandleAssessmentCleanupAnonymous(ctx context.Context, t *asynq.Task) error {
	if assessmentProcessor == nil {
		slog.Warn("task:assessment:cleanup_anonymous: no processor registered, skipping")
		return nil
	}

	retentionHours := int32(24)

	if len(t.Payload()) > 0 {
		var p struct {
			RetentionHours int32 `json:"retention_hours"`
		}

		if err := json.Unmarshal(t.Payload(), &p); err != nil {
			return fmt.Errorf("task:assessment:cleanup_anonymous: invalid payload: %w", err)
		}

		if p.RetentionHours > 0 {
			retentionHours = p.RetentionHours
		}
	}

	n, err := assessmentProcessor.CleanupAnonymousResults(ctx, retentionHours)
	if err != nil {
		return fmt.Errorf("task:assessment:cleanup_anonymous: %w", err)
	}

	slog.Info("task:assessment:cleanup_anonymous: rows deleted", "count", n, "retention_hours", retentionHours)

	// Sweep stale unscored submissions — recovers submissions whose scoring
	// task was never enqueued or never completed (BUG-BL-009).
	if m, err := assessmentProcessor.RescoreStaleSubmissions(ctx, 15); err != nil {
		slog.Warn("task:assessment:cleanup_anonymous: rescore sweep failed", "error", err)
	} else if m > 0 {
		slog.Info("task:assessment:cleanup_anonymous: stale submissions re-enqueued", "count", m)
	}

	return nil
}

// HandleScholarshipCheckDeadlines sends deadline reminders (§73).
func HandleScholarshipCheckDeadlines(ctx context.Context, _ *asynq.Task) error {
	return countTask(ctx, "scholarship:check_deadlines", "reminders sent", scholarshipProcessor != nil,
		func(ctx context.Context) (int, error) { return scholarshipProcessor.CheckDeadlines(ctx) })
}

// HandleRemittanceFetchRates fetches live rates for a provider (§74).
// When called by the cron scheduler with an empty payload, it iterates all
// active API-sourced providers across all platforms. When called with a
// provider_id (admin manual trigger), it fetches only that provider.
func HandleRemittanceFetchRates(ctx context.Context, t *asynq.Task) error {
	if remittanceProcessor == nil {
		slog.Warn("task:remittance:fetch_rates: no processor registered, skipping")
		return nil
	}

	var p struct {
		ProviderID string `json:"provider_id"`
	}
	// Tolerate empty payload from the cron scheduler — process all providers.
	_ = json.Unmarshal(t.Payload(), &p)

	if p.ProviderID == "" {
		// Scheduler sweep — fetch all active API providers.
		n, err := remittanceProcessor.FetchAllRates(ctx)
		if err != nil {
			return fmt.Errorf("task:remittance:fetch_rates: sweep: %w", err)
		}

		slog.Info("task:remittance:fetch_rates: sweep completed", "providers", n)

		return nil
	}

	var id pgtype.UUID
	if err := id.Scan(p.ProviderID); err != nil {
		return fmt.Errorf("task:remittance:fetch_rates: bad provider_id: %w", err)
	}

	if err := remittanceProcessor.FetchRates(ctx, id); err != nil {
		return fmt.Errorf("task:remittance:fetch_rates: %w", err)
	}

	return nil
}

// HandleRemittanceCheckAlerts checks rate alerts against latest rates (§74).
func HandleRemittanceCheckAlerts(ctx context.Context, _ *asynq.Task) error {
	return countTask(ctx, "remittance:check_alerts", "alerts triggered", remittanceProcessor != nil,
		func(ctx context.Context) (int, error) { return remittanceProcessor.CheckAlerts(ctx) })
}

// HandleRemittancePruneOldRates removes rates beyond retention (§74).
func HandleRemittancePruneOldRates(ctx context.Context, _ *asynq.Task) error {
	return countTask(ctx, "remittance:prune_old_rates", "pruned rates", remittanceProcessor != nil,
		func(ctx context.Context) (int, error) { return remittanceProcessor.PruneOldRates(ctx) })
}

// HandleFxPruneRates removes fx_rates rows beyond retention (§112).
func HandleFxPruneRates(ctx context.Context, _ *asynq.Task) error {
	return countTask(ctx, "fx:prune_rates", "pruned fx matrix rows", fxProcessor != nil,
		func(ctx context.Context) (int, error) { return fxProcessor.PruneRates(ctx) })
}

// HandleReferralRecordClick records a referral click (§60).
func HandleReferralRecordClick(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "referral:record_click", referralProcessor != nil, nil,
		func(ctx context.Context, _ []pgtype.UUID, p map[string]string) error {
			return referralProcessor.RecordClick(ctx, p["code"], p["session_id"], p["ip"], p["user_agent"])
		})
}

// HandleReferralCheckConversion checks if a referral has converted (§60).
// Triggered fire-and-forget by the payment webhook handler on succeeded.
func HandleReferralCheckConversion(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "referral:check_conversion", referralProcessor != nil,
		[]string{"payer_id", "payment_id"},
		func(ctx context.Context, ids []pgtype.UUID, p map[string]string) error {
			return referralProcessor.CheckConversion(ctx, ids[0], ids[1], p["session_id"])
		})
}

// HandleReferralReviewFlagged reviews a fraud-flagged referral (§60).
// The daily cron enqueues an empty payload for sweep mode — surface the
// flagged queue count for admin review — while a referral_id payload reviews
// a single referral.
func HandleReferralReviewFlagged(ctx context.Context, t *asynq.Task) error {
	if referralProcessor == nil {
		slog.Warn("task:referral:review_flagged: no processor registered, skipping")
		return nil
	}

	var p struct {
		ReferralID string `json:"referral_id"`
	}

	_ = json.Unmarshal(t.Payload(), &p)

	if p.ReferralID == "" {
		// Daily sweep — surface the flagged queue size (§60).
		n, err := referralProcessor.ReviewFlaggedSweep(ctx)
		if err != nil {
			return fmt.Errorf("task:referral:review_flagged: sweep: %w", err)
		}

		slog.Info("task:referral:review_flagged: sweep completed", "flagged", n)

		return nil
	}

	var id pgtype.UUID
	if err := id.Scan(p.ReferralID); err != nil {
		return fmt.Errorf("task:referral:review_flagged: bad referral_id: %w: %w", err, asynq.SkipRetry)
	}

	if err := referralProcessor.ReviewFlagged(ctx, id); err != nil {
		return fmt.Errorf("task:referral:review_flagged: %w", err)
	}

	return nil
}

// HandleAdsRefundCampaignCredits refunds credits for a rejected campaign (§61).
func HandleAdsRefundCampaignCredits(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "ads:refund_campaign_credits", adsSelfServeProcessor != nil, []string{"campaign_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			return adsSelfServeProcessor.RefundCampaignCredits(ctx, ids[0])
		})
}

// HandleAdsNotifyCampaignStatus notifies an advertiser of a status change (§61).
func HandleAdsNotifyCampaignStatus(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "ads:notify_campaign_status", adsSelfServeProcessor != nil, []string{"campaign_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			return adsSelfServeProcessor.NotifyCampaignStatus(ctx, ids[0])
		})
}

// HandleNotificationSendPush dispatches a push notification to FCM/APNs (§77).
// Payload: device_token_id required (anchor token — the adapter resolves the
// user and fans out to all their active tokens), plus either notification_id
// (content loaded from the row) or inline title/body/action_url for row-less
// pushes (§11 payload contract). Malformed payloads SkipRetry — a missing
// required field is permanent, not transient.
func HandleNotificationSendPush(ctx context.Context, t *asynq.Task) error {
	if pushProcessor == nil {
		slog.Warn("task:notification:send_push: no processor registered, skipping")
		return nil
	}

	var p map[string]string
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("task:notification:send_push: invalid payload: %w: %w", err, asynq.SkipRetry)
	}

	var tokenID, notifID pgtype.UUID
	if err := tokenID.Scan(p["device_token_id"]); err != nil {
		return fmt.Errorf("task:notification:send_push: bad device_token_id: %w: %w", err, asynq.SkipRetry)
	}

	if s := p["notification_id"]; s != "" {
		if err := notifID.Scan(s); err != nil {
			return fmt.Errorf("task:notification:send_push: bad notification_id: %w: %w", err, asynq.SkipRetry)
		}
	}

	if !notifID.Valid && p["title"] == "" {
		return fmt.Errorf("task:notification:send_push: payload has neither notification_id nor title: %w", asynq.SkipRetry)
	}

	if err := pushProcessor.SendPush(ctx, notifID, tokenID, p["title"], p["body"], p["action_url"]); err != nil {
		return fmt.Errorf("task:notification:send_push: %w", err)
	}

	return nil
}

// HandlePersonaRunActivity runs a scheduled persona activity cycle (§76).
// When the payload has no persona_id, it runs in sweep mode: enqueuing
// run_activity tasks for all active personas. The sweep interval is
// controlled by participation.run_interval_minutes (system_settings).
func HandlePersonaRunActivity(ctx context.Context, t *asynq.Task) error {
	if personaProcessor == nil {
		slog.Warn("task:persona:run_activity: no processor registered, skipping")
		return nil
	}

	var p struct {
		PersonaID string `json:"persona_id"`
	}

	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("task:persona:run_activity: invalid payload: %w", err)
	}

	// Sweep mode: no persona_id — enqueue run_activity for all active personas.
	if p.PersonaID == "" {
		if err := personaProcessor.SweepActivePersonas(ctx); err != nil {
			return fmt.Errorf("task:persona:run_activity: sweep: %w", err)
		}

		return nil
	}

	var id pgtype.UUID
	if err := id.Scan(p.PersonaID); err != nil {
		return fmt.Errorf("task:persona:run_activity: bad persona_id: %w", err)
	}

	if err := personaProcessor.RunActivity(ctx, id); err != nil {
		return fmt.Errorf("task:persona:run_activity: %w", err)
	}

	return nil
}

// HandlePersonaDispatchAction dispatches a queued persona action (§76).
func HandlePersonaDispatchAction(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "persona:dispatch_action", personaProcessor != nil, []string{"action_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			return personaProcessor.DispatchAction(ctx, ids[0])
		})
}

// HandleStudioRunBatch runs an AI Content Studio batch (§75).
func HandleStudioRunBatch(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "studio:run_batch", studioProcessor != nil, []string{"batch_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			return studioProcessor.RunBatch(ctx, ids[0])
		})
}

// HandleStudioReclaimStale runs the staleness-reclamation sweep (ADR-076
// final hardening): generating jobs orphaned past studio.generation_stale_minutes
// are reset to queued and the fan-out is re-triggered. The payload is empty —
// the sweep is global, not per-batch.
func HandleStudioReclaimStale(ctx context.Context, t *asynq.Task) error {
	if studioProcessor == nil {
		slog.Warn("task:studio:reclaim_stale: no studio processor registered, skipping")
		return nil
	}

	count, err := studioProcessor.ReclaimStaleGenerations(ctx)
	if err != nil {
		return fmt.Errorf("task:studio:reclaim_stale: %w", err)
	}

	if count > 0 {
		slog.Info("task:studio:reclaim_stale: reclaimed orphaned jobs", "count", count)
	}

	return nil
}

// HandleStudioRetryFailed retries all failed jobs in a studio batch (§75,
// ADR-076 §7). The task payload carries a batch_id; the processor retries
// all failed jobs in that batch asynchronously.
func HandleStudioRetryFailed(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "studio:retry_failed", studioProcessor != nil, []string{"batch_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			count, err := studioProcessor.RetryBatchFailed(ctx, ids[0])
			if err != nil {
				return err
			}

			slog.Info("task:studio:retry_failed: retried jobs", "batch_id", ids[0], "count", count)

			return nil
		})
}

// HandleMentorGenerateEmbedding generates a pgvector embedding for a
// mentor's bio (§102, ADR-110). Called after a mentor updates their bio.
func HandleMentorGenerateEmbedding(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "mentor:generate_embedding", mentorProcessor != nil, []string{"user_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			return mentorProcessor.GenerateEmbedding(ctx, ids[0])
		})
}

// HandleMentorUpdateMeilisearch syncs a mentor's profile to the
// Meilisearch mentors index (§102, ADR-110).
func HandleMentorUpdateMeilisearch(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "mentor:update_meilisearch", mentorProcessor != nil, []string{"user_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			return mentorProcessor.UpdateMeilisearch(ctx, ids[0])
		})
}

// HandleMentorshipNotifyApplicationDecision sends the applicant an in-app
// notification after an admin approve/decline (§102 2026-11-28).
func HandleMentorshipNotifyApplicationDecision(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "mentorship:notify_application_decision", mentorProcessor != nil, []string{"application_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			return mentorProcessor.NotifyApplicationDecisionDispatch(ctx, ids[0])
		})
}

// HandleEmbassyPoll polls a monitored embassy's booking page for open
// appointment slots (§91, ADR-099). When availability is detected the
// processor enqueues embassy:dispatch_alerts for the matching slug.
func HandleEmbassyPoll(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "embassy:poll", embassyAlerterProcessor != nil, []string{"embassy_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			return embassyAlerterProcessor.PollEmbassy(ctx, ids[0])
		})
}

// HandleEmbassyDispatchAlerts dispatches notifications to all users with an
// active alert matching the embassy whose availability was detected (§91).
func HandleEmbassyDispatchAlerts(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "embassy:dispatch_alerts", embassyAlerterProcessor != nil, []string{},
		func(ctx context.Context, ids []pgtype.UUID, p map[string]string) error {
			return embassyAlerterProcessor.DispatchAlerts(ctx, p["embassy_slug"])
		})
}

// HandleEmbassyExpireChecks transitions appointment_alerts past their
// expires_at from 'active' to 'expired' (§91, ADR-099). Nightly sweep.
func HandleEmbassyExpireChecks(ctx context.Context, _ *asynq.Task) error {
	return countTask(ctx, "embassy:expire_checks", "expired alerts", embassyAlerterProcessor != nil,
		func(ctx context.Context) (int, error) { return embassyAlerterProcessor.ExpireAlerts(ctx) })
}

// HandleEmbassySchedulePolls enqueues embassy:poll tasks for all active
// monitored embassies whose poll_interval_seconds has elapsed since
// last_polled_at (§91, ADR-099). Runs every 5 minutes on the low queue so
// each embassy is polled at its own configured interval.
func HandleEmbassySchedulePolls(ctx context.Context, _ *asynq.Task) error {
	if embassyAlerterProcessor == nil {
		slog.Warn("task:embassy:schedule_polls: no processor registered, skipping")
		return nil
	}

	n, err := embassyAlerterProcessor.ScheduleDuePolls(ctx)
	if err != nil {
		return fmt.Errorf("task:embassy:schedule_polls: %w", err)
	}

	if n > 0 {
		slog.Info("task:embassy:schedule_polls: enqueued polls", "count", n)
	}

	return nil
}

// HandleCalendarStalenessCheck marks recurring calendar entries as
// 'unverified' when their staleness_check_due date has passed (§86, ADR-094).
// Nightly sweep on the low queue. §86 Staleness Management: "admin notified
// to re-verify" — each flipped entry fans a calendar_stale_review
// notification out to every calendar.review holder, deduped per entry for
// 30 days so a stuck entry reminds monthly rather than nightly.
func HandleCalendarStalenessCheck(ctx context.Context, _ *asynq.Task) error {
	if calendarProcessor == nil {
		slog.Warn("task:calendar:staleness_check: no processor registered, skipping")
		return nil
	}

	stale, err := calendarProcessor.FlagStaleEntries(ctx)
	if err != nil {
		return fmt.Errorf("task:calendar:staleness_check: %w", err)
	}

	slog.Info("task:calendar:staleness_check: flagged stale entries", "count", len(stale))

	if len(stale) > 0 {
		notifyStaleCalendarEntries(ctx, stale)
	}

	return nil
}

// notifyStaleCalendarEntries fans the re-verification alert out to every
// holder of calendar.review. Best-effort per recipient, mirroring
// notifyBrokenLinks: failures are logged and never fail the sweep.
func notifyStaleCalendarEntries(ctx context.Context, stale []CalendarStaleEntry) {
	if notificationCreator == nil {
		slog.Warn("task:calendar:staleness_check: no notification creator registered, skipping admin alerts")
		return
	}

	q := gen.New(dbPool.Reader)

	recipients, err := q.ListUserIDsByPermissionKey(ctx, "calendar.review")
	if err != nil {
		slog.Error("task:calendar:staleness_check: list notify recipients failed", "error", err)
		return
	}

	if len(recipients) == 0 {
		slog.Info("task:calendar:staleness_check: no calendar.review holders to notify")
		return
	}

	const staleReminderDays = int32(30)
	subjectType := "calendar_entry"

	for _, se := range stale {
		title := "Calendar entry needs re-verification"
		body := fmt.Sprintf("Recurring entry %q has passed its staleness check date and is now showing as unverified. Re-verify it against the official source.", se.Title)

		for _, recipientID := range recipients {
			notified, err := q.ExistsRecentNotificationBySubject(ctx, gen.ExistsRecentNotificationBySubjectParams{
				RecipientID:      recipientID,
				NotificationType: "calendar_stale_review",
				SubjectType:      &subjectType,
				SubjectID:        se.ID,
				Days:             staleReminderDays,
			})
			if err != nil {
				slog.Error("task:calendar:staleness_check: notification dedup check failed", "error", err)
			} else if notified {
				continue
			}

			// The notification centre only navigates in-app paths (starts
			// with '/'), and the admin panel is a separate app/domain — an
			// admin-prefixed path would be a dead link in the main app.
			// Following the visa-routes broken-link precedent, link to the
			// public surface where the unverified entry displays its
			// warning; moderators reach the review queue from there.
			if err := notificationCreator.CreateNotification(ctx, recipientID,
				"calendar_stale_review", "system", pgtype.UUID{},
				subjectType, se.ID, title, body, "/calendar"); err != nil {
				slog.Error("task:calendar:staleness_check: stale-entry notification insert failed", "error", err, "recipient_id", recipientID.String())
				continue
			}
		}
	}
}

// HandleCalendarSendReminders dispatches notifications to subscribers at
// 90/30/7-day marks before each published calendar entry (§86, ADR-094).
// Daily sweep on the default queue.
func HandleCalendarSendReminders(ctx context.Context, _ *asynq.Task) error {
	return countTask(ctx, "calendar:send_reminders", "dispatched reminders", calendarProcessor != nil,
		func(ctx context.Context) (int, error) { return calendarProcessor.SendReminders(ctx) })
}

// HandleMutualAidExpire expires mutual aid posts past their 30-day
// expires_at and sends a 3-day-prior notification to owners whose posts
// are about to expire (§85, ADR-093). Nightly sweep on the low queue.
func HandleMutualAidExpire(ctx context.Context, _ *asynq.Task) error {
	return countTask(ctx, "mutual_aid:expire", "expired posts", mutualAidProcessor != nil,
		func(ctx context.Context) (int64, error) { return mutualAidProcessor.ExpirePosts(ctx) })
}

// linkCheckSpec configures a check_links sweep: the select query returning
// (id, url) rows, the update query that stamps source_url_last_checked, and
// the log labels for the entity being checked.
type linkCheckSpec struct {
	selectQ   string
	updateQ   string
	idLabel   string
	urlColumn string
	noun      string

	// notifyPerm fans an in-app notification out to every holder of this
	// permission node when a checked URL 404s (§90: "404 response → admin
	// notification flagging a potential rule change"). Empty disables the
	// notification path.
	notifyPerm      string
	notifyType      string // notification_types key — must be seeded
	notifyTitle     string
	notifyActionURL string
	// notifySubjectType is the notifications.subject_type value — the
	// entity type ("visa_route"), not the log noun ("routes").
	notifySubjectType string
}

// checkedLink is one (entity id, URL) row scanned by checkBrokenLinks.
type checkedLink struct {
	id  pgtype.UUID
	url string
}

// checkBrokenLinks runs a check_links sweep: HEAD-checks each URL returned by
// selectQ, logs a warning for URLs returning 404, and stamps
// source_url_last_checked on the checked rows. Shared by the credential and
// visa-route link checks which differ only in table/column names.
func checkBrokenLinks(ctx context.Context, taskName string, spec linkCheckSpec) error {
	if dbPool == nil {
		slog.Warn("task:" + taskName + ": no db pool registered, skipping")
		return nil
	}

	rows, err := dbPool.Reader.Query(ctx, spec.selectQ)
	if err != nil {
		return fmt.Errorf("task:%s: query %s: %w", taskName, spec.noun, err)
	}

	defer rows.Close()

	var items []checkedLink

	for rows.Next() {
		var it checkedLink

		var urlPtr *string
		if err := rows.Scan(&it.id, &urlPtr); err != nil {
			return fmt.Errorf("task:%s: scan row: %w", taskName, err)
		}

		if urlPtr != nil {
			it.url = *urlPtr
			items = append(items, it)
		}
	}

	if err := rows.Err(); err != nil {
		return fmt.Errorf("task:%s: iterate rows: %w", taskName, err)
	}

	// SSRF-safe client (linkpreview): dial-time private-IP block on every
	// hop + redirect revalidation, so a stored URL can't be pointed at
	// internal infrastructure. The per-request timeout rides the context.
	client := ssrfguard.NewSafeHTTPClient()
	broken := 0

	var brokenItems []checkedLink

	for _, it := range items {
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodHead, it.url, nil)
		if err != nil {
			cancel()
			slog.Warn("task:"+taskName+": invalid URL", spec.idLabel, it.id.String(), "url", it.url, "error", err)
			continue
		}

		resp, err := client.Do(req)
		cancel()
		if err != nil {
			slog.Warn("task:"+taskName+": request failed", spec.idLabel, it.id.String(), "url", it.url, "error", err)
			continue
		}

		_ = resp.Body.Close()

		// Some government sites reject HEAD (405/501) while the page itself
		// is fine — a method rejection isn't a broken link, so retry with
		// GET before recording a 404.
		if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented {
			reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			getReq, gerr := http.NewRequestWithContext(reqCtx, http.MethodGet, it.url, nil)
			if gerr != nil {
				cancel()
				continue
			}

			resp, err = client.Do(getReq)
			cancel()
			if err != nil {
				slog.Warn("task:"+taskName+": GET fallback failed", spec.idLabel, it.id.String(), "url", it.url, "error", err)
				continue
			}

			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
		}

		if resp.StatusCode == http.StatusNotFound {
			broken++
			brokenItems = append(brokenItems, it)

			slog.Warn("task:"+taskName+": "+spec.urlColumn+" returns 404", spec.idLabel, it.id.String(), "url", it.url)
		}
	}

	// Update source_url_last_checked for all checked rows.
	if len(items) > 0 {
		if _, err := dbPool.Writer.Exec(ctx, spec.updateQ); err != nil {
			slog.Error("task:"+taskName+": update last_checked failed", "error", err)
		}
	}

	slog.Info("task:"+taskName+": checked "+spec.noun, "total", len(items), "broken", broken)

	if len(brokenItems) > 0 && spec.notifyPerm != "" {
		notifyBrokenLinks(ctx, taskName, spec, brokenItems)
	}

	return nil
}

// notifyBrokenLinks fans an in-app notification out to every holder of
// spec.notifyPerm — §90 requires an admin notification (not just a log
// line) when a gov source URL 404s, since a moved government page usually
// signals a rule change. Best-effort: per-recipient failures are logged
// and never fail the sweep.
func notifyBrokenLinks(ctx context.Context, taskName string, spec linkCheckSpec, broken []checkedLink) {
	q := gen.New(dbPool.Reader)

	recipients, err := q.ListUserIDsByPermissionKey(ctx, spec.notifyPerm)
	if err != nil {
		slog.Error("task:"+taskName+": list notify recipients failed", "error", err)
		return
	}

	if len(recipients) == 0 {
		slog.Info("task:" + taskName + ": no recipients for broken-link notification, skipping")
		return
	}

	// The sweep runs weekly but a link can stay broken for months —
	// remind monthly, don't spam weekly. A recipient with a notification
	// for this subject younger than brokenLinkReminderDays is skipped.
	const brokenLinkReminderDays = int32(30)

	for _, it := range broken {
		title := spec.notifyTitle
		body := fmt.Sprintf("%s %s returned 404 — possible rule change. URL: %s", spec.noun, it.id.String(), it.url)
		subjectType := spec.notifySubjectType
		if subjectType == "" {
			subjectType = spec.noun
		}
		actorType := "system"

		for _, recipientID := range recipients {
			notified, err := q.ExistsRecentNotificationBySubject(ctx, gen.ExistsRecentNotificationBySubjectParams{
				RecipientID:      recipientID,
				NotificationType: spec.notifyType,
				SubjectType:      &subjectType,
				SubjectID:        it.id,
				Days:             brokenLinkReminderDays,
			})
			if err != nil {
				slog.Error("task:"+taskName+": notification dedup check failed", "error", err)
			} else if notified {
				continue
			}

			// BUG-030: full §35 pipeline (pref gate, WS, badge, channels).
			if notificationCreator == nil {
				return
			}

			if err := notificationCreator.CreateNotification(ctx, recipientID,
				spec.notifyType, actorType, pgtype.UUID{},
				subjectType, it.id, title, body, spec.notifyActionURL); err != nil {
				slog.Error("task:"+taskName+": broken-link notification insert failed", "error", err, "recipient_id", recipientID.String())
				continue
			}
		}
	}
}

// HandleCredentialsCheckLinks HEAD-checks regulatory_body_url on active
// credential pathways and logs pathways whose URLs return 404 so admins
// can review and update them (§94, ADR-102). Weekly sweep on the low
// queue. Also updates source_url_last_checked to today for each checked
// pathway.
func HandleCredentialsCheckLinks(ctx context.Context, _ *asynq.Task) error {
	return checkBrokenLinks(ctx, "credentials:check_links", linkCheckSpec{
		selectQ: `
SELECT id, regulatory_body_url
FROM credential_pathways
WHERE is_active = true
  AND regulatory_body_url IS NOT NULL
  AND regulatory_body_url != ''
`,
		updateQ: `
UPDATE credential_pathways
SET source_url_last_checked = now()::date, updated_at = now()
WHERE is_active = true
  AND regulatory_body_url IS NOT NULL
  AND regulatory_body_url != ''
`,
		idLabel:   "pathway_id",
		urlColumn: "regulatory_body_url",
		noun:      "pathways",
	})
}

// HandleVisaRoutesCheckLinks HEAD-checks gov_source_url on active+published
// visa routes and logs routes whose URLs return 404 so admins can review and
// update them (§90, ADR-098). Weekly sweep on the low queue. Also updates
// source_url_last_checked to today for each checked route.
func HandleVisaRoutesCheckLinks(ctx context.Context, _ *asynq.Task) error {
	return checkBrokenLinks(ctx, "visa_routes:check_links", linkCheckSpec{
		selectQ: `
SELECT id, gov_source_url
FROM visa_routes
WHERE is_active = true
  AND status = 'published'
  AND gov_source_url IS NOT NULL
  AND gov_source_url != ''
`,
		updateQ: `
UPDATE visa_routes
SET source_url_last_checked = now()::date, updated_at = now()
WHERE is_active = true
  AND status = 'published'
  AND gov_source_url IS NOT NULL
  AND gov_source_url != ''
`,
		idLabel:   "route_id",
		urlColumn: "gov_source_url",
		noun:      "routes",
		// §90 Data Maintenance: a 404 on a government source URL flags a
		// potential rule change — notify every visa_routes.manage holder.
		notifyPerm:        "visa_routes.manage",
		notifyType:        "visa_route.broken_link",
		notifyTitle:       "Visa route government source returned 404",
		notifyActionURL:   "/tools/visa-routes",
		notifySubjectType: "visa_route",
	})
}

// HandleCvFormatProcess processes a single CV format session via the AI
// Gateway (§95, ADR-103). The session_id is carried in the JSON payload.
// Default queue. Idempotent on session_id — re-processing a completed
// session is a no-op.
func HandleCvFormatProcess(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "cv_format:process", cvFormatterProcessor != nil, []string{"session_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			return cvFormatterProcessor.ProcessSession(ctx, ids[0])
		})
}

// HandleCvFormatSessionsPurge deletes cv_format_sessions rows past their
// expires_at (§95, ADR-103). Nightly sweep on the low queue.
func HandleCvFormatSessionsPurge(ctx context.Context, _ *asynq.Task) error {
	return countTask(ctx, "cv_format_sessions:purge", "purged expired sessions", cvFormatterProcessor != nil,
		func(ctx context.Context) (int64, error) { return cvFormatterProcessor.PurgeExpiredSessions(ctx) })
}

// HandleSopGenerate generates a single queued SOP draft via the AI
// Gateway (§110, ADR-121). The draft_id is carried in the JSON payload.
// Default queue. Idempotent on draft_id — re-processing a
// generated/failed draft is a no-op.
func HandleSopGenerate(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "sop:generate", sopProcessor != nil, []string{"draft_id"},
		func(ctx context.Context, ids []pgtype.UUID, _ map[string]string) error {
			return sopProcessor.ProcessDraft(ctx, ids[0])
		})
}

// HandleToolGenerateDraft produces a Content Agent draft row for one of
// the §§107–110 tool entities (ADR-118..121). The payload carries
// entity_type plus the admin form hints; the processor fans out to the
// matching service, which writes an ai_draft row for the unified HITL
// queue (ADR-088). Default queue. Not idempotent — each run creates one
// draft row; retries may create duplicates, acceptable for an
// admin-triggered generation.
func HandleToolGenerateDraft(ctx context.Context, t *asynq.Task) error {
	if toolDraftProcessor == nil {
		slog.Warn("task:tool:generate_draft: no processor registered, skipping")
		return nil
	}

	var p map[string]string
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("task:tool:generate_draft: invalid payload: %w", err)
	}

	entityType := p["entity_type"]
	if entityType == "" {
		return errors.New("task:tool:generate_draft: missing entity_type")
	}

	delete(p, "entity_type")

	if err := toolDraftProcessor.GenerateDraft(ctx, entityType, p); err != nil {
		return fmt.Errorf("task:tool:generate_draft: %w", err)
	}

	return nil
}

// HandleDigestGenerate assembles a new community digest edition from platform
// analytics (§84, ADR-092). Runs weekly on Sunday 22:00 UTC on the low queue.
// When triggered by the admin "Generate" button, the payload carries
// and optionally space_id for a per-Space digest.
func HandleDigestGenerate(ctx context.Context, t *asynq.Task) error {
	if digestProcessor == nil {
		slog.Warn("task:digest:generate: no processor registered, skipping")
		return nil
	}

	var p struct {
		SpaceID string `json:"space_id"`
		Manual  string `json:"manual"`
	}

	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("task:digest:generate: invalid payload: %w", err)
	}

	var spaceID pgtype.UUID
	if p.SpaceID != "" {
		if err := spaceID.Scan(p.SpaceID); err != nil {
			return fmt.Errorf("task:digest:generate: bad space_id: %w", err)
		}
	}

	// fullRun = platform-wide edition + per-space fan-out (empty space_id).
	// Admin manual triggers send the same empty payload but carry
	// manual=true — they bypass the cron leader lock and cadence gate so a
	// deliberate admin command is never silently skipped.
	fullRun := p.SpaceID == ""
	cronRun := fullRun && p.Manual != "true"
	if cronRun {
		// §84: digest.cadence (weekly|monthly). The cron still fires weekly;
		// a monthly cadence only generates in the first calendar week of the
		// month. Checked BEFORE the leader lock so a gated-out run does not
		// consume the day's lock (e.g. an operator flipping cadence to
		// weekly and re-dispatching the same day must not be blocked).
		cadence := "weekly"
		if appSettings != nil {
			cadence = appSettings.GetStringOr(ctx, "digest.cadence", "weekly")
		}
		if cadence == "monthly" && time.Now().UTC().Day() > 7 {
			slog.Info("task:digest:generate: monthly cadence — skipping outside first week of month")
			return nil
		}

		// §84/§10: jc:digest_cron_lock:{YYYY-MM-DD} leader lock (25h TTL,
		// valkey-keys-catalog.md) — a duplicate cron dispatch across
		// instances must not regenerate the day's editions. On a Valkey
		// error we proceed anyway: generation is idempotent per the
		// upsert-on-draft behaviour, so availability beats strictness.
		if rdb != nil {
			lockKey := "jc:digest_cron_lock:" + time.Now().UTC().Format("2006-01-02")
			ok, err := rdb.SetNX(ctx, lockKey, "1", 25*time.Hour).Result()
			if err != nil {
				slog.Warn("task:digest:generate: cron lock check failed — proceeding", "error", err)
			} else if !ok {
				slog.Info("task:digest:generate: cron lock held — skipping duplicate run")
				return nil
			}
		}
	}

	if err := digestProcessor.GenerateEdition(ctx, spaceID); err != nil {
		return fmt.Errorf("task:digest:generate: %w", err)
	}

	slog.Info("task:digest:generate: edition assembled", "space_id", p.SpaceID)

	// §84 per-Space digests: the weekly cron (empty payload) also produces a
	// localised edition for every Space with recent activity — without this
	// only the platform-wide edition ever existed and the space widget
	// stayed permanently empty (audit DG-01). "Active" = published content
	// or forum threads in the digest window; bounded at 100 spaces per run.
	// The window comes from digest.recent_window_days (audit BUG-006 — the
	// 7-day literal was hardcoded). Runs carrying an explicit space_id skip
	// this fan-out.
	if fullRun && dbPool != nil {
		recentDays := 7
		if appSettings != nil {
			recentDays = appSettings.GetIntOr(ctx, "digest.recent_window_days", recentDays)
		}
		rows, err := dbPool.Reader.Query(ctx, `
SELECT DISTINCT active_spaces.space_id FROM (
	SELECT space_id FROM contents
	 WHERE space_id IS NOT NULL AND status = 'published' AND deleted_at IS NULL
	   AND created_at >= now() - make_interval(days => $1)
	UNION
	SELECT space_id FROM forum_threads
	 WHERE space_id IS NOT NULL AND deleted_at IS NULL
	   AND created_at >= now() - make_interval(days => $1)
) active_spaces
JOIN spaces sp ON sp.id = active_spaces.space_id AND sp.deleted_at IS NULL
LIMIT 100`, recentDays)
		if err != nil {
			slog.Warn("task:digest:generate: active space scan failed", "error", err)
			return nil
		}
		var spaceIDs []pgtype.UUID
		for rows.Next() {
			var sid pgtype.UUID
			if err := rows.Scan(&sid); err == nil && sid.Valid {
				spaceIDs = append(spaceIDs, sid)
			}
		}
		rows.Close()

		for _, sid := range spaceIDs {
			if err := digestProcessor.GenerateEdition(ctx, sid); err != nil {
				slog.Warn("task:digest:generate: per-space edition failed", "space_id", sid.String(), "error", err)
			}
		}

		slog.Info("task:digest:generate: per-space fan-out complete", "spaces", len(spaceIDs))
	}

	return nil
}

// HandleDigestAutoPublish is the hourly cron body for §84: it publishes every
// draft/review digest edition whose 1-hour admin review window has elapsed
// (scheduled_for <= now()) and enqueues digest:send_email per edition. The
// processor is nil-safe (skips when no DigestProcessor is registered). The
// task carries no payload — it sweeps all platforms in a single UPDATE.
// Ref: japaconnect-engineering/sections/84-community-digest-widget.md.
func HandleDigestAutoPublish(ctx context.Context, _ *asynq.Task) error {
	if digestProcessor == nil {
		slog.Warn("task:digest:auto_publish: no processor registered, skipping")
		return nil
	}

	published, err := digestProcessor.AutoPublishDueEditions(ctx)
	if err != nil {
		return fmt.Errorf("task:digest:auto_publish: %w", err)
	}

	slog.Info("task:digest:auto_publish: complete", "published", published)

	return nil
}

// HandleDigestSendEmail sends a published digest edition to members with the
// digest notification preference enabled (§84, ADR-092). Runs on the default
// queue when an edition is published. Reuses §62 Newsletter infrastructure.
func HandleDigestSendEmail(ctx context.Context, t *asynq.Task) error {
	if digestProcessor == nil {
		slog.Warn("task:digest:send_email: no processor registered, skipping")
		return nil
	}

	var p struct {
		EditionID string `json:"edition_id"`
	}

	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("task:digest:send_email: invalid payload: %w", err)
	}

	var editionID pgtype.UUID
	if err := editionID.Scan(p.EditionID); err != nil {
		return fmt.Errorf("task:digest:send_email: bad edition_id: %w", err)
	}

	if err := digestProcessor.SendEditionEmail(ctx, editionID); err != nil {
		return fmt.Errorf("task:digest:send_email: %w", err)
	}

	slog.Info("task:digest:send_email: sent", "edition_id", p.EditionID)

	return nil
}

// HandleJapaStageRecommend dispatches the §87 stage-change fan-out: tool
// recommendation notification, JapaBot peer card update via Honcho, and a
// Readiness Assessment prompt when stage=planning and the member has no
// completed assessment. Enqueued fire-and-forget by PATCH /me/japa-stage.
func HandleJapaStageRecommend(ctx context.Context, t *asynq.Task) error {
	if japaStageProcessor == nil {
		slog.Warn("task:japa_stage:recommend: no processor registered, skipping")
		return nil
	}

	var p struct {
		UserID             string `json:"user_id"`
		Stage              string `json:"stage"`
		Intent             string `json:"intent"`
		DestinationSpaceID string `json:"destination_space_id"`
	}

	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("task:japa_stage:recommend: invalid payload: %w", err)
	}

	var userID pgtype.UUID
	if err := userID.Scan(p.UserID); err != nil {
		return fmt.Errorf("task:japa_stage:recommend: bad user_id: %w", err)
	}

	if err := japaStageProcessor.RecommendForStage(ctx, userID, p.Stage, p.Intent, p.DestinationSpaceID); err != nil {
		return fmt.Errorf("task:japa_stage:recommend: %w", err)
	}

	slog.Info("task:japa_stage:recommend: dispatched", "user_id", p.UserID, "stage", p.Stage)

	return nil
}

// HandlePlanningGroupExpire soft-deletes planning groups whose expires_at has
// passed (§82, ADR-090). Nightly sweep on the low queue.
func HandlePlanningGroupExpire(ctx context.Context, _ *asynq.Task) error {
	return countTask(ctx, "planning_group:expire", "expired groups", planningGroupProcessor != nil,
		func(ctx context.Context) (int64, error) { return planningGroupProcessor.ExpireGroups(ctx) })
}

// HandlePlanningGroupCheckinReminder sends weekly check-in reminders to
// planning group members who haven't checked in this week (§82, ADR-090).
// Weekly sweep on the default queue.
func HandlePlanningGroupCheckinReminder(ctx context.Context, _ *asynq.Task) error {
	return countTask(ctx, "planning_group:checkin_reminder", "sent reminders", planningGroupProcessor != nil,
		func(ctx context.Context) (int64, error) { return planningGroupProcessor.SendCheckinReminders(ctx) })
}

// HandleScamAlertNotifySubscribers fans out scam-alert notifications to
// subscribers of the confirmed report's destination space, awards the
// Community Guardian badge to the reporter (§64), and enqueues
// wallet:award_points for the reporter (§81, ADR-089). Fire-and-forget on
// the default queue.
func HandleScamAlertNotifySubscribers(ctx context.Context, t *asynq.Task) error {
	return procTask(ctx, t, "scam_alert:notify_subscribers", scamAlertProcessor != nil, []string{"report_id"},
		func(ctx context.Context, ids []pgtype.UUID, m map[string]string) error {
			return scamAlertProcessor.NotifySubscribers(ctx, ids[0], m["prev_status"])
		})
}

// HandleVisaTimelineRefreshStats recomputes the visa_processing_stats
// aggregate table from shared, non-deleted visa_timelines and their
// milestones (§83, ADR-091). Runs nightly on the low queue in cron mode
// (no payload); the processor iterates all platforms internally.
func HandleVisaTimelineRefreshStats(ctx context.Context, _ *asynq.Task) error {
	return countTask(ctx, "visa_timeline:refresh_stats", "refreshed stat rows", visaTimelineProcessor != nil,
		func(ctx context.Context) (int64, error) { return visaTimelineProcessor.RefreshStats(ctx) })
}

// HandleVisaTimelinePromptUpdate sends a weekly nudge to members with
// in-progress visa timelines (no decision/visa_issued milestone) prompting
// them to add a milestone (§83, ADR-091). Runs weekly on the low queue in
// cron mode (no payload); the processor iterates all platforms internally.
func HandleVisaTimelinePromptUpdate(ctx context.Context, _ *asynq.Task) error {
	return countTask(ctx, "visa_timeline:prompt_update", "sent prompts", visaTimelineProcessor != nil,
		func(ctx context.Context) (int64, error) { return visaTimelineProcessor.PromptUpdate(ctx) })
}
