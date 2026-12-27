// Package ai — tools_wiki.go implements the Destination Wiki agent tools
// (Section 80, Section 103). Wiki body content is revision-gated: the
// write tools here create *pending* revisions through the same Service
// methods the REST routes use, so agent-produced prose still passes
// moderator review. Page flag/provisioning ops (wiki_page.update/.delete
// and the content-less create) stay on the generic catalog writer. The
// discovery tools (wiki_page.list/.read/.revisions.list and
// wiki.entity_fields.get) let the agent find pages, inspect bound field
// groups, and enumerate pending revisions before submitting edits.
//
// Ref: japaconnect-engineering/sections/80-destination-wiki.md
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/worker"
)

// ---------------------------------------------------------------------------
// wiki_page.create — dual mode: with `content` the page is created with an
// initial pending revision (CreatePageWithRevision); without it, a
// provisioning shell page is created (Store.CreatePage). Accepts the
// standard catalog-op {payload: {...}} argument shape.
// ---------------------------------------------------------------------------

// WikiPageCreateHandler returns a ToolHandler for wiki_page.create. It
// replaces the generic writer registration (registered after the
// WritableToolOps loop) so content-bearing creates flow through the §80
// revision queue. When deps.Wiki is unwired the handler falls back to
// the generic registry writer for content-less shell creates — a payload
// carrying content still reports wiki_unavailable rather than silently
// dropping the body.
func WikiPageCreateHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		payload, err := payloadFromArgs(args)
		if err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if deps == nil || deps.Wiki == nil {
			return wikiCreateFallback(ctx, deps, userID, payload)
		}

		slug, _ := payload["slug"].(string)
		if slug == "" {
			return errorToolResultWriteFree("missing_slug", "slug is required"), nil
		}

		title, _ := payload["title"].(string)
		if title == "" {
			return errorToolResultWriteFree("missing_title", "title is required"), nil
		}

		category, _ := payload["category"].(string)
		if category == "" {
			category = "general"
		}

		content, err := rawContent(payload["content"])
		if err != nil {
			return errorToolResultWriteFree("invalid_content", fmt.Sprintf("invalid content: %v", err)), nil
		}

		if len(content) > 0 {
			return wikiCreateWithRevision(ctx, deps, userID, payload, slug, title, category, content)
		}

		// Content-less payload → provisioning shell create (unchanged
		// behaviour for callers that manage page bodies separately).
		spaceID, err := wikiSpaceID(ctx, deps.Wiki, payload)
		if err != nil {
			return errorToolResultWriteFree("invalid_space", err.Error()), nil
		}

		pageID, err := deps.Wiki.CreatePageShell(ctx, spaceID, userID, slug, title, category)
		if err != nil {
			return errorToolResultWriteFree("wiki_create_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"page_id": pageID,
			"slug":    slug,
			"status":  "created",
		}), nil
	}
}

// wikiCreateFallback handles wiki_page.create when the dedicated wiki
// service is unwired: content-less payloads degrade to the generic
// registry writer (shell create); a content-bearing payload is refused
// instead of silently dropping the body into a shell page.
func wikiCreateFallback(ctx context.Context, deps *ToolDeps, userID pgtype.UUID, payload map[string]any) (*ToolResult, error) {
	if content, _ := rawContent(payload["content"]); len(content) > 0 {
		return errorToolResultWriteFree("wiki_unavailable", "wiki service is not configured; content-bearing creates need the §80 revision path"), nil
	}

	if deps == nil || deps.ToolsRegistry == nil {
		return errorToolResult("wiki_unavailable", "wiki service is not configured"), nil
	}

	record, err := deps.ToolsRegistry.CreateTool(ctx, userID, "wiki_page", payload)
	if err != nil {
		return errorToolResultWriteFree("wiki_create_failed", err.Error()), nil
	}

	return successToolResult(map[string]any{
		"tool_type": "wiki_page",
		"record":    record,
	}), nil
}

