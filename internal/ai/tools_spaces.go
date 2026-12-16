// Package ai — tools_spaces.go implements the space/geo tool handlers for
// the AI Agent Executor extended tool catalog (Section 103, Phase 9).
//
// Tools implemented here (Phase 9, tasks 9.01):
//
//   - spaces.find   — find a space by city name, geo code, or keywords
//   - spaces.read   — read a single space by ID
//   - spaces.list   — list spaces for the platform (viewer-scoped)
//   - spaces.types.list — list the space type catalog used before creation
//   - spaces.create — create a new space (admin, HITL)
//   - spaces.update — update an existing space (admin, HITL)
//
// Privacy: spaces are not user data and have no ai_exempt column, so no
// PrivacyTargetFunc is registered. The executor's RBAC gate enforces the
// required_permission on each tool (spaces.create / spaces.update require
// spaces.create / spaces.edit; the read tools are open to agent.use holders).
//
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Space/geo tools)
// Ref: japaconnect-engineering/roadmaps/ROADMAP-AI-AGENT.md (Phase 9, task 9.01)
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
)

// ---------------------------------------------------------------------------
// spaces.find (task 9.01a)
// ---------------------------------------------------------------------------

// spacesFindArgs is the LLM-produced argument shape for spaces.find. The
// handler tries city-name lookup, then geo-code lookup, then keyword
// lookup, and merges the results. At least one of the three must be
// provided.
type spacesFindArgs struct {
	CityName string   `json:"city_name,omitempty"`
	GeoCode  string   `json:"geo_code,omitempty"`
	Keywords []string `json:"keywords,omitempty"`
}

// SpacesFindHandler returns a ToolHandler that finds a space by city name,
// geo code, or keywords. The handler tries each lookup in order and
// returns the first match (or all keyword matches when keywords are used).
func SpacesFindHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Spaces == nil {
			return errorToolResult("spaces_unavailable", "spaces service is not configured"), nil
		}

		var a spacesFindArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.CityName == "" && a.GeoCode == "" && len(a.Keywords) == 0 {
			return errorToolResult("missing_query", "at least one of city_name, geo_code, or keywords is required"), nil
		}

		// 1. City-name lookup.
		if a.CityName != "" {
			space, err := deps.Spaces.FindCitySpaceByName(ctx, a.CityName)
			if err == nil {
				return successToolResult(map[string]any{
					"match_type": "city_name",
					"space":      spaceFindByCityRowToMap(space),
				}), nil
			}
			// Fall through to geo-code / keyword lookup on not-found.
		}

		// 2. Geo-code lookup.
		if a.GeoCode != "" {
			space, err := deps.Spaces.GetSpaceByGeoCode(ctx, a.GeoCode)
			if err == nil {
				return successToolResult(map[string]any{
					"match_type": "geo_code",
					"space":      spaceByGeoRowToMap(space),
				}), nil
			}
		}

		// 3. Keyword lookup.
		if len(a.Keywords) > 0 {
			spaces, err := deps.Spaces.FindSpacesByKeywords(ctx, a.Keywords)
			if err != nil {
				return errorToolResult("spaces_find_failed", err.Error()), nil
			}

			results := make([]map[string]any, 0, len(spaces))
			for _, s := range spaces {
				results = append(results, map[string]any{
					"id":    uuidString(s.ID),
					"name":  s.Name,
					"level": s.Level,
				})
			}

			return successToolResult(map[string]any{
				"match_type": "keywords",
				"spaces":     results,
				"total":      len(results),
			}), nil
		}

		return errorToolResult("space_not_found", "no space matched the provided criteria"), nil
	}
}

// ---------------------------------------------------------------------------
// spaces.read (task 9.01b)
// ---------------------------------------------------------------------------

// spacesReadArgs is the argument shape for spaces.read.
type spacesReadArgs struct {
	SpaceID string `json:"space_id"`
}

