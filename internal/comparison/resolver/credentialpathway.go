package resolver

import (
	"context"
	"errors"
	"fmt"

	"github.com/jedafe/japa/internal/credentialchecker"
	"github.com/jedafe/japa/internal/db/gen"
)

// credentialPathwayResolver resolves credential pathways for JCE comparisons
// (§94 surface integration — the recognition-difficulty comparison across
// destinations is a real destination-choice input). The resolver projects the
// interactive tool item; editorial guide content remains a separate contents
// projection linked through credential_pathways.guide_id.
type credentialPathwayResolver struct {
	svc     *credentialchecker.Service
	queries *gen.Queries // optional: enables batched custom_field_values merge
}

// NewCredentialPathwayResolver creates a resolver for credential pathways.
// Pass WithQueries so Search can hydrate CFV without per-row reads.
func NewCredentialPathwayResolver(svc *credentialchecker.Service, opts ...Option) Resolver {
	o := newResolverOptions(opts...)
	return &credentialPathwayResolver{svc: svc, queries: o.queries}
}

func (r *credentialPathwayResolver) Resolve(ctx context.Context, ref map[string]any) (ResolvedItem, bool, error) {
	idStr, ok := ref["id"].(string)
	if !ok || idStr == "" {
		return ResolvedItem{}, false, errors.New("credential_pathway item_ref missing id")
	}

	id, err := ParseUUID(idStr)
	if err != nil {
		return ResolvedItem{}, false, err
	}

	detail, err := r.svc.GetPathway(ctx, id)
	if err != nil {
		if IsNotFound(err) {
			return ResolvedItem{}, false, nil
		}
		return ResolvedItem{}, false, fmt.Errorf("fetching credential pathway by id: %w", err)
	}

	// GetPathway is the public effective projection — pathway_steps already
	// has the CFV overlay — so no second CFV read is needed here.
	return credentialPathwayToResolvedItem(detail.Pathway, nil), true, nil
}

func (r *credentialPathwayResolver) Search(ctx context.Context, query string, filters map[string]any, limit, offset int32) ([]ResolvedItem, error) {
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}
	if offset < 0 {
		offset = 0
	}

	destSpaceID := parseUUIDFilter(filters, "country_id")
	if !destSpaceID.Valid {
		destSpaceID = parseUUIDFilter(filters, "dest_space_id")
	}
	issuingSpaceID := parseUUIDFilter(filters, "issuing_space_id")
	professionID := parseUUIDFilter(filters, "profession_id")

	var pathways []credentialchecker.PathwayDTO
	var err error
	if query != "" {
		// Public list pagination happens in SQL, so a query search must first
		// fetch the entire filtered corpus — not just the first capped page,
		// or matches ranked beyond it stay invisible — and then paginate the
		// matched subset in memory.
		pathways, err = fetchAllPagesForQuery(func(page, limit int32) ([]credentialchecker.PathwayDTO, int64, error) {
			return r.svc.ListPathways(ctx, destSpaceID, issuingSpaceID, professionID, page, limit)
		})
	} else {
		pathways, _, err = r.svc.ListPathways(ctx, destSpaceID, issuingSpaceID, professionID, offset/limit+1, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("searching credential pathways: %w", err)
	}

	// The service DTOs already carry the merged CFV projection via
	// mergePathwayCFV on both Get and List paths — a second batched read
	// re-derives identical values from the same source, doubling the query
	// cost of every comparison search (ECA resolver precedent).
	out := make([]ResolvedItem, 0, len(pathways))
	for _, p := range pathways {
		item := credentialPathwayToResolvedItem(p, nil)
		if resolvedMatchesQuery(item, query) {
			out = append(out, item)
		}
	}
	if query != "" {
		out = paginateResolved(out, limit, offset)
	}

	return out, nil
}

func credentialPathwayToResolvedItem(p credentialchecker.PathwayDTO, cfv map[string]any) ResolvedItem {
	title := p.ProfessionName
	if title == "" {
		title = "Credential recognition pathway"
	}
	if p.IssuingSpaceName != "" || p.DestinationSpaceName != "" {
		title += " — " + p.IssuingSpaceName + " → " + p.DestinationSpaceName
	}

	fields := credentialchecker.Projection(p)
	// The projection starts with schema-keyed typed scalars; CFV overlays them
	// last so community/propagated values win on both single-item and search paths.
	for k, v := range cfv {
		fields[k] = v
	}

	meta := map[string]any{
		"profession_id":        p.ProfessionID,
		"profession_slug":      p.ProfessionSlug,
		"pathway_type":         p.PathwayType,
		"issuing_space_id":     p.IssuingSpaceID,
		"destination_space_id": p.DestinationSpaceID,
		"status":               p.Status,
	}
	if len(fields) > 0 {
		meta["field_values"] = fields
	}
	if p.DestinationSpaceID != "" {
		meta["geo_space_id"] = p.DestinationSpaceID
	}
	if p.DestinationSpaceCode != "" {
		meta["country"] = p.DestinationSpaceCode
	}
	if p.IssuingSpaceCode != "" {
		meta["issuing_country"] = p.IssuingSpaceCode
	}
	if p.DestinationSpaceCode != "" {
		meta["destination_country"] = p.DestinationSpaceCode
	}
	if p.TimelineEstimate != "" {
		meta["timeline_estimate"] = p.TimelineEstimate
	}
	if p.CostEstimateUSD != "" {
		meta["cost_estimate_usd"] = p.CostEstimateUSD
	}
	// Top-level convenience metadata reflects the same effective scalar values
	// as field_values; CFV/propagated corrections must not split the read model.
	if v, ok := fields["timeline_estimate"].(string); ok && v != "" {
		meta["timeline_estimate"] = v
	}
	if v, ok := fields["cost_estimate"].(string); ok && v != "" {
		meta["cost_estimate_usd"] = v
	}

	description := "Professional credential recognition pathway"
	if p.RegulatoryBody != "" {
		description += " — " + p.RegulatoryBody
	}

	return ResolvedItem{
		Type:        "credential_pathway",
		ID:          p.ID,
		Title:       title,
		Description: description,
		Metadata:    meta,
	}
}
