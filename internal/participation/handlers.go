// Package participation — handlers.go implements the HTTP handlers for the
// Participation Orchestration admin API (Section 76).
// // Ref: japaconnect-engineering/sections/76-participation-orchestration.md
package participation

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/valkey-io/valkey-go/valkeycompat"

	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/db"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/literals"
	"github.com/jedafe/japa/internal/valkey"
)

// QueueItem is a pending persona action in the review queue.
type QueueItem struct {
	ReviewID        string `json:"review_id"`
	ContentID       string `json:"content_id"`
	PersonaName     string `json:"persona_name"`
	ContentType     string `json:"content_type"`
	ActionType      string `json:"action_type"`
	Title           string `json:"title"`
	BodyPreview     string `json:"body_preview"`
	TargetContentID string `json:"target_content_id,omitempty"`
	Status          string `json:"status"`
	CreatedAt       string `json:"created_at"`
}

// QueueResponse is the data payload for the queue endpoint.
type QueueResponse struct {
	Items      []QueueItem `json:"items"`
	Total      int         `json:"total"`
	Page       int         `json:"page"`
	PageSize   int         `json:"page_size"`
	TotalPages int         `json:"total_pages"`
}

// StatsResponse is the data payload for the stats endpoint.
type StatsResponse struct {
	SyntheticActionsToday int `json:"synthetic_actions_today"`
	GlobalDailyCap        int `json:"global_daily_cap"`
	ActivePersonas        int `json:"active_personas"`
}

// Handlers holds the dependencies for the participation admin HTTP handlers.
// The service is injected so the handlers can read Valkey counters and
// system_settings (BUG-005/013 — previously the stats endpoint returned a
// hardcoded 0 and a hardcoded cap, and the comment suggested the frontend
// query Valkey directly, which a SPA cannot do per Rule 16).
type Handlers struct {
	database *db.DB
	service  *Service
	settings *config.Settings
	vk       valkeycompat.Cmdable
	lit      literalResolver // nil disables literal resolution (§14)
}

// literalResolver resolves {{...}} template literals in user-facing text
// fields (§14). Implemented by *literals.Catalog; nil disables resolution.
type literalResolver interface {
	ResolveFields(ctx context.Context, v any, rc literals.RenderContext)
}

// SetLiteralResolver injects the template-literal catalog so user-facing
// titles/descriptions render {{...}} placeholders (§14).
func (h *Handlers) SetLiteralResolver(l literalResolver) { h.lit = l }

// resolveLiterals resolves {{...}} placeholders on a response DTO or slice.
// Best-effort — failures are logged inside the resolver.
func (h *Handlers) resolveLiterals(r *http.Request, v any) {
	if literals.IsRawRequest(r) {
		return
	}

	if h.lit == nil {
		return
	}

	h.lit.ResolveFields(r.Context(), v, literals.NewRequestContext(r, ""))
}

// NewHandlers creates a Handlers backed by the given database, service,
// settings, and Valkey client.
func NewHandlers(database *db.DB, service *Service, settings *config.Settings, vk valkeycompat.Cmdable) *Handlers {
	return &Handlers{database: database, service: service, settings: settings, vk: vk}
}

