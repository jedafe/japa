// Package ai — gateway.go implements the AI Gateway with circuit-breaker
// fallback across providers per category. On failure, the Dispatcher tries
// the next provider in priority order rather than failing the whole operation.
package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
)

// ErrNoProviders marks dispatch failures caused by no provider being
// registered for a category. It is a permanent configuration error —
// retrying the same dispatch cannot conjure a provider — so background
// task handlers should treat errors matching errors.Is(err,
// ErrNoProviders) as non-retryable.
var ErrNoProviders = errors.New("ai: no providers registered")

// Dispatcher holds a priority-ordered list of providers per category and
// implements circuit-breaker fallback: on failure, try the next provider
// in order rather than failing the whole operation.
type Dispatcher struct {
	mu                  sync.RWMutex
	providersByCategory map[string][]Provider
	categoryVersions    map[string]string
}

// NewDispatcher creates an empty Dispatcher. Providers are registered
// via RegisterProvider before the dispatcher is used.
func NewDispatcher() *Dispatcher {
	return &Dispatcher{
		providersByCategory: make(map[string][]Provider),
		categoryVersions:    make(map[string]string),
	}
}

// RegisterProvider adds a provider to the priority list for the given
// category. Providers registered first are tried first during dispatch.
func (d *Dispatcher) RegisterProvider(category string, p Provider) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.providersByCategory[category] = append(d.providersByCategory[category], p)
	d.categoryVersions[category] = intrinsicProviderChainVersion(d.providersByCategory[category])
}

// SnapshotProviders returns a copy of the current category→chain map.
// Taken at startup after env-var registration so LoadAndRegisterProviders
// can restore env providers for categories left without DB-backed rows —
// delete/disable of a category's last DB provider must not leave the stale
// provider serving traffic, nor silently drop the env fallback.
func (d *Dispatcher) SnapshotProviders() map[string][]Provider {
	d.mu.RLock()
	defer d.mu.RUnlock()

	out := make(map[string][]Provider, len(d.providersByCategory))
	for cat, chain := range d.providersByCategory {
		out[cat] = append([]Provider(nil), chain...)
	}

	return out
}

// ReplaceProviders atomically swaps the whole category→chain map under a
// single lock. LoadAndRegisterProviders builds the new chains first and
// calls this once, so an in-flight Dispatch never observes a partially
// rebuilt (empty) category — which would surface as ErrNoProviders and
// permanently drop a queued request.
func (d *Dispatcher) ReplaceProviders(chains map[string][]Provider) {
	d.ReplaceProvidersWithVersions(chains, nil)
}

// ReplaceProvidersWithVersions atomically swaps the category chains and
// records their configuration revisions. LoadAndRegisterProviders supplies
// exact DB-row revisions so provider model/endpoint/priority edits invalidate
// derived caches even when two provider instances are otherwise opaque to the
// dispatcher. Versions must never include API keys.
func (d *Dispatcher) ReplaceProvidersWithVersions(chains map[string][]Provider, versions map[string]string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.providersByCategory = chains
	d.categoryVersions = make(map[string]string, len(chains))

	for category, chain := range chains {
		version := versions[category]
		if version == "" {
			version = intrinsicProviderChainVersion(chain)
		}

		d.categoryVersions[category] = version
	}
}

// CategoryCacheVersion returns the opaque configuration revision for a
// provider category. It is suitable only as cache-identity input: it contains
// no secrets and does not expose provider configuration to callers.
func (d *Dispatcher) CategoryCacheVersion(category string) string {
	d.mu.RLock()
	defer d.mu.RUnlock()

	return d.categoryVersions[category]
}

type configuredModelProvider interface {
	configuredModel() string
}

type configuredBaseURLProvider interface {
	configuredBaseURL() string
}

type providerChainIdentityEntry struct {
	Type             string   `json:"type"`
	Name             string   `json:"name"`
	BaseURL          string   `json:"base_url,omitempty"`
	ConfiguredModel  string   `json:"configured_model,omitempty"`
	AdvertisedModels []string `json:"advertised_models,omitempty"`
}

// intrinsicProviderChainVersion is the fallback revision for providers
// registered directly (notably env providers). It intentionally uses only
// non-secret configuration. DB-backed chains use the exact row revision built
// by LoadAndRegisterProviders instead.
func intrinsicProviderChainVersion(chain []Provider) string {
	entries := make([]providerChainIdentityEntry, 0, len(chain))

	for _, p := range chain {
		if p == nil {
			continue
		}

		entry := providerChainIdentityEntry{
			Type: fmt.Sprintf("%T", p),
			Name: p.Name(),
		}

		if configurable, ok := p.(configuredBaseURLProvider); ok {
			entry.BaseURL = configurable.configuredBaseURL()
		}

		if configurable, ok := p.(configuredModelProvider); ok {
			entry.ConfiguredModel = configurable.configuredModel()
		}

		for _, model := range p.Models() {
			if model.ID != "" {
				entry.AdvertisedModels = append(entry.AdvertisedModels, model.ID)
			}
		}

		entries = append(entries, entry)
	}

	payload, err := json.Marshal(entries)
	if err != nil {
		return ""
	}

	sum := sha256.Sum256(payload)

	return hex.EncodeToString(sum[:])
}

