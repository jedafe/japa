// Package netutil provides the shared outbound-HTTP SSRF guard used when
// user- or protocol-controlled documents make the server fetch remote URLs.
// The transport resolves the host itself, rejects non-public answers, and
// dials the validated IP directly so a second resolution cannot rebind the
// connection to the backend network.
package netutil

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

// publicCIDRs covers non-public ranges net.IP's helpers miss — CGNAT,
// benchmarking, reserved, and documentation space.
var publicCIDRs = func() []*net.IPNet {
	cidrs := []string{
		"100.64.0.0/10",
		"192.0.0.0/24",
		"198.18.0.0/15",
		"240.0.0.0/4",
		"192.0.2.0/24",
		"198.51.100.0/24",
		"203.0.113.0/24",
	}
	var out []*net.IPNet
	for _, c := range cidrs {
		if _, n, err := net.ParseCIDR(c); err == nil {
			out = append(out, n)
		}
	}
	return out
}()

// IsPublicIP reports whether ip is globally routable and outside every
// loopback/private/link-local/reserved range a server-side fetch must not
// reach. IPv6 ULA is covered by net.IP.IsPrivate.
func IsPublicIP(ip net.IP) bool {
	if !ip.IsGlobalUnicast() ||
		ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified() {
		return false
	}
	for _, n := range publicCIDRs {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

// PublicTransport returns an HTTP transport whose dial path enforces
// IsPublicIP after resolution and then dials the validated IP. TLS
// ServerName and Host still come from the request URL. allowLoopback exists
// only for explicitly configured local development clients (for example the
// atproto OAuth localhost loop); production callers must pass false.
func PublicTransport(allowLoopback bool) *http.Transport {
	return &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
			if err != nil {
				return nil, fmt.Errorf("guarded fetch: resolving %s: %w", host, err)
			}
			var target net.IP
			for _, ip := range ips {
				allowed := IsPublicIP(ip)
				if !allowed && allowLoopback && ip.IsLoopback() && strings.EqualFold(host, "localhost") {
					allowed = true
				}
				if !allowed {
					return nil, fmt.Errorf("guarded fetch: %s resolves to non-public IP %s", host, ip)
				}
				if target == nil {
					target = ip
				}
			}
			if target == nil {
				return nil, fmt.Errorf("guarded fetch: %s has no addresses", host)
			}
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, net.JoinHostPort(target.String(), port))
		},
	}
}
