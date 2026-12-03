package content

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/worker"
)

func reviewFieldCompleteness(fv map[string]any) (productIDText, typeSlug string, rating float64, providers []any, complete bool) {
	productIDText, _ = fv["product_id"].(string)
	productIDText = strings.TrimSpace(productIDText)
	typeSlug, _ = fv["product_type_slug"].(string)
	typeSlug = strings.TrimSpace(typeSlug)
	rating, _ = fv["rating"].(float64)
	providers, _ = fv["providers"].([]any)
	complete = productIDText != "" && rating != 0 && len(providers) > 0
	return productIDText, typeSlug, rating, providers, complete
}

func reviewStatusRequiresComplete(status string) bool {
	return status == StatusPublished || status == StatusScheduled
}

func reviewProductID(raw json.RawMessage) pgtype.UUID {
	var fv map[string]any
	var id pgtype.UUID
	if len(raw) == 0 || json.Unmarshal(raw, &fv) != nil {
		return id
	}
	text, _ := fv["product_id"].(string)
	_ = id.Scan(strings.TrimSpace(text))
	return id
}

// hydrateReviewFieldValues projects the current product slug/type onto a
// review detail read. product_id is authoritative; the denormalized keys are
// render aids and can otherwise go stale after a product rename or be absent
// on an agent/API-created draft.
func hydrateReviewFieldValues(ctx context.Context, q *gen.Queries, raw json.RawMessage) json.RawMessage {
	var fv map[string]any
	if len(raw) == 0 || json.Unmarshal(raw, &fv) != nil || fv == nil {
		return raw
	}
	productID := reviewProductID(raw)
	if !productID.Valid {
		return raw
	}
	product, err := q.GetProductByID(ctx, productID)
	if err != nil {
		return raw
	}
	fv["product_slug"] = product.Slug
	fv["product_type_slug"] = product.TypeSlug
	out, err := json.Marshal(fv)
	if err != nil {
		return raw
	}
	return out
}

// syncProductReviewStats enqueues the §14 rollup after a committed review
// lifecycle write. Async execution lets a transient DB failure retry without
// rolling back the already-committed content mutation.
func syncProductReviewStats(ctx context.Context, raw json.RawMessage) {
	worker.EnqueueProductReviewStats(ctx, reviewProductID(raw))
}

// validateReviewFieldValues enforces the §14 review structured contract once
// the structured fields are complete, and always on publish/schedule. Drafts
// may be incomplete because the composer autosaves while the author is still
// choosing the product/rating/providers; they may not go live incomplete.
func validateReviewFieldValues(ctx context.Context, q *gen.Queries, raw json.RawMessage, requireComplete bool) error {
	var fv map[string]any
	if len(raw) == 0 {
		if requireComplete {
			return fmt.Errorf("invalid_review_fields")
		}
		return nil
	}
	if json.Unmarshal(raw, &fv) != nil || fv == nil {
		return fmt.Errorf("invalid_review_fields")
	}
	productIDText, typeSlug, rating, providers, complete := reviewFieldCompleteness(fv)
	if !complete && !requireComplete {
		return nil
	}
	var productID pgtype.UUID
	if productID.Scan(productIDText) != nil {
		return fmt.Errorf("invalid_review_product")
	}
	product, err := q.GetProductByID(ctx, productID)
	if err != nil || (typeSlug != "" && product.TypeSlug != typeSlug) {
		return fmt.Errorf("invalid_review_product")
	}
	if rating != float64(int(rating)) || rating < 1 || rating > 5 {
		return fmt.Errorf("invalid_review_rating")
	}
	if len(providers) == 0 {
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
		if _, err := q.GetProductProviderClickTarget(ctx, gen.GetProductProviderClickTargetParams{Slug: product.Slug, ProviderID: providerID}); err != nil {
			return fmt.Errorf("invalid_review_providers")
		}
	}
	return nil
}