// wikiRevisionGateError applies the §80 community-edits and reputation
// gates shared by content-bearing creates and revision submissions. Empty
// strings mean the actor may write. The points lookup fails closed because
// the gate is a community-abuse control, not optional telemetry.
func wikiRevisionGateError(ctx context.Context, deps *ToolDeps, userID pgtype.UUID) (string, string) {
	// When community edits are disabled only wiki.review/wiki.manage holders
	// may submit, mirroring HandleSubmitRevision.
	isMod := deps.Permission != nil &&
		(deps.Permission.HasPermission(ctx, userID, "wiki.review") ||
			deps.Permission.HasPermission(ctx, userID, "wiki.manage"))
	if !deps.Wiki.CommunityEditsAllowed(ctx) && !isMod {
		return "community_edits_disabled", "community edits are currently disabled for this wiki"
	}

	// Reputation gate (wiki.min_reputation_to_edit). §80 Super-Admin Direct
	// Publish: super_admins bypass — the floor is a community contribution
	// gate, not an admin restriction (mirrors checkReputationGate).
	if threshold := deps.Wiki.MinReputationToEdit(ctx); threshold > 0 && !actorIsSuperAdmin(ctx, deps, userID) {
		if deps.Points == nil {
			return "reputation_check_unavailable", "reputation verification is currently unavailable"
		}

		points, err := deps.Points.GetPointsBalance(ctx, userID)
		if err != nil {
			return "reputation_check_failed", "failed to verify reputation"
		}

		if points < int64(threshold) {
			return "insufficient_reputation", "you need more reputation to edit this wiki page"
		}
	}

	return "", ""
}

// wikiCreateWithRevision handles the content-bearing branch of
// wiki_page.create — page + initial pending revision in one transaction.
func wikiCreateWithRevision(ctx context.Context, deps *ToolDeps, userID pgtype.UUID, payload map[string]any, slug, title, category string, content json.RawMessage) (*ToolResult, error) {
	if code, message := wikiRevisionGateError(ctx, deps, userID); code != "" {
		return errorToolResultWriteFree(code, message), nil
	}

	spaceSlug, _ := payload["space_slug"].(string)
	if spaceSlug == "" {
		id, err := wikiSpaceID(ctx, deps.Wiki, payload)
		if err != nil {
			return errorToolResultWriteFree("invalid_space", err.Error()), nil
		}

		spaceSlug, err = deps.Wiki.SpaceSlugByID(ctx, id)
		if err != nil {
			return errorToolResultWriteFree("invalid_space", fmt.Sprintf("could not resolve space: %v", err)), nil
		}
	}

	var position *int32

	if v, ok := payload["position"]; ok && v != nil {
		if f, ok := v.(float64); ok {
			p := int32(f)
			position = &p
		}
	}

	summary, _ := payload["summary"].(string)

	pageID, revID, pageSlug, autoApproved, err := deps.Wiki.CreatePageWithRevision(ctx, userID, WikiCreatePageInput{
		SpaceSlug: spaceSlug,
		Slug:      slug,
		Title:     title,
		Category:  category,
		Content:   content,
		Summary:   summary,
		Position:  position,
	})
	if err != nil {
		return errorToolResultWriteFree("wiki_create_failed", err.Error()), nil
	}

	status := "pending"
	if autoApproved {
		status = "approved"
	}

	return successToolResult(map[string]any{
		"page_id":       pageID,
		"revision_id":   revID,
		"slug":          pageSlug,
		"status":        status,
		"auto_approved": autoApproved,
	}), nil
}

// ---------------------------------------------------------------------------
// wiki_page.submit_revision — body edit on an existing page, stored as a
// pending revision (§80). Mirrors the REST gates: community_edits and the
// min_reputation_to_edit threshold.
// ---------------------------------------------------------------------------

type wikiSubmitRevisionArgs struct {
	SpaceSlug string          `json:"space_slug"`
	PageSlug  string          `json:"page_slug"`
	Content   json.RawMessage `json:"content"`
	// Ops carries §80 community field ops (structured edits). When present
	// the submission stores a single fields/mixed revision — prose and ops
	// approve atomically, matching the REST route.
	Ops     json.RawMessage `json:"ops"`
	Summary string          `json:"summary"`
}

