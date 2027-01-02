package server

// Composition imagery chain (spec 2026-12-31-content-imagery §8) — the
// production ComposeImageProvider is a chain of independent legs iterated
// in configured per-entity-type order:
//
//	screenshot — captures of the authoritative pages the article cites
//	stock      — licensed stock photography (the pre-chain behavior)
//	generated  — AI-generated illustration, metered per image
//
// Each leg fills whatever imagery slots remain after the legs before it;
// leg failures degrade to the next leg and total failure degrades to no
// imagery — composition and promotion never fail over imagery.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/intelligence/promoter"
	"github.com/jedafe/japa/internal/media"
	"github.com/jedafe/japa/internal/stock"
)

// composeImageryLegs is the closed set of chain leg names. Unknown legs in
// operator configuration are ignored with a warning rather than breaking
// the chain.
const (
	imageryLegScreenshot = "screenshot"
	imageryLegStock      = "stock"
	imageryLegGenerated  = "generated"
)

// Imagery provenance/meta keys repeated across the metering and provenance
// records.
const (
	imageryMetaKeySize    = "size"
	imageryMetaKeyQuality = "quality"
	imageryMetaKeyCount   = "count"
	imageryMetaKeyPrompt  = "prompt"
)

var composeImageryLegs = map[string]bool{
	imageryLegScreenshot: true,
	imageryLegStock:      true,
	imageryLegGenerated:  true,
}

// defaultComposeImageryChains is the shipped imagery policy (spec §8.1):
// instructional types capture the real pages first; everything else keeps
// the pre-chain stock-only behavior unless the operator chains it.
const (
	imageryEntityDefault          = "default"
	imageryEntityGuide            = "guide"
	imageryEntityWikiPage         = "wiki_page"
	imageryEntityArrivalChecklist = "arrival_checklist"
)

var defaultComposeImageryChains = map[string][]string{
	imageryEntityDefault:          {imageryLegStock},
	imageryEntityGuide:            {imageryLegScreenshot, imageryLegStock, imageryLegGenerated},
	imageryEntityWikiPage:         {imageryLegScreenshot, imageryLegStock},
	imageryEntityArrivalChecklist: {imageryLegScreenshot, imageryLegStock},
}

// chainedComposeImageProvider iterates the configured legs in order,
// filling remaining slots from each.
type chainedComposeImageProvider struct {
	legs     map[string]promoter.ComposeImageProvider
	settings composerImagerySettings
}

// composerImagerySettings is the narrow settings surface the chain reads.
type composerImagerySettings interface {
	GetStringOr(ctx context.Context, key, fallback string) string
}

func (p *chainedComposeImageProvider) ComposeImages(ctx context.Context, req promoter.ComposeImageRequest) ([]promoter.ComposeImage, error) {
	if p == nil || len(p.legs) == 0 {
		return nil, nil
	}

	want := req.Count
	if want <= 0 {
		want = 1
	}

	out := make([]promoter.ComposeImage, 0, want)

	for _, leg := range p.chainFor(ctx, req.EntityType) {
		if len(out) >= want {
			break
		}

		provider, ok := p.legs[leg]
		if !ok || provider == nil {
			continue
		}

		sub := req
		sub.Count = want - len(out)

		images, err := provider.ComposeImages(ctx, sub)
		if err != nil {
			slog.Warn("composer imagery: leg failed — degrading to next leg", "leg", leg, "entity_type", req.EntityType, "error", err)
			continue
		}

		out = append(out, images...)
	}

	if len(out) > want {
		out = out[:want]
	}

	return out, nil
}

