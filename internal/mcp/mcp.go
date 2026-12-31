// Package mcp implements the JapaConnect Model Context Protocol (MCP) bridge.
// // Ref: japaconnect-engineering/sections/119-mcp-server.md
// Ref: japaconnect-engineering/adr/ADR-116-mcp-server.md
// // The bridge is a deterministic, LLM-free tool surface. Clients send JSON-RPC
// 2.0 requests to POST /api/v1/mcp or open an SSE stream via GET /api/v1/mcp;
// the server maps tools/list and tools/call onto the existing ai.Executor
// (Section 103), preserving RBAC, privacy, HITL, and the
// ai_agent_sessions/ai_agent_tool_calls audit trail.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jedafe/japa/internal/brand"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/publicapi"
)

const (
	protocolVersion = "2024-11-05"
	serverName      = "japa-mcp"

	serverVersion = "1.0.0"
	// maxBodyBytes bounds per-request memory on the authenticated agent
	// surface. Sized at 8 MiB (spec 2026-12-31-content-imagery §10.1):
	// large enough for media.ingest_bytes carrying ~5 MiB of decoded
	// imagery (base64 4/3 inflation plus the JSON-RPC envelope) — the
	// largest legitimate tool payload — small enough that in-flight
	// request memory stays bounded. It is a transport constant, not a
	// per-tool limit.
	maxBodyBytes = 8 << 20 // 8 MiB
	maxBatchSize = 100     // bounds a single JSON-RPC batch POST

	// serverInstructions rides the initialize result. OpenAI's submission
	// scan imports it and Anthropic reviewers read it — keep it accurate:
	// the surface is a read-mostly tool catalog over the user's account.
	serverInstructionsText = "exposes read tools over published content, " +
		"spaces, visa and scholarship guides, scam alerts, and feeds, plus the " +
		"search/fetch deep-research aliases. Write tools appear only for " +
		"callers whose credentials allow them."
)

// supportedClientVersions lists protocol versions the bridge can echo back
// during negotiation. latestProtocolVersion is what initialize returns when
// the client asks for a version we do not list — the MCP spec wants the
// server to answer with a version it supports rather than hard-rejecting, so
// hosted connectors (which request e.g. 2025-06-18) still get a usable
// session over our stateless subset.
var supportedClientVersions = []string{protocolVersion, "2025-03-26", "2025-06-18", "2025-11-25"}

// serverTitle resolves the configured brand name — cfg.SiteName captured at
// startup via brand.Set (the general.site_name system setting does not feed
// this path). Falls back to brand.Default.
func serverTitle() string { return brand.Get() }

func serverInstructions() string { return serverTitle() + " " + serverInstructionsText }

const latestProtocolVersion = "2025-11-25"

func supportsProtocolVersion(v string) bool {
	for _, sv := range supportedClientVersions {
		if sv == v {
			return true
		}
	}

	return false
}

type mcpContextKey struct{ name string }

var apiKeyCallerKey = mcpContextKey{"api_key_caller"}

// isAPIKeyCaller reports whether the request was authenticated with an API
// key (vs a user JWT). API-key callers get a read-only tool catalog.
func isAPIKeyCaller(ctx context.Context) bool {
	v, _ := ctx.Value(apiKeyCallerKey).(bool)
	return v
}

// toolGate is the access policy for a tool exposed to external callers.
// scope applies to API-key callers only (JWT callers are RBAC-gated at
// agent.use). minTier applies to BOTH auth types — it gates the caller's
// subscription tier, mirroring RequireTier on the REST surface so MCP
// cannot bypass premium endpoints.
type toolGate struct {
	scope   string
	minTier string
}

// agentWriteScope is the admin-only §47 scope that elevates an API key past
// the read-only apiKeyToolGates map to its owner's full RBAC-filtered
// catalog (§119 v1.3). It cannot be self-minted or granted via OAuth —
// only a caller holding api.keys.manage may put it on a key.
const agentWriteScope = "agent.write"

// Shared gate/alias strings — the tool names and read scopes referenced
// across the gate map, the deep-research alias table, and the visibility
// filter. One spelling, one definition.
const (
	scopeAPIReadContent = "api.read.content"
	toolContentRead     = "content.read"
	toolContentSearch   = "content.search"
	aliasSearch         = "search"
	aliasFetch          = "fetch"
	tierPro             = "pro"
)

