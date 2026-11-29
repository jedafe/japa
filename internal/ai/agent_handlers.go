// Package ai — agent_handlers.go implements the HTTP handlers for the AI
// Agent Executor API surface (Section 103, ADR-111, Phase 6).
// // Routes wired by internal/server:
// //	POST /api/v1/ai/agent — agent request (SSE stream)
// GET /api/v1/ai/agent/capabilities — tool catalog for current user
// GET /api/v1/ai/agent/sessions — user session history (paginated)
// GET /api/v1/ai/agent/sessions/{id} — session detail + tool call log
// POST /api/v1/ai/agent/sessions/{id}/cancel — cancel a running session
// POST /api/v1/content/{id}/reassign-author — reassign content authorship
// GET /api/v1/me/ai-privacy — view own AI privacy exemptions
// PUT /api/v1/me/ai-privacy — set AI privacy exemption on own data
// GET /api/v1/admin/agent/sessions — admin: all sessions (paginated)
// GET /api/v1/admin/agent/sessions/{id} — admin: session detail + audit trail
// GET /api/v1/admin/agent/tool-stats — admin: tool usage statistics
// GET /api/v1/admin/agent/cost-report — admin: cost breakdown by user
// // SSE streaming is new to the codebase (no existing pattern). The agent
// endpoint uses standard Go http.Flusher with Content-Type text/event-stream
// per §103 "SSE Streaming". Each AgentEvent from the agent loop is marshaled
// to JSON and written as a `data: {json}\n\n` line, flushed immediately.
// // Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (API Routes, SSE Streaming)
// Ref: japaconnect-engineering/roadmaps/ROADMAP-AI-AGENT.md (Phase 6, tasks 6.01-6.10)
package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/valkey"
)

// ---------------------------------------------------------------------------
// AgentHTTPHandlers
// ---------------------------------------------------------------------------

// AgentSessionQueries is the subset of gen.Queries the agent HTTP handlers
// use for session history, detail, cancellation, admin aggregates, and
// privacy-exemption writes. *gen.Queries satisfies this.
type AgentSessionQueries interface {
	// User-facing session history + detail.
	GetAgentSessionForUser(ctx context.Context, arg gen.GetAgentSessionForUserParams) (gen.AiAgentSession, error)
	ListAgentSessionsByUser(ctx context.Context, arg gen.ListAgentSessionsByUserParams) ([]gen.AiAgentSession, error)
	CountAgentSessionsByUser(ctx context.Context, userID pgtype.UUID) (int64, error)
	ListAgentToolCallsBySession(ctx context.Context, sessionID pgtype.UUID) ([]gen.AiAgentToolCall, error)
	CancelAgentSession(ctx context.Context, id pgtype.UUID) (gen.AiAgentSession, error)

	// Admin session listing + detail.
	GetAgentSession(ctx context.Context, id pgtype.UUID) (gen.AiAgentSession, error)
	ListAgentSessionsForAdmin(ctx context.Context, arg gen.ListAgentSessionsForAdminParams) ([]gen.AiAgentSession, error)
	CountAgentSessionsForAdmin(ctx context.Context, statusFilter string) (int64, error)

	// Admin aggregates.
	GetAgentToolStats(ctx context.Context, arg gen.GetAgentToolStatsParams) ([]gen.GetAgentToolStatsRow, error)
	GetAgentCostReport(ctx context.Context, arg gen.GetAgentCostReportParams) ([]gen.GetAgentCostReportRow, error)

	// Privacy exemption reads (GET /me/ai-privacy).
	GetContentAIExempt(ctx context.Context, id pgtype.UUID) (bool, error)
	GetCustomFieldValueAIExempt(ctx context.Context, id pgtype.UUID) (bool, error)
	GetCustomFieldValueEntity(ctx context.Context, id pgtype.UUID) (gen.GetCustomFieldValueEntityRow, error)
	GetUserAIExempt(ctx context.Context, id pgtype.UUID) (bool, error)

	// Privacy exemption inventory (ownership-scoped to the caller).
	ListAIPrivacyContentForUser(ctx context.Context, arg gen.ListAIPrivacyContentForUserParams) ([]gen.ListAIPrivacyContentForUserRow, error)
	CountAIPrivacyContentForUser(ctx context.Context, arg gen.CountAIPrivacyContentForUserParams) (int64, error)
	ListAIPrivacyCustomFieldValuesForUser(ctx context.Context, arg gen.ListAIPrivacyCustomFieldValuesForUserParams) ([]gen.ListAIPrivacyCustomFieldValuesForUserRow, error)
	CountAIPrivacyCustomFieldValuesForUser(ctx context.Context, arg gen.CountAIPrivacyCustomFieldValuesForUserParams) (int64, error)

	// Admin privacy inventory (platform-wide, agent.privacy.manage).
	AdminListAIPrivacyContent(ctx context.Context, arg gen.AdminListAIPrivacyContentParams) ([]gen.AdminListAIPrivacyContentRow, error)
	AdminCountAIPrivacyContent(ctx context.Context, arg gen.AdminCountAIPrivacyContentParams) (int64, error)
	AdminListAIPrivacyCustomFieldValues(ctx context.Context, arg gen.AdminListAIPrivacyCustomFieldValuesParams) ([]gen.AdminListAIPrivacyCustomFieldValuesRow, error)
	AdminCountAIPrivacyCustomFieldValues(ctx context.Context, arg gen.AdminCountAIPrivacyCustomFieldValuesParams) (int64, error)
	AdminListAIPrivacyUsers(ctx context.Context, arg gen.AdminListAIPrivacyUsersParams) ([]gen.AdminListAIPrivacyUsersRow, error)
	AdminCountAIPrivacyUsers(ctx context.Context, arg gen.AdminCountAIPrivacyUsersParams) (int64, error)
}

// AgentSessionWriteQueries is the write side of the agent session store.
// It is separate from AgentSessionQueries so read-heavy HTTP handlers can
// keep session reads on the replica while privacy-exemption mutations are
// guaranteed to hit the primary database (read replicas reject UPDATE).
// *gen.Queries satisfies this.
type AgentSessionWriteQueries interface {
	SetContentAIExempt(ctx context.Context, arg gen.SetContentAIExemptParams) (gen.SetContentAIExemptRow, error)
	SetCustomFieldValueAIExempt(ctx context.Context, arg gen.SetCustomFieldValueAIExemptParams) (gen.SetCustomFieldValueAIExemptRow, error)
	SetUserAIExempt(ctx context.Context, arg gen.SetUserAIExemptParams) (gen.SetUserAIExemptRow, error)
}

// ContentAuthorQueries is the subset of gen.Queries the reassign-author
// handler uses: read the current content row (for field_values + ownership
// check), verify the target author exists in the platform, and update
// author_id + field_values. *gen.Queries satisfies this.
type ContentAuthorQueries interface {
	GetContentByID(ctx context.Context, id pgtype.UUID) (gen.GetContentByIDRow, error)
	ReassignSingleContentAuthor(ctx context.Context, arg gen.ReassignSingleContentAuthorParams) (gen.ReassignSingleContentAuthorRow, error)
	GetUserByID(ctx context.Context, userID pgtype.UUID) (gen.GetUserByIDRow, error)
}

// AgentHTTPHandlers holds dependencies for the Phase 6 agent HTTP handlers.
// The AgentHandler (Phase 5) runs the agent loop; these handlers wrap it
// with HTTP concerns (auth context, SSE streaming, JSON responses, RBAC
// already enforced by router middleware).
type AgentHTTPHandlers struct {
	agent        *AgentHandler
	registry     *ToolHandlerRegistry
	perms        PermissionChecker
	sessions     AgentSessionQueries
	privacyReads AgentSessionQueries
	writes       AgentSessionWriteQueries
	content      ContentAuthorQueries
	cache        CacheClient // for jc:agent:session:{id} cancel flag
	engine       *ComparisonEngine
	preSearch    *PreSearcher
}

// AgentHTTPOption configures an AgentHTTPHandlers.
type AgentHTTPOption func(*AgentHTTPHandlers)

// NewAgentHTTPHandlers creates the Phase 6 HTTP handler set. The agent
// handler and session queries are required; the registry, perms, content
// store, and cache are optional but should be provided by the wiring layer.
func NewAgentHTTPHandlers(agent *AgentHandler, sessions AgentSessionQueries, opts ...AgentHTTPOption) *AgentHTTPHandlers {
	h := &AgentHTTPHandlers{agent: agent, sessions: sessions, privacyReads: sessions}
	// Backward-compatible default for tests and single-pool wiring: when the
	// read dependency also implements the write surface, use it until an
	// explicit writer is injected. Production wiring injects the primary pool
	// explicitly so a read replica is never asked to execute UPDATEs.
	if writes, ok := sessions.(AgentSessionWriteQueries); ok {
		h.writes = writes
	}

	for _, opt := range opts {
		if opt != nil {
			opt(h)
		}
	}

	return h
}

