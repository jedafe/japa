package server

import (
	"testing"

	"github.com/jedafe/japa/internal/config"
)

func TestEffectiveAPIPublicBasePrefersDedicatedPublicURL(t *testing.T) {
	t.Setenv("JC_MCP_PUBLIC_URL", "https://oauth.example.test")
	cfg := &config.Config{APIPublicURL: "https://api.example.test", MCPPublicURL: "https://derived.example.test"}
	if got := effectiveAPIPublicBase(cfg); got != cfg.APIPublicURL {
		t.Fatalf("effectiveAPIPublicBase() = %q, want %q", got, cfg.APIPublicURL)
	}
}

func TestEffectiveAPIPublicBaseFallsBackToExplicitMCPPublicURL(t *testing.T) {
	t.Setenv("JC_MCP_PUBLIC_URL", "https://api.example.test")
	cfg := &config.Config{MCPPublicURL: "https://api.example.test"}
	if got := effectiveAPIPublicBase(cfg); got != cfg.MCPPublicURL {
		t.Fatalf("effectiveAPIPublicBase() = %q, want %q", got, cfg.MCPPublicURL)
	}
}

func TestEffectiveAPIPublicBaseIgnoresDerivedMCPPublicURL(t *testing.T) {
	// config.Load derives MCPPublicURL from OAuthRedirectBase/SiteURL when
	// JC_MCP_PUBLIC_URL is absent. Those values can be the frontend origin,
	// so they must not silently become permanent federation identifiers.
	t.Setenv("JC_MCP_PUBLIC_URL", "")
	cfg := &config.Config{MCPPublicURL: "http://localhost:8080"}
	if got := effectiveAPIPublicBase(cfg); got != "" {
		t.Fatalf("effectiveAPIPublicBase() = %q, want empty fail-closed value", got)
	}
}
