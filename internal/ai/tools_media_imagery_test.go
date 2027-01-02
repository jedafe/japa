package ai

// tools_media_imagery_test.go — unit tests for the content-imagery media
// tools (spec 2026-12-31-content-imagery §10): capture_screenshot,
// generate_image, ingest_bytes.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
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
	lastUsageMeta json.RawMessage
}

func (s *stubImageGeneration) DispatchImage(_ context.Context, req ImageGenerationRequest) (ImageGenerationResult, error) {
	s.dispatchCalls++
	s.lastRequest = req

	if s.dispatchErr != nil {
		return ImageGenerationResult{}, s.dispatchErr
	}

	return s.result, nil
}

func (s *stubImageGeneration) ImageGenerationEnabled(_ context.Context) bool {
	return s.enabled
}

func (s *stubImageGeneration) EstimateImageCost(_ context.Context, _, _, _, _ string, count int) float64 {
	return s.costPerImage * float64(count)
}

func (s *stubImageGeneration) RecordImageUsage(_ context.Context, _ pgtype.UUID, _, _, _ string, _ float64, meta json.RawMessage) {
	s.usageRows++
	s.lastUsageMeta = meta
}

func (s *stubImageGeneration) CheckImageCostBudget(_ context.Context, _ pgtype.UUID) error {
	return s.budgetErr
}

func (s *stubImageGeneration) RecordImageCost(_ context.Context, _ pgtype.UUID, costUSD float64) {
	s.recordedCost = costUSD
}

