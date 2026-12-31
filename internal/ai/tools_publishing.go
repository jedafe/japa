package ai

// Ref: .jeos/sections/103-ai-agent-executor.md (Deterministic Publishing
// Helper Tools) — migration 001310.

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
)

type publishingPreflightArgs struct {
	Title         string   `json:"title"`
	ContentType   string   `json:"content_type"`
	GeoSpaceID    string   `json:"geo_space_id"`
	GuideCategory string   `json:"guide_category"`
	Tags          []string `json:"tags"`
}

// PublishingPreflightHandler implements publishing.preflight — pre-write
// dedupe + risk assessment. Read-only: it runs the same title search the
// read path uses and applies the exact IsHighStakesContent gate the write
// path applies. requires_hitl combines the high-stakes outcome with the
// recommended tool's catalog requires_hitl flag — both content write paths
// are catalog-HITL today, so the honest answer is almost always true.
// cfgLookup is the registry's Config accessor captured at registration
// time; nil falls back to the high-stakes-only heuristic (unit tests).
// // Note: agent.skip_hitl bypass is not evaluated here — the handler has
// no permission checker. Operators holding that node know their reviews
// are skipped; the flag reports the outcome for everyone else.
func PublishingPreflightHandler(deps *ToolDeps, cfgLookup func(string) (ToolConfig, bool)) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Content == nil {
			return errorToolResult("preflight_unavailable", "content service is not configured"), nil
		}

		var a publishingPreflightArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}
		if a.Title == "" {
			return errorToolResult("invalid_arguments", "title is required"), nil
		}

		filter := agentVisibilityFilter(ctx, deps, userID)

		var matches []map[string]any

		if a.GeoSpaceID != "" {
			spaceID, err := scanUUID(a.GeoSpaceID)
			if err != nil {
				return errorToolResult("invalid_geo_space_id", "geo_space_id is not a valid UUID"), nil
			}

			rows, err := deps.Content.SearchContentsBySpace(ctx, spaceID, a.Title, 10, 0, filter)
			if err != nil {
				return errorToolResult("preflight_search_failed", err.Error()), nil
			}
			for _, r := range filterExemptContentFromSpace(ctx, deps.Privacy, rows) {
				if a.ContentType != "" && r.ContentType != a.ContentType {
					continue
				}
				matches = append(matches, map[string]any{
					"id":           uuidString(r.ID),
					"title":        r.Title,
					"slug":         r.Slug,
					"status":       r.Status,
					"content_type": r.ContentType,
				})
			}
		} else {
			rows, err := deps.Content.ListContents(ctx, a.Title, pgtype.Timestamptz{}, pgtype.UUID{}, 10, filter)
			if err != nil {
				return errorToolResult("preflight_search_failed", err.Error()), nil
			}
			for _, r := range filterExemptContentFromPlatform(ctx, deps.Privacy, rows) {
				if a.ContentType != "" && r.ContentType != a.ContentType {
					continue
				}
				matches = append(matches, map[string]any{
					"id":           uuidString(r.ID),
					"title":        r.Title,
					"slug":         r.Slug,
					"status":       r.Status,
					"content_type": r.ContentType,
				})
			}
		}

		highStakes := IsHighStakesContent(a.GuideCategory, normalizeTagsForGate(a.Tags))

		dedupe := "create_new"
		if len(matches) > 0 {
			dedupe = "review_matches"
		}

		recommended := "content.create"
		if highStakes {
			recommended = "content.create_draft"
		}

		// Catalog truth: the write is HITL-queued when the recommended tool's
		// catalog config requires it OR the content is high-stakes. Both
		// content write paths are seeded requires_hitl=true — reporting only
		// the heuristic would promise review-free writes that never happen.
		requiresHITL := highStakes
		if cfgLookup != nil {
			if cfg, ok := cfgLookup(recommended); ok && cfg.RequiresHITL {
				requiresHITL = true
			}
		}

		warnings := []string{}
		if len(matches) > 0 {
			warnings = append(warnings, "existing content matches the proposed title — review matches before creating a duplicate")
		}
		if highStakes {
			warnings = append(warnings, "high-stakes category/tags: the write path will force HITL review")
		}

		return successToolResult(map[string]any{
			"existing_matches":      matches,
			"match_count":           len(matches),
			"dedupe_recommendation": dedupe,
			"high_stakes":           highStakes,
			"requires_hitl":         requiresHITL,
			"recommended_path":      recommended,
			"warnings":              warnings,
		}), nil
	}
}

