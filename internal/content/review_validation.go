package content

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
)

// validateReviewFieldValues enforces the §14 review structured contract:
// a live product/type pair, a 1–5 rating, and at least one provider that is
// actually linked to that product. Drafts are validated too so malformed rows
// never become immortal autosave state.
func validateReviewFieldValues(ctx context.Context, q *gen.Queries, raw json.RawMessage) error {
	var fv map[string]any
	if len(raw) == 0 || json.Unmarshal(raw, &fv) != nil {
		return fmt.Errorf("invalid_review_fields")
	}
	slug, _ := fv["product_slug"].(string)
	slug = strings.TrimSpace(slug)
	typeSlug, _ := fv["product_type_slug"].(string)
	if slug == "" || strings.TrimSpace(typeSlug) == "" {
		return fmt.Errorf("invalid_review_product")
	}
	rating, ok := fv["rating"].(float64)
	if !ok || rating != float64(int(rating)) || rating < 1 || rating > 5 {
		return fmt.Errorf("invalid_review_rating")
	}
	providers, ok := fv["providers"].([]any)
	if !ok || len(providers) == 0 {
		return fmt.Errorf("invalid_review_providers")
	}
	seen := map[string]bool{}
	for _, item := range providers {
		obj, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("invalid_review_providers")
		}
		pidText, _ := obj["provider_id"].(string)
		var providerID pgtype.UUID
		if providerID.Scan(pidText) != nil || seen[pidText] {
			return fmt.Errorf("invalid_review_providers")
		}
		seen[pidText] = true
		target, err := q.GetProductProviderClickTarget(ctx, gen.GetProductProviderClickTargetParams{Slug: slug, ProviderID: providerID})
		if err != nil || target.ProductTypeSlug != strings.TrimSpace(typeSlug) {
			return fmt.Errorf("invalid_review_providers")
		}
	}
	return nil
}
