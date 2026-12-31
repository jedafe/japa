package media

// Screenshot capture client (spec 2026-12-31-content-imagery §5.2) —
// media-platform infrastructure speaking the render service's
// POST /screenshot contract. Editorial captures are anonymous always:
// no stealth, no solver, no proxy groups, no sessions — a page that
// walls the honest capture is simply not captured.
//
// The client shares the intel render circuit breaker keys
// (jc:intel:render:circuit / jc:intel:render:circuit_failures) because
// the failure domain is the render service itself, not any consumer —
// one dead service trips one breaker for every consumer instead of each
// probing it independently.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	errpkg "github.com/jedafe/japa/internal/errors"
)

const (
	screenshotPath = "/screenshot"

	renderCircuitKey      = "jc:intel:render:circuit"
	renderCircuitFailures = "jc:intel:render:circuit_failures"
	renderCircuitTTL      = 5 * time.Minute
	// renderCircuitThreshold mirrors the intel fetcher — three consecutive
	// service failures open the shared breaker.
	renderCircuitThreshold = 3

	// screenshotMaxTimeoutMs mirrors MAX_TIMEOUT_MS in services/render —
	// the client clamps to the same ceiling the service enforces.
	screenshotMaxTimeoutMs = 120_000
	// screenshotMaxResponseBytes caps the JSON response read. Full-page
	// captures cap at 8000px tall, keeping typical responses under 15MB;
	// the cap exists so a misbehaving service cannot stream unbounded
	// memory into the API process.
	screenshotMaxResponseBytes = 64 * 1024 * 1024
)

// ErrScreenshotUnavailable is returned when no render service is
// configured (media.screenshot.service_url and intel.render.service_url
// both empty) or the shared circuit breaker is open.
var ErrScreenshotUnavailable = errors.New("screenshot capture unavailable")

// ErrScreenshotWalled is returned when the target page presented a bot
// wall — editorial capture never escalates, so walled pages are simply
// not captured.
var ErrScreenshotWalled = errors.New("screenshot target walled the capture")

// ErrScreenshotTargetInvalid is returned when the capture target fails
// the SSRF validation applied before delegation — http(s) only, no
// embedded credentials, no non-public IP literals.
var ErrScreenshotTargetInvalid = errors.New("screenshot target invalid")

// ErrScreenshotTargetUnreachable is returned when the render service
// could not navigate the target at all — DNS failure, connection
// refused or reset, unreachable host, invalid certificate. Distinct
// from service failure: the target is dead for everyone, and the 422
// contract deliberately keeps these out of the service circuit.
var ErrScreenshotTargetUnreachable = errors.New("screenshot target unreachable")

// ErrScreenshotIngestion wraps failures of the ingestion phase of
// CaptureAndStoreScreenshot. The distinction matters to the agent-tool
// error taxonomy: capture-phase failures are mutation-free (nothing was
// written — the idempotency key can release for retry), while ingestion
// failures can be partial writes (a confirmed row may exist) and must
// stay cached against duplication (§103 step 4).
var ErrScreenshotIngestion = errors.New("screenshot ingestion failed")

// ScreenshotCaptureRequest describes one editorial capture.
type ScreenshotCaptureRequest struct {
	URL            string
	WaitSelector   string
	TimeoutMs      int // 0 → media.screenshot.timeout_ms setting (default 30000)
	ViewportWidth  int // 0 → service default (1440)
	ViewportHeight int // 0 → service default (900)
	FullPage       bool
	Format         string // "png" (default) or "jpeg"
}

// ScreenshotCapture is one captured page image plus the provenance the
// media row carries.
type ScreenshotCapture struct {
	ImageBytes  []byte
	MIMEType    string
	Width       int
	Height      int
	FinalURL    string
	CapturedURL string // the requested URL (pre-redirect)
	CapturedAt  time.Time
}

type screenshotServiceRequest struct {
	URL            string `json:"url"`
	WaitSelector   string `json:"wait_selector,omitempty"`
	TimeoutMs      int    `json:"timeout_ms,omitempty"`
	ViewportWidth  int    `json:"viewport_width,omitempty"`
	ViewportHeight int    `json:"viewport_height,omitempty"`
	FullPage       bool   `json:"full_page,omitempty"`
	Format         string `json:"format,omitempty"`
}

