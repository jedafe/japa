package attestationguide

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

// attestationIdentityKeys are the editorial field keys that stay
// editorially authoritative when the entity's effective values overlay
// them (conventions/guide-tool-binding.md) — the natural-key corridor
// fields plus the legacy link mirror.
var attestationIdentityKeys = []string{"document_type", "issuing_country", "destination_country", "pathway_id"}

// GuideToolLinks implements toollink.Binder for guide_category
// 'attestation' — the read-time reverse of OnGuidePublished. Resolution
// precedence per the binding convention: canonical guide_content_id link,
// explicit field_values.pathway_id mirror, unambiguous natural key
// (unique index makes ambiguity impossible), then the corridor-filtered
// landing. Only published+active pathways ever resolve.
func (s *Service) GuideToolLinks(ctx context.Context, contentID pgtype.UUID, guideCategory string, fieldValues []byte) ([]toollink.Link, error) {
	if guideCategory != "attestation" {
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

	docType := str("document_type")
	issGeo := strings.ToUpper(str("issuing_country"))
	destGeo := strings.ToUpper(str("destination_country"))

	var dto PathwayDTO
	resolved := false

	// 1. Canonical reverse link.
	if id, err := s.store.PublishedPathwayIDForContent(ctx, contentID); err == nil {
		if d, gErr := s.GetByID(ctx, id); gErr == nil {
			dto, resolved = d, true
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	// 2. Explicit mirror in the editorial field values.
	if !resolved {
		if pid := str("pathway_id"); pid != "" {
			var id pgtype.UUID
			if err := id.Scan(pid); err == nil {
				if d, gErr := s.GetByID(ctx, id); gErr == nil {
					dto, resolved = d, true
				}
			}
		}
	}

	// 3. Natural key — document_type × issuing × destination is unique,
	// so a match is never ambiguous. GetByID enforces published+active.
	if !resolved && isValidDocumentType(docType) && issGeo != "" && destGeo != "" {
		issID, issErr := s.store.SpaceIDByCountryGeoCode(ctx, issGeo)
		destID, destErr := s.store.SpaceIDByCountryGeoCode(ctx, destGeo)
		if issErr == nil && destErr == nil {
			if id, cErr := s.store.PathwayIDForCombination(ctx, docType, issID, destID); cErr == nil {
				if d, gErr := s.GetByID(ctx, id); gErr == nil {
					dto, resolved = d, true
				}
			}
		}
	}

	if resolved {
		return []toollink.Link{{
			Tool:         "attestation_guide",
			EntityType:   "attestation_guide",
			EntityID:     dto.ID,
			ToolPath:     "/tools/attestation-guide/" + dto.ID,
			FieldValues:  attestationProjection(dto),
			IdentityKeys: attestationIdentityKeys,
		}}, nil
	}

	// 4. Filtered landing — pre-fill whatever the editorial fields support.
	q := url.Values{}
	if destGeo != "" {
		q.Set("dest_geo", destGeo)
	}
	if issGeo != "" {
		q.Set("issuing_geo", issGeo)
	}
	if isValidDocumentType(docType) {
		q.Set("doc_type", docType)
	}
	toolPath := "/tools/attestation-guide"
	if encoded := q.Encode(); encoded != "" {
		toolPath += "?" + encoded
	}
	return []toollink.Link{{
		Tool:       "attestation_guide",
		EntityType: "attestation_guide",
		ToolPath:   toolPath,
	}}, nil
}

// attestationProjection translates the public pathway DTO into the
// editorial-schema overlay. dto.FieldValues is already the effective
// CFV-overlaid schema-keyed value set and dto.PathwaySteps the effective
// steps (mergePathwayCFV) — the binder adds the typed scalars the
// editorial details card renders under schema keys.
func attestationProjection(dto PathwayDTO) map[string]any {
	out := make(map[string]any, len(dto.FieldValues)+3)
	for k, v := range dto.FieldValues {
		out[k] = v
	}
	if len(dto.PathwaySteps) > 0 && json.Valid(dto.PathwaySteps) {
		out["pathway_steps"] = dto.PathwaySteps
	}
	out["apostille_required"] = dto.ApostilleRequired
	if dto.CommunityLastVerified != "" {
		out["last_verified"] = dto.CommunityLastVerified
	}
	return out
}