// WithAgentRegistry injects the tool handler registry (for capabilities).
func WithAgentRegistry(r *ToolHandlerRegistry) AgentHTTPOption {
	return func(h *AgentHTTPHandlers) { h.registry = r }
}

// WithAgentHTTPPerms injects the RBAC permission checker (for capabilities).
func WithAgentHTTPPerms(p PermissionChecker) AgentHTTPOption {
	return func(h *AgentHTTPHandlers) { h.perms = p }
}

// WithAgentSessionWrites injects the primary-pool query surface used by
// PUT /me/ai-privacy mutations. Keep session reads on the reader pool and
// pass gen.New(database.Writer) here in split-pool deployments.
func WithAgentSessionWrites(q AgentSessionWriteQueries) AgentHTTPOption {
	return func(h *AgentHTTPHandlers) { h.writes = q }
}

// WithAgentPrivacyReads injects the primary-pool query surface used by the
// low-volume privacy settings reads. Settings users expect read-your-write
// consistency immediately after toggling an exemption; replica lag must not
// make a successful write appear lost.
func WithAgentPrivacyReads(q AgentSessionQueries) AgentHTTPOption {
	return func(h *AgentHTTPHandlers) { h.privacyReads = q }
}

// WithAgentContentStore injects the content queries (for reassign-author).
func WithAgentContentStore(c ContentAuthorQueries) AgentHTTPOption {
	return func(h *AgentHTTPHandlers) { h.content = c }
}

// WithAgentHTTPCache injects the Valkey cache (for session cancel flag).
func WithAgentHTTPCache(c CacheClient) AgentHTTPOption {
	return func(h *AgentHTTPHandlers) { h.cache = c }
}

// WithAgentComparisonEngine injects the ComparisonEngine (Phase 7) for the
// direct /api/v1/ai/compare-entities endpoint.
func WithAgentComparisonEngine(e *ComparisonEngine) AgentHTTPOption {
	return func(h *AgentHTTPHandlers) { h.engine = e }
}

// WithAgentPreSearcher injects the PreSearcher (Phase 5) for the direct
// /api/v1/ai/compare-entities endpoint's knowledge-gathering step.
func WithAgentPreSearcher(p *PreSearcher) AgentHTTPOption {
	return func(h *AgentHTTPHandlers) { h.preSearch = p }
}

// writeAgentError maps an agent pre-check error to the appropriate HTTP
// status code and writes a standard error response (Rule 5).
func writeAgentError(w http.ResponseWriter, err error) {
	var perr *PreflightError

	switch {
	case errors.As(err, &perr):
		// ADR-130: the shared §20 preflight returns typed errors carrying
		// their own status/code — write them verbatim.
		errpkg.WriteError(w, perr.Status, perr.Code, perr.Message)
	case errors.Is(err, errAINoPermission):
		errpkg.WriteError(w, http.StatusForbidden, "ai_permission_required", "Your account doesn't have access to Japa AI — contact an administrator to enable it")
	case errors.Is(err, errInvalidModel):
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_model", "The requested model is not available")
	case errors.Is(err, errByokNoPermission):
		errpkg.WriteError(w, http.StatusForbidden, "permission_denied", "Your account isn't allowed to use your own API keys — contact an administrator to enable BYOK")
	case errors.Is(err, errByokUnavailable):
		errpkg.WriteError(w, http.StatusServiceUnavailable, "byok_unavailable", "BYOK is not configured")
	case errors.Is(err, ErrAIKeyNotFound):
		errpkg.WriteError(w, http.StatusNotFound, "ai_key_not_found", "API key not found")
	case errors.Is(err, ErrByokProviderDisabled):
		errpkg.WriteError(w, http.StatusForbidden, "byok_provider_disabled", "This provider is not accepting keys right now")
	case errors.Is(err, ErrByokModelNotAllowed):
		errpkg.WriteError(w, http.StatusBadRequest, "model_not_allowed", "Model is not in the provider's catalog")
	case errors.Is(err, errConversationBusy):
		errpkg.WriteError(w, http.StatusConflict, "conversation_busy", "A response is already in progress for this conversation")
	case errors.Is(err, errProjectNotFound):
		errpkg.WriteError(w, http.StatusNotFound, "project_not_found", "Project not found")
	case errors.Is(err, errAgentDisabled):
		errpkg.WriteError(w, http.StatusNotFound, "agent_disabled", "The AI agent is currently disabled")
	case errors.Is(err, errAgentNoPermission):
		errpkg.WriteError(w, http.StatusForbidden, "agent_permission_required", "Your account doesn't have access to the AI agent — contact an administrator to enable it")
	case errors.Is(err, errAgentRateLimited):
		errpkg.WriteError(w, http.StatusTooManyRequests, "rate_limited", "Daily agent request limit exceeded")
	case errors.Is(err, errAgentBudgetExceeded):
		errpkg.WriteError(w, http.StatusPaymentRequired, "budget_exceeded", "Daily AI spend budget exceeded")
	case errors.Is(err, errAgentEmptyPrompt):
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "prompt is required")
	case errors.Is(err, errAgentConsentRequired):
		errpkg.WriteError(w, http.StatusForbidden, "ai_consent_required", "You must consent to AI processing before using the AI agent")
	case errors.Is(err, errAgentNotConfigured):
		errpkg.WriteError(w, http.StatusServiceUnavailable, "agent_not_configured", "The AI agent is not configured")
	default:
		slog.Warn("ai: agent request failed", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "agent_error", "The agent request could not be started")
	}
}

// Sentinel errors for agent pre-check failures. These are set on the
// AgentHandler's error returns via the wrapAgentError helper below so the
// HTTP layer can map them to status codes without string matching.
var (
	errAgentDisabled        = errors.New("ai: agent is disabled")
	errAgentNoPermission    = errors.New("ai: user lacks agent.use permission")
	errAgentRateLimited     = errors.New("ai: daily agent rate limit exceeded")
	errAgentBudgetExceeded  = errors.New("ai: daily agent budget exceeded")
	errAgentEmptyPrompt     = errors.New("ai: prompt is required")
	errAgentNotConfigured   = errors.New("ai: agent handler not configured")
	errAgentConsentRequired = errors.New("ai: user has not consented to AI processing")
)

// ---------------------------------------------------------------------------
// Task 6.02 — GET /api/v1/ai/agent/capabilities
// ---------------------------------------------------------------------------

// HandleGetCapabilities returns the tool catalog available to the current
// user, filtered by RBAC, plus the user's geo context. Per §103 API Routes:
// "Returns: { tools: [...], geo_context: {...} }".
func (h *AgentHTTPHandlers) HandleGetCapabilities(w http.ResponseWriter, r *http.Request) {
	user, ok := requireUser(w, r)
	if !ok {
		return
	}

	// Build the catalog filtered by the user's RBAC grants. Reuses the
	// agent's buildToolCatalog which reads from the jc:agent:tools:{user_id}
	// cache (10-min TTL) when a cache is configured.
	tools := h.agent.buildToolCatalog(r.Context(), user.UserID)

	// ADR-130: group the same catalog by ai_tools.category so the unified
	// composer can render category chips + per-tool toggles. The flat
	// `tools` array stays for back-compat.
	var catByName map[string]string
	if h.agent.registry != nil {
		catByName = h.agent.registry.Categories()
	}

	catIdx := map[string]int{}
	categories := make([]map[string]any, 0, 8)

	for _, tc := range tools {
		cat := catByName[tc.FunctionName]
		if cat == "" {
			cat = "other"
		}

		i, ok := catIdx[cat]
		if !ok {
			i = len(categories)
			catIdx[cat] = i

			categories = append(categories, map[string]any{"name": cat, "tools": []map[string]any{}})
		}

		categories[i]["tools"] = append(categories[i]["tools"].([]map[string]any), map[string]any{
			"name":        tc.FunctionName,
			"description": tc.Description,
		})
	}

	sort.Slice(categories, func(i, j int) bool { return categories[i]["name"].(string) < categories[j]["name"].(string) })

	// Resolve geo context for the response. The agent handler's
	// resolveGeoContext returns (geoSpaceID, summary); we surface the
	// summary as geo_context.
	_, geoSummary := h.agent.resolveGeoContext(r.Context(), user.UserID)

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"tools":       tools,
			"categories":  categories,
			"geo_context": geoSummary,
		},
	})
}

// ---------------------------------------------------------------------------
// Task 6.03 — GET /api/v1/ai/agent/sessions (paginated history)
// ---------------------------------------------------------------------------