// WikiPageSubmitRevisionHandler returns a ToolHandler for
// wiki_page.submit_revision — the agent path for wiki content and
// structured-field updates.
func WikiPageSubmitRevisionHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Wiki == nil {
			return errorToolResultWriteFree("wiki_unavailable", "wiki service is not configured"), nil
		}

		var a wikiSubmitRevisionArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.SpaceSlug == "" || a.PageSlug == "" {
			return errorToolResultWriteFree("missing_slug", "space_slug and page_slug are required"), nil
		}

		hasOps := len(a.Ops) > 0 && string(a.Ops) != "null" && string(a.Ops) != "[]"
		if len(a.Content) == 0 && !hasOps {
			return errorToolResultWriteFree("missing_content", "content or field ops are required"), nil
		}

		if code, message := wikiRevisionGateError(ctx, deps, userID); code != "" {
			return errorToolResultWriteFree(code, message), nil
		}

		// Field-ops path (§80 structured edits): gated by the
		// wiki.structured_edits feature flag; wiki.fields.manage holders
		// auto-apply their ops instead of queueing.
		if hasOps {
			if !deps.Wiki.StructuredEditsEnabled(ctx) {
				return errorToolResultWriteFree("feature_disabled", "structured field edits are not available"), nil
			}

			canManage := deps.Permission != nil &&
				deps.Permission.HasPermission(ctx, userID, "wiki.fields.manage")

			revID, autoApproved, err := deps.Wiki.SubmitFieldOps(ctx, userID, a.SpaceSlug, a.PageSlug, a.Content, a.Ops, a.Summary, canManage)
			if err != nil {
				return errorToolResultWriteFree("wiki_submit_failed", err.Error()), nil
			}

			status := "pending"
			if autoApproved {
				status = "approved"
			}

			return successToolResult(map[string]any{
				"revision_id":   revID,
				"status":        status,
				"auto_approved": autoApproved,
			}), nil
		}

		revID, autoApproved, err := deps.Wiki.SubmitRevision(ctx, userID, a.SpaceSlug, a.PageSlug, a.Content, a.Summary)
		if err != nil {
			return errorToolResultWriteFree("wiki_submit_failed", err.Error()), nil
		}

		// §80 Super-Admin Direct Publish: the service approves super-admin
		// submissions in-line — report that truthfully, mirroring the REST
		// route, so the caller never mistakes live content for queued review.
		status := "pending"
		if autoApproved {
			status = "approved"
		}

		return successToolResult(map[string]any{
			"revision_id":   revID,
			"status":        status,
			"auto_approved": autoApproved,
		}), nil
	}
}

// ---------------------------------------------------------------------------
// wiki_page.list — the admin page index (GET /admin/wiki). Used to find
// pages (e.g. unfilled stubs) by space, category, or latest-revision status
// before submitting edits. Seeded required permission: wiki.review.
// ---------------------------------------------------------------------------

type wikiListPagesArgs struct {
	SpaceSlug string `json:"space_slug"`
	Category  string `json:"category"`
	Status    string `json:"status"`
	Q         string `json:"q"`
	IsActive  *bool  `json:"is_active"`
	Page      int32  `json:"page"`
	Limit     int32  `json:"limit"`
}

// WikiPageListHandler returns a ToolHandler for wiki_page.list.
func WikiPageListHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Wiki == nil {
			return errorToolResult("wiki_unavailable", "wiki service is not configured"), nil
		}

		var a wikiListPagesArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		pages, total, err := deps.Wiki.ListPages(ctx, WikiPageListFilter(a))
		if err != nil {
			return errorToolResult("wiki_list_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"pages": pages,
			"total": total,
			"page":  a.Page,
			"limit": a.Limit,
		}), nil
	}
}