// apiKeyToolGates is the read-only tool set exposed to API-key callers,
// plus the premium gates mirrored from the REST routes. JWT callers keep
// their full RBAC-filtered catalog but still hit the minTier check. API
// keys carrying agentWriteScope skip this map entirely (toolDeniedWithTier).
var apiKeyToolGates = map[string]toolGate{
	toolContentRead:   {scope: scopeAPIReadContent},
	toolContentSearch: {scope: scopeAPIReadContent},
	// content.compose_status closes the async composition loop for
	// lane-scoped editorial keys (ADR-144): without it a key that may
	// content.compose cannot check whether the job finished. Read-only;
	// per-user ownership scoping lives in the handler itself.
	"content.compose_status": {scope: scopeAPIReadContent},
	"spaces.find":            {scope: "api.read.spaces"},
	"spaces.read":            {scope: "api.read.spaces"},
	"spaces.list":            {scope: "api.read.spaces"},
	"scholarship.search":     {scope: "api.read.education"},
	"visa.search":            {scope: "api.read.visa"},
	"visa.get":               {scope: "api.read.visa"},
	"visa.compare":           {scope: "api.read.visa", minTier: tierPro},
	"university.get":         {scope: "api.read.education"},
	"destination.brief":      {scope: "api.read.brief", minTier: tierPro},
	// Agent data API Phase 2 (spec 2026-09-24-agent-data-api-phase2) —
	// feeds, scam alerts, semantic search. Scopes mirror the REST routes;
	// search.semantic is premium like its RequireTier("pro") REST gate.
	"feeds.explore":   {scope: scopeAPIReadContent},
	"feeds.for_you":   {scope: "api.read.me"},
	"scam.list":       {scope: "api.read.safety"},
	"scam.get":        {scope: "api.read.safety"},
	"search.semantic": {scope: "api.read.search", minTier: tierPro},
	// rag.search was restored to the key-caller allowlist after the §69
	// scoped-retrieval amendment landed — retrieval is viewer-scoped to the
	// key owner, so raw chunks cannot leak non-visible entities. Gated like
	// search.semantic: api.read.search scope + pro tier.
	"rag.search": {scope: "api.read.search", minTier: tierPro},
	// Persona catalog tools are agent infrastructure, not public REST
	// data, so they gate on agent.use itself. The RBAC persona.view
	// filter in CatalogForUser still applies to the key's owner.
	"persona_voices.list": {scope: agentUsePermission},
	"persona_voices.read": {scope: agentUsePermission},
	"personas.list":       {scope: agentUsePermission},
	"personas.read":       {scope: agentUsePermission},
	// Intel read tools (migration 000842) — agent infrastructure like the
	// persona catalog, so they gate on agent.use for key callers. The
	// executor still enforces each tool's catalog permission
	// (intel.sources.view / intel.review.view) on the key owner.
	"intel.source.get":  {scope: agentUsePermission},
	"intel.record.get":  {scope: agentUsePermission},
	"intel.record.list": {scope: agentUsePermission},
	// intel.raw_document.get / intel.extraction_schema.get (migration
	// 001333) — the read half of the external-extraction loop; same
	// agent-infrastructure gate as the intel reads above. The executor
	// still enforces intel.review.view on the key owner underneath.
	"intel.raw_document.get":      {scope: agentUsePermission},
	"intel.extraction_schema.get": {scope: agentUsePermission},
	// col.city.get (migration 000843) — §72 cost-of-living data is public
	// on the calculator surface but has no api.read.* scope of its own, so
	// it gates on agent.use like the other agent-infrastructure reads.
	"col.city.get": {scope: agentUsePermission},
	// spaces.types.list is taxonomy discovery required before a governed
	// space-creation lane write; executor visibility/RBAC still applies.
	"spaces.types.list": {scope: agentUsePermission},
	// Roadmap read tools (migration 000928) — agent infrastructure like
	// the intel reads; the catalog's roadmap.view RBAC filter still
	// applies to the key owner. The write tools are deliberately absent from
	// this read gate; lane/full-write authorization is handled separately.
	"roadmap.categories.list": {scope: agentUsePermission},
	"roadmap.items.list":      {scope: agentUsePermission},
	"roadmap.item.get":        {scope: agentUsePermission},
	// §120 ChatGPT deep-research aliases — same gate as the underlying
	// content.search / content.read tools.
	aliasSearch: {scope: scopeAPIReadContent},
	aliasFetch:  {scope: scopeAPIReadContent},
	// §119 v1.8 (ADR-144) — editorial-surface read tools gate on
	// agent.use, the same infra-read pattern as the persona catalog,
	// intel reads, col.city.get, and the roadmap reads above. A
	// lane-scoped credential must be able to plan and dedupe before it
	// writes; the executor enforces visibility/RBAC underneath for every
	// caller class, so this widens reachability, not visibility.
	"docs.list":                {scope: agentUsePermission},
	"docs.read":                {scope: agentUsePermission},
	"wiki_page.list":           {scope: agentUsePermission},
	"wiki_page.read":           {scope: agentUsePermission},
	"wiki_page.revisions.list": {scope: agentUsePermission},
	"wiki.entity_fields.get":   {scope: agentUsePermission},
	"academy.tracks.list":      {scope: agentUsePermission},
	"academy.modules.list":     {scope: agentUsePermission},
	"academy.lessons.list":     {scope: agentUsePermission},
	"comparison.list":          {scope: agentUsePermission},
	"comparison.read":          {scope: agentUsePermission},
	"comparison.types.list":    {scope: agentUsePermission},
	"custom_fields.list":       {scope: agentUsePermission},
	"custom_field_groups.list": {scope: agentUsePermission},
	"custom_field_values.read": {scope: agentUsePermission},
	"content_types.list":       {scope: agentUsePermission},
	"guide_categories.list":    {scope: agentUsePermission},
	"tools.list":               {scope: agentUsePermission},
	"tools.read":               {scope: agentUsePermission},
	"menu.list":                {scope: agentUsePermission},
	"publishing.preflight":     {scope: agentUsePermission},
	"publishing.verify":        {scope: agentUsePermission},
	"media.list":               {scope: agentUsePermission},
	"media.get":                {scope: agentUsePermission},
	// agent.capabilities is self-introspection only; spec.search remains
	// RBAC-gated by agent.spec_search underneath. Both are required by
	// lane-scoped publishing credentials without full agent.write (§119 v1.10).
	"agent.capabilities": {scope: agentUsePermission},
	"spec.search":        {scope: agentUsePermission},
	// Campaign reads are lane-scoped workflow infrastructure: external
	// executors need item ids, target linkage, and terminal state without
	// full agent.write. campaign.view remains executor-enforced underneath
	// (§119 v1.13).
	"content.campaign.list": {scope: agentUsePermission},
	"content.campaign.get":  {scope: agentUsePermission},
	// Non-persisting authoring copilots and operational reads needed by
	// lane-scoped publishing workflows (§119 v1.11). Their executor RBAC
	// nodes and AI quota/cost controls still apply underneath.
	"content.list":           {scope: agentUsePermission},
	"content.generate_draft": {scope: agentUsePermission},
	"content.generate_og":    {scope: agentUsePermission},
	"content.improve":        {scope: agentUsePermission},
	"content.suggest_tags":   {scope: agentUsePermission},
	"content.summarize":      {scope: agentUsePermission},
	"external.search":        {scope: agentUsePermission},
	"external.fetch":         {scope: agentUsePermission},
	"settings.get":           {scope: agentUsePermission},
	"roadmap.release.get":    {scope: agentUsePermission},
	"roadmap.releases.list":  {scope: agentUsePermission},
	// §119 v1.12 — the release workflow's entry-queue read is part of the
	// lane-scoped operational read set; roadmap.view remains enforced below.
	"roadmap.entries.list": {scope: agentUsePermission},
	// tags.list is the lone non-agent.use addition: tags are public
	// data with an existing §47 read scope of their own.
	"tags.list": {scope: "api.read.tags"},
}

// SessionStore is the subset of gen.Queries the MCP server needs to create
// and close the per-tool-call audit session.
// apiKeyWriteScopes maps write tools to the granular scope that
// laneEditorialWrite is the agent.write.editorial lane value — scoped
// editorial content operations (ADR-144).
const laneEditorialWrite = "agent.write.editorial"

