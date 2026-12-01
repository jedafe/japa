package server

import (
	"testing"

	"github.com/jedafe/japa/internal/config"
)

func TestEffectiveAPIPublicBasePrefersDedicatedPublicURL(t *testing.T) {
	cfg := &config.Config{APIPublicURL: "https://api.example.test", MCPPublicURL: "https://oauth.example.test"}
	if got := effectiveAPIPublicBase(cfg); got != cfg.APIPublicURL {
		t.Fatalf("effectiveAPIPublicBase() = %q, want %q", got, cfg.APIPublicURL)
	}
}

func TestEffectiveAPIPublicBaseFallsBackToMCPPublicURL(t *testing.T) {
	cfg := &config.Config{MCPPublicURL: "https://api.example.test"}
	if got := effectiveAPIPublicBase(cfg); got != cfg.MCPPublicURL {
		t.Fatalf("effectiveAPIPublicBase() = %q, want %q", got, cfg.MCPPublicURL)
	}
}