type providerChainConfigEntry struct {
	ProviderType string `json:"provider_type"`
	Name         string `json:"name"`
	BaseURL      string `json:"base_url"`
	Model        string `json:"model"`
	Priority     int    `json:"priority"`
}

// providerChainConfigVersion hashes the behavior-relevant, non-secret fields
// of the DB rows that constructed one category chain. Row order is meaningful
// because dispatch fallback is priority-ordered.
func providerChainConfigVersion(entries []providerChainConfigEntry) string {
	payload, err := json.Marshal(entries)
	if err != nil {
		return ""
	}

	sum := sha256.Sum256(payload)

	return hex.EncodeToString(sum[:])
}

// HasCategory reports whether any provider is registered for the category.
func (d *Dispatcher) HasCategory(category string) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	_, ok := d.providersByCategory[category]

	return ok && len(d.providersByCategory[category]) > 0
}

// HasSystemOneProvider reports whether the category contains at least one
// provider implementing the typed System One judgment capability.
func (d *Dispatcher) HasSystemOneProvider(category string) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()

	for _, provider := range d.providersByCategory[category] {
		if _, ok := provider.(SystemOneJudge); ok {
			return true
		}
	}

	return false
}

// RegisteredModels returns the union of models exposed by every registered
// provider across all categories. Used by the admin model picker so the list
// reflects the providers actually wired at startup (Rule 16).
func (d *Dispatcher) RegisteredModels() []Model {
	d.mu.RLock()
	defer d.mu.RUnlock()

	seen := make(map[string]struct{})

	var models []Model

	for _, providers := range d.providersByCategory {
		for _, p := range providers {
			for _, mi := range p.Models() {
				if mi.ID == "" {
					continue
				}

				if _, ok := seen[mi.ID]; ok {
					continue
				}

				seen[mi.ID] = struct{}{}

				models = append(models, Model(mi))
			}
		}
	}

	sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })

	return models
}

// RegisteredModelsByCategory returns the union of models exposed by every
// provider registered for the given category (e.g. "embedding"). Used by the
// RAG embedding-model picker so only embedding-capable models are offered
// (Rule 16: derived from registered providers, not hardcoded).
func (d *Dispatcher) RegisteredModelsByCategory(category string) []Model {
	d.mu.RLock()
	defer d.mu.RUnlock()

	providers, ok := d.providersByCategory[category]
	if !ok {
		return nil
	}

	seen := make(map[string]struct{})

	var models []Model

	for _, p := range providers {
		for _, mi := range p.Models() {
			if mi.ID == "" {
				continue
			}

			if _, ok := seen[mi.ID]; ok {
				continue
			}

			seen[mi.ID] = struct{}{}

			models = append(models, Model(mi))
		}
	}

	sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })

	return models
}

// RegisteredCategories returns the categories that have at least one provider
// wired at startup. Used by HandleListCategories so the list reflects the
// actual gateway configuration (Rule 16: no hardcoded data).
func (d *Dispatcher) RegisteredCategories() []string {
	d.mu.RLock()
	defer d.mu.RUnlock()

	categories := make([]string, 0, len(d.providersByCategory))
	for cat := range d.providersByCategory {
		categories = append(categories, cat)
	}

	sort.Strings(categories)

	return categories
}

// FallbackIsolator marks providers that must never participate in fallback
// chains — in either direction. The cli provider is the canonical case:
//
//   - When its model is explicitly requested, it is the ONLY provider tried —
//     a failing subscription turn must never cascade into silent metered spend
//     the operator explicitly opted out of.
//   - It is never included in the fallback chain for other models — a failing
//     metered provider must never cascade into an agent subprocess with
//     filesystem access executing a member's request.
//
// Ref: .jeos/specs/2026-12-21-cli-agent-provider.md §6.
type FallbackIsolator interface {
	FallbackIsolated() bool
}

func isFallbackIsolated(p Provider) bool {
	fi, ok := p.(FallbackIsolator)
	return ok && fi.FallbackIsolated()
}

