// Package ai — cost.go provides cost estimation for AI provider calls.
//
// The CostEstimator looks up per-provider, per-model prices from system_settings
// and falls back to a global default so usage monitoring reflects real spend
// (Section 20, ADR-111 §5.10).
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
)

// defaultCostPer1kTokensUSD is the fallback price when no setting is configured.
// It intentionally matches the cheap-model range (MiMo Flash, GPT-4o-mini,
// Llama 8B) so the default monitoring is conservative.
const defaultCostPer1kTokensUSD = 0.002

// CostEstimator estimates USD cost from token usage using system_settings.
type CostEstimator struct {
	settings SettingsReader
}

// NewCostEstimator creates a CostEstimator backed by the given settings reader.
// A nil settings reader falls back to defaultCostPer1kTokensUSD.
func NewCostEstimator(settings SettingsReader) *CostEstimator {
	return &CostEstimator{settings: settings}
}

// Estimate returns the cost in USD for totalTokens, looking up per-provider
// and per-model prices before falling back to global defaults.
func (e *CostEstimator) Estimate(ctx context.Context, provider, model string, totalTokens int) float64 {
	if totalTokens <= 0 {
		return 0
	}

	price := e.pricePer1k(ctx, provider, model)

	return float64(totalTokens) * price / 1000.0
}

// pricePer1k resolves the USD cost per 1,000 tokens for a provider/model.
// Resolution order (most specific wins):
//  1. ai.provider.{provider}.{model}.cost_per_1k_tokens_usd (SQL/legacy flat key)
//  2. ai.provider_cost_overrides["provider.model"] (Control Panel JSON map)
//  3. ai.provider.{provider}.cost_per_1k_tokens_usd (SQL/legacy flat key)
//  4. ai.provider_cost_overrides["provider"] (Control Panel JSON map)
//  5. ai.cost_per_1k_tokens_usd
//  6. agent.cost_per_1k_tokens (legacy fallback, kept for backward compatibility)
//  7. defaultCostPer1kTokensUSD
func (e *CostEstimator) pricePer1k(ctx context.Context, provider, model string) float64 {
	if e.settings == nil {
		return defaultCostPer1kTokensUSD
	}

	overrides := e.loadProviderCostOverrides(ctx)

	if model != "" && provider != "" {
		key := fmt.Sprintf("ai.provider.%s.%s.cost_per_1k_tokens_usd", provider, model)

		v := e.settings.GetFloatOr(ctx, key, -1)
		if v >= 0 {
			return v
		}

		if v, ok := overrides[provider+"."+model]; ok && v >= 0 {
			return v
		}
	}

	if provider != "" {
		key := fmt.Sprintf("ai.provider.%s.cost_per_1k_tokens_usd", provider)

		v := e.settings.GetFloatOr(ctx, key, -1)
		if v >= 0 {
			return v
		}

		if v, ok := overrides[provider]; ok && v >= 0 {
			return v
		}
	}

	// Global AI cost default.
	v := e.settings.GetFloatOr(ctx, "ai.cost_per_1k_tokens_usd", -1)
	if v >= 0 {
		return v
	}

	// Legacy agent setting for backward compatibility.
	return e.settings.GetFloatOr(ctx, "agent.cost_per_1k_tokens", defaultCostPer1kTokensUSD)
}

// loadProviderCostOverrides parses the ai.provider_cost_overrides JSON map.
// Keys are "provider" or "provider.model"; values are USD per 1,000 tokens.
// The map is cached on the CostEstimator for the lifetime of the estimate call
// (the caller holds a context, so the same request does not parse it twice).
func (e *CostEstimator) loadProviderCostOverrides(ctx context.Context) map[string]float64 {
	raw := e.settings.GetStringOr(ctx, "ai.provider_cost_overrides", "{}")
	if raw == "" {
		raw = "{}"
	}

	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		slog.Warn("ai: failed to parse ai.provider_cost_overrides", "error", err)
		return nil
	}

	overrides := make(map[string]float64, len(out))

	for k, v := range out {
		switch n := v.(type) {
		case float64:
			overrides[k] = n
		case string:
			f, err := strconv.ParseFloat(n, 64)
			if err == nil {
				overrides[k] = f
			}
		}
	}

	return overrides
}

// defaultCostPerImageUSD is the fallback per-image generation price when
// neither ai.image_pricing_overrides nor ai.image_generation.cost_per_image_usd
// is configured — deliberately mid-range for current image models so cost
// monitoring is neither blind nor alarmist (spec 2026-12-31 §6.2).
const defaultCostPerImageUSD = 0.05

// EstimateImageCost returns the USD cost for count images generated at the
// given size/quality. Token pricing does not apply to image generation —
// providers price per image — so cost_usd in the usage row is populated
// from this lookup instead and the token columns stay zero.
//
// Resolution order (most specific wins):
//  1. ai.image_pricing_overrides["provider.model"]["size.quality"]
//  2. ai.image_pricing_overrides["provider.model"]["default"]
//  3. ai.image_generation.cost_per_image_usd
//  4. defaultCostPerImageUSD
func (e *CostEstimator) EstimateImageCost(ctx context.Context, provider, model, size, quality string, count int) float64 {
	if count <= 0 {
		return 0
	}

	return float64(count) * e.pricePerImage(ctx, provider, model, size, quality)
}

func (e *CostEstimator) pricePerImage(ctx context.Context, provider, model, size, quality string) float64 {
	if e.settings == nil {
		return defaultCostPerImageUSD
	}

	if v, ok := e.imagePricingOverride(ctx, provider, model, size, quality); ok {
		return v
	}

	return e.settings.GetFloatOr(ctx, "ai.image_generation.cost_per_image_usd", defaultCostPerImageUSD)
}

// imagePricingOverride resolves the most specific configured per-image
// price for the provider/model at size/quality — the exact size.quality
// key first, then the model's default entry.
func (e *CostEstimator) imagePricingOverride(ctx context.Context, provider, model, size, quality string) (float64, bool) {
	if provider == "" || model == "" {
		return 0, false
	}

	table, ok := e.loadImagePricingOverrides(ctx)[provider+"."+model]
	if !ok {
		return 0, false
	}

	if size != "" && quality != "" {
		if v, ok := table[size+"."+quality]; ok && v >= 0 {
			return v, true
		}
	}

	if v, ok := table["default"]; ok && v >= 0 {
		return v, true
	}

	return 0, false
}

// loadImagePricingOverrides parses the ai.image_pricing_overrides JSON map:
// keys are "provider.model", values objects mapping "size.quality" or
// "default" to USD per image.
func (e *CostEstimator) loadImagePricingOverrides(ctx context.Context) map[string]map[string]float64 {
	raw := e.settings.GetStringOr(ctx, "ai.image_pricing_overrides", "{}")
	if raw == "" {
		raw = "{}"
	}

	var out map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		slog.Warn("ai: failed to parse ai.image_pricing_overrides", "error", err)
		return nil
	}

	pricing := make(map[string]map[string]float64, len(out))

	for key, table := range out {
		entry := make(map[string]float64, len(table))

		for sub, v := range table {
			switch n := v.(type) {
			case float64:
				entry[sub] = n
			case string:
				f, err := strconv.ParseFloat(n, 64)
				if err == nil {
					entry[sub] = f
				}
			}
		}

		pricing[key] = entry
	}

	return pricing
}
