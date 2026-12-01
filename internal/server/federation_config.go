package server

import "github.com/jedafe/japa/internal/config"

// effectiveAPIPublicBase resolves the absolute public API origin used for
// permanent federation identifiers (§126 actor/object ids, §127 DID/PDS
// endpoints). JC_API_PUBLIC_URL is the dedicated knob; JC_MCP_PUBLIC_URL is
// a valid fallback because §120 defines it as the public origin of the same
// API host. Keeping this resolution explicit prevents an unconfigured
// deployment from minting relative ActivityPub ids or malformed did:web
// identifiers.
func effectiveAPIPublicBase(cfg *config.Config) string {
	if cfg.APIPublicURL != "" {
		return cfg.APIPublicURL
	}
	return cfg.MCPPublicURL
}