// HandleListSessions returns the current user's agent session history,
// offset-paginated per the API response format convention
// (?page_size=N&page_offset=N).
func (h *AgentHTTPHandlers) HandleListSessions(w http.ResponseWriter, r *http.Request) {
	user, ok := requireUser(w, r)
	if !ok {
		return
	}

	limit := parsePageSize(r)
	offset := parsePageOffset(r)

	sessions, err := h.sessions.ListAgentSessionsByUser(r.Context(), gen.ListAgentSessionsByUserParams{
		UserID:     user.UserID,
		PageOffset: offset,
		PageLimit:  limit,
	})
	if err != nil {
		slog.Warn("ai: listing agent sessions", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to list agent sessions")

		return
	}

	total, err := h.sessions.CountAgentSessionsByUser(r.Context(), user.UserID)
	if err != nil {
		slog.Warn("ai: counting agent sessions", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to count agent sessions")

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": sessionsToJSON(sessions),
		"meta": map[string]any{
			"total":       total,
			"page_size":   limit,
			"page_offset": offset,
		},
	})
}

// ---------------------------------------------------------------------------
// Task 6.04 — GET /api/v1/ai/agent/sessions/{id} (detail + tool calls)
// ---------------------------------------------------------------------------

// HandleGetSession returns a single agent session's detail plus its tool
// call audit log. Ownership is enforced at the DB layer via
// GetAgentSessionForUser ( + user_id + id) so a user cannot read
// another user's session.
func (h *AgentHTTPHandlers) HandleGetSession(w http.ResponseWriter, r *http.Request) {
	user, ok := requireUser(w, r)
	if !ok {
		return
	}

	sessionID, ok := parseURLUUID(w, r, "id")
	if !ok {
		return
	}

	session, err := h.sessions.GetAgentSessionForUser(r.Context(), gen.GetAgentSessionForUserParams{
		ID: sessionID,

		UserID: user.UserID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errpkg.WriteError(w, http.StatusNotFound, "session_not_found", "Agent session not found")
			return
		}

		slog.Warn("ai: getting agent session", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to retrieve agent session")

		return
	}

	toolCalls, err := h.sessions.ListAgentToolCallsBySession(r.Context(), sessionID)
	if err != nil {
		slog.Warn("ai: listing agent tool calls", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to retrieve tool call log")

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"session":    sessionToJSON(session),
			"tool_calls": toolCallsToJSON(toolCalls),
		},
	})
}

// ---------------------------------------------------------------------------
// Task 6.05 — POST /api/v1/ai/agent/sessions/{id}/cancel
// ---------------------------------------------------------------------------

// HandleCancelSession cancels a running agent session. It sets the
// jc:agent:session:{id} Valkey key to "cancelled" (the agent loop checks
// this key each iteration and breaks) and marks the session row as
// 'cancelled' via CancelAgentSession. Ownership is enforced at the DB
// layer via GetAgentSessionForUser.
func (h *AgentHTTPHandlers) HandleCancelSession(w http.ResponseWriter, r *http.Request) {
	user, ok := requireUser(w, r)
	if !ok {
		return
	}

	sessionID, ok := parseURLUUID(w, r, "id")
	if !ok {
		return
	}

	// Verify ownership before cancelling. A user can only cancel their own
	// running session.
	session, err := h.sessions.GetAgentSessionForUser(r.Context(), gen.GetAgentSessionForUserParams{
		ID: sessionID,

		UserID: user.UserID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errpkg.WriteError(w, http.StatusNotFound, "session_not_found", "Agent session not found")
			return
		}

		slog.Warn("ai: getting agent session for cancel", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to retrieve agent session")

		return
	}

	if session.Status != "running" {
		errpkg.WriteError(w, http.StatusConflict, "session_not_running", "Session is not running and cannot be cancelled")
		return
	}

	// Set the Valkey cancel flag so the running loop breaks on its next
	// iteration check. The key already exists (set to "running" by the
	// agent loop); overwrite it with "cancelled".
	if h.cache != nil {
		key := valkey.MustKey("agent:session:%s", sessionID.String())
		if err := h.cache.Set(r.Context(), key, "cancelled", int(agentSessionStateTTL.Seconds())); err != nil {
			slog.Warn("ai: failed to set cancel flag", "error", err)
			// Non-fatal — the DB update below still marks the session.
		}
	}

	// Mark the session row as cancelled. CancelAgentSession only updates
	// rows with status = 'running' (race-safe: if the loop completes
	// between the ownership check and here, the row is already terminal).
	_, cancelErr := h.sessions.CancelAgentSession(r.Context(), sessionID)
	if cancelErr != nil {
		if errors.Is(cancelErr, pgx.ErrNoRows) {
			// The session completed between the ownership check and the
			// cancel — it is no longer running. The Valkey flag was set
			// but the loop already exited. Report the actual state.
			errpkg.WriteError(w, http.StatusConflict, "session_not_running",
				"Session is not running and cannot be cancelled")
			return
		}

		slog.Warn("ai: cancelling agent session row", "error", cancelErr)
		// The Valkey flag is set; the loop will still break. Report success
		// since the cancellation signal was delivered.
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]string{"status": "cancelled"},
	})
}

// ---------------------------------------------------------------------------
// Task 6.06 — POST /api/v1/content/{id}/reassign-author
// ---------------------------------------------------------------------------

