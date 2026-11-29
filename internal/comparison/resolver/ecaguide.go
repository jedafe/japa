package resolver

import (
	"context"
	"errors"
	"fmt"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/ecaguide"
)

// ecaGuideResolver resolves ECA guides for JCE comparisons (§109 surface
// integration — provider choice is a real user decision). The resolver
// projects the interactive tool item; editorial guide content remains a
// separate contents projection linked through eca_guides.guide_id.
type ecaGuideResolver struct {
	svc     *ecaguide.Service
	queries *gen.Queries // optional: enables batched custom_field_values merge
}

// NewECAGuideResolver creates a resolver for ECA guides. Pass WithQueries so
// Search can hydrate CFV without per-row reads.
func NewECAGuideResolver(svc *ecaguide.Service, opts ...Option) Resolver {
	o := newResolverOptions(opts...)
	return &ecaGuideResolver{svc: svc, queries: o.queries}
}

func (r *ecaGuideResolver) Resolve(ctx context.Context, ref map[string]any) (ResolvedItem, bool, error) {
	idStr, ok := ref["id"].(string)
	if !ok || idStr == "" {
		return ResolvedItem{}, false, errors.New("eca_guide item_ref missing id")
	}

	id, err := ParseUUID(idStr)
	if err != nil {
		return ResolvedItem{}, false, err
	}

	detail, err := r.svc.GetGuide(ctx, id)
	if err != nil {
		if IsNotFound(err) {
			return ResolvedItem{}, false, nil
		}
		return ResolvedItem{}, false, fmt.Errorf("fetching eca guide by id: %w", err)
	}

	// GetGuide is the public effective projection — pathway_steps already has
	// the CFV overlay — so no second CFV read is needed here.
	return ecaGuideToResolvedItem(detail.Guide, nil), true, nil
}

func (r *ecaGuideResolver) Search(ctx context.Context, query string, filters map[string]any, limit, offset int32) ([]ResolvedItem, error) {
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}

	destSpaceID := parseUUIDFilter(filters, "country_id")
	if !destSpaceID.Valid {
		destSpaceID = parseUUIDFilter(filters, "dest_space_id")
	}
	purpose, _ := filters["purpose"].(string)
	provider, _ := filters["provider"].(string)

	guides, err := r.svc.ListGuides(ctx, destSpaceID, purpose, provider)
	if err != nil {
		return nil, fmt.Errorf("searching eca guides: %w", err)
	}

	// The service DTOs already carry the merged CFV projection — overlaying a
	// second read of the same source would only duplicate the query.
	out := make([]ResolvedItem, 0, len(guides))
	for _, g := range guides {
		item := ecaGuideToResolvedItem(g, nil)
		if resolvedMatchesQuery(item, query) {
			out = append(out, item)
		}
	}

	return paginateResolved(out, limit, offset), nil
}

func ecaGuideToResolvedItem(g ecaguide.GuideDTO, cfv map[string]any) ResolvedItem {
	title := g.ProviderName
	if title == "" {
		title = "ECA guide"
	}
	if g.Purpose != "" {
		title += " — " + g.Purpose
	}
	if g.DestinationSpaceName != "" {
		title += " — " + g.DestinationSpaceName
	}

	fields := ecaguide.Projection(g)
	// The projection starts with schema-keyed typed scalars; CFV overlays them
	// last so community/propagated values win on both single-item and search paths.
	for k, v := range cfv {
		fields[k] = v
	}

	meta := map[string]any{
		"provider_id":          g.ProviderID,
		"provider_slug":        g.ProviderSlug,
		"purpose":              g.Purpose,
		"destination_space_id": g.DestinationSpaceID,
		"status":               g.Status,
	}
	if len(fields) > 0 {
		meta["field_values"] = fields
	}
	if g.DestinationSpaceID != "" {
		meta["geo_space_id"] = g.DestinationSpaceID
	}
	if g.FeeEstimate != "" {
		meta["fee_estimate"] = g.FeeEstimate
	}
	if g.Currency != "" {
		meta["currency"] = g.Currency
	}
	if g.TimelineEstimate != "" {
		meta["timeline_estimate"] = g.TimelineEstimate
	}
	// Top-level convenience metadata reflects the same effective scalar values
	// as field_values; CFV/propagated corrections must not split the read model.
	for _, key := range []string{"fee_estimate", "currency", "timeline_estimate"} {
		if v, ok := fields[key].(string); ok && v != "" {
			meta[key] = v
		}
	}

	description := "Educational credential assessment pathway"
	if g.TimelineEstimate != "" {
		description += " — " + g.TimelineEstimate
	}

	return ResolvedItem{
		Type:        "eca_guide",
		ID:          g.ID,
		Title:       title,
		Description: description,
		Metadata:    meta,
	}
}
