// Package ai — tools_media_imagery.go implements the content-imagery media
// tools for the AI Agent Executor (spec 2026-12-31-content-imagery §10):
//
//   - media.capture_screenshot — capture a real page through the render
//     service and ingest it as caller-owned media
//   - media.generate_image     — generate illustration through the
//     image_generation gateway chain, metered per image
//   - media.ingest_bytes       — ingest caller-supplied image bytes (the
//     terminal-lane path for host-generated/host-captured assets)
//
// Editorial constraints (§3) are part of the caller contract: generated
// imagery is illustrative-only through the non-overridable server-side
// prompt wrapper, and screenshots are real-page captures that never
// escalate around bot walls.
package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// nowUTCString timestamps provenance entries in RFC3339.
func nowUTCString() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// ErrScreenshotCaptureUnavailable is the wiring-layer translation of
// media.ErrScreenshotUnavailable — no render service configured or the
// shared render circuit breaker open.
var ErrScreenshotCaptureUnavailable = errors.New("screenshot capture unavailable")

// ErrScreenshotTargetUnreachable is the wiring-layer translation of
// media.ErrScreenshotTargetUnreachable — the target host cannot be
// navigated by anyone (DNS failure, refused connection, dead host), so
// the caller should pick a different page rather than retry.
var ErrScreenshotTargetUnreachable = errors.New("screenshot target unreachable")

// ErrScreenshotTargetWalled is the wiring-layer translation of
// media.ErrScreenshotWalled — the target presented a bot wall and
// editorial capture never escalates.
var ErrScreenshotTargetWalled = errors.New("screenshot target walled the capture")

// ErrScreenshotTargetInvalid is the wiring-layer translation of
// media.ErrScreenshotTargetInvalid — the capture URL failed SSRF
// validation before delegation.
var ErrScreenshotTargetInvalid = errors.New("screenshot target invalid")

// ErrScreenshotIngestion is the wiring-layer translation of
// media.ErrScreenshotIngestion — the capture succeeded but writing the
// asset into the library failed. Distinct from capture-phase failures
// because ingestion can be a partial write: the failure must stay cached
// against duplication rather than releasing the idempotency key.
var ErrScreenshotIngestion = errors.New("screenshot ingestion failed")

// Response payload keys — hoisted because the multi-image response shapes
// and provenance records repeat them.
const (
	imgToolKeyMediaID      = "media_id"
	imgToolKeyScanEnqueued = "scan_enqueued"
	imgToolKeyProvider     = "provider"
	imgToolKeyModel        = "model"
	imgToolKeyPrompt       = "prompt"
	imgToolKeyCount        = "count"
	imgToolKeyMedia        = "media"
	imgToolKeyMIMEType     = "mime_type"
	imgToolKeyFileBytes    = "file_size_bytes"
)

// ---------------------------------------------------------------------------
// media.capture_screenshot
// ---------------------------------------------------------------------------

type mediaCaptureScreenshotArgs struct {
	URL            string  `json:"url"`
	AltText        string  `json:"alt_text"`
	Caption        *string `json:"caption,omitempty"`
	FullPage       bool    `json:"full_page,omitempty"`
	ViewportWidth  int     `json:"viewport_width,omitempty"`
	ViewportHeight int     `json:"viewport_height,omitempty"`
	WaitSelector   string  `json:"wait_selector,omitempty"`
	TimeoutMs      int     `json:"timeout_ms,omitempty"`
	Format         string  `json:"format,omitempty"`
}

