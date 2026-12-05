package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jedafe/japa/internal/content/visibility"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/visitor"
)

// Ref: japaconnect-engineering/sections/80-destination-wiki.md
// (Destination Guide Library Blend)

// defaultWikiGuideCategoryMap is the shipped wiki-category→guide-category
// alias table (§80 Guide Relevance Matching). Exact-slug correspondence is
// implicit and additive; these aliases cover the taxonomy drift. Admins
// extend or replace per-key entries through the wiki.guide_category_map
// system setting (JSON object of slug → []slug), hot-reloadable via Control.
var defaultWikiGuideCategoryMap = map[string][]string{
	"housing":        {"accommodation"},
	"jobs":           {"work_career"},
	"settling_in":    {"relocation"},
	"transportation": {"travel_routes"},
	"education":      {"admission", "scholarship"},
	"universities":   {"admission", "scholarship"},
	"documents":      {"attestation", "eca"},
	"cost_of_living": {"banking", "culture_lifestyle"},
	"business":       {"work_career", "import_export"},
	"attractions":    {"culture_lifestyle", "travel_routes"},
	"health":         {"health_insurance"},
}

// coerceGuideCategoryList parses one wiki.guide_category_map value: either
// a JSON array of strings or a bare string (coerced to a one-element list).
// Entries with non-string array members are rejected as a whole — partial
// acceptance would make an admin typo silently half-apply.
func coerceGuideCategoryList(raw json.RawMessage) ([]string, bool) {
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		if strings.TrimSpace(single) == "" {
			return nil, false
		}
		return []string{single}, true
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		out := make([]string, 0, len(list))
		for _, v := range list {
			if strings.TrimSpace(v) == "" {
				return nil, false
			}
			out = append(out, v)
		}
		return out, true
	}
	return nil, false
}

// resolveGuideBoostCategories maps a wiki category slug to the guide
// categories that should rank first (§80). The exact slug always applies —
// a wiki category that exists verbatim as a guide category needs no
// configuration. Aliases come from the system setting merged over the
// shipped defaults per-key: an admin entry for a wiki category replaces its
// default entry; keys the setting omits keep the defaults. Unknown or
// unmapped slugs yield only the exact-slug candidate, which matches nothing
// when no such guide category exists — a no-op boost, never an error.
// ResolveGuideBoostCategories exposes resolveGuideBoostCategories for the
// wiki topics wiring (§80 Topics amendment).
func (s *Service) ResolveGuideBoostCategories(ctx context.Context, wikiCategory string) []string {
	return s.resolveGuideBoostCategories(ctx, wikiCategory)
}

func (s *Service) resolveGuideBoostCategories(ctx context.Context, wikiCategory string) []string {
	wikiCategory = strings.TrimSpace(wikiCategory)
	if wikiCategory == "" {
		// Empty, never nil: pgx encodes a nil slice as SQL NULL, and
		// x = ANY(NULL) evaluates to NULL — breaking the boolean scan of
		// category_match — whereas '{}' simply matches nothing.
		return []string{}
	}

	merged := make(map[string][]string, len(defaultWikiGuideCategoryMap))
	for k, v := range defaultWikiGuideCategoryMap {
		merged[k] = v
	}
	if s.settings != nil {
		if raw := strings.TrimSpace(s.settings.GetStringOr(ctx, "wiki.guide_category_map", "")); raw != "" {
			// Per-entry lenient parsing: a single malformed value must not
			// drop every other override the admin configured. Bare strings
			// coerce to one-element arrays; entries that are neither string
			// nor string array are skipped individually. Only wholly invalid
			// JSON falls back to defaults alone.
			var rawOverrides map[string]json.RawMessage
			if err := json.Unmarshal([]byte(raw), &rawOverrides); err != nil {
				slog.Warn("wiki.guide_category_map is not valid JSON — using defaults", "error", err)
			} else {
				for k, rawVal := range rawOverrides {
					if cats, ok := coerceGuideCategoryList(rawVal); ok {
						merged[k] = cats
					} else {
						slog.Warn("wiki.guide_category_map entry skipped — not a string or string array", "key", k)
					}
				}
			}
		}
	}

	seen := map[string]bool{wikiCategory: true}
	out := []string{wikiCategory}
	for _, gc := range merged[wikiCategory] {
		if !seen[gc] {
			seen[gc] = true
			out = append(out, gc)
		}
	}
	return out
}

