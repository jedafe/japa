package resolver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jedafe/japa/internal/taxcalculator"
)

// taxGuideResolver resolves tax obligation guides for JCE comparisons (§100 —
// comparing tax obligations across destinations informs destination choice).
// Guides are admin-curated with mandatory disclosure provenance — there is no
// community/CFV overlay.
type taxGuideResolver struct {
	svc *taxcalculator.Service
}

// NewTaxGuideResolver creates a resolver for tax obligation guides.
func NewTaxGuideResolver(svc *taxcalculator.Service, opts ...Option) Resolver {
	return &taxGuideResolver{svc: svc}
}

func (r *taxGuideResolver) Resolve(ctx context.Context, ref map[string]any) (ResolvedItem, bool, error) {
	idStr, ok := ref["id"].(string)
	if !ok || idStr == "" {
		return ResolvedItem{}, false, errors.New("tax_guide item_ref missing id")
	}

	id, err := ParseUUID(idStr)
	if err != nil {
		return ResolvedItem{}, false, err
	}

	guide, err := r.svc.GetGuide(ctx, id)
	if err != nil {
		if IsNotFound(err) {
			return ResolvedItem{}, false, nil
		}
		return ResolvedItem{}, false, fmt.Errorf("fetching tax guide by id: %w", err)
	}

	return taxGuideToResolvedItem(guide), true, nil
}

func (r *taxGuideResolver) Search(ctx context.Context, query string, filters map[string]any, limit, offset int32) ([]ResolvedItem, error) {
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
	originSpaceID := parseUUIDFilter(filters, "issuing_space_id")
	if !originSpaceID.Valid {
		originSpaceID = parseUUIDFilter(filters, "origin_space_id")
	}
	employmentStatus, _ := filters["employment_status"].(string)

	var guides []taxcalculator.GuideDTO
	var err error
	if query != "" {
		// Public list pagination happens in SQL, so a query search must first
		// fetch the entire filtered corpus — not just the first capped page,
		// or matches ranked beyond it stay invisible — and then paginate the
		// matched subset in memory.
		guides, err = fetchAllPagesForQuery(func(page, limit int32) ([]taxcalculator.GuideDTO, int64, error) {
			return r.svc.List(ctx, destSpaceID, originSpaceID, employmentStatus, page, limit)
		})
	} else {
		guides, _, err = r.svc.List(ctx, destSpaceID, originSpaceID, employmentStatus, offset/limit+1, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("searching tax guides: %w", err)
	}

	out := make([]ResolvedItem, 0, len(guides))
	for _, g := range guides {
		item := taxGuideToResolvedItem(g)
		if resolvedMatchesQuery(item, query) {
			out = append(out, item)
		}
	}
	if query != "" {
		out = paginateResolved(out, limit, offset)
	}

	return out, nil
}

func taxGuideToResolvedItem(g taxcalculator.GuideDTO) ResolvedItem {
	title := "Tax obligations"
	if g.OriginSpaceName != "" || g.DestinationSpaceName != "" {
		title += " — " + g.OriginSpaceName + " → " + g.DestinationSpaceName
	}
	if g.EmploymentStatus != "" {
		title += " (" + g.EmploymentStatus + ")"
	}

	meta := map[string]any{
		"origin_space_id":      g.OriginSpaceID,
		"destination_space_id": g.DestinationSpaceID,
		"employment_status":    g.EmploymentStatus,
		"status":               g.Status,
	}
	if g.WorldwideIncomeTaxed != nil {
		meta["worldwide_income_taxed"] = *g.WorldwideIncomeTaxed
	}
	if g.DestinationSpaceID != "" {
		meta["geo_space_id"] = g.DestinationSpaceID
	}
	if g.ResidencyTrigger != "" {
		meta["residency_trigger"] = g.ResidencyTrigger
	}
	fields := make(map[string]any, 5)
	if g.ResidencyTrigger != "" {
		fields["residency_trigger"] = g.ResidencyTrigger
	}
	if g.WorldwideIncomeTaxed != nil {
		fields["worldwide_income_taxed"] = *g.WorldwideIncomeTaxed
	}
	if g.FirstYearObligations != "" {
		fields["first_year_obligations"] = g.FirstYearObligations
	}
	if len(g.ActionChecklist) > 0 {
		var v any
		if err := json.Unmarshal(g.ActionChecklist, &v); err == nil {
			fields["action_checklist"] = v
		}
	}
	if len(fields) > 0 {
		meta["field_values"] = fields
	}

	description := "International tax obligation guide"
	if g.ResidencyTrigger != "" {
		description += " — residency: " + g.ResidencyTrigger
	}

	return ResolvedItem{
		Type:        "tax_guide",
		ID:          g.ID,
		Title:       title,
		Description: description,
		Metadata:    meta,
	}
}