// chainFor resolves the ordered leg list for an entity type. Operator
// configuration merges over the shipped defaults per entity type — an
// operator customizing guides does not silently blank the wiki default,
// and unconfigured types always resolve through the configured-or-shipped
// "default" chain.
func (p *chainedComposeImageProvider) chainFor(ctx context.Context, entityType string) []string {
	chains := make(map[string][]string, len(defaultComposeImageryChains))
	for k, v := range defaultComposeImageryChains {
		chains[k] = v
	}

	if p.settings != nil {
		if raw := strings.TrimSpace(p.settings.GetStringOr(ctx, "compose.imagery_chain", "")); raw != "" {
			parsed, err := parseComposeImageryChains(raw)
			if err != nil {
				slog.Warn("composer imagery: compose.imagery_chain unparsable — using defaults", "error", err)
			} else {
				for entityType, legs := range parsed {
					chains[entityType] = legs
				}
			}
		}
	}

	entityType = strings.TrimSpace(entityType)
	if chain, ok := chains[entityType]; ok {
		return chain
	}

	return chains["default"]
}

// parseComposeImageryChains validates the operator chain map: entity type →
// ordered legs, unknown leg names dropped per-entry so one typo cannot
// blank the whole configuration.
func parseComposeImageryChains(raw string) (map[string][]string, error) {
	var parsed map[string][]string
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, err
	}

	out := make(map[string][]string, len(parsed))

	for entityType, legs := range parsed {
		valid := make([]string, 0, len(legs))

		for _, leg := range legs {
			leg = strings.TrimSpace(leg)
			if !composeImageryLegs[leg] {
				slog.Warn("composer imagery: unknown leg in compose.imagery_chain — ignoring", "leg", leg, "entity_type", entityType)
				continue
			}

			valid = append(valid, leg)
		}

		out[strings.TrimSpace(entityType)] = valid
	}

	return out, nil
}

// ---------------------------------------------------------------------------
// Screenshot leg — captures of the authoritative pages the article cites
// ---------------------------------------------------------------------------

// composeScreenshotImageProvider captures the citation-ranked source pages
// through the render service and ingests them as platform media (spec
// §8.2). Capture failures skip to the next candidate; they never fail the
// leg — one walled or unreachable page must not cost the article its
// remaining captures.
type composeScreenshotImageProvider struct {
	media      *media.Service
	uploaderID pgtype.UUID
}

func (p *composeScreenshotImageProvider) ComposeImages(ctx context.Context, req promoter.ComposeImageRequest) ([]promoter.ComposeImage, error) {
	if p == nil || p.media == nil || !p.uploaderID.Valid || len(req.SourcePages) == 0 {
		return nil, nil
	}

	want := req.Count
	if want <= 0 {
		want = 1
	}

	images := make([]promoter.ComposeImage, 0, want)

	for _, page := range req.SourcePages {
		if len(images) >= want {
			break
		}

		pageURL := strings.TrimSpace(page.URL)
		if pageURL == "" {
			continue
		}

		mediaID, capture, _, err := p.media.CaptureAndStoreScreenshot(ctx, p.uploaderID, media.ScreenshotCaptureRequest{
			URL: pageURL,
		}, media.IngestionSystem)
		if err != nil {
			slog.Warn("composer imagery: screenshot capture failed — trying next candidate", "url", pageURL, "error", err)
			continue
		}

		row, err := p.media.GetMediaWriter(ctx, mediaID)
		if err != nil {
			slog.Warn("composer imagery: captured image lookup failed", "error", err)
			continue
		}

		serveURL := media.ServeURL(row.StorageBucket, row.StoragePath)
		if serveURL == "" {
			continue
		}

		images = append(images, promoter.ComposeImage{
			MediaID:       mediaID,
			URL:           serveURL,
			Alt:           composeScreenshotAlt(page, capture),
			Kind:          promoter.ComposeImageKindScreenshot,
			SourcePageURL: pageURL,
			FinalURL:      capture.FinalURL,
			CapturedAt:    capture.CapturedAt,
		})
	}

	return images, nil
}

