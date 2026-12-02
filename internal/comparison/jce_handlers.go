package comparison

import (
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/clientip"
	"github.com/jedafe/japa/internal/comparison/resolver"
	"github.com/jedafe/japa/internal/content"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/literals"
)

// parseTypeSlugCSV splits a comma-separated filter_type/facet_scope value into
// trimmed, non-empty slugs. Single-slug callers pass one element.
func parseTypeSlugCSV(raw string) []string {
	if raw == "" {
		return nil
	}

	var out []string
	for s := range strings.SplitSeq(raw, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}

	return out
}

// maxTypeFilterSlugs bounds each slug CSV — every entry costs a type lookup,
// so an oversized filter_type/facet_scope would fan out into serial queries.
const maxTypeFilterSlugs = 32

// firstNonEmpty returns the first non-empty string from its arguments.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}

	return ""
}

// safeInt32 clamps an int to the int32 range, preventing overflow on
// pagination parameter conversions (gosec G109/G115).
func safeInt32(n int) int32 {
	if n > math.MaxInt32 {
		return math.MaxInt32
	}

	if n < math.MinInt32 {
		return math.MinInt32
	}

	return int32(n)
}

// ---------------------------------------------------------------------------
// JCE Comparison Handlers
// ---------------------------------------------------------------------------