// screenshotCaptureErrorResult translates capture-flow failures into
// honest tool outcomes. Every failure here is mutation-free — capture
// failures mean no bytes ever reached ingestion, ingestion failure means
// the single insert never committed — so the idempotency key is released
// and a corrected retry re-executes.
func screenshotCaptureErrorResult(err error) *ToolResult {
	switch {
	case errors.Is(err, ErrScreenshotCaptureUnavailable):
		return errorToolResultWriteFree("screenshot_capture_unavailable", "screenshot capture is unavailable — no render service is configured or the service circuit breaker is open; retry later or use media.ingest_url/media.ingest_bytes")
	case errors.Is(err, ErrScreenshotTargetUnreachable):
		return errorToolResultWriteFree("screenshot_target_unreachable", "the target host cannot be reached — DNS resolution failed, the connection was refused, or the host is down; verify the URL or choose a different page (retrying will not help while the target is dead)")
	case errors.Is(err, ErrScreenshotTargetWalled):
		return errorToolResultWriteFree("screenshot_target_walled", "the target page presented a bot wall — editorial capture never escalates around walls, so this page cannot be captured by the platform; capture it on your host and use media.ingest_bytes, or choose a different page")
	case errors.Is(err, ErrScreenshotTargetInvalid):
		return errorToolResultWriteFree("invalid_arguments", err.Error())
	case errors.Is(err, ErrIngestTypeRestricted):
		return errorToolResultWriteFree("media_type_restricted", "the platform's media upload policy does not allow this asset type")
	case errors.Is(err, ErrScreenshotIngestion):
		// Ingestion can be a partial write (a row may exist unconfirmed),
		// so this failure is NEVER write-free — releasing the key would
		// let a same-key retry duplicate the asset. Capture-phase failures
		// above stay write-free: nothing was written.
		return errorToolResult("ingest_failed", "the capture succeeded but writing it into the library failed: "+err.Error())
	}

	return errorToolResultWriteFree("screenshot_capture_failed", err.Error())
}

// validateCaptureScreenshotArgs runs the input gates for capture: the URL
// and alt-text requirements plus the budget floor — sub-minimum budgets are
// rejected at the boundary (spec §5.1) because a navigation plus one
// rasterization cannot fit under ~2s, so the render service would fail the
// capture before it starts. The honest input error belongs here, not after
// a doomed round trip.
func validateCaptureScreenshotArgs(a *mediaCaptureScreenshotArgs) *ToolResult {
	if strings.TrimSpace(a.URL) == "" {
		return errorToolResultWriteFree("invalid_arguments", "url is required")
	}

	// Alt text is a required input (spec §10) — accessibility is not
	// optional, and a capture the caller cannot describe should not
	// enter the library.
	if strings.TrimSpace(a.AltText) == "" {
		return errorToolResultWriteFree("invalid_arguments", "alt_text is required — describe what the capture shows")
	}

	if a.TimeoutMs != 0 && a.TimeoutMs < 2000 {
		return errorToolResultWriteFree("invalid_arguments", "timeout_ms below 2000 cannot cover a navigation plus rasterization — raise the budget or omit it for the default")
	}

	return nil
}

// MediaCaptureScreenshotHandler implements media.capture_screenshot —
// capture a real page through the render service and ingest the capture as
// caller-owned media with screenshot provenance.
func MediaCaptureScreenshotHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Media == nil {
			return errorToolResult("media_unavailable", "media service is not configured"), nil
		}

		var a mediaCaptureScreenshotArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if validationErr := validateCaptureScreenshotArgs(&a); validationErr != nil {
			return validationErr, nil
		}

		mediaID, capture, scanEnqueued, err := deps.Media.CaptureAndStoreScreenshot(ctx, userID, MediaScreenshotInput{
			URL:            a.URL,
			WaitSelector:   a.WaitSelector,
			TimeoutMs:      a.TimeoutMs,
			ViewportWidth:  a.ViewportWidth,
			ViewportHeight: a.ViewportHeight,
			FullPage:       a.FullPage,
			Format:         a.Format,
		})
		if err != nil {
			return screenshotCaptureErrorResult(err), nil
		}

		out := map[string]any{
			imgToolKeyMediaID:      uuidString(mediaID),
			imgToolKeyScanEnqueued: scanEnqueued,
		}

		if capture != nil {
			out["width"] = capture.Width
			out["height"] = capture.Height
			out["final_url"] = capture.FinalURL
			out["captured_at"] = capture.CapturedAt
		}

		// Alt text/caption apply post-insert through the owner-scoped
		// metadata update — same as media.ingest_url.
		metadataWarning := ""

		alt := strings.TrimSpace(a.AltText)
		if err := deps.Media.UpdateMetadataOwn(ctx, userID, mediaID, &alt, a.Caption, nil, nil, nil, pgtype.UUID{}); err != nil {
			metadataWarning = err.Error()
		}

		if m, err := deps.Media.GetMediaWriter(ctx, mediaID); err == nil {
			out["media"] = mediaRowToMap(deps, &m)

			// Flat url/serve_url mirror the documented response contract
			// (spec §7) — the nested media object carries them too, but a
			// caller following the catalog contract reads them here.
			if url := deps.Media.GetMediaURL(&m); url != "" {
				out["url"] = url
			}

			if serveURL := deps.Media.GetMediaServeURL(&m); serveURL != "" {
				out["serve_url"] = serveURL
			}
		}

		if metadataWarning != "" {
			out["metadata_warning"] = metadataWarning
		}

		return successToolResult(out), nil
	}
}