// composeScreenshotAlt builds accessibility alt text that says what the
// capture actually shows: the page's own title when research harvested
// one, the host always.
func composeScreenshotAlt(page promoter.ComposeSourcePage, capture media.ScreenshotCapture) string {
	host := captureHost(capture.FinalURL)
	if host == "" {
		host = captureHost(page.URL)
	}

	title := strings.TrimSpace(page.Title)
	if title == "" {
		return "Screenshot of the " + host + " page referenced in this guide"
	}

	return fmt.Sprintf("Screenshot of the %q page on %s", truncateAltText(title, 90), host)
}

func captureHost(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u == nil {
		return ""
	}

	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// truncateAltText bounds alt/prompt text by RUNES — page titles are
// routinely multibyte (Côte d'Ivoire, Arabic and Japanese portals are
// core subject matter) and a mid-rune byte cut produces invalid UTF-8
// in reader-facing accessibility attributes.
func truncateAltText(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}

	return strings.TrimSpace(string(runes[:limit])) + "…"
}

// ---------------------------------------------------------------------------
// Generated leg — metered AI illustration through the image_generation chain
// ---------------------------------------------------------------------------

// composeGeneratedImageProvider produces illustrative imagery through the
// image_generation gateway chain (spec §8.1 generated leg). Platform
// pipeline spend — usage rows carry no user attribution, cost comes from
// the per-image pricing table, and the feature flag is evaluated per
// generation so hot-reload toggles apply without a restart.
type composeGeneratedImageProvider struct {
	dispatcher *ai.Dispatcher
	media      *media.Service
	uploaderID pgtype.UUID
	usage      interface {
		RecordAIUsageMeta(ctx context.Context, userID pgtype.UUID, provider, model, taskType, requestRef string, promptTokens, completionTokens, totalTokens int32, costUSD float64, meta json.RawMessage) error
	}
	costs     *ai.CostEstimator
	flagCheck func(ctx context.Context) bool
	settings  composerImagerySettings
}

// composeGeneratedImageSize / composeGeneratedImageQuality pin the
// pipeline's generation envelope: landscape suits both feature and inline
// slots, and the mid quality tier is the cost/editorial balance point.
// Operators overriding per-image pricing key off these values.
const (
	composeGeneratedImageSize    = "1536x1024"
	composeGeneratedImageQuality = "medium"
)

func (p *composeGeneratedImageProvider) ComposeImages(ctx context.Context, req promoter.ComposeImageRequest) ([]promoter.ComposeImage, error) {
	if p == nil || p.dispatcher == nil || p.media == nil || !p.uploaderID.Valid {
		return nil, nil
	}

	if p.flagCheck != nil && !p.flagCheck(ctx) {
		return nil, nil
	}

	want := req.Count
	if want <= 0 {
		want = 1
	}

	if want > 2 {
		want = 2 // the composer consumes at most feature + one inline image
	}

	subject := composeGenerationSubject(req)
	if subject == "" {
		return nil, nil
	}

	style := p.styleFor(ctx, req.EntityType)

	result, err := p.dispatcher.DispatchImage(ctx, ai.ImageGenerationRequest{
		Prompt:  ai.WrapEditorialImagePrompt(subject, style),
		Size:    composeGeneratedImageSize,
		Quality: composeGeneratedImageQuality,
		Count:   want,
	})
	if err != nil {
		slog.Warn("composer imagery: generation dispatch failed", "entity_type", req.EntityType, "error", err)
		return nil, nil // degrade — never fail the leg hard
	}

	images := p.ingestGeneratedImages(ctx, result, subject, style, req)
	// The billable unit is generation, not ingestion — metering counts the
	// images the provider produced even when ingestion loses some (spec
	// §6.2 amendment).
	p.meterGeneration(ctx, result, style, len(result.Images))

	return images, nil
}