// ListJCEComparisons — listJCEComparisons handles GET /api/v1/jce/comparisons.
func (h *Handlers) ListJCEComparisons(w http.ResponseWriter, r *http.Request) {
	user := auth.FromContext(r.Context())

	q := r.URL.Query()

	// Parse depth/status/visibility from filter_* or legacy query params.
	// filter_*=all clears that filter.
	parseFilter := func(filterKey, legacyKey string) string {
		v := q.Get(filterKey)
		if v == "" {
			v = q.Get(legacyKey)
		}

		if v == "all" {
			return ""
		}

		return v
	}

	var spaceID, typeID pgtype.UUID
	if v := q.Get("space_id"); v != "" {
		if err := spaceID.Scan(v); err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_space_id", "Invalid space_id")
			return
		}
	}

	// filter_type accepts a single slug or a CSV of slugs (family browse
	// pages query all member types in one request). An unknown slug keeps
	// the existing 404 contract.
	var typeIDs []pgtype.UUID
	if csv := parseTypeSlugCSV(firstNonEmpty(q.Get("filter_type"), q.Get("type"))); len(csv) > 0 {
		if len(csv) > maxTypeFilterSlugs {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_filter_type", "filter_type accepts at most 32 type slugs")
			return
		}
		for _, slug := range csv {
			td, err := h.Service.GetComparisonTypeBySlug(r.Context(), slug)
			if err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					errpkg.WriteError(w, http.StatusNotFound, "type_not_found", "Comparison type not found")
					return
				}

				handleServiceError(w, err)

				return
			}

			typeIDs = append(typeIDs, td.ID)
		}
	} else if v := q.Get("type_id"); v != "" {
		if err := typeID.Scan(v); err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_type_id", "Invalid type_id")
			return
		}
		typeIDs = []pgtype.UUID{typeID}
	}

	limit := int32(DefaultPageSize)

	if v := q.Get("page_size"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = safeInt32(n)
		}
	}

	offset := int32(0)

	if v := q.Get("page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			offset = safeInt32(n-1) * limit
		}
	} else if v := q.Get("page_offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			offset = safeInt32(n)
		}
	}

	filter := JCEComparisonFilter{
		SpaceID:    spaceID,
		TypeIDs:    typeIDs,
		Depth:      parseFilter("filter_depth", "depth"),
		Status:     parseFilter("filter_status", "status"),
		Visibility: parseFilter("filter_visibility", "visibility"),
		Mine:       q.Get("mine") == "true",
		Query:      q.Get("q"),
		Sort:       q.Get("sort"),
		Limit:      limit,
		Offset:     offset,
	}

	// Public directory default: published, public, detailed.
	if user == nil {
		filter.Status = content.StatusPublished
		filter.Visibility = content.VisibilityPublic
		filter.Depth = DepthDetailed
	} else {
		filter.UserID = user.UserID
		filter.ViewerID = user.UserID
		filter.BypassAudience = hasAnyPermission(r, user, "comparison.edit_any")
		if filter.Status == "" && filter.Visibility == "" && filter.Depth == "" && !filter.Mine {
			filter.Status = content.StatusPublished
			filter.Visibility = content.VisibilityPublic
			filter.Depth = DepthDetailed
		}
	}

	// Directory cards need ≤3-item previews; admin/agent callers don't set
	// this so they skip the hydration queries entirely.
	filter.Previews = true

	// facet=<csv> opts into facet counts: "types" (per-type) and "themes"
	// (per field group used by live dimensions). facet_scope=<csv> restricts
	// the counted type set (family pages pass their member slugs so the
	// rail shows sibling-type counts while a sub filter is active).
	requestedFacets := map[string]bool{}
	for _, f := range parseTypeSlugCSV(q.Get("facet")) {
		requestedFacets[f] = true
	}
	filter.FacetTypes = requestedFacets["types"]
	filter.FacetThemes = requestedFacets["themes"]
	if filter.FacetTypes || filter.FacetThemes {
		if scope := parseTypeSlugCSV(q.Get("facet_scope")); len(scope) > maxTypeFilterSlugs {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_facet_scope", "facet_scope accepts at most 32 type slugs")
			return
		}
		for _, slug := range parseTypeSlugCSV(q.Get("facet_scope")) {
			td, err := h.Service.GetComparisonTypeBySlug(r.Context(), slug)
			if err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					errpkg.WriteError(w, http.StatusNotFound, "type_not_found", "Comparison type not found")
					return
				}

				handleServiceError(w, err)

				return
			}

			filter.FacetScope = append(filter.FacetScope, td.ID)
		}
	}

	// filter_theme=<csv of field-group slugs> keeps comparisons whose live
	// dimensions draw from any listed group (theme checkboxes in the rail).
	if themeSlugs := parseTypeSlugCSV(q.Get("filter_theme")); len(themeSlugs) > 0 {
		if len(themeSlugs) > maxTypeFilterSlugs {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_filter_theme", "filter_theme accepts at most 32 group slugs")
			return
		}
		for _, slug := range themeSlugs {
			g, err := h.Service.GetFieldGroupBySlug(r.Context(), slug)
			if err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					errpkg.WriteError(w, http.StatusNotFound, "theme_not_found", "Field group not found")
					return
				}

				handleServiceError(w, err)

				return
			}

			filter.ThemeGroupIds = append(filter.ThemeGroupIds, g.ID)
		}
	}

	res, err := h.Service.ListJCEComparisons(r.Context(), filter)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	meta := map[string]any{
		"total":             res.Total,
		"page":              res.Page,
		"limit":             res.Size,
		"sort_options":      res.SortOptions,
		"page_size_options": res.PageSizeOptions,
	}
	facets := map[string]any{}
	if filter.FacetTypes {
		facets["types"] = res.TypeFacets
	}
	if filter.FacetThemes {
		facets["themes"] = res.ThemeFacets
	}
	if len(facets) > 0 {
		meta["facets"] = facets
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": res.Items,
		"meta": meta,
	})
}

// ListJCEComparisonsAdmin handles GET /api/v1/jce/comparisons/admin.
//
// Returns all non-deleted comparison content rows for the platform (including
// drafts and private comparisons), filtered by depth, status, visibility, and
// promoted state. Requires the comparison.edit_any permission (Section 30).
func (h *Handlers) ListJCEComparisonsAdmin(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	filter, err := h.buildListComparisonsFilter(r)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	deleted := r.URL.Query().Get("deleted")
	if deleted != "" && deleted != "only" && deleted != "all" {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_filter", "deleted must be 'only' or 'all'")
		return
	}

	filter.Deleted = deleted

	comparisons, err := h.Service.ListComparisonsAdmin(r.Context(), filter)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": comparisons})
}

