// Package cookies centralizes first-party auth cookie naming.
//
// Ref: sections/02-authentication-sessions.md (Environment-scoped cookie
// names amendment, 2026-12-11) — environments that necessarily share a
// cookie domain (staging and production both live under .japa.to) must not
// clobber each other's session cookies, so the names carry a configurable
// environment prefix. Production keeps the historical default ("jc") —
// byte-identical names — while staging runs a distinct prefix so
// cross-environment cookies pass harmlessly unread.
package cookies

// DefaultPrefix preserves the historical cookie names exactly.
const DefaultPrefix = "jc"

// Base names — the suffix after the environment prefix. Centralized so no
// call site ever retypes them.
const (
	baseRefresh       = "refresh"
	baseToken         = "token"
	baseOAuthState    = "oauth_state"
	baseOAuthVerifier = "oauth_verifier"
	baseOAuthRedirect = "oauth_redirect"
)

// name joins prefix and base. An empty prefix falls back to the default —
// never emit a leading-underscore cookie from a misconfiguration.
func name(prefix, base string) string {
	if prefix == "" {
		prefix = DefaultPrefix
	}
	return prefix + "_" + base
}

// Refresh is the HttpOnly refresh-token cookie scoped to the API path.
func Refresh(prefix string) string { return name(prefix, baseRefresh) }

// Token is the access-token session cookie read by SSR frontend hooks.
func Token(prefix string) string { return name(prefix, baseToken) }

// OAuthState is the short-lived OAuth flow state cookie.
func OAuthState(prefix string) string { return name(prefix, baseOAuthState) }

// OAuthVerifier is the short-lived PKCE verifier cookie.
func OAuthVerifier(prefix string) string { return name(prefix, baseOAuthVerifier) }

// OAuthRedirect is the short-lived post-login redirect cookie.
func OAuthRedirect(prefix string) string { return name(prefix, baseOAuthRedirect) }
