package ai

// Image generation capability (spec 2026-12-31-content-imagery §6) —
// the image_generation dispatcher category, the parallel ImageGenerator
// interface, and the first backend (openai-images, OpenAI Images API).
//
// Image generation does not ride the text Provider chat contract: the
// category exists so provider rows/chains/priority/breakers work through
// the standard machinery, but generation dispatch type-asserts chain
// members to ImageGenerator. Image-only providers report
// SupportsGenerativeDispatch() == false so a misconfigured row is never
// mistaken for a prompt/chat provider.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// OpenAIImagesProviderType is the provider_type for the OpenAI Images API
// backend (gpt-image-1 family). Restricted to the image_generation
// category exactly as typesafe is restricted to judgment categories.
const OpenAIImagesProviderType = "openai-images"

// ImageGenerationMaxCount caps images per generation call (spec §7 —
// cost control for metered generation).
const ImageGenerationMaxCount = 4

// ImageGenerationRequest is one provider-neutral generation call.
type ImageGenerationRequest struct {
	Prompt  string
	Size    string // "1024x1024" default; provider-validated set
	Quality string // "low" | "medium" | "high" — mapped per provider
	Count   int    // 1..ImageGenerationMaxCount
	Model   string // empty = provider default
}

// GeneratedImage is one image in a generation result.
type GeneratedImage struct {
	PNGBytes []byte
	MIMEType string
	Width    int
	Height   int
}

// ImageGenerationResult is the provider-neutral generation output.
type ImageGenerationResult struct {
	Images        []GeneratedImage
	RevisedPrompt string
	Provider      string
	Model         string
}

// ImageGenerator is the parallel image-generation contract. Providers
// implementing it are eligible for DispatchImage.
type ImageGenerator interface {
	GenerateImage(ctx context.Context, req ImageGenerationRequest) (ImageGenerationResult, error)
}

// ---------------------------------------------------------------------------
// OpenAI Images API backend
// ---------------------------------------------------------------------------

// OpenAIImagesProvider implements Provider (inert — image-only) plus
// ImageGenerator against the OpenAI Images API. Base URL follows the
// OpenAI-compatible convention: https://api.openai.com/v1.
type OpenAIImagesProvider struct {
	name       string
	baseURL    string
	apiKey     string
	model      string
	httpClient *http.Client
}

// NewOpenAIImagesProvider constructs the images backend. model defaults
// to gpt-image-1 when empty.
func NewOpenAIImagesProvider(name, apiKey, baseURL, model string) *OpenAIImagesProvider {
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}

	if model == "" {
		model = "gpt-image-1"
	}

	return &OpenAIImagesProvider{
		name:       name,
		baseURL:    strings.TrimRight(baseURL, "/"),
		apiKey:     apiKey,
		model:      model,
		httpClient: &http.Client{Timeout: 120 * time.Second},
	}
}

// Name implements Provider.
func (p *OpenAIImagesProvider) Name() string {
	if p.name != "" {
		return p.name
	}

	return "openai-images"
}

// SupportsGenerativeDispatch reports that this provider must never serve
// prompt/chat dispatch — it is image-only by construction.
func (p *OpenAIImagesProvider) SupportsGenerativeDispatch() bool {
	return false
}

// Send implements Provider as an honest incapability — the images backend
// is dispatched through DispatchImage only.
func (p *OpenAIImagesProvider) Send(_ context.Context, _ Request) (Response, error) {
	return Response{}, errors.New("openai-images: image-only provider — dispatch through image_generation")
}

// ChatWithTools implements Provider as unsupported.
func (p *OpenAIImagesProvider) ChatWithTools(_ context.Context, _ ChatWithToolsRequest) (ChatWithToolsResponse, error) {
	return ChatWithToolsResponse{}, ErrFunctionCallingUnsupported
}

// VerifyWebhookSignature implements Provider — the Images API is
// synchronous; there are no webhooks to verify.
func (p *OpenAIImagesProvider) VerifyWebhookSignature(_ []byte, _ string) error {
	return errors.New("openai-images: webhooks unsupported")
}

// Models implements Provider — the admin model picker catalog.
func (p *OpenAIImagesProvider) Models() []ModelInfo {
	return []ModelInfo{{ID: p.model, Label: p.model}}
}