type publishingVerifyArgs struct {
	ContentID  string `json:"content_id"`
	EntityType string `json:"entity_type"`
	EntityID   string `json:"entity_id"`
	SpaceSlug  string `json:"space_slug"`
	PageSlug   string `json:"page_slug"`
}

// PublishingVerifyHandler implements publishing.verify — the read-back
// step of the publish-then-verify contract. Reports the live state plus
// every machine-checkable defect in the problems array.
func PublishingVerifyHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil {
			return errorToolResult("verify_unavailable", "tool deps not configured"), nil
		}

		var a publishingVerifyArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		// Multi-surface routing happens before the content-service guard —
		// academy/wiki/docs verification does not need the content service.
		if a.EntityType != "" {
			return verifyNonContentEntity(ctx, deps, a, userID)
		}

		if deps.Content == nil {
			return errorToolResult("verify_unavailable", "content service is not configured"), nil
		}

		contentID, err := scanUUID(a.ContentID)
		if err != nil {
			return errorToolResult("invalid_content_id", "content_id is not a valid UUID"), nil
		}

		// Strong read — verification is the read-back half of the
		// publish-then-verify contract and must observe the caller's own
		// writes. A replica-lagged read here could report a freshly
		// published row as missing (or a freshly deleted one as present).
		content, err := deps.Content.GetContentStrong(ctx, contentID)
		if err != nil {
			return successToolResult(map[string]any{
				"exists":   false,
				"live":     false,
				"problems": []string{"content_not_found"},
			}), nil
		}

		// Same visibility gate as content.read — verification of invisible
		// content reports absence rather than leaking metadata.
		if !canAgentReadContent(ctx, deps, userID, content.Status, content.Visibility, content.AuthorID, content.CreatedByUserID) {
			return successToolResult(map[string]any{
				"exists":   false,
				"live":     false,
				"problems": []string{"content_not_found"},
			}), nil
		}

		problems := []string{}

		status := content.Status
		vis := content.Visibility
		hidden := content.AutoHidden

		if status != "published" {
			problems = append(problems, "status_not_published")
		}
		if vis != "public" {
			problems = append(problems, "visibility_not_public")
		}
		if hidden {
			problems = append(problems, "auto_hidden")
		}

		bodyPresent := content.Body != ""
		if !bodyPresent {
			problems = append(problems, "body_missing")
		}

		fieldCount := 0
		if deps.CustomFields != nil {
			if cfvs, ferr := deps.CustomFields.ListFieldValuesByEntity(ctx, "content", contentID); ferr == nil {
				fieldCount = len(filterNonExemptFieldValues(cfvs))
			}
		}

		live := status == "published" && vis == "public" && !hidden && bodyPresent

		return successToolResult(map[string]any{
			"exists":             true,
			"id":                 uuidString(content.ID),
			"title":              content.Title,
			"slug":               content.Slug,
			"content_type":       content.ContentType,
			"status":             status,
			"visibility":         vis,
			"auto_hidden":        hidden,
			"live":               live,
			"body_present":       bodyPresent,
			"field_values_count": fieldCount,
			"problems":           problems,
		}), nil
	}
}

// pubVerifyKey* are the shared verification-payload keys — the multi-surface
// verify shapes (academy track/module/lesson, wiki, docs) repeat them.
const (
	pubVerifyKeyIsPublished = "is_published"
	pubVerifyKeyExists      = "exists"
	pubVerifyKeyID          = "id"
	pubVerifyKeyModuleID    = "module_id"
	pubVerifyKeyTitle       = "title"
	pubVerifyKeySlug        = "slug"
	pubVerifyKeyLive        = "live"
	pubVerifyKeyLessonType  = "lesson_type"
	pubVerifyKeyContent     = "content_present"
	pubVerifyKeyProblems    = "problems"
)