// authorizes them for delegated credentials (API keys and OAuth
// tokens). Two scope families (§47, ADR-143/ADR-144):
//
//   - user-authoring lanes (api.write.*) — OAuth-consentable; the
//     asset belongs to the consenting user.
//   - editorial lanes (agent.write.<surface>) — admin-granted only,
//     never OAuth. Each lane unlocks exactly one editorial surface
//     so publishing operators no longer need full-catalog agent.write.
//
// Platform-structure and server-side generation operations (settings.set,
// menu.*, spaces.update, persona editing, server-generated campaigns,
// regeneration, intel pipelines, field/group definitions, forum writes,
// user profile) are deliberately absent — they remain full agent.write
// only. Host-executed external campaign import/attachment and the narrow
// creation-only spaces/personas provisioning lanes are scoped exceptions
// because they perform no server inference. The executor's RBAC
// catalog filter still applies the key owner's permission nodes
// underneath every lane.
var apiKeyWriteScopes = map[string]string{
	// User-authoring lanes (OAuth-consentable).
	"content.create":       "api.write.content",
	"content.create_draft": "api.write.content",
	"content.update":       "api.write.content",
	"content.delete":       "api.write.content",
	"content.add_tags":     "api.write.content",
	"content.remove_tags":  "api.write.content",
	"comments.create":      "api.write.comments",
	"comments.update":      "api.write.comments",
	"comments.delete":      "api.write.comments",
	"comments.vote":        "api.write.comments",
	"media.ingest_url":     "api.write.media",
	"media.update":         "api.write.media",
	"media.delete":         "api.write.media",
	// Content imagery tools (spec 2026-12-31 §10) — same media lane as
	// the rest of the library writes; the dedicated media.generate RBAC
	// node additionally gates generation inside the executor.
	"media.capture_screenshot": "api.write.media",
	"media.generate_image":     "api.write.media",
	"media.ingest_bytes":       "api.write.media",

	// agent.write.editorial — editorial content operations.
	"content.compose":              laneEditorialWrite,
	"content.bulk_create":          laneEditorialWrite,
	"content.bulk_publish":         laneEditorialWrite,
	"content.publish":              laneEditorialWrite,
	"custom_field_values.bulk_set": laneEditorialWrite,
	"custom_field_values.set":      laneEditorialWrite,

	// agent.write.docs — documentation surface.
	"docs.approve":  "agent.write.docs",
	"docs.create":   "agent.write.docs",
	"docs.delete":   "agent.write.docs",
	"docs.organize": "agent.write.docs",
	"docs.publish":  "agent.write.docs",
	"docs.update":   "agent.write.docs",

	// agent.write.wiki — destination wiki surface.
	"wiki.generate_draft":       "agent.write.wiki",
	"wiki.refresh_space":        "agent.write.wiki",
	"wiki_page.create":          "agent.write.wiki",
	"wiki_page.delete":          "agent.write.wiki",
	"wiki_page.review_revision": "agent.write.wiki",
	"wiki_page.submit_revision": "agent.write.wiki",
	"wiki_page.update":          "agent.write.wiki",

	// agent.write.academy — academy curriculum surface.
	"academy.lessons.create":  "agent.write.academy",
	"academy.lessons.reorder": "agent.write.academy",
	"academy.lessons.update":  "agent.write.academy",
	"academy.modules.create":  "agent.write.academy",
	"academy.modules.delete":  "agent.write.academy",
	"academy.modules.reorder": "agent.write.academy",
	"academy.modules.update":  "agent.write.academy",
	"academy.tracks.create":   "agent.write.academy",
	"academy.tracks.update":   "agent.write.academy",

	// agent.write.roadmap — roadmap/changelog surface.
	"roadmap.entries.ingest":       "agent.write.roadmap",
	"roadmap.item.create":          "agent.write.roadmap",
	"roadmap.item.set_status":      "agent.write.roadmap",
	"roadmap.item.update":          "agent.write.roadmap",
	"roadmap.release.attach_items": "agent.write.roadmap",
	"roadmap.release.create":       "agent.write.roadmap",
	"roadmap.release.set_status":   "agent.write.roadmap",
	"roadmap.release.update":       "agent.write.roadmap",

	// agent.write.intel — external-extraction submission onto intel records
	// (specs/2026-12-14-external-intel-extraction.md). Never approves or
	// promotes; the review queue stays the human gate.
	"intel.extract_external": "agent.write.intel",

	// agent.write.campaigns — deterministic host-executed campaign import
	// and outcome attachment (specs/2026-12-15-external-content-campaigns.md).
	// These never invoke server-side planning/generation or publish/approve
	// targets; server-generated create/run remain full-write-only.
	"content.campaign.create_external": "agent.write.campaigns",
	"content.campaign.attach_external": "agent.write.campaigns",

	// agent.write.spaces / agent.write.personas — deterministic creation-only
	// provisioning lanes (specs/2026-12-15-governed-agent-provisioning.md).
	// They deliberately exclude update/delete/admin operations; sensitive owner
	// RBAC nodes remain enforced underneath.
	"spaces.create":   "agent.write.spaces",
	"personas.create": "agent.write.personas",

	// agent.write.comparisons — comparison engine.
	"comparison.add_dimension": "agent.write.comparisons",
	"comparison.create":        "agent.write.comparisons",
	"comparison.fill_values":   "agent.write.comparisons",
	"comparison.promote":       "agent.write.comparisons",
	"comparison.refresh":       "agent.write.comparisons",

	// agent.write.records — tool-record reference data CRUD + assign_geo.
	"appointment_alert.create":             "agent.write.records",
	"appointment_alert.delete":             "agent.write.records",
	"appointment_alert.update":             "agent.write.records",
	"arrival_checklist.assign_geo":         "agent.write.records",
	"arrival_checklist.create":             "agent.write.records",
	"arrival_checklist.delete":             "agent.write.records",
	"arrival_checklist.update":             "agent.write.records",
	"attestation_guide.create":             "agent.write.records",
	"calendar_entry.assign_geo":            "agent.write.records",
	"calendar_entry.create":                "agent.write.records",
	"calendar_entry.delete":                "agent.write.records",
	"calendar_entry.update":                "agent.write.records",
	"community_organisation.assign_geo":    "agent.write.records",
	"community_organisation.create":        "agent.write.records",
	"community_organisation.delete":        "agent.write.records",
	"community_organisation.update":        "agent.write.records",
	"credential_pathway.assign_geo":        "agent.write.records",
	"credential_pathway.create":            "agent.write.records",
	"credential_pathway.delete":            "agent.write.records",
	"credential_pathway.update":            "agent.write.records",
	"credential_profession.create":         "agent.write.records",
	"credential_profession.delete":         "agent.write.records",
	"credential_profession.update":         "agent.write.records",
	"crs_draw.create":                      "agent.write.records",
	"crs_draw.delete":                      "agent.write.records",
	"crs_draw.update":                      "agent.write.records",
	"crs_ruleset.create":                   "agent.write.records",
	"crs_ruleset.delete":                   "agent.write.records",
	"crs_ruleset.update":                   "agent.write.records",
	"cv_formatter.assign_geo":              "agent.write.records",
	"cv_formatter.create":                  "agent.write.records",
	"cv_formatter.delete":                  "agent.write.records",
	"cv_formatter.update":                  "agent.write.records",
	"digest_edition.assign_geo":            "agent.write.records",
	"digest_edition.create":                "agent.write.records",
	"digest_edition.delete":                "agent.write.records",
	"digest_edition.update":                "agent.write.records",
	"eca_guide.assign_geo":                 "agent.write.records",
	"eca_guide.create":                     "agent.write.records",
	"eca_guide.delete":                     "agent.write.records",
	"eca_guide.update":                     "agent.write.records",
	"eca_provider.create":                  "agent.write.records",
	"eca_provider.delete":                  "agent.write.records",
	"eca_provider.update":                  "agent.write.records",
	"embassy.create":                       "agent.write.records",
	"embassy.update":                       "agent.write.records",
	"housing_guide.assign_geo":             "agent.write.records",
	"housing_guide.create":                 "agent.write.records",
	"housing_guide.update":                 "agent.write.records",
	"language_test.create":                 "agent.write.records",
	"language_test.delete":                 "agent.write.records",
	"language_test.update":                 "agent.write.records",
	"language_test_requirement.assign_geo": "agent.write.records",
	"language_test_requirement.create":     "agent.write.records",
	"language_test_requirement.delete":     "agent.write.records",
	"language_test_requirement.update":     "agent.write.records",
	"mentorship_connection.create":         "agent.write.records",
	"mutual_aid.create":                    "agent.write.records",
	"mutual_aid.delete":                    "agent.write.records",
	"mutual_aid.update":                    "agent.write.records",
	"planning_group.assign_geo":            "agent.write.records",
	"planning_group.create":                "agent.write.records",
	"planning_group.delete":                "agent.write.records",
	"planning_group.update":                "agent.write.records",
	"pof_requirement.assign_geo":           "agent.write.records",
	"pof_requirement.create":               "agent.write.records",
	"pof_requirement.delete":               "agent.write.records",
	"pof_requirement.update":               "agent.write.records",
	"processing_time.assign_geo":           "agent.write.records",
	"processing_time.create":               "agent.write.records",
	"processing_time.delete":               "agent.write.records",
	"processing_time.update":               "agent.write.records",
	"readiness_assessment.assign_geo":      "agent.write.records",
	"readiness_assessment.create":          "agent.write.records",
	"readiness_assessment.delete":          "agent.write.records",
	"readiness_assessment.update":          "agent.write.records",
	"remittance_provider.create":           "agent.write.records",
	"remittance_provider.delete":           "agent.write.records",
	"remittance_provider.update":           "agent.write.records",
	"remittance_rate.create":               "agent.write.records",
	"remittance_rate.delete":               "agent.write.records",
	"remittance_rate.update":               "agent.write.records",
	"scam_report.assign_geo":               "agent.write.records",
	"scam_report.create":                   "agent.write.records",
	"scam_report.update":                   "agent.write.records",
	"scholarship.assign_geo":               "agent.write.records",
	"scholarship.create":                   "agent.write.records",
	"scholarship.delete":                   "agent.write.records",
	"scholarship.update":                   "agent.write.records",
	"sop_field.create":                     "agent.write.records",
	"sop_field.delete":                     "agent.write.records",
	"sop_field.update":                     "agent.write.records",
	"sop_sample.assign_geo":                "agent.write.records",
	"sop_sample.create":                    "agent.write.records",
	"sop_sample.delete":                    "agent.write.records",
	"sop_sample.update":                    "agent.write.records",
	"sop_template.assign_geo":              "agent.write.records",
	"sop_template.create":                  "agent.write.records",
	"sop_template.delete":                  "agent.write.records",
	"sop_template.update":                  "agent.write.records",
	"tax_obligation_guide.create":          "agent.write.records",
	"tax_obligation_guide.delete":          "agent.write.records",
	"tax_obligation_guide.update":          "agent.write.records",
	"tax_treaty_pair.create":               "agent.write.records",
	"tax_treaty_pair.delete":               "agent.write.records",
	"tax_treaty_pair.update":               "agent.write.records",
	"travel_provider.create":               "agent.write.records",
	"travel_provider.delete":               "agent.write.records",
	"travel_provider.update":               "agent.write.records",
	"visa_route.assign_geo":                "agent.write.records",
	"visa_route.create":                    "agent.write.records",
	"visa_route.delete":                    "agent.write.records",
	"visa_route.update":                    "agent.write.records",
	"visa_timeline.create":                 "agent.write.records",
	"visa_timeline.delete":                 "agent.write.records",
	"visa_timeline.update":                 "agent.write.records",
}

