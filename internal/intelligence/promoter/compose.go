package promoter

// compose.go — the guide composition engine (operator directive 2026-12-20).
//
// The deterministic stub builders (buildScholarshipBody et al.) concatenate
// extraction fields into a labeled list — honest but thin: landing-page
// extraction can only evidence what one captured page states verbatim, and
// the detail of an offer (deadline, application steps, benefit breakdown)
// almost always lives one click deeper than the landing page the crawler
// captured. The result read like a substitution-line, not a guide.
//
// The composer replaces the stub with one agentic content_generation turn
// per promotion. The turn receives the extraction and the source URL, is
// explicitly instructed to fetch the official pages (the landing page plus
// its eligibility/how-to-apply/timeline detail pages), and writes a
// comprehensive reader-facing guide — what the offer is, what it covers,
// who is eligible, how to apply step by step, key dates, official links.
// Editorial truthfulness is enforced in the contract: every claim must be
// grounded in pages the agent actually fetched, never training memory.
//
// The same turn also returns supplementary structured fields — schema
// fields the landing-page extraction had to null but the detail pages
// evidence — as extraction triples after a delimiter. The merge is
// fill-empty-only into the extraction before params build, so structured
// columns complete without any new plumbing, and editorial overrides keep
// primacy (they replace values upstream of the merge).
//
// Failure posture: composition is strictly additive. Any failure — provider
// down, parse failure, empty output — degrades to the deterministic stub,
// never blocks promotion.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/intelligence/extractor"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/extriple"
)

// supplementDelimiter separates the guide body from the structured-field
// JSON in the turn's output. Chosen to be collision-free in prose.
const supplementDelimiter = "---STRUCTURED-FIELDS---"

// ComposerGateway is the AI gateway subset the composer dispatches through.
// The concrete metered gateway in server wiring satisfies it; tests fake it.
type ComposerGateway interface {
	ChatWithTools(ctx context.Context, category string, req ai.ChatWithToolsRequest) (ai.ChatWithToolsResponse, error)
}

// GuideComposer composes comprehensive guide bodies for intel projections.
type GuideComposer struct {
	gateway   ComposerGateway
	model     string
	maxTokens int
	timeout   time.Duration
	now       func() time.Time
	contexts  *composeContextBuilder // platform-side research; nil in unit tests
}

// GuideComposerOption configures a GuideComposer.
type GuideComposerOption func(*GuideComposer)

// WithComposerModel pins the generation model (empty = provider default).
func WithComposerModel(model string) GuideComposerOption {
	return func(c *GuideComposer) { c.model = model }
}

