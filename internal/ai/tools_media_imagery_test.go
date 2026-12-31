package ai

// tools_media_imagery_test.go — unit tests for the content-imagery media
// tools (spec 2026-12-31-content-imagery §10): capture_screenshot,
// generate_image, ingest_bytes.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
)

// ---------------------------------------------------------------------------
// Generation stub
// ---------------------------------------------------------------------------

type stubImageGeneration struct {
	enabled       bool
	dispatchErr   error
	dispatchCalls int
	lastRequest   ImageGenerationRequest
	result        ImageGenerationResult
	budgetErr     error
	recordedCost  float64
	usageRows     int
	costPerImage  float64
}

func (s *stubImageGeneration) DispatchImage(ctx context.Context, req ImageGenerationRequest) (ImageGenerationResult, error) {
	s.dispatchCalls++
	s.lastRequest = req

	if s.dispatchErr != nil {
		return ImageGenerationResult{}, s.dispatchErr
	}

	return s.result, nil
}

func (s *stubImageGeneration) ImageGenerationEnabled(ctx context.Context) bool {
	return s.enabled
}

func (s *stubImageGeneration) EstimateImageCost(ctx context.Context, provider, model, size, quality string, count int) float64 {
	return s.costPerImage * float64(count)
}

func (s *stubImageGeneration) RecordImageUsage(ctx context.Context, userID pgtype.UUID, provider, model, requestRef string, costUSD float64, meta json.RawMessage) {
	s.usageRows++
}

func (s *stubImageGeneration) CheckImageCostBudget(ctx context.Context, userID pgtype.UUID) error {
	return s.budgetErr
}

func (s *stubImageGeneration) RecordImageCost(ctx context.Context, userID pgtype.UUID, costUSD float64) {
	s.recordedCost = costUSD
}

func imageryTestDeps() (*ToolDeps, *stubMediaService) {
	svc := &stubMediaService{
		media: gen.Medium{
			ID:           pgtype.UUID{Bytes: [16]byte{1, 2, 3}, Valid: true},
			MimeType:     "image/png",
			StorageBucket: "media",
			StoragePath:  "x/y.png",
		},
	}

	return &ToolDeps{Media: svc}, svc
}

func userUUID() pgtype.UUID {
	return pgtype.UUID{Bytes: [16]byte{9, 9, 9}, Valid: true}
}

// ---------------------------------------------------------------------------
// media.capture_screenshot
// ---------------------------------------------------------------------------

func TestMediaCaptureScreenshotSuccess(t *testing.T) {
	t.Parallel()

	deps, svc := imageryTestDeps()
	handler := MediaCaptureScreenshotHandler(deps)

	res, err := handler(context.Background(), json.RawMessage(`{"url":"https://www.canada.ca/apply","alt_text":"The IRCC application page on canada.ca"}`), userUUID())
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status == ToolCallStatusError {
		t.Fatalf("unexpected error result: %v", res)
	}

	if svc.capturedURL != "https://www.canada.ca/apply" {
		t.Fatalf("capture target mismatch: %s", svc.capturedURL)
	}

	if svc.updatedAlt == nil || !strings.Contains(*svc.updatedAlt, "IRCC application") {
		t.Fatalf("alt text not applied post-insert: %+v", svc.updatedAlt)
	}
}

func TestMediaCaptureScreenshotRequiresAltText(t *testing.T) {
	t.Parallel()

	deps, svc := imageryTestDeps()
	handler := MediaCaptureScreenshotHandler(deps)

	res, _ := handler(context.Background(), json.RawMessage(`{"url":"https://example.org"}`), userUUID())
	if res.Status != ToolCallStatusError {
		t.Fatal("missing alt_text must error — accessibility is not optional")
	}

	if svc.capturedURL != "" {
		t.Fatal("no capture may be attempted without alt text")
	}
}

func TestMediaCaptureScreenshotWalled(t *testing.T) {
	t.Parallel()

	deps, svc := imageryTestDeps()
	svc.captureErr = ErrScreenshotTargetWalled
	handler := MediaCaptureScreenshotHandler(deps)

	res, _ := handler(context.Background(), json.RawMessage(`{"url":"https://example.org","alt_text":"x"}`), userUUID())
	if res.Status != ToolCallStatusError {
		t.Fatal("walled target must error")
	}

	text, _ := json.Marshal(res)
	if !strings.Contains(string(text), "screenshot_target_walled") {
		t.Fatalf("walled outcome must surface its dedicated code: %s", text)
	}
}