type SessionStore interface {
	CreateAgentSession(ctx context.Context, arg gen.CreateAgentSessionParams) (gen.AiAgentSession, error)
	CompleteAgentSession(ctx context.Context, arg gen.CompleteAgentSessionParams) (gen.AiAgentSession, error)
	FailAgentSession(ctx context.Context, arg gen.FailAgentSessionParams) (gen.AiAgentSession, error)
}

// Server is an http.Handler that speaks MCP over a single HTTP endpoint.
type Server struct {
	executor     *ai.Executor
	registry     *ai.ToolHandlerRegistry
	sessions     SessionStore
	perms        ai.PermissionChecker
	tierResolver publicapi.TierResolver
	siteBaseURL  string
	// agent is the ADR-130 unified engine behind the synthetic japa.chat
	// tool. Nil → the tool is omitted from tools/list and denied on call.
	agent *ai.AgentHandler
	// version is the deployment/build release reported in initialize. It is
	// release metadata for connector debugging and prompt-cache invalidation;
	// it is not part of authorization decisions.
	version string
	// japaChatGate reports whether the unified chat surface is reachable
	// (feature.japabot). Nil → treated as enabled (agent set ≠ nil is the
	// wiring gate). tools/list consults it so the catalog never advertises
	// a tool whose calls are guaranteed to fail (BUG-MCP-002).
	japaChatGate func(ctx context.Context) bool
}

// NewServer creates an MCP server handler backed by the agent executor.
func NewServer(executor *ai.Executor, registry *ai.ToolHandlerRegistry, sessions SessionStore, perms ai.PermissionChecker) *Server {
	return &Server{
		executor: executor,
		registry: registry,
		sessions: sessions,
		perms:    perms,
		version:  serverVersion,
	}
}

// SetVersion wires the deployment/build release reported by initialize.
// Empty values keep the compile-time fallback.
func (s *Server) SetVersion(v string) {
	if strings.TrimSpace(v) != "" {
		s.version = strings.TrimSpace(v)
	}
}

// SetTierResolver wires the resolver used for premium tool gating.
// Nil → all callers resolve to "regular" (fail-closed for premium tools).
func (s *Server) SetTierResolver(tr publicapi.TierResolver) { s.tierResolver = tr }

// SetSiteBaseURL sets the public site base URL used by the §120 search/fetch
// aliases to build content links (e.g. https://example.com).
func (s *Server) SetSiteBaseURL(u string) { s.siteBaseURL = u }

// SetAgentHandler wires the unified AI engine for the §119 japa.chat
// synthetic tool (ADR-130 Phase 3). Nil → the tool is not offered.
func (s *Server) SetAgentHandler(h *ai.AgentHandler) { s.agent = h }

// SetJapaChatGate wires the feature.japabot reachability check so japa.chat
// is only advertised/dispatched while the unified chat surface is enabled
// (BUG-MCP-002).
func (s *Server) SetJapaChatGate(fn func(ctx context.Context) bool) { s.japaChatGate = fn }