// createJCEComparisonBody is the expected body for POST /api/v1/jce/comparisons.
type createJCEComparisonBody struct {
	Title      string        `json:"title"`
	Body       string        `json:"body"`
	Slug       string        `json:"slug"`
	Visibility string        `json:"visibility"`
	Status     string        `json:"status"`
	SpaceID    string        `json:"space_id"`
	TypeID     string        `json:"type_id"`
	Depth      string        `json:"depth"`
	Items      []jceItemBody `json:"items"`
	Dimensions []string      `json:"dimensions"`
	FieldIDs   []string      `json:"field_ids"`
	GroupIDs   []string      `json:"group_ids"`
	Config     any           `json:"config"`
	// Optional journey targeting for the backing content row (§14 / §71).
	JourneyStage  *string `json:"journey_stage"`
	VisaRoute     *string `json:"visa_route"`
	SourceCountry *string `json:"source_country"`
	TargetCountry *string `json:"target_country"`
}

type jceItemBody struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	TypeID      string `json:"type_id"`
	ImageID     string `json:"image_id"`
	GeoSpaceID  string `json:"geo_space_id"`
	Position    int32  `json:"position"`
	ItemRef     any    `json:"item_ref"`
}

func parseOptionalUUID(s string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if s == "" {
		return id, nil
	}

	if err := id.Scan(s); err != nil {
		return id, err
	}

	return id, nil
}

func marshalItemRef(ref any) []byte {
	if ref == nil {
		return []byte("{}")
	}

	b, err := json.Marshal(ref)
	if err != nil {
		return []byte("{}")
	}

	return b
}

// CreateJCEComparison handles POST /api/v1/jce/comparisons.
func (h *Handlers) CreateJCEComparison(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	var body createJCEComparisonBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid request body")
		return
	}

	spaceID, err := parseOptionalUUID(body.SpaceID)
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_space_id", "Invalid space_id")
		return
	}

	typeID, err := parseOptionalUUID(body.TypeID)
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_type_id", "Invalid type_id")
		return
	}

	items := make([]JCEItemInput, 0, len(body.Items))

	for _, it := range body.Items {
		itemTypeID, err := parseOptionalUUID(it.TypeID)
		if err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_item_type_id", "Invalid item type_id")
			return
		}

		imageID, err := parseOptionalUUID(it.ImageID)
		if err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_image_id", "Invalid image_id")
			return
		}

		geoSpaceID, err := parseOptionalUUID(it.GeoSpaceID)
		if err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_geo_space_id", "Invalid geo_space_id")
			return
		}

		items = append(items, JCEItemInput{
			Title:       it.Title,
			Description: it.Description,
			TypeID:      itemTypeID,
			ImageID:     imageID,
			GeoSpaceID:  geoSpaceID,
			Position:    it.Position,
			ItemRef:     marshalItemRef(it.ItemRef),
		})
	}

	// Quick depth is forced for unauthenticated callers, but requireUser above prevents that.
	depth := body.Depth
	if depth == "" {
		depth = DepthQuick
	}

	var config []byte
	if body.Config != nil {
		config, err = json.Marshal(body.Config)
		if err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_config", "Invalid config JSON")
			return
		}
	}

	res, err := h.Service.CreateJCEComparison(r.Context(), user.UserID, CreateJCEComparisonInput{
		Title:         body.Title,
		Body:          body.Body,
		Slug:          body.Slug,
		Visibility:    body.Visibility,
		Status:        body.Status,
		SpaceID:       spaceID,
		TypeID:        typeID,
		Depth:         depth,
		Items:         items,
		Dimensions:    body.Dimensions,
		FieldIDs:      body.FieldIDs,
		GroupIDs:      body.GroupIDs,
		Config:        config,
		JourneyStage:  body.JourneyStage,
		VisaRoute:     body.VisaRoute,
		SourceCountry: body.SourceCountry,
		TargetCountry: body.TargetCountry,
	})
	if err != nil {
		if errors.Is(err, errpkg.ErrForbidden) {
			errpkg.WriteError(w, http.StatusForbidden, "forbidden", "Your group cannot create comparisons of this type")
			return
		}

		if errors.Is(err, content.ErrMissingPrimarySpace) {
			errpkg.WriteError(w, http.StatusUnprocessableEntity, "missing_primary_space", "Content requires a primary space before publishing or scheduling")
			return
		}

		if errors.Is(err, ErrNestedNotAllowed) {
			errpkg.WriteError(w, http.StatusBadRequest, "nested_not_allowed", err.Error())
			return
		}

		if errors.Is(err, errpkg.ErrRateLimited) {
			errpkg.WriteError(w, http.StatusTooManyRequests, "daily_limit", "Daily comparison limit reached — try again tomorrow")
			return
		}

		handleServiceError(w, err)

		return
	}

	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": res})
}