// ---------------------------------------------------------------------------
// media.generate_image
// ---------------------------------------------------------------------------

type mediaGenerateImageArgs struct {
	Prompt  string  `json:"prompt"`
	AltText string  `json:"alt_text"`
	Caption *string `json:"caption,omitempty"`
	Style   string  `json:"style,omitempty"`
	Size    string  `json:"size,omitempty"`
	Quality string  `json:"quality,omitempty"`
	Count   int     `json:"count,omitempty"`
}

// MediaGenerateImageHandler implements media.generate_image — metered
// AI-generated illustration. The caller's prompt is wrapped server-side
// with the non-overridable editorial constraints before dispatch; spend is
// budget-checked before dispatch and metered per image after success.
func MediaGenerateImageHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Media == nil {
			return errorToolResult("media_unavailable", "media service is not configured"), nil
		}

		if deps.ImageGeneration == nil {
			return errorToolResult("image_generation_unavailable", "image generation is not configured on this platform"), nil
		}

		a, count, fail := validateGenerateImageArgs(ctx, args, deps, userID)
		if fail != nil {
			return fail, nil
		}

		style, ok := NormalizeImageStyle(a.Style)
		if !ok {
			return errorToolResultWriteFree("invalid_arguments", "style must be \"illustrative\" or \"photographic\" — illustrative renders flat/painterly conceptual art; photographic renders photorealistic atmosphere (cityscapes, architecture, objects — never people, never named real landmarks)"), nil
		}

		result, err := deps.ImageGeneration.DispatchImage(ctx, ImageGenerationRequest{
			Prompt:  WrapEditorialImagePrompt(strings.TrimSpace(a.Prompt), style),
			Size:    a.Size,
			Quality: a.Quality,
			Count:   count,
		})
		if err != nil {
			return errorToolResultWriteFree("image_generation_failed", err.Error()), nil
		}

		if len(result.Images) == 0 {
			return errorToolResultWriteFree("image_generation_failed", "the provider returned no images"), nil
		}

		size := a.Size
		if size == "" {
			size = imageSizeDefault
		}

		quality := a.Quality
		if quality == "" {
			quality = imageQualityMedium
		}

		// Meter immediately after successful dispatch, before ingestion:
		// the billable unit is generation, and ingestion outcomes must
		// never unmeter spend that already happened (spec §6.2 amendment).
		costUSD := meterGeneratedImages(ctx, deps, userID, result, size, quality, style, len(result.Images))

		entries, ingestFail := ingestGeneratedImages(ctx, deps, userID, result, strings.TrimSpace(a.Prompt), size, quality, style)
		if ingestFail != nil {
			return ingestFail, nil
		}

		return successToolResult(buildGenerationResponse(ctx, deps, userID, entries, result, costUSD, strings.TrimSpace(a.AltText), a.Caption)), nil
	}
}

