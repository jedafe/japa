// Post detail / social wrapper handler (§14, §23, §32).
//
// GET /api/v1/post/{content_type}/{slug} is the social "post page" route
// used by the unified daily card. It returns the same public detail shape as
// GET /content/{slug} but disambiguates by content_type so the same slug can
// exist for multiple content types.
package content

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/media"
	"github.com/jedafe/japa/internal/mentions"
)

// GetPost handles GET /api/v1/post/{content_type}/{slug}.
func (h *Handlers) GetPost(w http.ResponseWriter, r *http.Request) {
	contentType := chi.URLParam(r, "content_type")
	if contentType == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_content_type", "Content type is required")
		return
	}

	slug := chi.URLParam(r, "slug")
	if slug == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_slug", "Slug is required")
		return
	}

	// §42: the disambiguating content_type is a reachability check — a
	// feature-flagged-off type 404s like it does on GET /content/{slug}.
	if h.contentTypeUnreachable(r.Context(), contentType) {
		errpkg.WriteError(w, http.StatusNotFound, "not_found", "Content not found")
		return
	}

	// Enriched detail row, disambiguated by both content_type and slug.
	content, err := h.Service.GetContentDetailBySlugAndType(r.Context(), contentType, slug)
	if err != nil {
		// Try slug redirect before returning not found.
		if newSlug, found := h.Service.ResolveSlugRedirect(r.Context(), EntityContent, slug); found {
			content, err = h.Service.GetContentDetailBySlugAndType(r.Context(), contentType, newSlug)
		}

		if err != nil {
			handleServiceError(w, err)
			return
		}
	}

	// Visibility/status gate — same rules as GET /content/{slug}.
	user := auth.FromContext(r.Context())
	if content.Status != StatusPublished {
		if user == nil || !canModifyContent(r, user.UserID, content.AuthorID, content.CreatedByUserID, "content.edit_any") {
			errpkg.WriteError(w, http.StatusNotFound, "not_found", "Content not found")
			return
		}
	} else {
		switch content.Visibility {
		case VisibilityPublic:
			// always allowed
		case VisibilityMembers:
			if user == nil {
				errpkg.WriteError(w, http.StatusNotFound, "not_found", "Content not found")
				return
			}
		case VisibilityPrivate:
			if user == nil || !canModifyContent(r, user.UserID, content.AuthorID, content.CreatedByUserID, "content.edit_any") {
				errpkg.WriteError(w, http.StatusNotFound, "not_found", "Content not found")
				return
			}
		default:
			errpkg.WriteError(w, http.StatusNotFound, "not_found", "Content not found")
			return
		}
	}

	// ADR-134: tag published public content so the configured edge CDN can
	// invalidate it by tag (CF-Cache-Tag / CDN-Tag — see EmitEdgeCacheTags).
	EmitEdgeCacheTags(w, content.ID, content.ContentType, content.Status, content.Visibility)

	// Resolve template literals in the content title, body, and meta fields.
	rc := buildRenderContext(r, "")
	if err := h.Service.ResolveContentFields(r.Context(), &content, rc); err != nil {
		slog.Warn("content: failed to resolve content literals",
			"error", err, "content_id", content.ID.String())
	}

	// GDPR / ADR-029: redact mentions of erased users in body_html.
	var erasedIDs []string

	if h.mentionCheckers != nil {
		redactedHTML, ids, redErr := mentions.RedactErasedMentionsInBody(
			r.Context(),
			[]byte(content.Body),
			content.BodyHtml,

			h.mentionCheckers,
		)
		if redErr != nil {
			slog.Warn("content: RedactErasedMentionsInBody failed",
				"content_id", content.ID.String(), "error", redErr)
		} else {
			content.BodyHtml = redactedHTML
			erasedIDs = ids
		}
	}

	if content.ContentType == TypeReview {
		content.FieldValues = hydrateReviewFieldValues(r.Context(), h.Service.read, content.FieldValues)
	}

	// Same public detail DTO as GET /content/{slug}, with reaction_count included.
	dto := map[string]any{
		"id":                content.ID,
		"author_id":         content.AuthorID,
		"space_id":          content.SpaceID,
		"organization_id":   content.OrganizationID,
		"content_type":      content.ContentType,
		"title":             content.Title,
		"slug":              content.Slug,
		"body":              content.Body,
		"body_html":         content.BodyHtml,
		"content_hash":      content.ContentHash,
		"geo_space_id":      content.GeoSpaceID,
		"header_image_id":   content.HeaderImageID,
		"featured_image_id": content.FeaturedImageID,
		"canonical_url":     content.CanonicalUrl,
		"meta_title":        content.MetaTitle,
		"meta_description":  content.MetaDescription,
		"og_image_url":      content.OgImageUrl,
		"seo_indexable":     content.SeoIndexable,
		"indexable": h.contentIndexable(r.Context(), indexableContentInput{
			ID:            content.ID,
			ContentType:   content.ContentType,
			Status:        content.Status,
			Visibility:    content.Visibility,
			Body:          content.Body,
			CommentCount:  int(content.CommentCount),
			ShareCount:    int(content.ShareCount),
			ReactionCount: int(content.ReactionCount),
			SeoIndexable:  content.SeoIndexable,
		}),
		"status":                   content.Status,
		"visibility":               content.Visibility,
		"is_locked":                content.IsLocked,
		"is_pinned":                content.IsPinned,
		"read_time_minutes":        content.ReadTimeMinutes,
		"view_count":               content.ViewCount,
		"comment_count":            content.CommentCount,
		"share_count":              content.ShareCount,
		"reaction_count":           content.ReactionCount,
		"publish_at":               content.PublishAt,
		"published_at":             content.PublishedAt,
		"created_at":               content.CreatedAt,
		"updated_at":               content.UpdatedAt,
		"guide_category":           content.GuideCategory,
		"journey_stage":            content.JourneyStage,
		"visa_route":               content.VisaRoute,
		"source_country":           content.SourceCountry,
		"target_country":           content.TargetCountry,
		"video_source_id":          content.VideoSourceID,
		"author_name":              content.AuthorName,
		"author_username":          content.AuthorUsername,
		"author_avatar_url":        content.AuthorAvatarUrl,
		"author_verified":          content.AuthorVerified,
		"author_verification_type": content.AuthorVerificationType,
		"space_name":               content.SpaceName,
		"space_slug":               content.SpaceSlug,
		"space_avatar_url":         MediaURL(content.SpaceAvatarStorageBucket, content.SpaceAvatarStoragePath),
		"organization":             OrgRefFrom(content.OrganizationID, content.OrganizationName, content.OrganizationSlug, content.OrganizationLogoStorageBucket, content.OrganizationLogoStoragePath, content.OrganizationVerified, content.OrganizationVerificationType),
		"excerpt":                  ExcerptFromBody(content.Body, content.BodyHtml, 160),
	}

	if len(content.FieldValues) > 0 && json.Valid(content.FieldValues) {
		dto["field_values"] = json.RawMessage(content.FieldValues)
	} else {
		dto["field_values"] = map[string]any{}
	}

	if content.FeaturedStorageBucket != nil && content.FeaturedStoragePath != nil {
		dto["featured_image_url"] = media.MediaURL(*content.FeaturedStorageBucket, *content.FeaturedStoragePath, media.ImageProxyOpts{})
	}

	if content.HeaderStorageBucket != nil && content.HeaderStoragePath != nil {
		dto["header_image_url"] = media.MediaURL(*content.HeaderStorageBucket, *content.HeaderStoragePath, media.ImageProxyOpts{})
	}

	if content.TagsCsv != "" {
		dto["tags"] = splitTags(content.TagsCsv)
	} else {
		dto["tags"] = []string{}
	}

	if content.SeriesID.Valid {
		dto["series_id"] = content.SeriesID
		if content.SeriesTitle != nil {
			dto["series_title"] = *content.SeriesTitle
		}

		if content.SeriesSlug != nil {
			dto["series_slug"] = *content.SeriesSlug
		}

		if content.SeriesPart != nil {
			dto["series_part"] = *content.SeriesPart
		}

		dto["series_total"] = content.SeriesTotal
		if content.SeriesPrevSlug != "" {
			dto["series_prev_slug"] = content.SeriesPrevSlug
		}

		if content.SeriesNextSlug != "" {
			dto["series_next_slug"] = content.SeriesNextSlug
		}
	}

	if content.ContentType == TypeGuide && content.GuideCategory != nil && h.guideCategoryLister != nil {
		if cats, catErr := h.guideCategoryLister.ListGuideCategories(r.Context()); catErr == nil {
			for _, cat := range cats {
				if cat.Slug == *content.GuideCategory {
					dto["guide_category_label"] = cat.Label
					break
				}
			}
		}
	}

	// §68: the author OR the recorded operator of a delegated post manages it —
	// mirrors the comments/replies `viewer_can_manage` contract for edit/delete
	// affordances. The operator id itself is never exposed.
	if u := auth.FromContext(r.Context()); u != nil && u.UserID.Valid &&
		(u.UserID.Bytes == content.AuthorID.Bytes || u.UserID.Bytes == content.CreatedByUserID.Bytes) {
		dto["viewer_can_manage"] = true
	}

	resp := map[string]any{"data": dto}
	if len(erasedIDs) > 0 {
		resp["deleted_user_ids"] = erasedIDs
	}

	// Guide↔tool reverse binding — same contract as GET /content/{slug}
	// (conventions/guide-tool-binding.md). Best-effort: a binder failure
	// degrades to no tool_links rather than failing the read.
	if content.ContentType == TypeGuide && h.toolLinker != nil && (content.GuideCategory != nil || guideHasToolSlug(content.FieldValues)) {
		if links, lErr := h.toolLinker.GuideToolLinks(r.Context(), content.ID, guideCategoryOrEmpty(content.GuideCategory), content.FieldValues); lErr == nil {
			if len(links) > 0 {
				resp["tool_links"] = links
			}
		} else {
			slog.Warn("content: tool link resolution failed", "slug", slug, "guide_category", *content.GuideCategory, "error", lErr)
		}
	}

	// JSON-LD structured data using the same template interpolation as the
	// canonical single-type page.
	if jsonLd, jErr := h.Service.ResolveJSONLD(r.Context(), jsonldTemplateKey(content.ContentType), postContentJSONLDFields(content)); jErr == nil {
		// §45: editor FAQ accordion blocks become a FAQPage node — merged
		// under @graph with the resolved template, or emitted standalone
		// when no template resolved.
		jsonLd = InjectFaqPageJSONLD(jsonLd, content.BodyHtml, content.Body)

		if len(jsonLd) > 0 {
			resp["json_ld"] = json.RawMessage(jsonLd)
		}
	} else {
		slog.Warn("content: JSON-LD template resolution failed", "slug", slug, "content_type", contentType, "error", jErr)
	}

	errpkg.WriteJSON(w, http.StatusOK, resp)
}

