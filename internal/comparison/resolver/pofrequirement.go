package resolver

import (
	"context"
	"errors"
	"fmt"

	"github.com/jedafe/japa/internal/pofcalculator"
)

// pofRequirementResolver resolves proof-of-funds requirements for JCE
// comparisons (§108 — comparing settlement-fund requirements across
// destinations is a real planning input). Requirements are admin-curated,
// authoritative figures with provenance — there is no community/CFV overlay.
type pofRequirementResolver struct {
	svc *pofcalculator.Service
}

// NewPOFRequirementResolver creates a resolver for POF requirements.
func NewPOFRequirementResolver(svc *pofcalculator.Service, opts ...Option) Resolver {
	return &pofRequirementResolver{svc: svc}
}

func (r *pofRequirementResolver) Resolve(ctx context.Context, ref map[string]any) (ResolvedItem, bool, error) {
	idStr, ok := ref["id"].(string)
	if !ok || idStr == "" {
		return ResolvedItem{}, false, errors.New("pof_requirement item_ref missing id")
	}

	id, err := ParseUUID(idStr)
	if err != nil {
		return ResolvedItem{}, false, err
	}

	req, err := r.svc.GetRequirement(ctx, id)
	if err != nil {
		if IsNotFound(err) {
			return ResolvedItem{}, false, nil
		}
		return ResolvedItem{}, false, fmt.Errorf("fetching pof requirement by id: %w", err)
	}

	return pofRequirementToResolvedItem(req), true, nil
}

func (r *pofRequirementResolver) Search(ctx context.Context, query string, filters map[string]any, limit, offset int32) ([]ResolvedItem, error) {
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
	visaType, _ := filters["visa_type"].(string)

	reqs, err := r.svc.ListRequirements(ctx, destSpaceID, visaType)
	if err != nil {
		return nil, fmt.Errorf("searching pof requirements: %w", err)
	}

	out := make([]ResolvedItem, 0, len(reqs))
	for _, req := range reqs {
		out = append(out, pofRequirementToResolvedItem(req))
	}

	if offset > 0 && int(offset) < len(out) {
		out = out[offset:]
	}
	if int(limit) < len(out) {
		out = out[:limit]
	}

	return out, nil
}

func pofRequirementToResolvedItem(req pofcalculator.RequirementDTO) ResolvedItem {
	title := "Proof of funds"
	if req.ProgramLabel != "" {
		title = req.ProgramLabel
	} else if req.VisaType != "" {
		title += " — " + req.VisaType
	}
	if req.DestinationSpaceName != "" {
		title += " — " + req.DestinationSpaceName
	}

	meta := map[string]any{
		"destination_space_id": req.DestinationSpaceID,
		"visa_type":            req.VisaType,
		"currency":             req.Currency,
		"funds_must_be_liquid": req.FundsMustBeLiquid,
		"effective_date":       req.EffectiveDate,
		"status":               req.Status,
	}
	if req.DestinationSpaceID != "" {
		meta["geo_space_id"] = req.DestinationSpaceID
	}
	if req.DestinationSpaceCode != "" {
		meta["country"] = req.DestinationSpaceCode
	}

	description := "Settlement funds requirement"
	if req.EffectiveDate != "" {
		description += " — effective " + req.EffectiveDate
	}

	return ResolvedItem{
		Type:        "pof_requirement",
		ID:          req.ID,
		Title:       title,
		Description: description,
		Metadata:    meta,
	}
}