// ingestGeneratedImages stores each generation with its provenance and
// returns the compose-ready assets. Ingestion failures skip their image —
// the leg degrades rather than failing.
func (p *composeGeneratedImageProvider) ingestGeneratedImages(ctx context.Context, result ai.ImageGenerationResult, subject, style string, req promoter.ComposeImageRequest) []promoter.ComposeImage {
	images := make([]promoter.ComposeImage, 0, len(result.Images))

	for _, generated := range result.Images {
		provenance := generatedImageProvenance(result, subject, composeGeneratedImageSize, composeGeneratedImageQuality, style)

		mediaID, _, err := p.media.StoreFromBytesWithProvenance(ctx, p.uploaderID, generated.PNGBytes, "ai-illustration.png", nil, media.IngestionSystem, provenance)
		if err != nil {
			slog.Warn("composer imagery: generated image ingestion failed", "error", err)
			continue
		}

		row, err := p.media.GetMediaWriter(ctx, mediaID)
		if err != nil {
			continue
		}

		serveURL := media.ServeURL(row.StorageBucket, row.StoragePath)
		if serveURL == "" {
			continue
		}

		images = append(images, promoter.ComposeImage{
			MediaID: mediaID,
			URL:     serveURL,
			Alt:     composeGeneratedAlt(req),
			Kind:    imageryLegGenerated,
		})
	}

	return images
}

// styleFor resolves the rendering style for an entity type through
// ai.image_generation.compose_styles (spec §6.6) — operator configuration,
// never pipeline inference. Unmapped types, an absent/unparsable setting,
// and invalid style values all resolve to the illustrative default with
// the same degrade-and-warn posture as compose.imagery_chain.
func (p *composeGeneratedImageProvider) styleFor(ctx context.Context, entityType string) string {
	if p.settings == nil {
		return ai.ImageStyleIllustrative
	}

	raw := strings.TrimSpace(p.settings.GetStringOr(ctx, "ai.image_generation.compose_styles", ""))
	if raw == "" {
		return ai.ImageStyleIllustrative
	}

	var styles map[string]string
	if err := json.Unmarshal([]byte(raw), &styles); err != nil {
		slog.Warn("composer imagery: ai.image_generation.compose_styles unparsable — using illustrative", "error", err)
		return ai.ImageStyleIllustrative
	}

	configured, ok := styles[entityType]
	if !ok {
		return ai.ImageStyleIllustrative
	}

	style, valid := ai.NormalizeImageStyle(configured)
	if !valid {
		slog.Warn("composer imagery: compose_styles entry has invalid style — using illustrative", "entity_type", entityType, "configured", configured)
		return ai.ImageStyleIllustrative
	}

	return style
}

// meterGeneration records the pipeline spend once per successful dispatch —
// per-image pricing times the images actually produced, zero tokens,
// parameters in meta (spec §6.2/§4). Pipeline spend carries no user
// attribution; metering errors are logged and swallowed exactly like
// text-pipeline usage recording.
func (p *composeGeneratedImageProvider) meterGeneration(ctx context.Context, result ai.ImageGenerationResult, style string, count int) {
	if count == 0 || p.usage == nil || p.costs == nil {
		return
	}

	cost := p.costs.EstimateImageCost(ctx, result.Provider, result.Model, composeGeneratedImageSize, composeGeneratedImageQuality, count)
	meta, _ := json.Marshal(map[string]any{
		imageryMetaKeySize:    composeGeneratedImageSize,
		imageryMetaKeyQuality: composeGeneratedImageQuality,
		imageryMetaKeyCount:   count,
		"style":              style,
	})

	if err := p.usage.RecordAIUsageMeta(ctx, pgtype.UUID{}, result.Provider, result.Model, "image_generation", "composer", 0, 0, 0, cost, meta); err != nil {
		slog.Warn("composer imagery: usage recording failed", "error", err)
	}
}

// composeGenerationSubject distills the article subject for the generation
// prompt. The query the composer distilled for stock search is exactly the
// terse subject phrasing a generation prompt wants — same deterministic
// hygiene, no extra model turn.
func composeGenerationSubject(req promoter.ComposeImageRequest) string {
	subject := strings.TrimSpace(req.Query)
	if subject == "" {
		subject = strings.TrimSpace(strings.ReplaceAll(req.EntityType, "_", " "))
	}

	if subject == "" {
		return ""
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		return subject
	}

	return fmt.Sprintf("An editorial illustration for an article titled %q about %s", truncateAltText(title, 120), subject)
}