func TestMediaCaptureScreenshotUnavailable(t *testing.T) {
	t.Parallel()

	deps, svc := imageryTestDeps()
	svc.captureErr = ErrScreenshotCaptureUnavailable
	handler := MediaCaptureScreenshotHandler(deps)

	res, _ := handler(context.Background(), json.RawMessage(`{"url":"https://example.org","alt_text":"x"}`), userUUID())
	if res.Status != ToolCallStatusError {
		t.Fatal("unavailable service must error")
	}

	text, _ := json.Marshal(res)
	if !strings.Contains(string(text), "screenshot_capture_unavailable") {
		t.Fatalf("unavailability must surface its dedicated code: %s", text)
	}
}

// ---------------------------------------------------------------------------
// media.generate_image
// ---------------------------------------------------------------------------

func generationResult() ImageGenerationResult {
	return ImageGenerationResult{
		Images: []GeneratedImage{
			{PNGBytes: []byte{0x89, 0x50, 0x4e, 0x47, 1, 2, 3}, MIMEType: "image/png", Width: 1024, Height: 1024},
		},
		RevisedPrompt: "A flat editorial illustration of a moving box",
		Provider:      "openai-images",
		Model:         "gpt-image-1",
	}
}

func TestMediaGenerateImageSuccess(t *testing.T) {
	t.Parallel()

	deps, svc := imageryTestDeps()
	genSvc := &stubImageGeneration{enabled: true, result: generationResult(), costPerImage: 0.04}
	deps.ImageGeneration = genSvc

	handler := MediaGenerateImageHandler(deps)
	res, err := handler(context.Background(), json.RawMessage(`{"prompt":"a moving box on a doorstep","alt_text":"Illustration of a moving box"}`), userUUID())
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status == ToolCallStatusError {
		t.Fatalf("unexpected error result: %v", res)
	}

	if genSvc.dispatchCalls != 1 {
		t.Fatalf("expected one dispatch, got %d", genSvc.dispatchCalls)
	}

	// The server-side editorial wrapper must wrap the caller prompt — the
	// wrapper is non-overridable platform policy.
	if !strings.Contains(genSvc.lastRequest.Prompt, "STRICT CONSTRAINTS") || !strings.Contains(genSvc.lastRequest.Prompt, "moving box") {
		t.Fatalf("prompt not wrapped with editorial constraints: %s", genSvc.lastRequest.Prompt)
	}

	if svc.storedBytesLen == 0 {
		t.Fatal("generated bytes not ingested")
	}

	// Provenance must carry the generation metadata.
	var prov map[string]any
	if err := json.Unmarshal(svc.storedProvenance, &prov); err != nil {
		t.Fatalf("provenance unparseable: %v", err)
	}

	if prov["kind"] != "generated" || prov["provider"] != "openai-images" {
		t.Fatalf("provenance incomplete: %v", prov)
	}

	// Metering: usage row + unified cost accumulator.
	if genSvc.usageRows != 1 {
		t.Fatalf("usage not recorded: %d rows", genSvc.usageRows)
	}

	if genSvc.recordedCost != 0.04 {
		t.Fatalf("cost not accumulated: %v", genSvc.recordedCost)
	}
}

func TestMediaGenerateImageFlagOff(t *testing.T) {
	t.Parallel()

	deps, _ := imageryTestDeps()
	genSvc := &stubImageGeneration{enabled: false, result: generationResult()}
	deps.ImageGeneration = genSvc

	handler := MediaGenerateImageHandler(deps)
	res, _ := handler(context.Background(), json.RawMessage(`{"prompt":"x","alt_text":"x"}`), userUUID())
	if res.Status != ToolCallStatusError {
		t.Fatal("disabled feature must error honestly")
	}

	if genSvc.dispatchCalls != 0 {
		t.Fatal("no dispatch may occur with the flag off")
	}
}

