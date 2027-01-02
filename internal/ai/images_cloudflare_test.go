package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// tinyPNG is a minimal valid PNG header carrying 1024×1024 dimensions —
// enough for the sniffer to read width/height truthfully.
func tinyPNG(width, height int) []byte {
	raw := make([]byte, 33)
	copy(raw[0:8], []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A})
	raw[11] = 13 // IHDR chunk data length — the decoder reads it before the type
	copy(raw[12:16], []byte("IHDR"))
	raw[16] = byte(width >> 24)
	raw[17] = byte(width >> 16)
	raw[18] = byte(width >> 8)
	raw[19] = byte(width)
	raw[20] = byte(height >> 24)
	raw[21] = byte(height >> 16)
	raw[22] = byte(height >> 8)
	raw[23] = byte(height)
	raw[24] = 8 // bit depth — DecodeConfig validates the IHDR trailer
	raw[25] = 2 // color type: truecolor RGB

	// image/png verifies chunk CRCs — the fixture must carry the real
	// CRC32 over type+data (bytes 12–28) or decoding fails before the
	// dimensions are ever read.
	crc := crc32.ChecksumIEEE(raw[12:29])
	raw[29] = byte(crc >> 24)
	raw[30] = byte(crc >> 16)
	raw[31] = byte(crc >> 8)
	raw[32] = byte(crc)

	return raw
}

func cfEnvelope(t *testing.T, w http.ResponseWriter, imageBytes []byte) {
	t.Helper()

	payload := map[string]any{
		"result":  map[string]any{"image": base64.StdEncoding.EncodeToString(imageBytes)},
		"success": true,
		"errors":  []any{},
	}

	w.Header().Set("Content-Type", "application/json")

	if err := json.NewEncoder(w).Encode(payload); err != nil {
		t.Fatalf("encode envelope: %v", err)
	}
}

func TestCloudflareImagesMultipartShapeForFlux2(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/ai/run/@cf/black-forest-labs/flux-2-klein-4b") {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}

		ct := r.Header.Get("Content-Type")
		if !strings.HasPrefix(ct, "multipart/form-data") {
			t.Fatalf("FLUX.2 family must use multipart transport, got %q", ct)
		}

		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("parse multipart: %v", err)
		}

		if got := r.FormValue("prompt"); got != "a lighthouse at dawn" {
			t.Errorf("prompt = %q", got)
		}

		if got := r.FormValue("width"); got != "1024" {
			t.Errorf("width = %q, want 1024", got)
		}

		if got := r.FormValue("height"); got != "1024" {
			t.Errorf("height = %q, want 1024", got)
		}

		// medium quality on klein maps to 8 steps.
		if got := r.FormValue("steps"); got != "8" {
			t.Errorf("steps = %q, want 8 for klein medium", got)
		}

		if r.Header.Get("Authorization") != "Bearer cf-test-token" {
			t.Errorf("authorization header missing or wrong")
		}

		cfEnvelope(t, w, tinyPNG(1024, 1024))
	}))
	defer server.Close()

	p := NewCloudflareImagesProvider("cf", "cf-test-token", server.URL, "@cf/black-forest-labs/flux-2-klein-4b")

	result, err := p.GenerateImage(context.Background(), ImageGenerationRequest{
		Prompt:  "a lighthouse at dawn",
		Size:    "1024x1024",
		Quality: "medium",
		Count:   1,
	})
	if err != nil {
		t.Fatalf("GenerateImage: %v", err)
	}

	if len(result.Images) != 1 {
		t.Fatalf("expected 1 image, got %d", len(result.Images))
	}

	img := result.Images[0]
	if img.Width != 1024 || img.Height != 1024 {
		t.Errorf("sniffed dimensions = %dx%d, want 1024x1024", img.Width, img.Height)
	}

	if img.MIMEType != imageMIMETypePNG {
		t.Errorf("mime = %q, want png", img.MIMEType)
	}

	if result.Model != "@cf/black-forest-labs/flux-2-klein-4b" {
		t.Errorf("model = %q", result.Model)
	}
}