// GetJCEComparison handles GET /api/v1/jce/comparisons/{id|slug}.
func (h *Handlers) GetJCEComparison(w http.ResponseWriter, r *http.Request) {
	idOrSlug := chi.URLParam(r, "idOrSlug")
	if idOrSlug == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid comparison ID or slug")
		return
	}

	cmp, err := h.Service.GetJCEComparison(r.Context(), idOrSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errpkg.WriteError(w, http.StatusNotFound, "not_found", "Comparison not found")
			return
		}

		handleServiceError(w, err)

		return
	}

	// Visibility gating.
	user := auth.FromContext(r.Context())
	bypass := user != nil && hasAnyPermission(r, user, "comparison.edit_any")

	if !canAccessJCEComparison(cmp, user, bypass) {
		errpkg.WriteError(w, http.StatusNotFound, "not_found", "Comparison not found")
		return
	}

	// §14 Global Template Literals — resolve {{...}} placeholders against the
	// comparison's own geo metadata (never the reader's context).
	if h.Service.contentSvc != nil {
		rc := literals.NewRequestContext(r, "")
		_ = h.Service.contentSvc.ResolveContentFields(r.Context(), &cmp.Content, rc)
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": jceComparisonResponse(cmp)})
}

// canAccessJCEComparison returns true if the requester may view the comparison.
// bypass is true when the caller has comparison.edit_any, allowing admins to view
// private or quick comparisons they do not own.
func canAccessJCEComparison(cmp JCEComparison, user *auth.AuthenticatedUser, bypass bool) bool {
	// Published detailed comparisons are visible to their audience: public
	// to everyone, members to any authenticated user — matching the content
	// visibility semantics everywhere else on the platform. Quick/private/
	// draft rows fall through to the owner/admin check below.
	if cmp.Content.Status == content.StatusPublished &&
		cmp.Metadata.Depth == DepthDetailed {
		switch cmp.Content.Visibility {
		case content.VisibilityPublic:
			return true
		case content.VisibilityMembers:
			if user != nil {
				return true
			}
		}
	}

	// Authenticated owner or admin can view non-public or quick.
	if user != nil {
		if bypass {
			return true
		}

		if cmp.Content.AuthorID.Valid && cmp.Content.AuthorID.Bytes == user.UserID.Bytes {
			return true
		}
	}

	return false
}

// UpdateJCEComparison handles PATCH /api/v1/jce/comparisons/{id}.
func (h *Handlers) UpdateJCEComparison(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid comparison ID")
		return
	}

	var body updateJCEComparisonBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid request body")
		return
	}

	var config []byte
	if body.Config != nil {
		config, _ = json.Marshal(body.Config)
	}

	bypass := hasAnyPermission(r, user, "comparison.edit_any")

	cmp, err := h.Service.UpdateJCEComparison(r.Context(), id, user.UserID, UpdateJCEComparisonInput{
		Title:      body.Title,
		Body:       body.Body,
		Slug:       body.Slug,
		Visibility: body.Visibility,
		Status:     body.Status,
		Config:     config,
	}, bypass)
	if err != nil {
		if errors.Is(err, errpkg.ErrForbidden) {
			errpkg.WriteError(w, http.StatusForbidden, "forbidden", "You can only update your own comparisons")
			return
		}

		handleServiceError(w, err)

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": jceComparisonResponse(cmp)})
}

