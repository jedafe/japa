// Package ai — devin.go implements a provider for the Devin agent API.
//
// Devin (by Cognition) is an AI agent platform, not a synchronous LLM
// inference endpoint. The API is session-based and asynchronous:
//  1. POST /v3/organizations/{org_id}/sessions — create a session with a prompt
//  2. GET  /v3/organizations/{org_id}/sessions/{session_id} — poll for status
//  3. GET  /v3/organizations/{org_id}/sessions/{session_id}/messages — fetch
//     the final text when structured_output is not present
//
// This provider wraps the async flow into the synchronous Provider.Send()
// interface by polling until the session reaches a terminal state
// (exit/error/suspended) or the context deadline is reached.
//
// Authentication uses Bearer tokens with the "cog_" prefix (service user
// credentials). The org_id is encoded in the base_url field of the
// ProviderConfig as the full org-scoped base URL:
//
//	https://api.devin.ai/v3/organizations/org-abc123
//
// The admin enters this as the Base URL in the provider config.
//
// Ref: japaconnect-engineering/sections/20-ai-core.md
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Devin API constants.
const (
	DevinProviderName = "devin"
	DevinDefaultBase  = "https://api.devin.ai/v3/organizations"
	DevinPollInterval = 5 * time.Second
	// DevinPollTimeout is the fallback max wait for session completion.
	// Devin sessions are minutes-scale by design — the agent boots an
	// environment, plans, then works — so anything under ~10 minutes makes
	// the provider unusable for real generation tasks (observed: an outline
	// turn still running at the 3-minute mark, orphaned mid-work while the
	// meter ran). Override per deployment with JC_DEVIN_POLL_TIMEOUT.
	DevinPollTimeout = 15 * time.Minute

	// rawKeyMessage and rawKeyStatus are the shared Raw-response keys both
	// agent providers use on the pending/timeout surface.
	rawKeyMessage = "message"
	rawKeyStatus  = "status"

	// payloadKeyContext is the shared Request.Payload key carrying caller
	// grounding context across every provider.
	payloadKeyContext = "context"
)

// DevinProvider implements the Provider interface for the Devin agent API.
type DevinProvider struct {
	name         string
	baseURL      string // e.g. "https://api.devin.ai/v3/organizations/org-abc123"
	apiKey       string // "cog_..." service user token
	model        string // default devin_mode ("normal", "fast", "lite", "ultra", "fusion")
	httpClient   *http.Client
	pollInterval time.Duration
	pollTimeout  time.Duration
}

// NewDevinProvider creates a Devin agent provider.
//   - baseURL: the org-scoped base URL, e.g.
//     "https://api.devin.ai/v3/organizations/org-abc123"
//     If empty, defaults to the base orgs endpoint (admin must set org_id).
//   - apiKey: the service user token (starts with "cog_").
//   - model: the default devin_mode. The per-request "model" payload field
//     overrides this, so a single Devin provider can serve all Devin modes.
func NewDevinProvider(name, apiKey, baseURL, model string) *DevinProvider {
	if baseURL == "" {
		baseURL = DevinDefaultBase
	}

	baseURL = strings.TrimRight(baseURL, "/")

	if name == "" {
		name = DevinProviderName
	}

	return &DevinProvider{
		name:         name,
		baseURL:      baseURL,
		apiKey:       apiKey,
		model:        model,
		httpClient:   guardedHTTPClient(30 * time.Second),
		pollInterval: DevinPollInterval,
		pollTimeout:  resolvePollTimeout(),
	}
}

// resolvePollTimeout applies the JC_DEVIN_POLL_TIMEOUT override (Go duration
// syntax, e.g. "20m") over the DevinPollTimeout default — Rule 3: operational
// ceilings belong in configuration, not constants.
func resolvePollTimeout() time.Duration {
	if raw := os.Getenv("JC_DEVIN_POLL_TIMEOUT"); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}

		slog.Warn("devin: ignoring unparseable JC_DEVIN_POLL_TIMEOUT", "value", raw)
	}

	return DevinPollTimeout
}

// Name returns the provider identifier for logs and dashboards.
func (p *DevinProvider) Name() string {
	return p.name
}

