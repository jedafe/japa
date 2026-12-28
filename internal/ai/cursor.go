// Package ai — cursor.go implements a provider for the Cursor Cloud Agents API.
//
// Cursor (by Anysphere) is an AI agent platform, not a synchronous LLM
// inference endpoint. The API is agent-based and asynchronous:
//  1. POST /v1/agents — create an agent with a prompt, returns agent + initial run
//  2. GET  /v1/agents/{id}/runs/{runId} — poll the run until terminal status
//
// Run statuses: CREATING → RUNNING → FINISHED | ERROR | CANCELLED | EXPIRED
//
// Authentication uses Basic auth (API key as username, empty password).
// The API key is generated from the Cursor Dashboard → API Keys.
//
// This provider wraps the async flow into the synchronous Provider.Send()
// interface by polling until the run reaches a terminal state or the
// context deadline is reached.
//
// Note: Cursor agents are designed to work on repositories (creating PRs,
// making commits). When used as a general-purpose AI provider in JapaConnect
// (e.g. for content generation or chat), the agent runs without a repo
// (no-repo mode) and returns the result text from the run.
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
	"strings"
	"time"
)

// Cursor API constants.
const (
	CursorProviderName = "cursor"
	CursorDefaultBase  = "https://api.cursor.com/v1"
	CursorPollInterval = 5 * time.Second
	CursorPollTimeout  = 10 * time.Minute // Cursor agents can take longer

	// cursorPayloadKeyPrompt is the Request.Payload key carrying the prompt text.
	cursorPayloadKeyPrompt = "prompt"
	CursorDefaultModel     = "composer-2.5"

	// Raw-response keys for the pending/timeout surface.
	cursorRawKeyAgentID = "agent_id"
	cursorRawKeyRunID   = "run_id"
	cursorRawKeyURL     = "url"
	cursorStatusRunning = "running"
)

// CursorProvider implements the Provider interface for the Cursor Cloud Agents API.
type CursorProvider struct {
	name         string
	baseURL      string // e.g. "https://api.cursor.com/v1"
	apiKey       string // Cursor API key from dashboard
	model        string // e.g. "composer-2.5", "claude-4-sonnet"
	httpClient   *http.Client
	pollInterval time.Duration
	pollTimeout  time.Duration
}

// NewCursorProvider creates a Cursor Cloud Agents provider.
//   - baseURL: the API root (e.g. "https://api.cursor.com/v1"). If empty,
//     defaults to Cursor's public endpoint.
//   - apiKey: the Cursor API key (from Cursor Dashboard → API Keys).
//   - model: the model ID (e.g. "composer-2.5", "claude-4-sonnet-thinking").
//     If empty, defaults to "composer-2.5".
func NewCursorProvider(name, apiKey, baseURL, model string) *CursorProvider {
	if baseURL == "" {
		baseURL = CursorDefaultBase
	}

	baseURL = strings.TrimRight(baseURL, "/")

	if model == "" {
		model = CursorDefaultModel
	}

	if name == "" {
		name = CursorProviderName
	}

	return &CursorProvider{
		name:         name,
		baseURL:      baseURL,
		apiKey:       apiKey,
		model:        model,
		httpClient:   guardedHTTPClient(30 * time.Second),
		pollInterval: CursorPollInterval,
		pollTimeout:  CursorPollTimeout,
	}
}

// Name returns the provider identifier for logs and dashboards.
func (p *CursorProvider) Name() string {
	return p.name
}

// SetName overrides the provider name so DB-backed providers can use the
// admin-supplied display name in logs and dashboards.
func (p *CursorProvider) SetName(name string) {
	p.name = name
}

// cursorCreateAgentRequest is the body for POST /v1/agents.
type cursorCreateAgentRequest struct {
	Prompt cursorPrompt `json:"prompt"`
	Model  cursorModel  `json:"model,omitempty"`
}

// cursorPrompt contains the task prompt text.
type cursorPrompt struct {
	Text string `json:"text"`
}

// cursorModel specifies the model and optional params.
type cursorModel struct {
	ID     string             `json:"id"`
	Params []cursorModelParam `json:"params,omitempty"`
}