type updateJCEComparisonBody struct {
	Title      string `json:"title"`
	Body       string `json:"body"`
	Slug       string `json:"slug"`
	Visibility string `json:"visibility"`
	Status     string `json:"status"`
	Config     any    `json:"config"`
}

// DeleteJCEComparison handles DELETE /api/v1/jce/comparisons/{id}.
func (h *Handlers) DeleteJCEComparison(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid comparison ID")
		return
	}

	bypass := hasAnyPermission(r, user, "comparison.delete_any")

	// ?force=true permanently removes an already-soft-deleted comparison —
	// gated by admin.hard_delete via rbac.RequireForceDelete.
	if r.URL.Query().Get("force") == "true" {
		err := h.Service.HardDeleteJCEComparison(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			errpkg.WriteError(w, http.StatusNotFound, "not_found", "Comparison not found")
			return
		}

		if err != nil {
			errpkg.HandleServiceError(w, err)
			return
		}

		w.WriteHeader(http.StatusNoContent)

		return
	}

	if err := h.Service.DeleteJCEComparison(r.Context(), id, user.UserID, bypass); err != nil {
		if errors.Is(err, errpkg.ErrForbidden) {
			errpkg.WriteError(w, http.StatusForbidden, "forbidden", "You can only delete your own comparisons")
			return
		}

		handleServiceError(w, err)

		return
	}

	errpkg.WriteJSON(w, http.StatusNoContent, nil)
}

// PromoteJCEComparison handles POST /api/v1/jce/comparisons/{id}/promote.
func (h *Handlers) PromoteJCEComparison(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid comparison ID")
		return
	}

	bypass := hasAnyPermission(r, user, "comparison.edit_any")

	res, err := h.Service.PromoteJCEComparison(r.Context(), id, user.UserID, bypass)
	if err != nil {
		if errors.Is(err, errpkg.ErrForbidden) {
			errpkg.WriteError(w, http.StatusForbidden, "forbidden", "You can only promote your own comparisons")
			return
		}

		handleServiceError(w, err)

		return
	}

	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": res})
}

// GetJCEComparisonMatrix handles GET /api/v1/jce/comparisons/{id|slug}/matrix.
func (h *Handlers) GetJCEComparisonMatrix(w http.ResponseWriter, r *http.Request) {
	idOrSlug := chi.URLParam(r, "id")
	if idOrSlug == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid comparison ID or slug")
		return
	}

	// Resolve content + metadata to enforce visibility.
	cmp, err := h.Service.GetJCEComparison(r.Context(), idOrSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errpkg.WriteError(w, http.StatusNotFound, "not_found", "Comparison not found")
			return
		}

		handleServiceError(w, err)

		return
	}

	user := auth.FromContext(r.Context())
	bypass := user != nil && hasAnyPermission(r, user, "comparison.edit_any")

	if !canAccessJCEComparison(cmp, user, bypass) {
		errpkg.WriteError(w, http.StatusNotFound, "not_found", "Comparison not found")
		return
	}

	matrix, err := h.Service.GetJCEComparisonMatrix(r.Context(), cmp.Content.ID)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": jceMatrixResponse(matrix)})
}