// ---------------------------------------------------------------------------
// wiki_page.read — the full page detail (GET /wiki/{space}/{page}): approved
// content plus the bound field group's schema and current values. Public
// read — no required permission; the service still applies per-field
// visibility rules for the calling user.
// ---------------------------------------------------------------------------

type wikiReadPageArgs struct {
	SpaceSlug string `json:"space_slug"`
	PageSlug  string `json:"page_slug"`
}

// WikiPageReadHandler returns a ToolHandler for wiki_page.read.
func WikiPageReadHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Wiki == nil {
			return errorToolResult("wiki_unavailable", "wiki service is not configured"), nil
		}

		var a wikiReadPageArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.SpaceSlug == "" || a.PageSlug == "" {
			return errorToolResult("missing_slug", "space_slug and page_slug are required"), nil
		}

		page, err := deps.Wiki.GetPageDetail(ctx, userID, a.SpaceSlug, a.PageSlug)
		if err != nil {
			return errorToolResult("wiki_read_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{"page": page}), nil
	}
}

// ---------------------------------------------------------------------------
// wiki_page.revisions.list — revision discovery in three scopes:
//   - entity_type + entity_id → fields/mixed revisions targeting an entity
//   - space_slug + page_slug  → one page's revision history
//   - neither                 → the global review queue (requires wiki.review)
// Pending bodies are redacted by the service for non-reviewers.
// ---------------------------------------------------------------------------

type wikiListRevisionsArgs struct {
	SpaceSlug  string `json:"space_slug"`
	PageSlug   string `json:"page_slug"`
	EntityType string `json:"entity_type"`
	EntityID   string `json:"entity_id"`
	Status     string `json:"status"`
	Kind       string `json:"kind"`
	Q          string `json:"q"`
	Page       int32  `json:"page"`
	Limit      int32  `json:"limit"`
}

// WikiPageRevisionsListHandler returns a ToolHandler for
// wiki_page.revisions.list.
func WikiPageRevisionsListHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Wiki == nil {
			return errorToolResult("wiki_unavailable", "wiki service is not configured"), nil
		}

		var a wikiListRevisionsArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		canReview := deps.Permission != nil &&
			deps.Permission.HasPermission(ctx, userID, "wiki.review")

		var revs []WikiRevisionInfo

		var total int64

		var err error

		switch {
		case a.EntityType != "" || a.EntityID != "":
			var entityID pgtype.UUID

			entityID, err = scanUUID(a.EntityID)
			if err != nil || a.EntityType == "" {
				return errorToolResult("invalid_entity", "entity_type and a valid entity_id are required together"), nil
			}

			revs, total, err = deps.Wiki.ListEntityRevisions(ctx, userID, canReview, a.EntityType, entityID, a.Page, a.Limit)
		case a.SpaceSlug != "" && a.PageSlug != "":
			revs, total, err = deps.Wiki.ListRevisionHistory(ctx, userID, canReview, a.SpaceSlug, a.PageSlug, a.Page, a.Limit)
		default:
			// Global queue mirrors GET /admin/wiki/revisions (wiki.review).
			if !canReview {
				return errorToolResult("permission_denied", "wiki.review is required to list the global revision queue; pass space_slug+page_slug or entity_type+entity_id for a scoped listing"), nil
			}

			revs, total, err = deps.Wiki.ListRevisions(ctx, a.Kind, a.Status, a.Q, a.Page, a.Limit)
		}

		if err != nil {
			return errorToolResult("wiki_revisions_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"revisions": revs,
			"total":     total,
			"page":      a.Page,
			"limit":     a.Limit,
		}), nil
	}
}

// ---------------------------------------------------------------------------
// wiki.entity_fields.get — an entity's assigned field groups with current
// values and per-field edit permissions (GET /wiki/entities/:type/:id/fields).
// The agent calls this to learn which field_keys a set_value op may fill.
// Public read — no required permission.
// ---------------------------------------------------------------------------