// NewGuideComposer builds the composer. timeout bounds the cli turn; the
// promote task's own 30-minute asynq ceiling is the outer bound.
func NewGuideComposer(gateway ComposerGateway, timeout time.Duration, opts ...GuideComposerOption) *GuideComposer {
	c := &GuideComposer{
		gateway:   gateway,
		maxTokens: 8192,
		timeout:   timeout,
		now:       time.Now,
		contexts:  newComposeContextBuilder(),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// ComposeInput is everything the turn grounds itself in.
type ComposeInput struct {
	EntityType string
	Title      string
	Extraction extractor.Extraction
	SourceURL  string
	SourceName string
	Schema     schemas.EntitySchema
}

// ComposeResult is the composed body plus the supplementary extraction.
type ComposeResult struct {
	Body       string
	Supplement extractor.Extraction
}

// Compose runs one generation turn and parses its output. Errors are
// caller-degraded — Compose never partially succeeds: a body parse failure
// discards the supplement too, because a turn that cannot follow the output
// contract cannot be trusted for structured data either.
func (c *GuideComposer) Compose(ctx context.Context, in ComposeInput) (ComposeResult, error) {
	if c == nil || c.gateway == nil {
		return ComposeResult{}, fmt.Errorf("composer: gateway not wired")
	}

	var passages []composePassage
	if c.contexts != nil {
		passages = c.contexts.build(ctx, in.SourceURL, in.Title)
	}

	prompt := buildComposePrompt(in, passages)

	timeout := c.timeout
	if timeout <= 0 {
		timeout = 8 * time.Minute
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	resp, err := c.gateway.ChatWithTools(callCtx, "content_generation", ai.ChatWithToolsRequest{
		Messages:  []ai.ChatMessage{{Role: "user", Content: prompt}},
		Model:     c.model,
		MaxTokens: c.maxTokens,
		// Composition is pipeline background work — same one-shot posture
		// as extraction: no continuity, never the last interactive slot.
		OneShot: true,
	})
	if err != nil {
		return ComposeResult{}, fmt.Errorf("composer: generation dispatch: %w", err)
	}

	text := strings.TrimSpace(resp.Content)
	if text == "" {
		return ComposeResult{}, fmt.Errorf("composer: generation returned empty text")
	}

	return parseComposeOutput(text, in.Schema)
}

// parseComposeOutput splits the delimiter contract and validates the
// supplement against the schema. The body must be substantive — a turn
// that echoes back a stub-length answer has not composed anything worth
// replacing the deterministic builder's output with.
func parseComposeOutput(text string, schema schemas.EntitySchema) (ComposeResult, error) {
	body := text
	var supplementRaw string
	if idx := strings.Index(text, supplementDelimiter); idx >= 0 {
		body = strings.TrimSpace(text[:idx])
		supplementRaw = strings.TrimSpace(text[idx+len(supplementDelimiter):])
	}

	if len([]rune(body)) < 600 {
		return ComposeResult{}, fmt.Errorf("composer: body too thin (%d runes) — refusing to replace the stub", len([]rune(body)))
	}

	result := ComposeResult{Body: body, Supplement: extractor.Extraction{}}

	if supplementRaw == "" {
		return result, nil
	}

	// The JSON object may arrive fenced despite instructions — strip.
	supplementRaw = strings.TrimPrefix(supplementRaw, "```json")
	supplementRaw = strings.TrimPrefix(supplementRaw, "```")
	supplementRaw = strings.TrimSuffix(supplementRaw, "```")
	supplementRaw = strings.TrimSpace(supplementRaw)

	var parsed map[string]extriple.Triple
	if err := json.Unmarshal([]byte(supplementRaw), &parsed); err != nil {
		// A body this good is still a win — degrade the supplement only.
		slog.Warn("composer: supplement JSON unparseable — body kept, fields dropped", "error", err)
		return result, nil
	}

	schemaFields := make(map[string]schemas.FieldSpec, len(schema.Fields))
	for _, f := range schema.Fields {
		schemaFields[f.Name] = f
	}

	for name, triple := range parsed {
		if _, ok := schemaFields[name]; !ok {
			continue // never invent fields outside the schema
		}
		if triple.Value == nil || triple.Evidence == nil || *triple.Evidence == "" {
			continue // same evidence discipline as extraction
		}
		result.Supplement[name] = triple
	}

	return result, nil
}

// mergeSupplementFillEmpty adopts supplement fields the extraction lacks.
// A field is "lacking" when absent or null-valued — matching the honest-null
// shape extraction produces for unevidenced fields. Extraction values always
// win: they carry first-pass verified evidence.
func mergeSupplementFillEmpty(ext extractor.Extraction, supplement extractor.Extraction) extractor.Extraction {
	if len(supplement) == 0 {
		return ext
	}
	if ext == nil {
		ext = extractor.Extraction{}
	}
	for name, triple := range supplement {
		if existing, ok := ext[name]; ok && existing.Value != nil {
			continue
		}
		ext[name] = triple
	}
	return ext
}

// buildComposePrompt assembles the synthesis-only generation contract. The
// source material is inlined as numbered passages — the agent writes from
// them alone, which is what makes the turn fast, bounded, and truthful.
func buildComposePrompt(in ComposeInput, passages []composePassage) string {
	var b strings.Builder

	extractedLines := renderExtractionForPrompt(in.Extraction)
	schemaFields := renderSchemaFieldList(in.Schema)
	today := time.Now().UTC().Format("2006-01-02")

	b.WriteString("You are writing a comprehensive reader-facing guide for JapaConnect, ")
	b.WriteString("a platform serving people planning to relocate abroad (students, workers, families).\n\n")

	fmt.Fprintf(&b, "ENTITY TYPE: %s\nTITLE: %s\nOFFICIAL SOURCE URL: %s\nTODAY'S DATE: %s\n\n", in.EntityType, in.Title, in.SourceURL, today)

	b.WriteString("ALREADY-EXTRACTED STRUCTURED DATA (machine extraction from the source):\n")
	b.WriteString(extractedLines)
	b.WriteString("\n\n")

	if len(passages) > 0 {
		b.WriteString("SOURCE MATERIAL — the authoritative corpus for this guide, fetched by the\n")
		b.WriteString("platform from the official site and its detail pages. Every factual claim\n")
		b.WriteString("you write must come from these passages or the extracted data above.\n\n")
		for i, p := range passages {
			fmt.Fprintf(&b, "=== PASSAGE %d — %s ===\n%s\n\n", i+1, p.URL, p.Text)
		}
	} else {
		b.WriteString("SOURCE MATERIAL: none could be fetched. Write only what the extracted\n")
		b.WriteString("data above supports — a shorter guide is correct here; never pad with\n")
		b.WriteString("general knowledge about similar programs.\n\n")
	}

	b.WriteString(`YOUR TASK — two deliverables, in order:

DELIVERABLE 1: a comprehensive guide in clean markdown. The reader must finish it
fully understanding what this offer is and exactly how to get it. Required shape:

1. A short "Key facts" summary box (markdown table) near the top: deadline,
   funding level, duration, eligibility-in-brief, application link.
2. **Overview** — what the offer is, who runs it, what makes it significant.
   Concrete facts, not marketing copy.
3. **What it covers** — the full benefit breakdown stated in the material:
   tuition, stipend amounts, living allowance, travel, insurance, duration,
   number of awards — with figures wherever the material states them.
4. **Eligibility** — the complete requirements list: citizenship/residency,
   degree, work experience, age limits, language requirements, academic
   thresholds — everything the material states, not a sample.
5. **How to apply — step by step** — the application process as a numbered
   sequence exactly as the material describes it: accounts, documents, forms,
   essays, references, interviews, selection stages, timeline to decision.
6. **Key dates and deadlines** — application windows, deadlines, decision
   dates, always with the year. Note "as of ` + today + `" for time-sensitive facts.
7. **Official links** — where to apply and verify, as markdown links, using
   the passage URLs and any application URL the material states.

WRITING DISCIPLINE — absolute rules:
- Write ONLY from the source material and extracted data above. Do not use
  your web tools, do not research the wider web, do not recall similar
  programs from memory — rules, amounts, and deadlines differ and memory
  fabricates. The material above is the corpus; nothing else exists.
- If a fact a reader needs is not in the material, say so plainly in one
  short line ("the official pages do not state X in the material captured —
  verify at the source link below") rather than omitting the section or
  inventing the fact. Never fabricate figures, dates, quotes, or URLs.
- Do not copy text wholesale — synthesize. Write for a reader comparing
  their options: precise, concrete, complete. 800-1500 words when the
  material is rich; shorter only when the material is genuinely thin.
- Never mention that you are an AI or that this text was machine-generated.
- Use ## section headings, bullet lists for requirements, a numbered list
  for application steps.

DELIVERABLE 2: after the guide, output exactly one line containing only
` + supplementDelimiter + `
then a single JSON object mapping schema field names to extraction triples
{"value": ..., "confidence": 0..1, "evidence": "verbatim quote from the source material"}.
Include ONLY fields from this schema list, ONLY where the already-extracted
data above is null or missing, and ONLY where the source material states
the value verbatim:
` + schemaFields + `
Use ISO 3166-1 alpha-3 codes for country_array fields, ISO 8601 dates, arrays
for text_array fields. If no additional fields are evidenced, output {} after
the delimiter. Output nothing after the JSON object.
`)

	return b.String()
}

// renderExtractionForPrompt flattens the extraction triples to a readable
// field-inventory so the composing agent knows what the pipeline already
// captured (and what it must still hunt for).
func renderExtractionForPrompt(ext extractor.Extraction) string {
	if len(ext) == 0 {
		return "(none — extraction captured nothing)\n"
	}
	var b strings.Builder
	for name, triple := range ext {
		if triple.Value == nil {
			fmt.Fprintf(&b, "- %s: null\n", name)
			continue
		}
		v, _ := json.Marshal(triple.Value)
		fmt.Fprintf(&b, "- %s: %s\n", name, string(v))
	}
	return b.String()
}

// renderSchemaFieldList renders the schema as a compact name:type inventory.
func renderSchemaFieldList(schema schemas.EntitySchema) string {
	names := make([]string, 0, len(schema.Fields))
	for _, f := range schema.Fields {
		names = append(names, f.Name+" ("+f.Type+")")
	}
	return strings.Join(names, ", ")
}