// cursorModelParam is a per-model parameter (e.g. fast mode).
type cursorModelParam struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// cursorCreateAgentResponse is the response from POST /v1/agents.
type cursorCreateAgentResponse struct {
	Agent cursorAgent `json:"agent"`
	Run   cursorRun   `json:"run"`
}

// cursorAgent is the durable agent record.
type cursorAgent struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	LatestRunID string `json:"latestRunId"`
	URL         string `json:"url"`
}

// cursorRun is a single execution of an agent.
type cursorRun struct {
	ID         string `json:"id"`
	AgentID    string `json:"agentId"`
	Status     string `json:"status"` // CREATING, RUNNING, FINISHED, ERROR, CANCELLED, EXPIRED
	Result     string `json:"result,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
}

// Send creates a Cursor agent with the prompt, then polls the run until it
// reaches a terminal state or the context deadline is reached. This wraps
// the async agent-based API into the synchronous Provider.Send() interface.
func (p *CursorProvider) Send(ctx context.Context, req Request) (Response, error) {
	if p.apiKey == "" {
		return Response{}, errors.New("cursor: API key not configured")
	}

	prompt, _ := req.Payload[cursorPayloadKeyPrompt].(string)
	if prompt == "" {
		return Response{}, errors.New("cursor: prompt is required in payload")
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

	// Step 1: Create an agent (no repo — general-purpose AI mode).
	createResp, err := p.createAgent(ctx, prompt)
	if err != nil {
		return Response{}, err
	}

	agentID := createResp.Agent.ID
	runID := createResp.Run.ID

	slog.Info(
		"cursor: agent created",
		"provider", p.name,
		"agent_id", agentID,
		"run_id", runID,
		"status", createResp.Run.Status,
	)

	// Step 2: Poll the run until it reaches a terminal state.
	pollCtx, cancel := context.WithTimeout(ctx, p.pollTimeout)
	defer cancel()

	ticker := time.NewTicker(p.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-pollCtx.Done():
			// Abandonment without cancellation leaves the metered run working
			// on output nobody will read — nothing in the platform re-polls a
			// run by ID. Best-effort cancel is the honest cost posture
			// (spec 2026-12-23 amendment 7).
			// Async: cleanup never delays the return path — the detached
			// context inside cancelRun bounds the attempt, and loss on
			// shutdown is already part of the best-effort contract.
			go p.cancelRun(agentID, runID) // #nosec G118 -- detached cleanup must outlive the request context, which is already expired at abandonment time

			return Response{
				ProviderRef: agentID,
				Status:      "pending",
				Raw: map[string]any{
					cursorRawKeyAgentID: agentID,
					cursorRawKeyRunID:   runID,
					rawKeyStatus:        cursorStatusRunning,
					rawKeyMessage:       "agent still running — poll timed out",
					cursorRawKeyURL:     createResp.Agent.URL,
				},
			}, fmt.Errorf("cursor: run %s did not complete within %s", runID, p.pollTimeout)
		case <-ticker.C:
			current, err := p.getRun(pollCtx, agentID, runID)
			if err != nil {
				slog.Warn("cursor: poll error", "agent_id", agentID, "run_id", runID, "error", err)
				continue
			}

			switch current.Status {
			case "FINISHED":
				slog.Info(
					"cursor: run finished",
					"agent_id", agentID,
					"run_id", runID,
					"duration_ms", current.DurationMs,
				)

				return Response{
					ProviderRef: agentID,
					Status:      "success",
					Raw: map[string]any{
						"agent_id":    agentID,
						"run_id":      runID,
						"status":      current.Status,
						"result":      current.Result,
						"duration_ms": current.DurationMs,
						"url":         createResp.Agent.URL,
						// generated_text/reply are the platform-canonical keys
						// ai.ExtractText scans — without them every plain-Dispatch
						// consumer (persona comments, tool-guide services) read
						// successful Cursor generations as empty.
						"generated_text": current.Result,
						"reply":          current.Result,
					},
				}, nil
			case "ERROR":
				slog.Warn("cursor: run error", "agent_id", agentID, "run_id", runID)

				return Response{
					ProviderRef: agentID,
					Status:      "failed",
					Raw: map[string]any{
						"agent_id": agentID,
						"run_id":   runID,
						"status":   current.Status,
						"result":   current.Result,
					},
				}, fmt.Errorf("cursor: run %s failed", runID)
			case "CANCELLED", "EXPIRED":
				slog.Warn("cursor: run terminated", "agent_id", agentID, "run_id", runID, "status", current.Status)

				return Response{
					ProviderRef: agentID,
					Status:      "failed",
					Raw: map[string]any{
						"agent_id": agentID,
						"run_id":   runID,
						"status":   current.Status,
					},
				}, fmt.Errorf("cursor: run %s %s", runID, current.Status)
			default:
				// CREATING, RUNNING — keep polling.
			}
		}
	}
}

// cancelRun best-effort cancels an abandoned run through the control API in
// a detached short-timeout context — the polling context is already expired
// at abandonment time. A race with natural completion returns the API's 409
// run_not_cancellable, which is benign by design; failures log and never
// block the return path.
func (p *CursorProvider) cancelRun(agentID, runID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	endpoint := p.baseURL + "/agents/" + agentID + "/runs/" + runID + "/cancel"

	httpReq, err := newValidatedHTTPRequest(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		slog.Warn("cursor: cancel run request construction failed", "agent_id", agentID, "run_id", runID, "error", err)
		return
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.SetBasicAuth(p.apiKey, "")

	resp, err := p.httpClient.Do(httpReq) // #nosec G704 -- endpoint validated by newValidatedHTTPRequest
	if err != nil {
		slog.Warn("cursor: cancel run failed — meter may continue briefly", "agent_id", agentID, "run_id", runID, "error", err)
		return
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusConflict {
		slog.Info("cursor: abandoned run cancelled", "agent_id", agentID, "run_id", runID, "status", resp.StatusCode)
		return
	}

	slog.Warn("cursor: cancel run unexpected status", "agent_id", agentID, "run_id", runID, "status", resp.StatusCode)
}

// createAgent sends POST /v1/agents to create a new Cursor agent.
func (p *CursorProvider) createAgent(ctx context.Context, prompt string) (cursorCreateAgentResponse, error) {
	body, err := json.Marshal(cursorCreateAgentRequest{
		Prompt: cursorPrompt{Text: prompt},
		Model:  cursorModel{ID: p.model},
	})
	if err != nil {
		return cursorCreateAgentResponse{}, fmt.Errorf("cursor: marshaling request: %w", err)
	}

	endpoint := p.baseURL + "/agents"

	httpReq, err := newValidatedHTTPRequest(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return cursorCreateAgentResponse{}, fmt.Errorf("cursor: creating request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	// Cursor uses Basic auth: API key as username, empty password.
	httpReq.SetBasicAuth(p.apiKey, "")

	resp, err := p.httpClient.Do(httpReq) // #nosec G704 -- endpoint validated by newValidatedHTTPRequest
	if err != nil {
		return cursorCreateAgentResponse{}, fmt.Errorf("cursor: request failed: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return cursorCreateAgentResponse{}, fmt.Errorf("cursor: reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return cursorCreateAgentResponse{}, fmt.Errorf("cursor: API error (status %d): %s", resp.StatusCode, truncate(string(respBody), 500))
	}

	var createResp cursorCreateAgentResponse
	if err := json.Unmarshal(respBody, &createResp); err != nil {
		return cursorCreateAgentResponse{}, fmt.Errorf("cursor: parsing response: %w", err)
	}

	return createResp, nil
}

// getRun sends GET /v1/agents/{id}/runs/{runId} to poll the run status.
func (p *CursorProvider) getRun(ctx context.Context, agentID, runID string) (cursorRun, error) {
	endpoint := fmt.Sprintf("%s/agents/%s/runs/%s", p.baseURL, agentID, runID)

	httpReq, err := newValidatedHTTPRequest(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return cursorRun{}, fmt.Errorf("cursor: creating poll request: %w", err)
	}

	httpReq.SetBasicAuth(p.apiKey, "")

	resp, err := p.httpClient.Do(httpReq) // #nosec G704 -- endpoint validated by newValidatedHTTPRequest
	if err != nil {
		return cursorRun{}, fmt.Errorf("cursor: poll request failed: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return cursorRun{}, fmt.Errorf("cursor: reading poll response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return cursorRun{}, fmt.Errorf("cursor: poll API error (status %d): %s", resp.StatusCode, truncate(string(respBody), 500))
	}

	var run cursorRun
	if err := json.Unmarshal(respBody, &run); err != nil {
		return cursorRun{}, fmt.Errorf("cursor: parsing poll response: %w", err)
	}

	return run, nil
}

// ChatWithTools serves plain-completion turns through the one-shot agent-run
// path. Cursor is an agent-based platform without a function-calling API, so
// requests carrying a non-empty tools list still hard-reject with
// ErrFunctionCallingUnsupported — but an EMPTY tools list never exercises
// function calling, and rejecting it would close every agent provider to
// the composition pipeline, whose turns are all plain completions
// (spec 2026-12-23 amendment 3).
//
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md.
func (p *CursorProvider) ChatWithTools(ctx context.Context, req ChatWithToolsRequest) (ChatWithToolsResponse, error) {
	if len(req.Tools) > 0 {
		return ChatWithToolsResponse{}, ErrFunctionCallingUnsupported
	}

	system, prompt, preamble := extractCliTurnInput(req.Messages)
	if prompt == "" {
		return ChatWithToolsResponse{}, errors.New("cursor: no user message in request")
	}

	if preamble != "" {
		prompt = preamble + "\n\n" + prompt
	}

	resp, err := p.Send(ctx, Request{
		Category: assistCategory,
		Payload: map[string]any{
			cursorPayloadKeyPrompt: prompt,
			"context":              system,
		},
	})
	if err != nil {
		return ChatWithToolsResponse{}, err
	}

	text, _ := resp.Raw["result"].(string)
	if strings.TrimSpace(text) == "" {
		return ChatWithToolsResponse{}, errors.New("cursor: run completed without result text")
	}

	return ChatWithToolsResponse{
		Content:     text,
		Model:       req.Model,
		ProviderRef: resp.ProviderRef,
	}, nil
}

// VerifyWebhookSignature is a no-op for Cursor.
func (p *CursorProvider) VerifyWebhookSignature(_ []byte, _ string) error {
	return nil
}

// Models returns the Cursor models this provider can serve.
func (p *CursorProvider) Models() []ModelInfo {
	return []ModelInfo{
		{ID: p.model, Label: p.model + " (" + p.name + ")"},
	}
}

// FetchModels queries the Cursor /v1/models endpoint to discover available
// models at runtime. Cursor exposes a models listing endpoint that returns
// the available model IDs for the authenticated user.
func (p *CursorProvider) FetchModels(ctx context.Context) ([]ModelInfo, error) {
	if p.apiKey == "" {
		return nil, errors.New("cursor: API key not configured")
	}

	endpoint := p.baseURL + "/models"

	httpReq, err := newValidatedHTTPRequest(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("cursor: creating models request: %w", err)
	}

	// Cursor uses Basic auth.
	httpReq.SetBasicAuth(p.apiKey, "")

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("cursor: models request failed: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("cursor: reading models response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cursor: models API error (status %d): %s", resp.StatusCode, truncate(string(respBody), 500))
	}

	// Cursor's models response format may vary — try OpenAI-compatible first.
	var modelsResp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}

	if err := json.Unmarshal(respBody, &modelsResp); err != nil {
		return nil, fmt.Errorf("cursor: parsing models response: %w", err)
	}

	var models []ModelInfo
	for _, m := range modelsResp.Data {
		models = append(models, ModelInfo{ID: m.ID, Label: m.ID})
	}

	for _, m := range modelsResp.Items {
		models = append(models, ModelInfo{ID: m.ID, Label: m.ID})
	}

	return models, nil
}

// configuredModel and configuredBaseURL expose non-secret construction
// configuration for dispatcher cache revisions. API keys are deliberately not
// part of provider-chain identity.
func (p *CursorProvider) configuredModel() string { return p.model }

func (p *CursorProvider) configuredBaseURL() string { return p.baseURL }
