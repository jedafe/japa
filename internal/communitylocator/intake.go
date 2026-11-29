// Package communitylocator — intake.go is the HTTP surface of the OGA9 push
// intake (ADR-141 phase 1). The route is machine-facing: no session auth,
// Bearer credential verified inside the sync service against the per-org
// pairing. Response shape follows the standard envelope (Rule 5).
//
//	POST /api/v1/integrations/oga9/locator-sync
//
// Ref: japaconnect-engineering/adr/ADR-141-oga9-community-locator-integration.md
package communitylocator

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	errpkg "github.com/jedafe/japa/internal/errors"
)

// IntakeHandlers exposes the machine-facing integration endpoints. Kept
// separate from Handlers — different auth model, different audience.
type IntakeHandlers struct {
	sync *SyncService
}

// NewIntakeHandlers wires the intake surface. sync may be nil only in tests.
func NewIntakeHandlers(sync *SyncService) *IntakeHandlers {
	return &IntakeHandlers{sync: sync}
}

// HandleLocatorSync implements verify→persist→enqueue→return-fast. The HTTP
// layer does no verification itself — every verdict, including rejections,
// comes from the service so receipts are persisted exactly once.
func (h *IntakeHandlers) HandleLocatorSync(w http.ResponseWriter, r *http.Request) {
	if h.sync == nil {
		errpkg.WriteError(w, http.StatusServiceUnavailable, "sync_unavailable", "OGA9 sync is not configured")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "unreadable_body", "Request body could not be read")
		return
	}
	token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))

	outcome := h.sync.HandlePush(r.Context(), token, raw)
	if !outcome.Accepted {
		status := http.StatusUnauthorized
		if outcome.Reason == "malformed_payload" {
			status = http.StatusBadRequest
		}
		errpkg.WriteError(w, status, outcome.Reason, "Push receipt rejected")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"accepted": true}})
}