type wikiEntityFieldsArgs struct {
	EntityType string `json:"entity_type"`
	EntityID   string `json:"entity_id"`
}

// WikiEntityFieldsHandler returns a ToolHandler for wiki.entity_fields.get.
func WikiEntityFieldsHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Wiki == nil {
			return errorToolResult("wiki_unavailable", "wiki service is not configured"), nil
		}

		var a wikiEntityFieldsArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		entityID, err := scanUUID(a.EntityID)
		if err != nil || a.EntityType == "" {
			return errorToolResult("invalid_entity", "entity_type and a valid entity_id are required"), nil
		}

		fields, err := deps.Wiki.GetEntityFields(ctx, userID, a.EntityType, entityID)
		if err != nil {
			return errorToolResult("wiki_fields_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{"entity_fields": fields}), nil
	}
}

// ---------------------------------------------------------------------------
// wiki_page.review_revision — approve or reject a pending revision (the
// agent equivalent of POST /admin/wiki/revisions/:id/approve|reject).
// ---------------------------------------------------------------------------

type wikiReviewRevisionArgs struct {
	RevisionID string `json:"revision_id"`
	Action     string `json:"action"` // "approve" | "reject"
	Notes      string `json:"notes"`
}

// WikiPageReviewRevisionHandler returns a ToolHandler for
// wiki_page.review_revision. Required permission (seeded): wiki.review.
func WikiPageReviewRevisionHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Wiki == nil {
			return errorToolResultWriteFree("wiki_unavailable", "wiki service is not configured"), nil
		}

		var a wikiReviewRevisionArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		revID, err := scanUUID(a.RevisionID)
		if err != nil {
			return errorToolResultWriteFree("invalid_revision_id", "revision_id must be a UUID"), nil
		}

		switch a.Action {
		case "approve":
			if err := deps.Wiki.ApproveRevision(ctx, revID, userID, a.Notes); err != nil {
				return errorToolResultWriteFree("wiki_approve_failed", err.Error()), nil
			}
		case "reject":
			if err := deps.Wiki.RejectRevision(ctx, revID, userID, a.Notes); err != nil {
				return errorToolResultWriteFree("wiki_reject_failed", err.Error()), nil
			}
		default:
			return errorToolResultWriteFree("invalid_action", "action must be \"approve\" or \"reject\""), nil
		}

		return successToolResult(map[string]any{
			"revision_id": a.RevisionID,
			"action":      a.Action,
			"status":      "done",
		}), nil
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// wiki.generate_draft — the ADR-088 Content Agent pipeline exposed to agent
// callers (§103, migration 001307). Generated prose always lands as a
// pending ai_generated revision — on the existing page when (space, slug)
// resolves (the stub-filling workflow), or on a page the call provisions
// with its template binding. Publication still requires moderator review
// via wiki_page.review_revision, so the tool carries requires_hitl=false.
// ---------------------------------------------------------------------------

// Wiki generation sentinel errors. The wiki package's own sentinels cannot
// be referenced here (internal/wiki imports internal/ai — a cycle), so the
// wiring-layer adapter translates them into these values and handlers map
// them with errors.Is.
var (
	ErrWikiGenerationPageLocked   = errors.New("wiki page is locked")
	ErrWikiGenerationSpaceMissing = errors.New("wiki space not found")
	ErrWikiGenerationPageRemoved  = errors.New("wiki page has been removed")
	ErrWikiGenerationDuplicate    = errors.New("generated content duplicates the current revision")
)

type wikiGenerateDraftArgs struct {
	SpaceSlug string `json:"space_slug"`
	PageSlug  string `json:"page_slug"`
	Title     string `json:"title"`
	Category  string `json:"category"`
	Prompt    string `json:"prompt"`
}

