package auth

import (
	"context"
	"strings"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/email"
)

// resolveEmailLogoURLs resolves the light/dark horizontal wordmarks for
// auth-rendered transactional mail. These messages are rendered before the
// email worker sees them, so they cannot rely on the worker's template_data
// injection; they follow the same ADR-055 settings chain here.
func resolveEmailLogoURLs(ctx context.Context, queries *gen.Queries, baseURL string) (lightURL, darkURL string) {
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" {
		return "", ""
	}

	var lookup email.SettingLookupFunc
	if queries != nil {
		lookup = email.JSONSettingLookup(queries.GetSettingValue)
	}

	lightURL = email.ResolveLogoVariant(ctx, baseURL,
		[]string{"appearance.email_logo_url", "appearance.logo_url"},
		"/logos/japa-logo-d.png", lookup)
	darkURL = email.ResolveLogoVariant(ctx, baseURL,
		[]string{"appearance.email_logo_url_dark", "appearance.logo_url_dark"},
		"/logos/japa-logo-w.png", lookup)

	return lightURL, darkURL
}
