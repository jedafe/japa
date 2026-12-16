// Package ai — tools_docs.go implements the documentation tool handlers
// for the AI Agent Executor extended tool catalog (Section 103, Phase 9).
//
// Tools implemented here (Phase 9, tasks 9.03):
//
//   - docs.list     — list all documentation pages (any status)
//   - docs.read     — read a single doc page by ID
//   - docs.create   — create a doc page (admin, HITL)
//   - docs.update   — update a doc page
//   - docs.organize — move/reorder pages in the nav tree
//   - docs.approve  — approve a page in review (agent equivalent of
//     POST /admin/docs/pages/{id}/approve)
//   - docs.publish  — publish an approved page (agent equivalent of
//     POST /admin/docs/pages/{id}/publish)
//
// Docs tools respect the existing nav-tree/document structure (Section 44):
// pages have an audience, parent_id, position, and review_status. The
// review workflow (draft → in_review → approved → published) is preserved
// — docs.create always creates with review_status="draft" and
// docs.update cannot directly publish (the agent never publishes directly,
// per §103).
//
// Privacy: docs are not user data and have no ai_exempt column, so no
// PrivacyTargetFunc is registered. The executor's RBAC gate enforces the
// required_permission on each tool.
//
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Docs tools)
// Ref: japaconnect-engineering/sections/44-documentation-system.md
// Ref: japaconnect-engineering/roadmaps/ROADMAP-AI-AGENT.md (Phase 9, task 9.03)
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
)

// docsAudienceGates mirrors docs.AudienceGates (internal/docs/handlers.go)
// exactly. It is replicated here because internal/docs imports this
// package — the canonical map cannot be imported without a cycle. Only
// internal audiences are gated; every other audience is public per §44.
var docsAudienceGates = map[string]string{
	"moderators": "admin.moderation",
	"admin":      "admin.panel.access",
	// The "*" wildcard is granted only to super-admin roles.
	"superadmin": "*",
}

// canAgentReadDocPage mirrors the REST documentation read model (§103
// cross-surface read enforcement, 2026-12-10): docs.admin holders see the
// full administrative view — any status, any audience; everyone else sees
// published pages only, and only in audiences they may read. A nil
// permission checker degrades conservatively: no staff elevation, gated
// audiences closed.
func canAgentReadDocPage(ctx context.Context, deps *ToolDeps, userID pgtype.UUID, audience, reviewStatus string) bool {
	staff := false
	if deps != nil && deps.Permission != nil {
		staff = deps.Permission.HasPermission(ctx, userID, "docs.admin")
	}
	if staff {
		return true
	}

	if reviewStatus != "published" {
		return false
	}

	required, gated := docsAudienceGates[audience]
	if !gated {
		return true
	}
	if deps == nil || deps.Permission == nil {
		return false
	}

	return deps.Permission.HasPermission(ctx, userID, required)
}

// ---------------------------------------------------------------------------
// docs.list (task 9.03a)
// ---------------------------------------------------------------------------