// FetchModels implements Provider — the images API shares the platform
// /models endpoint, so discovery works like any OpenAI-compatible backend.
func (p *OpenAIImagesProvider) FetchModels(ctx context.Context) ([]ModelInfo, error) {
	if p.apiKey == "" {
		return nil, errors.New("openai-images: API key not configured")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/models", nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Authorization", "Bearer "+p.apiKey)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openai-images: models endpoint status %d", resp.StatusCode)
	}

	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}

	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out); err != nil {
		return nil, err
	}

	models := make([]ModelInfo, 0, len(out.Data))
	for _, m := range out.Data {
		if strings.Contains(m.ID, "image") {
			models = append(models, ModelInfo{ID: m.ID, Label: m.ID})
		}
	}

	return models, nil
}

// openAIImageSizes / openAIImageQualities are the gpt-image-1 contract
// gpt-image enumeration values. imageParamAuto is provider-native
// delegation and accepted for both size and quality; the quality tiers
// are shared with the tool-layer defaults and pricing keys.
const (
	imageMIMETypePNG   = "image/png"
	imageSizeDefault   = "1024x1024"
	imageParamAuto     = "auto"
	imageQualityLow    = "low"
	imageQualityMedium = "medium"
	imageQualityHigh   = "high"
)

var openAIImageSizes = map[string]bool{
	imageSizeDefault: true,
	"1536x1024":      true,
	"1024x1536":      true,
	imageParamAuto:   true,
}

var openAIImageQualities = map[string]bool{
	imageQualityLow:    true,
	imageQualityMedium: true,
	imageQualityHigh:   true,
	imageParamAuto:     true,
}

type openAIImageRequest struct {
	Model   string `json:"model"`
	Prompt  string `json:"prompt"`
	N       int    `json:"n"`
	Size    string `json:"size"`
	Quality string `json:"quality,omitempty"`
}

