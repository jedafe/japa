package resolver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/attestationguide"
	"github.com/jedafe/japa/internal/customfields"
	"github.com/jedafe/japa/internal/db/gen"
)

// attestationGuideResolver resolves attestation pathways for wiki field ops
// and JCE comparisons (§97 four-surface integration). The resolver projects
// the interactive tool item; editorial guide content remains a separate
// contents projection linked through attestation_pathways.guide_content_id.
type attestationGuideResolver struct {
	svc     *attestationguide.Service
	queries *gen.Queries // optional: enables batched custom_field_values merge
}

// NewAttestationGuideResolver creates a resolver for attestation pathways.
// Pass WithQueries so Search can hydrate CFV without per-row reads.
func NewAttestationGuideResolver(svc *attestationguide.Service, opts ...Option) Resolver {
	o := newResolverOptions(opts...)
	return &attestationGuideResolver{svc: svc, queries: o.queries}
}

func (r *attestationGuideResolver) Resolve(ctx context.Context, ref map[string]any) (ResolvedItem, bool, error) {
	idStr, ok := ref["id"].(string)
	if !ok || idStr == "" {
		return ResolvedItem{}, false, errors.New("attestation_guide item_ref missing id")
	}

	id, err := ParseUUID(idStr)
	if err != nil {
		return ResolvedItem{}, false, err
	}

	pathway, err := r.svc.GetByID(ctx, id)
	if err != nil {
		if IsNotFound(err) {
			return ResolvedItem{}, false, nil
		}
		return ResolvedItem{}, false, fmt.Errorf("fetching attestation pathway by id: %w", err)
	}

	// GetByID is the public effective projection — pathway_steps already has
	// the CFV overlay — so no second CFV read is needed here.
	return attestationPathwayToResolvedItem(pathway, nil), true, nil
}

func (r *attestationGuideResolver) Search(ctx context.Context, query string, filters map[string]any, limit, offset int32) ([]ResolvedItem, error) {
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
	active := true
	destSpaceID := parseUUIDFilter(filters, "country_id")
	if !destSpaceID.Valid {
		destSpaceID = parseUUIDFilter(filters, "dest_space_id")
	}
	documentType, _ := filters["document_type"].(string)

	pathways, _, err := r.svc.AdminList(ctx, destSpaceID, "published", documentType, &active, query, "updated_at", "desc", page, limit)
	if err != nil {
		return nil, fmt.Errorf("searching attestation pathways: %w", err)
	}

	var cfvByID map[pgtype.UUID]map[string]any
	if r.queries != nil && len(pathways) > 0 {
		ids := make([]pgtype.UUID, 0, len(pathways))
		for _, p := range pathways {
			if id, perr := ParseUUID(p.ID); perr == nil {
				ids = append(ids, id)
			}
		}
		cfvByID = customfields.EntityFieldValuesForEntities(ctx, r.queries, "attestation_guide", ids)
	}

	out := make([]ResolvedItem, 0, len(pathways))
	for _, p := range pathways {
		var cfv map[string]any
		if id, perr := ParseUUID(p.ID); perr == nil {
			cfv = cfvByID[id]
		}
		out = append(out, attestationPathwayToResolvedItem(p, cfv))
	}

	return out, nil
}

func attestationPathwayToResolvedItem(p attestationguide.PathwayDTO, cfv map[string]any) ResolvedItem {
	doc := strings.ReplaceAll(p.DocumentType, "_", " ")
	title := "Attestation pathway"
	if doc != "" {
		title = strings.ToUpper(doc[:1]) + doc[1:]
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
		"document_type":        p.DocumentType,
		"issuing_space_id":     p.IssuingSpaceID,
		"destination_space_id": p.DestinationSpaceID,
		"apostille_required":   p.ApostilleRequired,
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

	description := "Document attestation pathway"
	if p.CommunityLastVerified != "" {
		description += " — community verified " + p.CommunityLastVerified
	}

	return ResolvedItem{
		Type:        "attestation_guide",
		ID:          p.ID,
		Title:       title,
		Description: description,
		Metadata:    meta,
	}
}