// composeGeneratedAlt — generated illustration alt text describes the
// article's subject matter, not the machine that made it (no public AI
// attribution in reader-facing surfaces, spec §3.2).
func composeGeneratedAlt(req promoter.ComposeImageRequest) string {
	subject := strings.TrimSpace(req.Query)
	if subject == "" {
		subject = strings.TrimSpace(strings.ReplaceAll(req.EntityType, "_", " "))
	}

	if subject == "" {
		return "Editorial illustration"
	}

	return "Illustration — " + truncateAltText(subject, 110)
}

// generatedImageProvenance builds the media.provenance bag for generated
// imagery (spec §4 shape). The as-submitted prompt is the unwrapped
// subject — the wrapper is constant platform policy and storing it on
// every row would be noise; revised_prompt carries whatever the provider
// actually expanded.
func generatedImageProvenance(result ai.ImageGenerationResult, subject, size, quality, style string) json.RawMessage {
	prov := map[string]any{
		"kind":                imageryLegGenerated,
		"provider":            result.Provider,
		"model":               result.Model,
		imageryMetaKeyPrompt:  subject,
		"style":               style,
		imageryMetaKeySize:    size,
		imageryMetaKeyQuality: quality,
		"generated_at":        time.Now().UTC().Format(time.RFC3339),
	}

	if result.RevisedPrompt != "" {
		prov["revised_prompt"] = result.RevisedPrompt
	}

	raw, err := json.Marshal(prov)
	if err != nil {
		return json.RawMessage(`{}`)
	}

	return json.RawMessage(raw)
}

// ---------------------------------------------------------------------------
// Wiring
// ---------------------------------------------------------------------------

// composeImageryDeps are the collaborators the chain constructor needs —
// assembled once at startup; settings and the feature flag stay live
// through the interfaces because both are hot-reloadable (Rule 3/§42).
type composeImageryDeps struct {
	stock      *stock.Service
	media      *media.Service
	dispatcher *ai.Dispatcher
	usage      interface {
		RecordAIUsageMeta(ctx context.Context, userID pgtype.UUID, provider, model, taskType, requestRef string, promptTokens, completionTokens, totalTokens int32, costUSD float64, meta json.RawMessage) error
	}
	costs    *ai.CostEstimator
	settings composerImagerySettings
	flags    interface {
		IsEnabled(ctx context.Context, key string) bool
	}
	uploaderID pgtype.UUID
}

// composeImageryProvider assembles the production chain: every leg
// registered, ordering resolved per entity type from compose.imagery_chain
// with the spec defaults. Legs self-disable at request time when their
// backing capability is unavailable (no render service configured, flag
// off, no image providers chained) — registration is unconditional so a
// capability appearing later needs no restart.
func composeImageryProvider(deps composeImageryDeps) promoter.ComposeImageProvider {
	legs := map[string]promoter.ComposeImageProvider{
		imageryLegStock: &intelComposeStockImageProvider{
			stock:      deps.stock,
			media:      deps.media,
			uploaderID: deps.uploaderID,
		},
		imageryLegScreenshot: &composeScreenshotImageProvider{
			media:      deps.media,
			uploaderID: deps.uploaderID,
		},
		imageryLegGenerated: &composeGeneratedImageProvider{
			dispatcher: deps.dispatcher,
			media:      deps.media,
			uploaderID: deps.uploaderID,
			usage:      deps.usage,
			costs:      deps.costs,
			settings:   deps.settings,
			flagCheck: func(ctx context.Context) bool {
				if deps.flags == nil {
					return false
				}

				return deps.flags.IsEnabled(ctx, "feature.ai_image_generation")
			},
		},
	}

	return &chainedComposeImageProvider{legs: legs, settings: deps.settings}
}