// SetName overrides the provider name so DB-backed providers can use the
// admin-supplied display name in logs and dashboards.
func (p *DevinProvider) SetName(name string) {
	p.name = name
}

// devinCreateSessionRequest is the body for POST /sessions.
type devinCreateSessionRequest struct {
	Prompt                   string         `json:"prompt"`
	DevinMode                string         `json:"devin_mode,omitempty"`
	CreateAsUserID           string         `json:"create_as_user_id,omitempty"`
	StructuredOutputRequired bool           `json:"structured_output_required"`
	StructuredOutputSchema   map[string]any `json:"structured_output_schema,omitempty"`
}

// devinSessionResponse is the response from the Devin v3 sessions API.
//
// The v3 API uses "session_id" (not "devin_id") and a status enum of
// "new", "claimed", "running", "resuming", "exit", "error", and
// "suspended". The final output lives in "structured_output" when the
// session uses structured output, otherwise in the session messages.
type devinSessionResponse struct {
	SessionID        string         `json:"session_id"`
	Status           string         `json:"status"`
	StatusDetail     string         `json:"status_detail,omitempty"`
	StructuredOutput map[string]any `json:"structured_output,omitempty"`
	URL              string         `json:"url"`
	DevinMode        string         `json:"devin_mode,omitempty"`
	Title            string         `json:"title,omitempty"`
}

// devinMessagesResponse is the paginated response from /sessions/{id}/messages.
type devinMessagesResponse struct {
	Items       []devinSessionMessage `json:"items"`
	HasNextPage bool                  `json:"has_next_page"`
	EndCursor   *string               `json:"end_cursor,omitempty"`
}

// devinSessionMessage is a single message in a Devin session.
type devinSessionMessage struct {
	EventID   string `json:"event_id"`
	Source    string `json:"source"`
	Message   string `json:"message"`
	CreatedAt int64  `json:"created_at"`
}