// WikiGenerateDraftHandler returns a ToolHandler for wiki.generate_draft.
func WikiGenerateDraftHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Wiki == nil {
			return errorToolResultWriteFree("wiki_unavailable", "wiki service is not configured"), nil
		}

		var a wikiGenerateDraftArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.SpaceSlug == "" {
			return errorToolResultWriteFree("missing_space", "space_slug is required"), nil
		}

		if a.PageSlug == "" && a.Title == "" {
			return errorToolResultWriteFree("missing_target", "page_slug or title is required"), nil
		}

		result, err := deps.Wiki.GenerateDraft(ctx, userID, WikiGenerateDraftInput{
			SpaceSlug: a.SpaceSlug,
			PageSlug:  a.PageSlug,
			Title:     a.Title,
			Category:  a.Category,
			Prompt:    a.Prompt,
		})
		if err != nil {
			switch {
			case errors.Is(err, ErrWikiGenerationPageLocked):
				return errorToolResultWriteFree("page_locked", "this wiki page is locked to moderator edits — generation refused"), nil
			case errors.Is(err, ErrWikiGenerationSpaceMissing):
				return errorToolResultWriteFree("space_not_found", "destination space not found"), nil
			case errors.Is(err, ErrWikiGenerationPageRemoved):
				return errorToolResultWriteFree("page_removed", "the wiki page was removed — generation will not resurrect it"), nil
			case errors.Is(err, ErrWikiGenerationDuplicate):
				return errorToolResultWriteFree("duplicate_content", "the generated draft duplicates the page's current pending content — supply editorial direction in prompt to vary it"), nil
			default:
				return errorToolResult("wiki_generate_failed", err.Error()), nil
			}
		}

		return successToolResult(map[string]any{
			"page_id":      result.PageID,
			"page_slug":    result.PageSlug,
			"revision_id":  result.RevisionID,
			"page_created": result.PageCreated,
			"status":       "pending_review",
		}), nil
	}
}

// ---------------------------------------------------------------------------
// wiki.refresh_space — batch-refresh the existing wiki pages of one space
// through grounded composition (spec 2026-12-23 amendment 2). One
// wiki:refresh_page task per page: asynchronous, minutes-scale per page,
// each landing as a pending revision under the standard wiki review gate.
// Bulk *creation* is the campaign path — this tool never creates pages.
// ---------------------------------------------------------------------------

type wikiRefreshSpaceArgs struct {
	SpaceSlug string `json:"space_slug"`
	Category  string `json:"category"`
	Direction string `json:"direction"`
	Limit     int    `json:"limit"`
}

// wikiRefreshSpaceDefaultLimit bounds an unbounded fan-out; the hard cap
// keeps a single call honest about truncation rather than silently
// dropping pages.
const (
	wikiRefreshSpaceDefaultLimit = 100
	wikiRefreshSpaceMaxLimit     = 200

	// wikiRefreshDedupWindow is the window during which a second same-input
	// refresh of the same page is refused at enqueue time. Executor-level
	// idempotency (§103) only dedupes replays of one operation carrying a
	// client_operation_id; it cannot see that two distinct operations fan
	// out onto the same page. The window covers worst-case composition
	// (minutes-scale agent sessions) while still allowing deliberate
	// iteration — a changed direction is a different payload and passes
	// through immediately.
	wikiRefreshDedupWindow = 45 * time.Minute
)

