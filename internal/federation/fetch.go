package federation

// SSRF-guarded HTTP client for remote AP fetches (actor docs, key
// resolution, deliveries). Mirrors internal/media/remote_proxy.go's
// guard: resolve-and-dial-the-validated-IP closes the DNS-rebinding
// TOCTOU, redirects re-validate every hop, HTTPS only. Outbound fetches
// additionally throttle per-domain (jc:fed:fetch:{domain}) — a
// misbehaving remote must not turn our resolver into a hammer.

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jedafe/japa/internal/netutil"
	"github.com/valkey-io/valkey-go"
)

const (
	fetchMaxBody    = 1 << 20 // 1 MB response cap (§126)
	fetchThrottleMS = 2000    // jc:fed:fetch:{domain} — 1 req / 2 s
	fetchMaxWait    = 3 * time.Second
)

// fetchTransport is the shared resolve-validate-dial SSRF guard. It
// rejects non-public answers and dials the validated IP directly —
// re-resolving at dial time would re-open the DNS answer window
// (rebinding TOCTOU). TLS ServerName and Host still come from the URL.
var fetchTransport = netutil.PublicTransport(false)

// fetchClient is the SSRF-guarded client. Redirects are re-validated per
// hop — a public entry URL may not 302 into the backend network.
var fetchClient = &http.Client{
	Timeout:   15 * time.Second,
	Transport: fetchTransport,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("federation fetch: too many redirects")
		}
		return checkFetchURL(req.URL)
	},
}

// deliverClient is fetchClient minus redirect chasing: a signed POST that
// follows a 301/302/303 silently converts to a GET (the remote sees no
// activity yet a 200 response would stamp "delivered"), and a 307/308
// replays the body with a signature bound to the ORIGINAL
// (request-target)/host — rejected at the far end either way. The 3xx
// surfaces to Deliver, which retries then dead-letters honestly.
var deliverClient = &http.Client{
	Timeout:   15 * time.Second,
	Transport: fetchTransport,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// checkFetchURL enforces the outbound allowlist: https only, public
// hostnames (literal IPs are validated at dial, but a private literal
// should fail before resolution is even attempted).
func checkFetchURL(u *url.URL) error {
	if u == nil || !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("federation fetch: https only")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && !netutil.IsPublicIP(ip) {
		return fmt.Errorf("federation fetch: %s is not a public address", ip)
	}
	return nil
}

// throttleDomain applies the per-domain fetch budget. Best-effort: it
// waits up to fetchMaxWait for the marker, then proceeds — politeness
// should never deadlock the inbox path, and correctness doesn't depend
// on the limiter holding.
func (s *Service) throttleDomain(ctx context.Context, domain string) {
	if s.vk == nil || domain == "" {
		return
	}
	key := "jc:fed:fetch:" + strings.TrimSuffix(strings.ToLower(domain), ".")
	deadline := time.Now().Add(fetchMaxWait)
	for {
		ok, err := s.vk.SetNX(ctx, key, "1", fetchThrottleMS*time.Millisecond).Result()
		if err != nil || ok {
			return
		}
		if time.Now().After(deadline) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// fetchAP GETs a remote AP document through the guarded client. The
// Accept header asks for the activity profile — peers content-negotiate
// actor/object docs on it.
func (s *Service) fetchAP(ctx context.Context, rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("federation fetch: bad url: %w", err)
	}
	if err := checkFetchURL(u); err != nil {
		return nil, err
	}
	s.throttleDomain(ctx, u.Hostname())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", `application/activity+json, application/ld+json; profile="https://www.w3.org/ns/activitystreams", application/json`)
	req.Header.Set("User-Agent", "JapaConnect/"+s.cfg.APIBase)
	// M3: sign outbound fetches with the instance actor — peers running
	// authorized-fetch (secure mode) only answer signed document GETs.
	s.signOutboundFetch(ctx, req)

	resp, err := fetchClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("federation fetch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("federation fetch: %s: status %d", rawURL, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, fetchMaxBody+1))
	if err != nil {
		return nil, fmt.Errorf("federation fetch: read: %w", err)
	}
	if len(body) > fetchMaxBody {
		return nil, fmt.Errorf("federation fetch: response exceeds %d bytes", fetchMaxBody)
	}
	return body, nil
}

// deliverAP POSTs a signed activity through the guarded client. The
// caller sets headers — this only enforces the URL checks + throttle.
// deliverClient follows no redirects: see its comment for why a chased
// 3xx can never produce a valid signed delivery.
func (s *Service) deliverAP(ctx context.Context, req *http.Request) (*http.Response, error) {
	u, err := url.Parse(req.URL.String())
	if err != nil {
		return nil, fmt.Errorf("federation deliver: bad url: %w", err)
	}
	if err := checkFetchURL(u); err != nil {
		return nil, err
	}
	s.throttleDomain(ctx, u.Hostname())
	return deliverClient.Do(req)
}

var _ = valkey.Nil // referenced so the valkey import documents SetNX usage
