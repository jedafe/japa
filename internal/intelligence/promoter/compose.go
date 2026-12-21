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
	// Facts carries evidenced non-schema keys — reader-relevant facts the
	// entity schema does not declare (the exhaustive-structured-data
	// directive) plus fuzzy shadows of typed fields (deadline_text when the
	// material states "early October" rather than an ISO date). Same
	// evidence discipline as the supplement: no verbatim quote, no fact.
	Facts extractor.Extraction
	// Passages counts the source-corpus passages the turn read — provenance
	// for the composition marker, so operators can distinguish thin-corpus
	// compositions (spider-thin sites, JS shells) from rich ones.
	Passages int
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

	result, parseErr := parseComposeOutput(text, in.Schema)
	if parseErr == nil {
		result.Passages = len(passages)
	}

	return result, parseErr
}

// ComposeEnrich runs the structured-enrichment variant for entities whose
// projection carries no prose body (visa routes, jobs, housing, remittance —
// their reader-facing guides generate downstream from the extraction). The
// turn is supplement-only: no markdown, just the schema-fill and additional
// facts JSON over the same multi-page source material. That keeps the cost
// of structured exhaustiveness proportional — these turns run at roughly
// half the guide-mode token budget and skip the body-substance gate.
func (c *GuideComposer) ComposeEnrich(ctx context.Context, in ComposeInput) (ComposeResult, error) {
	if c == nil || c.gateway == nil {
		return ComposeResult{}, fmt.Errorf("composer: gateway not wired")
	}

	var passages []composePassage
	if c.contexts != nil {
		passages = c.contexts.build(ctx, in.SourceURL, in.Title)
	}

	prompt := buildEnrichPrompt(in, passages)

	timeout := c.timeout
	if timeout <= 0 {
		timeout = 8 * time.Minute
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	maxTokens := c.maxTokens / 2
	if maxTokens < 2048 {
		maxTokens = 2048
	}

	resp, err := c.gateway.ChatWithTools(callCtx, "content_generation", ai.ChatWithToolsRequest{
		Messages:  []ai.ChatMessage{{Role: "user", Content: prompt}},
		Model:     c.model,
		MaxTokens: maxTokens,
		OneShot:   true,
	})
	if err != nil {
		return ComposeResult{}, fmt.Errorf("composer: enrich dispatch: %w", err)
	}

	text := strings.TrimSpace(resp.Content)
	if text == "" {
		return ComposeResult{}, fmt.Errorf("composer: enrich returned empty text")
	}

	result, parseErr := parseEnrichOutput(text, in.Schema)
	if parseErr == nil {
		result.Passages = len(passages)
	}

	return result, parseErr
}

// parseEnrichOutput validates the supplement-only output: a bare JSON object,
// optionally fenced. An honest empty object is success, not failure — when
// the extraction is already complete there is nothing to add, and the
// composition marker must still stamp or every future promote would retry
// the turn forever. Invalid JSON IS failure: the turn broke its contract and
// no provenance should persist.
func parseEnrichOutput(text string, schema schemas.EntitySchema) (ComposeResult, error) {
	raw := strings.TrimSpace(text)
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	raw = strings.TrimSpace(raw)

	var parsed map[string]extriple.Triple
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return ComposeResult{}, fmt.Errorf("composer: enrich output is not a JSON object: %w", err)
	}

	result := ComposeResult{Supplement: extractor.Extraction{}, Facts: extractor.Extraction{}}
	routeStructuredFields(parsed, schema, result.Supplement, result.Facts)
	return result, nil
}

// buildEnrichPrompt assembles the supplement-only contract: same corpus,
// same evidence discipline, no prose deliverable.
func buildEnrichPrompt(in ComposeInput, passages []composePassage) string {
	var b strings.Builder

	extractedLines := renderExtractionForPrompt(in.Extraction)
	schemaFields := renderSchemaFieldList(in.Schema)
	today := time.Now().UTC().Format("2006-01-02")

	b.WriteString("You are enriching structured data for JapaConnect, a platform serving\n")
	b.WriteString("people planning to relocate abroad. Your output is machine-consumed JSON —\n")
	b.WriteString("no prose, no markdown, no commentary.\n\n")

	fmt.Fprintf(&b, "ENTITY TYPE: %s\nTITLE: %s\nOFFICIAL SOURCE URL: %s\nTODAY'S DATE: %s\n\n", in.EntityType, in.Title, in.SourceURL, today)

	b.WriteString("ALREADY-EXTRACTED STRUCTURED DATA (machine extraction from the source):\n")
	b.WriteString(extractedLines)
	b.WriteString("\n\n")

	if len(passages) > 0 {
		b.WriteString("SOURCE MATERIAL — the authoritative corpus, fetched by the platform from\n")
		b.WriteString("the official site and its detail pages. Every value you emit must come from\n")
		b.WriteString("these passages or the extracted data above — never from memory or the wider web.\n\n")
		for i, p := range passages {
			fmt.Fprintf(&b, "=== PASSAGE %d — %s ===\n%s\n\n", i+1, p.URL, p.Text)
		}
	} else {
		b.WriteString("SOURCE MATERIAL: none could be fetched. Emit only what the extracted data\n")
		b.WriteString("above already supports — which means almost certainly nothing ({}).\n\n")
	}

	b.WriteString(`YOUR TASK: output one single JSON object mapping field names to extraction
triples {"value": ..., "confidence": 0..1, "evidence": "verbatim quote from the source material"}.

The object carries two kinds of keys:

(a) SCHEMA FIELDS — only from this list, only where the already-extracted data
above is null or missing, only where the material states the value verbatim:
` + schemaFields + `
Use ISO 3166-1 alpha-3 codes for country_array fields, ISO 8601 dates, arrays
for text_array fields.

(b) ADDITIONAL FACTS — any other reader-relevant fact the material states
verbatim but the schema has no field for: amounts, deadlines, requirements,
process steps, quotas, fees, contact channels — anything a reader comparing
options would want structured. snake_case keys. When a schema field's real
value cannot fit its strict type (a fuzzy deadline, a fee range), emit it as
the field name with a _text suffix instead. Never fabricate precision.

Every key requires the verbatim evidence quote; unevidenced keys are discarded.
If nothing beyond the already-extracted data is evidenced, output {}.
Output ONLY the JSON object — no fencing, no explanation, nothing else.
`)

	return b.String()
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

	result.Facts = extractor.Extraction{}
	routeStructuredFields(parsed, schema, result.Supplement, result.Facts)

	return result, nil
}