// Send creates a Devin session with the prompt, then polls until the session
// reaches a terminal state or the context deadline is reached. This wraps the
// async session-based API into the synchronous Provider.Send() interface.
func (p *DevinProvider) Send(ctx context.Context, req Request) (Response, error) {
	if p.apiKey == "" {
		return Response{}, errors.New("devin: API key not configured")
	}

	prompt, _ := req.Payload["prompt"].(string)
	if prompt == "" {
		return Response{}, errors.New("devin: prompt is required in payload")
	}

	// Enrich the prompt with context if provided.
	var ctxStr string
	if c, ok := req.Payload["context"].(string); ok && c != "" {
		ctxStr = c
	}

	// Shared persona voice prompt (ADR-114): the voice is the outer system
	// context — ahead of any caller context — exactly as the API providers
	// inject it. Without this the metered-agent half of the failover chain
	// silently dropped persona voice, flattening every persona into the
	// same generic register.
	if voice, ok := req.Payload["voice_prompt"].(string); ok && voice != "" {
		if ctxStr != "" {
			ctxStr = voice + "\n\n" + ctxStr
		} else {
			ctxStr = voice
		}
	}

	// Apply humanization (provider-layer injection covers every generation surface).
	if level, requested := PayloadHumanize(req.Payload); requested {
		ctxStr = ApplyHumanization(ctxStr, level)
	}

	if ctxStr != "" {
		prompt = ctxStr + "\n\n" + prompt
	}

	// Step 1: Create a session.
	session, err := p.createSession(ctx, req, prompt)
	if err != nil {
		return Response{}, err
	}

	slog.Info("devin: session created", "provider", p.name, "session_id", session.SessionID, "status", session.Status, "url", session.URL)

	// Step 2: Poll until the session reaches a terminal state.
	pollCtx, cancel := context.WithTimeout(ctx, p.pollTimeout)
	defer cancel()

	ticker := time.NewTicker(p.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-pollCtx.Done():
			return p.abandonSession(session)
		case <-ticker.C:
			if err := pollCtx.Err(); err != nil {
				// pollCtx expired at the same moment the ticker fired; don't
				// start another request with an already-cancelled context.
				return p.abandonSession(session)
			}

			current, err := p.getSession(pollCtx, session.SessionID)
			if err != nil {
				slog.Warn("devin: poll error", "session_id", session.SessionID, "error", err)
				continue
			}

			switch current.Status {
			case "error":
				msg := coalesce(current.StatusDetail, "unknown error")
				slog.Warn("devin: session failed", "session_id", current.SessionID, "detail", msg)

				return Response{
					ProviderRef: current.SessionID,
					Status:      "failed",
					Raw: map[string]any{
						"session_id": current.SessionID,
						"url":        current.URL,
						"status":     current.Status,
						"detail":     msg,
					},
				}, fmt.Errorf("devin: session %s failed: %s", current.SessionID, msg)
			case "suspended":
				msg := coalesce(current.StatusDetail, "session suspended")
				if isDevinQuotaError(current.StatusDetail) {
					slog.Warn("devin: session suspended (quota)", "session_id", current.SessionID, "detail", msg)

					resp := Response{
						ProviderRef: current.SessionID,
						Status:      "failed",
						Raw: map[string]any{
							"session_id": current.SessionID,
							"url":        current.URL,
							"status":     current.Status,
							"detail":     msg,
						},
					}

					// Billing-state and concurrency-cap suspensions carry
					// typed markers so the breaker cools the provider on the
					// right timescale — a billing rejection cannot heal in
					// seconds; a concurrency cap heals as sessions finish.
					switch {
					case isDevinConcurrencyError(current.StatusDetail):
						return resp, fmt.Errorf("devin: session %s suspended: %w", current.SessionID, &ConcurrencyLimitError{Provider: p.name, Detail: msg})
					case isDevinBillingError(current.StatusDetail):
						return resp, fmt.Errorf("devin: session %s suspended: %w", current.SessionID, &BillingStateError{Provider: p.name, Detail: msg})
					}

					return resp, fmt.Errorf("devin: session %s suspended: %s", current.SessionID, msg)
				}

				// Suspended for a non-quota reason (e.g. inactivity, user request).
				// Inactivity suspension is the NATURAL terminal state of one-shot
				// generation sessions: the agent finishes its answer, goes idle,
				// and the platform suspends the session — it never reaches a
				// deliberate "exit" (spec 2026-12-23 amendment 3). Extract whatever
				// the agent produced before deciding.
				if len(current.StructuredOutput) > 0 {
					slog.Info("devin: session suspended with output", "session_id", current.SessionID, "detail", msg)
					return p.buildSuccessResponse(pollCtx, current)
				}

				if text, extractErr := p.extractOutput(pollCtx, current); extractErr == nil && strings.TrimSpace(text) != "" {
					slog.Info("devin: session suspended after producing output", "session_id", current.SessionID, "detail", msg)
					return p.buildSuccessResponseWithOutput(current, text)
				}

				slog.Warn("devin: session suspended without output", "session_id", current.SessionID, "detail", msg)

				return Response{
					ProviderRef: current.SessionID,
					Status:      "failed",
					Raw: map[string]any{
						"session_id": current.SessionID,
						"url":        current.URL,
						"status":     current.Status,
						"detail":     msg,
					},
				}, fmt.Errorf("devin: session %s suspended without producing output: %s", current.SessionID, msg)
			default:
				// "new", "claimed", "running", "resuming", or "exit".
				// Devin may produce validated structured output before the session
				// reaches "exit" (e.g. while "running" with status_detail
				// "waiting_for_user"). If we have output, return it immediately so
				// the sync handler can respond without holding the request open
				// until the session finishes.
				if len(current.StructuredOutput) > 0 {
					slog.Info("devin: session output available", "session_id", current.SessionID, "status", current.Status, "detail", current.StatusDetail)
					return p.buildSuccessResponse(pollCtx, current)
				}

				if current.Status == "exit" {
					slog.Info("devin: session completed", "session_id", current.SessionID)
					return p.buildSuccessResponse(pollCtx, current)
				}
				// "new", "claimed", "running", "resuming" with no output yet.
			}
		}
	}
}