// ListWikiSpaceGuides returns the destination-scoped guide library for a
// wiki-bearing space. Eligibility is direct content_spaces assignment plus,
// for geo wiki spaces, the target_country rule implemented in the SQL query.
// The space resolution intentionally uses GetWikiSpaceBySlug rather than the
// generic spaces lookup so non-wiki-bearing spaces stay 404.
func (s *Service) ListWikiSpaceGuides(ctx context.Context, spaceSlug, guideCategory, wikiCategory string, offset, limit int32, sort string, vctx visitor.VisitorContext, filter visibility.VisibilityFilter, includeTotal bool) ([]gen.ListWikiSpaceGuidesRow, int64, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}
	if offset < 0 {
		offset = 0
	}
	if sort != "popular" && sort != "featured" && sort != "roadmap" {
		sort = "latest"
	}

	space, err := s.read.GetWikiSpaceBySlug(ctx, spaceSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, 0, errpkg.ErrNotFound
		}
		return nil, 0, fmt.Errorf("listing wiki space guides: resolve space: %w", err)
	}

	requesterID, canSeeUnpublished, canSeeMembers, canSeePrivate := filter.Params()
	params := gen.ListWikiSpaceGuidesParams{
		BoostCategories:   s.resolveGuideBoostCategories(ctx, wikiCategory),
		SpaceID:           space.ID,
		GuideCategory:     guideCategory,
		Sort:              sort,
		VStage:            vctx.JourneyStage,
		VDest:             vctx.DestinationCountry,
		VVisa:             vctx.VisaRoute,
		VOrigin:           vctx.OriginCountry,
		PageOffset:        offset,
		PageLimit:         limit,
		RequesterID:       requesterID,
		CanSeeUnpublished: canSeeUnpublished,
		CanSeeMembers:     canSeeMembers,
		CanSeePrivate:     canSeePrivate,
	}

	rows, err := s.read.ListWikiSpaceGuides(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("listing wiki space guides: %w", err)
	}
	if !includeTotal {
		return rows, -1, nil
	}
	total, err := s.read.CountWikiSpaceGuides(ctx, gen.CountWikiSpaceGuidesParams{
		SpaceID:           space.ID,
		GuideCategory:     guideCategory,
		Sort:              sort,
		RequesterID:       requesterID,
		CanSeeUnpublished: canSeeUnpublished,
		CanSeeMembers:     canSeeMembers,
		CanSeePrivate:     canSeePrivate,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("counting wiki space guides: %w", err)
	}

	return rows, total, nil
}

// HandleListWikiSpaceGuides serves GET /wiki/{space_slug}/guides — the
// public destination-scoped guide library backing /wiki/{space}/guides.
func (h *Handlers) HandleListWikiSpaceGuides(w http.ResponseWriter, r *http.Request) {
	if h.contentTypeUnreachable(r.Context(), TypeGuide) {
		errpkg.WriteError(w, http.StatusNotFound, "feature_disabled", "This content type is not available")
		return
	}

	spaceSlug := chi.URLParam(r, "space_slug")
	if spaceSlug == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_slug", "Space slug is required")
		return
	}

	limit := parsePageSize(r)
	var offset int32
	if raw := r.URL.Query().Get("page_offset"); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 32); err == nil && n > 0 {
			offset = int32(n)
		}
	}
	sort := r.URL.Query().Get("sort")
	if sort != "popular" && sort != "featured" && sort != "roadmap" {
		sort = "latest"
	}
	includeTotalRaw := strings.ToLower(r.URL.Query().Get("include_total"))
	includeTotal := includeTotalRaw != "0" && includeTotalRaw != "false"

	rows, total, err := h.Service.ListWikiSpaceGuides(
		r.Context(),
		spaceSlug,
		r.URL.Query().Get("guide_category"),
		r.URL.Query().Get("wiki_category"),
		offset,
		limit,
		sort,
		visitor.FromContext(r.Context()),
		visibility.VisibilityFilterFromRequest(r),
		includeTotal,
	)
	if err != nil {
		if errors.Is(err, errpkg.ErrNotFound) {
			errpkg.WriteError(w, http.StatusNotFound, "space_not_found", "Destination not found")
			return
		}
		handleServiceError(w, err)
		return
	}

	var contents any = rows
	rc := buildRenderContext(r, "")
	if resErr := h.Service.ResolveContentFields(r.Context(), contents, rc); resErr != nil {
		slog.Warn("content: failed to resolve wiki guide list literals", "error", resErr)
	}
	if withImages, imgErr := h.Service.AttachListImageURLs(r.Context(), contents); imgErr != nil {
		slog.Warn("content: failed to resolve wiki guide list image URLs", "error", imgErr)
	} else {
		contents = withImages
	}

	page := int32(1)
	if limit > 0 {
		page = offset/limit + 1
	}
	hasMore := int64(offset)+int64(len(rows)) < total
	if !includeTotal {
		// Uncounted discovery reads cannot know the exact end. A full page is
		// the conservative signal; widgets that need exact pagination should
		// use the default counted response.
		hasMore = int32(len(rows)) == limit
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": contents,
		"pagination": map[string]any{
			"page":  page,
			"limit": limit,
			"total": total,
		},
		"has_more": hasMore,
	})
}