// DocsListHandler returns a ToolHandler that lists all documentation pages
// for the platform (any status, any audience — the agent needs the full
// catalog for admin operations).
func DocsListHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Docs == nil {
			return errorToolResult("docs_unavailable", "docs service is not configured"), nil
		}

		pages, err := deps.Docs.ListAllDocPages(ctx)
		if err != nil {
			return errorToolResult("docs_list_failed", err.Error()), nil
		}

		results := make([]map[string]any, 0, len(pages))
		for _, p := range pages {
			// Cross-surface read enforcement: non-staff callers see only
			// published pages in audiences they may read — the list shape
			// matches the public REST surface exactly.
			if !canAgentReadDocPage(ctx, deps, userID, p.Audience, p.ReviewStatus) {
				continue
			}
			results = append(results, docsPageToMap(p))
		}

		return successToolResult(map[string]any{
			"pages": results,
			"total": len(results),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// docs.read (task 9.03b)
// ---------------------------------------------------------------------------

// docsReadArgs is the argument shape for docs.read.
type docsReadArgs struct {
	DocID string `json:"doc_id"`
}

// DocsReadHandler returns a ToolHandler that reads a single doc page by ID.
func DocsReadHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Docs == nil {
			return errorToolResult("docs_unavailable", "docs service is not configured"), nil
		}

		var a docsReadArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		docID, err := scanUUID(a.DocID)
		if err != nil {
			return errorToolResult("invalid_doc_id", "doc_id is not a valid UUID"), nil
		}

		page, err := deps.Docs.GetDocPageByID(ctx, docID)
		if err != nil {
			return errorToolResult("doc_not_found", fmt.Sprintf("doc not found: %v", err)), nil
		}

		// Invisible pages are indistinguishable from absent ones — the
		// gate never leaks existence (§103 cross-surface read enforcement).
		if !canAgentReadDocPage(ctx, deps, userID, page.Audience, page.ReviewStatus) {
			return errorToolResult("doc_not_found", "doc not found"), nil
		}

		return successToolResult(map[string]any{
			"page": docsPageToMap(*page),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// docs.create (task 9.03c)
// ---------------------------------------------------------------------------

// docsCreateArgs is the LLM-produced argument shape for docs.create.
type docsCreateArgs struct {
	Title        string          `json:"title"`
	Slug         string          `json:"slug"`
	Audience     string          `json:"audience"`
	Content      json.RawMessage `json:"content,omitempty"`
	ReviewStatus string          `json:"review_status,omitempty"`
	ParentID     *string         `json:"parent_id,omitempty"`
	Position     int32           `json:"position,omitempty"`
	Category     *string         `json:"category,omitempty"`
	Subcategory  *string         `json:"subcategory,omitempty"`
}

// DocsCreateHandler returns a ToolHandler that creates a documentation
// page. The executor's RBAC gate checks the required_permission
// (docs.admin); the tool config sets requires_hitl = true. The review
// status defaults to "draft" — the agent never publishes directly.
func DocsCreateHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Docs == nil {
			return errorToolResultWriteFree("docs_unavailable", "docs service is not configured"), nil
		}

		var a docsCreateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.Title == "" {
			return errorToolResultWriteFree("missing_title", "title is required"), nil
		}

		if a.Slug == "" {
			return errorToolResultWriteFree("missing_slug", "slug is required"), nil
		}

		if a.Audience == "" {
			return errorToolResultWriteFree("missing_audience", "audience is required"), nil
		}

		// The agent never approves or publishes (§44 + §103 amendment) — the
		// approved → published transition is a human reviewer action.
		if a.ReviewStatus == "published" || a.ReviewStatus == "approved" {
			return errorToolResultWriteFree("cannot_publish_directly", "review_status accepts 'draft'/'in_review' only; use docs.approve and docs.publish for the reviewer transitions"), nil
		}

		reviewStatus := a.ReviewStatus
		if reviewStatus == "" {
			reviewStatus = "draft"
		}

		content := normalizeDocContent(a.Content)

		id, err := deps.Docs.CreateDocPage(ctx, DocsCreatePageRequest{
			Title:        a.Title,
			Slug:         a.Slug,
			Audience:     a.Audience,
			Content:      content,
			AIGenerated:  true, // Always mark AI-created docs
			ReviewStatus: reviewStatus,
			ParentID:     a.ParentID,
			Position:     a.Position,
			Category:     a.Category,
			Subcategory:  a.Subcategory,
		}, userID) // stamps created_by — §44 self-review (approver ≠ creator)
		if err != nil {
			return errorToolResultWriteFree("docs_create_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"doc_id":        uuidString(id),
			"title":         a.Title,
			"slug":          a.Slug,
			"audience":      a.Audience,
			"review_status": reviewStatus,
		}), nil
	}
}

// ---------------------------------------------------------------------------
// docs.update (task 9.03d)
// ---------------------------------------------------------------------------

// docsUpdateArgs is the LLM-produced argument shape for docs.update.
type docsUpdateArgs struct {
	DocID        string          `json:"doc_id"`
	Title        string          `json:"title,omitempty"`
	Content      json.RawMessage `json:"content,omitempty"`
	ReviewStatus string          `json:"review_status,omitempty"`
	ParentID     *string         `json:"parent_id,omitempty"`
	Position     *int32          `json:"position,omitempty"`
	Category     *string         `json:"category,omitempty"`
	Subcategory  *string         `json:"subcategory,omitempty"`
}

// DocsUpdateHandler returns a ToolHandler that updates a documentation
// page. The review_status cannot be set to "approved"/"published" by the
// agent — the §44 workflow routes those transitions through the dedicated
// docs.approve / docs.publish tools so reviewer metadata stays truthful.
func DocsUpdateHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Docs == nil {
			return errorToolResultWriteFree("docs_unavailable", "docs service is not configured"), nil
		}

		var a docsUpdateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		docID, err := scanUUID(a.DocID)
		if err != nil {
			return errorToolResultWriteFree("invalid_doc_id", "doc_id is not a valid UUID"), nil
		}

		// The agent never approves or publishes via update (§44 + §103) —
		// reviewer transitions go through docs.approve / docs.publish.
		if a.ReviewStatus == "published" || a.ReviewStatus == "approved" {
			return errorToolResultWriteFree("cannot_publish_directly", "review_status accepts 'draft'/'in_review' only; use docs.approve and docs.publish for the reviewer transitions"), nil
		}

		// Only normalize when content was actually supplied — the service
		// preserves the stored body on nil, and turning an absent field
		// into an empty doc would silently wipe it.
		var content json.RawMessage
		if len(a.Content) > 0 {
			content = normalizeDocContent(a.Content)
		}

		// §44 amendment 2: an absent review_status preserves the stored status
		// (defaulting to draft here would silently unpublish live pages).
		if err := deps.Docs.UpdateDocPage(ctx, docID, DocsUpdatePageRequest{
			Title:        a.Title,
			Content:      content,
			ReviewStatus: a.ReviewStatus,
			ParentID:     a.ParentID,
			Position:     a.Position,
			Category:     a.Category,
			Subcategory:  a.Subcategory,
		}); err != nil {
			return errorToolResultWriteFree("docs_update_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"doc_id":        uuidString(docID),
			"review_status": a.ReviewStatus,
			"updated":       true,
		}), nil
	}
}