// providersForModel returns the providers for a category, reordered so providers
// that advertise the requested model are tried first. If no model is requested
// or no provider advertises it, the configured priority order is preserved.
// Fallback-isolated providers are excluded unless the requested model is
// theirs — and when it is, they are the only provider returned.
func (d *Dispatcher) providersForModel(category, model string) []Provider {
	d.mu.RLock()
	providers := d.providersByCategory[category]
	d.mu.RUnlock()

	if len(providers) == 0 {
		return providers
	}

	// Isolation pass: drop isolated providers from generic chains; an exact
	// isolated match short-circuits to that provider alone.
	var isolatedMatch Provider
	eligible := make([]Provider, 0, len(providers))

	for _, p := range providers {
		if isFallbackIsolated(p) {
			if model != "" && providerHasModel(p, model) {
				isolatedMatch = p
			}
			continue
		}
		eligible = append(eligible, p)
	}

	if isolatedMatch != nil {
		return []Provider{isolatedMatch}
	}

	if model == "" || len(eligible) == 0 {
		return eligible
	}

	var matched, others []Provider

	for _, p := range eligible {
		if providerHasModel(p, model) {
			matched = append(matched, p)
		} else {
			others = append(others, p)
		}
	}

	if len(matched) == 0 {
		return eligible
	}

	return append(matched, others...)
}

// ModelServesIsolatedProvider reports whether the given model in the category
// resolves exclusively to a fallback-isolated provider — the unified chat
// permission gate uses it to require agent.cli.use without knowing provider
// internals.
func (d *Dispatcher) ModelServesIsolatedProvider(category, model string) bool {
	if model == "" {
		return false
	}

	d.mu.RLock()
	providers := d.providersByCategory[category]
	d.mu.RUnlock()

	for _, p := range providers {
		if isFallbackIsolated(p) && providerHasModel(p, model) {
			return true
		}
	}

	return false
}

func providerHasModel(p Provider, model string) bool {
	for _, m := range p.Models() {
		if m.ID == model {
			return true
		}
	}

	return false
}

// Dispatch sends the request to the first available provider for the given
// category. When the request payload specifies a model, providers that
// advertise that model in their catalog are tried first (Rule 16 / ADR-114:
// model-based routing with category fallback). On failure it logs the error
// and tries the next provider, returning on the first success. If all
// providers fail, the last error is returned.
func (d *Dispatcher) Dispatch(ctx context.Context, category string, req Request) (Response, error) {
	model := ""
	if m, ok := req.Payload["model"].(string); ok {
		model = m
	}

	providers := d.providersForModel(category, model)

	if len(providers) == 0 {
		return Response{}, fmt.Errorf("%w for category %q", ErrNoProviders, category)
	}

	// Typed-only providers are valid category members for DispatchSystemOne,
	// but they must not be mistaken for prompt/chat providers by the legacy
	// generative dispatch path. Skipping them up front avoids guaranteed
	// failures, extra latency, and misleading provider-error noise when a
	// category mixes both families.
	generativeProviders := make([]Provider, 0, len(providers))
	for _, p := range providers {
		if capability, ok := p.(interface{ SupportsGenerativeDispatch() bool }); ok && !capability.SupportsGenerativeDispatch() {
			continue
		}

		generativeProviders = append(generativeProviders, p)
	}

	if len(generativeProviders) == 0 {
		return Response{}, fmt.Errorf("%w for category %q with generative capability", ErrNoProviders, category)
	}

	var lastErr error

	for i, p := range generativeProviders {
		resp, err := p.Send(ctx, req)
		if err == nil {
			resp.ProviderName = p.Name()
			return resp, nil
		}

		lastErr = err
		if i < len(generativeProviders)-1 {
			slog.Error(
				"ai provider failed, trying next",
				"provider", p.Name(),
				"category", category,
				"error", err,
			)
		}
	}

	return Response{}, fmt.Errorf("ai: all providers for category %q failed: %w", category, lastErr)
}

// ChatWithTools dispatches a function-calling chat completion to the first
// available provider for the given category, with circuit-breaker fallback
// identical to Dispatch. On failure it logs the error and tries the next
// provider, returning on the first success. If all providers fail, the last
// error is returned.
//
// Providers that do not support function calling return
// ErrFunctionCallingUnsupported, which is treated as a failure so the
// dispatcher falls through to the next provider.
//
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md.
func (d *Dispatcher) ChatWithTools(ctx context.Context, category string, req ChatWithToolsRequest) (ChatWithToolsResponse, error) {
	providers := d.providersForModel(category, req.Model)

	if len(providers) == 0 {
		return ChatWithToolsResponse{}, fmt.Errorf("%w for category %q", ErrNoProviders, category)
	}

	var lastErr error

	for i, p := range providers {
		resp, err := p.ChatWithTools(ctx, req)
		if err == nil {
			resp.ProviderName = p.Name()
			return resp, nil
		}

		lastErr = err
		if i < len(providers)-1 {
			slog.Error(
				"ai provider ChatWithTools failed, trying next",
				"provider", p.Name(),
				"category", category,
				"error", err,
			)
		}
	}

	return ChatWithToolsResponse{}, fmt.Errorf("ai: all providers for category %q failed: %w", category, lastErr)
}