func TestMediaGenerateImageBudgetExceeded(t *testing.T) {
	t.Parallel()

	deps, _ := imageryTestDeps()
	genSvc := &stubImageGeneration{enabled: true, result: generationResult(), budgetErr: errors.New("exceeded")}
	deps.ImageGeneration = genSvc

	handler := MediaGenerateImageHandler(deps)
	res, _ := handler(context.Background(), json.RawMessage(`{"prompt":"x","alt_text":"x"}`), userUUID())
	if res.Status != ToolCallStatusError {
		t.Fatal("exhausted budget must error before dispatch")
	}

	if genSvc.dispatchCalls != 0 {
		t.Fatal("budget check must precede dispatch — no spend may occur")
	}
}

func TestMediaGenerateImageCountCap(t *testing.T) {
	t.Parallel()

	deps, _ := imageryTestDeps()
	genSvc := &stubImageGeneration{enabled: true, result: generationResult()}
	deps.ImageGeneration = genSvc

	handler := MediaGenerateImageHandler(deps)
	res, _ := handler(context.Background(), json.RawMessage(`{"prompt":"x","alt_text":"x","count":9}`), userUUID())
	if res.Status != ToolCallStatusError {
		t.Fatal("over-cap count must error")
	}

	if genSvc.dispatchCalls != 0 {
		t.Fatal("invalid count must not dispatch")
	}
}

// ---------------------------------------------------------------------------
// media.ingest_bytes
// ---------------------------------------------------------------------------

func TestMediaIngestBytesSuccess(t *testing.T) {
	t.Parallel()

	deps, svc := imageryTestDeps()
	handler := MediaIngestBytesHandler(deps)

	payload := base64.StdEncoding.EncodeToString([]byte{0x89, 0x50, 0x4e, 0x47, 1, 2, 3, 4})
	res, err := handler(context.Background(), json.RawMessage(`{"data_base64":"`+payload+`","filename":"capture.png","alt_text":"Host-captured portal screenshot"}`), userUUID())
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status == ToolCallStatusError {
		t.Fatalf("unexpected error result: %v", res)
	}

	if svc.storedBytesLen != 8 {
		t.Fatalf("byte ingestion mismatch: %d bytes stored", svc.storedBytesLen)
	}

	if svc.storedFilename != "capture.png" {
		t.Fatalf("filename not propagated: %s", svc.storedFilename)
	}
}

func TestMediaIngestBytesRejectsBadBase64(t *testing.T) {
	t.Parallel()

	deps, svc := imageryTestDeps()
	handler := MediaIngestBytesHandler(deps)

	res, _ := handler(context.Background(), json.RawMessage(`{"data_base64":"not!valid!base64!","filename":"x.png"}`), userUUID())
	if res.Status != ToolCallStatusError {
		t.Fatal("invalid base64 must error")
	}

	if svc.storedBytesLen != 0 {
		t.Fatal("invalid input must not reach storage")
	}
}

func TestMediaIngestBytesTypeRestricted(t *testing.T) {
	t.Parallel()

	deps, svc := imageryTestDeps()
	svc.storeBytesErr = ErrIngestTypeRestricted
	handler := MediaIngestBytesHandler(deps)

	payload := base64.StdEncoding.EncodeToString([]byte{1, 2, 3})
	res, _ := handler(context.Background(), json.RawMessage(`{"data_base64":"`+payload+`","filename":"evil.exe"}`), userUUID())
	if res.Status != ToolCallStatusError {
		t.Fatal("policy-rejected types must error")
	}

	text, _ := json.Marshal(res)
	if !strings.Contains(string(text), "media_type_restricted") {
		t.Fatalf("restriction must surface its dedicated code: %s", text)
	}
}

// ---------------------------------------------------------------------------
// serve_url in the shared media serializer
// ---------------------------------------------------------------------------

func TestMediaRowToMapIncludesServeURL(t *testing.T) {
	t.Parallel()

	deps, svc := imageryTestDeps()
	_ = svc

	row := gen.Medium{
		ID:            pgtype.UUID{Bytes: [16]byte{1}, Valid: true},
		MimeType:      "image/png",
		StorageBucket: "media",
		StoragePath:   "x/y.png",
	}

	out := mediaRowToMap(deps, &row)
	if out["serve_url"] != "/media/serve/media/x/y.png" {
		t.Fatalf("serve_url missing or wrong: %v", out["serve_url"])
	}

	// The display-time imgproxy URL remains — both fields coexist.
	if out["url"] == nil || out["url"] == "" {
		t.Fatal("display url must remain present")
	}
}
