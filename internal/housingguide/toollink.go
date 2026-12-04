package housingguide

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

// GuideToolLinks implements toollink.Binder for guide_category
// 'accommodation' — the read-time reverse of OnGuidePublished.
// Housing is the wiki-fit tool (tool-surface-fit-matrix.md): its
// community dimension is neighborhood rent data, which is not keyed to
// the editorial schema, so links carry no field_values projection —
// only the deep/landing href. Resolution precedence per the binding
// convention: canonical guide_id link, explicit field_values.guide_id
// mirror, natural key (destination × city × accommodation_type), then
// the pre-filled landing. Only published+active guides ever resolve.
func (s *Service) GuideToolLinks(ctx context.Context, contentID pgtype.UUID, guideCategory string, fieldValues []byte) ([]toollink.Link, error) {
	if guideCategory != "accommodation" {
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

	destGeo := strings.ToUpper(str("destination_country"))
	accomType := strings.ToLower(str("accommodation_type"))
	cityName := str("city")

	var resolvedID string

	// 1. Canonical reverse link.
	if id, err := s.store.PublishedGuideIDForContent(ctx, contentID); err == nil {
		if _, gErr := s.GetByID(ctx, id); gErr == nil {
			resolvedID = id.String()
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	// 2. Explicit mirror in the editorial field values.
	if resolvedID == "" {
		if gid := str("guide_id"); gid != "" {
			var id pgtype.UUID
			if err := id.Scan(gid); err == nil {
				if _, gErr := s.GetByID(ctx, id); gErr == nil {
					resolvedID = id.String()
				}
			}
		}
	}

	var destSpaceID pgtype.UUID
	destResolved := false
	if destGeo != "" {
		if id, err := s.store.SpaceIDByCountryGeoCode(ctx, destGeo); err == nil {
			destSpaceID, destResolved = id, true
		}
	}

	// 3. Natural key — destination + accommodation_type scoped list,
	// pinned to exactly one city-name match (the editorial city is a
	// free-text name, not a space id).
	if resolvedID == "" && destResolved {
		typeFilter := ""
		if validAccommodationType(accomType) {
			typeFilter = accomType
		}
		items, _, lErr := s.List(ctx, destSpaceID, pgtype.UUID{}, typeFilter, 1, 50)
		if lErr == nil {
			var matches []GuideDTO
			for _, item := range items {
				if strings.EqualFold(strings.TrimSpace(item.CitySpaceName), cityName) {
					matches = append(matches, item)
				}
			}
			if len(matches) == 1 {
				resolvedID = matches[0].ID
			}
		}
	}

	if resolvedID != "" {
		return []toollink.Link{{
			Tool:       "housing_guide",
			EntityType: "housing_guide",
			EntityID:   resolvedID,
			ToolPath:   "/tools/housing-guide/" + resolvedID,
		}}, nil
	}

	// 4. Filtered landing.
	q := url.Values{}
	if destResolved {
		q.Set("dest", destSpaceID.String())
	}
	if validAccommodationType(accomType) {
		q.Set("type", accomType)
	}
	toolPath := "/tools/housing-guide"
	if encoded := q.Encode(); encoded != "" {
		toolPath += "?" + encoded
	}
	return []toollink.Link{{
		Tool:       "housing_guide",
		EntityType: "housing_guide",
		ToolPath:   toolPath,
	}}, nil
}
