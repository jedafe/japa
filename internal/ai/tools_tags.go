// Package ai — tools_tags.go implements the content tagging tool handlers
// for the AI Agent Executor (Section 103 "Content Tagging Agent Tools",
// 2026-12-10 amendment).
//
// Tools implemented here:
//
//   - content.add_tags    — attach tags to content by slug (get-or-create)
//   - content.remove_tags — detach tags from content by slug
//   - tags.list           — platform tag catalog discovery
//
// plus the shared helpers backing the create-time tagging parity path in
// content.create / content.create_draft (see attachTagsAfterCreate).
//
// Write tools mirror the REST endpoint POST /content/{id}/tags (§14):
// slug-based resolution through GetOrCreateTagSlugs — unknown slugs become
// platform-scoped tags, same as composer-typed tags — and the
// content.max_tags system setting caps total attachments. Authorization
// mirrors REST as well: the caller must be the content author or hold
// content.edit_any; the catalog required_permission is content.edit_own.
//
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Content
// Tagging Agent Tools)
// Ref: japaconnect-engineering/sections/14-content-type-system.md
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	slugpkg "github.com/jedafe/japa/internal/slug"
)

// taggingMaxTagsFallback mirrors internal/content defaultMaxTags — the
// fallback for content.max_tags when the setting is absent.
const taggingMaxTagsFallback = 5

// ---------------------------------------------------------------------------
// content.add_tags
// ---------------------------------------------------------------------------

type contentTagsArgs struct {
	ContentID string   `json:"content_id"`
	Tags      []string `json:"tags"`
}

// ContentAddTagsHandler implements content.add_tags. Idempotent per tag —
// re-attaching an already-attached tag is a no-op reported in
// already_present.
func ContentAddTagsHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Content == nil || deps.Tags == nil {
			return errorToolResultWriteFree("tags_unavailable", "content or tags service is not configured"), nil
		}

		var a contentTagsArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		contentID, err := scanUUID(a.ContentID)
		if err != nil {
			return errorToolResultWriteFree("invalid_content_id", "content_id is not a valid UUID"), nil
		}

		pairs := tagSlugPairs(a.Tags)
		if len(pairs) == 0 {
			return errorToolResultWriteFree("invalid_arguments", "tags must contain at least one non-empty slug"), nil
		}

		content, err := deps.Content.GetContent(ctx, contentID)
		if err != nil {
			return errorToolResultWriteFree("content_not_found", fmt.Sprintf("content not found: %v", err)), nil
		}
		if denied := tagEditDenied(ctx, deps, userID, content.AuthorID, content.CreatedByUserID); denied != "" {
			return errorToolResultWriteFree("permission_denied", denied), nil
		}

		maxTags := taggingMaxTagsFallback
		if deps.Settings != nil {
			maxTags = deps.Settings.GetIntOr(ctx, "content.max_tags", taggingMaxTagsFallback)
		}

		existing, err := deps.Content.ListContentTags(ctx, contentID)
		if err != nil {
			return errorToolResultWriteFree("tags_list_failed", err.Error()), nil
		}

		attached := make(map[string]bool, len(existing))
		for _, t := range existing {
			attached[t.Slug] = true
		}

		alreadyPresent := []string{}
		toResolve := make([]tagSlugPair, 0, len(pairs))

		for _, p := range pairs {
			if attached[p.norm] {
				alreadyPresent = append(alreadyPresent, p.norm)
			} else {
				toResolve = append(toResolve, p)
			}
		}

		if len(existing)+len(toResolve) > maxTags {
			return errorToolResultWriteFree("too_many_tags", fmt.Sprintf("content would exceed the maximum number of tags (%d)", maxTags)), nil
		}

		added := []string{}
		failed := map[string]string{}

		if len(toResolve) > 0 {
			// Raw forms go to the resolver so newly created tags keep their
			// display casing (composer parity); the result map keys on the
			// same raw inputs.
			raws := make([]string, 0, len(toResolve))
			for _, p := range toResolve {
				raws = append(raws, p.raw)
			}

			slugMap, err := deps.Tags.GetOrCreateTagSlugs(ctx, raws)
			if err != nil {
				return errorToolResultWriteFree("tag_resolution_failed", err.Error()), nil
			}

			for _, p := range toResolve {
				tagID, ok := slugMap[p.raw]
				if !ok {
					failed[p.norm] = "slug could not be resolved"
					continue
				}

				if err := deps.Content.AddContentTag(ctx, contentID, tagID); err != nil {
					failed[p.norm] = err.Error()
					continue
				}

				added = append(added, p.norm)
			}
		}

		return successToolResult(map[string]any{
			"content_id":      a.ContentID,
			"added":           added,
			"already_present": alreadyPresent,
			"failed":          failed,
		}), nil
	}
}