// HandleReassignAuthor reassigns a content row's author_id and appends
// authorship provenance to field_values._ai_provenance. Requires the
// content.assign_author permission (enforced by router middleware).
// // Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Authorship Assignment).
func (h *AgentHTTPHandlers) HandleReassignAuthor(w http.ResponseWriter, r *http.Request) {
	user, ok := requireUser(w, r)
	if !ok {
		return
	}

	contentID, ok := parseURLUUID(w, r, "id")
	if !ok {
		return
	}

	var input struct {
		NewAuthorID string `json:"new_author_id"`
		Reason      string `json:"reason,omitempty"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}

	if input.NewAuthorID == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "new_author_id is required")
		return
	}

	newAuthorID, err := scanUUID(input.NewAuthorID)
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "new_author_id must be a valid UUID")
		return
	}

	if h.content == nil {
		errpkg.WriteError(w, http.StatusServiceUnavailable, "content_store_unavailable", "Content store not configured")
		return
	}

	// Verify the target author is a valid user in the same platform (spec:
	// "Verify platform ownership and target author validity"). This prevents
	// orphaned author_id references and cross-platform assignments.
	if _, err := h.content.GetUserByID(r.Context(),

		newAuthorID,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_author", "Target author not found in this platform")
			return
		}

		slog.Warn("ai: verifying target author", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to verify target author")

		return
	}

	// Read the current content row to get field_values for the provenance
	// merge. GetContentByID is platform-scoped (defense-in-depth, BUG-014).
	current, err := h.content.GetContentByID(r.Context(), contentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errpkg.WriteError(w, http.StatusNotFound, "content_not_found", "Content not found")
			return
		}

		slog.Warn("ai: reading content for reassign", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to read content")

		return
	}

	// Merge _ai_provenance into field_values. field_values is a JSONB
	// column ([]byte). We unmarshal, update the _ai_provenance sub-object,
	// and re-marshal.
	updatedFieldValues, err := mergeAuthorProvenance(current.FieldValues, user.UserID, input.Reason)
	if err != nil {
		slog.Warn("ai: merging author provenance", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to update authorship provenance")

		return
	}

	updated, err := h.content.ReassignSingleContentAuthor(r.Context(), gen.ReassignSingleContentAuthorParams{
		AuthorID:    newAuthorID,
		FieldValues: updatedFieldValues,
		ID:          contentID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errpkg.WriteError(w, http.StatusNotFound, "content_not_found", "Content not found")
			return
		}

		slog.Warn("ai: reassigning content author", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to reassign author")

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"content_id":    updated.ID,
			"author_id":     updated.AuthorID,
			"reassigned_by": user.UserID,
		},
	})
}

// mergeAuthorProvenance reads the current field_values JSONB, updates the
// _ai_provenance sub-object with author_assigned_by and
// author_assignment_reason, and returns the updated JSONB bytes. If
// field_values is empty/null, a new object is created.
func mergeAuthorProvenance(fieldValues []byte, assignedBy pgtype.UUID, reason string) ([]byte, error) {
	var fv map[string]any
	if len(fieldValues) > 0 {
		if err := json.Unmarshal(fieldValues, &fv); err != nil {
			return nil, fmt.Errorf("unmarshaling field_values: %w", err)
		}
	}

	if fv == nil {
		fv = map[string]any{}
	}

	prov, _ := fv["_ai_provenance"].(map[string]any)
	if prov == nil {
		prov = map[string]any{}
	}

	prov["author_assigned_by"] = assignedBy.String()
	if reason != "" {
		prov["author_assignment_reason"] = reason
	}

	prov["author_assigned_at"] = time.Now().UTC().Format(time.RFC3339)
	fv["_ai_provenance"] = prov

	out, err := json.Marshal(fv)
	if err != nil {
		return nil, fmt.Errorf("marshaling updated field_values: %w", err)
	}

	return out, nil
}

// cfvEntityOwnedByUser checks whether the calling user owns the entity a
// custom_field_value is attached to. Ownership is resolved in SQL because
// user_profile values attach to user_profiles.id (not users.id) and content
// values attach to contents.id. Unknown entity types resolve to no owner and
// are conservatively denied.
func cfvEntityOwnedByUser(entity gen.GetCustomFieldValueEntityRow, userID pgtype.UUID) bool {
	return entity.OwnerUserID.Valid && entity.OwnerUserID == userID
}

// ---------------------------------------------------------------------------
// Task 6.07 — GET/PUT /api/v1/me/ai-privacy
// ---------------------------------------------------------------------------

const maxAIPrivacySearchLength = 200

type aiPrivacyListParams struct {
	Exempt          *bool
	Q               *string
	Limit           int32
	Offset          int32
	CursorCreatedAt pgtype.Timestamptz
	CursorID        pgtype.UUID
	HasCursor       bool
}

// AI privacy inventory keyset cursors are opaque base64url strings encoding
// the last row's (created_at, id) pair as "<unixnano>|<uuid>". Keyset
// pagination is required because rows ordered by created_at DESC shift under
// concurrent inserts even though the ordering itself is stable (§103).
func encodeAIPrivacyCursor(createdAt pgtype.Timestamptz, id pgtype.UUID) string {
	if !createdAt.Valid || !id.Valid {
		return ""
	}
	raw := strconv.FormatInt(createdAt.Time.UnixNano(), 10) + "|" + id.String()
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeAIPrivacyCursor(raw string) (pgtype.Timestamptz, pgtype.UUID, bool) {
	var ts pgtype.Timestamptz
	var id pgtype.UUID

	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return ts, id, false
	}
	parts := strings.SplitN(string(decoded), "|", 2)
	if len(parts) != 2 {
		return ts, id, false
	}
	nanos, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return ts, id, false
	}
	if err := id.Scan(parts[1]); err != nil || !id.Valid {
		return ts, id, false
	}
	if err := ts.Scan(time.Unix(0, nanos).UTC()); err != nil {
		return ts, id, false
	}
	return ts, id, true
}

func parseAIPrivacyFilters(r *http.Request) (aiPrivacyListParams, bool) {
	params := aiPrivacyListParams{
		Limit:  parsePageSize(r),
		Offset: parsePageOffset(r),
	}

	if raw := r.URL.Query().Get("exempt"); raw != "" {
		if raw != "true" && raw != "false" {
			return params, false
		}
		v := raw == "true"
		params.Exempt = &v
	}

	if raw := strings.TrimSpace(r.URL.Query().Get("q")); raw != "" {
		if len(raw) > maxAIPrivacySearchLength {
			return params, false
		}
		params.Q = &raw
	}

	if raw := strings.TrimSpace(r.URL.Query().Get("cursor")); raw != "" {
		ts, id, ok := decodeAIPrivacyCursor(raw)
		if !ok {
			return params, false
		}
		params.CursorCreatedAt = ts
		params.CursorID = id
		params.HasCursor = true
		// Cursor position supersedes offset — mixing them would double-skip.
		params.Offset = 0
	}

	return params, true
}

func defaultAIPrivacyInventoryParams(r *http.Request) aiPrivacyListParams {
	exempt := true
	return aiPrivacyListParams{
		Exempt: &exempt,
		Limit:  parsePageSize(r),
		Offset: parsePageOffset(r),
	}
}

func (h *AgentHTTPHandlers) privacyStore() AgentSessionQueries {
	if h.privacyReads != nil {
		return h.privacyReads
	}
	return h.sessions
}

func (h *AgentHTTPHandlers) canViewAllFields(ctx context.Context, userID pgtype.UUID) bool {
	type superAdminChecker interface {
		IsSuperAdmin(context.Context, pgtype.UUID) bool
	}
	checker, ok := h.perms.(superAdminChecker)
	return ok && checker.IsSuperAdmin(ctx, userID)
}

func (h *AgentHTTPHandlers) listAIPrivacyContent(ctx context.Context, userID pgtype.UUID, params aiPrivacyListParams) ([]gen.ListAIPrivacyContentForUserRow, int64, string, bool) {
	store := h.privacyStore()
	// Fetch one extra row so next_cursor is only emitted when more rows exist.
	items, err := store.ListAIPrivacyContentForUser(ctx, gen.ListAIPrivacyContentForUserParams{
		UserID: userID, Exempt: params.Exempt, Q: params.Q,
		CursorCreatedAt: params.CursorCreatedAt, CursorID: params.CursorID,
		PageOffset: params.Offset, PageLimit: params.Limit + 1,
	})
	if err != nil {
		slog.Warn("ai: listing privacy content inventory", "error", err)
		return nil, 0, "", false
	}
	total, err := store.CountAIPrivacyContentForUser(ctx, gen.CountAIPrivacyContentForUserParams{
		UserID: userID, Exempt: params.Exempt, Q: params.Q,
	})
	if err != nil {
		slog.Warn("ai: counting privacy content inventory", "error", err)
		return nil, 0, "", false
	}

	nextCursor := ""
	if int32(len(items)) > params.Limit {
		items = items[:params.Limit]
		last := items[len(items)-1]
		nextCursor = encodeAIPrivacyCursor(last.CreatedAt, last.ID)
	}
	return items, total, nextCursor, true
}

func (h *AgentHTTPHandlers) listAIPrivacyCFVs(ctx context.Context, userID pgtype.UUID, params aiPrivacyListParams) ([]gen.ListAIPrivacyCustomFieldValuesForUserRow, int64, string, bool) {
	store := h.privacyStore()
	canViewAll := h.canViewAllFields(ctx, userID)
	items, err := store.ListAIPrivacyCustomFieldValuesForUser(ctx, gen.ListAIPrivacyCustomFieldValuesForUserParams{
		UserID: userID, Exempt: params.Exempt, Q: params.Q,
		CursorCreatedAt: params.CursorCreatedAt, CursorID: params.CursorID,
		PageOffset: params.Offset, PageLimit: params.Limit + 1, CanViewAll: canViewAll,
	})
	if err != nil {
		slog.Warn("ai: listing privacy custom-field inventory", "error", err)
		return nil, 0, "", false
	}
	total, err := store.CountAIPrivacyCustomFieldValuesForUser(ctx, gen.CountAIPrivacyCustomFieldValuesForUserParams{
		UserID: userID, Exempt: params.Exempt, Q: params.Q,
	})
	if err != nil {
		slog.Warn("ai: counting privacy custom-field inventory", "error", err)
		return nil, 0, "", false
	}

	nextCursor := ""
	if int32(len(items)) > params.Limit {
		items = items[:params.Limit]
		last := items[len(items)-1]
		nextCursor = encodeAIPrivacyCursor(last.CreatedAt, last.ID)
	}
	return items, total, nextCursor, true
}

func privacyContentItemsToJSON(rows []gen.ListAIPrivacyContentForUserRow) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"id":           row.ID.String(),
			"title":        row.Title,
			"content_type": row.ContentType,
			"status":       row.Status,
			"ai_exempt":    row.AiExempt,
			"updated_at":   tsToISO(row.UpdatedAt),
		})
	}
	return out
}

func privacyCFVItemsToJSON(rows []gen.ListAIPrivacyCustomFieldValuesForUserRow) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		canView := row.CanView != nil && *row.CanView
		out = append(out, map[string]any{
			"id":                 row.ID.String(),
			"parent_entity_type": row.ParentEntityType,
			"parent_entity_id":   row.ParentEntityID.String(),
			"field_label":        row.FieldLabel,
			"field_key":          row.FieldKey,
			"parent_title":       row.ParentTitle,
			"value_preview":      row.ValuePreview,
			"can_view":           canView,
			"ai_exempt":          row.AiExempt,
			"updated_at":         tsToISO(row.UpdatedAt),
		})
	}
	return out
}

func privacyListMeta(total int64, params aiPrivacyListParams, nextCursor string) map[string]any {
	meta := map[string]any{
		"total":       total,
		"page_size":   params.Limit,
		"page_offset": params.Offset,
		"next_cursor": nil,
	}
	if nextCursor != "" {
		meta["next_cursor"] = nextCursor
	}
	return meta
}

// HandleGetAIPrivacy returns the profile flag plus the first page of the
// caller's exempt content and custom-field-value inventory. Full, filterable
// management inventory is exposed by the /me/ai-privacy/content and
// /me/ai-privacy/custom-field-values routes.
func (h *AgentHTTPHandlers) HandleGetAIPrivacy(w http.ResponseWriter, r *http.Request) {
	user, ok := requireUser(w, r)
	if !ok {
		return
	}

	profileExempt, err := h.privacyStore().GetUserAIExempt(r.Context(), user.UserID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		slog.Warn("ai: reading user ai_exempt", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to read privacy status")
		return
	}

	// Clients that only need the profile flag (and fetch inventory through the
	// dedicated management routes) can skip the embedded inventory queries.
	if r.URL.Query().Get("include_inventories") == "false" {
		errpkg.WriteJSON(w, http.StatusOK, map[string]any{
			"data": map[string]any{
				"profile_ai_exempt": profileExempt,
			},
		})
		return
	}

	// The base privacy response is an inventory of current exemptions. It
	// accepts pagination sizing for the embedded first pages, but search and
	// exempt filtering belong to the dedicated management endpoints.
	params := defaultAIPrivacyInventoryParams(r)

	contentRows, contentTotal, contentCursor, ok := h.listAIPrivacyContent(r.Context(), user.UserID, params)
	if !ok {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to read content privacy inventory")
		return
	}
	cfvRows, cfvTotal, cfvCursor, ok := h.listAIPrivacyCFVs(r.Context(), user.UserID, params)
	if !ok {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to read custom-field privacy inventory")
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"profile_ai_exempt": profileExempt,
			"content_exemptions": map[string]any{
				"items": privacyContentItemsToJSON(contentRows),
				"meta":  privacyListMeta(contentTotal, params, contentCursor),
			},
			"custom_field_value_exemptions": map[string]any{
				"items": privacyCFVItemsToJSON(cfvRows),
				"meta":  privacyListMeta(cfvTotal, params, cfvCursor),
			},
		},
	})
}

// HandleListAIPrivacyContent lists the caller's own non-deleted content for
// privacy management. Optional filters: exempt=true|false, q=<search>.
func (h *AgentHTTPHandlers) HandleListAIPrivacyContent(w http.ResponseWriter, r *http.Request) {
	user, ok := requireUser(w, r)
	if !ok {
		return
	}
	params, valid := parseAIPrivacyFilters(r)
	if !valid {
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "invalid privacy inventory filters")
		return
	}
	items, total, nextCursor, ok := h.listAIPrivacyContent(r.Context(), user.UserID, params)
	if !ok {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to list content privacy inventory")
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": privacyContentItemsToJSON(items),
		"meta": privacyListMeta(total, params, nextCursor),
	})
}

// HandleListAIPrivacyCustomFieldValues lists the caller's custom field values
// on their own profile/content for privacy management.
func (h *AgentHTTPHandlers) HandleListAIPrivacyCustomFieldValues(w http.ResponseWriter, r *http.Request) {
	user, ok := requireUser(w, r)
	if !ok {
		return
	}
	params, valid := parseAIPrivacyFilters(r)
	if !valid {
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "invalid privacy inventory filters")
		return
	}
	items, total, nextCursor, ok := h.listAIPrivacyCFVs(r.Context(), user.UserID, params)
	if !ok {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to list custom-field privacy inventory")
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": privacyCFVItemsToJSON(items),
		"meta": privacyListMeta(total, params, nextCursor),
	})
}

func (h *AgentHTTPHandlers) privacyWritesAvailable(w http.ResponseWriter) bool {
	if h.writes != nil {
		return true
	}
	errpkg.WriteError(w, http.StatusServiceUnavailable, "privacy_store_unavailable", "Privacy store not configured")
	return false
}

// HandleSetAIPrivacy sets the ai_exempt flag on the user's own data. Per
// §103, a user may only set the flag on their OWN data:
// - entity_type "profile" → users.ai_exempt (entity_id must be own user ID)
// - entity_type "content" → contents.ai_exempt (entity_id must be own content)
// - entity_type "custom_field_value" → custom_field_values.ai_exempt
// // Ownership for "content" and "custom_field_value" is verified by checking
// that the content's author_id matches the user (for content) — the SQL
// queries are platform-scoped for defense-in-depth.
func (h *AgentHTTPHandlers) HandleSetAIPrivacy(w http.ResponseWriter, r *http.Request) {
	h.handleSetAIPrivacy(w, r, false)
}

// HandleAdminSetAIPrivacy sets the ai_exempt flag on any entity. The route is
// gated by agent.privacy.manage; ownership checks are intentionally bypassed
// here because this is the §103 administrative override path.
func (h *AgentHTTPHandlers) HandleAdminSetAIPrivacy(w http.ResponseWriter, r *http.Request) {
	h.handleSetAIPrivacy(w, r, true)
}

func (h *AgentHTTPHandlers) handleSetAIPrivacy(w http.ResponseWriter, r *http.Request, adminBypass bool) {
	user, ok := requireUser(w, r)
	if !ok {
		return
	}

	var input struct {
		EntityType string `json:"entity_type"`
		EntityID   string `json:"entity_id"`
		AIExempt   bool   `json:"ai_exempt"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}

	if input.EntityID == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "entity_id is required")
		return
	}

	entityID, err := scanUUID(input.EntityID)
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "entity_id must be a valid UUID")
		return
	}

	if !h.privacyWritesAvailable(w) {
		return
	}

	switch input.EntityType {
	case "profile":
		// A user may only set the profile exemption on their own user row.
		if !adminBypass && entityID != user.UserID {
			errpkg.WriteError(w, http.StatusForbidden, "not_owner", "You can only set AI privacy on your own profile")
			return
		}

		row, err := h.writes.SetUserAIExempt(r.Context(), gen.SetUserAIExemptParams{
			AiExempt: input.AIExempt,
			ID:       entityID,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				errpkg.WriteError(w, http.StatusNotFound, "user_not_found", "User not found")
				return
			}

			slog.Warn("ai: setting user ai_exempt", "error", err)
			errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to set privacy exemption")

			return
		}

		errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"entity_type": "profile",
			"entity_id":   row.ID,
			"ai_exempt":   row.AiExempt,
		}})

	case "content":
		// Verify ownership on the user-facing path. The admin override skips
		// this lookup and relies on the UPDATE's not-found result.
		if !adminBypass {
			if h.content == nil {
				errpkg.WriteError(w, http.StatusServiceUnavailable, "content_store_unavailable", "Content store not configured")
				return
			}

			current, err := h.content.GetContentByID(r.Context(), entityID)
			if err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					errpkg.WriteError(w, http.StatusNotFound, "content_not_found", "Content not found")
					return
				}

				slog.Warn("ai: reading content for privacy", "error", err)
				errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to read content")

				return
			}

			if current.AuthorID != user.UserID {
				errpkg.WriteError(w, http.StatusForbidden, "not_owner", "You can only set AI privacy on your own content")
				return
			}
		}

		row, err := h.writes.SetContentAIExempt(r.Context(), gen.SetContentAIExemptParams{
			AiExempt: input.AIExempt,
			ID:       entityID,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				errpkg.WriteError(w, http.StatusNotFound, "content_not_found", "Content not found")
				return
			}

			slog.Warn("ai: setting content ai_exempt", "error", err)
			errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to set privacy exemption")

			return
		}

		errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"entity_type": "content",
			"entity_id":   row.ID,
			"ai_exempt":   row.AiExempt,
		}})

	case "custom_field_value":
		// custom_field_values has no author_id column. We verify ownership
		// transitively: look up the CFV's entity_type and entity_id, then
		// check that the calling user owns that entity.
		// - entity_type "content" → contents.author_id must match user
		// - entity_type "user" → entity_id is the user id
		// - entity_type "user_profile" → user_profiles.user_id matches user
		// - other entity types → deny (conservative default).
		if !adminBypass {
			entity, err := h.privacyStore().GetCustomFieldValueEntity(r.Context(), entityID)
			if err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					errpkg.WriteError(w, http.StatusNotFound, "field_value_not_found", "Custom field value not found")
					return
				}

				slog.Warn("ai: reading cfv entity for ownership check", "error", err)
				errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to verify ownership")

				return
			}

			if !cfvEntityOwnedByUser(entity, user.UserID) {
				errpkg.WriteError(w, http.StatusForbidden, "not_owner",
					"You can only set AI privacy on your own data")
				return
			}
		}

		row, err := h.writes.SetCustomFieldValueAIExempt(r.Context(), gen.SetCustomFieldValueAIExemptParams{
			AiExempt: input.AIExempt,
			ID:       entityID,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				errpkg.WriteError(w, http.StatusNotFound, "field_value_not_found", "Custom field value not found")
				return
			}

			slog.Warn("ai: setting cfv ai_exempt", "error", err)
			errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to set privacy exemption")

			return
		}

		errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"entity_type": "custom_field_value",
			"entity_id":   row.ID,
			"ai_exempt":   row.AiExempt,
		}})

	default:
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error",
			"entity_type must be 'profile', 'content', or 'custom_field_value'")
	}
}