// ---------------------------------------------------------------------------
// docs.organize (task 9.03e)
// ---------------------------------------------------------------------------

// docsOrganizeArgs is the LLM-produced argument shape for docs.organize.
type docsOrganizeArgs struct {
	Entries []docsOrganizeEntry `json:"entries"`
}

type docsOrganizeEntry struct {
	DocID    string  `json:"doc_id"`
	ParentID *string `json:"parent_id,omitempty"`
	Position int32   `json:"position"`
}

// DocsOrganizeHandler returns a ToolHandler that reorganizes doc pages in
// the nav tree by updating their parent_id and position. Requires the
// DocsOrganizer bridge — nil returns "not configured".
func DocsOrganizeHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil {
			return errorToolResultWriteFree("docs_unavailable", "tool deps not configured"), nil
		}

		if deps.DocsOrganize == nil {
			return errorToolResultWriteFree("docs_organize_unavailable", "docs.organize bridge is not wired — the docs service does not currently expose a parent_id/position update method"), nil
		}

		var a docsOrganizeArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if len(a.Entries) == 0 {
			return errorToolResultWriteFree("empty_entries", "at least one organize entry is required"), nil
		}

		entries := make([]DocsOrganizeEntry, 0, len(a.Entries))

		for _, e := range a.Entries {
			id, err := scanUUID(e.DocID)
			if err != nil {
				return errorToolResultWriteFree("invalid_doc_id", fmt.Sprintf("doc_id %q is not a valid UUID", e.DocID)), nil
			}

			var parentID *pgtype.UUID

			if e.ParentID != nil && *e.ParentID != "" {
				pid, err := scanUUID(*e.ParentID)
				if err != nil {
					return errorToolResultWriteFree("invalid_parent_id", fmt.Sprintf("parent_id %q is not a valid UUID", *e.ParentID)), nil
				}

				parentID = &pid
			}

			entries = append(entries, DocsOrganizeEntry{
				ID:       id,
				ParentID: parentID,
				Position: e.Position,
			})
		}

		if err := deps.DocsOrganize(ctx, entries); err != nil {
			return errorToolResultWriteFree("docs_organize_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"organized": len(entries),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// docs.approve / docs.publish (reviewer transitions)
// ---------------------------------------------------------------------------

// docsReviewArgs is the argument shape for docs.approve and docs.publish.
type docsReviewArgs struct {
	DocID string `json:"doc_id"`
}

// DocsApproveHandler transitions a page to review_status="approved". The
// calling user is recorded as last_reviewed_by — the human driving the
// agent is the reviewer. Required permission docs.admin.
func DocsApproveHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Docs == nil {
			return errorToolResultWriteFree("docs_unavailable", "docs service is not configured"), nil
		}

		var a docsReviewArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		docID, err := scanUUID(a.DocID)
		if err != nil {
			return errorToolResultWriteFree("invalid_doc_id", "doc_id is not a valid UUID"), nil
		}

		if err := deps.Docs.ApproveDocPage(ctx, docID, userID); err != nil {
			return errorToolResultWriteFree("docs_approve_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"doc_id":        uuidString(docID),
			"review_status": "approved",
		}), nil
	}
}