// ContentRemoveTagsHandler implements content.remove_tags. Unknown or
// unattached slugs are no-ops reported in not_present.
func ContentRemoveTagsHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Content == nil || deps.Tags == nil {
			return errorToolResultWriteFree("tags_unavailable", "content or tags service is not configured"), nil
		}

		var a contentTagsArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		contentID, err := scanUUID(a.ContentID)
		if err != nil {
			return errorToolResultWriteFree("invalid_content_id", "content_id is not a valid UUID"), nil
		}

		slugs := normalizeTagSlugs(a.Tags)
		if len(slugs) == 0 {
			return errorToolResultWriteFree("invalid_arguments", "tags must contain at least one non-empty slug"), nil
		}

		content, err := deps.Content.GetContent(ctx, contentID)
		if err != nil {
			return errorToolResultWriteFree("content_not_found", fmt.Sprintf("content not found: %v", err)), nil
		}
		if denied := tagEditDenied(ctx, deps, userID, content.AuthorID, content.CreatedByUserID); denied != "" {
			return errorToolResultWriteFree("permission_denied", denied), nil
		}

		existing, err := deps.Content.ListContentTags(ctx, contentID)
		if err != nil {
			return errorToolResultWriteFree("tags_list_failed", err.Error()), nil
		}

		attachedIDs := make(map[string]pgtype.UUID, len(existing))
		for _, t := range existing {
			attachedIDs[t.Slug] = t.ID
		}

		removed := []string{}
		notPresent := []string{}
		failed := map[string]string{}

		for _, slug := range slugs {
			tagID, ok := attachedIDs[slug]
			if !ok {
				notPresent = append(notPresent, slug)
				continue
			}

			if err := deps.Content.RemoveContentTag(ctx, contentID, tagID); err != nil {
				failed[slug] = err.Error()
				continue
			}

			removed = append(removed, slug)
		}

		return successToolResult(map[string]any{
			"content_id":  a.ContentID,
			"removed":     removed,
			"not_present": notPresent,
			"failed":      failed,
		}), nil
	}
}

// ---------------------------------------------------------------------------
// tags.list
// ---------------------------------------------------------------------------

type tagsListArgs struct {
	Query  string `json:"query,omitempty"`
	Limit  int32  `json:"limit,omitempty"`
	Offset int32  `json:"offset,omitempty"`
}

// TagsListHandler implements tags.list — platform tag catalog discovery
// so agents can match existing slugs before attaching instead of
// inventing near-duplicate tags. Read-only public data.
func TagsListHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Tags == nil {
			return errorToolResultWriteFree("tags_unavailable", "tags service is not configured"), nil
		}

		var a tagsListArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		limit := a.Limit
		if limit <= 0 || limit > 100 {
			limit = 25
		}
		offset := a.Offset
		if offset < 0 {
			offset = 0
		}

		rows, err := deps.Tags.ListTagsPaginated(ctx, gen.ListTagsPaginatedParams{
			Q:          a.Query,
			Sort:       "popular",
			PageOffset: offset,
			PageLimit:  limit,
		})
		if err != nil {
			return errorToolResultWriteFree("tags_list_failed", err.Error()), nil
		}

		total, err := deps.Tags.CountTagsPaginated(ctx, a.Query)
		if err != nil {
			return errorToolResultWriteFree("tags_list_failed", err.Error()), nil
		}

		tags := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			entry := map[string]any{
				"slug":           r.Slug,
				"name":           r.Name,
				"follower_count": r.FollowerCount,
			}
			if r.Description != nil {
				entry["description"] = *r.Description
			}
			tags = append(tags, entry)
		}

		return successToolResult(map[string]any{
			"tags":  tags,
			"total": total,
		}), nil
	}
}

// ---------------------------------------------------------------------------
// Create-time tagging parity helpers
// ---------------------------------------------------------------------------