// ---------------------------------------------------------------------------
// Admin privacy inventory (§103 — GET /admin/ai-privacy/*, agent.privacy.manage)
// ---------------------------------------------------------------------------

// adminPrivacyStore returns the query surface for admin privacy inventory.
// Unlike the user-facing settings reads these are operability surfaces, but
// they use the same primary read-your-write pool so an admin toggle is
// immediately visible on the next list request.
func (h *AgentHTTPHandlers) adminListParams(w http.ResponseWriter, r *http.Request) (aiPrivacyListParams, bool) {
	params, valid := parseAIPrivacyFilters(r)
	if !valid {
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "invalid privacy inventory filters")
		return params, false
	}
	return params, true
}

// HandleAdminListAIPrivacyContent handles GET /admin/ai-privacy/content —
// platform-wide content exemption inventory with owner identity per row.
func (h *AgentHTTPHandlers) HandleAdminListAIPrivacyContent(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireUser(w, r); !ok {
		return
	}
	params, ok := h.adminListParams(w, r)
	if !ok {
		return
	}

	items, err := h.privacyStore().AdminListAIPrivacyContent(r.Context(), gen.AdminListAIPrivacyContentParams{
		Exempt: params.Exempt, Q: params.Q,
		CursorCreatedAt: params.CursorCreatedAt, CursorID: params.CursorID,
		PageOffset: params.Offset, PageLimit: params.Limit + 1,
	})
	if err != nil {
		slog.Warn("ai: admin listing privacy content inventory", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to list content privacy inventory")
		return
	}
	total, err := h.privacyStore().AdminCountAIPrivacyContent(r.Context(), gen.AdminCountAIPrivacyContentParams{
		Exempt: params.Exempt, Q: params.Q,
	})
	if err != nil {
		slog.Warn("ai: admin counting privacy content inventory", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to count content privacy inventory")
		return
	}

	nextCursor := ""
	if int32(len(items)) > params.Limit {
		items = items[:params.Limit]
		last := items[len(items)-1]
		nextCursor = encodeAIPrivacyCursor(last.CreatedAt, last.ID)
	}

	out := make([]map[string]any, 0, len(items))
	for _, row := range items {
		out = append(out, map[string]any{
			"id":                 row.ID.String(),
			"title":              row.Title,
			"content_type":       row.ContentType,
			"status":             row.Status,
			"ai_exempt":          row.AiExempt,
			"updated_at":         tsToISO(row.UpdatedAt),
			"owner_user_id":      row.OwnerUserID.String(),
			"owner_username":     row.OwnerUsername,
			"owner_display_name": row.OwnerDisplayName,
		})
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": out,
		"meta": privacyListMeta(total, params, nextCursor),
	})
}

// HandleAdminListAIPrivacyCustomFieldValues handles
// GET /admin/ai-privacy/custom-field-values — platform-wide CFV inventory.
// The manage node implies super-admin-equivalent visibility, so previews are
// unredacted; can_view reflects the OWNER's field-level visibility.
func (h *AgentHTTPHandlers) HandleAdminListAIPrivacyCustomFieldValues(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireUser(w, r); !ok {
		return
	}
	params, ok := h.adminListParams(w, r)
	if !ok {
		return
	}

	items, err := h.privacyStore().AdminListAIPrivacyCustomFieldValues(r.Context(), gen.AdminListAIPrivacyCustomFieldValuesParams{
		Exempt: params.Exempt, Q: params.Q,
		CursorCreatedAt: params.CursorCreatedAt, CursorID: params.CursorID,
		PageOffset: params.Offset, PageLimit: params.Limit + 1,
	})
	if err != nil {
		slog.Warn("ai: admin listing privacy cfv inventory", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to list custom-field privacy inventory")
		return
	}
	total, err := h.privacyStore().AdminCountAIPrivacyCustomFieldValues(r.Context(), gen.AdminCountAIPrivacyCustomFieldValuesParams{
		Exempt: params.Exempt, Q: params.Q,
	})
	if err != nil {
		slog.Warn("ai: admin counting privacy cfv inventory", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to count custom-field privacy inventory")
		return
	}

	nextCursor := ""
	if int32(len(items)) > params.Limit {
		items = items[:params.Limit]
		last := items[len(items)-1]
		nextCursor = encodeAIPrivacyCursor(last.CreatedAt, last.ID)
	}

	out := make([]map[string]any, 0, len(items))
	for _, row := range items {
		// Ownerless rows (shared reference parents such as visa_route, or CFVs
		// on soft-deleted content) must serialize owner_user_id as null — the
		// zero UUID is a valid-looking but meaningless identifier.
		var ownerUserID any
		if row.OwnerUserID.Valid {
			ownerUserID = row.OwnerUserID.String()
		}
		out = append(out, map[string]any{
			"id":                 row.ID.String(),
			"parent_entity_type": row.ParentEntityType,
			"parent_entity_id":   row.ParentEntityID.String(),
			"field_label":        row.FieldLabel,
			"field_key":          row.FieldKey,
			"parent_title":       row.ParentTitle,
			"value_preview":      row.ValuePreview,
			"can_view":           row.CanView,
			"ai_exempt":          row.AiExempt,
			"updated_at":         tsToISO(row.UpdatedAt),
			"owner_user_id":      ownerUserID,
			"owner_username":     row.OwnerUsername,
			"owner_display_name": row.OwnerDisplayName,
		})
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": out,
		"meta": privacyListMeta(total, params, nextCursor),
	})
}

// HandleAdminListAIPrivacyUsers handles GET /admin/ai-privacy/users — users
// with their profile-level ai_exempt state.
func (h *AgentHTTPHandlers) HandleAdminListAIPrivacyUsers(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireUser(w, r); !ok {
		return
	}
	params, ok := h.adminListParams(w, r)
	if !ok {
		return
	}

	items, err := h.privacyStore().AdminListAIPrivacyUsers(r.Context(), gen.AdminListAIPrivacyUsersParams{
		Exempt: params.Exempt, Q: params.Q,
		CursorCreatedAt: params.CursorCreatedAt, CursorID: params.CursorID,
		PageOffset: params.Offset, PageLimit: params.Limit + 1,
	})
	if err != nil {
		slog.Warn("ai: admin listing privacy user inventory", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to list user privacy inventory")
		return
	}
	total, err := h.privacyStore().AdminCountAIPrivacyUsers(r.Context(), gen.AdminCountAIPrivacyUsersParams{
		Exempt: params.Exempt, Q: params.Q,
	})
	if err != nil {
		slog.Warn("ai: admin counting privacy user inventory", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to count user privacy inventory")
		return
	}

	nextCursor := ""
	if int32(len(items)) > params.Limit {
		items = items[:params.Limit]
		last := items[len(items)-1]
		nextCursor = encodeAIPrivacyCursor(last.CreatedAt, last.ID)
	}

	out := make([]map[string]any, 0, len(items))
	for _, row := range items {
		out = append(out, map[string]any{
			"id":           row.ID.String(),
			"username":     row.Username,
			"display_name": row.DisplayName,
			"ai_exempt":    row.AiExempt,
			"updated_at":   tsToISO(row.UpdatedAt),
		})
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": out,
		"meta": privacyListMeta(total, params, nextCursor),
	})
}

// ---------------------------------------------------------------------------
// Task 6.08 — Admin routes
// ---------------------------------------------------------------------------

// HandleAdminListSessions returns all agent sessions for the platform,
// paginated, with an optional status filter (?status=running|completed|...).
func (h *AgentHTTPHandlers) HandleAdminListSessions(w http.ResponseWriter, r *http.Request) {
	limit := parsePageSize(r)
	offset := parsePageOffset(r)
	statusFilter := r.URL.Query().Get("status")

	sessions, err := h.sessions.ListAgentSessionsForAdmin(r.Context(), gen.ListAgentSessionsForAdminParams{
		StatusFilter: statusFilter,
		PageOffset:   offset,
		PageLimit:    limit,
	})
	if err != nil {
		slog.Warn("ai: admin listing agent sessions", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to list agent sessions")

		return
	}

	total, err := h.sessions.CountAgentSessionsForAdmin(r.Context(), statusFilter)
	if err != nil {
		slog.Warn("ai: admin counting agent sessions", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to count agent sessions")

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": sessionsToJSON(sessions),
		"meta": map[string]any{
			"total":         total,
			"page_size":     limit,
			"page_offset":   offset,
			"status_filter": statusFilter,
		},
	})
}

// HandleAdminGetSession returns any session in the platform (not just the
// caller's) plus its full tool call audit trail. Admin-only.
func (h *AgentHTTPHandlers) HandleAdminGetSession(w http.ResponseWriter, r *http.Request) {
	sessionID, ok := parseURLUUID(w, r, "id")
	if !ok {
		return
	}

	session, err := h.sessions.GetAgentSession(r.Context(), sessionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errpkg.WriteError(w, http.StatusNotFound, "session_not_found", "Agent session not found")
			return
		}

		slog.Warn("ai: admin getting agent session", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to retrieve agent session")

		return
	}

	toolCalls, err := h.sessions.ListAgentToolCallsBySession(r.Context(), sessionID)
	if err != nil {
		slog.Warn("ai: admin listing tool calls", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to retrieve tool call log")

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"session":    sessionToJSON(session),
			"tool_calls": toolCallsToJSON(toolCalls),
		},
	})
}

// HandleAdminToolStats returns per-tool usage statistics (call count,
// success rate, average latency) for the platform, optionally filtered by
// date range (?from=YYYY-MM-DD&to=YYYY-MM-DD).
func (h *AgentHTTPHandlers) HandleAdminToolStats(w http.ResponseWriter, r *http.Request) {
	fromDate, toDate, ok := parseDateRange(w, r)
	if !ok {
		return
	}

	stats, err := h.sessions.GetAgentToolStats(r.Context(), gen.GetAgentToolStatsParams{
		FromDate: fromDate,
		ToDate:   toDate,
	})
	if err != nil {
		slog.Warn("ai: admin tool stats", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to retrieve tool statistics")

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": toolStatsToJSON(stats)})
}

// HandleAdminCostReport returns a cost breakdown by user for the platform,
// optionally filtered by date range.
func (h *AgentHTTPHandlers) HandleAdminCostReport(w http.ResponseWriter, r *http.Request) {
	fromDate, toDate, ok := parseDateRange(w, r)
	if !ok {
		return
	}

	report, err := h.sessions.GetAgentCostReport(r.Context(), gen.GetAgentCostReportParams{
		FromDate: fromDate,
		ToDate:   toDate,
	})
	if err != nil {
		slog.Warn("ai: admin cost report", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to retrieve cost report")

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": costReportToJSON(report)})
}

// ---------------------------------------------------------------------------
// Task 7.07 — POST /api/v1/ai/compare-entities (direct comparison endpoint)
// ---------------------------------------------------------------------------

// compareEntitiesRequest is the body shape for POST /api/v1/ai/compare-entities
// per §103 API Routes:
// //	{ entity_type, entity_ids: uuid[], comparison_fields?: string[],
// focus?: string, geo_space_id?: uuid, create_post?: bool }
// // entity_type is the slug of a comparison_type_definition (e.g.
// "universities"). entity_ids are the comparison_items to compare
// (referenced by their comparison_items.id). When create_post is true and
// the tier is unstructured, the engine creates a new comparison content
// row (status = "draft") and returns its content_id.
type compareEntitiesRequest struct {
	EntityType       string   `json:"entity_type"`
	EntityIDs        []string `json:"entity_ids"`
	ComparisonFields []string `json:"comparison_fields,omitempty"`
	Focus            string   `json:"focus,omitempty"`
	GeoSpaceID       string   `json:"geo_space_id,omitempty"`
	CreatePost       bool     `json:"create_post,omitempty"`
}

// HandleCompareEntities is the direct comparison endpoint. It orchestrates
// the ComparisonEngine (Phase 7): classifies the request into a tier
// (structured / semi-structured / unstructured), gathers knowledge via
// pre-search (RAG + content search), and — for Tier 3 with create_post —
// creates a new comparison content row. The actual value synthesis is left
// to the agent loop (which has the LLM); this endpoint prepares the
// structure and returns the tier + knowledge + existing/new comparison.
// // Per §103: "agent-accessible, also directly callable". Gated by agent.use.
// // Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Comparison Engine, API Routes)
// Ref: japaconnect-engineering/roadmaps/ROADMAP-AI-AGENT.md (Phase 7, task 7.07).
func (h *AgentHTTPHandlers) HandleCompareEntities(w http.ResponseWriter, r *http.Request) {
	user, ok := requireUser(w, r)
	if !ok {
		return
	}

	var input compareEntitiesRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}

	if input.EntityType == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "entity_type is required")
		return
	}

	if len(input.EntityIDs) == 0 {
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "entity_ids is required (at least one)")
		return
	}

	if h.engine == nil {
		errpkg.WriteError(w, http.StatusServiceUnavailable, "engine_unavailable", "Comparison engine is not configured")
		return
	}

	// Classify the request into a tier.
	tier, typeRow, existingDims, missing, err := h.engine.ClassifyRequest(
		r.Context(), input.EntityType, input.ComparisonFields,
	)
	if err != nil {
		slog.Warn("ai: classifying comparison request", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "classification_failed", "Failed to classify comparison request")

		return
	}

	// Gather knowledge via pre-search (RAG + content search). The focus
	// field guides the retrieval; entity_type + entity_ids form the query.
	var preSearchResult *PreSearchResult

	if h.preSearch != nil {
		query := buildComparisonQuery(input.EntityType, input.EntityIDs, input.Focus)

		var geoSpaceID *pgtype.UUID

		if input.GeoSpaceID != "" {
			id, gidErr := scanUUID(input.GeoSpaceID)
			if gidErr == nil && id.Valid {
				geoSpaceID = &id
			}
		}

		ps, psErr := h.preSearch.PreSearch(r.Context(), query, geoSpaceID, user.UserID)
		if psErr != nil {
			slog.Warn("ai: comparison pre-search failed (non-fatal)", "error", psErr)
		} else {
			preSearchResult = ps
		}
	}

	// Build the response. The tier drives what the frontend/agent does next.
	resp := map[string]any{
		"tier":                tier.String(),
		"entity_type":         input.EntityType,
		"entity_ids":          input.EntityIDs,
		"comparison_fields":   input.ComparisonFields,
		"existing_dimensions": existingDims,
		"missing_dimensions":  missing,
	}
	if typeRow != nil {
		resp["type_id"] = uuidString(typeRow.ID)
		resp["type_name"] = typeRow.Name
		resp["type_slug"] = typeRow.Slug
	}

	if preSearchResult != nil {
		resp["presearch_level"] = preSearchResult.Level
		resp["presearch_summary"] = preSearchResult.Summary()
	}

	// For Tier 3 with create_post, create a new comparison content row.
	// The status is always "draft" — the agent never publishes directly.
	if tier == TierUnstructured && input.CreatePost {
		// Build items from entity_ids. The entity_ids are opaque
		// identifiers (e.g. university names or UUIDs); the engine
		// creates comparison_items with those as titles.
		items := make([]ComparisonItemInput, 0, len(input.EntityIDs))

		for _, eid := range input.EntityIDs {
			if eid == "" {
				continue
			}

			items = append(items, ComparisonItemInput{Name: eid})
		}

		// Dimensions come from comparison_fields when provided; otherwise
		// the LLM (agent loop) will propose them via comparison.add_dimension.
		dims := input.ComparisonFields

		res, createErr := h.engine.CreateComparison(r.Context(), user.UserID, CreateComparisonInput{
			CreateType: false, // no new type — Tier 3 prose-only or LLM proposes type
			Title:      buildComparisonTitle(input.EntityType, input.EntityIDs),
			Body:       "",
			Items:      items,
			Dimensions: dims,
		})
		if createErr != nil {
			slog.Warn("ai: creating comparison content for compare-entities", "error", createErr)
			errpkg.WriteError(w, http.StatusInternalServerError, "create_failed", "Failed to create comparison content")

			return
		}

		resp["content_id"] = uuidString(res.ContentID)
		resp["content_status"] = "draft"
		resp["dimension_ids"] = uuidsToStrings(res.DimensionIDs)
		resp["item_ids"] = uuidsToStrings(res.ItemIDs)

		// Read back the comparison object so the caller gets the full
		// structure (§103 response: { comparison: {...}, content_id?: uuid }).
		comp, readErr := h.engine.ReadComparison(r.Context(), res.ContentID)
		if readErr != nil {
			slog.Warn("ai: reading back comparison for compare-entities response",
				"content_id", res.ContentID, "error", readErr)
		} else {
			resp["comparison"] = comp
		}
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": resp})
}

// buildComparisonQuery constructs a RAG query string from the entity type +
// entity IDs + focus for the pre-search knowledge-gathering step.
func buildComparisonQuery(entityType string, entityIDs []string, focus string) string {
	parts := make([]string, 0, 2+len(entityIDs))
	parts = append(parts, "compare", entityType)
	parts = append(parts, entityIDs...)

	if focus != "" {
		parts = append(parts, focus)
	}

	return strings.Join(parts, " ")
}

// buildComparisonTitle constructs a default title for a new comparison
// content row from the entity type + entity IDs.
func buildComparisonTitle(entityType string, entityIDs []string) string {
	if len(entityIDs) == 0 {
		return entityType + " comparison"
	}

	if len(entityIDs) == 1 {
		return entityType + ": " + entityIDs[0]
	}
	// "X vs Y vs Z"
	title := entityIDs[0]
	for _, eid := range entityIDs[1:] {
		title += " vs " + eid
	}

	return title
}

// ---------------------------------------------------------------------------
// JSON serialization helpers
// ---------------------------------------------------------------------------

// sessionToJSON converts a gen.AiAgentSession to a JSON-friendly map. The
// pgtype.UUID/Timestamptz/Numeric types don't serialize to clean JSON by
// default, so we extract the values explicitly.
func sessionToJSON(s gen.AiAgentSession) map[string]any {
	out := map[string]any{
		"id":              s.ID.String(),
		"user_id":         s.UserID.String(),
		"prompt":          s.Prompt,
		"presearch_level": s.PresearchLevel,
		"status":          s.Status,
		"tool_call_count": s.ToolCallCount,
		"total_tokens":    s.TotalTokens,
		"started_at":      tsToISO(s.StartedAt),
		"created_at":      tsToISO(s.CreatedAt),
	}
	if s.GeoSpaceID.Valid {
		out["geo_space_id"] = s.GeoSpaceID.String()
	}

	// §103 AI Projects — sidebar grouping key for session history.
	if s.ProjectID.Valid {
		out["project_id"] = s.ProjectID.String()
	}
	// Linked sessions mirror their thread's project — the client needs the
	// link to hide the direct-assign control.
	if s.ConversationID.Valid {
		out["conversation_id"] = s.ConversationID.String()
	}

	if s.ResultSummary != nil {
		out["result_summary"] = *s.ResultSummary
	}

	if s.ErrorMessage != nil {
		out["error_message"] = *s.ErrorMessage
	}

	if s.CompletedAt.Valid {
		out["completed_at"] = tsToISO(s.CompletedAt)
	}
	// estimated_cost is numeric(10,4); extract the float for JSON.
	out["estimated_cost"] = numericToFloat(s.EstimatedCost)

	return out
}

// sessionsToJSON converts a slice of sessions to JSON-friendly maps.
func sessionsToJSON(sessions []gen.AiAgentSession) []map[string]any {
	out := make([]map[string]any, 0, len(sessions))
	for i := range sessions {
		out = append(out, sessionToJSON(sessions[i]))
	}

	return out
}

// toolCallToJSON converts a gen.AiAgentToolCall to a JSON-friendly map.
func toolCallToJSON(tc gen.AiAgentToolCall) map[string]any {
	out := map[string]any{
		"id":              tc.ID.String(),
		"session_id":      tc.SessionID.String(),
		"tool_name":       tc.ToolName,
		"status":          tc.Status,
		"rbac_checked":    tc.RbacChecked,
		"privacy_checked": tc.PrivacyChecked,
		"created_at":      tsToISO(tc.CreatedAt),
	}
	// arguments/result are JSONB ([]byte); decode to generic any so they
	// serialize as nested JSON rather than base64 strings.
	if len(tc.Arguments) > 0 {
		var args any
		if json.Unmarshal(tc.Arguments, &args) == nil {
			out["arguments"] = args
		} else {
			out["arguments"] = string(tc.Arguments)
		}
	}

	if len(tc.Result) > 0 {
		var res any
		if json.Unmarshal(tc.Result, &res) == nil {
			out["result"] = res
		} else {
			out["result"] = string(tc.Result)
		}
	}

	if tc.ErrorMessage != nil {
		out["error_message"] = *tc.ErrorMessage
	}

	if tc.LatencyMs != nil {
		out["latency_ms"] = *tc.LatencyMs
	}

	if tc.HitlReviewID.Valid {
		out["hitl_review_id"] = tc.HitlReviewID.String()
	}

	return out
}

// toolCallsToJSON converts a slice of tool calls to JSON-friendly maps.
func toolCallsToJSON(tcs []gen.AiAgentToolCall) []map[string]any {
	out := make([]map[string]any, 0, len(tcs))
	for i := range tcs {
		out = append(out, toolCallToJSON(tcs[i]))
	}

	return out
}

// toolStatsToJSON converts tool stats rows to JSON-friendly maps. The
// aggregate columns (avg_latency_ms, max_latency_ms) come back as
// interface{} from sqlc; we coerce them to float64 for clean JSON.
func toolStatsToJSON(rows []gen.GetAgentToolStatsRow) []map[string]any {
	out := make([]map[string]any, 0, len(rows))

	for _, r := range rows {
		successRate := 0.0
		if r.TotalCalls > 0 {
			successRate = float64(r.SuccessCount) / float64(r.TotalCalls)
		}

		out = append(out, map[string]any{
			"tool_name":             r.ToolName,
			"total_calls":           r.TotalCalls,
			"success_count":         r.SuccessCount,
			"error_count":           r.ErrorCount,
			"unauthorized_count":    r.UnauthorizedCount,
			"privacy_blocked_count": r.PrivacyBlockedCount,
			"hitl_queued_count":     r.HitlQueuedCount,
			"success_rate":          successRate,
			"avg_latency_ms":        toFloat(r.AvgLatencyMs),
			"max_latency_ms":        toFloat(r.MaxLatencyMs),
		})
	}

	return out
}

// costReportToJSON converts cost report rows to JSON-friendly maps.
func costReportToJSON(rows []gen.GetAgentCostReportRow) []map[string]any {
	out := make([]map[string]any, 0, len(rows))

	for _, r := range rows {
		entry := map[string]any{
			"user_id":          r.UserID.String(),
			"session_count":    r.SessionCount,
			"total_tokens":     toInt64(r.TotalTokens),
			"total_tool_calls": toInt64(r.TotalToolCalls),
			"total_cost_usd":   toFloat(r.TotalCostUsd),
		}
		if r.Username != nil {
			entry["username"] = *r.Username
		}

		out = append(out, entry)
	}

	return out
}

// ---------------------------------------------------------------------------
// Utility helpers
// ---------------------------------------------------------------------------

// parseURLUUID extracts and validates a UUID from a chi URL parameter.
// Writes a 400 error and returns ok=false on failure.
func parseURLUUID(w http.ResponseWriter, r *http.Request, param string) (pgtype.UUID, bool) {
	raw := chi.URLParam(r, param)
	if raw == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", param+" is required")
		return pgtype.UUID{}, false
	}

	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", param+" must be a valid UUID")
		return pgtype.UUID{}, false
	}

	return id, true
}

// parseDateRange parses optional ?from and ?to date query params
// (YYYY-MM-DD) into pgtype.Timestamptz values. "from" is inclusive (start
// of day), "to" is exclusive (start of the next day). Writes a 400 error
// on invalid dates.
func parseDateRange(w http.ResponseWriter, r *http.Request) (pgtype.Timestamptz, pgtype.Timestamptz, bool) {
	var from, to pgtype.Timestamptz

	if raw := r.URL.Query().Get("from"); raw != "" {
		t, err := time.Parse("2006-01-02", raw)
		if err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "'from' must be YYYY-MM-DD")
			return pgtype.Timestamptz{}, pgtype.Timestamptz{}, false
		}

		from = pgtype.Timestamptz{Time: t, Valid: true}
	}

	if raw := r.URL.Query().Get("to"); raw != "" {
		t, err := time.Parse("2006-01-02", raw)
		if err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "'to' must be YYYY-MM-DD")
			return pgtype.Timestamptz{}, pgtype.Timestamptz{}, false
		}
		// 'to' is exclusive — use the start of the next day so a single
		// date covers the full day.
		to = pgtype.Timestamptz{Time: t.AddDate(0, 0, 1), Valid: true}
	}

	return from, to, true
}

