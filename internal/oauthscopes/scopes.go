// Package oauthscopes computes the scope ceiling shared by the §120 MCP
// OAuth profile and the merged §127 unified-AS discovery document. It is a
// leaf above the publicapi scope catalog so both OAuth profiles can consume
// the same policy without creating package import cycles.
//
// Ref: japaconnect-engineering/sections/120-mcp-agent-distribution.md.
package oauthscopes

import (
	"sort"

	"github.com/jedafe/japa/internal/publicapi/scopes"
)

// OpenID is the OAuth-only pseudo-scope (§120 v1.4) that unlocks
// /oauth/userinfo. It is inert on publicapi RequireScope gates.
const OpenID = "openid"

// UserConsentedWriteScopes are the §47 write scopes ADR-143 (extended by
// ADR-144) allows OAuth consent to grant. They remain admin-only for static
// API-key minting; the interactive consent screen is the approval ceremony
// for OAuth. Every other admin-only/write scope — including agent.write and
// every agent.write.* editorial lane — stays outside OAuth.
var UserConsentedWriteScopes = []string{"api.write.comments", "api.write.content", "api.write.media"}

// ReadOnlyGrantable returns the original §120 grantable set: every non-admin
// entry of the §47 catalog plus the OAuth-only openid pseudo-scope.
func ReadOnlyGrantable() []string {
	out := make([]string, 0, len(scopes.ScopeCatalog)+1)
	for _, s := range scopes.SelfServiceScopes() {
		out = append(out, s.Value)
	}

	out = append(out, OpenID)
	sort.Strings(out)

	return out
}

// Grantable returns every scope an OAuth grant may carry when explicitly
// registered/requested and consented. Write scopes are part of this ceiling
// but deliberately not part of the default registration/authorization set.
func Grantable() []string {
	out := ReadOnlyGrantable()
	out = append(out, UserConsentedWriteScopes...)
	sort.Strings(out)

	return out
}
