package ai

// Cloudflare Workers AI image generation backend (spec
// 2026-12-31-content-imagery §6.5) — the second image-only provider_type,
// carrying the FLUX family behind the account-scoped Workers AI REST API.
//
// Two transport irregularities are the vendor's contract, not design
// choices: the FLUX.2 family requires multipart/form-data even for
// prompt-only calls, while flux-1-schnell speaks plain JSON with a closed
// schema (no width/height — fixed 1024x1024 output). Quality tiers map
// onto inference steps per family; everything else — editorial wrapping,
// refusal semantics, chain fallback, metering — is the shared machinery.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // DecodeConfig format registration
	_ "image/png"  // DecodeConfig format registration
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// CloudflareImagesProviderType is the provider_type for the Cloudflare
// Workers AI backend. Restricted to the image_generation category exactly
// as openai-images is.
const CloudflareImagesProviderType = "cloudflare-images"

// cfImageDimension bounds are the vendor's accepted width/height range
// for the FLUX.2 family (256–1920 px per dimension).
const (
	cfImageDimensionMin = 256
	cfImageDimensionMax = 1920
)

// CloudflareImagesProvider implements Provider (inert — image-only) plus
// ImageGenerator against the Workers AI REST API. Base URL is the
// account-scoped API base with no default:
// https://api.cloudflare.com/client/v4/accounts/{account_id} — the
// account id is not derivable from the token.
type CloudflareImagesProvider struct {
	name       string
	baseURL    string
	apiKey     string
	model      string
	httpClient *http.Client
}

// NewCloudflareImagesProvider constructs the backend. model defaults to
// the Apache-2.0-licensed klein-4b when empty — the vendor's
// quality-per-neuron sweet spot.
func NewCloudflareImagesProvider(name, apiKey, baseURL, model string) *CloudflareImagesProvider {
	if model == "" {
		model = "@cf/black-forest-labs/flux-2-klein-4b"
	}

	return &CloudflareImagesProvider{
		name:       name,
		baseURL:    strings.TrimRight(baseURL, "/"),
		apiKey:     apiKey,
		model:      model,
		httpClient: &http.Client{Timeout: 180 * time.Second},
	}
}

// Name implements Provider.
func (p *CloudflareImagesProvider) Name() string {
	if p.name != "" {
		return p.name
	}

	return "cloudflare-images"
}

// SupportsGenerativeDispatch reports that this provider must never serve
// prompt/chat dispatch — it is image-only by construction.
func (p *CloudflareImagesProvider) SupportsGenerativeDispatch() bool {
	return false
}

// Send implements Provider as an honest incapability — the images backend
// is dispatched through DispatchImage only.
func (p *CloudflareImagesProvider) Send(_ context.Context, _ Request) (Response, error) {
	return Response{}, errors.New("cloudflare-images: image-only provider — dispatch through image_generation")
}

// ChatWithTools implements Provider as unsupported.
func (p *CloudflareImagesProvider) ChatWithTools(_ context.Context, _ ChatWithToolsRequest) (ChatWithToolsResponse, error) {
	return ChatWithToolsResponse{}, ErrFunctionCallingUnsupported
}

// VerifyWebhookSignature implements Provider — the Workers AI API is
// synchronous; there are no webhooks to verify.
func (p *CloudflareImagesProvider) VerifyWebhookSignature(_ []byte, _ string) error {
	return errors.New("cloudflare-images: webhooks unsupported")
}

// Models implements Provider — the admin model picker catalog.
func (p *CloudflareImagesProvider) Models() []ModelInfo {
	return []ModelInfo{{ID: p.model, Label: p.model}}
}

// cfImageModelCatalog is the curated picker list for the autocomplete —
// presentational, never enforced: operators can type any current or
// future Workers AI image model id into the free-text field. The vendor
// catalog evolves faster than this list; that is expected and harmless.
var cfImageModelCatalog = []ModelInfo{
	{ID: "@cf/black-forest-labs/flux-2-klein-4b", Label: "FLUX.2 klein 4B — fast, Apache 2.0, ~flat per-MP billing"},
	{ID: "@cf/black-forest-labs/flux-2-klein-9b", Label: "FLUX.2 klein 9B — higher craft, heavier neurons"},
	{ID: "@cf/black-forest-labs/flux-2-dev", Label: "FLUX.2 dev — full-quality photorealism, slowest"},
	{ID: "@cf/black-forest-labs/flux-1-schnell", Label: "FLUX.1 schnell — cheapest, fixed 1024x1024"},
	{ID: "@cf/leonardo/lucid-origin", Label: "Leonardo Lucid Origin — photorealism/aesthetics"},
	{ID: "@cf/leonardo/phoenix-1.0", Label: "Leonardo Phoenix 1.0 — photorealism/aesthetics"},
}