// SpacesReadHandler returns a ToolHandler that reads a single space by ID.
func SpacesReadHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Spaces == nil {
			return errorToolResult("spaces_unavailable", "spaces service is not configured"), nil
		}

		var a spacesReadArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		spaceID, err := scanUUID(a.SpaceID)
		if err != nil {
			return errorToolResult("invalid_space_id", "space_id is not a valid UUID"), nil
		}

		space, err := deps.Spaces.GetSpace(ctx, spaceID)
		if err != nil {
			return errorToolResult("space_not_found", fmt.Sprintf("space not found: %v", err)), nil
		}

		parents, err := deps.Spaces.GetParentSpaces(ctx, spaceID)
		if err != nil {
			return errorToolResult("space_hierarchy_failed", fmt.Sprintf("parent space readback failed: %v", err)), nil
		}
		children, err := deps.Spaces.GetChildSpaces(ctx, spaceID)
		if err != nil {
			return errorToolResult("space_hierarchy_failed", fmt.Sprintf("child space readback failed: %v", err)), nil
		}
		isMember, err := deps.Spaces.IsMember(ctx, spaceID, userID)
		if err != nil {
			return errorToolResult("space_membership_failed", fmt.Sprintf("membership readback failed: %v", err)), nil
		}
		isOwner, err := deps.Spaces.IsOwner(ctx, spaceID, userID)
		if err != nil {
			return errorToolResult("space_membership_failed", fmt.Sprintf("ownership readback failed: %v", err)), nil
		}

		out := spaceRowToMap(space)
		parentIDs := make([]string, 0, len(parents))
		parentSummaries := make([]map[string]any, 0, len(parents))
		for _, parent := range parents {
			parentIDs = append(parentIDs, uuidString(parent.ID))
			parentSummaries = append(parentSummaries, map[string]any{
				"id": uuidString(parent.ID), "name": parent.Name, "slug": parent.Slug,
				"level": parent.Level, "status": parent.Status,
			})
		}
		childIDs := make([]string, 0, len(children))
		childSummaries := make([]map[string]any, 0, len(children))
		for _, child := range children {
			childIDs = append(childIDs, uuidString(child.ID))
			childSummaries = append(childSummaries, map[string]any{
				"id": uuidString(child.ID), "name": child.Name, "slug": child.Slug,
				"level": child.Level, "status": child.Status,
			})
		}
		parentTruncated := len(parentIDs) > agentSpaceHierarchySummaryLimit
		if parentTruncated {
			parentIDs = parentIDs[:agentSpaceHierarchySummaryLimit]
			parentSummaries = parentSummaries[:agentSpaceHierarchySummaryLimit]
		}
		childTruncated := len(childIDs) > agentSpaceHierarchySummaryLimit
		if childTruncated {
			childIDs = childIDs[:agentSpaceHierarchySummaryLimit]
			childSummaries = childSummaries[:agentSpaceHierarchySummaryLimit]
		}

		out["parent_space_ids"] = parentIDs
		out["parent_spaces"] = parentSummaries
		out["parent_space_count"] = len(parents)
		out["parent_spaces_truncated"] = parentTruncated
		out["child_space_ids"] = childIDs
		out["child_spaces"] = childSummaries
		out["child_space_count"] = len(children)
		out["child_spaces_truncated"] = childTruncated
		out["caller_is_member"] = isMember
		out["caller_is_owner"] = isOwner

		return successToolResult(map[string]any{
			"space": out,
		}), nil
	}
}

// ---------------------------------------------------------------------------
// spaces.list (task 9.01c)
// ---------------------------------------------------------------------------