// routeStructuredFields distributes validated output keys into the schema
// supplement or the additional-facts channel. Shared by the guide-mode and
// enrich-mode parsers — the validation rules are one contract.
func routeStructuredFields(parsed map[string]extriple.Triple, schema schemas.EntitySchema, supplement, facts extractor.Extraction) {
	schemaFields := make(map[string]schemas.FieldSpec, len(schema.Fields))
	for _, f := range schema.Fields {
		schemaFields[f.Name] = f
	}

	factCount := 0
	for name, triple := range parsed {
		if triple.Value == nil || triple.Evidence == nil || *triple.Evidence == "" {
			continue // same evidence discipline as extraction
		}
		if _, ok := schemaFields[name]; ok {
			supplement[name] = triple
			continue
		}
		// Non-schema keys are additional facts — the exhaustiveness channel.
		// Shape-validated and count-bounded so a malformed turn cannot smear
		// garbage into the extraction payload; the marker key itself is
		// reserved so a turn can never mint its own composed provenance.
		if name == compositionMarkerKey || !validFactKey(name) || !validFactValue(triple.Value) {
			continue
		}
		if factCount >= maxComposeFacts {
			break
		}
		facts[name] = triple
		factCount++
	}
}

// compositionMarkerKey is the extraction key stamping composition provenance.
// Its presence means this extraction payload already passed through
// composition — re-crawls wipe it wholesale, which is exactly the recompose
// trigger. Triple-shaped so parseExtraction round-trips it cleanly.
const compositionMarkerKey = "_compose"

// maxComposeFacts bounds the additional-facts channel per composition.
const maxComposeFacts = 30

// validFactKey accepts snake_case field names — the same shape schema fields
// use — so facts stay machine-consumable downstream.
func validFactKey(name string) bool {
	if len(name) < 3 || len(name) > 48 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9' && i > 0:
		case r == '_' && i > 0:
		default:
			return false
		}
	}
	return true
}

// validFactValue bounds fact values to plain data a reader benefits from:
// scalars or string arrays. Objects are rejected — structured sub-shapes
// belong in schema fields, not the exhaustiveness channel.
func validFactValue(v any) bool {
	switch t := v.(type) {
	case string:
		return len(t) > 0 && len(t) < 2000
	case float64, bool:
		return true
	case []any:
		if len(t) == 0 || len(t) > 40 {
			return false
		}
		for _, e := range t {
			s, ok := e.(string)
			if !ok || s == "" {
				return false
			}
		}
		return true
	}
	return false
}

// hasCompositionMarker reports whether the extraction payload already
// carries composition provenance.
func hasCompositionMarker(ext extractor.Extraction) bool {
	_, ok := ext[compositionMarkerKey]
	return ok
}

// compositionMarker builds the provenance triple stamped into write-backs.
func compositionMarker(mode string, passages int, now time.Time) extractor.FieldExtraction {
	evidence := "machine composition provenance"
	return extractor.FieldExtraction{
		Value: map[string]any{
			"at":       now.UTC().Format(time.RFC3339),
			"mode":     mode,
			"passages": passages,
		},
		Confidence: 1,
		Evidence:   &evidence,
	}
}

// mergeFactsFillEmpty adopts additional facts the extraction lacks — same
// fill-empty discipline as the supplement merge.
func mergeFactsFillEmpty(ext extractor.Extraction, facts extractor.Extraction) extractor.Extraction {
	return mergeSupplementFillEmpty(ext, facts)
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
then a single JSON object mapping field names to extraction triples
{"value": ..., "confidence": 0..1, "evidence": "verbatim quote from the source material"}.

The JSON object carries two kinds of keys:

(a) SCHEMA FIELDS — only from this list, only where the already-extracted
data above is null or missing, only where the material states the value
verbatim:
` + schemaFields + `
Use ISO 3166-1 alpha-3 codes for country_array fields, ISO 8601 dates, arrays
for text_array fields.

(b) ADDITIONAL FACTS — any other reader-relevant fact the material states
verbatim but the schema has no field for: stipend amounts, benefit breakdowns,
dependents policy, selection criteria, interview process, service obligations,
application opening dates, number of rounds — anything a reader comparing
offers would want structured. Use snake_case keys. IMPORTANT: when a schema
field's real value cannot fit its strict type — a deadline stated as
"early October annually" rather than an exact date, a fee stated as a range —
emit it as the field name with a _text suffix (deadline_text, application_fee_text)
instead of forcing it into the typed field. Never fabricate precision the
material does not state.

Every key — schema or fact — requires the verbatim evidence quote; unevidenced
keys are discarded. If nothing is evidenced, output {} after the delimiter.
Output nothing after the JSON object.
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
		if strings.HasPrefix(name, "_") {
			continue // machine provenance keys are not extraction evidence
		}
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
