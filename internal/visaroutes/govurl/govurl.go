// Package govurl validates government source URLs for the visa domain.
// It is a leaf package — no JapaConnect imports beyond the SSRF guard —
// so both the visa routes service and the intelligence promoter can share
// one validation implementation without an import cycle (spec 2026-12-23
// §5 implementation note: the shared researcher lives in the promoter
// package, which the visa service imports for research grounding).
package govurl

import (
	"net"
	"net/url"
	"strings"

	"github.com/jedafe/japa/internal/ssrfguard"
)

// Sanitize validates a gov_source_url candidate: http(s) scheme, parseable
// host, and no literal private-IP hostname. The scheme/host checks keep the
// URL can't aim the weekly check_links fetch at internal infrastructure;
// hostname-resolution checks happen at fetch time in the worker's
// SSRF-safe client (dial-time private-IP block).
func Sanitize(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", false
	}

	lower := strings.ToLower(v)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return "", false
	}

	u, err := url.Parse(v)
	if err != nil || u.Hostname() == "" {
		return "", false
	}

	if ip := net.ParseIP(u.Hostname()); ip != nil && ssrfguard.IsPrivateIP(ip) {
		return "", false
	}

	return v, true
}
