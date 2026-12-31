package media

// Provenance viewport semantics (spec 2026-12-31 §4 amendment): the
// viewport records the REQUESTED capture viewport, never the captured
// image dimensions — full-page captures deliberately differ.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/valkey-io/valkey-go"
	"github.com/valkey-io/valkey-go/valkeycompat"
)

const (
	screenshotTestServiceURLKey = "media.screenshot.service_url"
	screenshotTestTargetURL     = "https://example.com/x"
)

func TestScreenshotProvenanceViewportIsRequestedNotImageDims(t *testing.T) {
	t.Parallel()

	capture := ScreenshotCapture{
		CapturedURL: "https://canada.ca/x",
		FinalURL:    "https://canada.ca/x",
		CapturedAt:  time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
		Width:       1440,
		Height:      8000, // full-page capture — image dims must NOT leak into viewport
	}

	raw := screenshotProvenance(capture, ScreenshotCaptureRequest{
		URL:      "https://canada.ca/x",
		FullPage: true,
	})

	var prov map[string]any
	if err := json.Unmarshal(raw, &prov); err != nil {
		t.Fatalf("provenance unparseable: %v", err)
	}

	if prov["viewport"] != "1440x900" {
		t.Fatalf("viewport must be the requested/default dims, got %v", prov["viewport"])
	}

	if prov["full_page"] != true {
		t.Fatal("full_page not recorded")
	}
}

func TestScreenshotProvenanceViewportHonorsRequestedDims(t *testing.T) {
	t.Parallel()

	raw := screenshotProvenance(ScreenshotCapture{CapturedURL: "https://x.co", FinalURL: "https://x.co", CapturedAt: time.Now().UTC()}, ScreenshotCaptureRequest{
		URL:            "https://x.co",
		ViewportWidth:  1280,
		ViewportHeight: 720,
	})

	var prov map[string]any

	_ = json.Unmarshal(raw, &prov)

	if prov["viewport"] != "1280x720" {
		t.Fatalf("requested viewport not recorded: %v", prov["viewport"])
	}
}

// Circuit accounting (spec 2026-12-31 §5.2 amendment): target-side
// failures (422) must never feed the shared render circuit — a dead
// domain says nothing about service health — while genuine 5xx service
// failures feed it exactly as the intel fetcher's contract specifies.

func TestScreenshotTargetFailureDoesNotFeedCircuit(t *testing.T) {
	t.Parallel()

	vk := startMediaTestValkey(t)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":"net::ERR_CONNECTION_REFUSED"}`))
	}))
	t.Cleanup(upstream.Close)

	svc := &Service{
		vk:       vk,
		settings: fakeSettings{screenshotTestServiceURLKey: upstream.URL},
	}

	for range renderCircuitThreshold + 2 {
		_, err := svc.CaptureScreenshot(context.Background(), ScreenshotCaptureRequest{URL: screenshotTestTargetURL})
		if !errors.Is(err, ErrScreenshotTargetUnreachable) {
			t.Fatalf("expected target-unreachable sentinel, got %v", err)
		}
	}

	// After MORE repetitions than the breaker threshold, the circuit must
	// still be closed — none of those failures were service failures.
	if svc.screenshotCircuitOpen(context.Background()) {
		t.Fatal("target failures fed the shared circuit")
	}

	exists, _ := vk.Exists(context.Background(), renderCircuitFailures).Result()
	if exists != 0 {
		t.Fatalf("failure counter incremented by target failures: %d keys", exists)
	}
}

func TestScreenshotServiceFailureFeedsCircuit(t *testing.T) {
	t.Parallel()

	vk := startMediaTestValkey(t)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(upstream.Close)

	svc := &Service{
		vk:       vk,
		settings: fakeSettings{screenshotTestServiceURLKey: upstream.URL},
	}

	for range renderCircuitThreshold {
		_, _ = svc.CaptureScreenshot(context.Background(), ScreenshotCaptureRequest{URL: screenshotTestTargetURL})
	}

	if !svc.screenshotCircuitOpen(context.Background()) {
		t.Fatal("service failures did not open the shared circuit")
	}

	// With the circuit open, further captures short-circuit BEFORE hitting
	// the upstream — the error must be the unavailability sentinel.
	_, err := svc.CaptureScreenshot(context.Background(), ScreenshotCaptureRequest{URL: screenshotTestTargetURL})
	if !errors.Is(err, ErrScreenshotUnavailable) {
		t.Fatalf("expected circuit-open sentinel, got %v", err)
	}
}

// startMediaTestValkey spins up in-memory Valkey for circuit tests —
// same harness pattern as internal/intelligence/fetcher.
func startMediaTestValkey(t *testing.T) valkeycompat.Cmdable {
	t.Helper()

	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}

	t.Cleanup(mr.Close)

	client, err := valkey.NewClient(valkey.ClientOption{
		InitAddress:  []string{mr.Addr()},
		DisableCache: true,
	})
	if err != nil {
		t.Fatalf("valkey.NewClient: %v", err)
	}

	t.Cleanup(func() { client.Close() })

	return valkeycompat.NewAdapter(client)
}

func TestScreenshotTimeoutClampedToServiceCeiling(t *testing.T) {
	t.Parallel()

	// timeout_ms is caller-controlled through media.capture_screenshot —
	// unclamped, the client deadline (timeout + headroom) parks a
	// goroutine for the caller's choice of forever. The clamp mirrors
	// MAX_TIMEOUT_MS in services/render.
	var gotBody []byte

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)

		w.WriteHeader(http.StatusUnprocessableEntity) // fail fast — we only care about the request shape
	}))
	t.Cleanup(upstream.Close)

	svc := &Service{settings: fakeSettings{screenshotTestServiceURLKey: upstream.URL}}

	_, _ = svc.CaptureScreenshot(context.Background(), ScreenshotCaptureRequest{
		URL:       "https://example.com/",
		TimeoutMs: 999_999_999,
	})

	var reqBody struct {
		TimeoutMs int `json:"timeout_ms"`
	}
	if err := json.Unmarshal(gotBody, &reqBody); err != nil {
		t.Fatalf("request body unparseable: %v", err)
	}

	if reqBody.TimeoutMs != screenshotMaxTimeoutMs {
		t.Fatalf("timeout not clamped to the service ceiling: %d", reqBody.TimeoutMs)
	}
}

func TestScreenshotEmptyImageFeedsCircuit(t *testing.T) {
	t.Parallel()

	// A non-wall 200 without image bytes violates the capture contract —
	// walled pages are the only legitimate no-bytes response. Like an
	// undecodable payload, it is service malfunction and must feed the
	// breaker, not reset it.
	vk := startMediaTestValkey(t)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"image_base64":"","final_url":"https://example.com","width":1440,"height":900,"captured_at":"2026-01-15T10:00:00Z","wall_detected":false}`))
	}))
	t.Cleanup(upstream.Close)

	svc := &Service{
		vk:       vk,
		settings: fakeSettings{screenshotTestServiceURLKey: upstream.URL},
	}

	for range renderCircuitThreshold {
		_, err := svc.CaptureScreenshot(context.Background(), ScreenshotCaptureRequest{URL: screenshotTestTargetURL})
		if err == nil {
			t.Fatal("empty-image response must be an error")
		}
	}

	if !svc.screenshotCircuitOpen(context.Background()) {
		t.Fatal("empty-image contract violations did not feed the shared circuit")
	}
}