type screenshotServiceResponse struct {
	ImageBase64  string `json:"image_base64"`
	FinalURL     string `json:"final_url"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	CapturedAt   string `json:"captured_at"`
	WallDetected bool   `json:"wall_detected"`
	Error        string `json:"error"`
}

// screenshotServiceURL resolves the render service endpoint for captures:
// media.screenshot.service_url wins, falling back to the intel render
// service configuration so one deployment serves both consumers.
func (s *Service) screenshotServiceURL(ctx context.Context) string {
	if s.settings == nil {
		return ""
	}

	if u := strings.TrimSpace(s.settings.GetStringOr(ctx, "media.screenshot.service_url", "")); u != "" {
		return strings.TrimRight(u, "/")
	}

	return strings.TrimRight(strings.TrimSpace(s.settings.GetStringOr(ctx, "intel.render.service_url", "")), "/")
}

// validateScreenshotTarget constrains the delegated capture target exactly
// like the intel RenderFetcher: http(s) only, no userinfo, and IP literals
// must be public. The render service re-validates (literal + DNS + route
// interception) — this is the defense-in-depth layer that keeps obviously
// invalid targets from consuming a render slot at all.
func validateScreenshotTarget(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("%w: must be an http(s) URL", ErrScreenshotTargetInvalid)
	}

	if u.User != nil {
		return fmt.Errorf("%w: must not embed credentials", ErrScreenshotTargetInvalid)
	}

	host := u.Hostname()
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil && !isPublicIP(ip) {
		return fmt.Errorf("%w: must not be a private address", ErrScreenshotTargetInvalid)
	}

	return nil
}

// screenshotCircuitOpen reports whether the shared render breaker is set.
func (s *Service) screenshotCircuitOpen(ctx context.Context) bool {
	if s.vk == nil {
		return false
	}

	ok, err := s.vk.Exists(ctx, renderCircuitKey).Result()

	return err == nil && ok > 0
}

// renderFailureScript atomically increments the consecutive-failure
// counter and sets its TTL only on the first increment — identical to the
// intel fetcher's script so both consumers feed one counter.
const renderFailureScript = `
local count = redis.call('INCR', KEYS[1])
if count == 1 then
  redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return count
`

func (s *Service) recordScreenshotServiceFailure(ctx context.Context) {
	if s.vk == nil {
		return
	}

	count, err := s.vk.Eval(ctx, renderFailureScript, []string{renderCircuitFailures}, int64(renderCircuitTTL/time.Second)).Result()
	if err != nil {
		return
	}

	if n, ok := count.(int64); ok && n >= renderCircuitThreshold {
		_ = s.vk.Set(ctx, renderCircuitKey, "1", renderCircuitTTL).Err()
		_ = s.vk.Del(ctx, renderCircuitFailures).Err()
	}
}

func (s *Service) resetScreenshotServiceFailures(ctx context.Context) {
	if s.vk == nil {
		return
	}

	_ = s.vk.Del(ctx, renderCircuitFailures).Err()
}

// CaptureScreenshot captures one page through the render service. The
// caller owns ingestion — this function only speaks the capture contract.
func (s *Service) CaptureScreenshot(ctx context.Context, req ScreenshotCaptureRequest) (ScreenshotCapture, error) {
	serviceURL := s.screenshotServiceURL(ctx)
	if serviceURL == "" {
		return ScreenshotCapture{}, fmt.Errorf("%w: media.screenshot.service_url unset", ErrScreenshotUnavailable)
	}

	if err := validateScreenshotTarget(req.URL); err != nil {
		return ScreenshotCapture{}, err
	}

	if s.screenshotCircuitOpen(ctx) {
		return ScreenshotCapture{}, fmt.Errorf("%w: render circuit open", ErrScreenshotUnavailable)
	}

	httpReq, format, cancel, err := s.buildScreenshotRequest(ctx, serviceURL, req)
	if err != nil {
		return ScreenshotCapture{}, err
	}
	defer cancel()

	respBody, err := s.executeScreenshotRequest(ctx, httpReq)
	if err != nil {
		return ScreenshotCapture{}, err
	}

	return s.decodeScreenshotResponse(ctx, respBody, req.URL, format)
}

// buildScreenshotRequest validates capture parameters and constructs the
// service call. The returned cancel func releases the request deadline —
// timeout plus headroom. The service enforces the timeout as a strict
// total budget (spec §5.1), so the headroom covers only network transit,
// response serialization, and clock-start asymmetry — never stacked
// per-phase overruns.
func (s *Service) buildScreenshotRequest(ctx context.Context, serviceURL string, req ScreenshotCaptureRequest) (*http.Request, string, context.CancelFunc, error) {
	timeoutMs := req.TimeoutMs
	if timeoutMs <= 0 && s.settings != nil {
		timeoutMs = s.settings.GetIntOr(ctx, "media.screenshot.timeout_ms", 30000)
	}

	if timeoutMs <= 0 {
		timeoutMs = 30000
	}

	// Clamp to the service ceiling (MAX_TIMEOUT_MS in services/render):
	// the value is caller-controlled through media.capture_screenshot, and
	// the client deadline is timeout + headroom — an unclamped input is a
	// goroutine parked for the caller's choice of forever.
	if timeoutMs > screenshotMaxTimeoutMs {
		timeoutMs = screenshotMaxTimeoutMs
	}

	format := req.Format
	if format == "" {
		format = "png"
	}

	if format != "png" && format != "jpeg" {
		return nil, "", nil, fmt.Errorf("%w: format must be png or jpeg", errpkg.ErrInvalid)
	}

	body, err := json.Marshal(screenshotServiceRequest{
		URL:            req.URL,
		WaitSelector:   req.WaitSelector,
		TimeoutMs:      timeoutMs,
		ViewportWidth:  req.ViewportWidth,
		ViewportHeight: req.ViewportHeight,
		FullPage:       req.FullPage,
		Format:         format,
	})
	if err != nil {
		return nil, "", nil, fmt.Errorf("screenshot: marshal request: %w", err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond+15*time.Second)

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, serviceURL+screenshotPath, bytes.NewReader(body))
	if err != nil {
		cancel()
		return nil, "", nil, fmt.Errorf("screenshot: build request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")

	if s.settings != nil {
		if token := strings.TrimSpace(s.settings.GetStringOr(ctx, "media.screenshot.auth_token", "")); token != "" {
			httpReq.Header.Set("Authorization", "Bearer "+token)
		}
	}

	return httpReq, format, cancel, nil
}

// executeScreenshotRequest performs the service call and applies the
// shared circuit-breaker failure accounting: transport errors and 5xx
// feed the breaker, everything else passes through.
func (s *Service) executeScreenshotRequest(ctx context.Context, httpReq *http.Request) ([]byte, error) {
	client := &http.Client{}

	resp, err := client.Do(httpReq)
	if err != nil {
		s.recordScreenshotServiceFailure(ctx)
		return nil, fmt.Errorf("screenshot: service call: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := readLimited(resp.Body, screenshotMaxResponseBytes)
	if err != nil {
		s.recordScreenshotServiceFailure(ctx)
		return nil, fmt.Errorf("screenshot: read response: %w", err)
	}

	if resp.StatusCode >= 500 {
		s.recordScreenshotServiceFailure(ctx)
		return nil, fmt.Errorf("screenshot: service status %d", resp.StatusCode)
	}

	if resp.StatusCode == http.StatusUnprocessableEntity {
		// Target-side navigation failure — the host is dead for every
		// client, not a service-health signal. Deliberately outside the
		// circuit accounting above.
		return nil, fmt.Errorf("%w: %s", ErrScreenshotTargetUnreachable, truncateForError(respBody, 200))
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("screenshot: service status %d: %s", resp.StatusCode, truncateForError(respBody, 200))
	}

	return respBody, nil
}

// decodeScreenshotResponse unpacks the capture contract: walled targets
// are first-class capture failures, a successful round-trip resets the
// consecutive-failure counter either way.
func (s *Service) decodeScreenshotResponse(ctx context.Context, respBody []byte, capturedURL, format string) (ScreenshotCapture, error) {
	var out screenshotServiceResponse
	if err := json.Unmarshal(respBody, &out); err != nil {
		// A 200 the service cannot even serialize correctly is a service
		// malfunction — same circuit accounting as a 5xx.
		s.recordScreenshotServiceFailure(ctx)

		return ScreenshotCapture{}, fmt.Errorf("screenshot: decode response: %w", err)
	}

	if out.WallDetected {
		s.resetScreenshotServiceFailures(ctx)
		return ScreenshotCapture{}, fmt.Errorf("%w: %s", ErrScreenshotWalled, capturedURL)
	}

	if out.ImageBase64 == "" {
		// A non-wall 200 without image bytes violates the capture contract
		// (walled pages are the only legitimate no-bytes response, and the
		// wall branch already returned) — service malfunction, same circuit
		// accounting as an undecodable payload.
		s.recordScreenshotServiceFailure(ctx)
		return ScreenshotCapture{}, fmt.Errorf("screenshot: service returned no image: %s", truncateForError([]byte(out.Error), 200))
	}

	imageBytes, err := base64.StdEncoding.DecodeString(out.ImageBase64)
	if err != nil {
		s.recordScreenshotServiceFailure(ctx)

		return ScreenshotCapture{}, fmt.Errorf("screenshot: decode image: %w", err)
	}

	s.resetScreenshotServiceFailures(ctx)

	mimeType := MIMEImagePNG
	if format == "jpeg" {
		mimeType = MIMEImageJPEG
	}

	capturedAt := time.Now().UTC()

	if out.CapturedAt != "" {
		if ts, perr := time.Parse(time.RFC3339, out.CapturedAt); perr == nil {
			capturedAt = ts
		}
	}

	return ScreenshotCapture{
		ImageBytes:  imageBytes,
		MIMEType:    mimeType,
		Width:       out.Width,
		Height:      out.Height,
		FinalURL:    out.FinalURL,
		CapturedURL: capturedURL,
		CapturedAt:  capturedAt,
	}, nil
}

// CaptureAndStoreScreenshot captures one page and ingests it into the
// caller's media library through StoreFromBytes — content-sniffed MIME,
// size caps, raster optimization, virus scan enqueue — with screenshot
// provenance written at insert (spec 2026-12-31-content-imagery §4/§5.3).
// The scan-enqueue acceptance comes back with the ingestion: responses
// report scan_enqueued as fact (spec §10).
func (s *Service) CaptureAndStoreScreenshot(ctx context.Context, uploaderID pgtype.UUID, req ScreenshotCaptureRequest, policy IngestionPolicy) (pgtype.UUID, ScreenshotCapture, bool, error) {
	capture, err := s.CaptureScreenshot(ctx, req)
	if err != nil {
		return pgtype.UUID{}, ScreenshotCapture{}, false, err
	}

	ext := extPNG
	if capture.MIMEType == MIMEImageJPEG {
		ext = extJPEG
	}

	filename := screenshotFilename(capture, ext)

	provenance := screenshotProvenance(capture, req)

	mediaID, scanEnqueued, err := s.storeFromBytesProvenance(ctx, uploaderID, capture.ImageBytes, filename, nil, policy, provenance)
	if err != nil {
		return pgtype.UUID{}, ScreenshotCapture{}, false, fmt.Errorf("%w: %w", ErrScreenshotIngestion, err)
	}

	return mediaID, capture, scanEnqueued, nil
}

// screenshotProvenance builds the media.provenance bag for a capture
// (spec §4 shape).
func screenshotProvenance(capture ScreenshotCapture, req ScreenshotCaptureRequest) json.RawMessage {
	prov := map[string]any{
		"kind":            "screenshot",
		"captured_url":    capture.CapturedURL,
		"final_url":       capture.FinalURL,
		"captured_at":     capture.CapturedAt.UTC().Format(time.RFC3339),
		"capture_service": "render",
		"full_page":       req.FullPage,
		"viewport":        fmt.Sprintf("%dx%d", requestedDimension(req.ViewportWidth, 1440), requestedDimension(req.ViewportHeight, 900)),
	}

	raw, err := json.Marshal(prov)
	if err != nil {
		return json.RawMessage(`{}`)
	}

	return json.RawMessage(raw)
}

// requestedDimension resolves a capture dimension against the service
// default — provenance records the viewport actually requested, never
// the captured image dimensions, which deliberately differ under
// full-page capture and already live on the media row.
func requestedDimension(v, fallback int) int {
	if v > 0 {
		return v
	}

	return fallback
}

// screenshotFilename derives a readable filename from the capture target:
// screenshot-{host}-{path-slug}.{ext}, bounded so long query-less paths
// cannot produce silly filenames.
func screenshotFilename(capture ScreenshotCapture, ext string) string {
	u, err := url.Parse(capture.FinalURL)
	if err != nil || u == nil || u.Hostname() == "" {
		return "screenshot" + ext
	}

	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")

	slug := strings.ToLower(strings.Trim(u.Path, "/"))
	if idx := strings.Index(slug, "?"); idx >= 0 {
		slug = slug[:idx]
	}

	slug = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}

		return '-'
	}, slug)
	slug = strings.Trim(slug, "-")

	for strings.Contains(slug, "--") {
		slug = strings.ReplaceAll(slug, "--", "-")
	}

	if len(slug) > 48 {
		slug = strings.Trim(slug[:48], "-")
	}

	if slug == "" {
		return "screenshot-" + host + ext
	}

	return "screenshot-" + host + "-" + slug + ext
}

func truncateForError(b []byte, n int) string {
	s := strings.TrimSpace(string(b))

	runes := []rune(s)
	if len(runes) > n {
		return string(runes[:n]) + "…"
	}

	return s
}
