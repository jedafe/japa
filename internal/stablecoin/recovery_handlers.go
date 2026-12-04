package stablecoin

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	errpkg "github.com/jedafe/japa/internal/errors"
)

// AdminListRecoveryCases handles GET /api/v1/admin/treasury/recovery-cases.
func (h *Handlers) AdminListRecoveryCases(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	status := r.URL.Query().Get("status")
	if status != "" && status != RecoveryStatusOpen && status != RecoveryStatusResolved && status != RecoveryStatusWrittenOff {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_status", "Invalid recovery case status")
		return
	}
	pageSize := int32(50)
	if n, err := strconv.Atoi(r.URL.Query().Get("page_size")); err == nil && n > 0 && n <= 100 {
		pageSize = int32(n)
	}
	page := int32(1)
	if n, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && n > 0 {
		page = int32(n)
	}
	offset := (page - 1) * pageSize
	cases, total, err := h.svc.AdminListRecoveryCases(r.Context(), status, r.URL.Query().Get("q"), r.URL.Query().Get("sort"), pageSize, offset)
	if err != nil {
		handleError(w, err)
		return
	}
	totalPages := int32((total + int64(pageSize) - 1) / int64(pageSize))
	if totalPages < 1 {
		totalPages = 1
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": cases, "meta": map[string]any{
		"page": page, "page_size": pageSize, "total": total, "total_pages": totalPages,
	}})
}

// AdminGetRecoveryCase handles GET /api/v1/admin/treasury/recovery-cases/{id}.
func (h *Handlers) AdminGetRecoveryCase(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	id, err := pathUUID(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid recovery case ID")
		return
	}
	c, apps, err := h.svc.AdminGetRecoveryCase(r.Context(), id)
	if err != nil {
		handleError(w, err)
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"case": c, "applications": apps}})
}

// AdminWriteOffRecoveryCase handles POST /api/v1/admin/treasury/recovery-cases/{id}/write-off.
func (h *Handlers) AdminWriteOffRecoveryCase(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}
	id, err := pathUUID(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid recovery case ID")
		return
	}
	var input struct {
		Note string `json:"note"`
	}
	_ = json.NewDecoder(r.Body).Decode(&input)
	if strings.TrimSpace(input.Note) == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_note", "A write-off note is required")
		return
	}
	c, err := h.svc.AdminWriteOffRecoveryCase(r.Context(), user.UserID, id, strings.TrimSpace(input.Note))
	if err != nil {
		handleError(w, err)
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": c})
}
