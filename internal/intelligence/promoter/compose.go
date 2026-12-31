package promoter

// compose.go — the high-quality composition engine (spec
// specs/2026-12-21-intel-high-quality-composition.md).
//
// The deterministic extraction-body builders concatenate fields into a
// labeled list — honest but thin. The composer replaces that machine shape
// with one bounded content_generation turn over a platform-fetched source
// corpus. The turn first plans an article-specific outline, then writes the
// reader-facing markdown article, then returns supplementary extraction
// triples in a machine-consumable structured-fields section.
//
// Research and publish-safety are deterministic: the platform fetches and
// bounds the source passages, validates internal/external link targets,
// strips unvalidated or rights-unsafe embeds, imports licensed imagery, and
// derives SEO metadata after the turn. Persona voice and humanization are
// system context; they never become visible machine attribution in prose.
//
// Failure posture is quality-preserving. New born-public projections do not
// silently ship the thin deterministic body when composition was required
// but failed; existing published prose is preserved while structured fields
// may still refresh, and capacity pressure remains retryable. Provider or
// inventory degradation removes only that enrichment — it never invents
// links, images, or facts to satisfy the presentation contract.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/intelligence/extractor"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/extriple"
	"github.com/jedafe/japa/internal/seoderive"
)

// outlineDelimiter and guideDelimiter frame the planning artifact and the
// reader-facing article. supplementDelimiter separates both from the
// structured-field JSON. Chosen to be collision-free in prose.
const (
	outlineDelimiter          = "---OUTLINE---"
	guideDelimiter            = "---GUIDE---"
	supplementDelimiter       = "---STRUCTURED-FIELDS---"
	defaultComposeContentType = "guide"
)

// ComposerGateway is the AI gateway subset the composer dispatches through.
// The concrete metered gateway in server wiring satisfies it; tests fake it.
type ComposerGateway interface {
	ChatWithTools(ctx context.Context, category string, req ai.ChatWithToolsRequest) (ai.ChatWithToolsResponse, error)
}

// GuideComposer composes comprehensive guide bodies for intel projections.
type GuideComposer struct {
	gateway               ComposerGateway
	model                 string
	maxTokens             int
	timeout               time.Duration
	now                   func() time.Time
	contexts              *composeContextBuilder // platform-side research; nil in unit tests
	links                 ComposeInternalLinkProvider
	images                ComposeImageProvider
	voiceResolver         ComposeVoiceResolver
	humanizeResolver      ComposeHumanizeResolver
	minWordsResolver      ComposeMinWordsResolver
	webSearch             ComposeWebSearcher
	specs                 SpecRetriever
	specGroundingResolver SpecGroundingResolver
}

// GuideComposerOption configures a GuideComposer.
type GuideComposerOption func(*GuideComposer)

// ComposeMinWordsResolver resolves the live §43 SEO substance floor for the
// content type being written. Keeping this as a resolver (rather than a
// constructor snapshot) lets system_settings changes apply to the next turn.
type ComposeMinWordsResolver func(ctx context.Context, contentType string) int

// WithComposerModel pins the generation model (empty = provider default).
func WithComposerModel(model string) GuideComposerOption {
	return func(c *GuideComposer) { c.model = model }
}

// InternalLink is one validated canonical platform URL offered to the
// writing turn. The provider owns relevance selection; the composer owns
// validation and repair.
type InternalLink struct {
	Title       string
	URL         string
	ContentType string
	Excerpt     string
}

// InternalLinkRequest is the relevance query the composer sends to the
// server-side internal-link inventory provider.
type InternalLinkRequest struct {
	EntityType    string
	ContentType   string
	GuideCategory string
	Title         string
	Keywords      []string
	ExcludeSlug   string
	Limit         int
}

// ComposeInternalLinkProvider supplies relevant published-content link
// candidates. Errors degrade to no internal-link enrichment.
type ComposeInternalLinkProvider interface {
	InternalLinks(ctx context.Context, req InternalLinkRequest) ([]InternalLink, error)
}

// ComposeImageKindScreenshot marks capture-of-source-page imagery —
// caption rendering and citation-anchored placement key off it (spec
// 2026-12-31-content-imagery §8).
const ComposeImageKindScreenshot = "screenshot"

