package ai

// Ref: .jeos/sections/103-ai-agent-executor.md (Deterministic Publishing
// Helper Tools) — migration 001310.

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/content/visibility"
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
// path applies, so clients see the HITL outcome their write would produce
// before committing to it.
func PublishingPreflightHandler(deps *ToolDeps) ToolHandler {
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

		filter := visibility.InternalVisibilityFilter(userID)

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
			"requires_hitl":         highStakes,
			"recommended_path":      recommended,
			"warnings":              warnings,
		}), nil
	}
}

type publishingVerifyArgs struct {
	ContentID string `json:"content_id"`
}

// PublishingVerifyHandler implements publishing.verify — the read-back
// step of the publish-then-verify contract. Reports the live state plus
// every machine-checkable defect in the problems array.
func PublishingVerifyHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Content == nil {
			return errorToolResult("verify_unavailable", "content service is not configured"), nil
		}

		var a publishingVerifyArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		contentID, err := scanUUID(a.ContentID)
		if err != nil {
			return errorToolResult("invalid_content_id", "content_id is not a valid UUID"), nil
		}

		content, err := deps.Content.GetContent(ctx, contentID)
		if err != nil {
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