func TestCloudflareImagesJSONShapeForSchnell(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ct := r.Header.Get("Content-Type")
		if ct != "application/json" {
			t.Fatalf("schnell must use JSON transport, got %q", ct)
		}

		body, _ := io.ReadAll(r.Body)

		var req map[string]any
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("invalid json body: %v", err)
		}

		if req["prompt"] != "flat illustration of a train" {
			t.Errorf("prompt = %v", req["prompt"])
		}

		// high quality on schnell maps to 8 steps.
		if req["steps"] != float64(8) {
			t.Errorf("steps = %v, want 8 for schnell high", req["steps"])
		}

		// The closed schema carries no dimensions.
		if _, present := req["width"]; present {
			t.Error("width must not be sent to schnell — schema is closed")
		}

		cfEnvelope(t, w, tinyPNG(1024, 1024))
	}))
	defer server.Close()

	p := NewCloudflareImagesProvider("cf", "cf-test-token", server.URL, "@cf/black-forest-labs/flux-1-schnell")

	_, err := p.GenerateImage(context.Background(), ImageGenerationRequest{
		Prompt:  "flat illustration of a train",
		Size:    "1024x1024",
		Quality: "high",
		Count:   1,
	})
	if err != nil {
		t.Fatalf("GenerateImage: %v", err)
	}
}

func TestCloudflareImagesSchnellRejectsNonNativeSize(t *testing.T) {
	t.Parallel()

	p := NewCloudflareImagesProvider("cf", "cf-test-token", "https://unused.invalid", "@cf/black-forest-labs/flux-1-schnell")

	_, err := p.GenerateImage(context.Background(), ImageGenerationRequest{
		Prompt: "x",
		Size:   "1536x1024",
		Count:  1,
	})
	if err == nil {
		t.Fatal("expected an honest rejection of non-native schnell size")
	}

	if !strings.Contains(err.Error(), "1024x1024") {
		t.Fatalf("error should direct the caller to the fixed size: %v", err)
	}
}

func TestCloudflareImagesCountLoopsGenerations(t *testing.T) {
	t.Parallel()

	calls := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		cfEnvelope(t, w, tinyPNG(1024, 1024))
	}))
	defer server.Close()

	p := NewCloudflareImagesProvider("cf", "cf-test-token", server.URL, "@cf/black-forest-labs/flux-2-klein-4b")

	result, err := p.GenerateImage(context.Background(), ImageGenerationRequest{
		Prompt: "x",
		Count:  3,
	})
	if err != nil {
		t.Fatalf("GenerateImage: %v", err)
	}

	if calls != 3 {
		t.Fatalf("count 3 must produce 3 vendor calls, got %d", calls)
	}

	if len(result.Images) != 3 {
		t.Fatalf("expected 3 images, got %d", len(result.Images))
	}
}