// ComposeImage is one licensed media asset imported into platform storage.
type ComposeImage struct {
	MediaID         pgtype.UUID
	URL             string
	Alt             string
	Photographer    string
	PhotographerURL string
	Provider        string
	ProviderURL     string
	// Kind is the imagery provenance class: "" / "stock" for licensed stock,
	// "screenshot" for real-page editorial captures, "generated" for
	// AI-generated illustration (spec 2026-12-31-content-imagery §3). Caption
	// rendering and placement key off it.
	Kind string
	// SourcePageURL is the captured page for screenshot imagery — the
	// citation anchor for inline placement. Empty for other kinds.
	SourcePageURL string
	// FinalURL is the post-redirect capture URL for screenshot imagery —
	// the caption credit renders its host (spec §8.3). Empty for other
	// kinds.
	FinalURL string
	// CapturedAt is the capture timestamp for screenshot imagery — the
	// caption renders it as the freshness signal ("captured January 2026").
	CapturedAt time.Time
}

// ComposeSourcePage is one authoritative page the article is grounded in —
// a screenshot-capture candidate. Title is the page's own harvested title
// when research captured one; it makes alt text describe what the capture
// actually shows rather than bare-host filler.
type ComposeSourcePage struct {
	URL   string
	Title string
}

// ComposeImageRequest asks for feature/inline imagery for one article.
type ComposeImageRequest struct {
	Query      string
	EntityType string
	Title      string
	Count      int
	// SourcePages is the citation-ranked inventory of authoritative pages
	// the article is grounded in — research seed first, then validated
	// external candidates, pages actually cited in the body first among
	// them. The screenshot leg captures these; it never invents URLs.
	SourcePages []ComposeSourcePage
}

// ComposeImageProvider searches/imports licensed imagery. Errors degrade to
// no image enrichment and never fail composition.
type ComposeImageProvider interface {
	ComposeImages(ctx context.Context, req ComposeImageRequest) ([]ComposeImage, error)
}

// ComposeVoiceResolver resolves the persona voice prompt for a source. The
// empty string means no persona voice is configured.
type ComposeVoiceResolver func(ctx context.Context, sourceID string) (string, error)

// ComposeHumanizeResolver reads the hot humanization settings at turn time.
type ComposeHumanizeResolver func(ctx context.Context) (bool, ai.HumanizeLevel)

// ComposeWebSearcher runs the platform's configured external web search for
// freeform topic research. It returns provider-ranked candidates; the
// composer still fetches pages itself before using them as passages or links.
type ComposeWebSearcher func(ctx context.Context, query string, limit int) ([]ai.WebSearchResult, error)

// WithComposerInternalLinkProvider wires the canonical internal-link inventory.
func WithComposerInternalLinkProvider(provider ComposeInternalLinkProvider) GuideComposerOption {
	return func(c *GuideComposer) { c.links = provider }
}

// WithComposerImageProvider wires licensed-image search/import.
func WithComposerImageProvider(provider ComposeImageProvider) GuideComposerOption {
	return func(c *GuideComposer) { c.images = provider }
}

// WithComposerVoiceResolver wires source/default persona voice resolution.
func WithComposerVoiceResolver(resolver ComposeVoiceResolver) GuideComposerOption {
	return func(c *GuideComposer) { c.voiceResolver = resolver }
}

// WithComposerHumanizeResolver wires hot ai.humanize.* settings resolution.
func WithComposerHumanizeResolver(resolver ComposeHumanizeResolver) GuideComposerOption {
	return func(c *GuideComposer) { c.humanizeResolver = resolver }
}

// WithComposerWebSearcher wires freeform-topic external research. Source-
// grounded intel composition never uses it: the official source corpus remains
// the only factual base for those articles.
func WithComposerWebSearcher(searcher ComposeWebSearcher) GuideComposerOption {
	return func(c *GuideComposer) { c.webSearch = searcher }
}

// WithComposerSpecRetriever wires privileged spec-corpus retrieval for
// grounded generation (spec 2026-12-22). Nil means every turn composes
// ungrounded regardless of the input flag.
func WithComposerSpecRetriever(retriever SpecRetriever) GuideComposerOption {
	return func(c *GuideComposer) { c.specs = retriever }
}

// WithComposerSpecGroundingResolver wires hot resolution of the grounding
// knobs (generation.spec_grounding.* + feature flags) at composition time.
func WithComposerSpecGroundingResolver(resolver SpecGroundingResolver) GuideComposerOption {
	return func(c *GuideComposer) { c.specGroundingResolver = resolver }
}