// GetJCEComparisonPage handles GET /api/v1/jce/comparisons/{idOrSlug}/page —
// the batched detail + matrix payload the SSR comparison page consumes in one
// request. Visibility and literal resolution match the detail endpoint.
func (h *Handlers) GetJCEComparisonPage(w http.ResponseWriter, r *http.Request) {
	idOrSlug := chi.URLParam(r, "idOrSlug")
	if idOrSlug == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid comparison ID or slug")
		return
	}

	page, err := h.Service.GetJCEComparisonPage(r.Context(), idOrSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errpkg.WriteError(w, http.StatusNotFound, "not_found", "Comparison not found")
			return
		}

		handleServiceError(w, err)

		return
	}

	user := auth.FromContext(r.Context())
	bypass := user != nil && hasAnyPermission(r, user, "comparison.edit_any")

	if !canAccessJCEComparison(page.Comparison, user, bypass) {
		errpkg.WriteError(w, http.StatusNotFound, "not_found", "Comparison not found")
		return
	}

	// §14 Global Template Literals — resolve {{...}} placeholders against the
	// comparison's own geo metadata (never the reader's context).
	if h.Service.contentSvc != nil {
		rc := literals.NewRequestContext(r, "")
		_ = h.Service.contentSvc.ResolveContentFields(r.Context(), &page.Comparison.Content, rc)
	}

	// JSON-LD canonicals must be stable across crawler/request hosts — prefer
	// the configured public site origin and use the forwarded host only as a
	// development fallback when no site URL is configured.
	baseURL := strings.TrimRight(h.SiteURL, "/")
	if baseURL == "" {
		baseURL = strings.TrimRight(clientip.ForwardedBaseURL(r, ""), "/")
	}
	canonicalURL := baseURL + "/comparisons/" + page.Comparison.Content.Slug
	var jsonLd json.RawMessage
	if raw, err := h.Service.ResolveComparisonJSONLD(r.Context(), page, canonicalURL); err == nil {
		jsonLd = content.InjectFaqPageJSONLD(raw, page.Comparison.Content.BodyHtml, page.Comparison.Content.Body)
	} else {
		slog.Warn("comparison: JSON-LD resolution failed", "slug", page.Comparison.Content.Slug, "error", err)
	}

	data := map[string]any{
		"comparison": jceComparisonResponse(page.Comparison),
		"matrix":     jceMatrixResponse(page.Matrix),
		"indexable":  page.Indexable,
		// Stable canonical for the page's <link rel="canonical">/og:url —
		// the frontend otherwise derives them from the request origin, which
		// would contradict the JSON-LD canonical on any host alias.
		"canonical_url": canonicalURL,
	}
	if len(jsonLd) > 0 {
		data["json_ld"] = jsonLd
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": data})
}

// SearchJCEEntities handles GET /api/v1/jce/entities/{type}.
func (h *Handlers) SearchJCEEntities(w http.ResponseWriter, r *http.Request) {
	entityType := chi.URLParam(r, "type")
	if entityType == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_type", "Entity type is required")
		return
	}

	q := r.URL.Query()
	search := q.Get("q")
	// Support explicit limit/offset for server-side pagination, or page/page_size for callers
	// that prefer a more conventional naming scheme.
	limit := resolver.MaxSearchLimit

	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = safeInt32(n)
		}
	}

	if v := q.Get("page_size"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = safeInt32(n)
		}
	}

	if limit <= 0 || limit > resolver.MaxSearchLimit {
		limit = resolver.MaxSearchLimit
	}

	var offset int32

	if v := q.Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			offset = safeInt32(n)
		}
	}

	if v := q.Get("page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 1 {
			offset = safeInt32((n - 1) * int(limit))
		}
	}

	filters := make(map[string]any)

	for k, v := range q {
		if k == "q" || k == "limit" || k == "page_size" || k == "offset" || k == "page" {
			continue
		}

		if len(v) > 0 && v[0] != "" {
			filters[k] = v[0]
		}
	}

	items, total, err := h.Service.SearchJCEEntities(r.Context(), entityType, search, filters, limit, offset)
	if err != nil {
		if err.Error() == "resolver not configured" {
			errpkg.WriteError(w, http.StatusNotImplemented, "not_implemented", "Entity resolver not configured")
			return
		}

		if errors.Is(err, errpkg.ErrRequired) {
			errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "Missing required search filter")
			return
		}

		errpkg.WriteError(w, http.StatusBadRequest, "search_failed", err.Error())

		return
	}

	resp := map[string]any{"data": items}
	if total >= 0 {
		resp["meta"] = map[string]any{"total": total}
	}

	errpkg.WriteJSON(w, http.StatusOK, resp)
}