// validateGenerateImageArgs parses and validates the generation arguments
// plus the pre-dispatch gates (feature flag, count cap, cost budget).
// A non-nil ToolResult is the failure response — every pre-dispatch
// failure is mutation-free by construction.
func validateGenerateImageArgs(ctx context.Context, args json.RawMessage, deps *ToolDeps, userID pgtype.UUID) (mediaGenerateImageArgs, int, *ToolResult) {
	var a mediaGenerateImageArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return a, 0, errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err))
	}

	if strings.TrimSpace(a.Prompt) == "" {
		return a, 0, errorToolResultWriteFree("invalid_arguments", "prompt is required")
	}

	if strings.TrimSpace(a.AltText) == "" {
		return a, 0, errorToolResultWriteFree("invalid_arguments", "alt_text is required — describe what the illustration shows")
	}

	if !deps.ImageGeneration.ImageGenerationEnabled(ctx) {
		return a, 0, errorToolResultWriteFree("image_generation_disabled", "AI image generation is disabled on this platform (feature.ai_image_generation)")
	}

	count := a.Count
	if count <= 0 {
		count = 1
	}

	if count > ImageGenerationMaxCount {
		return a, 0, errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("count caps at %d images per call", ImageGenerationMaxCount))
	}

	// The caller's daily cost budget is enforced before dispatch
	// (spec §10) — generation spends real inference money and a
	// spent-then-rejected outcome is unacceptable.
	if err := deps.ImageGeneration.CheckImageCostBudget(ctx, userID); err != nil {
		return a, 0, errorToolResultWriteFree("budget_exceeded", err.Error()+" — image generation is unavailable until the budget resets")
	}

	return a, count, nil
}

// generatedImageEntry is one ingested generation result.
type generatedImageEntry struct {
	mediaID      pgtype.UUID
	width        int
	height       int
	scanEnqueued bool
}

// ingestGeneratedImages stores every generated image with its generation
// provenance. Ingestion failures are NEVER write-free, even before the
// first insert: metering already recorded the generation spend before
// ingestion began, so the call is never mutation-free and the idempotency
// key must stay cached against a double-billing retry (§103 step 4).
func ingestGeneratedImages(ctx context.Context, deps *ToolDeps, userID pgtype.UUID, result ImageGenerationResult, promptText, size, quality, style string) ([]generatedImageEntry, *ToolResult) {
	entries := make([]generatedImageEntry, 0, len(result.Images))

	for i, img := range result.Images {
		provenance := map[string]any{
			"kind":             "generated",
			imgToolKeyProvider: result.Provider,
			imgToolKeyModel:    result.Model,
			imgToolKeyPrompt:   promptText,
			"style":            style,
			"size":             size,
			"quality":          quality,
			"generated_at":     nowUTCString(),
		}
		if result.RevisedPrompt != "" {
			provenance["revised_prompt"] = result.RevisedPrompt
		}

		provRaw, _ := json.Marshal(provenance)

		filename := fmt.Sprintf("generated-%d.png", i+1)

		mediaID, scanEnqueued, err := deps.Media.StoreFromBytesWithProvenance(ctx, userID, img.PNGBytes, filename, nil, provRaw)
		if err != nil {
			code := "ingest_failed"
			msg := err.Error()

			if errors.Is(err, ErrIngestTypeRestricted) {
				code = "media_type_restricted"
				msg = "the platform's media upload policy rejected the generated asset type"
			}

			// NEVER write-free: metering already recorded the generation
			// spend before ingestion began, so the call is never
			// mutation-free — releasing the key would let a same-key retry
			// regenerate and double-bill. The failure stays cached (§103
			// step 4), and the error carries any already-ingested media
			// IDs so those assets are never orphaned silently.
			return nil, ingestionFailureResult(code, msg, entries)
		}

		entries = append(entries, generatedImageEntry{mediaID: mediaID, width: img.Width, height: img.Height, scanEnqueued: scanEnqueued})
	}

	return entries, nil
}