// japaChatEnabled reports whether japa.chat may be advertised/called.
func (s *Server) japaChatEnabled(ctx context.Context) bool {
	if s.agent == nil {
		return false
	}
	if s.japaChatGate != nil {
		return s.japaChatGate(ctx)
	}
	return true
}

// callerTier resolves the user's unified tier; nil resolver or error →
// "regular" (fail-closed, same convention as RequireTier).
func (s *Server) callerTier(ctx context.Context, userID pgtype.UUID) string {
	if s.tierResolver == nil {
		return "regular"
	}

	tier, err := s.tierResolver.ResolveUserTier(ctx, userID)
	if err != nil || tier == "" {
		return "regular"
	}

	return tier
}

// toolDenied returns a non-empty denial message when name is not callable
// by this caller, "" otherwise. API-key callers are restricted to the
// gate map and their key's scopes; everyone is tier-gated on premium tools.
func (s *Server) toolDenied(ctx context.Context, user *auth.AuthenticatedUser, name string) string {
	// Resolve the caller tier only when the tool carries a minTier gate —
	// most tools are not tier-gated and should not pay the resolver cost.
	var tier string
	if g, gated := apiKeyToolGates[name]; gated && g.minTier != "" {
		tier = s.callerTier(ctx, user.UserID)
	}

	return s.toolDeniedWithTier(ctx, user, name, tier)
}

// keyHasAgentWrite reports whether the calling API key carries the elevated
// agent.write scope. OAuth callers can never satisfy this — their synthetic
// key context is built from grantable (non-admin) scopes only.
func keyHasAgentWrite(ctx context.Context) bool {
	key := publicapi.APIKeyFromContext(ctx)
	return key != nil && publicapi.HasScope(key.Scopes, agentWriteScope)
}

// keyHasInternalContentRead reports whether a delegated credential carries
// a content write lane. ADR-144 keys that can author or maintain content
// keep the executor's principal-scoped visibility for content reads; keys
// without a content write lane remain narrowed to the public contract.
func keyHasInternalContentRead(ctx context.Context) bool {
	key := publicapi.APIKeyFromContext(ctx)
	return key != nil && (publicapi.HasScope(key.Scopes, agentWriteScope) ||
		publicapi.HasScope(key.Scopes, "api.write.content") ||
		publicapi.HasScope(key.Scopes, "agent.write.editorial"))
}

// toolDeniedWithTier is toolDenied with the caller's tier supplied by the
// caller, so list endpoints can resolve it once for the whole catalog.
func (s *Server) toolDeniedWithTier(ctx context.Context, user *auth.AuthenticatedUser, name, tier string) string {
	g, gated := apiKeyToolGates[name]
	if isAPIKeyCaller(ctx) && !keyHasAgentWrite(ctx) {
		if writeScope, isWrite := apiKeyWriteScopes[name]; isWrite {
			// Granular write scopes (§47): a delegated credential carrying
			// the tool's write scope may use it even though the tool is
			// absent from the read-only gate map.
			if key := publicapi.APIKeyFromContext(ctx); key == nil || !publicapi.HasScope(key.Scopes, writeScope) {
				return fmt.Sprintf("tool %q requires scope %s (or agent.write)", name, writeScope)
			}
		} else {
			if !gated {
				return fmt.Sprintf("tool %q is not available to API-key callers", name)
			}

			if g.scope != "" {
				if key := publicapi.APIKeyFromContext(ctx); key == nil || !publicapi.HasScope(key.Scopes, g.scope) {
					return fmt.Sprintf("tool %q requires scope %s", name, g.scope)
				}
			}
		}
	}

	if gated && g.minTier != "" && !publicapi.TierAtLeast(tier, g.minTier) {
		return fmt.Sprintf("tool %q requires a %s subscription", name, g.minTier)
	}

	return ""
}

// jsonRPCRequest is the envelope for every MCP message.
type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// jsonRPCResponse is the envelope for every MCP reply.
type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// ServeHTTP implements http.Handler. It accepts both POST (JSON-RPC request/
// response) and GET (Streamable HTTP / legacy SSE stream). All other methods
// return a JSON-RPC error.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user := auth.FromContext(r.Context())
	if user == nil || !user.UserID.Valid {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		s.writeError(w, nil, -32001, "Unauthorized", "authentication required")

		return
	}

	switch r.Method {
	case http.MethodPost:
		s.handlePost(w, r, user)
	case http.MethodGet:
		s.handleGet(w, r, user)
	default:
		// DELETE is the streamable-HTTP session-termination verb; v1 is
		// stateless so there is nothing to terminate — answer 405 rather
		// than a 200-wrapped JSON-RPC error.
		w.Header().Set("Allow", "GET, POST")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) handlePost(w http.ResponseWriter, r *http.Request, user *auth.AuthenticatedUser) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) || strings.Contains(err.Error(), "request body too large") {
			// Honest, actionable rejection (spec §10.1) — most oversized
			// bodies are media.ingest_bytes payloads; the caller needs
			// the ceiling and the guidance, not a bare parse error.
			s.writeError(w, nil, -32602, "Request body too large", "the MCP endpoint accepts at most 8 MiB per request (about 5 MiB of decoded bytes inside media.ingest_bytes after base64 inflation) — JPEG-encode large captures rather than PNG (photographic content inflates 5-10x), split multi-file uploads into one call per asset, or use media.ingest_url with a reachable URL for oversized assets")
			return
		}

		s.writeError(w, nil, -32700, "Parse error", err.Error())
		return
	}

	// JSON-RPC batches arrive as arrays — the streamable-HTTP transport
	// permits them and newer clients batch "notifications/initialized" with
	// their first request. A batch of only notifications yields 202.
	if bytes.HasPrefix(bytes.TrimSpace(body), []byte("[")) {
		s.handleBatch(w, r, user, body)
		return
	}

	var req jsonRPCRequest
	if err := json.Unmarshal(body, &req); err != nil {
		s.writeError(w, nil, -32700, "Parse error", err.Error())
		return
	}

	if req.JSONRPC != "2.0" {
		s.writeError(w, req.ID, -32600, "Invalid Request", "jsonrpc must be 2.0")
		return
	}

	resp, isNotification := s.handle(r.Context(), user, &req)
	if isNotification {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	if resp == nil {
		resp = &jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Error: &jsonRPCError{Code: -32603, Message: "Internal error"}}
	}

	s.writeJSON(w, http.StatusOK, resp)
}