// ResolveJCEEntity handles GET /api/v1/jce/entities/{type}/{id}.
func (h *Handlers) ResolveJCEEntity(w http.ResponseWriter, r *http.Request) {
	entityType := chi.URLParam(r, "type")
	idOrSlug := chi.URLParam(r, "id")

	if entityType == "" || idOrSlug == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_request", "Entity type and id are required")
		return
	}

	item, err := h.Service.ResolveJCEEntity(r.Context(), entityType, idOrSlug)
	if err != nil {
		errpkg.WriteError(w, http.StatusNotFound, "not_found", err.Error())
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": item})
}

// CreateSelectionToken handles POST /api/v1/jce/selections.
func (h *Handlers) CreateSelectionToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TypeSlug string           `json:"type_slug"`
		ItemRefs []map[string]any `json:"item_refs"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid request body")
		return
	}

	if req.TypeSlug == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_type_slug", "type_slug is required")
		return
	}

	token, err := h.Service.CreateSelectionToken(r.Context(), CreateSelectionTokenInput{
		TypeSlug: req.TypeSlug,
		ItemRefs: req.ItemRefs,
	})
	if err != nil {
		if !errors.Is(err, errpkg.ErrInvalid) {
			slog.Error("comparison: token_failed", "error", err)
		}

		errpkg.HandleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": map[string]any{"token": token}})
}

// CreateJCEComparisonFromToken handles POST /api/v1/jce/comparisons/from-token.
func (h *Handlers) CreateJCEComparisonFromToken(w http.ResponseWriter, r *http.Request) {
	user := auth.FromContext(r.Context())
	if user == nil {
		errpkg.WriteError(w, http.StatusUnauthorized, "unauthenticated", "Authentication required")
		return
	}

	var req struct {
		Token    string   `json:"token"`
		Title    string   `json:"title"`
		Body     string   `json:"body"`
		SpaceID  string   `json:"space_id"`
		TypeID   string   `json:"type_id"`
		FieldIDs []string `json:"field_ids"`
		GroupIDs []string `json:"group_ids"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid request body")
		return
	}

	if req.Token == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_token", "token is required")
		return
	}

	input := CreateJCEComparisonInput{
		Title:    req.Title,
		Body:     req.Body,
		Depth:    DepthQuick,
		FieldIDs: req.FieldIDs,
		GroupIDs: req.GroupIDs,
	}
	if req.SpaceID != "" {
		if err := input.SpaceID.Scan(req.SpaceID); err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_space_id", "Invalid space_id")
			return
		}
	}

	if req.TypeID != "" {
		if err := input.TypeID.Scan(req.TypeID); err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_type_id", "Invalid type_id")
			return
		}
	}

	result, err := h.Service.CreateJCEComparisonFromToken(r.Context(), user.UserID, req.Token, input)
	if err != nil {
		if err.Error() == "valkey not configured" {
			errpkg.WriteError(w, http.StatusNotImplemented, "not_implemented", "Selection token flow is not configured")
			return
		}

		if err.Error() == "selection token not found or expired" {
			errpkg.WriteError(w, http.StatusNotFound, "token_not_found", err.Error())
			return
		}

		if errors.Is(err, errpkg.ErrRateLimited) {
			errpkg.WriteError(w, http.StatusTooManyRequests, "daily_limit", "Daily comparison limit reached — try again tomorrow")
			return
		}

		errpkg.WriteError(w, http.StatusBadRequest, "creation_failed", err.Error())

		return
	}

	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": result})
}
