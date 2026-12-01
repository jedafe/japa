package server

import (
	"os"

	"github.com/jedafe/japa/internal/config"
)

// effectiveAPIPublicBase resolves the absolute public API origin used for
// permanent federation identifiers (§126 actor/object ids, §127 DID/PDS
// endpoints). JC_API_PUBLIC_URL is the dedicated knob; an explicitly set
// JC_MCP_PUBLIC_URL is a valid fallback because §120 defines that variable
// as the public origin of the same API host. The fallback deliberately reads
// the environment rather than cfg.MCPPublicURL: config.Load derives that
// field from OAuthRedirectBase/SiteURL when unset, and those derived values
// may be the frontend origin rather than the API host. Using them here would
// defeat ATProto's intentional fail-closed misconfiguration behavior.
func effectiveAPIPublicBase(cfg *config.Config) string {
	if cfg.APIPublicURL != "" {
		return cfg.APIPublicURL
	}
	return os.Getenv("JC_MCP_PUBLIC_URL")
}
