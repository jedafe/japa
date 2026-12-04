package redirects

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	errpkg "github.com/jedafe/japa/internal/errors"
)

// Handlers is an exported type.
type Handlers struct {
	Service *Service
}

// NewHandlers is an exported function.
func NewHandlers(service *Service) *Handlers {
	return &Handlers{Service: service}
}

// ── Helpers ─────────────────────────────────────────────────────────────

func parseUUIDParam(r *http.Request, name string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(chi.URLParam(r, name)); err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

func parsePageSize(r *http.Request) int32 {
	v := r.URL.Query().Get("page_size")
	if v == "" {
		return DefaultPageSize
	}

	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return DefaultPageSize
	}

	if n > int(MaxPageSize) {
		return MaxPageSize
	}

	return int32(n) // #nosec G109 -- n is clamped to MaxPageSize (100) above
}

func parsePageOffset(r *http.Request) int32 {
	v := r.URL.Query().Get("page_offset")
	if v == "" {
		return 0
	}

	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0
	}

	if n > math.MaxInt32 {
		return 0
	}

	return int32(n) // #nosec G109 -- n is bounded by math.MaxInt32 check above
}

// allowedSortColumns is the whitelist of columns the list endpoint accepts for
// server-side sorting. Any other value falls back to the default (created_at DESC).
var allowedSortColumns = map[string]bool{
	"source_path": true,
	"target_url":  true,
	"http_status": true,
	"is_active":   true,
	"hit_count":   true,
	"created_at":  true,
	"updated_at":  true,
}

// parseSortParam extracts the sort column and direction from the query string.
// The frontend DataTable emits sort as "column:dir" (e.g. "hit_count:desc").
// Returns (column, dir) where dir is "asc" or "desc"; invalid/absent values
// default to ("", "desc") which the SQL maps to created_at DESC.
func parseSortParam(r *http.Request) (string, string) {
	raw := r.URL.Query().Get("sort")
	if raw == "" {
		return "", "desc"
	}

	col := raw
	dir := "desc"

	if i := strings.IndexByte(raw, ':'); i >= 0 {
		col = raw[:i]
		dir = raw[i+1:]
	}

	if !allowedSortColumns[col] {
		return "", "desc"
	}

	if dir != "asc" && dir != "desc" {
		dir = "desc"
	}

	return col, dir
}

func handleServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrRedirectNotFound):
		errpkg.WriteError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrInvalidHTTPStatus):
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", err.Error())
	case errors.Is(err, ErrInvalidTargetURL):
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_target_url", err.Error())
	case errors.Is(err, ErrInvalidSourcePath):
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", err.Error())
	case errors.Is(err, ErrDuplicateSourcePath):
		errpkg.WriteError(w, http.StatusConflict, "already_exists", err.Error())
	case errors.Is(err, errpkg.ErrRequired):
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", err.Error())
	default:
		errpkg.HandleServiceError(w, err)
	}
}

// ── Admin CRUD ──────────────────────────────────────────────────────────

// ResolvePublic handles GET /redirects/resolve?path=/... — the public
// frontend-edge resolver required by ADR-056's 2026-12-03 amendment. Admin
// exact-path rules win; automatic slug-history resolution is the fallback.
// The response is deliberately small and cacheable by the caller.
func (h *Handlers) ResolvePublic(w http.ResponseWriter, r *http.Request) {
	if h.Service == nil {
		errpkg.WriteError(w, http.StatusServiceUnavailable, "redirects_unavailable", "Redirect service not configured")
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" || len(path) > maxPathLength || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_path", "path must be a relative site path")
		return
	}
	for _, c := range path {
		if c < 0x20 || c == 0x7f {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_path", "path contains invalid characters")
			return
		}
	}

	target, status := h.Service.ResolveRedirect(r.Context(), path)
	if target == "" {
		target, status = h.Service.ResolveSlugPathRedirect(r.Context(), path)
	}
	if target == "" || status == 0 {
		errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"target_url": nil, "http_status": nil}})
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"target_url": target, "http_status": status}})
}

// ListRedirects is an exported method.
func (h *Handlers) ListRedirects(w http.ResponseWriter, r *http.Request) {
	var isActive *bool

	if v := r.URL.Query().Get("status"); v == "active" || v == "inactive" {
		b := v == "active"
		isActive = &b
	}

	search := r.URL.Query().Get("q")
	sort, dir := parseSortParam(r)
	limit := parsePageSize(r)
	offset := parsePageOffset(r)

	result, err := h.Service.ListRedirects(r.Context(), isActive, search, sort, dir, limit, offset)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	// Standard admin list envelope: items in `data`, pagination metadata at top level.
	// Matches the tags handler pattern so the frontend can use apiRaw + read total/total_pages.
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data":        result.Items,
		"total":       result.Total,
		"page":        result.Page,
		"total_pages": result.TotalPages,
	})
}

// GetRedirect is an exported method.
func (h *Handlers) GetRedirect(w http.ResponseWriter, r *http.Request) {
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid redirect ID")
		return
	}

	redirect, err := h.Service.GetRedirect(r.Context(), id)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": redirect})
}

// CreateRedirect is an exported method.
func (h *Handlers) CreateRedirect(w http.ResponseWriter, r *http.Request) {
	var input struct {
		SourcePath string  `json:"source_path"`
		TargetURL  string  `json:"target_url"`
		HTTPStatus int16   `json:"http_status"`
		Notes      *string `json:"notes"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}

	if input.SourcePath == "" || input.TargetURL == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "source_path and target_url are required")
		return
	}

	if input.HTTPStatus == 0 {
		input.HTTPStatus = 301
	}

	redirect, err := h.Service.CreateRedirect(r.Context(), input.SourcePath, input.TargetURL, input.HTTPStatus, input.Notes)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": redirect})
}

// UpdateRedirect is an exported method.
func (h *Handlers) UpdateRedirect(w http.ResponseWriter, r *http.Request) {
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid redirect ID")
		return
	}

	var input struct {
		SourcePath string  `json:"source_path"`
		TargetURL  string  `json:"target_url"`
		HTTPStatus int16   `json:"http_status"`
		IsActive   *bool   `json:"is_active"`
		Notes      *string `json:"notes"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}

	if input.HTTPStatus == 0 {
		input.HTTPStatus = 301
	}

	redirect, err := h.Service.UpdateRedirect(r.Context(), id, input.SourcePath, input.TargetURL, input.HTTPStatus, input.IsActive, input.Notes)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": redirect})
}

// DeleteRedirect is an exported method.
func (h *Handlers) DeleteRedirect(w http.ResponseWriter, r *http.Request) {
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid redirect ID")
		return
	}

	if err := h.Service.DeleteRedirect(r.Context(), id); err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusNoContent, nil)
}

// BulkAction is an exported method.
func (h *Handlers) BulkAction(w http.ResponseWriter, r *http.Request) {
	var input BulkActionInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_json", "Invalid request body")
		return
	}

	if input.Action == "" || len(input.Ids) == 0 {
		errpkg.WriteError(w, http.StatusBadRequest, "validation_error", "action and ids are required")
		return
	}

	if err := h.Service.BulkAction(r.Context(), input); err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]string{"status": "ok"}})
}