func imageryTestDeps() (*ToolDeps, *stubMediaService) {
	svc := &stubMediaService{
		media: gen.Medium{
			ID:            pgtype.UUID{Bytes: [16]byte{1, 2, 3}, Valid: true},
			MimeType:      imageMIMETypePNG,
			StorageBucket: "media",
			StoragePath:   "x/y.png",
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
			{PNGBytes: []byte{0x89, 0x50, 0x4e, 0x47, 1, 2, 3}, MIMEType: imageMIMETypePNG, Width: 1024, Height: 1024},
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
		MimeType:      imageMIMETypePNG,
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

func TestMediaGenerateImageMetersBeforeIngestionFailure(t *testing.T) {
	t.Parallel()

	// Generation succeeds, ingestion fails — the spend already happened
	// and MUST be metered even though the caller receives an error (spec
	// §6.2 amendment: the billable unit is generation, never ingestion).
	deps, svc := imageryTestDeps()
	genSvc := &stubImageGeneration{enabled: true, result: generationResult(), costPerImage: 0.04}
	deps.ImageGeneration = genSvc
	svc.storeBytesErr = errors.New("storage backend offline")

	handler := MediaGenerateImageHandler(deps)

	res, err := handler(context.Background(), json.RawMessage(`{"prompt":"a moving box","alt_text":"a box"}`), userUUID())
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status != ToolCallStatusError {
		t.Fatal("expected error result on ingestion failure")
	}

	// The idempotency key must stay CACHED: metering already wrote usage
	// rows before ingestion began, so the call is never mutation-free —
	// releasing the key would let a same-key retry regenerate and
	// double-bill the caller (§103 step 4).
	if res.ReleaseOperationKey {
		t.Fatal("post-metering ingestion failure must never release the idempotency key — double-spend retry")
	}

	if genSvc.usageRows != 1 {
		t.Fatalf("usage must be recorded despite ingestion failure: %d rows", genSvc.usageRows)
	}

	if genSvc.recordedCost != 0.04 {
		t.Fatalf("cost must accumulate despite ingestion failure: %v", genSvc.recordedCost)
	}
}

func TestMediaGenerateImagePartialIngestionSurfacesIDs(t *testing.T) {
	t.Parallel()

	// Two images generated; the first ingests, the second fails. The
	// caller paid for BOTH — the error must carry the ingested ID so the
	// asset is never orphaned silently.
	deps, svc := imageryTestDeps()
	twoImages := generationResult()
	twoImages.Images = append(twoImages.Images, twoImages.Images[0])
	genSvc := &stubImageGeneration{enabled: true, result: twoImages, costPerImage: 0.04}
	deps.ImageGeneration = genSvc
	svc.storeBytesErr = errors.New("storage backend offline")
	svc.storeBytesSucceedFirst = 1

	handler := MediaGenerateImageHandler(deps)

	res, err := handler(context.Background(), json.RawMessage(`{"prompt":"a moving box","alt_text":"a box","count":2}`), userUUID())
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status != ToolCallStatusError {
		t.Fatal("expected error result")
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(res.Content), &payload); err != nil {
		t.Fatalf("error payload unparseable: %v", err)
	}

	ids, ok := payload["ingested_media_ids"].([]any)
	if !ok || len(ids) != 1 {
		t.Fatalf("ingested IDs must surface in the error payload: %v", payload)
	}

	if res.ReleaseOperationKey {
		t.Fatal("partial-write failure must stay cached against duplication")
	}
}

func TestMediaGenerateImageMetersGeneratedCount(t *testing.T) {
	t.Parallel()

	// Multi-image generation meters len(result.Images) — the billable
	// count — regardless of what ingestion does with them afterward.
	deps, _ := imageryTestDeps()
	twoImages := generationResult()
	twoImages.Images = append(twoImages.Images, twoImages.Images[0])
	genSvc := &stubImageGeneration{enabled: true, result: twoImages, costPerImage: 0.04}
	deps.ImageGeneration = genSvc

	handler := MediaGenerateImageHandler(deps)

	res, err := handler(context.Background(), json.RawMessage(`{"prompt":"a moving box","alt_text":"a box","count":2}`), userUUID())
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status == ToolCallStatusError {
		t.Fatalf("unexpected error: %v", res)
	}

	// costPerImage 0.04 × count in the estimate call — the stub computes
	// per-count cost, so 2 images must accumulate 0.08.
	if genSvc.recordedCost < 0.079 || genSvc.recordedCost > 0.081 {
		t.Fatalf("expected metering for 2 generated images (0.08), got %v", genSvc.recordedCost)
	}
}

func TestMediaIngestBytesRejectsOversizePreDecode(t *testing.T) {
	t.Parallel()

	deps, _ := imageryTestDeps()
	handler := MediaIngestBytesHandler(deps)

	// The stub cap is 10 MiB — a base64 string implying ~12 MiB decoded
	// must be rejected BEFORE decode with the honest payload_too_large.
	oversizeLen := (12*1024*1024)/3*4 + 4
	payload := map[string]any{
		"data_base64": strings.Repeat("A", oversizeLen),
		"filename":    "big.png",
	}
	raw, _ := json.Marshal(payload)

	res, err := handler(context.Background(), json.RawMessage(raw), userUUID())
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status != ToolCallStatusError {
		t.Fatal("expected rejection for oversize payload")
	}

	if !strings.Contains(fmt.Sprint(res), "payload_too_large") {
		t.Fatalf("expected payload_too_large, got: %v", res)
	}
}

func TestMediaRowToMapIncludesProvenance(t *testing.T) {
	t.Parallel()

	deps, svc := imageryTestDeps()
	svc.media.Provenance = json.RawMessage(`{"kind":"screenshot","captured_url":"https://canada.ca/x"}`)

	row, err := svc.GetMediaWriter(context.Background(), pgtype.UUID{})
	if err != nil {
		t.Fatalf("stub read: %v", err)
	}

	out := mediaRowToMap(deps, &row)

	prov, ok := out["provenance"].(map[string]any)
	if !ok {
		t.Fatalf("provenance missing from read response: %v", out)
	}

	if prov["kind"] != "screenshot" {
		t.Fatalf("provenance kind wrong: %v", prov)
	}
}

func TestMediaRowToMapOmitsEmptyProvenance(t *testing.T) {
	t.Parallel()

	deps, svc := imageryTestDeps()
	svc.media.Provenance = json.RawMessage(`{}`)

	row, _ := svc.GetMediaWriter(context.Background(), pgtype.UUID{})
	out := mediaRowToMap(deps, &row)

	if _, present := out["provenance"]; present {
		t.Fatal("empty provenance must be omitted, not emitted as noise")
	}
}

func TestIsImageClientErrorClassification(t *testing.T) {
	t.Parallel()

	cases := []struct {
		status   int
		clientEr bool
	}{
		{400, true},  // content policy / moderation / invalid request
		{422, true},  // unprocessable request
		{401, false}, // provider auth — fallback candidate
		{403, false}, // provider authz — fallback candidate
		{429, false}, // quota/rate — fallback candidate
		{500, false}, // service failure — fallback candidate
	}

	for _, tc := range cases {
		err := &HTTPStatusError{Status: tc.status}
		if got := isImageClientError(err); got != tc.clientEr {
			t.Errorf("status %d: isImageClientError = %v, want %v", tc.status, got, tc.clientEr)
		}
	}

	if isImageClientError(errors.New("network unreachable")) {
		t.Error("plain network errors are not client errors — they fall back")
	}
}

func TestScreenshotCaptureErrorResultTaxonomy(t *testing.T) {
	t.Parallel()

	// Every distinct capture outcome maps to its own machine code — the
	// caller's recovery action differs per class (spec §7: unreachable,
	// walled, and unconfigured outcomes are honest, distinct errors).
	cases := []struct {
		err      error
		wantCode string
	}{
		{ErrScreenshotCaptureUnavailable, "screenshot_capture_unavailable"},
		{ErrScreenshotTargetUnreachable, "screenshot_target_unreachable"},
		{ErrScreenshotTargetWalled, "screenshot_target_walled"},
		{fmt.Errorf("wrap: %w", ErrScreenshotTargetUnreachable), "screenshot_target_unreachable"},
		{errors.New("service exploded"), "screenshot_capture_failed"},
	}

	for _, tc := range cases {
		res := screenshotCaptureErrorResult(tc.err)

		var payload map[string]any
		if err := json.Unmarshal([]byte(res.Content), &payload); err != nil {
			t.Fatalf("unparseable error content: %v", err)
		}

		if payload["code"] != tc.wantCode {
			t.Errorf("err %v: code = %v, want %v", tc.err, payload["code"], tc.wantCode)
		}

		// Capture failures are always write-free — the insert never
		// committed — so the key releases for corrected retries.
		if !res.ReleaseOperationKey {
			t.Errorf("err %v: capture failures must release the operation key", tc.err)
		}
	}
}

func TestMediaIngestBytesReportsScanStateHonestly(t *testing.T) {
	t.Parallel()

	// scan_enqueued is reportage (spec §10): when the scan pipeline did
	// not accept the task, the response says false — never boilerplate.
	deps, svc := imageryTestDeps()
	svc.scanEnqueued = false
	svc.scanStateSet = true

	handler := MediaIngestBytesHandler(deps)

	payload := map[string]any{
		"data_base64": "iVBORw0KGgo=",
		"filename":    "capture.png",
	}
	raw, _ := json.Marshal(payload)

	res, err := handler(context.Background(), json.RawMessage(raw), userUUID())
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status == ToolCallStatusError {
		t.Fatalf("unexpected error: %v", res)
	}

	var out map[string]any
	if err := json.Unmarshal([]byte(res.Content), &out); err != nil {
		t.Fatalf("unparseable response: %v", err)
	}

	if out["scan_enqueued"] != false {
		t.Fatalf("scan_enqueued must report the real outcome: %v", out["scan_enqueued"])
	}
}

func TestMediaCaptureScreenshotRejectsDegenerateTimeout(t *testing.T) {
	t.Parallel()

	// Sub-minimum budgets are input errors at the tool boundary (spec
	// §5.1) — the render service cannot fit a navigation plus one
	// rasterization under ~2s, so the failure must surface here, not
	// after a doomed round trip.
	deps, svc := imageryTestDeps()
	handler := MediaCaptureScreenshotHandler(deps)

	raw, _ := json.Marshal(mediaCaptureScreenshotArgs{
		URL:       "https://example.com/page",
		AltText:   "Portal screenshot",
		TimeoutMs: 1500,
	})

	res, err := handler(context.Background(), json.RawMessage(raw), userUUID())
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status != ToolCallStatusError {
		t.Fatalf("degenerate budget must be an input error, got: %v", res.Content)
	}

	if !strings.Contains(res.Content, "timeout_ms below 2000") {
		t.Fatalf("expected the budget-floor validation message, got: %v", res.Content)
	}

	if svc.capturedURL != "" {
		t.Fatal("degenerate budget must never reach the capture adapter")
	}
}

func TestMediaCaptureScreenshotReportsScanState(t *testing.T) {
	t.Parallel()

	// scan_enqueued is reportage (spec §10) in every ingestion response —
	// the capture path must surface the acceptance outcome, and the field
	// must be present in success responses, not just failure variants.
	deps, svc := imageryTestDeps()
	svc.scanEnqueued = true
	svc.scanStateSet = true

	handler := MediaCaptureScreenshotHandler(deps)

	raw, _ := json.Marshal(mediaCaptureScreenshotArgs{
		URL:     "https://example.com/page",
		AltText: "Portal screenshot",
	})

	res, err := handler(context.Background(), json.RawMessage(raw), userUUID())
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status != ToolCallStatusSuccess {
		t.Fatalf("unexpected failure: %v", res.Content)
	}

	var out map[string]any
	if err := json.Unmarshal([]byte(res.Content), &out); err != nil {
		t.Fatalf("unparseable response: %v", err)
	}

	got, present := out["scan_enqueued"]
	if !present {
		t.Fatal("scan_enqueued missing from the success response")
	}

	if got != true {
		t.Fatalf("scan_enqueued must reflect the acceptance outcome: %v", got)
	}
}

func TestScreenshotCaptureErrorResultIngestionFailureStaysCached(t *testing.T) {
	t.Parallel()

	// Ingestion can be a partial write — a media row may exist unconfirmed
	// — so ingestion failures must never release the idempotency key: a
	// same-key retry would duplicate the asset (§103 step 4). Capture-phase
	// failures stay write-free because nothing was written.
	ingestErr := fmt.Errorf("%w: %w", ErrScreenshotIngestion, errors.New("insert media row: connection reset"))

	res := screenshotCaptureErrorResult(ingestErr)
	if res.ReleaseOperationKey {
		t.Fatal("ingestion failure must not release the idempotency key")
	}

	if !strings.Contains(res.Content, "ingest_failed") {
		t.Fatalf("expected ingest_failed classification, got %v", res.Content)
	}

	captureErr := errors.New("screenshot: service status 500")

	res2 := screenshotCaptureErrorResult(captureErr)
	if !res2.ReleaseOperationKey {
		t.Fatal("capture-phase failure is mutation-free — the key must release for retry")
	}
}

func TestMediaGenerateImageRejectsUnknownStyle(t *testing.T) {
	t.Parallel()

	deps, _ := imageryTestDeps()
	genSvc := &stubImageGeneration{enabled: true, result: generationResult(), costPerImage: 0.04}
	deps.ImageGeneration = genSvc

	handler := MediaGenerateImageHandler(deps)

	res, err := handler(context.Background(), json.RawMessage(`{"prompt":"a harbor","alt_text":"A harbor","style":"cinematic"}`), userUUID())
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status != ToolCallStatusError {
		t.Fatalf("expected error result, got: %v", res.Status)
	}

	if !strings.Contains(res.Content, "invalid_arguments") || !strings.Contains(res.Content, "illustrative") {
		t.Fatalf("error should name the valid style set: %s", res.Content)
	}

	// The rejection is pre-dispatch — no spend, no generation.
	if genSvc.dispatchCalls != 0 {
		t.Fatalf("invalid style must never reach dispatch, got %d calls", genSvc.dispatchCalls)
	}
}

func TestMediaGenerateImagePhotographicStyle(t *testing.T) {
	t.Parallel()

	deps, svc := imageryTestDeps()
	genSvc := &stubImageGeneration{enabled: true, result: generationResult(), costPerImage: 0.04}
	deps.ImageGeneration = genSvc

	handler := MediaGenerateImageHandler(deps)

	res, err := handler(context.Background(), json.RawMessage(`{"prompt":"a hillside coastal city at golden hour","alt_text":"Photograph-style hillside coastal city","style":"photographic"}`), userUUID())
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status == ToolCallStatusError {
		t.Fatalf("unexpected error result: %v", res)
	}

	// The photographic wrapper, not the illustrative one.
	if !strings.Contains(genSvc.lastRequest.Prompt, "Photorealistic documentary editorial photography") {
		t.Fatalf("photographic wrapper not applied: %s", genSvc.lastRequest.Prompt)
	}

	if strings.Contains(genSvc.lastRequest.Prompt, "Flat or painterly") {
		t.Fatal("photographic dispatch must not carry the illustrative directive")
	}

	// Provenance records the selected style (spec §4 amendment).
	var prov map[string]any
	if err := json.Unmarshal(svc.storedProvenance, &prov); err != nil {
		t.Fatalf("provenance unparseable: %v", err)
	}

	if prov["style"] != "photographic" {
		t.Fatalf("provenance missing style: %v", prov)
	}

	// Metering meta carries the generation parameters including style.
	if !strings.Contains(string(genSvc.lastUsageMeta), `"style":"photographic"`) {
		t.Fatalf("usage meta missing style: %s", genSvc.lastUsageMeta)
	}
}

func TestMediaGenerateImageDefaultStyleIsIllustrative(t *testing.T) {
	t.Parallel()

	deps, svc := imageryTestDeps()
	genSvc := &stubImageGeneration{enabled: true, result: generationResult(), costPerImage: 0.04}
	deps.ImageGeneration = genSvc

	handler := MediaGenerateImageHandler(deps)

	res, err := handler(context.Background(), json.RawMessage(`{"prompt":"a compass on a map","alt_text":"Illustration of a compass"}`), userUUID())
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status == ToolCallStatusError {
		t.Fatalf("unexpected error result: %v", res)
	}

	if !strings.Contains(genSvc.lastRequest.Prompt, "Flat or painterly") {
		t.Fatalf("default style should render the illustrative wrapper: %s", genSvc.lastRequest.Prompt)
	}

	var prov map[string]any
	if err := json.Unmarshal(svc.storedProvenance, &prov); err != nil {
		t.Fatalf("provenance unparseable: %v", err)
	}

	if prov["style"] != "illustrative" {
		t.Fatalf("default provenance style should be illustrative: %v", prov)
	}
}