func TestCloudflareImagesHTTPErrorClassification(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"success":false,"errors":[{"message":"prompt rejected"}]}`))
	}))
	defer server.Close()

	p := NewCloudflareImagesProvider("cf", "cf-test-token", server.URL, "@cf/black-forest-labs/flux-2-dev")

	_, err := p.GenerateImage(context.Background(), ImageGenerationRequest{Prompt: "x", Count: 1})
	if err == nil {
		t.Fatal("expected the 400 to surface")
	}

	// The dispatcher's no-fallback-on-refusal rule keys off this exact
	// classification — a 400 must read as a client error.
	if !isImageClientError(err) {
		t.Fatalf("400-class rejection must classify as client error: %v", err)
	}
}

func TestCloudflareImagesVendorFailureEnvelope(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload := map[string]any{
			"result":  map[string]any{"image": ""},
			"success": false,
			"errors":  []map[string]any{{"message": "neural net unavailable"}},
		}

		_ = json.NewEncoder(w).Encode(payload)
	}))
	defer server.Close()

	p := NewCloudflareImagesProvider("cf", "cf-test-token", server.URL, "@cf/black-forest-labs/flux-2-klein-4b")

	_, err := p.GenerateImage(context.Background(), ImageGenerationRequest{Prompt: "x", Count: 1})
	if err == nil {
		t.Fatal("expected the vendor failure to surface")
	}

	if !strings.Contains(err.Error(), "neural net unavailable") {
		t.Fatalf("vendor message should surface honestly: %v", err)
	}
}

func TestCloudflareImagesMissingConfiguration(t *testing.T) {
	t.Parallel()

	noKey := NewCloudflareImagesProvider("cf", "", "https://example.invalid", "")
	if _, err := noKey.GenerateImage(context.Background(), ImageGenerationRequest{Prompt: "x"}); err == nil {
		t.Fatal("missing api key must error honestly")
	}

	noBase := NewCloudflareImagesProvider("cf", "token", "", "")
	if _, err := noBase.GenerateImage(context.Background(), ImageGenerationRequest{Prompt: "x"}); err == nil {
		t.Fatal("missing base_url must error honestly")
	} else if !strings.Contains(err.Error(), "accounts/{account_id}") {
		t.Fatalf("error should teach the account-scoped shape: %v", err)
	}
}

func TestCloudflareImagesSizeValidation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		size    string
		wantErr bool
	}{
		{"1024x1024", false},
		{"1536x1024", false},
		{"256x256", false},
		{"1920x1920", false},
		{"255x255", true},   // below vendor floor
		{"1921x1024", true}, // above vendor ceiling
		{"1024", true},      // malformed
		{"auto", true},      // openai-ism — meaningless here
		{"AxB", true},
	}

	for _, tc := range cases {
		_, _, err := cfParseSize("@cf/black-forest-labs/flux-2-dev", tc.size)
		if tc.wantErr && err == nil {
			t.Errorf("size %q should be rejected", tc.size)
		}

		if !tc.wantErr && err != nil {
			t.Errorf("size %q should be accepted: %v", tc.size, err)
		}
	}
}

func TestCloudflareImagesQualityValidation(t *testing.T) {
	t.Parallel()

	for _, q := range []string{"", "low", "medium", "high"} {
		if err := cfValidateQuality(q); err != nil {
			t.Errorf("quality %q should be accepted: %v", q, err)
		}
	}

	if err := cfValidateQuality("ultra"); err == nil {
		t.Error("unknown quality tier must be rejected honestly")
	}
}

func TestCloudflareImagesStepsMapping(t *testing.T) {
	t.Parallel()

	cases := []struct {
		model   string
		quality string
		want    int
	}{
		{"@cf/black-forest-labs/flux-1-schnell", "", 0},
		{"@cf/black-forest-labs/flux-1-schnell", "low", 4},
		{"@cf/black-forest-labs/flux-1-schnell", "high", 8},
		{"@cf/black-forest-labs/flux-2-dev", "low", 16},
		{"@cf/black-forest-labs/flux-2-dev", "medium", 28},
		{"@cf/black-forest-labs/flux-2-dev", "high", 40},
		{"@cf/black-forest-labs/flux-2-klein-4b", "low", 4},
		{"@cf/black-forest-labs/flux-2-klein-4b", "medium", 8},
		{"@cf/black-forest-labs/flux-2-klein-9b", "high", 12},
		{"@cf/leonardo/lucid-origin", "medium", 8}, // undocumented family: conservative default
		{"@cf/anything-future", "high", 12},
	}

	for _, tc := range cases {
		if got := cfStepsForQuality(tc.model, tc.quality); got != tc.want {
			t.Errorf("steps(%s, %s) = %d, want %d", tc.model, tc.quality, got, tc.want)
		}
	}
}

func TestCloudflareImagesEmptyQualityOmitsSteps(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("parse multipart: %v", err)
		}

		if got := r.FormValue("steps"); got != "" {
			t.Errorf("empty quality must omit steps (vendor default), got %q", got)
		}

		cfEnvelope(t, w, tinyPNG(1024, 1024))
	}))
	defer server.Close()

	p := NewCloudflareImagesProvider("cf", "cf-test-token", server.URL, "@cf/black-forest-labs/flux-2-klein-4b")

	if _, err := p.GenerateImage(context.Background(), ImageGenerationRequest{Prompt: "x", Count: 1}); err != nil {
		t.Fatalf("GenerateImage: %v", err)
	}
}

func TestSniffImageDimensionsFormats(t *testing.T) {
	t.Parallel()

	// PNG round trip.
	w, h, mime := sniffImageDimensions(tinyPNG(1536, 1024))
	if w != 1536 || h != 1024 || mime != imageMIMETypePNG {
		t.Errorf("png sniff = %dx%d %q", w, h, mime)
	}

	// WebP magic — no stdlib decoder, dimensions honestly unknown.
	webp := make([]byte, 16)
	copy(webp[0:4], "RIFF")
	copy(webp[8:12], "WEBP")

	_, _, mime = sniffImageDimensions(webp)
	if mime != "image/webp" {
		t.Errorf("webp sniff = %q", mime)
	}
}

func TestCloudflareImagesInertForTextDispatch(t *testing.T) {
	t.Parallel()

	p := NewCloudflareImagesProvider("cf", "token", "https://example.invalid", "")

	if p.SupportsGenerativeDispatch() {
		t.Error("image-only provider must never serve generative dispatch")
	}

	if _, err := p.Send(context.Background(), Request{}); err == nil {
		t.Error("Send must be an honest incapability")
	}

	if _, err := p.ChatWithTools(context.Background(), ChatWithToolsRequest{}); err == nil {
		t.Error("ChatWithTools must be unsupported")
	}
}

func TestCloudflareImagesValidateProviderConfig(t *testing.T) {
	t.Parallel()

	cfg := ProviderConfig{
		Name:         "cf",
		ProviderType: CloudflareImagesProviderType,
		Categories:   []string{"image_generation"},
		BaseURL:      "",
	}

	if err := ValidateProviderConfig(cfg, "token"); err == nil {
		t.Fatal("base_url-less cloudflare row must fail validation — no default exists")
	} else if !strings.Contains(err.Error(), "accounts/{account_id}") {
		t.Fatalf("validation error should teach the shape: %v", err)
	}

	cfg.BaseURL = "https://api.cloudflare.com/client/v4/accounts/abc123"
	if err := ValidateProviderConfig(cfg, "token"); err != nil {
		t.Fatalf("complete row should validate: %v", err)
	}

	// The image-only category restriction applies to the new type too.
	cfg.Categories = []string{"image_generation", "content_generation"}
	if err := ValidateProviderConfig(cfg, "token"); err == nil {
		t.Fatal("non-image categories must be rejected for cloudflare-images")
	}
}

// Example shapes pinned against documentation drift — the account-scoped
// endpoint and model id format are the two strings operators transcribe.
func TestCloudflareImagesEndpointShape(t *testing.T) {
	t.Parallel()

	var gotPath string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		cfEnvelope(t, w, tinyPNG(1024, 1024))
	}))
	defer server.Close()

	p := NewCloudflareImagesProvider("cf", "token", server.URL, "")

	if _, err := p.GenerateImage(context.Background(), ImageGenerationRequest{Prompt: "x", Count: 1}); err != nil {
		t.Fatalf("GenerateImage: %v", err)
	}

	want := "/ai/run/@cf/black-forest-labs/flux-2-klein-4b"
	if gotPath != want {
		t.Fatalf("default model endpoint = %q, want suffix %q", gotPath, want)
	}

	fmt.Println("endpoint verified:", gotPath)
}
