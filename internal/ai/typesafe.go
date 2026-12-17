// Package ai — typesafe.go implements the System One typed-judgment
// provider for TypeSafe Jev and compatible /v1/systemone endpoints
// (ADR-145). The provider is intentionally non-generative: it answers typed
// questions with probabilities and never participates in chat or function
// calling.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// TypeSafeDefaultBaseURL is the hosted TypeSafe API root. A compatible
	// endpoint may be configured instead (for example a self-hosted System
	// One sidecar or an evaluation proxy) through the provider row.
	TypeSafeDefaultBaseURL = "https://api.typesafe.ai"
	// TypeSafeDefaultModel is deliberately pinned. Moving aliases make
	// production classification behavior difficult to reproduce and evaluate.
	TypeSafeDefaultModel = "jev-1.16.0"
	// TypeSafeProviderType is the ai_providers.provider_type discriminator.
	TypeSafeProviderType = "typesafe"

	typeSafeSystemOneMaxBodyBytes = 32 << 20 // TypeSafe request-rule limit: 32 MiB
	typeSafeMaxRetries            = 2        // retries after the initial attempt
	typeSafeRetryBaseDelay        = 250 * time.Millisecond
	typeSafeMaxServerRetryDelay   = 5 * time.Second

	typeSafeResponseStatusSuccess = "success"
	typeSafeResponseKeyModel      = "model"
	systemOneTelemetryKeyProvider = "provider"
	typeSafeResponseKeyUsage      = "usage"
	typeSafeModelsOperation       = "models"
)

// TypeSafeProvider implements Provider plus SystemOneJudge for the System
// One HTTP API. It is registered for judgment-oriented categories only.
type TypeSafeProvider struct {
	name       string
	baseURL    string
	apiKey     string
	model      string
	httpClient *http.Client
}

// typeSafeResponseError preserves response headers alongside the public
// HTTPStatusError shape so the retry loop can honor server-provided backoff.
type typeSafeResponseError struct {
	*HTTPStatusError
	retryAfter time.Duration
}

// Unwrap exposes the embedded HTTPStatusError to errors.As/Is so existing
// provider-auth classification continues to work through the wrapper.
func (e *typeSafeResponseError) Unwrap() error { return e.HTTPStatusError }

// NewTypeSafeProvider creates a TypeSafe System One provider. baseURL may be
// the API root (https://api.typesafe.ai) or may already include /v1; both
// forms normalize to the correct endpoints. Model defaults to the pinned
// TypeSafeDefaultModel when empty.
func NewTypeSafeProvider(name, apiKey, baseURL, model string) *TypeSafeProvider {
	if baseURL == "" {
		baseURL = TypeSafeDefaultBaseURL
	}

	baseURL = strings.TrimRight(baseURL, "/")

	if model == "" {
		model = TypeSafeDefaultModel
	}

	if name == "" {
		name = TypeSafeProviderType
	}

	return &TypeSafeProvider{
		name:       name,
		baseURL:    baseURL,
		apiKey:     apiKey,
		model:      model,
		httpClient: guardedHTTPClient(30 * time.Second),
	}
}

// Name returns the provider identifier for logs and dashboards.
func (p *TypeSafeProvider) Name() string { return p.name }

// SetName overrides the provider name so DB-backed providers can use the
// admin-supplied display name.
func (p *TypeSafeProvider) SetName(name string) { p.name = name }

// VerifyWebhookSignature is a no-op: TypeSafe System One is synchronous and
// does not send webhook callbacks to JapaConnect.
func (p *TypeSafeProvider) VerifyWebhookSignature(_ []byte, _ string) error { return nil }

// Models returns the configured model. TypeSafe's live model catalog is
// available through FetchModels; this static list is what dispatcher routing
// can know without a network call.
func (p *TypeSafeProvider) Models() []ModelInfo {
	return []ModelInfo{{ID: p.model, Label: p.model + " (" + p.name + ")"}}
}

// ChatWithTools is unsupported by design: System One is not a chat or
// function-calling interface.
func (p *TypeSafeProvider) ChatWithTools(_ context.Context, _ ChatWithToolsRequest) (ChatWithToolsResponse, error) {
	return ChatWithToolsResponse{}, ErrFunctionCallingUnsupported
}

// SupportsGenerativeDispatch explicitly opts TypeSafe out of the legacy
// prompt/chat Dispatcher path. Typed System One callers must use
// DispatchSystemOne; moderation/classification categories may contain both
// provider families without every generative call first paying a doomed
// typed-provider attempt.
func (p *TypeSafeProvider) SupportsGenerativeDispatch() bool { return false }

