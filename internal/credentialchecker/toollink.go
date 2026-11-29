package credentialchecker

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/toollink"
)

// credentialIdentityKeys are the editorial field keys that stay
// editorially authoritative when the entity's effective values overlay
// them (conventions/guide-tool-binding.md) — the natural-key corridor
// fields plus the legacy link mirror.
var credentialIdentityKeys = []string{"profession", "issuing_country", "destination_country", "pathway_id"}

// GuideToolLinks implements toollink.Binder for guide_category
// 'credential' — the read-time reverse of OnGuidePublished. Resolution
// precedence per the binding convention: canonical guide_id link,
// explicit field_values.pathway_id mirror, natural key (profession ×
// issuing × destination), then the pre-filled landing. Only
// published+active pathways ever resolve.
func (s *Service) GuideToolLinks(ctx context.Context, contentID pgtype.UUID, guideCategory string, fieldValues []byte) ([]toollink.Link, error) {
	if guideCategory != "credential" {
		return nil, nil
	}
	if !s.Enabled(ctx) {
		return nil, nil
	}

	var fv map[string]any
	if len(fieldValues) > 0 {
		// A corrupt editorial field bag must not break the guide read —
		// degrade to the bare landing link.
		_ = json.Unmarshal(fieldValues, &fv)
	}
	str := func(key string) string {
		v, _ := fv[key].(string)
		return strings.TrimSpace(v)
	}

	profSlug := strings.ToLower(str("profession"))
	issGeo := strings.ToUpper(str("issuing_country"))
	destGeo := strings.ToUpper(str("destination_country"))

	var dto PathwayDTO
	resolved := false

	// 1. Canonical reverse link.
	if id, err := s.store.PublishedPathwayIDForContent(ctx, contentID); err == nil {
		if detail, gErr := s.GetPathway(ctx, id); gErr == nil {
			dto, resolved = detail.Pathway, true
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	// 2. Explicit mirror in the editorial field values.
	if !resolved {
		if pid := str("pathway_id"); pid != "" {
			var id pgtype.UUID
			if err := id.Scan(pid); err == nil {
				if detail, gErr := s.GetPathway(ctx, id); gErr == nil {
					dto, resolved = detail.Pathway, true
				}
			}
		}
	}

	// Resolve shared natural-key ingredients once — the landing pre-fill
	// uses them even when no entity resolves.
	var issID, destID, profID pgtype.UUID
	issResolved, destResolved, profResolved := false, false, false
	if issGeo != "" {
		if id, err := s.store.SpaceIDByCountryGeoCode(ctx, issGeo); err == nil {
			issID, issResolved = id, true
		}
	}
	if destGeo != "" {
		if id, err := s.store.SpaceIDByCountryGeoCode(ctx, destGeo); err == nil {
			destID, destResolved = id, true
		}
	}
	if profSlug != "" {
		if id, err := s.store.ProfessionIDBySlug(ctx, profSlug); err == nil {
			profID, profResolved = id, true
		}
	}

	// 3. Natural key — profession × issuing × destination.
	if !resolved && profResolved && issResolved && destResolved {
		if id, cErr := s.store.PathwayIDForCombination(ctx, profID, issID, destID); cErr == nil {
			if detail, gErr := s.GetPathway(ctx, id); gErr == nil {
				dto, resolved = detail.Pathway, true
			}
		}
	}

	if resolved {
		return []toollink.Link{{
			Tool:         "credential_checker",
			EntityType:   "credential_pathway",
			EntityID:     dto.ID,
			ToolPath:     "/tools/credential-checker/" + dto.ID,
			FieldValues:  Projection(dto),
			IdentityKeys: credentialIdentityKeys,
		}}, nil
	}

	// 4. Filtered landing — the tool landing takes space/profession ids
	// while editorial fields carry geo codes and the profession slug.
	q := url.Values{}
	if destResolved {
		q.Set("dest", destID.String())
	}
	if issResolved {
		q.Set("issuing", issID.String())
	}
	if profResolved {
		q.Set("profession", profID.String())
	}
	toolPath := "/tools/credential-checker"
	if encoded := q.Encode(); encoded != "" {
		toolPath += "?" + encoded
	}
	return []toollink.Link{{
		Tool:       "credential_checker",
		EntityType: "credential_pathway",
		ToolPath:   toolPath,
	}}, nil
}

// credentialProjection translates the public pathway DTO into the
// editorial-schema overlay. dto.FieldValues is already the effective
// CFV-overlaid schema-keyed value set and dto.PathwaySteps the effective
// steps (mergePathwayCFV) — the binder adds the typed scalars the
// editorial details card renders under schema keys.
func Projection(dto PathwayDTO) map[string]any {
	out := make(map[string]any, len(dto.FieldValues)+7)
	if len(dto.PathwaySteps) > 0 && json.Valid(dto.PathwaySteps) {
		out["pathway_steps"] = jsonValue(dto.PathwaySteps)
	}
	if dto.RegulatoryBody != "" {
		out["regulatory_body"] = dto.RegulatoryBody
	}
	if dto.PathwayType != "" {
		out["pathway_type"] = dto.PathwayType
	}
	if dto.TimelineEstimate != "" {
		out["timeline_estimate"] = dto.TimelineEstimate
	}
	if dto.CostEstimateUSD != "" {
		// cost_estimate is the shared editorial schema key; cost_estimate_usd is
		// merely the typed storage column name.
		out["cost_estimate"] = dto.CostEstimateUSD
	}
	if dto.OfficialApplicationURL != "" {
		out["official_application_url"] = dto.OfficialApplicationURL
	}
	// CFV is the canonical field-shaped overlay. Copy it last so propagated
	// scalar mirrors win over the typed base.
	for k, v := range dto.FieldValues {
		out[k] = v
	}
	return out
}

func jsonValue(raw json.RawMessage) any {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}
	return v
}