// tsToISO converts a pgtype.Timestamptz to an ISO8601 string, or "" if invalid.
func tsToISO(ts pgtype.Timestamptz) string {
	if !ts.Valid {
		return ""
	}

	return ts.Time.UTC().Format(time.RFC3339)
}

// numericToFloat extracts a float64 from a pgtype.Numeric. Returns 0 on
// parse failure (the column is NOT NULL with a default of 0, so a parse
// failure is a degenerate case).
func numericToFloat(n pgtype.Numeric) float64 {
	if !n.Valid {
		return 0
	}

	f, err := n.Float64Value()
	if err != nil {
		return 0
	}

	return f.Float64
}

// toFloat coerces an interface{} (from sqlc aggregate columns) to float64.
func toFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int64:
		return float64(n)
	case int32:
		return float64(n)
	case int:
		return float64(n)
	case string:
		f, _ := strconv.ParseFloat(n, 64)
		return f
	default:
		return 0
	}
}

// toInt64 coerces an interface{} (from sqlc aggregate columns) to int64.
func toInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int32:
		return int64(n)
	case int:
		return int64(n)
	case float64:
		return int64(n)
	case float32:
		return int64(n)
	case string:
		v, _ := strconv.ParseInt(n, 10, 64)
		return v
	default:
		return 0
	}
}