// handleBatch processes a JSON-RPC array: each element is dispatched like a
// single request and every response is collected. Per spec, a batch of only
// notifications produces no response body (202); an empty batch is an
// Invalid Request error. Elements that are not valid Request objects get
// their own -32600 entry rather than sinking the whole batch.
func (s *Server) handleBatch(w http.ResponseWriter, r *http.Request, user *auth.AuthenticatedUser, body []byte) {
	var raw []json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		s.writeError(w, nil, -32700, "Parse error", err.Error())
		return
	}

	if len(raw) == 0 {
		s.writeError(w, nil, -32600, "Invalid Request", "empty batch")
		return
	}

	if len(raw) > maxBatchSize {
		s.writeError(w, nil, -32600, "Invalid Request", "batch too large")
		return
	}

	var out []*jsonRPCResponse

	for i := range raw {
		// JSON-RPC batch members must be request objects. null, scalars, and
		// arrays are malformed members — not notifications — and each gets an
		// Invalid Request response with a null id.
		trimmed := bytes.TrimSpace(raw[i])
		if bytes.Equal(trimmed, []byte("null")) || len(trimmed) == 0 || trimmed[0] != '{' {
			out = append(out, s.errorResp(nil, -32600, "Invalid Request", "element is not a valid JSON-RPC request"))
			continue
		}

		var req jsonRPCRequest
		if err := json.Unmarshal(raw[i], &req); err != nil {
			// A malformed object is an Invalid Request, not a notification —
			// the id is unknowable.
			out = append(out, s.errorResp(nil, -32600, "Invalid Request", "element is not a valid JSON-RPC request"))
			continue
		}

		// Elements without an id are notifications — never answered, even
		// when malformed.
		if req.ID == nil {
			continue
		}

		if req.JSONRPC != "2.0" {
			out = append(out, s.errorResp(req.ID, -32600, "Invalid Request", "jsonrpc must be 2.0"))
			continue
		}

		resp, isNotification := s.handle(r.Context(), user, &req)
		if isNotification {
			continue
		}

		if resp == nil {
			resp = &jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Error: &jsonRPCError{Code: -32603, Message: "Internal error"}}
		}

		out = append(out, resp)
	}

	if len(out) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	w.WriteHeader(http.StatusOK)

	if err := json.NewEncoder(w).Encode(errpkg.NormalizeJSON(out)); err != nil {
		slog.Error("mcp: write batch response", "error", err)
	}
}

// handleGet opens a server-to-client SSE stream for Streamable HTTP and legacy
// SSE transports. The v1 implementation is stateless, so the endpoint event
// points back to the same URL and the stream stays open until the client
// disconnects.
func (s *Server) handleGet(w http.ResponseWriter, r *http.Request, user *auth.AuthenticatedUser) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	sessionID := uuid.NewString()
	postURL := (&url.URL{
		Path:     r.URL.EscapedPath(),
		RawQuery: url.Values{"session_id": {sessionID}}.Encode(),
	}).RequestURI()

	flusher, ok := w.(http.Flusher)
	if !ok {
		slog.Warn("mcp: response writer does not support flushing, SSE will not stream incrementally")
	}

	rc := http.NewResponseController(w)
	// The server-global WriteTimeout is a wall-clock response deadline — the
	// first write attempted after it expires fails, so without per-write
	// extension the keepalives below would themselves kill the stream at
	// ~30s, defeating their purpose. Rolling extension per write (same
	// contract as §103's 2026-12-29 SSE amendment).
	extendWriteDeadline := func() {
		_ = rc.SetWriteDeadline(time.Now().Add(60 * time.Second))
	}

	extendWriteDeadline()
	fmt.Fprintf(w, "event: endpoint\ndata: %s\n\n", postURL)

	if flusher != nil {
		flusher.Flush()
	}

	// Idle SSE streams die silently at L7 proxies (typ. ~100s) — emit
	// comment keepalives so the connection looks alive. No-op for clients.
	keepalive := time.NewTicker(30 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepalive.C:
			extendWriteDeadline()

			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}

			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

func (s *Server) handle(ctx context.Context, user *auth.AuthenticatedUser, req *jsonRPCRequest) (*jsonRPCResponse, bool) {
	// Notifications are never answered — an unknown method on an id-less
	// request (notifications/cancelled, notifications/progress, ...) would
	// otherwise produce an error response the spec forbids.
	if req.ID == nil || strings.HasPrefix(req.Method, "notifications/") {
		return nil, true
	}

	switch req.Method {
	case "initialize":
		return s.handleInitialize(ctx, req)
	case "ping":
		return &jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}, false
	case "tools/list":
		return s.handleToolsList(ctx, user, req)
	case "tools/call":
		return s.handleToolsCall(ctx, user, req)
	case "prompts/list":
		return s.handlePromptsList(ctx, user, req)
	case "prompts/get":
		return s.handlePromptsGet(ctx, user, req)
	default:
		return &jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32601, Message: "Method not found"},
		}, false
	}
}

// ---------------------------------------------------------------------------
// initialize
// ---------------------------------------------------------------------------

type initializeRequest struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    map[string]any `json:"capabilities"`
	ClientInfo      struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"clientInfo"`
}

type initializeResult struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    map[string]any `json:"capabilities"`
	ServerInfo      serverInfo     `json:"serverInfo"`
	Instructions    string         `json:"instructions,omitempty"`
}

type serverInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`
}

// negotiateVersion returns the protocol version to advertise: the client's
// requested version when we support it, else the newest version we do.
// Per the MCP lifecycle spec the server answers with a supported version
// instead of erroring; the client disconnects if it cannot continue.
func negotiateVersion(requested string) string {
	if requested != "" && supportsProtocolVersion(requested) {
		return requested
	}

	return latestProtocolVersion
}

func (s *Server) handleInitialize(ctx context.Context, req *jsonRPCRequest) (*jsonRPCResponse, bool) {
	var initReq initializeRequest
	if err := json.Unmarshal(req.Params, &initReq); err != nil {
		return s.errorResp(req.ID, -32602, "Invalid params", err.Error()), false
	}

	result := initializeResult{
		ProtocolVersion: negotiateVersion(initReq.ProtocolVersion),
		Capabilities: map[string]any{
			"tools": map[string]any{
				"listChanged": false,
			},
			// §119 v1.6: server-versioned prompt templates. Static per
			// release, so the list never changes within a running server.
			"prompts": map[string]any{
				"listChanged": false,
			},
		},
		ServerInfo: serverInfo{
			Name:    serverName,
			Title:   serverTitle(),
			Version: s.version,
		},
		Instructions: serverInstructions(),
	}

	return &jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result}, false
}

// ---------------------------------------------------------------------------
// tools/list
// ---------------------------------------------------------------------------

type listToolsRequest struct {
	Cursor string `json:"cursor"`
}

type listToolsResult struct {
	Tools      []mcpTool `json:"tools"`
	NextCursor string    `json:"nextCursor,omitempty"`
}

type mcpTool struct {
	Name        string           `json:"name"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description,omitempty"`
	InputSchema map[string]any   `json:"inputSchema"`
	Annotations *toolAnnotations `json:"annotations,omitempty"`
}

