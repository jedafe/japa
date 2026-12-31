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

// ErrScreenshotTargetWalled is the wiring-layer translation of
// media.ErrScreenshotWalled — the target presented a bot wall and
// editorial capture never escalates.
var ErrScreenshotTargetWalled = errors.New("screenshot target walled the capture")

// ErrScreenshotTargetInvalid is the wiring-layer translation of
// media.ErrScreenshotTargetInvalid — the capture URL failed SSRF
// validation before delegation.
var ErrScreenshotTargetInvalid = errors.New("screenshot target invalid")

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
	Format         string  `json:"format,omitempty"`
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

		if strings.TrimSpace(a.URL) == "" {
			return errorToolResultWriteFree("invalid_arguments", "url is required"), nil
		}

		// Alt text is a required input (spec §10) — accessibility is not
		// optional, and a capture the caller cannot describe should not
		// enter the library.
		if strings.TrimSpace(a.AltText) == "" {
			return errorToolResultWriteFree("invalid_arguments", "alt_text is required — describe what the capture shows"), nil
		}

		mediaID, capture, err := deps.Media.CaptureAndStoreScreenshot(ctx, userID, MediaScreenshotInput{
			URL:            a.URL,
			WaitSelector:   a.WaitSelector,
			ViewportWidth:  a.ViewportWidth,
			ViewportHeight: a.ViewportHeight,
			FullPage:       a.FullPage,
			Format:         a.Format,
		})
		if err != nil {
			// Every failure here is mutation-free — capture failures mean
			// no bytes ever reached ingestion, ingestion failure means the
			// single insert never committed — so the idempotency key is
			// released and a corrected retry re-executes.
			switch {
			case errors.Is(err, ErrScreenshotCaptureUnavailable):
				return errorToolResultWriteFree("screenshot_capture_unavailable", "screenshot capture is unavailable — no render service is configured or the service circuit breaker is open; retry later or use media.ingest_url/media.ingest_bytes"), nil
			case errors.Is(err, ErrScreenshotTargetWalled):
				return errorToolResultWriteFree("screenshot_target_walled", "the target page presented a bot wall — editorial capture never escalates around walls, so this page cannot be captured by the platform; capture it on your host and use media.ingest_bytes, or choose a different page"), nil
			case errors.Is(err, ErrScreenshotTargetInvalid):
				return errorToolResultWriteFree("invalid_arguments", err.Error()), nil
			case errors.Is(err, ErrIngestTypeRestricted):
				return errorToolResultWriteFree("media_type_restricted", "the platform's media upload policy does not allow this asset type"), nil
			}

			return errorToolResultWriteFree("screenshot_capture_failed", err.Error()), nil
		}

		out := map[string]any{
			"media_id":      uuidString(mediaID),
			"scan_enqueued": true,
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

		var a mediaGenerateImageArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if strings.TrimSpace(a.Prompt) == "" {
			return errorToolResultWriteFree("invalid_arguments", "prompt is required"), nil
		}

		if strings.TrimSpace(a.AltText) == "" {
			return errorToolResultWriteFree("invalid_arguments", "alt_text is required — describe what the illustration shows"), nil
		}

		if !deps.ImageGeneration.ImageGenerationEnabled(ctx) {
			return errorToolResultWriteFree("image_generation_disabled", "AI image generation is disabled on this platform (feature.ai_image_generation)"), nil
		}

		count := a.Count
		if count <= 0 {
			count = 1
		}

		if count > ImageGenerationMaxCount {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("count caps at %d images per call", ImageGenerationMaxCount)), nil
		}

		// The caller's daily cost budget is enforced before dispatch
		// (spec §10) — generation spends real inference money and a
		// spent-then-rejected outcome is unacceptable.
		if err := deps.ImageGeneration.CheckImageCostBudget(ctx, userID); err != nil {
			return errorToolResultWriteFree("budget_exceeded", "your daily AI spend budget is exhausted — image generation is unavailable until it resets"), nil
		}

		result, err := deps.ImageGeneration.DispatchImage(ctx, ImageGenerationRequest{
			Prompt:  WrapEditorialImagePrompt(strings.TrimSpace(a.Prompt)),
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
			size = "1024x1024"
		}

		quality := a.Quality
		if quality == "" {
			quality = "medium"
		}

		type generatedEntry struct {
			mediaID pgtype.UUID
			width   int
			height  int
		}

		entries := make([]generatedEntry, 0, len(result.Images))

		for i, img := range result.Images {
			provenance := map[string]any{
				"kind":         "generated",
				"provider":     result.Provider,
				"model":        result.Model,
				"prompt":       strings.TrimSpace(a.Prompt),
				"size":         size,
				"quality":      quality,
				"generated_at": nowUTCString(),
			}
			if result.RevisedPrompt != "" {
				provenance["revised_prompt"] = result.RevisedPrompt
			}

			provRaw, _ := json.Marshal(provenance)

			filename := fmt.Sprintf("generated-%d.png", i+1)
			mediaID, err := deps.Media.StoreFromBytesWithProvenance(ctx, userID, img.PNGBytes, filename, nil, provRaw)
			if err != nil {
				// Write-free only while no image has committed — once any
				// ingestion succeeded the failure is partial-write and the
				// key must stay cached against duplication.
				writeFree := len(entries) == 0
				code := "ingest_failed"
				msg := err.Error()

				if errors.Is(err, ErrIngestTypeRestricted) {
					code = "media_type_restricted"
					msg = "the platform's media upload policy rejected the generated asset type"
				}

				if writeFree {
					return errorToolResultWriteFree(code, msg), nil
				}

				return errorToolResult(code, msg), nil
			}

			entries = append(entries, generatedEntry{mediaID: mediaID, width: img.Width, height: img.Height})
		}

		// Meter the successful generation: per-image cost, zero tokens,
		// parameters in meta; the unified daily accumulator sees the spend
		// through RecordImageCost.
		costUSD := deps.ImageGeneration.EstimateImageCost(ctx, result.Provider, result.Model, size, quality, len(entries))

		meta, _ := json.Marshal(map[string]any{
			"size":    size,
			"quality": quality,
			"count":   len(entries),
		})
		deps.ImageGeneration.RecordImageUsage(ctx, userID, result.Provider, result.Model, "media.generate_image", costUSD, meta)
		deps.ImageGeneration.RecordImageCost(ctx, userID, costUSD)

		images := make([]map[string]any, 0, len(entries))
		for _, entry := range entries {
			item := map[string]any{
				"media_id": uuidString(entry.mediaID),
				"width":    entry.width,
				"height":   entry.height,
				"cost_usd": costUSD / float64(len(entries)),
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
		alt := strings.TrimSpace(a.AltText)
		metadataWarnings := 0

		for _, entry := range entries {
			if err := deps.Media.UpdateMetadataOwn(ctx, userID, entry.mediaID, &alt, a.Caption, nil, nil, nil, pgtype.UUID{}); err != nil {
				metadataWarnings++
			}
		}

		out := map[string]any{
			"images":   images,
			"cost_usd": costUSD,
			"provider": result.Provider,
			"model":    result.Model,
		}

		if result.RevisedPrompt != "" {
			out["revised_prompt"] = result.RevisedPrompt
		}

		if metadataWarnings > 0 {
			out["metadata_warning"] = fmt.Sprintf("alt text/caption application failed for %d image(s) — retry with media.update", metadataWarnings)
		}

		return successToolResult(out), nil
	}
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

// base64InflationNumerator/base64InflationDenominator approximate the
// base64 size inflation (4/3 plus padding) for the pre-decode honesty
// check — a payload that cannot fit the upload cap is rejected before
// decoding rather than after allocating the full decode buffer.
const (
	base64InflationNumerator   = 4
	base64InflationDenominator = 3
)

// MediaIngestBytesHandler implements media.ingest_bytes — the
// terminal-lane byte ingestion path. Bytes flow through the identical
// member ingestion pipeline as URL ingestion: content-sniffed MIME
// validation, size cap, raster optimization, virus-scan enqueue.
func MediaIngestBytesHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Media == nil {
			return errorToolResult("media_unavailable", "media service is not configured"), nil
		}

		var a mediaIngestBytesArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if strings.TrimSpace(a.DataBase64) == "" {
			return errorToolResultWriteFree("invalid_arguments", "data_base64 is required"), nil
		}

		if strings.TrimSpace(a.Filename) == "" {
			return errorToolResultWriteFree("invalid_arguments", "filename is required"), nil
		}

		data, err := base64.StdEncoding.DecodeString(a.DataBase64)
		if err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("data_base64 is not valid base64: %v", err)), nil
		}

		if len(data) == 0 {
			return errorToolResultWriteFree("invalid_arguments", "data_base64 decoded to zero bytes"), nil
		}

		mediaID, err := deps.Media.StoreFromBytes(ctx, userID, data, a.Filename, nil)
		if err != nil {
			// Single-mutation tool — failure means the insert never
			// committed, so the key releases for a corrected retry.
			if errors.Is(err, ErrIngestTypeRestricted) {
				return errorToolResultWriteFree("media_type_restricted", "the platform's media upload policy does not allow this asset type — images pass; executables, archives, and disallowed video types do not"), nil
			}

			return errorToolResultWriteFree("ingest_failed", err.Error()), nil
		}

		out := map[string]any{
			"media_id":      uuidString(mediaID),
			"scan_enqueued": true,
		}

		metadataWarning := ""
		if a.AltText != nil || a.Caption != nil {
			if err := deps.Media.UpdateMetadataOwn(ctx, userID, mediaID, a.AltText, a.Caption, nil, nil, nil, pgtype.UUID{}); err != nil {
				metadataWarning = err.Error()
			}
		}

		if m, err := deps.Media.GetMediaWriter(ctx, mediaID); err == nil {
			out["media"] = mediaRowToMap(deps, &m)
			out["mime_type"] = m.MimeType
			out["file_size_bytes"] = m.FileSizeBytes
		}

		if metadataWarning != "" {
			out["metadata_warning"] = metadataWarning
		}

		return successToolResult(out), nil
	}
}
