// Server-versioned MCP prompt templates (§119 v1.6). Prompts encode the
// editorial workflows clients orchestrate — publishing, wiki drafting — so
// integrations never hardcode instructions that can drift from the server's
// tool contracts. The list is static per release, templates render through
// text/template, and visibility is anchor-tool gated: a prompt appears only
// when the caller could invoke the primary write tool of its workflow.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"text/template"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/auth"
)

type promptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
	// Default is server-side rendering input only — the MCP PromptArgument
	// wire shape is exactly {name, description?, required?}, so this field
	// must never serialize into prompts/list output.
	Default     string `json:"-"`
}

type promptDefinition struct {
	Name        string
	Title       string
	Description string
	AnchorTool  string
	Arguments   []promptArgument
	Template    string
}

// promptCatalog is the static release-versioned registry. Order here is
// cosmetic — prompts/list sorts by name for a stable wire shape.
var promptCatalog = []promptDefinition{
	{
		Name:        "publish-content",
		Title:       "Publish Content",
		Description: "End-to-end JapaConnect publishing workflow: preflight, idempotent creation, human-review handling, and verification.",
		AnchorTool:  "content.create",
		Arguments: []promptArgument{
			{Name: "topic", Description: "What the content is about", Required: true},
			{Name: "content_type", Description: "Platform content type (blog_post, guide, news, article, story, review, event, list, ...) — defaults to blog_post when omitted", Default: "blog_post"},
			{Name: "visibility", Description: "Target audience: public, members, or private — defaults to public when omitted", Default: "public"},
		},
		Template: publishContentTemplate,
	},
	{
		Name:        "wiki-destination-draft",
		Title:       "Wiki Destination Draft",
		Description: "Draft or regenerate a destination wiki page through the generation pipeline, landing as a pending revision for moderator review.",
		AnchorTool:  "wiki.generate_draft",
		Arguments: []promptArgument{
			{Name: "destination", Description: "The destination the page covers — a country or city (e.g. \"Canada\", \"Toronto\")", Required: true},
			{Name: "focus", Description: "Optional editorial focus (e.g. \"student visas\", \"cost of living\", \"housing\")", Default: ""},
		},
		Template: wikiDestinationDraftTemplate,
	},
}

// publishContentTemplate is the editorial core of the publishing workflow.
// Keep it accurate to the tool contracts — this text is what every connected
// client will execute against content.create/preflight/verify.
const publishContentTemplate = `You are publishing content to JapaConnect on behalf of the user.

Topic: {{.topic}}
Content type: {{.content_type}}
Target visibility: {{.visibility}}

Follow this workflow in order. Do not skip steps.

1. DRAFT the piece first, before any tool calls. House style:
   - Write for a migration-information audience: people planning or executing a move abroad. Be factual, specific, and current — never present immigration outcomes as certain, and flag where rules change or vary by nationality.
   - Structure for scanning: a clear introduction, headed sections, short paragraphs, lists where they help.
   - The body is plain prose/markdown-ish text. No raw HTML, no fabricated statistics, no invented quotes.
   - Choose an accurate, specific title — it is the deduplication key in the next step.

2. PREFLIGHT before writing anything. Call publishing.preflight with the title, content_type, and tags.
   - It returns duplicate-risk matches, requires_hitl, and the recommended write tool.
   - If it surfaces strong duplicate matches, STOP and show them to the user. Ask whether to proceed, update the existing piece instead, or change angle. Never create a near-duplicate without explicit user consent.

3. CREATE with content.create.
   - ALWAYS generate a client_operation_id (a UUID is fine) and pass it on the call. Keep it for the whole operation.
   - If the call times out or fails ambiguously, retry with the SAME client_operation_id — the server deduplicates on it. Never invent a fresh key for a retry: that is how double-publishes happen.
   - Fill the SEO fields while you are here: meta_title, meta_description, tags, and a featured_image_id if the user has supplied one.
   - Set visibility to {{.visibility}} unless the user says otherwise. Omitting visibility on update preserves the current value; it does not reset to public.

4. HUMAN REVIEW is structural on this platform. If the result status is hitl_queued, that is SUCCESS — the content exists as a pending draft awaiting a moderator.
   - Tell the user it is queued for review. Do not retry the write, do not look for a way around review, and do not claim the piece is live.

5. VERIFY the outcome with publishing.verify on the returned content id.
   - Report exists/live/visibility exactly as they come back.
   - If the piece is still a draft (pending review) or its visibility is narrower than public, say so plainly — never report it as publicly live when it is not.
   - A verify result of exists:false after a successful create means a visibility or permission problem, not necessarily a lost write — report it and stop rather than re-creating.`

const wikiDestinationDraftTemplate = `You are drafting destination wiki content on JapaConnect on behalf of the user.

Destination: {{.destination}}
{{if .focus}}Editorial focus: {{.focus}}
{{end}}
Follow this workflow in order.

1. GENERATE through the pipeline. All wiki drafting goes through wiki.generate_draft with space_slug for the destination space and either page_slug (existing page) or title (new page). Never write wiki page content freehand through other tools — the pipeline binds the page to its template and provenance.
   - Put the editorial direction in the prompt argument: the focus areas, the audience angle, anything the draft must cover or avoid.{{if .focus}} Include the focus above.{{end}}

2. UNDERSTAND the outcome. Generation always lands as a PENDING ai_generated revision — nothing is published by the call itself. A moderator reviews and publishes it.
   - Tell the user the draft is pending review. Never present a generated draft as live content.
   - The result carries page_id, page_slug, revision_id, and page_created — report them so the user can find the draft.

3. HANDLE the sentinels accurately:
   - page_locked: the page is locked to moderator edits. Generation is refused — tell the user; do not retry.
   - page_removed: the page was removed and generation will not resurrect it. Tell the user rather than working around it.
   - duplicate_content: the draft duplicates the page's current content. Regenerate with more specific editorial direction in prompt to vary it — this is the one sentinel where a retry makes sense.
   - space_not_found: the destination space does not exist yet. Report it; do not guess a different slug.

4. HOUSE STYLE for destination pages, which the prompt argument should reinforce:
   - Factual and current: visa categories, costs, and processes change — present them as of-the-moment information, never as permanent fact.
   - No immigration advice as certainty: describe pathways and requirements, do not tell the reader what they personally qualify for.
   - Structured for scanning: headed sections, short paragraphs, concrete numbers where they are verifiable.`