// WikiRefreshSpaceHandler returns a ToolHandler for wiki.refresh_space.
func WikiRefreshSpaceHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Wiki == nil {
			return errorToolResultWriteFree("wiki_unavailable", "wiki service is not configured"), nil
		}

		if deps.TaskEnqueuer == nil {
			return errorToolResult("refresh_unavailable", "background task enqueuer is not configured"), nil
		}

		var a wikiRefreshSpaceArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.SpaceSlug == "" {
			return errorToolResultWriteFree("missing_space", "space_slug is required"), nil
		}

		pages, err := deps.Wiki.ListRefreshablePages(ctx, a.SpaceSlug)
		if err != nil {
			if errors.Is(err, ErrWikiGenerationSpaceMissing) {
				return errorToolResultWriteFree("space_not_found", "destination space not found"), nil
			}

			return errorToolResult("wiki_refresh_failed", err.Error()), nil
		}

		enqueued, duplicates, eligible, skippedLocked, limit, batchErr := enqueueWikiRefreshBatch(deps, a, pages, userID)
		if batchErr != nil {
			return errorToolResult("wiki_refresh_failed", batchErr.Error()), nil
		}

		return successToolResult(map[string]any{
			"space_slug":            a.SpaceSlug,
			"enqueued":              enqueued,
			"duplicates_folded":     duplicates,
			"eligible":              eligible,
			"skipped_locked":        skippedLocked,
			"truncated":             eligible > enqueued,
			"limit":                 limit,
			"status":                "enqueued",
			"note":                  "Refresh tasks are composing in the background — minutes-scale per page. Each lands as a pending revision under the wiki review gate; none is live yet. Do not report the refresh as complete.",
			"creation_is_elsewhere": "This tool refreshes existing pages only. Bulk creation of new wiki pages routes through content.campaign.create with content_type wiki_page.",
		}), nil
	}
}

// enqueueWikiRefreshBatch fans one wiki:refresh_page task out per eligible
// page, honoring the category filter, the locked-page skip, and the batch
// limit. Per-page enqueue failures degrade to a warn-and-continue: the batch
// is best-effort fan-out, and the truncated/eligible counts in the result
// keep the caller honest about coverage.
func enqueueWikiRefreshBatch(deps *ToolDeps, a wikiRefreshSpaceArgs, pages []WikiRefreshablePage, userID pgtype.UUID) (enqueued, duplicates, eligible, skippedLocked, limit int, err error) {
	limit = a.Limit
	if limit <= 0 {
		limit = wikiRefreshSpaceDefaultLimit
	}

	if limit > wikiRefreshSpaceMaxLimit {
		limit = wikiRefreshSpaceMaxLimit
	}

	for _, page := range pages {
		if a.Category != "" && page.Category != a.Category {
			continue
		}

		if page.IsLocked {
			skippedLocked++

			continue
		}

		eligible++

		if enqueued >= limit {
			continue
		}

		payload, marshalErr := json.Marshal(map[string]string{
			"space_slug":    a.SpaceSlug,
			"page_slug":     page.Slug,
			"direction":     a.Direction,
			"actor_user_id": userID.String(),
		})
		if marshalErr != nil {
			return 0, 0, 0, 0, 0, marshalErr
		}

		enqErr := deps.TaskEnqueuer.Enqueue(worker.TypeWikiRefreshPage, payload, asynq.Unique(wikiRefreshDedupWindow))
		switch {
		case errors.Is(enqErr, asynq.ErrDuplicateTask):
			// An identical same-direction refresh of this page is already
			// queued or recently ran — folding it in is correct dedup, not
			// a failure.
			duplicates++
		case enqErr != nil:
			slog.Warn("wiki.refresh_space: enqueue failed", "space", a.SpaceSlug, "page", page.Slug, "error", enqErr)

			continue
		default:
			enqueued++
		}
	}

	return enqueued, duplicates, eligible, skippedLocked, limit, nil
}

// rawContent converts a payload `content` value to json.RawMessage. The
// value may be a TipTap doc object (map) or a plain string (markdown/HTML —
// the service normalizes either form per BUG-020).
func rawContent(v any) (json.RawMessage, error) {
	if v == nil {
		return nil, nil
	}

	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}

	if string(raw) == `""` || string(raw) == "null" {
		return nil, nil
	}

	return raw, nil
}

// wikiSpaceID resolves the target space UUID from payload keys
// space_id (UUID) or space_slug.
func wikiSpaceID(ctx context.Context, wiki WikiAgentService, payload map[string]any) (pgtype.UUID, error) {
	if s, _ := payload["space_id"].(string); s != "" {
		return scanUUID(s)
	}

	if slug, _ := payload["space_slug"].(string); slug != "" {
		return wiki.SpaceIDBySlug(ctx, slug)
	}

	return pgtype.UUID{}, errors.New("space_id or space_slug is required")
}