// abandonSession terminates an unreachable-in-time session and reports the
// timeout. The work product of an abandoned session is unrecoverable by
// construction — nothing in the platform re-polls a session by ID — so a
// session left running is pure metered waste: the agent may work for minutes
// more on output nobody will read. Best-effort termination is the honest
// cost posture (spec 2026-12-23 amendment 7).
func (p *DevinProvider) abandonSession(session devinSessionResponse) (Response, error) {
	// Async: cleanup never delays the return path — the detached context
	// inside terminateSession bounds the attempt, and loss on shutdown is
	// already part of the best-effort contract.
	go p.terminateSession(session.SessionID) // #nosec G118 -- detached cleanup must outlive the request context, which is already expired at abandonment/harvest time

	return Response{
		ProviderRef: session.SessionID,
		Status:      ToolCallStatusPending,
		Raw: map[string]any{
			"session_id":  session.SessionID,
			"url":         session.URL,
			rawKeyStatus:  session.Status,
			rawKeyMessage: "session still running — poll timed out",
		},
	}, fmt.Errorf("devin: session %s did not complete within %s", session.SessionID, p.pollTimeout)
}

// terminateSession best-effort DELETEs the session through the v3 control
// API in a detached short-timeout context — the polling context is already
// expired at abandonment time. Failures log and never block the return
// path; a race with natural completion is benign.
func (p *DevinProvider) terminateSession(sessionID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	endpoint := p.baseURL + "/sessions/" + sessionID

	httpReq, err := newValidatedHTTPRequest(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		slog.Warn("devin: terminate session request construction failed", "session_id", sessionID, "error", err)
		return
	}

	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)

	resp, err := p.httpClient.Do(httpReq) // #nosec G704 -- endpoint validated by newValidatedHTTPRequest
	if err != nil {
		slog.Warn("devin: terminate session failed — meter may continue briefly", "session_id", sessionID, "error", err)
		return
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusGone {
		slog.Info("devin: abandoned session terminated", "session_id", sessionID, "status", resp.StatusCode)
		return
	}

	slog.Warn("devin: terminate session unexpected status", "session_id", sessionID, "status", resp.StatusCode)
}

