package resolver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/credentialchecker"
	"github.com/jedafe/japa/internal/customfields"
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

	page := offset/limit + 1
	destSpaceID := parseUUIDFilter(filters, "country_id")
	if !destSpaceID.Valid {
		destSpaceID = parseUUIDFilter(filters, "dest_space_id")
	}
	issuingSpaceID := parseUUIDFilter(filters, "issuing_space_id")
	professionID := parseUUIDFilter(filters, "profession_id")

	pathways, _, err := r.svc.ListPathways(ctx, destSpaceID, issuingSpaceID, professionID, page, limit)
	if err != nil {
		return nil, fmt.Errorf("searching credential pathways: %w", err)
	}

	var cfvByID map[pgtype.UUID]map[string]any
	if r.queries != nil && len(pathways) > 0 {
		ids := make([]pgtype.UUID, 0, len(pathways))
		for _, p := range pathways {
			if id, perr := ParseUUID(p.ID); perr == nil {
				ids = append(ids, id)
			}
		}
		cfvByID = customfields.EntityFieldValuesForEntities(ctx, r.queries, "credential_pathway", ids)
	}

	out := make([]ResolvedItem, 0, len(pathways))
	for _, p := range pathways {
		var cfv map[string]any
		if id, perr := ParseUUID(p.ID); perr == nil {
			cfv = cfvByID[id]
		}
		out = append(out, credentialPathwayToResolvedItem(p, cfv))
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

	fields := make(map[string]any, len(cfv)+len(p.FieldValues)+1)
	// Start with the tool row's field-shaped JSONB, overlay the service's
	// effective projection, then overlay the resolver's batched CFV read. This
	// keeps CFV winning on both the single-item and search paths.
	if len(p.PathwaySteps) > 0 {
		var steps any
		if err := json.Unmarshal(p.PathwaySteps, &steps); err == nil {
			fields["pathway_steps"] = steps
		}
	}
	for k, v := range p.FieldValues {
		fields[k] = v
	}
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