// ---------------------------------------------------------------------------
// prompts/list
// ---------------------------------------------------------------------------

type listPromptsResult struct {
	Prompts []mcpPrompt `json:"prompts"`
}

type mcpPrompt struct {
	Name        string           `json:"name"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description,omitempty"`
	Arguments   []promptArgument `json:"arguments,omitempty"`
}

// promptAllowed implements the §119 v1.6 anchor-tool gate: the prompt is
// visible only when the caller could invoke the workflow's primary write
// tool — present in the RBAC-filtered catalog AND not denied by the
// credential/tier gate. Callers that already resolved the catalog pass it
// in (nil forces a fresh lookup) so prompts/list scans it once per request
// rather than once per prompt.
func (s *Server) promptAllowed(ctx context.Context, user *auth.AuthenticatedUser, def promptDefinition, tier string, catalog []ai.ToolConfig) bool {
	if catalog == nil {
		if !s.toolInCatalog(ctx, user, def.AnchorTool) {
			return false
		}
	} else {
		found := false

		for _, tc := range catalog {
			if tc.FunctionName == def.AnchorTool {
				found = true

				break
			}
		}

		if !found {
			return false
		}
	}

	return s.toolDeniedWithTier(ctx, user, def.AnchorTool, tier) == ""
}

func (s *Server) handlePromptsList(ctx context.Context, user *auth.AuthenticatedUser, req *jsonRPCRequest) (*jsonRPCResponse, bool) {
	prompts := make([]mcpPrompt, 0, len(promptCatalog))

	var tier string

	tierResolved := false

	defs := append([]promptDefinition(nil), promptCatalog...)
	sort.Slice(defs, func(i, j int) bool { return defs[i].Name < defs[j].Name })

	catalog := s.registry.CatalogForUser(ctx, s.perms, user.UserID)

	for _, def := range defs {
		if g, gated := apiKeyToolGates[def.AnchorTool]; gated && g.minTier != "" && !tierResolved {
			tier = s.callerTier(ctx, user.UserID)
			tierResolved = true
		}

		if !s.promptAllowed(ctx, user, def, tier, catalog) {
			continue
		}

		prompts = append(prompts, mcpPrompt{
			Name:        def.Name,
			Title:       def.Title,
			Description: def.Description,
			Arguments:   def.Arguments,
		})
	}

	return &jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: listPromptsResult{Prompts: prompts}}, false
}

// ---------------------------------------------------------------------------
// prompts/get
// ---------------------------------------------------------------------------

type getPromptRequest struct {
	Name      string            `json:"name"`
	Arguments map[string]string `json:"arguments"`
}

type promptMessage struct {
	Role    string     `json:"role"`
	Content mcpContent `json:"content"`
}

type getPromptResult struct {
	Description string          `json:"description,omitempty"`
	Messages    []promptMessage `json:"messages"`
}

func (s *Server) handlePromptsGet(ctx context.Context, user *auth.AuthenticatedUser, req *jsonRPCRequest) (*jsonRPCResponse, bool) {
	var getReq getPromptRequest
	if err := json.Unmarshal(req.Params, &getReq); err != nil {
		return s.errorResp(req.ID, -32602, "Invalid params", err.Error()), false
	}

	var def *promptDefinition

	for i := range promptCatalog {
		if promptCatalog[i].Name == getReq.Name {
			def = &promptCatalog[i]

			break
		}
	}

	// Unknown and inaccessible collapse to the same -32602 — the gate never
	// confirms existence to a caller that cannot use the workflow.
	if def == nil || !s.promptAllowed(ctx, user, *def, s.callerTier(ctx, user.UserID), nil) {
		return s.errorResp(req.ID, -32602, "Invalid params", fmt.Sprintf("unknown prompt: %s", getReq.Name)), false
	}

	values := map[string]string{}
	for _, arg := range def.Arguments {
		v, supplied := getReq.Arguments[arg.Name]
		if !supplied || v == "" {
			if arg.Required {
				return s.errorResp(req.ID, -32602, "Invalid params", fmt.Sprintf("missing required argument: %s", arg.Name)), false
			}

			v = arg.Default
		}

		values[arg.Name] = v
	}

	tmpl, err := template.New(def.Name).Parse(def.Template)
	if err != nil {
		return s.errorResp(req.ID, -32603, "Internal error", "prompt template failed to parse"), false
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, values); err != nil {
		return s.errorResp(req.ID, -32603, "Internal error", "prompt template failed to render"), false
	}

	result := getPromptResult{
		Description: def.Description,
		Messages: []promptMessage{
			{Role: "user", Content: mcpContent{Type: "text", Text: buf.String()}},
		},
	}

	return &jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result}, false
}