// ingestionFailureResult builds the cached-write ingestion failure with
// the IDs of any images that DID ingest — the caller paid for every
// generation, so partial results must never vanish into silence.
func ingestionFailureResult(code, msg string, entries []generatedImageEntry) *ToolResult {
	if len(entries) == 0 {
		return errorToolResult(code, msg)
	}

	// Extend the canonical error payload rather than building a parallel
	// shape — the {error, code} contract stays single-sourced.
	res := errorToolResult(code, msg+" — some images ingested successfully before the failure; their media IDs are in ingested_media_ids")

	var payload map[string]any
	if err := json.Unmarshal([]byte(res.Content), &payload); err != nil {
		return res
	}

	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, uuidString(e.mediaID))
	}

	payload["ingested_media_ids"] = ids

	b, _ := json.Marshal(payload)
	res.Content = string(b)

	return res
}

// meterGeneratedImages records the successful generation's spend: per-image
// cost with zero token counts and parameters in meta, plus the unified
// daily cost accumulator.
func meterGeneratedImages(ctx context.Context, deps *ToolDeps, userID pgtype.UUID, result ImageGenerationResult, size, quality, style string, count int) float64 {
	costUSD := deps.ImageGeneration.EstimateImageCost(ctx, result.Provider, result.Model, size, quality, count)

	meta, _ := json.Marshal(map[string]any{
		"size":          size,
		"quality":       quality,
		imgToolKeyCount: count,
		"style":         style,
	})
	deps.ImageGeneration.RecordImageUsage(ctx, userID, result.Provider, result.Model, "media.generate_image", costUSD, meta)
	deps.ImageGeneration.RecordImageCost(ctx, userID, costUSD)

	return costUSD
}

// buildGenerationResponse serializes the per-image results with URLs and
// applies alt text/caption post-insert.
func buildGenerationResponse(ctx context.Context, deps *ToolDeps, userID pgtype.UUID, entries []generatedImageEntry, result ImageGenerationResult, costUSD float64, alt string, caption *string) map[string]any {
	images := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		item := map[string]any{
			imgToolKeyMediaID:      uuidString(entry.mediaID),
			"width":                entry.width,
			"height":               entry.height,
			"cost_usd":             costUSD / float64(len(entries)),
			imgToolKeyScanEnqueued: entry.scanEnqueued,
		}

		if m, err := deps.Media.GetMediaWriter(ctx, entry.mediaID); err == nil {
			if url := deps.Media.GetMediaURL(&m); url != "" {
				item["url"] = url
			}

			if serveURL := deps.Media.GetMediaServeURL(&m); serveURL != "" {
				item["serve_url"] = serveURL
			}
		}

		images = append(images, item)
	}

	// Alt text/caption apply per image post-insert.
	metadataWarnings := 0

	for _, entry := range entries {
		if err := deps.Media.UpdateMetadataOwn(ctx, userID, entry.mediaID, &alt, caption, nil, nil, nil, pgtype.UUID{}); err != nil {
			metadataWarnings++
		}
	}

	out := map[string]any{
		"images":           images,
		"cost_usd":         costUSD,
		imgToolKeyProvider: result.Provider,
		imgToolKeyModel:    result.Model,
	}

	if result.RevisedPrompt != "" {
		out["revised_prompt"] = result.RevisedPrompt
	}

	if metadataWarnings > 0 {
		out["metadata_warning"] = fmt.Sprintf("alt text/caption application failed for %d image(s) — retry with media.update", metadataWarnings)
	}

	return out
}

// ---------------------------------------------------------------------------
// media.ingest_bytes
// ---------------------------------------------------------------------------

type mediaIngestBytesArgs struct {
	DataBase64 string  `json:"data_base64"`
	Filename   string  `json:"filename"`
	AltText    *string `json:"alt_text,omitempty"`
	Caption    *string `json:"caption,omitempty"`
}