// FetchModels implements Provider. The Workers AI catalog search endpoint
// is account-optional and its task taxonomy is vendor-moving; the curated
// catalog is the honest picker surface — any id remains typeable.
func (p *CloudflareImagesProvider) FetchModels(_ context.Context) ([]ModelInfo, error) {
	return cfImageModelCatalog, nil
}

// cfUseMultipart reports whether the model requires multipart/form-data
// transport. The FLUX.2 unified generate-and-edit family accepts
// multipart only — even prompt-only calls; flux-1-schnell is the closed
// JSON exception. Unknown models default to multipart: the unified
// contract is where the vendor catalog is moving.
func cfUseMultipart(model string) bool {
	return !strings.Contains(model, "flux-1-schnell")
}

// cfStepsForQuality maps the platform quality tiers onto inference steps
// per model family (spec §6.5 table). Zero means the parameter is
// omitted and the vendor default applies.
func cfStepsForQuality(model, quality string) int {
	if quality == "" {
		return 0
	}

	switch {
	case strings.Contains(model, "flux-1-schnell"):
		switch quality {
		case imageQualityLow:
			return 4
		case imageQualityMedium:
			return 6
		case imageQualityHigh:
			return 8
		}
	case strings.Contains(model, "flux-2-dev"):
		switch quality {
		case imageQualityLow:
			return 16
		case imageQualityMedium:
			return 28
		case imageQualityHigh:
			return 40
		}
	case strings.Contains(model, "flux-2-klein"):
		switch quality {
		case imageQualityLow:
			return 4
		case imageQualityMedium:
			return 8
		case imageQualityHigh:
			return 12
		}
	}

	// Models outside the three documented families take the tiers at
	// face value — the same numbers as the distilled family, the most
	// conservative reading of low/medium/high.
	switch quality {
	case imageQualityLow:
		return 4
	case imageQualityMedium:
		return 8
	case imageQualityHigh:
		return 12
	}

	return 0
}

// cfValidateQuality rejects unknown quality tiers honestly — never a
// silent substitution into a tier the caller did not ask for.
func cfValidateQuality(quality string) error {
	switch quality {
	case "", imageQualityLow, imageQualityMedium, imageQualityHigh:
		return nil
	}

	return fmt.Errorf("cloudflare-images: unsupported quality %q", quality)
}

// cfParseSize parses the platform "WxH" size into pixel dimensions. The
// FLUX.2 family accepts 256–1920 per dimension; flux-1-schnell's schema
// is closed and fixed at 1024×1024 — any other size against a schnell
// row is an honest validation error directing the caller to FLUX.2.
func cfParseSize(model, size string) (width, height int, err error) {
	if size == "" {
		size = imageSizeDefault
	}

	parts := strings.Split(strings.ToLower(size), "x")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("cloudflare-images: invalid size %q — expected WxH (e.g. 1024x1024)", size)
	}

	width, werr := strconv.Atoi(parts[0])
	height, herr := strconv.Atoi(parts[1])

	if werr != nil || herr != nil || width <= 0 || height <= 0 {
		return 0, 0, fmt.Errorf("cloudflare-images: invalid size %q — expected WxH pixel dimensions", size)
	}

	if strings.Contains(model, "flux-1-schnell") {
		if width != 1024 || height != 1024 {
			return 0, 0, fmt.Errorf("cloudflare-images: size %q unsupported for flux-1-schnell — its schema is fixed at 1024x1024; use a FLUX.2 family model for other sizes", size)
		}

		return width, height, nil
	}

	if width < cfImageDimensionMin || width > cfImageDimensionMax || height < cfImageDimensionMin || height > cfImageDimensionMax {
		return 0, 0, fmt.Errorf("cloudflare-images: size %q out of range — dimensions must be %d–%d px", size, cfImageDimensionMin, cfImageDimensionMax)
	}

	return width, height, nil
}