// guideHasToolSlug reports whether a guide row is a tool stub guide — the
// field_values.tool_slug key is stamped at mint (internal/comments/
// tool_guides.go). Tool stub guides carry no guide_category, so the
// tool_links emission gate keys off this alongside the category.
func guideHasToolSlug(fieldValues []byte) bool {
	if len(fieldValues) == 0 {
		return false
	}
	var fv map[string]any
	if err := json.Unmarshal(fieldValues, &fv); err != nil {
		return false
	}
	s, _ := fv["tool_slug"].(string)
	return strings.TrimSpace(s) != ""
}

// guideCategoryOrEmpty dereferences the optional category for the binder
// fan-out — the stub binder dispatches on field_values, not category, so
// an empty category must still reach it.
func guideCategoryOrEmpty(category *string) string {
	if category == nil {
		return ""
	}
	return *category
}

// postContentJSONLDFields builds the {{field_key}} map for the social post
// page. It mirrors contentJSONLDFields but accepts the type-disambiguated row.
func postContentJSONLDFields(c gen.GetContentDetailBySlugAndTypeRow) map[string]string {
	desc := ""
	if c.MetaDescription != nil {
		desc = *c.MetaDescription
	}
	if desc == "" {
		desc = ExcerptFromBody(c.Body, c.BodyHtml, 160)
	}

	canonical := ""
	if c.CanonicalUrl != nil {
		canonical = *c.CanonicalUrl
	}

	coverImageURL := ""
	if c.FeaturedStorageBucket != nil && c.FeaturedStoragePath != nil {
		coverImageURL = media.MediaURL(*c.FeaturedStorageBucket, *c.FeaturedStoragePath, media.ImageProxyOpts{})
	}

	if coverImageURL == "" && c.VideoThumbnailUrl != nil && *c.VideoThumbnailUrl != "" {
		coverImageURL = *c.VideoThumbnailUrl
	}

	sourceURL := ""
	if c.VideoSourceUrl != nil {
		sourceURL = *c.VideoSourceUrl
	}

	duration := ""
	if c.VideoDurationSecs != nil {
		duration = strconv.Itoa(int(*c.VideoDurationSecs))
	}

	sourceType := ""
	if c.VideoSourceType != nil {
		sourceType = *c.VideoSourceType
	}

	authorProfileURL := ""
	if c.AuthorUsername != "" {
		authorProfileURL = "/u/" + c.AuthorUsername
	}

	fields := map[string]string{
		"title":              c.Title,
		"description":        desc,
		"body":               c.Body,
		"canonical_url":      canonical,
		"published_at":       tsFormat(c.PublishedAt),
		"updated_at":         tsFormat(c.UpdatedAt),
		"created_at":         tsFormat(c.CreatedAt),
		"cover_image_url":    coverImageURL,
		"author_name":        c.AuthorName,
		"author_profile_url": authorProfileURL,
		"comment_count":      strconv.FormatInt(c.CommentCount, 10),
		"source_url":         sourceURL,
		"duration":           duration,
		"source_type":        sourceType,
	}
	mergeFieldValueScalars(fields, c.FieldValues)

	return fields
}