type openAIImageResponse struct {
	Data []struct {
		B64JSON       string `json:"b64_json"`
		RevisedPrompt string `json:"revised_prompt"`
	} `json:"data"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

// GenerateImage implements ImageGenerator against POST /images/generations.
// gpt-image-family responses carry b64_json payloads directly — no URL
// fetch round-trip, no expiring links.
func (p *OpenAIImagesProvider) GenerateImage(ctx context.Context, req ImageGenerationRequest) (ImageGenerationResult, error) {
	if p.apiKey == "" {
		return ImageGenerationResult{}, errors.New("openai-images: API key not configured")
	}

	size, quality, count, model, err := validateOpenAIImageRequest(p, req)
	if err != nil {
		return ImageGenerationResult{}, err
	}

	out, err := p.executeImageGeneration(ctx, model, req.Prompt, size, quality, count)
	if err != nil {
		return ImageGenerationResult{}, err
	}

	return decodeOpenAIImageResponse(p, out, model)
}

// validateOpenAIImageRequest normalizes the generation envelope against
// the gpt-image contract surface — unknown sizes/qualities are caller
// bugs, never silent substitutions.
func validateOpenAIImageRequest(p *OpenAIImagesProvider, req ImageGenerationRequest) (size, quality string, count int, model string, err error) {
	if strings.TrimSpace(req.Prompt) == "" {
		return "", "", 0, "", errors.New("openai-images: prompt is required")
	}

	size = req.Size
	if size == "" {
		size = imageSizeDefault
	}

	if !openAIImageSizes[size] {
		return "", "", 0, "", fmt.Errorf("openai-images: unsupported size %q", size)
	}

	quality = req.Quality
	if quality != "" && !openAIImageQualities[quality] {
		return "", "", 0, "", fmt.Errorf("openai-images: unsupported quality %q", quality)
	}

	count = req.Count
	if count <= 0 {
		count = 1
	}

	if count > ImageGenerationMaxCount {
		count = ImageGenerationMaxCount
	}

	model = p.model
	if req.Model != "" {
		model = req.Model
	}

	return size, quality, count, model, nil
}

// executeImageGeneration performs the POST /images/generations round trip
// and decodes the response envelope. gpt-image-family responses carry
// b64_json payloads directly — no URL fetch round-trip, no expiring links.
func (p *OpenAIImagesProvider) executeImageGeneration(ctx context.Context, model, prompt, size, quality string, count int) (openAIImageResponse, error) {
	body, err := json.Marshal(openAIImageRequest{
		Model:   model,
		Prompt:  strings.TrimSpace(prompt),
		N:       count,
		Size:    size,
		Quality: quality,
	})
	if err != nil {
		return openAIImageResponse{}, fmt.Errorf("openai-images: marshal: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/images/generations", bytes.NewReader(body))
	if err != nil {
		return openAIImageResponse{}, fmt.Errorf("openai-images: build request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return openAIImageResponse{}, fmt.Errorf("openai-images: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return openAIImageResponse{}, fmt.Errorf("openai-images: read: %w", err)
	}

	var out openAIImageResponse
	if err := json.Unmarshal(respBody, &out); err != nil {
		return openAIImageResponse{}, fmt.Errorf("openai-images: decode: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return openAIImageResponse{}, &HTTPStatusError{
			Provider: p.Name(),
			Op:       "images",
			Status:   resp.StatusCode,
			Body:     string(respBody),
		}
	}

	return out, nil
}

// decodeOpenAIImageResponse unpacks the generation payloads — decoding,
// dimension reading, and the revised prompt.
func decodeOpenAIImageResponse(p *OpenAIImagesProvider, out openAIImageResponse, model string) (ImageGenerationResult, error) {
	if len(out.Data) == 0 {
		return ImageGenerationResult{}, errors.New("openai-images: response carried no images")
	}

	images := make([]GeneratedImage, 0, len(out.Data))
	revised := ""

	for _, item := range out.Data {
		if item.B64JSON == "" {
			continue
		}

		raw, err := base64.StdEncoding.DecodeString(item.B64JSON)
		if err != nil {
			return ImageGenerationResult{}, fmt.Errorf("openai-images: decode image payload: %w", err)
		}

		// gpt-image generation output is PNG-encoded regardless of the
		// request surface; the sniffing ingestion path re-verifies.
		w, h := pngDimensions(raw)
		images = append(images, GeneratedImage{
			PNGBytes: raw,
			MIMEType: imageMIMETypePNG,
			Width:    w,
			Height:   h,
		})

		if revised == "" {
			revised = item.RevisedPrompt
		}
	}

	if len(images) == 0 {
		return ImageGenerationResult{}, errors.New("openai-images: response carried no decodable images")
	}

	return ImageGenerationResult{
		Images:        images,
		RevisedPrompt: revised,
		Provider:      p.Name(),
		Model:         model,
	}, nil
}

// pngDimensions reads width/height out of the PNG IHDR header — same
// 8-byte-signature + IHDR layout the render service parses in TypeScript.
func pngDimensions(raw []byte) (int, int) {
	if len(raw) < 24 {
		return 0, 0
	}

	if string(raw[12:16]) != "IHDR" {
		return 0, 0
	}

	w := int(raw[16])<<24 | int(raw[17])<<16 | int(raw[18])<<8 | int(raw[19])
	h := int(raw[20])<<24 | int(raw[21])<<16 | int(raw[22])<<8 | int(raw[23])

	return w, h
}

// ---------------------------------------------------------------------------
// Dispatcher image dispatch
// ---------------------------------------------------------------------------

// DispatchImage dispatches one image generation through the
// image_generation chain with the same circuit-breaker fallback posture
// as text Dispatch: chain order, broken-provider skipping, try-next on
// failure. Chain members without the ImageGenerator capability are
// skipped — a misconfigured chat provider row in the category cannot
// produce confusing prompt-contract errors.
func (d *Dispatcher) DispatchImage(ctx context.Context, req ImageGenerationRequest) (ImageGenerationResult, error) {
	providers := d.providersForModel("image_generation", req.Model)

	if len(providers) == 0 {
		return ImageGenerationResult{}, fmt.Errorf("%w for category %q", ErrNoProviders, "image_generation")
	}

	capable := make([]Provider, 0, len(providers))
	for _, p := range providers {
		if _, ok := p.(ImageGenerator); ok {
			capable = append(capable, p)
		}
	}

	if len(capable) == 0 {
		return ImageGenerationResult{}, fmt.Errorf("%w for category %q with image-generation capability", ErrNoProviders, "image_generation")
	}

	chain := d.chainWithBreaker(capable)

	var lastErr error

	for i, p := range chain {
		gen, _ := p.(ImageGenerator)

		result, err := gen.GenerateImage(ctx, req)
		if err == nil {
			d.recordProviderSuccess(p.Name())

			return result, nil
		}

		d.recordProviderFailure(p.Name(), err, time.Now())
		lastErr = err

		// Client-error rejections never fall back (spec §6.4 amendment):
		// a content-policy or invalid-request refusal means the REQUEST
		// is unacceptable — the identical prompt fails everywhere, and
		// shopping it to the next provider would shop past a correct
		// refusal. Auth, quota, rate limiting, 5xx, and network failures
		// are provider-specific and fall back normally.
		if isImageClientError(err) {
			return ImageGenerationResult{}, fmt.Errorf("ai: image generation rejected: %w", err)
		}

		if i < len(chain)-1 {
			slog.Error(
				"ai image provider failed, trying next",
				"provider", p.Name(),
				"category", "image_generation",
				"error", err,
			)
		}
	}

	return ImageGenerationResult{}, fmt.Errorf("ai: all providers for category %q failed: %w", "image_generation", lastErr)
}

// isImageClientError reports whether err is a 400/422-class provider
// rejection — content policy, moderation, invalid request — as opposed
// to provider-specific failures (401/403 auth, 429 quota, 5xx, network)
// that chain fallback exists for.
func isImageClientError(err error) bool {
	var statusErr *HTTPStatusError
	if !errors.As(err, &statusErr) {
		return false
	}

	return statusErr.Status == http.StatusBadRequest || statusErr.Status == http.StatusUnprocessableEntity
}

// Editorial image-generation styles (spec 2026-12-31-content-imagery
// §6.4). Style selects the rendering directive only — it never relaxes a
// subject prohibition, and the prohibitions are absolute across both
// styles.
const (
	// ImageStyleIllustrative is the default everywhere: flat/painterly
	// conceptual editorial art.
	ImageStyleIllustrative = "illustrative"

	// ImageStylePhotographic renders photorealistic documentary-style
	// atmosphere — cityscapes, architecture, interiors, landscapes,
	// objects, textures. The people prohibition is absolute in this
	// style (any photographic human is photorealistic by construction),
	// and named real landmarks are forbidden because a generated image
	// of a real place is a false visual claim about that place.
	ImageStylePhotographic = "photographic"
)

// NormalizeImageStyle validates a caller-supplied style value. Empty
// resolves to the illustrative default; anything outside the valid set
// is rejected — never silently coerced (spec §6.4).
func NormalizeImageStyle(raw string) (string, bool) {
	switch strings.TrimSpace(raw) {
	case "", ImageStyleIllustrative:
		return ImageStyleIllustrative, true
	case ImageStylePhotographic:
		return ImageStylePhotographic, true
	}

	return "", false
}

// editorialPhotographicPromptWrapper is the photographic-style wrapper
// verbatim from spec §6.4 — platform policy constant.
const editorialPhotographicPromptWrapper = `Editorial photograph for a relocation-and-immigration knowledge platform.
Photorealistic documentary editorial photography — natural light,
realistic texture and depth of field, generic atmospheric scene. STRICT
CONSTRAINTS: no people whatsoever — no faces, bodies, silhouettes,
crowds, or body parts; no specific named landmarks, buildings, campuses,
or addresses — a generic evocative scene, never a depiction of a real
identifiable place; no government emblems, crests, flags, official seals,
or logos; no passports, visas, certificates, forms, documents, or
ID-like artifacts; no user interfaces, screens, or anything resembling a
real website or app screenshot; no legible text, signage, license plates,
or branding; no watermarks. Suitable subjects: cityscapes, street scenes,
architecture, interiors, landscapes, objects, food, textures. Subject:
`

// editorialIllustrativePromptWrapper is the illustrative-style wrapper
// verbatim from spec §6.4 — platform policy constant.
const editorialIllustrativePromptWrapper = `Editorial illustration for a relocation-and-immigration knowledge
platform. Flat or painterly illustrative style. STRICT CONSTRAINTS:
no photorealistic people and no identifiable faces; no government
emblems, crests, flags-as-credentials, or official logos; no passports,
visas, certificates, forms, documents, or ID-like artifacts; no user
interfaces, screens, or anything resembling a real website or app
screenshot; no watermarks or embedded text unless the prompt explicitly
asks for a typographic poster. Subject:
`

// WrapEditorialImagePrompt applies the non-overridable platform editorial
// constraints to every member-facing or pipeline image-generation prompt
// (spec 2026-12-31-content-imagery §6.4/§3.2): the style directive is
// selected per call, the subject prohibitions bind both styles, and the
// wrapper is platform policy applied server-side — callers supply only
// the subject, never the constraints. Style must be pre-validated through
// NormalizeImageStyle; an unrecognized value falls back to illustrative
// because every caller validates at its boundary first.
func WrapEditorialImagePrompt(subject, style string) string {
	if style == ImageStylePhotographic {
		return editorialPhotographicPromptWrapper + subject
	}

	return editorialIllustrativePromptWrapper + subject
}