// cfImageEnvelope is the standard Workers AI response wrapper.
type cfImageEnvelope struct {
	Result struct {
		Image string `json:"image"`
	} `json:"result"`
	Success bool `json:"success"`
	Errors  []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// GenerateImage implements ImageGenerator. Workers AI generates one
// image per call — count loops sequential single generations and
// aggregates, so a count of N is N vendor-billed units exactly as §6.2's
// metering expects.
func (p *CloudflareImagesProvider) GenerateImage(ctx context.Context, req ImageGenerationRequest) (ImageGenerationResult, error) {
	if p.apiKey == "" {
		return ImageGenerationResult{}, errors.New("cloudflare-images: API key not configured")
	}

	if p.baseURL == "" {
		return ImageGenerationResult{}, errors.New("cloudflare-images: base_url not configured — the account-scoped REST base (https://api.cloudflare.com/client/v4/accounts/{account_id}) is required")
	}

	if strings.TrimSpace(req.Prompt) == "" {
		return ImageGenerationResult{}, errors.New("cloudflare-images: prompt is required")
	}

	model := p.model
	if req.Model != "" {
		model = req.Model
	}

	if err := cfValidateQuality(req.Quality); err != nil {
		return ImageGenerationResult{}, err
	}

	width, height, err := cfParseSize(model, req.Size)
	if err != nil {
		return ImageGenerationResult{}, err
	}

	count := req.Count
	if count <= 0 {
		count = 1
	}

	if count > ImageGenerationMaxCount {
		count = ImageGenerationMaxCount
	}

	steps := cfStepsForQuality(model, req.Quality)

	images := make([]GeneratedImage, 0, count)
	for i := 0; i < count; i++ {
		raw, err := p.generateOne(ctx, model, req.Prompt, width, height, steps)
		if err != nil {
			// A mid-loop failure after successful generations still
			// surfaces as an error — the generated-and-metered count is
			// the dispatcher's concern, and partial success would lie
			// about what the caller asked for.
			return ImageGenerationResult{}, err
		}

		w, h, mime := sniffImageDimensions(raw)
		images = append(images, GeneratedImage{
			PNGBytes: raw,
			MIMEType: mime,
			Width:    w,
			Height:   h,
		})
	}

	return ImageGenerationResult{
		Images:   images,
		Provider: p.Name(),
		Model:    model,
	}, nil
}

// generateOne performs one generation round trip and returns the decoded
// image bytes. Transport shape is model-family-dependent (§6.5).
func (p *CloudflareImagesProvider) generateOne(ctx context.Context, model, prompt string, width, height, steps int) ([]byte, error) {
	endpoint := p.baseURL + "/ai/run/" + model

	var bodyBytes []byte
	var contentType string

	if cfUseMultipart(model) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)

		fields := map[string]string{
			"prompt": strings.TrimSpace(prompt),
			"width":  strconv.Itoa(width),
			"height": strconv.Itoa(height),
		}

		if steps > 0 {
			fields["steps"] = strconv.Itoa(steps)
		}

		for field, value := range fields {
			if err := w.WriteField(field, value); err != nil {
				return nil, fmt.Errorf("cloudflare-images: build multipart: %w", err)
			}
		}

		if err := w.Close(); err != nil {
			return nil, fmt.Errorf("cloudflare-images: finalize multipart: %w", err)
		}

		bodyBytes = buf.Bytes()
		contentType = w.FormDataContentType()
	} else {
		payload := map[string]any{"prompt": strings.TrimSpace(prompt)}

		if steps > 0 {
			payload["steps"] = steps
		}

		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("cloudflare-images: marshal: %w", err)
		}

		bodyBytes = encoded
		contentType = "application/json"
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("cloudflare-images: build request: %w", err)
	}

	httpReq.Header.Set("Content-Type", contentType)
	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("cloudflare-images: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("cloudflare-images: read: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, &HTTPStatusError{
			Provider: p.Name(),
			Op:       "images",
			Status:   resp.StatusCode,
			Body:     string(respBody),
		}
	}

	var out cfImageEnvelope
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, fmt.Errorf("cloudflare-images: decode envelope: %w", err)
	}

	if !out.Success {
		msg := "vendor-reported failure"
		if len(out.Errors) > 0 && out.Errors[0].Message != "" {
			msg = out.Errors[0].Message
		}

		return nil, fmt.Errorf("cloudflare-images: generation failed: %s", msg)
	}

	if out.Result.Image == "" {
		return nil, errors.New("cloudflare-images: response carried no image payload")
	}

	raw, err := base64.StdEncoding.DecodeString(out.Result.Image)
	if err != nil {
		return nil, fmt.Errorf("cloudflare-images: decode image payload: %w", err)
	}

	return raw, nil
}

// sniffImageDimensions reads width/height/MIME off the generated bytes —
// sniffed, never assumed (§6.5): the vendor does not guarantee one
// encoding across model families. PNG and JPEG dimensions come from the
// stdlib decoder; WebP is magic-sniffed with unknown dimensions (the
// ingestion path re-sniffing and re-encoding is authoritative either
// way).
func sniffImageDimensions(raw []byte) (width, height int, mime string) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err == nil {
		switch format {
		case "png":
			return cfg.Width, cfg.Height, imageMIMETypePNG
		case "jpeg":
			return cfg.Width, cfg.Height, "image/jpeg"
		case "gif":
			return cfg.Width, cfg.Height, "image/gif"
		}
	}

	// WebP: RIFF container with WEBP form type — stdlib carries no
	// decoder, so dimensions stay unknown.
	if len(raw) >= 12 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WEBP" {
		return 0, 0, "image/webp"
	}

	return 0, 0, imageMIMETypePNG
}