// WithComposerMinWordsResolver wires the live §43 SEO word-count gates into
// composition validation. The server resolves these from system_settings;
// tests and small callers get the spec defaults when the option is absent.
func WithComposerMinWordsResolver(resolver ComposeMinWordsResolver) GuideComposerOption {
	return func(c *GuideComposer) { c.minWordsResolver = resolver }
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

// ComposeInput is everything the turn grounds itself in. Source-grounded
// intel composition supplies Extraction/Schema/SourceURL; freeform Studio
// composition supplies TopicPrompt and may leave those empty.
type ComposeInput struct {
	EntityType            string
	ContentType           string
	GuideCategory         string
	Title                 string
	TopicPrompt           string
	Extraction            extractor.Extraction
	SourceID              string
	SourceURL             string
	SourceName            string
	Schema                schemas.EntitySchema
	PersonaVoice          string
	Model                 string
	ExcludeSlug           string
	AllowGeneralKnowledge bool
	// SpecGrounding is the caller's elevation decision: the studio adapter
	// sets it only when the user on whose behalf the generation runs holds
	// the agent.spec_search node. The composer still requires the capability
	// resolver and the relevance floor before anything injects — this flag
	// is necessary but never sufficient (spec 2026-12-22).
	SpecGrounding bool
}

// ComposeResult is the composed article plus the supplementary extraction
// and the publish metadata the composition pipeline can fill safely.
type ComposeResult struct {
	Body       string
	Outline    string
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
	// SpecPaths lists the distinct corpus paths injected into the turn in
	// similarity order — provenance for the generation record so operators
	// can audit which platform knowledge shaped the draft. Several chunks
	// may come from one file, so SpecChunkCount can exceed len(SpecPaths);
	// the pair reads "5 chunks from 3 files". Empty/zero for ungrounded
	// turns.
	SpecPaths       []string
	SpecChunkCount  int
	Model           string
	MetaTitle       string
	MetaDescription string
	Images          []ComposeImage
	FeaturedImageID pgtype.UUID
}

// Compose runs one generation turn and parses its output. Errors are
// caller-degraded — Compose never partially succeeds: a body parse failure
// discards the supplement too, because a turn that cannot follow the output
// contract cannot be trusted for structured data either.
func (c *GuideComposer) Compose(ctx context.Context, in ComposeInput) (ComposeResult, error) {
	if c == nil || c.gateway == nil {
		return ComposeResult{}, fmt.Errorf("composer: gateway not wired")
	}

	var bundle composeContextBundle
	if c.contexts != nil {
		switch {
		case in.SourceURL != "":
			bundle = c.contexts.buildBundle(ctx, in.SourceURL, in.Title)
		case in.AllowGeneralKnowledge && c.webSearch != nil:
			bundle = c.buildTopicResearchBundle(ctx, in)
		}
	}

	internalLinks := c.resolveInternalLinks(ctx, in)
	externalLinks := composeEvidenceLinkCandidates(in, bundle)
	specChunks := c.resolveSpecGrounding(ctx, in)
	voice := c.resolvePersonaVoice(ctx, in)
	systemPrompt := c.composeSystemPrompt(ctx, voice)
	minWords := c.composeMinWords(ctx, in)
	prompt := buildComposePrompt(in, bundle.Passages, internalLinks, externalLinks, minWords, specChunks)

	timeout := c.timeout
	if timeout <= 0 {
		timeout = 8 * time.Minute
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	model := c.model
	if in.Model != "" {
		model = in.Model
	}

	messages := []ai.ChatMessage{{Role: "user", Content: prompt}}
	if systemPrompt != "" {
		messages = append([]ai.ChatMessage{{Role: "system", Content: systemPrompt}}, messages...)
	}

	resp, err := c.gateway.ChatWithTools(callCtx, "content_generation", ai.ChatWithToolsRequest{
		Messages:  messages,
		Model:     model,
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
	if parseErr == nil && composeWordCount(result.Body) <= minWords {
		parseErr = fmt.Errorf("composer: generation below seo substance floor: %d words, need more than %d", composeWordCount(result.Body), minWords)
	}

	if parseErr != nil {
		// Exactly one feedback retry (spec 2026-12-23 amendment 9): the
		// defective output goes back as the assistant turn with the precise
		// validation failure named, so the correction expands/repairs rather
		// than re-rolling blind. This converts sub-floor drafts that blind
		// task retries would re-fail at up to triple the session cost.
		result, parseErr = c.composeFeedbackRetry(callCtx, messages, text, parseErr, model, in, minWords)
		if parseErr != nil {
			return ComposeResult{}, parseErr
		}
	}

	result.Passages = len(bundle.Passages)

	result.SpecChunkCount = len(specChunks)

	seenSpecPaths := map[string]bool{}
	for _, chunk := range specChunks {
		if seenSpecPaths[chunk.Path] {
			continue
		}

		seenSpecPaths[chunk.Path] = true
		result.SpecPaths = append(result.SpecPaths, chunk.Path)
	}

	result.Model = strings.TrimSpace(resp.Model)
	if result.Model == "" {
		result.Model = strings.TrimSpace(model)
	}

	result = c.finishComposition(callCtx, in, result, internalLinks, externalLinks)

	return result, nil
}

// composeResearchQueryTerms bounds distilled web-research queries — broad
// enough for topical context, tight enough that every term pulls weight.
const composeResearchQueryTerms = 8

// composeImageQueryTerms bounds distilled stock-image queries — visual
// search indexes reward terse subject keywords.
const composeImageQueryTerms = 5

// composeFeedbackRetry performs the single validation-feedback correction
// pass of amendment 9. The defective output becomes the assistant turn so
// the model edits what exists rather than rewriting from zero; the feedback
// user-turn names the exact validation failure and restates the non-
// negotiable output contract. The retry shares the caller's context budget —
// a first attempt that consumed nearly all of it leaves no room, failing
// exactly as the single-shot path would have.
func (c *GuideComposer) composeFeedbackRetry(callCtx context.Context, messages []ai.ChatMessage, defective string, validationErr error, model string, in ComposeInput, minWords int) (ComposeResult, error) {
	feedback := fmt.Sprintf(`The output above failed validation: %v.

Produce the complete corrected output now. Requirements that failed or remain non-negotiable:
- Follow the exact delimiter/structure contract from the original instructions — every required section, in order.
- The body must exceed %d words of genuine substance. Expand thin sections with concrete, specific detail drawn from the source material — do not pad with filler or repetition.
- Return only the corrected output in the required format; no commentary or apology.`, validationErr, minWords)

	retryMessages := make([]ai.ChatMessage, 0, len(messages)+2)
	retryMessages = append(retryMessages, messages...)
	retryMessages = append(retryMessages,
		ai.ChatMessage{Role: "assistant", Content: defective},
		ai.ChatMessage{Role: "user", Content: feedback},
	)

	slog.Info("composer: validation failed — attempting feedback retry", "error", validationErr)

	resp, err := c.gateway.ChatWithTools(callCtx, "content_generation", ai.ChatWithToolsRequest{
		Messages:  retryMessages,
		Model:     model,
		MaxTokens: c.maxTokens,
		OneShot:   true,
	})
	if err != nil {
		return ComposeResult{}, fmt.Errorf("composer: feedback retry dispatch: %w", err)
	}

	text := strings.TrimSpace(resp.Content)
	if text == "" {
		return ComposeResult{}, errors.New("composer: feedback retry returned empty text")
	}

	result, parseErr := parseComposeOutput(text, in.Schema)
	if parseErr == nil && composeWordCount(result.Body) <= minWords {
		parseErr = fmt.Errorf("composer: feedback retry below seo substance floor: %d words, need more than %d", composeWordCount(result.Body), minWords)
	}

	if parseErr != nil {
		return ComposeResult{}, parseErr
	}

	slog.Info("composer: feedback retry succeeded")

	return result, nil
}

// buildTopicResearchBundle performs bounded external research for freeform
// Studio topics. The search provider only discovers candidates; pages must be
// fetched by the platform before they become passages or citation targets.
func (c *GuideComposer) buildTopicResearchBundle(ctx context.Context, in ComposeInput) composeContextBundle {
	rawQuery := strings.TrimSpace(in.TopicPrompt)
	if rawQuery == "" {
		rawQuery = strings.TrimSpace(in.Title)
	}

	if rawQuery == "" {
		return composeContextBundle{}
	}

	// Editorial prose dilutes keyword signal for discovery engines — distill
	// to significant terms before searching (spec 2026-12-23 amendment 3).
	query := distillSearchQuery(rawQuery, composeResearchQueryTerms)

	results, err := c.webSearch(ctx, query, 6)
	if err != nil {
		slog.Warn("composer: freeform topic search failed — continuing without external research", "topic", query, "error", err)
		return composeContextBundle{}
	}

	return c.contexts.buildTopicBundle(ctx, results)
}

// composeMinWords resolves the minimum acceptable plain-prose length for
// this composition. The floor is inclusive in §43 (exactly minWords indexes),
// while the composition validator requires strictly more than it — the user
// contract is "more than the minimum", not "just enough to index".
func (c *GuideComposer) composeMinWords(ctx context.Context, in ComposeInput) int {
	contentType := in.ContentType
	if contentType == "" {
		contentType = defaultComposeContentType
	}

	if c.minWordsResolver != nil {
		if v := c.minWordsResolver(ctx, contentType); v > 0 {
			return v
		}
	}

	static := func(_ string, def int) int { return def }

	return seoderive.MinWordsForType(static, contentType)
}

// resolveInternalLinks asks the server-side inventory for candidates. Provider
// failure is deliberately non-fatal: missing internal links are a quality
// degradation, not a reason to lose an otherwise truthful composition.
func (c *GuideComposer) resolveInternalLinks(ctx context.Context, in ComposeInput) []InternalLink {
	if c.links == nil {
		return nil
	}

	links, err := c.links.InternalLinks(ctx, InternalLinkRequest{
		EntityType:    in.EntityType,
		ContentType:   in.ContentType,
		GuideCategory: in.GuideCategory,
		Title:         in.Title,
		Keywords:      composeLinkKeywords(in),
		ExcludeSlug:   in.ExcludeSlug,
		Limit:         8,
	})
	if err != nil {
		slog.Warn("composer: internal-link inventory failed — continuing without enrichment", "entity_type", in.EntityType, "error", err)
		return nil
	}

	return links
}

// resolvePersonaVoice prefers the caller-supplied voice (Studio has already
// resolved job overrides), then the source/default intel persona resolver.
func (c *GuideComposer) resolvePersonaVoice(ctx context.Context, in ComposeInput) string {
	if strings.TrimSpace(in.PersonaVoice) != "" {
		return strings.TrimSpace(in.PersonaVoice)
	}

	if c.voiceResolver == nil {
		return ""
	}

	voice, err := c.voiceResolver(ctx, in.SourceID)
	if err != nil {
		slog.Warn("composer: persona voice resolution failed — using neutral editorial voice", "source_id", in.SourceID, "error", err)
		return ""
	}

	return strings.TrimSpace(voice)
}

// composeSystemPrompt carries persona voice and natural-writing pressure as
// system context so the user prompt can remain the factual/output contract.
func (c *GuideComposer) composeSystemPrompt(ctx context.Context, voice string) string {
	base := `You are a senior relocation editor writing for JapaConnect readers who are making high-stakes study, work, visa, and settlement decisions. Write with the judgment of an experienced human editor: concrete, precise, warm but not chatty, varied in sentence length, and allergic to filler. Never mention machine authorship, model names, prompts, or generation mechanics.`
	if voice != "" {
		base += "\n\nPersona voice — adopt this voice consistently while preserving factual precision:\n" + voice
	}

	level := ai.HumanizeOff

	if c.humanizeResolver != nil {
		enabled, configured := c.humanizeResolver(ctx)
		if enabled {
			level = configured
		}
	}

	return ai.ApplyHumanization(base, level)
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

// parseComposeOutput splits the outline/guide/structured contract and
// validates the supplement against the schema. The body must be substantive —
// a turn that echoes back a stub-length answer has not composed anything
// worth replacing the deterministic builder's output with. Legacy responses
// without outline delimiters remain parseable for backward compatibility with
// in-flight/test output, but new prompts always require the full contract.
func parseComposeOutput(text string, schema schemas.EntitySchema) (ComposeResult, error) {
	working := strings.TrimSpace(text)
	outline := ""
	body := working

	if outlineIdx := strings.Index(working, outlineDelimiter); outlineIdx >= 0 {
		guideIdx := strings.Index(working[outlineIdx+len(outlineDelimiter):], guideDelimiter)
		if guideIdx < 0 {
			return ComposeResult{}, fmt.Errorf("composer: output carries %s without %s", outlineDelimiter, guideDelimiter)
		}

		outlineStart := outlineIdx + len(outlineDelimiter)
		guideAbs := outlineStart + guideIdx
		outline = strings.TrimSpace(working[outlineStart:guideAbs])
		body = strings.TrimSpace(working[guideAbs+len(guideDelimiter):])

		if outline == "" {
			return ComposeResult{}, errors.New("composer: outline section is empty")
		}
	}

	var supplementRaw string
	if idx := strings.Index(body, supplementDelimiter); idx >= 0 {
		supplementRaw = strings.TrimSpace(body[idx+len(supplementDelimiter):])
		body = strings.TrimSpace(body[:idx])
	}

	if len([]rune(body)) < 600 {
		return ComposeResult{}, fmt.Errorf("composer: body too thin (%d runes) — refusing to replace the stub", len([]rune(body)))
	}

	result := ComposeResult{Body: body, Outline: outline, Supplement: extractor.Extraction{}, Facts: extractor.Extraction{}}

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

	names := make([]string, 0, len(parsed))
	for name := range parsed {
		names = append(names, name)
	}

	sort.Strings(names)

	factCount := 0

	for _, name := range names {
		triple := parsed[name]
		if triple.Value == nil || triple.Evidence == nil || strings.TrimSpace(*triple.Evidence) == "" ||
			triple.Confidence < 0 || triple.Confidence > 1 {
			continue // same evidence/confidence discipline as extraction
		}

		if spec, ok := schemaFields[name]; ok {
			// Composition output enters the extraction payload after first-pass
			// validation, so it must pass the same canonical type gate here.
			// A fuzzy value belongs in the `_text` additional-facts channel;
			// writing an uncoercible value into a typed column would poison the
			// projection even though the turn supplied evidence.
			coerced, coerceErr := extriple.CoerceType(triple.Value, spec)
			if coerceErr != nil {
				continue
			}

			triple.Value = coerced
			supplement[name] = triple
			continue
		}
		// Non-schema keys are additional facts — the exhaustiveness channel.
		// Shape-validated and count-bounded so a malformed turn cannot smear
		// garbage into the extraction payload; the marker key itself is
		// reserved so a turn can never mint its own composed provenance.
		if err := extriple.ValidateAdditionalFactShape(name, triple); err != nil {
			continue
		}

		if factCount >= extriple.MaxAdditionalFacts {
			continue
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

// hasCompositionMarker reports whether the extraction payload already
// carries composition provenance.
func hasCompositionMarker(ext extractor.Extraction) bool {
	_, ok := ext[compositionMarkerKey]
	return ok
}

// compositionMarker builds the provenance triple stamped into write-backs.
// Guide-mode markers retain the planning outline so operators can audit why
// the article took its shape without publishing the artifact in the body.
func compositionMarker(mode string, passages int, now time.Time, outline ...string) extractor.FieldExtraction {
	evidence := "machine composition provenance"

	value := map[string]any{
		"at":       now.UTC().Format(time.RFC3339),
		"mode":     mode,
		"passages": passages,
	}
	if len(outline) > 0 && strings.TrimSpace(outline[0]) != "" {
		value["outline"] = strings.TrimSpace(outline[0])
	}
	return extractor.FieldExtraction{
		Value:      value,
		Confidence: 1,
		Evidence:   &evidence,
	}
}

// mergeFactsFillEmpty adopts additional facts the extraction lacks — same
// fill-empty discipline as the supplement merge.
func mergeFactsFillEmpty(ext, facts extractor.Extraction) extractor.Extraction {
	return mergeSupplementFillEmpty(ext, facts)
}

// mergeSupplementFillEmpty adopts supplement fields the extraction lacks.
// A field is "lacking" when absent or null-valued — matching the honest-null
// shape extraction produces for unevidenced fields. Extraction values always
// win: they carry first-pass verified evidence.
func mergeSupplementFillEmpty(ext, supplement extractor.Extraction) extractor.Extraction {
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

// buildComposePrompt assembles the outline-first synthesis contract. The
// source material is inlined as numbered passages — the agent writes from
// them alone for source-grounded work, which is what makes the turn fast,
// bounded, and truthful.
//
//nolint:gocyclo,funlen // prompt assembly is a linear output-contract template with independent optional sections.
func buildComposePrompt(in ComposeInput, passages []composePassage, internalLinks []InternalLink, externalLinks []externalLinkCandidate, minWords int, specChunks []SpecChunk) string {
	var b strings.Builder

	extractedLines := renderExtractionForPrompt(in.Extraction)
	schemaFields := renderSchemaFieldList(in.Schema)
	today := time.Now().UTC().Format("2006-01-02")

	subject := in.Title
	if subject == "" {
		subject = in.TopicPrompt
	}

	contentType := in.ContentType
	if contentType == "" {
		contentType = defaultComposeContentType
	}

	b.WriteString("You are writing a high-quality reader-facing article for JapaConnect, ")
	b.WriteString("a platform serving people planning to relocate abroad (students, workers, families).\n\n")

	sourceLabel := "OFFICIAL SOURCE URL"
	if in.SourceURL == "" {
		sourceLabel = "CANONICAL SOURCE URL (none — freeform topic)"
	}

	fmt.Fprintf(&b, "ENTITY TYPE: %s\nCONTENT TYPE: %s\nTITLE/TOPIC: %s\n%s: %s\nTODAY'S DATE: %s\n\n", in.EntityType, contentType, subject, sourceLabel, in.SourceURL, today)

	if in.GuideCategory != "" {
		fmt.Fprintf(&b, "GUIDE CATEGORY: %s\n\n", in.GuideCategory)
	}

	if in.TopicPrompt != "" && in.TopicPrompt != in.Title {
		fmt.Fprintf(&b, "EDITORIAL BRIEF: %s\n\n", in.TopicPrompt)
	}

	if len(in.Extraction) > 0 {
		b.WriteString("ALREADY-EXTRACTED STRUCTURED DATA (machine extraction from the source):\n")
		b.WriteString(extractedLines)
		b.WriteString("\n\n")
	}

	if len(passages) > 0 {
		if in.SourceURL != "" {
			b.WriteString("SOURCE MATERIAL — the authoritative corpus for this article, fetched by the\n")
			b.WriteString("platform from the official site and its detail pages. Every source-grounded\n")
			b.WriteString("factual claim you write must come from these passages or the extracted data above.\n\n")
		} else {
			b.WriteString("EXTERNAL RESEARCH — relevant pages discovered and fetched by the platform for\n")
			b.WriteString("this freeform topic. Treat them as the evidence base for time-sensitive or\n")
			b.WriteString("high-stakes facts; use stable general knowledge only for orientation.\n\n")
		}
		for i, p := range passages {
			fmt.Fprintf(&b, "=== PASSAGE %d — %s ===\n%s\n\n", i+1, p.URL, p.Text)
		}
	} else if len(in.Extraction) > 0 {
		b.WriteString("SOURCE MATERIAL: no additional pages could be fetched. Write only what the\n")
		b.WriteString("extracted data above supports — a shorter article is correct here; never pad\n")
		b.WriteString("with general knowledge about similar programs.\n\n")
	} else {
		b.WriteString("SOURCE MATERIAL: no source corpus was supplied. Use the editorial brief as\n")
		b.WriteString("the assignment scope. Do not invent statistics, dates, quotes, or URLs.\n\n")
	}

	if len(specChunks) > 0 {
		b.WriteString(renderSpecGroundingSection(specChunks))
	}

	if len(internalLinks) > 0 {
		b.WriteString("INTERNAL LINK INVENTORY — canonical published JapaConnect pages. Use at\n")
		b.WriteString("least two naturally in the article when two or more are listed. Use these\n")
		b.WriteString("URLs exactly; never invent another internal slug:\n")

		for _, link := range internalLinks {
			fmt.Fprintf(&b, "- [%s](%s)", link.Title, link.URL)

			if link.Excerpt != "" {
				fmt.Fprintf(&b, " — %s", truncateAtWord(link.Excerpt, 120))
			}

			b.WriteString("\n")
		}

		b.WriteString("\n")
	}

	if len(externalLinks) > 0 {
		b.WriteString("VERIFIED EXTERNAL LINK TARGETS — URLs the platform actually fetched or\n")
		b.WriteString("discovered on the source pages. Use at least two naturally in the article\n")
		b.WriteString("when two or more are listed. Use these URLs exactly; never invent another\n")
		b.WriteString("external URL. For high-stakes claims — fees, deadlines, eligibility, health,\n")
		b.WriteString("legal rules — prefer official government and institutional targets over\n")
		b.WriteString("aggregators whenever the list contains them; aggregators may support\n")
		b.WriteString("lifestyle and practical-context links.\n")

		for _, link := range externalLinks {
			fmt.Fprintf(&b, "- [%s](%s)\n", link.Title, link.URL)
		}

		b.WriteString("\n")
	}

	structuredInstruction := "{}"
	if len(in.Schema.Fields) > 0 {
		structuredInstruction = "a single JSON object as specified below"
	}

	fmt.Fprintf(&b, `YOUR TASK — output exactly three deliverables, in this order, with no
preface and no trailing commentary:

%s
A detailed editorial outline for THIS article: 6-10 evidence-driven sections,
each with 2-4 bullets naming the concrete facts, figures, decisions, caveats,
or reader questions that section will cover. Choose and sequence sections from
the evidence — application process, eligibility, costs, benefits, documents,
selection criteria, deadlines, risks, or destination context may lead when they
are the article's real substance. Do not reuse a generic template. This outline
is a planning artifact and will be stripped before publication.
%s
The complete reader-facing markdown article, written from that outline.
%s
%s

`, outlineDelimiter, guideDelimiter, supplementDelimiter, structuredInstruction)

	b.WriteString(`ARTICLE REQUIREMENTS:

1. Begin with a concise reader-useful introduction and, when appropriate for
   the entity, a compact key-facts markdown table. Do not mechanically repeat
   the page title as a giant heading; use descriptive ## sections.
2. Be rich, detailed, comprehensive, and useful. Preserve concrete amounts,
   dates, deadlines, fees, caps, quotas, requirements, process steps,
   selection criteria, restrictions, and caveats stated in the evidence.
   Explain what they mean for a reader deciding whether and how to act.
3. Write more than ` + strconv.Itoa(minWords) + ` words of useful plain prose. The SEO threshold is a
   hard floor, not a target: use the full depth of the evidence and normally
   write substantially beyond it. Never pad with generic filler; every
   paragraph must add grounded information, interpretation, or reader-useful
   orientation.
4. Weave internal links naturally into relevant sentences, not as a naked
   list, using only the supplied inventory. Weave external links naturally
   into source/application/verification references using only the supplied
   targets.
5. Include a useful FAQ section near the end when the evidence supports real
   reader questions (normally 3-6 questions). Use this exact TipTap-compatible
   raw HTML shape — do not use markdown pseudo-FAQ headings:

<div data-type="faq">
<details name="jc-faq" data-type="faq-item"><summary data-type="faq-question">Question?</summary><div data-type="faq-answer"><p>Answer grounded in the evidence.</p></div></details>
</div>

6. Use tables for comparisons/benefit breakdowns when they genuinely improve
   scanning; use bullets for requirements and a numbered list that walks the reader step by step through processes.
7. Surface uncertainty honestly. If the material does not state a fact a
   reader needs, say once that the official material captured does not state
   it and direct the reader to the verification link. Never fabricate.
8. Do not copy text wholesale. Synthesize. Do not mention that the article is
   generated, automated, AI-written, or based on these instructions.

`)

	// Grounding discipline rides the output contract for grounded turns (spec
	// 2026-12-22 §4.6): the knowledge section carries the detailed boundary,
	// and the contract reinforces it where the writer assembles requirements.
	if len(specChunks) > 0 {
		b.WriteString(`9. PLATFORM KNOWLEDGE discipline: every claim about how JapaConnect itself
   works — routes, tables, permission nodes, settings keys, Valkey keys,
   Asynq task names, feature behavior — must come from the PLATFORM
   KNOWLEDGE passages above. Where they do not cover a platform detail,
   omit it or hedge explicitly; never invent identifiers from memory.
   Write accurate, security-conscious documentation: no secrets, no
   infrastructure topology beyond what public documentation legitimately
   needs.

`)
	}

	if in.AllowGeneralKnowledge {
		b.WriteString(`RESEARCH DISCIPLINE: you may use stable general knowledge only for
orientation and explanation in this freeform topic draft. Never use memory for
time-sensitive rules, prices, statistics, deadlines, immigration outcomes,
quotes, or URLs. When such a fact is needed but absent, omit it or mark it for
verification rather than guessing.

`)
	} else {
		b.WriteString(`RESEARCH DISCIPLINE — absolute rules:
- Write ONLY from the source material, extracted data, and validated link
  inventory above. Do not use your web tools, do not research the wider web,
  and do not recall similar programs from memory — rules, amounts, deadlines,
  and eligibility differ and memory fabricates.
- The passages and extracted data above are the corpus; nothing else exists. Never fabricate
  figures, dates, quotes, outcomes, URLs, or source titles.

`)
	}

	if len(in.Schema.Fields) > 0 {
		b.WriteString(`STRUCTURED-FIELDS JSON CONTRACT:

After the ` + supplementDelimiter + ` line, output one single JSON object mapping
field names to extraction triples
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
options would want structured. Use snake_case keys. IMPORTANT: when a schema
field's real value cannot fit its strict type — a deadline stated as
"early October annually" rather than an exact date, a fee stated as a range —
emit it as the field name with a _text suffix (deadline_text, application_fee_text)
instead of forcing it into the typed field. Never fabricate precision the
material does not state.

Every key — schema or fact — requires the verbatim evidence quote; unevidenced
keys are discarded. If nothing is evidenced, output {} after the delimiter.
Output nothing after the JSON object.
`)
	} else {
		b.WriteString("After the " + supplementDelimiter + " line, output exactly {} because this draft has no structured extraction schema. Output nothing after it.\n")
	}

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