// verifyNonContentEntity routes publishing.verify to the academy/wiki/docs
// verification paths (§103 "Multi-Surface publishing.verify"). Every path
// mirrors the content shape: exists/live/problems plus surface facts.
func verifyNonContentEntity(ctx context.Context, deps *ToolDeps, a publishingVerifyArgs, userID pgtype.UUID) (*ToolResult, error) {
	switch a.EntityType {
	case "academy_track":
		return verifyAcademyTrack(ctx, deps, a, userID)
	case "academy_module":
		return verifyAcademyModule(ctx, deps, a, userID)
	case "academy_lesson":
		return verifyAcademyLesson(ctx, deps, a, userID)
	case "wiki_page":
		return verifyWikiPage(ctx, deps, a, userID)
	case "docs_page":
		return verifyDocsPage(ctx, deps, a, userID)
	default:
		return errorToolResult("invalid_entity_type", "entity_type must be one of academy_track, academy_module, academy_lesson, wiki_page, docs_page"), nil
	}
}

func scanEntityID(raw string) (pgtype.UUID, *ToolResult) {
	id, err := scanUUID(raw)
	if err != nil {
		return pgtype.UUID{}, errorToolResult("invalid_entity_id", "entity_id is not a valid UUID")
	}

	return id, nil
}

func verifyAcademyTrack(ctx context.Context, deps *ToolDeps, a publishingVerifyArgs, userID pgtype.UUID) (*ToolResult, error) {
	if deps.Academy == nil {
		return errorToolResult("verify_unavailable", "academy store is not configured"), nil
	}

	trackID, errRes := scanEntityID(a.EntityID)
	if errRes != nil {
		return errRes, nil
	}

	tracks, err := deps.Academy.ListTracks(ctx)
	if err != nil {
		return errorToolResult("verify_failed", err.Error()), nil
	}

	var track *AcademyTrack
	for i := range tracks {
		if tracks[i].ID == trackID {
			track = &tracks[i]
			break
		}
	}
	if track == nil {
		return successToolResult(map[string]any{"exists": false, "live": false, "problems": []string{"track_not_found"}}), nil
	}

	// Non-staff callers see the public surface: unpublished tracks verify
	// as absent (§103 cross-surface read enforcement).
	if !track.IsPublished && !canAgentSeeAcademyStaffView(ctx, deps, userID) {
		return successToolResult(map[string]any{"exists": false, "live": false, "problems": []string{"track_not_found"}}), nil
	}

	modules, err := deps.Academy.ListModules(ctx, trackID)
	if err != nil {
		return errorToolResult("verify_failed", err.Error()), nil
	}

	lessons, err := deps.Academy.ListLessons(ctx)
	if err != nil {
		return errorToolResult("verify_failed", err.Error()), nil
	}

	moduleIDs := map[pgtype.UUID]bool{}
	for _, m := range modules {
		moduleIDs[m.ID] = true
	}

	lessonCount, publishedLessons := 0, 0
	for _, l := range lessons {
		if moduleIDs[l.ModuleID] {
			lessonCount++
			if l.IsPublished {
				publishedLessons++
			}
		}
	}

	problems := []string{}
	if !track.IsPublished {
		problems = append(problems, "track_not_published")
	}
	if len(modules) == 0 {
		problems = append(problems, "no_modules")
	}
	if lessonCount == 0 {
		problems = append(problems, "no_lessons")
	}
	if lessonCount > 0 && publishedLessons == 0 {
		problems = append(problems, "no_published_lessons")
	}

	live := track.IsPublished && publishedLessons > 0

	return successToolResult(map[string]any{
		pubVerifyKeyExists:      true,
		pubVerifyKeyID:          uuidString(track.ID),
		pubVerifyKeyTitle:       track.Title,
		pubVerifyKeySlug:        track.Slug,
		pubVerifyKeyIsPublished: track.IsPublished,
		"module_count":          len(modules),
		"lesson_count":          lessonCount,
		"published_lessons":     publishedLessons,
		pubVerifyKeyLive:        live,
		pubVerifyKeyProblems:    problems,
	}), nil
}

