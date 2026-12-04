package ecaguide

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

// ecaIdentityKeys are the editorial field keys that stay editorially
// authoritative when the entity's effective values overlay them
// (conventions/guide-tool-binding.md) — the natural-key fields plus the
// legacy link mirror.
var ecaIdentityKeys = []string{"provider", "destination_country", "purpose", "guide_id"}

// GuideToolLinks implements toollink.Binder for guide_category 'eca' —
// the read-time reverse of OnGuidePublished. Resolution precedence per
// the binding convention: canonical guide_id link, explicit
// field_values.guide_id mirror, natural key (provider × destination ×
// purpose), then the pre-filled landing. Only published+active guides
// ever resolve.
func (s *Service) GuideToolLinks(ctx context.Context, contentID pgtype.UUID, guideCategory string, fieldValues []byte) ([]toollink.Link, error) {
	if guideCategory != "eca" {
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

	providerSlug := strings.ToLower(str("provider"))
	destGeo := strings.ToUpper(str("destination_country"))
	purpose := str("purpose")

	var dto GuideDTO
	resolved := false

	// 1. Canonical reverse link.
	if id, err := s.store.PublishedGuideIDForContent(ctx, contentID); err == nil {
		if detail, gErr := s.GetGuide(ctx, id); gErr == nil {
			dto, resolved = detail.Guide, true
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	// 2. Explicit mirror in the editorial field values.
	if !resolved {
		if gid := str("guide_id"); gid != "" {
			var id pgtype.UUID
			if err := id.Scan(gid); err == nil {
				if detail, gErr := s.GetGuide(ctx, id); gErr == nil {
					dto, resolved = detail.Guide, true
				}
			}
		}
	}

	// 3. Natural key — provider × destination × purpose.
	var destSpaceID pgtype.UUID
	destResolved := false
	if destGeo != "" {
		if id, err := s.store.SpaceIDByCountryGeoCode(ctx, destGeo); err == nil {
			destSpaceID, destResolved = id, true
		}
	}
	if !resolved && providerSlug != "" && destResolved && validPurpose(purpose) {
		providerID, pErr := s.store.ProviderIDBySlug(ctx, providerSlug)
		if pErr == nil {
			if id, cErr := s.store.GuideIDForCombination(ctx, destSpaceID, providerID, purpose); cErr == nil {
				if detail, gErr := s.GetGuide(ctx, id); gErr == nil {
					dto, resolved = detail.Guide, true
				}
			}
		}
	}

	if resolved {
		return []toollink.Link{{
			Tool:         "eca_guide",
			EntityType:   "eca_guide",
			EntityID:     dto.ID,
			ToolPath:     "/tools/eca-guide/" + dto.ID,
			FieldValues:  Projection(dto),
			IdentityKeys: ecaIdentityKeys,
		}}, nil
	}

	// 4. Filtered landing — the tool landing takes ?dest=<space id> while
	// editorial fields carry geo codes, so the resolved space id is used
	// when available.
	q := url.Values{}
	if destResolved {
		q.Set("dest", destSpaceID.String())
	}
	if providerSlug != "" {
		q.Set("provider", providerSlug)
	}
	if validPurpose(purpose) {
		q.Set("purpose", purpose)
	}
	toolPath := "/tools/eca-guide"
	if encoded := q.Encode(); encoded != "" {
		toolPath += "?" + encoded
	}
	return []toollink.Link{{
		Tool:       "eca_guide",
		EntityType: "eca_guide",
		ToolPath:   toolPath,
	}}, nil
}

// ecaProjection translates the public guide DTO into the editorial-schema
// overlay. dto.FieldValues is already the effective CFV-overlaid
// schema-keyed value set and dto.PathwaySteps the effective steps
// (mergeGuideCFV) — the binder adds the typed scalars the editorial
// details card renders under schema keys.
func Projection(dto GuideDTO) map[string]any {
	out := make(map[string]any, len(dto.FieldValues)+7)
	if len(dto.PathwaySteps) > 0 && json.Valid(dto.PathwaySteps) {
		out["pathway_steps"] = jsonValue(dto.PathwaySteps)
	}
	if dto.FeeEstimate != "" {
		out["fee_estimate"] = dto.FeeEstimate
	}
	if dto.Currency != "" {
		out["currency"] = dto.Currency
	}
	if dto.TimelineEstimate != "" {
		out["timeline_estimate"] = dto.TimelineEstimate
	}
	if len(dto.DocumentsRequired) > 0 && json.Valid(dto.DocumentsRequired) {
		out["documents_required"] = jsonValue(dto.DocumentsRequired)
	}
	if len(dto.AcceptedFor) > 0 && json.Valid(dto.AcceptedFor) {
		out["accepted_for"] = jsonValue(dto.AcceptedFor)
	}
	if dto.OfficialURL != "" {
		out["official_url"] = dto.OfficialURL
	}
	// CFV is the canonical field-shaped overlay. Copy it last so propagated
	// scalar mirrors and community-corrected values win over the typed base.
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