// attachTagsAfterCreate attaches merged tag slugs to a freshly created
// content row — the create-time half of the tagging parity fix (§103
// Content Tagging Agent Tools). Returns the attached slugs and per-slug
// failures. Best-effort by contract: callers report failures in the
// create response rather than failing a create that already succeeded.
func attachTagsAfterCreate(ctx context.Context, deps *ToolDeps, contentID pgtype.UUID, slugs []string) (attached []string, failed map[string]string) {
	attached = []string{}
	failed = map[string]string{}

	pairs := tagSlugPairs(slugs)
	if len(pairs) == 0 {
		return attached, failed
	}

	norms := make([]string, 0, len(pairs))
	for _, p := range pairs {
		norms = append(norms, p.norm)
	}

	if deps == nil || deps.Content == nil || deps.Tags == nil {
		for _, s := range norms {
			failed[s] = "tags service is not configured"
		}

		return attached, failed
	}

	maxTags := taggingMaxTagsFallback
	if deps.Settings != nil {
		maxTags = deps.Settings.GetIntOr(ctx, "content.max_tags", taggingMaxTagsFallback)
	}
	// A misconfigured negative or zero cap must neither panic the slice nor
	// silently drop every tag — report the overflow so the caller knows the
	// taxonomy is incomplete.
	if maxTags < 0 {
		maxTags = 0
	}
	if len(pairs) > maxTags {
		for _, p := range pairs[maxTags:] {
			failed[p.norm] = fmt.Sprintf("exceeds the content.max_tags cap (%d)", maxTags)
		}
		pairs = pairs[:maxTags]
	}
	if len(pairs) == 0 {
		return attached, failed
	}

	// Raw display forms go to the resolver — composer parity for newly
	// created tag names; lookups key on the same raw inputs.
	raws := make([]string, 0, len(pairs))
	for _, p := range pairs {
		raws = append(raws, p.raw)
	}

	slugMap, err := deps.Tags.GetOrCreateTagSlugs(ctx, raws)
	if err != nil {
		for _, p := range pairs {
			failed[p.norm] = err.Error()
		}

		return attached, failed
	}

	for _, p := range pairs {
		tagID, ok := slugMap[p.raw]
		if !ok {
			failed[p.norm] = "slug could not be resolved"
			continue
		}

		if err := deps.Content.AddContentTag(ctx, contentID, tagID); err != nil {
			failed[p.norm] = err.Error()
			continue
		}

		attached = append(attached, p.norm)
	}

	return attached, failed
}

// contentTagsForRead returns the slugs attached to a content row for
// content.read responses. Nil deps/services yield an empty slice — the
// read must never fail on the taxonomy lookup.
func contentTagsForRead(ctx context.Context, deps *ToolDeps, contentID pgtype.UUID) []string {
	out := []string{}
	if deps == nil || deps.Content == nil {
		return out
	}

	rows, err := deps.Content.ListContentTags(ctx, contentID)
	if err != nil {
		return out
	}

	for _, r := range rows {
		out = append(out, r.Slug)
	}

	return out
}

// tagEditDenied mirrors the REST authorization envelope for tag writes
// (canModifyContent, BUG-001): the visible author, the recorded operator of
// a delegated post (created_by_user_id, §68), or a content.edit_any holder
// may tag. The superadmin case REST checks separately is already covered —
// the '*' wildcard satisfies every HasPermission lookup. Returns "" when
// allowed, otherwise a denial message.
func tagEditDenied(ctx context.Context, deps *ToolDeps, userID, authorID, createdByID pgtype.UUID) string {
	if userID == authorID || (createdByID.Valid && userID == createdByID) {
		return ""
	}
	if deps.Permission != nil && deps.Permission.HasPermission(ctx, userID, "content.edit_any") {
		return ""
	}

	return "only the content author or a content.edit_any holder may modify tags"
}

// normalizeTagSlugs canonicalizes and dedupes tag slugs through the shared
// slug normalizer — the same transformation GetOrCreateTagSlugs applies
// internally — so already-present detection and dedupe agree with what the
// taxonomy stores. Inputs with no usable characters drop out.
func normalizeTagSlugs(slugs []string) []string {
	pairs := tagSlugPairs(slugs)
	out := make([]string, 0, len(pairs))

	for _, p := range pairs {
		out = append(out, p.norm)
	}

	return out
}

// tagSlugPair couples a canonical normalized slug with the caller's raw
// input. GetOrCreateTagSlugs keys its result map by the raw input and uses
// it for the display name of newly created tags — passing raw forms through
// keeps agent-created tags consistent with composer-created ones
// ("Côte d'Ivoire" the name, "cote-divoire" the slug) instead of degrading
// every new tag name to its slug form.
type tagSlugPair struct {
	norm string
	raw  string
}

// tagSlugPairs canonicalizes inputs for dedupe while preserving the first
// raw display form seen for each canonical slug.
func tagSlugPairs(slugs []string) []tagSlugPair {
	seen := make(map[string]bool, len(slugs))
	out := make([]tagSlugPair, 0, len(slugs))

	for _, s := range slugs {
		norm := slugpkg.Normalize(s)
		if norm == "" || seen[norm] {
			continue
		}

		seen[norm] = true
		out = append(out, tagSlugPair{norm: norm, raw: strings.TrimSpace(s)})
	}

	return out
}

// ContentTagsPrivacyTarget extracts the content_id from content.add_tags /
// content.remove_tags arguments so the executor can check the ai_exempt
// flag before dispatch — exempt content is indistinguishable from absence.
func ContentTagsPrivacyTarget(ctx context.Context, args json.RawMessage) (PrivacyEntityType, pgtype.UUID, error) {
	var a contentTagsArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return "", pgtype.UUID{}, fmt.Errorf("parsing content tag args: %w", err)
	}

	id, err := scanUUID(a.ContentID)
	if err != nil {
		return "", pgtype.UUID{}, fmt.Errorf("invalid content_id: %w", err)
	}

	return PrivacyEntityContent, id, nil
}
