package config

import (
	"log/slog"
	"net/http"
	"strings"

	errpkg "github.com/jedafe/japa/internal/errors"
)

// Handlers holds HTTP handlers for public config endpoints.
type Handlers struct {
	Settings *Settings
	// SiteURL is the configured public site origin (JC_SITE_URL). It is
	// injected into the public payload as general.site_url so every frontend
	// can build stable canonical URLs that do not vary with the request host
	// — the same origin emails, JSON-LD, and federation already use.
	SiteURL string
}

// NewHandlers creates a new Handlers with the given Settings.
func NewHandlers(settings *Settings) *Handlers {
	return &Handlers{Settings: settings}
}

// GetPublicSettings handles GET /site/settings/public.
// Returns all settings marked as public for the current platform.
func (h *Handlers) GetPublicSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := h.Settings.GetPublicSettings(r.Context())
	if err != nil {
		slog.Error("config: get public settings", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to fetch public settings")

		return
	}

	// general.site_url is env-derived infrastructure config, not an
	// admin-editable system setting — expose it read-only so canonicals
	// everywhere agree with the backend's own JSON-LD/email origins.
	if trimmed := strings.TrimRight(h.SiteURL, "/"); trimmed != "" {
		settings["general.site_url"] = trimmed
	}

	w.Header().Set("Cache-Control", "private, max-age=60")
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": settings})
}