// DocsPublishHandler transitions an approved page to review_status=
// "published" — the page goes live. The §44 status machine enforces the
// approved precondition at the service layer. Required permission
// docs.admin.
func DocsPublishHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Docs == nil {
			return errorToolResultWriteFree("docs_unavailable", "docs service is not configured"), nil
		}

		var a docsReviewArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		docID, err := scanUUID(a.DocID)
		if err != nil {
			return errorToolResultWriteFree("invalid_doc_id", "doc_id is not a valid UUID"), nil
		}

		if err := deps.Docs.PublishDocPage(ctx, docID, userID); err != nil {
			return errorToolResultWriteFree("docs_publish_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"doc_id":        uuidString(docID),
			"review_status": "published",
		}), nil
	}
}

// ---------------------------------------------------------------------------
// docs.delete (agent equivalent of DELETE /admin/docs/pages/{id})
// ---------------------------------------------------------------------------

// DocsDeleteHandler archives a documentation page. Destructive — the
// ai_tools row carries requires_hitl so the call lands in the review queue.
// Required permission docs.admin.
func DocsDeleteHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Docs == nil {
			return errorToolResultWriteFree("docs_unavailable", "docs service is not configured"), nil
		}

		var a docsReviewArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		docID, err := scanUUID(a.DocID)
		if err != nil {
			return errorToolResultWriteFree("invalid_doc_id", "doc_id is not a valid UUID"), nil
		}

		if err := deps.Docs.DeleteDocPage(ctx, docID); err != nil {
			return errorToolResultWriteFree("docs_delete_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"doc_id":  uuidString(docID),
			"deleted": true,
		}), nil
	}
}

// ---------------------------------------------------------------------------
// Shared converter
// ---------------------------------------------------------------------------

func docsPageToMap(p DocsPage) map[string]any {
	m := map[string]any{
		"id":            p.ID,
		"title":         p.Title,
		"slug":          p.Slug,
		"audience":      p.Audience,
		"ai_generated":  p.AIGenerated,
		"review_status": p.ReviewStatus,
		"position":      p.Position,
		"created_at":    p.CreatedAt,
		"updated_at":    p.UpdatedAt,
	}
	if p.ParentID != nil {
		m["parent_id"] = *p.ParentID
	}

	if p.Category != nil {
		m["category"] = *p.Category
	}

	if p.Subcategory != nil {
		m["subcategory"] = *p.Subcategory
	}

	return m
}

// normalizeDocContent decodes the content argument into canonical TipTap
// JSON. The tool schema declares content as a string, so callers pass the
// document JSON-encoded — storing it raw would persist a jsonb *string*
// (rendered as literal text by editors instead of a document). Unwrap the
// string to the real object; pass through anything already an object, and
// default to an empty doc when absent.
func normalizeDocContent(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`{"type":"doc","content":[]}`)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return json.RawMessage(`{"type":"doc","content":[]}`)
		}
		// Unwrap only structured JSON — a bare "123"/"true"/"null" is a
		// valid JSON scalar but not a document, so it falls through to the
		// plain-text wrap below.
		var v any
		if err := json.Unmarshal([]byte(trimmed), &v); err == nil {
			switch v.(type) {
			case map[string]any:
				return json.RawMessage(trimmed)
			case []any:
				return json.RawMessage(`{"type":"doc","content":` + trimmed + `}`)
			}
		}
		// Plain-text body — wrap it in a minimal document.
		b, _ := json.Marshal(map[string]any{
			"type": "doc",
			"content": []any{map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": s}},
			}},
		})
		return json.RawMessage(b)
	}
	return raw
}