// toolAnnotations carries the MCP tool hints both connector directories
// (Anthropic, OpenAI) require at review time. Explicit mcp_annotations in the
// ai_tools catalog are authoritative per field; absent fields use the §119
// compatibility defaults resolved by annotationsForTool.
type toolAnnotations struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    bool   `json:"readOnlyHint"`
	DestructiveHint bool   `json:"destructiveHint"`
	IdempotentHint  bool   `json:"idempotentHint"`
	OpenWorldHint   bool   `json:"openWorldHint"`
}

// annotationsForTool resolves MCP safety hints for a catalog tool. The
// defaults preserve backward compatibility for legacy rows without metadata
// while no longer treating open-world access as a synonym for writing user
// data: JapaConnect tools are closed-world unless their catalog row says
// otherwise. Writes remain conservatively destructive/non-idempotent by
// default until the catalog carries exact overrides.
func annotationsForTool(tc ai.ToolConfig, title string) *toolAnnotations {
	readOnly := !tc.WritesUserData
	destructive := tc.WritesUserData
	idempotent := !tc.WritesUserData
	openWorld := false

	if overrides := tc.MCPAnnotations; overrides != nil {
		if overrides.ReadOnlyHint != nil {
			readOnly = *overrides.ReadOnlyHint
		}
		if overrides.DestructiveHint != nil {
			destructive = *overrides.DestructiveHint
		}
		if overrides.IdempotentHint != nil {
			idempotent = *overrides.IdempotentHint
		}
		if overrides.OpenWorldHint != nil {
			openWorld = *overrides.OpenWorldHint
		}
	}

	return &toolAnnotations{
		Title:           title,
		ReadOnlyHint:    readOnly,
		DestructiveHint: destructive,
		IdempotentHint:  idempotent,
		OpenWorldHint:   openWorld,
	}
}

// humanizeToolName turns "content.search"/"persona_voices.list" into the
// title-cased display name directory listings show ("Content Search").
func humanizeToolName(name string) string {
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '.' || r == '_' || r == '-' })
	for i, p := range parts {
		if p != "" {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}

	return strings.Join(parts, " ")
}

func (s *Server) handleToolsList(ctx context.Context, user *auth.AuthenticatedUser, req *jsonRPCRequest) (*jsonRPCResponse, bool) {
	var listReq listToolsRequest
	_ = json.Unmarshal(req.Params, &listReq) // cursor is optional

	toolConfigs := s.registry.CatalogForUser(ctx, s.perms, user.UserID)
	tools := make([]mcpTool, 0, len(toolConfigs))

	for _, tc := range toolConfigs {
		schema := tc.Parameters
		if schema == nil {
			schema = map[string]any{"type": "object"}
		} else {
			schema = shallowCopyMap(schema)
			if _, ok := schema["type"]; !ok {
				schema["type"] = "object"
			}
		}

		title := humanizeToolName(tc.FunctionName)
		tools = append(tools, mcpTool{
			Name:        tc.FunctionName,
			Title:       title,
			Description: tc.Description,
			InputSchema: schema,
			Annotations: annotationsForTool(tc, title),
		})
	}

	// Apply the per-tool gates: API-key callers see only the read-only set
	// their key is scoped for, and premium tools require the caller's tier.
	// The tier is resolved once, lazily, only if the catalog contains a
	// tier-gated tool.
	var tier string

	tierResolved := false
	filtered := tools[:0]

	for _, t := range tools {
		if g, gated := apiKeyToolGates[t.Name]; gated && g.minTier != "" && !tierResolved {
			tier = s.callerTier(ctx, user.UserID)
			tierResolved = true
		}

		if s.toolDeniedWithTier(ctx, user, t.Name, tier) == "" {
			filtered = append(filtered, t)
		}
	}

	tools = filtered

	// §120: append the ChatGPT deep-research aliases the caller can see.
	// The aliases carry no minTier gate, so an unresolved tier is fine —
	// toolDeniedWithTier never consults it for them.
	tools = append(tools, s.aliasDescriptors(ctx, user, tier)...)

	// §119/ADR-130 Phase 3: japa.chat is a JWT-only synthetic tool — API-key
	// and OAuth callers (apiKeyCallerKey set) never see it in the catalog.
	if s.japaChatEnabled(ctx) && !isAPIKeyCaller(ctx) {
		tools = append(tools, s.japaChatDescriptor())
	}

	result := listToolsResult{Tools: tools}

	return &jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result}, false
}

// ---------------------------------------------------------------------------
// tools/call
// ---------------------------------------------------------------------------

type callToolRequest struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type callToolResult struct {
	Content []mcpContent `json:"content"`
	IsError bool         `json:"isError,omitempty"`
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (s *Server) handleToolsCall(ctx context.Context, user *auth.AuthenticatedUser, req *jsonRPCRequest) (*jsonRPCResponse, bool) {
	var callReq callToolRequest
	if err := json.Unmarshal(req.Params, &callReq); err != nil {
		return s.errorResp(req.ID, -32602, "Invalid params", err.Error()), false
	}

	if callReq.Name == "" {
		return s.errorResp(req.ID, -32602, "Invalid params", "tool name is required"), false
	}

	// Enforce the per-tool gate (API-key scope + caller tier) before the
	// catalog check so denied tools get a precise denial message.
	if msg := s.toolDenied(ctx, user, callReq.Name); msg != "" {
		return s.errorResp(req.ID, -32602, "Invalid params", msg), false
	}

	// §120: search/fetch are synthetic aliases over content.search /
	// content.read — dispatch before the catalog check (the alias name is
	// not a catalog row). A real catalog tool holding the same name wins:
	// the alias must not shadow a registered tool.
	if alias, ok := chatGPTAliasDef(callReq.Name); ok {
		if _, realTool := s.registry.Config(callReq.Name); !realTool {
			return s.handleAliasCall(ctx, user, req, callReq, alias)
		}
	}

	// ADR-130 Phase 3: japa.chat is JWT-only. toolDenied denies it for most
	// API-key/OAuth callers (absent from apiKeyToolGates), but a key carrying
	// the admin-only agent.write elevation would skip that map — deny the
	// caller class explicitly so elevation never unlocks the chat engine.
	if callReq.Name == japaChatToolName {
		if isAPIKeyCaller(ctx) {
			return s.errorResp(req.ID, -32602, "Invalid params", fmt.Sprintf("tool %q is not available to API-key callers", callReq.Name)), false
		}
		if !s.japaChatEnabled(ctx) {
			return s.errorResp(req.ID, -32602, "Invalid params", fmt.Sprintf("tool %q is not available (chat surface disabled)", callReq.Name)), false
		}

		return s.handleJapaChat(ctx, user, req, callReq)
	}

	// Validate that the tool is in the user's catalog (fail-fast with a clear
	// method-level error instead of executor's generic unauthorized).
	if !s.toolInCatalog(ctx, user, callReq.Name) {
		return s.errorResp(req.ID, -32602, "Invalid params", fmt.Sprintf("tool %q is not available", callReq.Name)), false
	}

	args := callReq.Arguments
	if len(args) == 0 || string(args) == "null" {
		args = []byte("{}")
	}

	if s.sessions == nil {
		return s.errorResp(req.ID, -32603, "Internal error", "audit store is not configured"), false
	}

	// Create an audit session for the tool call.
	session, err := s.sessions.CreateAgentSession(ctx, gen.CreateAgentSessionParams{
		UserID:         user.UserID,
		Prompt:         "mcp:" + callReq.Name,
		PresearchLevel: "none",
		Status:         "running",
	})
	if err != nil {
		slog.ErrorContext(ctx, "mcp: create audit session", "error", err)
		return s.errorResp(req.ID, -32603, "Internal error", "failed to create audit session"), false
	}

	call := ai.ToolCall{
		ID:        uuid.NewString(),
		Name:      callReq.Name,
		Arguments: args,
	}

	res, execErr := s.executor.Execute(ctx, ai.ExecuteParams{
		Call:      call,
		SessionID: session.ID,
		UserID:    user.UserID,
	})

	// §119 read-gate narrowing: read-only key/OAuth callers see the public
	// contract (published + public) even though the §103 tools run with
	// internal visibility for their principal.
	if res != nil {
		if filtered, denied := s.filterReadOnlyResult(ctx, callReq.Name, res.Content); denied {
			res = &ai.ToolResult{Status: ai.ToolCallStatusError, Content: filtered}
		} else {
			res.Content = filtered
		}
	}

	s.finalizeSession(ctx, session.ID, callReq.Name, res, execErr)

	result := s.buildCallResult(res, execErr)

	return &jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result}, false
}