// validateIngestBytesArgs parses and validates the byte-ingestion
// arguments, decoding the base64 payload. Every failure is mutation-free.
func validateIngestBytesArgs(ctx context.Context, args json.RawMessage, deps *ToolDeps) (mediaIngestBytesArgs, []byte, *ToolResult) {
	var a mediaIngestBytesArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return a, nil, errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err))
	}

	if strings.TrimSpace(a.DataBase64) == "" {
		return a, nil, errorToolResultWriteFree("invalid_arguments", "data_base64 is required")
	}

	if strings.TrimSpace(a.Filename) == "" {
		return a, nil, errorToolResultWriteFree("invalid_arguments", "filename is required")
	}

	// Reject oversize payloads BEFORE decoding: the base64 length bounds
	// the decoded size exactly (3 bytes per 4 characters), so a payload
	// that cannot fit the upload cap is refused without allocating the
	// decode buffer (spec §7 — honest rejection, never silent truncation).
	if maxBytes := deps.Media.MaxUploadBytes(ctx); maxBytes > 0 {
		if decodedCeiling := int64(len(a.DataBase64)) / 4 * 3; decodedCeiling > maxBytes {
			return a, nil, errorToolResultWriteFree("payload_too_large", fmt.Sprintf("data_base64 implies %d+ decoded bytes, exceeding the platform upload cap of %d bytes — JPEG-encode large captures (photographic PNG inflates 5-10x), or use media.ingest_url with a reachable URL", decodedCeiling, maxBytes))
		}
	}

	data, err := base64.StdEncoding.DecodeString(a.DataBase64)
	if err != nil {
		return a, nil, errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("data_base64 is not valid base64: %v", err))
	}

	if len(data) == 0 {
		return a, nil, errorToolResultWriteFree("invalid_arguments", "data_base64 decoded to zero bytes")
	}

	return a, data, nil
}

// MediaIngestBytesHandler implements media.ingest_bytes — the
// terminal-lane byte ingestion path. Bytes flow through the identical
// member ingestion pipeline as URL ingestion: content-sniffed MIME
// validation, size cap, raster optimization, virus-scan enqueue.
func MediaIngestBytesHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Media == nil {
			return errorToolResult("media_unavailable", "media service is not configured"), nil
		}

		a, data, fail := validateIngestBytesArgs(ctx, args, deps)
		if fail != nil {
			return fail, nil
		}

		mediaID, scanEnqueued, err := deps.Media.StoreFromBytes(ctx, userID, data, strings.TrimSpace(a.Filename), nil)
		if err != nil {
			// Single-mutation tool — failure means the insert never
			// committed, so the key releases for a corrected retry.
			if errors.Is(err, ErrIngestTypeRestricted) {
				return errorToolResultWriteFree("media_type_restricted", "the platform's media upload policy does not allow this asset type — images pass; executables, archives, and disallowed video types do not"), nil
			}

			return errorToolResultWriteFree("ingest_failed", err.Error()), nil
		}

		out := map[string]any{
			imgToolKeyMediaID:      uuidString(mediaID),
			imgToolKeyScanEnqueued: scanEnqueued,
		}

		metadataWarning := ""

		if a.AltText != nil || a.Caption != nil {
			if err := deps.Media.UpdateMetadataOwn(ctx, userID, mediaID, a.AltText, a.Caption, nil, nil, nil, pgtype.UUID{}); err != nil {
				metadataWarning = err.Error()
			}
		}

		if m, err := deps.Media.GetMediaWriter(ctx, mediaID); err == nil {
			out["media"] = mediaRowToMap(deps, &m)
			out[imgToolKeyMIMEType] = m.MimeType
			out[imgToolKeyFileBytes] = m.FileSizeBytes

			// Flat url/serve_url — same documented-contract posture as
			// media.capture_screenshot.
			if url := deps.Media.GetMediaURL(&m); url != "" {
				out["url"] = url
			}

			if serveURL := deps.Media.GetMediaServeURL(&m); serveURL != "" {
				out["serve_url"] = serveURL
			}
		}

		if metadataWarning != "" {
			out["metadata_warning"] = metadataWarning
		}

		return successToolResult(out), nil
	}
}
