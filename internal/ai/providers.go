// Package ai — providers.go provides DB-backed AI provider configuration
// management for the Control Panel. Provider configs (name, type, encrypted
// API key, base URL, model, categories, priority, enabled flag) are stored in
// the ai_providers table and loaded at startup to register with the
// Dispatcher. Super-admins can CRUD providers at runtime via the
// /control/ai-providers endpoints; changes hot-reload the dispatcher.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jedafe/japa/internal/crypto"
	"github.com/jedafe/japa/internal/db/gen"
)

// ProviderConfig is the DB-backed representation of an AI provider. The
// API key is stored encrypted (api_key_encrypted) and never sent to the
// frontend in plaintext — the JSON response uses api_key_masked instead.
type ProviderConfig struct {
	ID pgtype.UUID `json:"id"`

	Name            string    `json:"name"`
	ProviderType    string    `json:"provider_type"`
	APIKeyEncrypted string    `json:"-"`              // never serialized to JSON
	APIKeyMasked    string    `json:"api_key_masked"` // derived, read-only
	BaseURL         string    `json:"base_url"`
	Model           string    `json:"model"`
	Categories      []string  `json:"categories"`
	Priority        int       `json:"priority"`
	Enabled         bool      `json:"enabled"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// ProviderStore provides DB access for the ai_providers table.
type ProviderStore struct {
	read  *pgxpool.Pool
	write *pgxpool.Pool
}

// NewProviderStore creates a ProviderStore backed by the given pools.
func NewProviderStore(read, write *pgxpool.Pool) *ProviderStore {
	return &ProviderStore{read: read, write: write}
}

// maskAPIKey returns a masked representation of an API key for display:
// shows the first 4 and last 4 characters with **** in between. Empty keys
// return an empty string. Keys of ≤12 chars are fully masked —
// first4+last4 would reveal 8 of their ≤12 characters, i.e. nearly the
// entire key.
func maskAPIKey(key string) string {
	if key == "" {
		return ""
	}

	if len(key) <= 12 {
		return "****"
	}

	return key[:4] + "****" + key[len(key)-4:]
}

// providerConfigFromGen adapts a generated row to ProviderConfig, deriving
// the masked key and normalized categories exactly as the cursor scanner did.
func providerConfigFromGen(row gen.AiProvider) ProviderConfig {
	pc := ProviderConfig{
		ID:           row.ID,
		Name:         row.Name,
		ProviderType: row.ProviderType,
		BaseURL:      row.BaseUrl,
		Model:        row.Model,
		Priority:     int(row.Priority),
		Enabled:      row.Enabled,
		CreatedAt:    row.CreatedAt.Time,
		UpdatedAt:    row.UpdatedAt.Time,
	}

	pc.APIKeyEncrypted = row.ApiKeyEncrypted
	// Decrypt the API key for masking (best-effort — if decryption fails,
	// show a placeholder so the UI still works).
	if row.ApiKeyEncrypted != "" {
		if plain, err := crypto.Decrypt(row.ApiKeyEncrypted); err == nil {
			pc.APIKeyMasked = maskAPIKey(plain)
		} else {
			pc.APIKeyMasked = "****"
		}
	}

	if len(row.Categories) > 0 {
		_ = json.Unmarshal(row.Categories, &pc.Categories)
	}

	if pc.Categories == nil {
		pc.Categories = []string{}
	}

	return pc
}

// ListProviders returns all AI provider configs for a platform, ordered by
// priority ascending then name.
func (s *ProviderStore) ListProviders(ctx context.Context) ([]ProviderConfig, error) {
	return s.listProviders(ctx, s.read)
}

// ListProvidersForUpdate reads via the write pool so callers operating
// immediately after a mutation (hot-reload) observe their own writes even
// when the Reader pool is pointed at a lagging replica.
func (s *ProviderStore) ListProvidersForUpdate(ctx context.Context) ([]ProviderConfig, error) {
	return s.listProviders(ctx, s.write)
}

func (s *ProviderStore) listProviders(ctx context.Context, pool *pgxpool.Pool) ([]ProviderConfig, error) {
	rows, err := gen.New(pool).ListAIProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing ai_providers: %w", err)
	}

	out := make([]ProviderConfig, 0, len(rows))
	for _, row := range rows {
		out = append(out, providerConfigFromGen(row))
	}

	return out, nil
}

// GetProvider returns a single AI provider config by ID, scoped to the platform.
func (s *ProviderStore) GetProvider(ctx context.Context, id pgtype.UUID) (ProviderConfig, error) {
	return s.getProvider(ctx, s.read, id)
}

// GetProviderForUpdate reads via the write pool — see ListProvidersForUpdate.
// Used by the test-send endpoint so a test issued right after create/update
// sees the row it just wrote.
func (s *ProviderStore) GetProviderForUpdate(ctx context.Context, id pgtype.UUID) (ProviderConfig, error) {
	return s.getProvider(ctx, s.write, id)
}

func (s *ProviderStore) getProvider(ctx context.Context, pool *pgxpool.Pool, id pgtype.UUID) (ProviderConfig, error) {
	row, err := gen.New(pool).GetAIProvider(ctx, id)
	if err != nil {
		return ProviderConfig{}, fmt.Errorf("scanning ai_provider: %w", err)
	}

	return providerConfigFromGen(row), nil
}

// CreateProviderInput is the payload for creating a new provider config.
type CreateProviderInput struct {
	Name         string
	ProviderType string
	APIKey       string // plaintext — encrypted before storage
	BaseURL      string
	Model        string
	Categories   []string
	Priority     int
	Enabled      bool
}

// CreateProvider inserts a new provider config and returns it.
func (s *ProviderStore) CreateProvider(ctx context.Context, input CreateProviderInput) (ProviderConfig, error) {
	encryptedKey, err := crypto.Encrypt(input.APIKey)
	if err != nil {
		return ProviderConfig{}, fmt.Errorf("encrypting api key: %w", err)
	}

	categoriesJSON, _ := json.Marshal(input.Categories)
	if input.Categories == nil {
		categoriesJSON = []byte("[]")
	}

	row, err := gen.New(s.write).CreateAIProvider(ctx, gen.CreateAIProviderParams{
		Name:            input.Name,
		ProviderType:    input.ProviderType,
		ApiKeyEncrypted: encryptedKey,
		BaseUrl:         input.BaseURL,
		Model:           input.Model,
		Categories:      categoriesJSON,
		Priority:        int32(input.Priority),
		Enabled:         input.Enabled,
	})
	if err != nil {
		return ProviderConfig{}, fmt.Errorf("scanning ai_provider: %w", err)
	}

	return providerConfigFromGen(row), nil
}

// UpdateProviderInput is the payload for updating a provider config.
// APIKey is optional — nil preserves the stored key; an explicit empty
// string clears it (currently unreachable: every type requires a key);
// any other value re-encrypts.
type UpdateProviderInput struct {
	ID           pgtype.UUID
	Name         *string
	ProviderType *string
	APIKey       *string // if non-nil and non-empty, re-encrypt; if nil, preserve
	BaseURL      *string
	Model        *string
	Categories   *[]string
	Priority     *int
	Enabled      *bool
}

// UpdateProviderWithLock atomically reads the row FOR UPDATE, hands it and
// its decrypted API key to fn for merge+validate, and writes the returned
// field updates — all inside one transaction. The row lock closes the
// read-merge-write window that would otherwise let concurrent PATCHes each
// validate against a stale snapshot and clobber each other's changes.
//
// fn receives (existing, storedAPIKey) and returns the UpdateProviderInput
// to apply; its error aborts the transaction and is returned as-is.
func (s *ProviderStore) UpdateProviderWithLock(ctx context.Context, id pgtype.UUID, fn func(existing ProviderConfig, storedAPIKey string) (UpdateProviderInput, error)) (ProviderConfig, error) {
	tx, err := s.write.Begin(ctx)
	if err != nil {
		return ProviderConfig{}, fmt.Errorf("begin provider update tx: %w", err)
	}

	// WithoutCancel: a canceled request ctx would make Rollback a no-op,
	// stranding the tx on the connection until the pool destroys it.
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	existingRow, err := gen.New(tx).GetAIProviderForUpdate(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProviderConfig{}, errors.New("not_found: provider not found")
		}

		return ProviderConfig{}, err
	}

	existing := providerConfigFromGen(existingRow)

	var storedKey string

	if existing.APIKeyEncrypted != "" {
		storedKey, err = crypto.Decrypt(existing.APIKeyEncrypted)
		if err != nil {
			return ProviderConfig{}, fmt.Errorf("ai: decrypt api key: %w", err)
		}
	}

	upd, err := fn(existing, storedKey)
	if err != nil {
		return ProviderConfig{}, err
	}

	upd.ID = id

	provider, err := s.updateProvider(ctx, tx, upd)
	if err != nil {
		return ProviderConfig{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return ProviderConfig{}, fmt.Errorf("commit provider update: %w", err)
	}

	return provider, nil
}

// updateProvider applies the field updates — shared by
// UpdateProviderWithLock (inside its transaction). There is deliberately
// no exported non-transactional variant: every update path must hold the
// row lock for read-merge-write correctness.
func (s *ProviderStore) updateProvider(ctx context.Context, q gen.DBTX, input UpdateProviderInput) (ProviderConfig, error) {
	params := gen.UpdateAIProviderMergedParams{ID: input.ID}

	if input.Name != nil {
		params.Name = input.Name
	}

	if input.ProviderType != nil {
		params.ProviderType = input.ProviderType
	}

	if input.APIKey != nil {
		var stored string
		// An explicit empty string clears the stored key. nil leaves the
		// column untouched. Clearing is only reachable when the merged
		// config still validates — ValidateProviderConfig requires a key
		// for every type today, so an empty write is currently dead code,
		// but the store must honor the contract if a keyless type is ever
		// added.
		if *input.APIKey != "" {
			encrypted, err := crypto.Encrypt(*input.APIKey)
			if err != nil {
				return ProviderConfig{}, fmt.Errorf("encrypting api key: %w", err)
			}

			stored = encrypted
		}

		params.ApiKeyEncrypted = &stored
	}

	if input.BaseURL != nil {
		params.BaseUrl = input.BaseURL
	}

	if input.Model != nil {
		params.Model = input.Model
	}

	if input.Categories != nil {
		categoriesJSON, _ := json.Marshal(*input.Categories)
		params.Categories = categoriesJSON
	}

	if input.Priority != nil {
		v := int32(*input.Priority)
		params.Priority = &v
	}

	if input.Enabled != nil {
		params.Enabled = input.Enabled
	}

	row, err := gen.New(q).UpdateAIProviderMerged(ctx, params)
	if err != nil {
		return ProviderConfig{}, fmt.Errorf("scanning ai_provider: %w", err)
	}

	return providerConfigFromGen(row), nil
}

// DeleteProvider removes a provider config by ID, scoped to the platform.
func (s *ProviderStore) DeleteProvider(ctx context.Context, id pgtype.UUID) error {
	rows, err := gen.New(s.write).DeleteAIProvider(ctx, id)
	if err != nil {
		return fmt.Errorf("deleting ai_provider: %w", err)
	}

	if rows == 0 {
		return errors.New("not_found: provider not found")
	}

	return nil
}

// GetDecryptedAPIKey returns the plaintext API key for a provider. Used
// internally by the dispatcher wiring to construct the provider at startup
// or on hot-reload. Returns empty string if no key is stored.
func (s *ProviderStore) GetDecryptedAPIKey(ctx context.Context, id pgtype.UUID) (string, error) {
	return s.getDecryptedAPIKey(ctx, s.read, id)
}

// GetDecryptedAPIKeyForUpdate reads via the write pool — see
// ListProvidersForUpdate for why reload paths read the primary.
func (s *ProviderStore) GetDecryptedAPIKeyForUpdate(ctx context.Context, id pgtype.UUID) (string, error) {
	return s.getDecryptedAPIKey(ctx, s.write, id)
}

func (s *ProviderStore) getDecryptedAPIKey(ctx context.Context, pool *pgxpool.Pool, id pgtype.UUID) (string, error) {
	encrypted, err := gen.New(pool).GetAIProviderAPIKeyEncrypted(ctx, id)
	if err != nil {
		return "", fmt.Errorf("getting api key: %w", err)
	}

	if encrypted == "" {
		return "", nil
	}

	plaintext, err := crypto.Decrypt(encrypted)
	if err != nil {
		return "", fmt.Errorf("ai: decrypt api key: %w", err)
	}

	return plaintext, nil
}

// NewProviderFromConfig constructs a Provider from a ProviderConfig. The
// apiKey must be the decrypted plaintext.
// // Supported types:
// - "xiaomi": Xiaomi MiMo (uses api-key header, auto-selects base URL from key prefix)
// - "openai": Any OpenAI-compatible API with Bearer auth (OpenAI, OpenRouter,
// OpenCode Zen, Together AI, LiteLLM, vLLM, Command Code /chat/completions, etc.)
// - "groq": Groq Cloud OpenAI-compatible API (https://api.groq.com/openai/v1).
// - "ollama": Ollama's OpenAI-compatible endpoint. Local: http://localhost:11434/v1
// with any non-empty key (ignored by Ollama). Cloud: https://ollama.com/v1 with
// a real Ollama API key from https://ollama.com/settings/keys.
// - "anthropic": Anthropic Claude native Messages API (x-api-key header,
// /v1/messages endpoint). Also works with Command Code's /messages endpoint.
// - "devin": Devin agent API (async session-based, Bearer cog_ token,
// polls until session completes)
// - "cursor": Cursor Cloud Agents API (async agent-based, Basic auth)
// - "perplexity": Perplexity sonar API (OpenAI-compatible, returns citations)
// - "custom": Any OpenAI-compatible endpoint
// // "openai", "ollama", and "custom" all use the OpenAIProvider implementation
// since they share the OpenAI Chat Completions API format. "anthropic" has a
// dedicated AnthropicProvider for the native Messages API. "devin" has a
// dedicated DevinProvider that wraps the async session flow.
func NewProviderFromConfig(cfg ProviderConfig, apiKey string) (Provider, error) {
	switch cfg.ProviderType {
	case "xiaomi":
		p := NewXiaomiProvider(apiKey, cfg.Model)
		if cfg.Name != "" {
			p.SetName(cfg.Name)
		}

		return p, nil
	case "openai", "ollama", "custom", "groq":
		// All OpenAI-compatible providers use the same implementation.
		// The base URL and model differentiate them:
		// - OpenAI: https://api.openai.com/v1
		// - OpenRouter: https://openrouter.ai/api/v1
		// - Groq: https://api.groq.com/openai/v1
		// - OpenCode Zen: (admin-configured base URL)
		// - Ollama: http://localhost:11434/v1 or https://ollama.com/v1 (Cloud)
		// - Command Code: https://api.commandcode.ai/provider/v1
		// // Validate the admin-supplied base URL before constructing the
		// provider. validateEndpointAllowHTTP permits HTTP for local
		// proxies (Ollama at http://localhost:11434) while still enforcing
		// a valid http(s) scheme, non-empty host, and rejecting HTTPS to
		// internal/loopback hosts (SSRF defense-in-depth, §103 Security).
		// An empty BaseURL is allowed — the constructor falls back to a
		// hardcoded default HTTPS endpoint.
		if cfg.BaseURL != "" {
			if err := validateEndpointAllowHTTP(cfg.BaseURL); err != nil {
				return nil, fmt.Errorf("ai: invalid base URL for %s provider: %w", cfg.ProviderType, err)
			}
		}

		var p Provider
		if cfg.ProviderType == "groq" {
			p = NewGroqProvider(cfg.Name, apiKey, cfg.BaseURL, cfg.Model)
		} else {
			p = NewOpenAIProvider(cfg.Name, apiKey, cfg.BaseURL, cfg.Model)
		}
		// OpenAI and Groq have adopted the current Chat Completions schema
		// (max_completion_tokens). Ollama and custom proxies may still require
		// the deprecated max_tokens field, so leave them on the legacy field.
		if cfg.ProviderType == "openai" || cfg.ProviderType == "groq" {
			if oa, ok := p.(*OpenAIProvider); ok {
				oa.UseMaxCompletionTokens()
			}
		}

		return p, nil
	case "anthropic":
		// Dedicated Anthropic Messages API provider.
		// Native: https://api.anthropic.com/v1 (x-api-key header)
		// Command Code: https://api.commandcode.ai/provider/v1 (Bearer auth, auto-detected)
		if cfg.BaseURL != "" {
			if err := validateEndpointAllowHTTP(cfg.BaseURL); err != nil {
				return nil, fmt.Errorf("ai: invalid base URL for anthropic provider: %w", err)
			}
		}

		p := NewAnthropicProvider(cfg.Name, apiKey, cfg.BaseURL, cfg.Model)

		return p, nil
	case ClaudeCliProviderType, CodexCliProviderType, DevinCliProviderType:
		// CLI-agent providers — local subscription-backed subprocess execution
		// on the service user's own CLI login (claude/codex/devin). No API
		// key, no endpoint: the process-wide CliCliRuntime supplies
		// settings/links/gauge.
		kind, _ := cliKindForProviderType(cfg.ProviderType)
		p := NewCliCliProvider(cfg.Name, kind)
		p.rowID = cfg.ID

		return p, nil
	case "devin":
		// Devin agent API — async session-based, wraps create+poll into Send().
		// Base URL must include the org path:
		// https://api.devin.ai/v3/organizations/org-abc123
		if cfg.BaseURL != "" {
			if err := validateEndpointAllowHTTP(cfg.BaseURL); err != nil {
				return nil, fmt.Errorf("ai: invalid base URL for devin provider: %w", err)
			}
		}

		p := NewDevinProvider(cfg.Name, apiKey, cfg.BaseURL, cfg.Model)

		return p, nil
	case "cursor":
		// Cursor Cloud Agents API — async agent-based, wraps create+poll into Send().
		// Base URL: https://api.cursor.com/v1
		// Auth: Basic auth with API key as username.
		if cfg.BaseURL != "" {
			if err := validateEndpointAllowHTTP(cfg.BaseURL); err != nil {
				return nil, fmt.Errorf("ai: invalid base URL for cursor provider: %w", err)
			}
		}

		p := NewCursorProvider(cfg.Name, apiKey, cfg.BaseURL, cfg.Model)

		return p, nil
	case "perplexity":
		// Perplexity sonar API — OpenAI-compatible chat completions with citations.
		// Base URL: https://api.perplexity.ai (Perplexity does not use /v1 suffix)
		// Auth: Bearer token. Sonar models: sonar-pro, sonar-reasoning, etc.
		if cfg.BaseURL != "" {
			if err := validateEndpointAllowHTTP(cfg.BaseURL); err != nil {
				return nil, fmt.Errorf("ai: invalid base URL for perplexity provider: %w", err)
			}
		}

		p := NewPerplexityProvider(cfg.Name, apiKey, cfg.BaseURL, cfg.Model)

		return p, nil
	case OpenAIImagesProviderType:
		// OpenAI Images API (gpt-image-1 family) — image-only backend for
		// the image_generation category (spec 2026-12-31 §6.1). Restricted
		// to that category exactly as typesafe is restricted to judgment
		// categories: never chat, content generation, embedding,
		// extraction, or classification.
		if err := validateImageProviderCategories(cfg); err != nil {
			return nil, err
		}

		if cfg.BaseURL != "" {
			if err := validateEndpointAllowHTTP(cfg.BaseURL); err != nil {
				return nil, fmt.Errorf("ai: invalid base URL for openai-images provider: %w", err)
			}
		}

		p := NewOpenAIImagesProvider(cfg.Name, apiKey, cfg.BaseURL, cfg.Model)

		return p, nil
	case CloudflareImagesProviderType:
		// Cloudflare Workers AI (FLUX family) — the second image-only
		// backend (spec 2026-12-31 §6.5). Same category restriction as
		// openai-images. The base URL carries no default: it is the
		// account-scoped REST base and the account id is not derivable
		// from the token.
		if err := validateImageProviderCategories(cfg); err != nil {
			return nil, err
		}

		if cfg.BaseURL != "" {
			if err := validateEndpointAllowHTTP(cfg.BaseURL); err != nil {
				return nil, fmt.Errorf("ai: invalid base URL for cloudflare-images provider: %w", err)
			}
		}

		p := NewCloudflareImagesProvider(cfg.Name, apiKey, cfg.BaseURL, cfg.Model)

		return p, nil
	case TypeSafeProviderType:
		// TypeSafe Jev / compatible System One endpoint — typed judgments only,
		// not generative chat. Base URL defaults to https://api.typesafe.ai and
		// may be a compatible /v1 endpoint for evaluation or self-hosting.
		if err := validateSystemOneProviderCategories(cfg); err != nil {
			return nil, err
		}

		if cfg.BaseURL != "" {
			if err := validateEndpointAllowHTTP(cfg.BaseURL); err != nil {
				return nil, fmt.Errorf("ai: invalid base URL for typesafe provider: %w", err)
			}
		}

		p := NewTypeSafeProvider(cfg.Name, apiKey, cfg.BaseURL, cfg.Model)

		return p, nil
	default:
		return nil, fmt.Errorf("unsupported provider type %q", cfg.ProviderType)
	}
}

// EnvProvidersFlagKey is the feature_flags key gating env-chain restore.
// When the flag is off, callers pass a nil fallbackChains so the dispatcher
// runs strictly on control-plane-managed providers (features.Registry:
// ai.env_providers, default on).
const EnvProvidersFlagKey = "ai.env_providers"

// LoadAndRegisterProviders rebuilds the dispatcher's category→provider
// chains from the database: enabled provider configs are registered in
// priority order (lower = tried first), and categories left without a
// DB-backed provider get their env-registered chain restored from
// fallbackChains (a Dispatcher.SnapshotProviders copy taken at startup
// after env registration, nil-safe).
//
// A full rebuild — rather than patching categories present in the DB set —
// is required so delete/disable of a category's last DB provider actually
// unregisters it instead of leaving a stale provider serving traffic until
// restart. The rebuild is swapped in atomically so an in-flight Dispatch
// never observes a partially built category.
//
// Called at startup (after env-var providers are registered and snapshotted)
// and on hot-reload when a provider config is created/updated/deleted.
func LoadAndRegisterProviders(ctx context.Context, store *ProviderStore, dispatcher *Dispatcher, fallbackChains map[string][]Provider) error {
	// Read via the write pool: reloads run immediately after a CRUD
	// mutation, and a lagging Reader replica could rebuild stale chains —
	// re-registering a provider that was just deleted/disabled (the same
	// stale-provider defect the full rebuild exists to prevent).
	providers, err := store.ListProvidersForUpdate(ctx)
	if err != nil {
		return fmt.Errorf("loading providers from db: %w", err)
	}

	// Group enabled providers by category, preserving priority order.
	type providerEntry struct {
		config ProviderConfig
		apiKey string
	}

	byCategory := make(map[string][]providerEntry)

	for _, pc := range providers {
		if !pc.Enabled {
			continue
		}

		apiKey, err := store.GetDecryptedAPIKeyForUpdate(ctx, pc.ID)
		if err != nil {
			slog.Warn("ai: skipping provider, failed to decrypt api key", "provider", pc.Name, "error", err)
			continue
		}
		// If no DB-stored key, skip — the env-var provider is already
		// registered from startup and will serve as fallback. Keyless provider
		// types are exempt: the cli provider authenticates as the service
		// user's own subscription login inside the subprocess, and there is
		// no env-var fallback chain for it.
		if apiKey == "" && !IsCliProviderType(pc.ProviderType) {
			continue
		}

		for _, cat := range pc.Categories {
			byCategory[cat] = append(byCategory[cat], providerEntry{config: pc, apiKey: apiKey})
		}
	}

	// Rebuild every category that could be affected: the canonical set, any
	// category present in the DB rows, and any category with env-registered
	// providers. Anything outside the union can't exist in the dispatcher.
	cats := make(map[string]struct{})
	for _, c := range SupportedAICategories() {
		cats[c] = struct{}{}
	}
	for c := range byCategory {
		cats[c] = struct{}{}
	}
	for c := range fallbackChains {
		cats[c] = struct{}{}
	}

	chains := make(map[string][]Provider, len(cats))
	versions := make(map[string]string, len(cats))

	for cat := range cats {
		var chain []Provider

		versionEntries := make([]providerChainConfigEntry, 0, len(byCategory[cat]))

		for _, entry := range byCategory[cat] {
			p, err := NewProviderFromConfig(entry.config, entry.apiKey)
			if err != nil {
				slog.Warn("ai: skipping provider, unsupported type", "provider", entry.config.Name, "error", err)
				continue
			}

			chain = append(chain, p)

			versionEntry := providerChainConfigEntry{
				ProviderType: entry.config.ProviderType,
				Name:         entry.config.Name,
				BaseURL:      entry.config.BaseURL,
				Model:        entry.config.Model,
				Priority:     entry.config.Priority,
			}

			// Constructors apply provider-type defaults when a row leaves model
			// or base_url empty. Use the effective non-secret values when the
			// concrete provider exposes them so a code-default change cannot be
			// mistaken for unchanged behavior across a redeploy.
			if configurable, ok := p.(configuredBaseURLProvider); ok {
				versionEntry.BaseURL = configurable.configuredBaseURL()
			}

			if configurable, ok := p.(configuredModelProvider); ok {
				versionEntry.Model = configurable.configuredModel()
			}

			versionEntries = append(versionEntries, versionEntry)
		}

		// No usable DB provider → restore the env-registered chain so the
		// model picker still returns models for the category.
		if len(chain) == 0 {
			chain = append(chain, fallbackChains[cat]...)
		}

		// Skip empty chains — a present-but-empty category key would leak
		// into RegisteredCategories even though it has no providers.
		if len(chain) > 0 {
			chains[cat] = chain

			if len(versionEntries) > 0 {
				versions[cat] = providerChainConfigVersion(versionEntries)
			}
		}
	}

	dispatcher.ReplaceProvidersWithVersions(chains, versions)

	return nil
}

// validateSystemOneProviderCategories enforces the ADR-145 category boundary
// both at control-plane validation time and when rows are instantiated into
// the dispatcher. The factory check is defense-in-depth for rows written
// outside the control plane.
func validateSystemOneProviderCategories(cfg ProviderConfig) error {
	if cfg.ProviderType != TypeSafeProviderType {
		return nil
	}

	for _, cat := range cfg.Categories {
		if cat != "classification" && cat != "moderation" {
			return fmt.Errorf("invalid category %q for provider_type %q: systemone providers support classification and moderation only", cat, cfg.ProviderType)
		}
	}

	return nil
}

// validateImageProviderCategories restricts image-only provider types to
// the image_generation category — they cannot serve prompt/chat dispatch
// and must never be chained into generative categories.
func validateImageProviderCategories(cfg ProviderConfig) error {
	if cfg.ProviderType != OpenAIImagesProviderType && cfg.ProviderType != CloudflareImagesProviderType {
		return nil
	}

	for _, cat := range cfg.Categories {
		if cat != "image_generation" {
			return fmt.Errorf("invalid category %q for provider_type %q: image-only providers support image_generation only", cat, cfg.ProviderType)
		}
	}

	return nil
}

// ValidateProviderConfig checks a provider config before it is persisted —
// catches configs that would persist fine but silently degrade dispatches
// at runtime (missing key, bad base_url). apiKey is the plaintext key being
// stored (for create) or the decrypted stored value (for update).
func ValidateProviderConfig(cfg ProviderConfig, apiKey string) error {
	if strings.TrimSpace(cfg.Name) == "" {
		return fmt.Errorf("name is required")
	}

	validType := false

	for _, t := range SupportedProviderTypes() {
		if cfg.ProviderType == t {
			validType = true
			break
		}
	}

	if !validType {
		return fmt.Errorf("invalid provider_type %q", cfg.ProviderType)
	}

	if len(cfg.Categories) == 0 {
		return fmt.Errorf("at least one category is required")
	}

	validCat := make(map[string]bool, len(SupportedAICategories()))
	for _, c := range SupportedAICategories() {
		validCat[c] = true
	}

	for _, cat := range cfg.Categories {
		if !validCat[cat] {
			return fmt.Errorf("invalid category %q", cat)
		}
	}

	if err := validateSystemOneProviderCategories(cfg); err != nil {
		return err
	}

	if err := validateImageProviderCategories(cfg); err != nil {
		return err
	}

	// A base URL is only meaningful for types that consume it — xiaomi
	// ignores it entirely — but validating when set keeps typos out of the
	// row regardless of type.
	if cfg.BaseURL != "" {
		if err := validateEndpointAllowHTTP(cfg.BaseURL); err != nil {
			return fmt.Errorf("invalid base_url: %w", err)
		}
	}

	// cloudflare-images carries no base URL default — the account-scoped
	// REST base is unguessable without the account id, and a row saved
	// without it would load as a permanently-dead provider.
	if cfg.ProviderType == CloudflareImagesProviderType && strings.TrimSpace(cfg.BaseURL) == "" {
		return fmt.Errorf("base_url is required for provider_type %q — use the account-scoped REST base https://api.cloudflare.com/client/v4/accounts/{account_id}", cfg.ProviderType)
	}

	// An empty key loads as a dead provider — LoadAndRegisterProviders
	// skips apiKey=="" rows and the env chain silently takes over. Keyless
	// types are exempt: the cli provider authenticates as the service
	// user's own subscription login inside the subprocess.
	if apiKey == "" && !IsCliProviderType(cfg.ProviderType) {
		return fmt.Errorf("api_key is required for provider_type %q", cfg.ProviderType)
	}

	return nil
}

// SupportedProviderTypes returns the provider_type values that can be
// instantiated by NewProviderFromConfig. This should be the single source of
// truth so the control-panel validator and the gateway stay in sync.
func SupportedProviderTypes() []string {
	return []string{
		"openai",
		"anthropic",
		"groq",
		"ollama",
		"xiaomi",
		"devin",
		"cursor",
		"perplexity",
		"custom",
		ClaudeCliProviderType,
		CodexCliProviderType,
		DevinCliProviderType,
		TypeSafeProviderType,
		OpenAIImagesProviderType,
		CloudflareImagesProviderType,
	}
}

// SupportedAICategories returns the canonical dispatcher categories used by
// Request.Category and the provider registry. Keep this in sync with any new
// category introduced by generation, chat, embedding, moderation,
// extraction, or classification surfaces.
func SupportedAICategories() []string {
	return []string{
		"chat",
		"classification",
		"content_generation",
		"embedding",
		"extraction",
		"image_generation",
		"moderation",
	}
}