func (s *Server) toolInCatalog(ctx context.Context, user *auth.AuthenticatedUser, name string) bool {
	tools := s.registry.CatalogForUser(ctx, s.perms, user.UserID)
	for _, tc := range tools {
		if tc.FunctionName == name {
			return true
		}
	}

	return false
}

func (s *Server) buildCallResult(res *ai.ToolResult, execErr error) callToolResult {
	if res == nil {
		// Surface the executor error so directory reviewers and agents get
		// an actionable message instead of a bare failure.
		msg := "tool execution failed"
		if execErr != nil {
			msg = execErr.Error()
		}

		errText, merr := json.Marshal(map[string]any{"error": msg})
		if merr != nil {
			errText = []byte(`{"error":"tool execution failed"}`)
		}

		return callToolResult{
			Content: []mcpContent{{Type: "text", Text: string(errText)}},
			IsError: true,
		}
	}

	text := res.Content
	if text == "" {
		text = "{}"
	}

	isError := execErr != nil ||
		(res.Status != ai.ToolCallStatusSuccess && res.Status != ai.ToolCallStatusHITLQueued)

	if res.Status == ai.ToolCallStatusHITLQueued {
		if reviewID, ok := hitlReviewID(res); ok {
			text = withHITLReview(text, reviewID)
		}
	}

	return callToolResult{
		Content: []mcpContent{{Type: "text", Text: text}},
		IsError: isError,
	}
}

func hitlReviewID(res *ai.ToolResult) (string, bool) {
	if res == nil || res.Metadata == nil {
		return "", false
	}

	v, ok := res.Metadata["hitl_review_id"]
	if !ok {
		return "", false
	}

	switch id := v.(type) {
	case pgtype.UUID:
		if id.Valid {
			return id.String(), true
		}
	case string:
		return id, true
	}

	return "", false
}

func withHITLReview(content, reviewID string) string {
	var payload map[string]any
	if err := json.Unmarshal([]byte(content), &payload); err != nil {
		payload = map[string]any{"result": content}
	}

	payload["hitl_review_id"] = reviewID
	payload["status"] = "hitl_queued"

	b, err := json.Marshal(payload)
	if err != nil {
		return content
	}

	return string(b)
}

func (s *Server) finalizeSession(ctx context.Context, sessionID pgtype.UUID, toolName string, res *ai.ToolResult, execErr error) {
	if s.sessions == nil {
		return
	}

	if execErr != nil {
		msg := execErr.Error()
		if _, err := s.sessions.FailAgentSession(ctx, gen.FailAgentSessionParams{
			ErrorMessage:  &msg,
			ToolCallCount: 1,
			TotalTokens:   0,
			EstimatedCost: zeroNumeric(),
			ID:            sessionID,
		}); err != nil {
			slog.ErrorContext(ctx, "mcp: fail agent session", "error", err)
		}

		return
	}

	status := ai.ToolCallStatusSuccess
	if res != nil && res.Status != "" {
		status = res.Status
	}

	summary := fmt.Sprintf("mcp %s: %s", toolName, status)
	// BUG-MCP-003: a tool-level terminal failure (error, unauthorized,
	// privacy_blocked) must fail the audit session — 'completed' previously
	// made failed calls indistinguishable from successful ones at session
	// granularity. hitl_queued stays completed (the call ran; review pending).
	if status != ai.ToolCallStatusSuccess && status != ai.ToolCallStatusHITLQueued {
		if _, err := s.sessions.FailAgentSession(ctx, gen.FailAgentSessionParams{
			ErrorMessage:  &summary,
			ToolCallCount: 1,
			TotalTokens:   0,
			EstimatedCost: zeroNumeric(),
			ID:            sessionID,
		}); err != nil {
			slog.ErrorContext(ctx, "mcp: fail agent session", "error", err)
		}
		return
	}

	if _, err := s.sessions.CompleteAgentSession(ctx, gen.CompleteAgentSessionParams{
		ResultSummary: &summary,
		ToolCallCount: 1,
		TotalTokens:   0,
		EstimatedCost: zeroNumeric(),
		ID:            sessionID,
	}); err != nil {
		slog.ErrorContext(ctx, "mcp: complete agent session", "error", err)
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func (s *Server) errorResp(id json.RawMessage, code int, message string, data any) *jsonRPCResponse {
	return &jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &jsonRPCError{Code: code, Message: message, Data: data},
	}
}

func (s *Server) writeError(w http.ResponseWriter, id json.RawMessage, code int, message, data string) {
	s.writeJSON(w, http.StatusOK, s.errorResp(id, code, message, data))
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, resp *jsonRPCResponse) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(errpkg.NormalizeJSON(resp)); err != nil {
		slog.Error("mcp: write json response", "error", err)
	}
}

func shallowCopyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}

	return out
}

func zeroNumeric() pgtype.Numeric {
	return pgtype.Numeric{Int: big.NewInt(0), Exp: 0, Valid: true}
}
