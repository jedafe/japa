package worker

import "testing"

func TestAnchorEmailAssetURL(t *testing.T) {
	t.Setenv("JC_API_PUBLIC_URL", "https://api.example.com")

	// Media-serve paths must anchor on the API host — the site edge does
	// not proxy /api/v1/*, so site-anchored media URLs 404 in email clients.
	if got := anchorEmailAssetURL("/api/v1/media/serve/b/temp/x.webp", "https://www.example.com"); got != "https://api.example.com/api/v1/media/serve/b/temp/x.webp" {
		t.Fatalf("api path must anchor on API host, got %q", got)
	}

	// Frontend statics anchor on the site base.
	if got := anchorEmailAssetURL("/branding/wordmark-dark.webp", "https://www.example.com"); got != "https://www.example.com/branding/wordmark-dark.webp" {
		t.Fatalf("frontend static must anchor on site base, got %q", got)
	}

	// Without JC_API_PUBLIC_URL, /api paths fall back to the site base
	// (dev monoliths proxy /api through the frontend).
	t.Setenv("JC_API_PUBLIC_URL", "")
	if got := anchorEmailAssetURL("/api/v1/media/serve/b/temp/x.webp", "https://www.example.com"); got != "https://www.example.com/api/v1/media/serve/b/temp/x.webp" {
		t.Fatalf("unset api public url must fall back to site base, got %q", got)
	}

	// Empty site base yields empty rather than a broken relative URL.
	if got := anchorEmailAssetURL("/branding/x.webp", ""); got != "" {
		t.Fatalf("empty site base must yield empty, got %q", got)
	}
}
