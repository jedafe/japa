package email

import (
	"context"
	"encoding/json"
	"os"
	"strings"
)

// SettingLookupFunc resolves one system_settings key to its decoded string
// value. ok is false when the key is absent, empty, or not a JSON string.
type SettingLookupFunc func(ctx context.Context, key string) (value string, ok bool)

// JSONSettingLookup adapts a sqlc-style system_settings getter — one that
// returns the row's raw JSONB value — to SettingLookupFunc.
func JSONSettingLookup(get func(context.Context, string) (json.RawMessage, error)) SettingLookupFunc {
	return func(ctx context.Context, key string) (string, bool) {
		row, err := get(ctx, key)
		if err != nil || len(row) == 0 {
			return "", false
		}

		var value string
		if json.Unmarshal(row, &value) != nil || value == "" {
			return "", false
		}

		return value, true
	}
}

// AnchorAssetURL makes a site-relative asset path absolute for email
// rendering. /api/v1/* paths live on the API host — the site edge does not
// proxy them — so they prefer JC_API_PUBLIC_URL when configured. Frontend
// statics anchor on the public site base.
func AnchorAssetURL(rel, siteBase string) string {
	if strings.HasPrefix(rel, "/api/") {
		if apiPub := strings.TrimRight(os.Getenv("JC_API_PUBLIC_URL"), "/"); apiPub != "" {
			return apiPub + rel
		}
	}
	if siteBase == "" {
		return ""
	}

	return strings.TrimRight(siteBase, "/") + rel
}

// ResolveLogoVariant resolves one email logo variant from the ordered
// settings keys, falling back to the bundled site asset when every key is
// unset or empty. Relative settings are anchored for email clients. The
// result is empty when no usable base URL exists; templates must guard with
// {{if .LogoURL}} / {{if .LogoDarkURL}}.
func ResolveLogoVariant(ctx context.Context, siteBase string, keys []string, fallbackPath string, lookup SettingLookupFunc) string {
	if lookup != nil {
		for _, key := range keys {
			value, ok := lookup(ctx, key)
			if !ok {
				continue
			}
			if strings.HasPrefix(value, "/") {
				return AnchorAssetURL(value, siteBase)
			}

			return value
		}
	}

	if siteBase == "" {
		return ""
	}

	return strings.TrimRight(siteBase, "/") + fallbackPath
}