// Send adapts a typed payload to the legacy generic Provider interface. The
// payload must contain either a top-level "systemone" object or state +
// questions fields. A prompt-only generative request fails before any network
// call so the dispatcher can fall through to a generative provider.
func (p *TypeSafeProvider) Send(ctx context.Context, req Request) (Response, error) {
	soReq, err := systemOneRequestFromPayload(req.Payload)
	if err != nil {
		return Response{}, err
	}

	resp, err := p.JudgeSystemOne(ctx, soReq)
	if err != nil {
		return Response{}, err
	}

	return Response{
		ProviderRef: resp.ProviderRef,
		Status:      typeSafeResponseStatusSuccess,
		Raw: map[string]any{
			typeSafeResponseKeyModel: resp.Model,
			"answers":                resp.Answers,
			typeSafeResponseKeyUsage: resp.Usage,
		},
	}, nil
}

// systemOneRequestFromPayload decodes a typed System One payload carried in
// the generic Request envelope. It accepts either:
//
//	{"systemone": {"state": ..., "questions": ...}}
//
// or the same fields at the top level. JSON round-tripping keeps this small
// and consistent with the wire schema instead of duplicating type coercion.
func systemOneRequestFromPayload(payload map[string]any) (SystemOneRequest, error) {
	candidate := any(payload)
	if nested, ok := payload["systemone"]; ok {
		candidate = nested
	} else if _, ok := payload["state"]; !ok {
		return SystemOneRequest{}, errors.New("typesafe: payload must contain systemone typed state and questions")
	}

	buf, err := json.Marshal(candidate)
	if err != nil {
		return SystemOneRequest{}, fmt.Errorf("typesafe: marshal systemone payload: %w", err)
	}

	var req SystemOneRequest
	if err := json.Unmarshal(buf, &req); err != nil {
		return SystemOneRequest{}, fmt.Errorf("typesafe: decode systemone payload: %w", err)
	}

	if v, ok := payload["images"].(bool); ok {
		req.Images = v
	}

	if v, ok := payload["long_context"].(bool); ok {
		req.LongContext = v
	}

	return req, nil
}

// systemOneEndpoint joins the configured API root to a /v1 path without
// duplicating /v1 when the admin supplied it in the base URL. This also
// supports compatible proxied roots such as /provider/v1.
func systemOneEndpoint(baseURL, path string) string {
	base := strings.TrimRight(baseURL, "/")
	if strings.HasSuffix(base, "/v1") {
		return base + path
	}

	return base + "/v1" + path
}

// JudgeSystemOne evaluates typed questions against the supplied state. The
// method validates the request before sending it, retries only transient
// transport/status failures, and validates the response strictly so malformed
// judgments cannot masquerade as negative answers.
func (p *TypeSafeProvider) JudgeSystemOne(ctx context.Context, req SystemOneRequest) (SystemOneResponse, error) {
	body, err := p.prepareSystemOneRequest(req)
	if err != nil {
		return SystemOneResponse{}, err
	}

	return p.judgeSystemOneWithBody(ctx, req, body)
}

// prepareSystemOneRequest applies provider defaults and performs every
// deterministic validation before the first network attempt.
func (p *TypeSafeProvider) prepareSystemOneRequest(req SystemOneRequest) ([]byte, error) {
	if p.apiKey == "" {
		return nil, errors.New("typesafe: API key not configured")
	}

	if req.Model == "" {
		req.Model = p.model
	}

	if err := ValidateSystemOneRequest(req); err != nil {
		return nil, err
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("typesafe: marshal systemone request: %w", err)
	}

	if len(body) > typeSafeSystemOneMaxBodyBytes {
		return nil, fmt.Errorf("typesafe: systemone request body exceeds %d bytes", typeSafeSystemOneMaxBodyBytes)
	}

	return body, nil
}

// judgeSystemOneWithBody executes the bounded retry loop for an already
// validated request body.
func (p *TypeSafeProvider) judgeSystemOneWithBody(ctx context.Context, req SystemOneRequest, body []byte) (SystemOneResponse, error) {
	var lastErr error

	for attempt := 0; attempt <= typeSafeMaxRetries; attempt++ {
		if attempt > 0 {
			if err := sleepContext(ctx, systemOneAttemptDelay(attempt, lastErr)); err != nil {
				return SystemOneResponse{}, err
			}
		}

		respBody, status, headers, err := p.doSystemOne(ctx, body, systemOneRequestUsesImages(req), req.LongContext)
		if err == nil {
			resp, parseErr := parseSystemOneResponse(respBody, headers)
			if parseErr != nil {
				return SystemOneResponse{}, parseErr
			}

			if validateErr := validateSystemOneResponseForRequest(req, resp); validateErr != nil {
				return SystemOneResponse{}, validateErr
			}

			return resp, nil
		}

		lastErr = err
		if !systemOneShouldRetry(err, status) || attempt == typeSafeMaxRetries {
			break
		}
	}

	return SystemOneResponse{}, fmt.Errorf("typesafe: systemone request failed: %w", lastErr)
}