// SpacesListHandler returns a ToolHandler that lists spaces for the platform.
// The list is viewer-scoped (the service filters by the viewer's membership
// and visibility rules).
func SpacesListHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Spaces == nil {
			return errorToolResult("spaces_unavailable", "spaces service is not configured"), nil
		}

		// No arguments — list all spaces visible to the calling user.
		spaces, err := deps.Spaces.ListSpaces(ctx, userID)
		if err != nil {
			return errorToolResult("spaces_list_failed", err.Error()), nil
		}

		results := make([]map[string]any, 0, len(spaces))
		for _, s := range spaces {
			results = append(results, spaceListRowToMap(s))
		}

		return successToolResult(map[string]any{
			"spaces": results,
			"total":  len(results),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// spaces.types.list
// ---------------------------------------------------------------------------

// spacesTypesListArgs is the optional filter shape for spaces.types.list.
// selectable_only mirrors the member creation flow: only types with a
// category are selectable for member-created custom spaces.
type spacesTypesListArgs struct {
	Q              string `json:"q,omitempty"`
	Category       string `json:"category,omitempty"`
	SelectableOnly bool   `json:"selectable_only,omitempty"`
}

// SpacesTypesListHandler returns a ToolHandler that lists the space type
// catalog. Publishing agents use this before spaces.create so type ids/slugs
// are discovered from the live catalog rather than hardcoded.
func SpacesTypesListHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Spaces == nil {
			return errorToolResult("spaces_unavailable", "spaces service is not configured"), nil
		}

		var a spacesTypesListArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		types, err := deps.Spaces.ListSpaceTypesFiltered(ctx, strings.TrimSpace(a.Q), strings.TrimSpace(a.Category), a.SelectableOnly)
		if err != nil {
			return errorToolResult("space_types_list_failed", err.Error()), nil
		}

		out := make([]map[string]any, 0, len(types))
		for _, t := range types {
			entry := map[string]any{
				"id":        uuidString(t.ID),
				"name":      t.Name,
				"slug":      t.Slug,
				"is_system": t.IsSystem,
				"wiki_only": t.WikiOnly,
			}
			if t.Description != nil {
				entry["description"] = *t.Description
			}
			if t.Category != nil {
				entry["category"] = *t.Category
			}
			if t.FieldGroupID.Valid {
				entry["field_group_id"] = uuidString(t.FieldGroupID)
			}
			out = append(out, entry)
		}

		return successToolResult(map[string]any{
			"types": out,
			"total": len(out),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// spaces.create (task 9.01d)
// ---------------------------------------------------------------------------

// spacesCreateArgs is the LLM-produced argument shape for spaces.create.
type spacesCreateArgs struct {
	ParentID       string   `json:"parent_id,omitempty"`
	ParentSpaceIDs []string `json:"parent_space_ids,omitempty"`
	SpaceTypeID    string   `json:"space_type_id,omitempty"`
	SpaceTypeSlug  string   `json:"space_type_slug,omitempty"`
	Name           string   `json:"name"`
	Slug           string   `json:"slug"`
	Description    *string  `json:"description,omitempty"`
	GeoCode        *string  `json:"geo_code,omitempty"`
	Level          string   `json:"level"`
	Visibility     string   `json:"visibility,omitempty"`
	PostingPerm    string   `json:"posting_perm,omitempty"`
	ReplyingPerm   string   `json:"replying_perm,omitempty"`
	CommentingPerm string   `json:"commenting_perm,omitempty"`
	JoiningPerm    string   `json:"joining_perm,omitempty"`
	Status         string   `json:"status,omitempty"`
}

var (
	agentSpaceSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,63}$`)
	agentUUIDLikeRe  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

var agentReservedSpaceSlugs = map[string]bool{
	"search": true, "regions": true, "region-options": true, "subregions": true,
	"suggest-parents": true, "me": true, "admin": true, "new": true,
}

// agentSpaceHierarchySummaryLimit caps the id/summary arrays embedded in a
// spaces.read response. The exact counts remain available separately; large
// hubs must not flood the caller's context with every child summary.
const agentSpaceHierarchySummaryLimit = 50

func agentValidSpaceLevel(level string) bool {
	switch level {
	case "country", "state", "city", "custom", "university", "global":
		return true
	default:
		return false
	}
}

func agentIsPrimarySpaceLevel(level string) bool {
	switch level {
	case "country", "state", "city", "university", "global":
		return true
	default:
		return false
	}
}

func agentIsGeoParentLevel(level string) bool {
	return level == "country" || level == "state" || level == "city"
}

func agentValidSpaceVisibility(v string) bool {
	return v == "public" || v == "members" || v == "private"
}

func agentValidSpaceEngagementPerm(v string) bool {
	return v == "open" || v == "members" || v == "verified" || v == "moderators" || v == "admins"
}

func agentValidSpaceJoiningPerm(v string) bool {
	return v == "open" || v == "request" || v == "invite"
}

func agentAppendUniqueSpaceID(ids []pgtype.UUID, id pgtype.UUID) []pgtype.UUID {
	if !id.Valid {
		return ids
	}
	for _, existing := range ids {
		if existing == id {
			return ids
		}
	}
	return append(ids, id)
}

// SpacesCreateHandler returns a ToolHandler that creates a new space through
// the same operator contract as the REST creation route: slug/level/axis
// validation, primary-level admin gating, quota enforcement, primary-parent
// resolution, and transactional owner/parent-link creation. The executor's
// RBAC gate checks spaces.create before dispatch; primary levels additionally
// require spaces.admin here, mirroring POST /api/v1/spaces.
func SpacesCreateHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Spaces == nil {
			return errorToolResult("spaces_unavailable", "spaces service is not configured"), nil
		}

		var a spacesCreateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		name := strings.TrimSpace(a.Name)
		slug := strings.ToLower(strings.TrimSpace(a.Slug))
		level := strings.TrimSpace(a.Level)
		typeIDArg := strings.TrimSpace(a.SpaceTypeID)
		typeSlug := strings.ToLower(strings.TrimSpace(a.SpaceTypeSlug))

		if name == "" || slug == "" || level == "" {
			return errorToolResult("missing_fields", "name, slug, and level are required"), nil
		}

		if (typeIDArg == "") == (typeSlug == "") {
			return errorToolResult("missing_space_type", "exactly one of space_type_id or space_type_slug is required"), nil
		}

		if !agentValidSpaceLevel(level) {
			return errorToolResult("invalid_level", "level must be country, state, city, custom, university, or global"), nil
		}

		// Primary levels are platform-run public squares. The REST operator
		// contract requires spaces.admin for them even when the caller holds
		// spaces.create; custom spaces remain available to the base node.
		if level != "custom" {
			if deps.Permission == nil || !deps.Permission.HasPermission(ctx, userID, "spaces.admin") {
				return errorToolResult("unauthorized_primary_level", "only platform admins can create primary-level spaces"), nil
			}
		}

		if !agentSpaceSlugRe.MatchString(slug) || agentUUIDLikeRe.MatchString(slug) || agentReservedSpaceSlugs[slug] {
			return errorToolResult("invalid_slug", "slug must be 2-64 chars of lowercase letters, numbers, or hyphens, and not reserved or UUID-shaped"), nil
		}

		visibility := strings.TrimSpace(a.Visibility)
		if visibility == "" {
			visibility = "public"
		}
		if !agentValidSpaceVisibility(visibility) {
			return errorToolResult("invalid_visibility", "visibility must be public, members, or private"), nil
		}

		postingPerm := strings.TrimSpace(a.PostingPerm)
		if postingPerm == "" {
			postingPerm = "members"
			if agentIsPrimarySpaceLevel(level) {
				postingPerm = "open"
			}
		}
		replyingPerm := strings.TrimSpace(a.ReplyingPerm)
		if replyingPerm == "" {
			replyingPerm = "open"
		}
		commentingPerm := strings.TrimSpace(a.CommentingPerm)
		if commentingPerm == "" {
			commentingPerm = "open"
		}
		for field, value := range map[string]string{"posting_perm": postingPerm, "replying_perm": replyingPerm, "commenting_perm": commentingPerm} {
			if !agentValidSpaceEngagementPerm(value) {
				return errorToolResult("invalid_permission_axis", field+" must be open, members, verified, moderators, or admins"), nil
			}
		}

		joiningPerm := strings.TrimSpace(a.JoiningPerm)
		if joiningPerm == "" {
			joiningPerm = "open"
		}
		if !agentValidSpaceJoiningPerm(joiningPerm) {
			return errorToolResult("invalid_joining_perm", "joining_perm must be open, request, or invite"), nil
		}

		// REST creation always creates active spaces. Accepting archived/dormant
		// here would let the agent create invisible structure that the operator
		// did not explicitly review in the normal creation flow.
		if status := strings.TrimSpace(a.Status); status != "" && status != "active" {
			return errorToolResult("invalid_status", "spaces.create creates active spaces; omit status or pass active"), nil
		}

		var typeRow gen.SpaceType
		var err error
		if typeSlug != "" {
			typeRow, err = deps.Spaces.GetSpaceTypeBySlug(ctx, typeSlug)
			if err != nil {
				return errorToolResult("invalid_space_type", "space_type_slug was not found in the live type catalog"), nil
			}
		} else {
			var typeID pgtype.UUID
			typeID, err = scanUUID(typeIDArg)
			if err != nil || !typeID.Valid {
				return errorToolResult("invalid_space_type_id", "space_type_id is not a valid UUID"), nil
			}
			typeRow, err = deps.Spaces.GetSpaceType(ctx, typeID)
			if err != nil {
				return errorToolResult("invalid_space_type", "space_type_id was not found in the live type catalog"), nil
			}
		}

		// §26 / §03 quota enforcement. Zero means no creation grant, positive
		// values cap creator_user_id rows, and -1 means unlimited. Lookup/count
		// failures fail closed rather than bypassing the cap.
		maxSpaces, err := deps.Spaces.GetUserMaxSpacesCreatable(ctx, userID)
		if err != nil {
			return errorToolResult("space_quota_check_failed", "failed to verify space creation quota"), nil
		}
		if maxSpaces == 0 {
			return errorToolResult("quota_exceeded", "this account is not allowed to create spaces"), nil
		}
		if maxSpaces > 0 {
			currentCount, err := deps.Spaces.CountSpacesByOwner(ctx, userID)
			if err != nil {
				return errorToolResult("space_quota_check_failed", "failed to verify space creation quota"), nil
			}
			if currentCount >= maxSpaces {
				return errorToolResult("quota_exceeded", "space creation quota reached"), nil
			}
		}

		var primaryParentID pgtype.UUID
		parentSpaceIDs := make([]pgtype.UUID, 0, len(a.ParentSpaceIDs)+1)
		if strings.TrimSpace(a.ParentID) != "" {
			primaryParentID, err = scanUUID(strings.TrimSpace(a.ParentID))
			if err != nil || !primaryParentID.Valid {
				return errorToolResult("invalid_parent_id", "parent_id is not a valid UUID"), nil
			}
			parentSpaceIDs = agentAppendUniqueSpaceID(parentSpaceIDs, primaryParentID)
		}

		for _, raw := range a.ParentSpaceIDs {
			id, scanErr := scanUUID(strings.TrimSpace(raw))
			if scanErr != nil || !id.Valid {
				return errorToolResult("invalid_parent_space_id", "every parent_space_ids entry must be a valid UUID"), nil
			}
			parentSpaceIDs = agentAppendUniqueSpaceID(parentSpaceIDs, id)
		}

		for _, id := range parentSpaceIDs {
			// Writer-bound validation read (§103 validation-read consistency):
			// the explicit parent may have been created moments earlier by the
			// same operator in a chained provisioning flow.
			parent, getErr := deps.Spaces.GetSpaceStrong(ctx, id)
			if getErr != nil {
				return errorToolResult("invalid_parent", "parent space not found"), nil
			}
			if parent.Status != "active" {
				return errorToolResult("invalid_parent", "parent space is not active"), nil
			}
			if !agentIsGeoParentLevel(parent.Level) {
				return errorToolResult("invalid_parent", "parent spaces must be primary country, state, or city spaces"), nil
			}
		}

		// Custom spaces must belong to at least one primary parent. When the
		// caller did not provide one, use the same name/geo keyword inference as
		// the REST route rather than inventing a parent.
		if level == "custom" && len(parentSpaceIDs) == 0 {
			geoCode := ""
			if a.GeoCode != nil {
				geoCode = strings.TrimSpace(*a.GeoCode)
			}
			matchedParentID, matchedParentIDs, linkErr := deps.Spaces.LinkSpaceToPrimarySpaces(ctx, pgtype.UUID{}, name, geoCode)
			if linkErr != nil {
				return errorToolResult("parent_resolution_failed", linkErr.Error()), nil
			}
			if !matchedParentID.Valid {
				return errorToolResult("missing_primary_parent", "custom spaces must be linked to at least one primary space — include a country, state, or city in the space name or parent_space_ids"), nil
			}
			primaryParentID = matchedParentID
			for _, id := range matchedParentIDs {
				parentSpaceIDs = agentAppendUniqueSpaceID(parentSpaceIDs, id)
			}
			parentSpaceIDs = agentAppendUniqueSpaceID(parentSpaceIDs, matchedParentID)
		}

		// WikiContent is deliberately omitted so the column persists SQL NULL
		// exactly like the REST creation route. A jsonb 'null' literal is not
		// equivalent: len() is non-zero downstream (RAG embedding text) and
		// unmarshalling it zeroes a Go map (wiki:populate_facts merge path).
		space, err := deps.Spaces.CreateSpaceWithOwner(ctx, gen.CreateSpaceParams{
			ParentID:       primaryParentID,
			SpaceTypeID:    typeRow.ID,
			Name:           name,
			Slug:           slug,
			Description:    a.Description,
			GeoCode:        a.GeoCode,
			Level:          level,
			Visibility:     visibility,
			PostingPerm:    postingPerm,
			ReplyingPerm:   replyingPerm,
			CommentingPerm: commentingPerm,
			JoiningPerm:    joiningPerm,
			Status:         "active",
		}, userID, parentSpaceIDs)
		if err != nil {
			// Duplicate slugs are a distinct machine-readable code so the host
			// can re-plan with a different slug rather than diagnosing a raw
			// creation failure.
			if errors.Is(err, errpkg.ErrDuplicate) {
				return errorToolResult("space_slug_taken", err.Error()), nil
			}
			return errorToolResult("space_create_failed", err.Error()), nil
		}

		// Match the REST route's asynchronous discovery side effects. Search
		// indexing is unconditional; auto-population is meaningful for primary
		// spaces and wiki-only types, not ordinary custom community spaces.
		if level != "custom" || typeRow.WikiOnly {
			deps.Spaces.EnqueueAutoPopulate(ctx, space.ID)
		}
		deps.Spaces.EnqueueSearchIndex(ctx, space.ID, "index")

		// RAG embedding — fire-and-forget, mirroring POST /api/v1/spaces
		// (§69/ADR-069 BUG-001: spaces are part of the rag.search corpus;
		// without it lane-created spaces stay invisible to rag.search).
		desc := ""
		if a.Description != nil {
			desc = *a.Description
		}
		deps.Spaces.IndexSpaceRAG(ctx, space.ID, visibility, name, desc, nil)

		parentOut := make([]string, 0, len(parentSpaceIDs))
		for _, id := range parentSpaceIDs {
			parentOut = append(parentOut, uuidString(id))
		}

		return successToolResult(map[string]any{
			"space_id":         uuidString(space.ID),
			"name":             space.Name,
			"slug":             space.Slug,
			"level":            space.Level,
			"status":           space.Status,
			"visibility":       space.Visibility,
			"space_type_id":    uuidString(space.SpaceTypeID),
			"space_type_slug":  typeRow.Slug,
			"owner_user_id":    uuidString(userID),
			"parent_space_ids": parentOut,
			"created_at":       timestampString(space.CreatedAt),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// spaces.update (task 9.01e)
// ---------------------------------------------------------------------------

// spacesUpdateArgs is the LLM-produced argument shape for spaces.update.
type spacesUpdateArgs struct {
	SpaceID        string  `json:"space_id"`
	Name           string  `json:"name"`
	Description    *string `json:"description,omitempty"`
	GeoCode        *string `json:"geo_code,omitempty"`
	Visibility     string  `json:"visibility,omitempty"`
	PostingPerm    string  `json:"posting_perm,omitempty"`
	ReplyingPerm   string  `json:"replying_perm,omitempty"`
	CommentingPerm string  `json:"commenting_perm,omitempty"`
	JoiningPerm    string  `json:"joining_perm,omitempty"`
	Status         string  `json:"status,omitempty"`
}

// SpacesUpdateHandler returns a ToolHandler that updates an existing space.
// The executor's RBAC gate checks the required_permission (spaces.edit);
// the tool config sets requires_hitl = true.
func SpacesUpdateHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Spaces == nil {
			return errorToolResult("spaces_unavailable", "spaces service is not configured"), nil
		}

		var a spacesUpdateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		spaceID, err := scanUUID(a.SpaceID)
		if err != nil {
			return errorToolResult("invalid_space_id", "space_id is not a valid UUID"), nil
		}

		if a.Name == "" {
			return errorToolResult("missing_name", "name is required"), nil
		}

		// Fetch existing to preserve fields not in the update args.
		existing, err := deps.Spaces.GetSpace(ctx, spaceID)
		if err != nil {
			return errorToolResult("space_not_found", fmt.Sprintf("space not found: %v", err)), nil
		}

		visibility := a.Visibility
		if visibility == "" {
			visibility = existing.Visibility
		}

		postingPerm := a.PostingPerm
		if postingPerm == "" {
			postingPerm = existing.PostingPerm
		}

		replyingPerm := a.ReplyingPerm
		if replyingPerm == "" {
			replyingPerm = existing.ReplyingPerm
		}

		commentingPerm := a.CommentingPerm
		if commentingPerm == "" {
			commentingPerm = existing.CommentingPerm
		}

		joiningPerm := a.JoiningPerm
		if joiningPerm == "" {
			joiningPerm = existing.JoiningPerm
		}

		status := a.Status
		if status == "" {
			status = existing.Status
		}

		description := a.Description
		if description == nil {
			description = existing.Description
		}

		geoCode := a.GeoCode
		if geoCode == nil {
			geoCode = existing.GeoCode
		}

		space, err := deps.Spaces.UpdateSpace(ctx, gen.UpdateSpaceParams{
			ID: spaceID,

			Name:           a.Name,
			Description:    description,
			WikiContent:    existing.WikiContent,
			GeoCode:        geoCode,
			Visibility:     visibility,
			PostingPerm:    postingPerm,
			ReplyingPerm:   replyingPerm,
			CommentingPerm: commentingPerm,
			JoiningPerm:    joiningPerm,
			Status:         status,
		})
		if err != nil {
			return errorToolResult("space_update_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"space_id":   uuidString(space.ID),
			"name":       space.Name,
			"slug":       space.Slug,
			"status":     space.Status,
			"updated_at": timestampString(space.UpdatedAt),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// Shared row → map converters
// ---------------------------------------------------------------------------

// spaceRowToMap converts a gen.GetSpaceByIDRow to a JSON-safe map.
func spaceRowToMap(s gen.GetSpaceByIDRow) map[string]any {
	m := map[string]any{
		"id": uuidString(s.ID),

		"parent_id":       uuidString(s.ParentID),
		"space_type_id":   uuidString(s.SpaceTypeID),
		"name":            s.Name,
		"slug":            s.Slug,
		"level":           s.Level,
		"member_count":    s.MemberCount,
		"post_count":      s.PostCount,
		"follower_count":  s.FollowerCount,
		"visibility":      s.Visibility,
		"posting_perm":    s.PostingPerm,
		"replying_perm":   s.ReplyingPerm,
		"commenting_perm": s.CommentingPerm,
		"joining_perm":    s.JoiningPerm,
		"status":          s.Status,
		"created_at":      timestampString(s.CreatedAt),
		"updated_at":      timestampString(s.UpdatedAt),
	}
	if s.Description != nil {
		m["description"] = *s.Description
	}

	if s.GeoCode != nil {
		m["geo_code"] = *s.GeoCode
	}

	if s.CurrencyCode != nil {
		m["currency_code"] = *s.CurrencyCode
	}

	return m
}

// spaceByGeoRowToMap converts a gen.GetSpaceByGeoCodeRow to a JSON-safe map.
func spaceByGeoRowToMap(s gen.GetSpaceByGeoCodeRow) map[string]any {
	m := map[string]any{
		"id": uuidString(s.ID),

		"parent_id":       uuidString(s.ParentID),
		"space_type_id":   uuidString(s.SpaceTypeID),
		"name":            s.Name,
		"slug":            s.Slug,
		"level":           s.Level,
		"member_count":    s.MemberCount,
		"post_count":      s.PostCount,
		"follower_count":  s.FollowerCount,
		"visibility":      s.Visibility,
		"posting_perm":    s.PostingPerm,
		"replying_perm":   s.ReplyingPerm,
		"commenting_perm": s.CommentingPerm,
		"joining_perm":    s.JoiningPerm,
		"status":          s.Status,
		"created_at":      timestampString(s.CreatedAt),
		"updated_at":      timestampString(s.UpdatedAt),
	}
	if s.Description != nil {
		m["description"] = *s.Description
	}

	if s.GeoCode != nil {
		m["geo_code"] = *s.GeoCode
	}

	return m
}

// spaceFindByCityRowToMap converts a gen.FindCitySpaceByNameRow to a
// JSON-safe map. This row type has the same columns as GetSpaceByIDRow but
// is a distinct sqlc-generated type.
func spaceFindByCityRowToMap(s gen.FindCitySpaceByNameRow) map[string]any {
	m := map[string]any{
		"id": uuidString(s.ID),

		"parent_id":       uuidString(s.ParentID),
		"space_type_id":   uuidString(s.SpaceTypeID),
		"name":            s.Name,
		"slug":            s.Slug,
		"level":           s.Level,
		"member_count":    s.MemberCount,
		"post_count":      s.PostCount,
		"follower_count":  s.FollowerCount,
		"visibility":      s.Visibility,
		"posting_perm":    s.PostingPerm,
		"replying_perm":   s.ReplyingPerm,
		"commenting_perm": s.CommentingPerm,
		"joining_perm":    s.JoiningPerm,
		"status":          s.Status,
		"created_at":      timestampString(s.CreatedAt),
		"updated_at":      timestampString(s.UpdatedAt),
	}
	if s.Description != nil {
		m["description"] = *s.Description
	}

	if s.GeoCode != nil {
		m["geo_code"] = *s.GeoCode
	}

	return m
}

// spaceListRowToMap converts a gen.ListSpacesRow to a JSON-safe map.
func spaceListRowToMap(s gen.ListSpacesRow) map[string]any {
	m := map[string]any{
		"id":             uuidString(s.ID),
		"parent_id":      uuidString(s.ParentID),
		"space_type_id":  uuidString(s.SpaceTypeID),
		"name":           s.Name,
		"slug":           s.Slug,
		"level":          s.Level,
		"member_count":   s.MemberCount,
		"post_count":     s.PostCount,
		"follower_count": s.FollowerCount,
		"visibility":     s.Visibility,
		"status":         s.Status,
		"created_at":     timestampString(s.CreatedAt),
		"updated_at":     timestampString(s.UpdatedAt),
	}
	if s.Description != nil {
		m["description"] = *s.Description
	}

	if s.GeoCode != nil {
		m["geo_code"] = *s.GeoCode
	}

	return m
}
