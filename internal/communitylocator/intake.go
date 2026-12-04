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

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/auth"

	errpkg "github.com/jedafe/japa/internal/errors"
)

// IntakeHandlers exposes the machine-facing integration endpoints. Kept
// separate from Handlers — different auth model, different audience.
type IntakeHandlers struct {
	sync        *SyncService
	oauthLookup OAuthAccountLookup // nil disables identity-proven joins
}

// SetOAuthLookup wires the oauth_accounts resolution used for identity-proven
// join links (ADR-141 §4).
func (h *IntakeHandlers) SetOAuthLookup(l OAuthAccountLookup) { h.oauthLookup = l }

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
	// RFC 6750: the auth scheme is case-insensitive.
	authz := r.Header.Get("Authorization")
	token := ""
	if len(authz) >= 7 && strings.EqualFold(authz[:7], "bearer ") {
		token = strings.TrimSpace(authz[7:])
	}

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

// HandleGeneratePairing — POST /api/v1/admin/community-locator/{id}/pairing
// (admin, community_locator.manage). Generates the pairing credential and
// returns it exactly once — it is never retrievable afterwards. The admin
// pastes it into the org's OGA9 japaconnect connector configuration; the
// round-trip completes when the first push verifies (pairing_verified_at).
func (h *IntakeHandlers) HandleGeneratePairing(w http.ResponseWriter, r *http.Request) {
	if h.sync == nil {
		errpkg.WriteError(w, http.StatusServiceUnavailable, "sync_unavailable", "OGA9 sync is not configured")
		return
	}
	idParam := chi.URLParam(r, "id")
	var orgID pgtype.UUID
	if err := orgID.Scan(idParam); err != nil || !orgID.Valid {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Organisation id is invalid")
		return
	}
	credential, err := h.sync.GeneratePairing(r.Context(), orgID)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "pairing_failed", "Pairing credential could not be generated")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
		"pairing_credential": credential,
		"display_once":       true,
	}})
}

// HandleJoinLink — GET /api/v1/community-locator/{id}/join-link (auth optional).
// Builds the member's join deep link for an OGA9-synced org: identity-proven
// when the member carries an OGA9 account link and the org is paired, plain
// otherwise (ADR-141 §4 — a plain application is normal, never a failure).
func (h *IntakeHandlers) HandleJoinLink(w http.ResponseWriter, r *http.Request) {
	if h.sync == nil {
		errpkg.WriteError(w, http.StatusServiceUnavailable, "sync_unavailable", "OGA9 sync is not configured")
		return
	}
	var orgID pgtype.UUID
	if err := orgID.Scan(chi.URLParam(r, "id")); err != nil || !orgID.Valid {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Organisation id is invalid")
		return
	}
	org, err := h.sync.store.syncedOrgByID(r.Context(), orgID)
	if err != nil || !org.ID.Valid {
		errpkg.WriteError(w, http.StatusNotFound, "org_not_found", "Organisation not found or not OGA9-synced")
		return
	}

	// Identity resolution: only members with an OGA9 account link can carry a
	// proven identity — everything else lands a plain join by design.
	oga9Sub := ""
	if user := auth.FromContext(r.Context()); user != nil && h.oauthLookup != nil {
		if sub, err := h.oauthLookup(r.Context(), user.UserID, "oga9"); err == nil {
			oga9Sub = sub
		}
	}

	base, _ := h.sync.setting(r.Context(), "oga9.directory_base_url")
	result, err := h.sync.MintJoinLink(r.Context(), org, oga9Sub, base)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "join_link_failed", "Join link could not be built")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{"data": result})
}