// systemOneAttemptDelay combines bounded exponential backoff with any
// server-provided retry metadata.
func systemOneAttemptDelay(attempt int, lastErr error) time.Duration {
	delay := typeSafeRetryBaseDelay << (attempt - 1)
	if serverDelay := systemOneRetryDelay(lastErr); serverDelay > delay {
		return serverDelay
	}

	return delay
}

// systemOneShouldRetry reports whether one failed attempt is transient.
// Malformed successful responses never reach this function: retrying cannot
// make a missing typed answer appear. Caller-context expiry is permanent
// because sleeping would only burn the remaining worker deadline.
func systemOneShouldRetry(err error, status int) bool {
	if status == 0 {
		return !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)
	}

	return systemOneRetryableStatus(status)
}

// systemOneRequestUsesImages reports whether the images danger-zone header
// is required. Box questions require the opt-in even when no asset map is
// present; callers may also force it through Images for compatible backends.
func systemOneRequestUsesImages(req SystemOneRequest) bool {
	if req.Images || len(req.Assets) > 0 {
		return true
	}

	for _, q := range req.Questions {
		if q.Type == SystemOneQuestionTypeBox {
			return true
		}
	}

	return false
}

// doSystemOne performs one HTTP attempt. It returns status 0 for transport
// errors before a response arrives.
func (p *TypeSafeProvider) doSystemOne(ctx context.Context, body []byte, images, longContext bool) ([]byte, int, http.Header, error) {
	endpoint := systemOneEndpoint(p.baseURL, "/systemone")

	httpReq, err := newValidatedHTTPRequest(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, 0, nil, fmt.Errorf("typesafe: build systemone request: %w", err)
	}

	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	if images {
		httpReq.Header.Set("TypeSafe-Danger-Zone-Images", "true")
	}

	if longContext {
		httpReq.Header.Set("TypeSafe-Danger-Zone-Long-Context", "true")
	}

	httpResp, err := p.httpClient.Do(httpReq) // #nosec G704 -- endpoint validated by newValidatedHTTPRequest
	if err != nil {
		return nil, 0, nil, fmt.Errorf("typesafe: systemone transport: %w", err)
	}

	defer func() { _ = httpResp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(httpResp.Body, 10<<20))
	if err != nil {
		// A truncated/reset body after a 2xx is transport-class failure: the
		// judgment never arrived intact. Return status 0 so the bounded retry
		// loop treats it as transient instead of permanently rejecting what is
		// often a momentary connection failure.
		return nil, 0, httpResp.Header, fmt.Errorf("typesafe: read systemone response: %w", err)
	}

	if httpResp.StatusCode != http.StatusOK {
		return nil, httpResp.StatusCode, httpResp.Header, &typeSafeResponseError{
			HTTPStatusError: &HTTPStatusError{Provider: TypeSafeProviderType, Op: "systemone", Status: httpResp.StatusCode, Body: string(respBody)},
			retryAfter:      parseRetryAfterHeaders(httpResp.Header),
		}
	}

	return respBody, httpResp.StatusCode, httpResp.Header, nil
}

// parseSystemOneResponse decodes and validates the wire response. request_id
// and total_tokens are optional extensions observed in SDK responses; the
// OpenAPI-required fields are model, answers, input_tokens, output_tokens.
func parseSystemOneResponse(body []byte, headers http.Header) (SystemOneResponse, error) {
	var wire struct {
		Model   string                     `json:"model"`
		Answers map[string]SystemOneAnswer `json:"answers"`
		Usage   *struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
			TotalTokens  int `json:"total_tokens"`
		} `json:"usage"`
		RequestID string `json:"request_id"`
	}

	if err := json.Unmarshal(body, &wire); err != nil {
		return SystemOneResponse{}, fmt.Errorf("typesafe: parse systemone response: %w", err)
	}

	if wire.Model == "" {
		return SystemOneResponse{}, errors.New("typesafe: systemone response missing model")
	}

	if wire.Usage == nil {
		return SystemOneResponse{}, errors.New("typesafe: systemone response missing usage")
	}

	if wire.Usage.InputTokens < 0 || wire.Usage.OutputTokens < 0 || wire.Usage.TotalTokens < 0 {
		return SystemOneResponse{}, errors.New("typesafe: systemone response usage contains a negative token count")
	}

	if err := ValidateSystemOneAnswers(wire.Answers); err != nil {
		return SystemOneResponse{}, err
	}

	providerRef := headers.Get("x-typesafe-request-id")
	if providerRef == "" {
		providerRef = wire.RequestID
	}

	if providerRef == "" {
		providerRef = headers.Get("x-request-id")
	}

	return SystemOneResponse{
		Model:   wire.Model,
		Answers: wire.Answers,
		Usage: SystemOneUsage{
			InputTokens:  wire.Usage.InputTokens,
			OutputTokens: wire.Usage.OutputTokens,
			TotalTokens:  wire.Usage.TotalTokens,
		},
		ProviderRef: providerRef,
	}, nil
}