// HandleQueue — GET /api/v1/admin/participation/queue
// Returns queued persona actions pending review, filtered by
// source='persona_action' AND status='pending' (§76, migration 000411).
// Supports server-side pagination (page, page_size), search (q), and
// sort (sort + dir) per the admin list-endpoint spec.
func (h *Handlers) HandleQueue(w http.ResponseWriter, r *http.Request) {
	page, pageSize := parsePagination(r)
	sortCol, sortDir := parseSort(r, map[string]bool{"created_at": true, "persona_name": true, "content_type": true, "status": true}, "created_at", "desc")
	search := strings.TrimSpace(r.URL.Query().Get("q"))

	// Count total matching rows for pagination meta.
	var total int

	countArgs := []interface{}{}

	countQuery := `SELECT count(*) FROM content_reviews cr
		 JOIN contents c ON c.id = cr.content_id
		 JOIN users u ON u.id = c.author_id
		 WHERE cr.source = 'persona_action' AND cr.status = 'pending' AND cr.deleted_at IS NULL`
	if search != "" {
		countQuery += ` AND (u.username ILIKE '%' || $1 || '%' OR c.content_type ILIKE '%' || $1 || '%')`

		countArgs = append(countArgs, search)
	}

	if err := h.database.Reader.QueryRow(r.Context(), countQuery, countArgs...).Scan(&total); err != nil {
		errpkg.WriteJSON(w, http.StatusInternalServerError, map[string]any{
			"error": map[string]any{"code": "queue_count_failed", "message": err.Error(), "status": 500},
		})

		return
	}

	// Build the order-by clause from the parsed sort. Whitelisted columns
	// prevent SQL injection (the sort value is validated against the
	// allowed map in parseSort).
	orderCol := sortCol
	if orderCol == "persona_name" {
		orderCol = "u.username"
	}

	offset := (page - 1) * pageSize
	// Build args starting with only. pageSize and offset are
	// appended at the end after all WHERE-clause params, so placeholder
	// indices for LIMIT/OFFSET are correct regardless of whether search
	// is present (BUG-002 — previously pageSize/offset were in the initial
	// args, causing $2=search to receive pageSize and $3=LIMIT to receive
	// offset when search was provided).
	listArgs := []interface{}{}
	listQuery := `SELECT cr.id, cr.content_id, c.content_type,
			        COALESCE(cr.persona_payload->>'action_type', '') AS action_type,
			        c.title, left(COALESCE(c.body, ''), 240) AS body_preview,
			        COALESCE(cr.persona_payload->>'target_content_id', '') AS target_content_id,
			        cr.status, cr.created_at,
			        u.username as persona_name
			 FROM content_reviews cr
			 JOIN contents c ON c.id = cr.content_id
			 JOIN users u ON u.id = c.author_id
			 WHERE cr.source = 'persona_action' AND cr.status = 'pending' AND cr.deleted_at IS NULL`
	argIdx := 1

	if search != "" {
		listQuery += ` AND (u.username ILIKE '%' || $` + strconv.Itoa(argIdx) + ` || '%' OR c.content_type ILIKE '%' || $` + strconv.Itoa(argIdx) + ` || '%')`

		listArgs = append(listArgs, search)
		argIdx++
	}

	listQuery += ` ORDER BY ` + orderCol + ` ` + sortDir + ` LIMIT $` + strconv.Itoa(argIdx) + ` OFFSET $` + strconv.Itoa(argIdx+1)

	listArgs = append(listArgs, pageSize, offset)

	rows, err := h.database.Reader.Query(r.Context(), listQuery, listArgs...)
	if err != nil {
		errpkg.WriteJSON(w, http.StatusInternalServerError, map[string]any{
			"error": map[string]any{"code": "queue_query_failed", "message": err.Error(), "status": 500},
		})

		return
	}
	defer rows.Close()

	items := make([]QueueItem, 0, pageSize)

	for rows.Next() {
		var item QueueItem

		var reviewID, contentID pgtype.UUID
		if err := rows.Scan(&reviewID, &contentID, &item.ContentType, &item.ActionType, &item.Title, &item.BodyPreview, &item.TargetContentID, &item.Status, &item.CreatedAt, &item.PersonaName); err != nil {
			continue
		}

		item.ReviewID = reviewID.String()
		item.ContentID = contentID.String()
		items = append(items, item)
	}

	totalPages := 0
	if total > 0 {
		totalPages = (total + pageSize - 1) / pageSize
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": QueueResponse{
			Items:      items,
			Total:      total,
			Page:       page,
			PageSize:   pageSize,
			TotalPages: totalPages,
		},
	})
}

// HandleStats — GET /api/v1/admin/participation/stats
// Returns synthetic action totals (read from the Valkey global daily counter,
// BUG-005) and the global cap (read from system_settings
// participation.global_daily_cap, BUG-013).
func (h *Handlers) HandleStats(w http.ResponseWriter, r *http.Request) {
	var activePersonas int
	_ = h.database.Reader.QueryRow(r.Context(), `SELECT count(*) FROM ai_personas WHERE status = 'active'`).Scan(&activePersonas)

	// Synthetic actions today from the Valkey global daily counter
	// (jc:persona:global:{date}, §76). A SPA cannot query
	// Valkey directly (Rule 16), so the backend must return this value.
	syntheticToday := 0

	today := time.Now().UTC().Format("2006-01-02")
	if h.vk != nil {
		key := valkey.MustKey("persona:global:%s", today)
		if v, err := h.vk.Get(r.Context(), key).Int(); err == nil {
			syntheticToday = v
		}
	}

	// Global daily cap from system_settings (BUG-013 — was hardcoded 500).
	globalCap := 500
	if h.settings != nil {
		globalCap = h.settings.GetIntOr(r.Context(), "participation.global_daily_cap", 500)
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": StatsResponse{
			SyntheticActionsToday: syntheticToday,
			GlobalDailyCap:        globalCap,
			ActivePersonas:        activePersonas,
		},
	})
}

// parsePagination extracts page and page_size from the query string with
// sane defaults and bounds. page is 1-based; page_size defaults to 25 and is
// clamped to [1, 100].
func parsePagination(r *http.Request) (int, int) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 || page > 1000000 {
		page = 1
	}

	pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if pageSize < 1 {
		pageSize = 25
	}

	if pageSize > 100 {
		pageSize = 100
	}

	return page, pageSize
}

// parseSort extracts the sort column and direction from the query string,
// validating the column against an allow-list and the direction against
// asc/desc. Returns the defaults on any invalid input.
func parseSort(r *http.Request, allowed map[string]bool, defaultCol, defaultDir string) (string, string) {
	col := r.URL.Query().Get("sort")
	if !allowed[col] {
		col = defaultCol
	}

	dir := strings.ToLower(r.URL.Query().Get("dir"))
	if dir != "asc" && dir != "desc" {
		dir = defaultDir
	}

	return col, dir
}
