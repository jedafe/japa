package content

import (
	"context"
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

// ListWikiSpaceGuides returns the destination-scoped guide library for a
// wiki-bearing space. Eligibility is direct content_spaces assignment plus,
// for geo wiki spaces, the target_country rule implemented in the SQL query.
// The space resolution intentionally uses GetWikiSpaceBySlug rather than the
// generic spaces lookup so non-wiki-bearing spaces stay 404.
func (s *Service) ListWikiSpaceGuides(ctx context.Context, spaceSlug, guideCategory string, offset, limit int32, sort string, vctx visitor.VisitorContext, filter visibility.VisibilityFilter, includeTotal bool) ([]gen.ListWikiSpaceGuidesRow, int64, error) {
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