// validateSystemOneResponseForRequest enforces the wire contract's question
// correlation: every requested question must have an answer of the same type.
// Generic answer-shape validation alone is not enough — an otherwise valid
// answer under the wrong key must never be mistaken for a complete judgment.
func validateSystemOneResponseForRequest(req SystemOneRequest, resp SystemOneResponse) error {
	for name, question := range req.Questions {
		answer, ok := resp.Answers[name]
		if !ok {
			return fmt.Errorf("typesafe: systemone response missing answer for question %q", name)
		}

		if answer.Type != question.Type {
			return fmt.Errorf("typesafe: systemone answer for question %q has type %q, want %q", name, answer.Type, question.Type)
		}
	}

	return nil
}

// systemOneRetryableStatus mirrors the TypeSafe SDK retry classes: request
// timeout, rate limiting, and server-side errors including 529 Overloaded.
func systemOneRetryableStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500
}

// systemOneRetryDelay extracts the bounded server-provided retry delay when
// the failing attempt carried Retry-After metadata.
func systemOneRetryDelay(err error) time.Duration {
	var responseErr *typeSafeResponseError
	if errors.As(err, &responseErr) {
		return responseErr.retryAfter
	}

	return 0
}

// sleepContext sleeps for d unless ctx finishes first.
func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}

	t := time.NewTimer(d)
	defer t.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// FetchModels queries GET /v1/models so the Control Panel model picker can
// offer the exact pinned model IDs and aliases available to the account.
func (p *TypeSafeProvider) FetchModels(ctx context.Context) ([]ModelInfo, error) {
	if p.apiKey == "" {
		return nil, errors.New("typesafe: API key not configured")
	}

	endpoint := systemOneEndpoint(p.baseURL, "/models")

	httpReq, err := newValidatedHTTPRequest(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("typesafe: creating models request: %w", err)
	}

	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	httpReq.Header.Set("Accept", "application/json")

	httpResp, err := p.httpClient.Do(httpReq) // #nosec G704 -- endpoint validated by newValidatedHTTPRequest
	if err != nil {
		return nil, fmt.Errorf("typesafe: models request failed: %w", err)
	}

	defer func() { _ = httpResp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(httpResp.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("typesafe: reading models response: %w", err)
	}

	if httpResp.StatusCode != http.StatusOK {
		return nil, &HTTPStatusError{Provider: TypeSafeProviderType, Op: typeSafeModelsOperation, Status: httpResp.StatusCode, Body: string(respBody)}
	}

	var parsed struct {
		Models []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			ReleaseDate string `json:"release_date"`
		} `json:"models"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return nil, fmt.Errorf("typesafe: parsing models response: %w", err)
	}

	models := make([]ModelInfo, 0, len(parsed.Models))
	for _, m := range parsed.Models {
		if m.Name == "" {
			continue
		}

		label := m.Name
		if m.Description != "" {
			label += " — " + m.Description
		}

		if m.ReleaseDate != "" {
			label += " (" + m.ReleaseDate + ")"
		}

		models = append(models, ModelInfo{ID: m.Name, Label: label})
	}

	return models, nil
}

// parseRetryAfterHeaders parses Retry-After and retry-after-ms values. It is
// kept separate for tests and bounded so a hostile or broken upstream cannot
// stall a worker queue for minutes.
func parseRetryAfterHeaders(headers http.Header) time.Duration {
	if headers == nil {
		return 0
	}

	if raw := strings.TrimSpace(headers.Get("retry-after-ms")); raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil && ms > 0 {
			return minDuration(time.Duration(ms)*time.Millisecond, typeSafeMaxServerRetryDelay)
		}
	}

	if raw := strings.TrimSpace(headers.Get("Retry-After")); raw != "" {
		if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
			return minDuration(time.Duration(secs)*time.Second, typeSafeMaxServerRetryDelay)
		}

		if when, err := http.ParseTime(raw); err == nil {
			return minDuration(time.Until(when), typeSafeMaxServerRetryDelay)
		}
	}

	return 0
}

func minDuration(a, b time.Duration) time.Duration {
	if a < 0 {
		return 0
	}

	if a > b {
		return b
	}

	return a
}

// configuredModel and configuredBaseURL expose non-secret construction
// configuration for dispatcher cache revisions. API keys are deliberately not
// part of provider-chain identity.
func (p *TypeSafeProvider) configuredModel() string { return p.model }

func (p *TypeSafeProvider) configuredBaseURL() string { return p.baseURL }