func verifyAcademyModule(ctx context.Context, deps *ToolDeps, a publishingVerifyArgs, userID pgtype.UUID) (*ToolResult, error) {
	if deps.Academy == nil {
		return errorToolResult("verify_unavailable", "academy store is not configured"), nil
	}

	moduleID, errRes := scanEntityID(a.EntityID)
	if errRes != nil {
		return errRes, nil
	}

	modules, err := deps.Academy.ListAllModules(ctx)
	if err != nil {
		return errorToolResult("verify_failed", err.Error()), nil
	}

	var module *AcademyModule
	for i := range modules {
		if modules[i].ID == moduleID {
			module = &modules[i]
			break
		}
	}
	if module == nil {
		return successToolResult(map[string]any{"exists": false, "live": false, "problems": []string{"module_not_found"}}), nil
	}

	// A module is public only inside a published track — verify as absent
	// otherwise unless the caller holds the editorial node.
	if !canAgentSeeAcademyStaffView(ctx, deps, userID) {
		tracks, terr := deps.Academy.ListTracks(ctx)
		if terr != nil {
			return errorToolResult("verify_failed", terr.Error()), nil
		}
		visible := false
		for _, t := range tracks {
			if t.ID == module.TrackID && t.IsPublished {
				visible = true
				break
			}
		}
		if !visible {
			return successToolResult(map[string]any{"exists": false, "live": false, "problems": []string{"module_not_found"}}), nil
		}
	}

	lessons, err := deps.Academy.ListLessons(ctx)
	if err != nil {
		return errorToolResult("verify_failed", err.Error()), nil
	}

	lessonCount := 0
	for _, l := range lessons {
		if l.ModuleID == moduleID {
			lessonCount++
		}
	}

	problems := []string{}
	if lessonCount == 0 {
		problems = append(problems, "no_lessons")
	}

	return successToolResult(map[string]any{
		"exists":       true,
		"id":           uuidString(module.ID),
		"track_id":     uuidString(module.TrackID),
		"title":        module.Title,
		"slug":         module.Slug,
		"sort_order":   module.SortOrder,
		"lesson_count": lessonCount,
		"live":         lessonCount > 0,
		"problems":     problems,
	}), nil
}

func verifyAcademyLesson(ctx context.Context, deps *ToolDeps, a publishingVerifyArgs, userID pgtype.UUID) (*ToolResult, error) {
	if deps.Academy == nil {
		return errorToolResult("verify_unavailable", "academy store is not configured"), nil
	}

	lessonID, errRes := scanEntityID(a.EntityID)
	if errRes != nil {
		return errRes, nil
	}

	lessons, err := deps.Academy.ListLessons(ctx)
	if err != nil {
		return errorToolResult("verify_failed", err.Error()), nil
	}

	var lesson *AcademyLesson
	for i := range lessons {
		if lessons[i].ID == lessonID {
			lesson = &lessons[i]
			break
		}
	}
	if lesson == nil {
		return successToolResult(map[string]any{"exists": false, "live": false, "problems": []string{"lesson_not_found"}}), nil
	}

	// Chain rule: the lesson and its parent track must both be published
	// for non-staff callers — anything else verifies as absent.
	if !canAgentSeeAcademyStaffView(ctx, deps, userID) {
		publishedModules, merr := academyPublishedModuleTracks(ctx, deps)
		if merr != nil {
			return errorToolResult("verify_failed", merr.Error()), nil
		}
		if !lesson.IsPublished || !publishedModules[lesson.ModuleID] {
			return successToolResult(map[string]any{"exists": false, "live": false, "problems": []string{"lesson_not_found"}}), nil
		}
	}

	contentPresent := lesson.Content != nil && *lesson.Content != ""

	problems := []string{}
	if !lesson.IsPublished {
		problems = append(problems, "lesson_not_published")
	}
	if !contentPresent {
		problems = append(problems, "content_missing")
	}

	live := lesson.IsPublished && contentPresent

	return successToolResult(map[string]any{
		pubVerifyKeyExists:      true,
		pubVerifyKeyID:          uuidString(lesson.ID),
		pubVerifyKeyModuleID:    uuidString(lesson.ModuleID),
		pubVerifyKeyTitle:       lesson.Title,
		pubVerifyKeySlug:        lesson.Slug,
		pubVerifyKeyLessonType:  lesson.LessonType,
		pubVerifyKeyIsPublished: lesson.IsPublished,
		pubVerifyKeyContent:     contentPresent,
		pubVerifyKeyLive:        live,
		pubVerifyKeyProblems:    problems,
	}), nil
}