// createSession sends POST /sessions to create a new Devin session.
func (p *DevinProvider) createSession(ctx context.Context, req Request, prompt string) (devinSessionResponse, error) {
	mode := p.devinMode(req)
	wantStructured, schema := p.structuredOutputConfig(req)

	reqBody := devinCreateSessionRequest{
		Prompt:                   prompt,
		DevinMode:                mode,
		StructuredOutputRequired: wantStructured,
		StructuredOutputSchema:   schema,
	}

	if c, ok := req.Payload["create_as_user_id"].(string); ok && c != "" {
		reqBody.CreateAsUserID = c
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		return devinSessionResponse{}, fmt.Errorf("devin: marshaling request: %w", err)
	}

	endpoint := p.baseURL + "/sessions"

	httpReq, err := newValidatedHTTPRequest(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return devinSessionResponse{}, fmt.Errorf("devin: creating request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)

	resp, err := p.httpClient.Do(httpReq) // #nosec G704 -- endpoint validated by newValidatedHTTPRequest
	if err != nil {
		return devinSessionResponse{}, fmt.Errorf("devin: request failed: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return devinSessionResponse{}, fmt.Errorf("devin: reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return devinSessionResponse{}, fmt.Errorf("devin: API error (status %d): %s", resp.StatusCode, truncate(string(respBody), 500))
	}

	var session devinSessionResponse
	if err := json.Unmarshal(respBody, &session); err != nil {
		return devinSessionResponse{}, fmt.Errorf("devin: parsing response: %w", err)
	}

	if session.SessionID == "" {
		return devinSessionResponse{}, errors.New("devin: session response missing session_id")
	}

	return session, nil
}

// getSession sends GET /sessions/{session_id} to poll the session status.
func (p *DevinProvider) getSession(ctx context.Context, sessionID string) (devinSessionResponse, error) {
	endpoint := p.baseURL + "/sessions/" + sessionID

	httpReq, err := newValidatedHTTPRequest(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return devinSessionResponse{}, fmt.Errorf("devin: creating poll request: %w", err)
	}

	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)

	resp, err := p.httpClient.Do(httpReq) // #nosec G704 -- endpoint validated by newValidatedHTTPRequest
	if err != nil {
		return devinSessionResponse{}, fmt.Errorf("devin: poll request failed: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return devinSessionResponse{}, fmt.Errorf("devin: reading poll response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return devinSessionResponse{}, fmt.Errorf("devin: poll API error (status %d): %s", resp.StatusCode, truncate(string(respBody), 500))
	}

	var session devinSessionResponse
	if err := json.Unmarshal(respBody, &session); err != nil {
		return devinSessionResponse{}, fmt.Errorf("devin: parsing poll response: %w", err)
	}

	return session, nil
}

// getSessionMessages fetches all messages for a session, following pagination.
func (p *DevinProvider) getSessionMessages(ctx context.Context, sessionID string) ([]devinSessionMessage, error) {
	endpoint := p.baseURL + "/sessions/" + sessionID + "/messages"

	var all []devinSessionMessage

	cursor := ""

	for {
		u := endpoint
		if cursor != "" {
			u = endpoint + "?after=" + url.QueryEscape(cursor)
		}

		httpReq, err := newValidatedHTTPRequest(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, fmt.Errorf("devin: creating messages request: %w", err)
		}

		httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)

		resp, err := p.httpClient.Do(httpReq) // #nosec G704 -- endpoint validated by newValidatedHTTPRequest
		if err != nil {
			return nil, fmt.Errorf("devin: messages request failed: %w", err)
		}

		respBody, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()

		if err != nil {
			return nil, fmt.Errorf("devin: reading messages response: %w", err)
		}

		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("devin: messages API error (status %d): %s", resp.StatusCode, truncate(string(respBody), 500))
		}

		var page devinMessagesResponse
		if err := json.Unmarshal(respBody, &page); err != nil {
			return nil, fmt.Errorf("devin: parsing messages response: %w", err)
		}

		all = append(all, page.Items...)

		if !page.HasNextPage || page.EndCursor == nil || *page.EndCursor == "" {
			break
		}

		cursor = *page.EndCursor
	}

	return all, nil
}

// buildSuccessResponse converts a terminal session into the standard Response
// envelope. It prefers structured_output, then falls back to the last Devin
// message in the session.
func (p *DevinProvider) buildSuccessResponse(ctx context.Context, session devinSessionResponse) (Response, error) {
	raw := map[string]any{
		"session_id": session.SessionID,
		"url":        session.URL,
		"status":     session.Status,
		"devin_mode": session.DevinMode,
	}

	output, err := p.extractOutput(ctx, session)
	if err != nil {
		return Response{}, err
	}

	raw["generated_text"] = output
	raw["reply"] = output

	// Harvest completes the session's purpose (spec 2026-12-23 amendment 8):
	// nothing re-polls or resumes it, so every further second on the
	// provider's meter is waste — terminal-state DELETEs are benign no-ops.
	// Async: the harvest is the latency-sensitive success path and the
	// cleanup is best-effort by design, so it must not block the return.
	go p.terminateSession(session.SessionID) // #nosec G118 -- detached cleanup must outlive the request context, which is already expired at abandonment/harvest time

	return Response{
		ProviderRef: session.SessionID,
		Status:      "success",
		Raw:         raw,
	}, nil
}

// buildSuccessResponseWithOutput is buildSuccessResponse for callers that
// have already extracted the output — the suspended branch must test
// extraction before deciding, and re-extracting would duplicate the
// messages API call.
func (p *DevinProvider) buildSuccessResponseWithOutput(session devinSessionResponse, output string) (Response, error) {
	raw := map[string]any{
		"session_id": session.SessionID,
		"url":        session.URL,
		"status":     session.Status,
		"devin_mode": session.DevinMode,
	}

	raw["generated_text"] = output
	raw["reply"] = output

	// Harvest completes the session's purpose — see buildSuccessResponse.
	go p.terminateSession(session.SessionID) // #nosec G118 -- detached cleanup must outlive the request context, which is already expired at abandonment/harvest time

	return Response{
		ProviderRef: session.SessionID,
		Status:      "success",
		Raw:         raw,
	}, nil
}

// extractOutput returns the session's final text. It first uses
// structured_output, then falls back to the most recent Devin message.
func (p *DevinProvider) extractOutput(ctx context.Context, session devinSessionResponse) (string, error) {
	if len(session.StructuredOutput) > 0 {
		// Some callers (e.g. chat) may put a plain reply key in structured output.
		if v, ok := session.StructuredOutput["reply"].(string); ok && v != "" {
			return v, nil
		}

		b, err := json.Marshal(session.StructuredOutput)
		if err != nil {
			return "", fmt.Errorf("devin: encoding structured_output: %w", err)
		}

		return string(b), nil
	}

	messages, err := p.getSessionMessages(ctx, session.SessionID)
	if err != nil {
		return "", fmt.Errorf("devin: session %s finished but messages could not be read: %w", session.SessionID, err)
	}

	for i := len(messages) - 1; i >= 0; i-- {
		// Event-type entries share the stream with substantive replies — a
		// trailing empty message is not the deliverable, keep scanning.
		if messages[i].Source == "devin" && strings.TrimSpace(messages[i].Message) != "" {
			return messages[i].Message, nil
		}
	}

	return "", fmt.Errorf("devin: session %s finished but produced no output", session.SessionID)
}

// ChatWithTools serves plain-completion turns through the one-shot session
// path. Devin is an agent-based platform without a function-calling API, so
// requests carrying a non-empty tools list still hard-reject with
// ErrFunctionCallingUnsupported — but an EMPTY tools list never exercises
// function calling, and rejecting it would close every agent provider to
// the composition pipeline, whose turns are all plain completions
// (spec 2026-12-23 amendment 3).
//
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md.
func (p *DevinProvider) ChatWithTools(ctx context.Context, req ChatWithToolsRequest) (ChatWithToolsResponse, error) {
	if len(req.Tools) > 0 {
		return ChatWithToolsResponse{}, ErrFunctionCallingUnsupported
	}

	system, prompt, preamble := extractCliTurnInput(req.Messages)
	if prompt == "" {
		return ChatWithToolsResponse{}, errors.New("devin: no user message in request")
	}

	if preamble != "" {
		prompt = preamble + "\n\n" + prompt
	}

	resp, err := p.Send(ctx, Request{
		Category: assistCategory,
		Payload: map[string]any{
			"prompt":  prompt,
			"context": system,
			"model":   req.Model,
		},
	})
	if err != nil {
		return ChatWithToolsResponse{}, err
	}

	text, _ := resp.Raw["generated_text"].(string)
	if text == "" {
		text, _ = resp.Raw["reply"].(string)
	}

	if strings.TrimSpace(text) == "" {
		return ChatWithToolsResponse{}, errors.New("devin: session completed without generated text")
	}

	return ChatWithToolsResponse{
		Content:     text,
		Model:       req.Model,
		ProviderRef: resp.ProviderRef,
	}, nil
}

// VerifyWebhookSignature is a no-op for Devin.
func (p *DevinProvider) VerifyWebhookSignature(_ []byte, _ string) error {
	return nil
}

// Models returns the Devin modes this provider can serve. The admin-supplied
// config model is the default, but the per-request "model" payload field can
// override it, so we expose all Devin agent modes here (Rule 16: the UI picker
// must be derived from registered providers, not hardcoded).
func (p *DevinProvider) Models() []ModelInfo {
	return []ModelInfo{
		{ID: "normal", Label: "Normal — default Agent mode"},
		{ID: "fast", Label: "Fast — faster, lighter tasks"},
		{ID: "lite", Label: "Lite — Devin Lite mode"},
		{ID: "ultra", Label: "Ultra — maximum capability"},
		{ID: "fusion", Label: "Fusion — Fusion mode"},
	}
}

// FetchModels returns the available Devin agent modes. Devin doesn't expose a
// /v1/models endpoint, but the devin_mode parameter accepts a fixed set of
// values: normal, fast, lite, ultra, fusion. We return these as the "models"
// so the admin can pick from the dropdown in the UI.
func (p *DevinProvider) FetchModels(_ context.Context) ([]ModelInfo, error) {
	return []ModelInfo{
		{ID: "normal", Label: "Normal — default Agent mode"},
		{ID: "fast", Label: "Fast — faster, lighter tasks"},
		{ID: "lite", Label: "Lite — Devin Lite mode"},
		{ID: "ultra", Label: "Ultra — maximum capability"},
		{ID: "fusion", Label: "Fusion — Fusion mode"},
	}, nil
}

// devinMode returns the devin_mode to use for this request, preferring the
// per-request "model" payload field and falling back to the configured default.
func (p *DevinProvider) devinMode(req Request) string {
	if m, ok := req.Payload["model"].(string); ok && isDevinMode(m) {
		return m
	}

	if isDevinMode(p.model) {
		return p.model
	}

	return "normal"
}

// structuredOutputConfig decides whether to request structured output and, if
// so, which JSON Schema to supply. We require structured output for tasks that
// explicitly request a JSON response (e.g. /ai/assist/draft) and disable it
// for open-ended tasks like chat so the agent can return plain text.
func (p *DevinProvider) structuredOutputConfig(req Request) (bool, map[string]any) {
	if schema, ok := req.Payload["structured_output_schema"].(map[string]any); ok {
		return true, schema
	}

	if task, ok := req.Payload["task"].(string); ok && task == "draft" {
		return true, draftStructuredOutputSchema()
	}

	if rf, ok := req.Payload["response_format"].(map[string]any); ok {
		t, _ := rf["type"].(string)
		switch t {
		case "json_object":
			// Devin's structured_output_required default is true, but it still
			// needs a schema to know what to emit. Provide a permissive
			// object schema when the caller only asks for JSON mode.
			return true, map[string]any{"type": "object"}
		case "json_schema":
			if js, ok := rf["json_schema"].(map[string]any); ok {
				if schema, ok := js["schema"].(map[string]any); ok {
					return true, schema
				}
				// Some callers may inline the schema directly under json_schema.
				return true, js
			}
		}
	}

	return false, nil
}

// isDevinMode reports whether mode is a valid Devin agent mode.
func isDevinMode(mode string) bool {
	switch mode {
	case "normal", "fast", "lite", "ultra", "fusion":
		return true
	}

	return false
}

// isDevinQuotaError reports whether a status_detail value indicates the session
// stopped because of quota, billing, or a hard error.
func isDevinQuotaError(detail string) bool {
	return isDevinBillingError(detail) || isDevinConcurrencyError(detail) || detail == "error"
}

// isDevinBillingError reports whether the detail is an account-level billing
// or quota rejection — permanent on billing timescales.
func isDevinBillingError(detail string) bool {
	switch detail {
	case "out_of_credits", "out_of_quota", "no_quota_allocation",
		"payment_declined", "org_usage_limit_exceeded",
		"user_usage_limit_exceeded", "usage_limit_exceeded":
		return true
	}

	return false
}

// isDevinConcurrencyError reports whether the detail is the provider's
// concurrent-session cap — transient as in-flight sessions finish.
func isDevinConcurrencyError(detail string) bool {
	return detail == "total_session_limit_exceeded"
}

// draftStructuredOutputSchema returns a JSON Schema for the output the
// /ai/assist/draft endpoint expects. The field_values property is open-ended
// because the available custom fields vary per content type.
func draftStructuredOutputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"title":     map[string]any{"type": "string"},
			"body_html": map[string]any{"type": "string"},
			"field_values": map[string]any{
				"type":                 "object",
				"additionalProperties": true,
			},
		},
		"required": []string{"body_html"},
	}
}

// coalesce returns the first non-empty string.
func coalesce(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}

	return ""
}

// configuredModel and configuredBaseURL expose non-secret construction
// configuration for dispatcher cache revisions. API keys are deliberately not
// part of provider-chain identity.
func (p *DevinProvider) configuredModel() string { return p.model }

func (p *DevinProvider) configuredBaseURL() string { return p.baseURL }