// DispatchSystemOne dispatches a typed judgment to the first provider in the
// category that implements SystemOneJudge. Generative providers in the same
// category are deliberately skipped rather than asked to emulate the typed
// contract. If providers exist but none implement the capability, the error
// matches ErrNoSystemOneProviders so callers can fall back intentionally.
//
// Ref: japaconnect-engineering/adr/ADR-145-systemone-typed-judgments.md.
func (d *Dispatcher) DispatchSystemOne(ctx context.Context, category string, req SystemOneRequest) (SystemOneResponse, error) {
	providers := d.providersForModel(category, req.Model)

	if len(providers) == 0 {
		return SystemOneResponse{}, fmt.Errorf("%w for category %q", ErrNoProviders, category)
	}

	capable := make([]Provider, 0, len(providers))
	for _, p := range providers {
		if _, ok := p.(SystemOneJudge); ok {
			capable = append(capable, p)
		}
	}

	if len(capable) == 0 {
		return SystemOneResponse{}, fmt.Errorf("%w for category %q", ErrNoSystemOneProviders, category)
	}

	var lastErr error

	for i, p := range capable {
		judge, ok := p.(SystemOneJudge)
		if !ok {
			continue
		}

		resp, err := judge.JudgeSystemOne(ctx, req)
		if err == nil {
			resp.ProviderName = p.Name()
			return resp, nil
		}

		lastErr = err
		if i < len(capable)-1 {
			slog.Error(
				"ai systemone provider failed, trying next",
				"provider", p.Name(),
				"category", category,
				"error", err,
			)
		}
	}

	return SystemOneResponse{}, fmt.Errorf("ai: all systemone providers for category %q failed: %w", category, lastErr)
}

// ExtractText normalizes a provider Response's Raw payload into the
// generated-text string every consumer adapter needs. Providers write
// different shapes into Raw — plain "text"/"content"/"output" strings
// (simple providers, Cursor, Devin) or the OpenAI-compatible
// choices[0].message.content structure (OpenAIProvider, XiaomiProvider).
// Use this instead of probing Raw keys directly so adapters work across
// provider types.
// extractText response-key constants: the flat Raw keys scanned before
// structured choices. generated_text/reply are the platform-canonical keys
// agent providers (Devin, Cursor) write in buildSuccessResponse and the API's
// own AI handlers read back — omitting them silently emptied every
// agent-provider generation for consumers of this helper (persona comments,
// tool-guide services) even when the session produced output.
const (
	responseKeyText          = "text"
	responseKeyContent       = "content"
	responseKeyOutput        = "output"
	responseKeyGeneratedText = "generated_text"
	responseKeyReply         = "reply"
)

var extractTextSimpleKeys = []string{responseKeyText, responseKeyContent, responseKeyOutput, responseKeyGeneratedText, responseKeyReply}

func ExtractText(resp Response) string {
	if resp.Raw == nil {
		return ""
	}

	for _, k := range extractTextSimpleKeys {
		if v, ok := resp.Raw[k].(string); ok && v != "" {
			return v
		}
	}

	if choices, ok := resp.Raw["choices"].([]openAIChoice); ok && len(choices) > 0 {
		msg := choices[0].Message
		if msg.Content != "" {
			return msg.Content
		}

		return msg.Reasoning
	}

	if choices, ok := resp.Raw["choices"].([]mimoChoice); ok && len(choices) > 0 {
		return choices[0].Message.Content
	}

	if choicesRaw, ok := resp.Raw["choices"].([]any); ok && len(choicesRaw) > 0 {
		if choice, ok := choicesRaw[0].(map[string]any); ok {
			if msg, ok := choice["message"].(map[string]any); ok {
				if c, ok := msg["content"].(string); ok && c != "" {
					return c
				}

				if r, ok := msg["reasoning"].(string); ok {
					return r
				}
			}
		}
	}

	return ""
}

// ExtractModel returns the model identifier a provider reported in
// Response.Raw, or "" when absent.
func ExtractModel(resp Response) string {
	if v, ok := resp.Raw["model"].(string); ok {
		return v
	}

	return ""
}

// ExtractTokens returns total token usage from Response.Raw across the
// provider-specific usage shapes, or 0 when absent.
func ExtractTokens(resp Response) int {
	if v, ok := resp.Raw["total_tokens"].(float64); ok {
		return int(v)
	}

	if v, ok := resp.Raw["tokens_used"].(float64); ok {
		return int(v)
	}

	switch usage := resp.Raw["usage"].(type) {
	case openAIUsage:
		return usage.TotalTokens
	case mimoUsage:
		return usage.TotalTokens
	case map[string]any:
		if t, ok := usage["total_tokens"].(float64); ok {
			return int(t)
		}
	}

	return 0
}