func verifyWikiPage(ctx context.Context, deps *ToolDeps, a publishingVerifyArgs, userID pgtype.UUID) (*ToolResult, error) {
	if deps.Wiki == nil {
		return errorToolResult("verify_unavailable", "wiki service is not configured"), nil
	}
	if a.SpaceSlug == "" || a.PageSlug == "" {
		return errorToolResult("invalid_arguments", "space_slug and page_slug are required for wiki_page"), nil
	}

	detail, err := deps.Wiki.GetPageDetail(ctx, userID, a.SpaceSlug, a.PageSlug)
	if err != nil || detail == nil {
		return successToolResult(map[string]any{"exists": false, "live": false, "problems": []string{"page_not_found"}}), nil
	}

	contentPresent := len(detail.CurrentContent) > 0 && string(detail.CurrentContent) != "null"

	problems := []string{}
	if !detail.IsActive {
		problems = append(problems, "page_inactive")
	}
	if !contentPresent {
		problems = append(problems, "content_missing")
	}

	live := detail.IsActive && contentPresent

	return successToolResult(map[string]any{
		"exists":          true,
		"id":              detail.ID,
		"space_slug":      detail.SpaceSlug,
		"page_slug":       detail.Slug,
		"title":           detail.Title,
		"category":        detail.Category,
		"is_active":       detail.IsActive,
		"is_locked":       detail.IsLocked,
		"is_featured":     detail.IsFeatured,
		"content_present": contentPresent,
		"live":            live,
		"problems":        problems,
	}), nil
}

func verifyDocsPage(ctx context.Context, deps *ToolDeps, a publishingVerifyArgs, userID pgtype.UUID) (*ToolResult, error) {
	if deps.Docs == nil {
		return errorToolResult("verify_unavailable", "docs service is not configured"), nil
	}

	pageID, errRes := scanEntityID(a.EntityID)
	if errRes != nil {
		return errRes, nil
	}

	page, err := deps.Docs.GetDocPageByID(ctx, pageID)
	if err != nil || page == nil {
		return successToolResult(map[string]any{"exists": false, "live": false, "problems": []string{"page_not_found"}}), nil
	}

	// Same audience+status gate as docs.read — invisible pages verify as
	// absent (§103 cross-surface read enforcement).
	if !canAgentReadDocPage(ctx, deps, userID, page.Audience, page.ReviewStatus) {
		return successToolResult(map[string]any{"exists": false, "live": false, "problems": []string{"page_not_found"}}), nil
	}

	contentPresent := len(page.Content) > 0 && string(page.Content) != "null"
	published := page.ReviewStatus == "published"

	problems := []string{}
	if !published {
		problems = append(problems, "not_published")
	}
	if !contentPresent {
		problems = append(problems, "content_missing")
	}

	return successToolResult(map[string]any{
		"exists":          true,
		"id":              page.ID,
		"title":           page.Title,
		"slug":            page.Slug,
		"audience":        page.Audience,
		"review_status":   page.ReviewStatus,
		"position":        page.Position,
		"content_present": contentPresent,
		"live":            published && contentPresent,
		"problems":        problems,
	}), nil
}
