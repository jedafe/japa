// Package scholarships implements the Scholarship Finder surface
// (Section 73, ADR-073).
//
// Ref: japaconnect-engineering/sections/73-scholarship-finder.md
package scholarships

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/literals"
)

// literalResolver resolves {{...}} template literals in user-facing text
// fields (§14). Implemented by *literals.Catalog; nil disables resolution.
type literalResolver interface {
	ResolveFields(ctx context.Context, v any, rc literals.RenderContext)
}

// Handlers exposes the scholarship finder HTTP routes.
type Handlers struct {
	svc *Service
	lit literalResolver // nil disables literal resolution (§14)
}

// NewHandlers creates scholarship finder handlers.
func NewHandlers(svc *Service) *Handlers { return &Handlers{svc: svc} }

// SetLiteralResolver injects the template-literal catalog so scholarship
// titles/descriptions render {{...}} placeholders (§14).
func (h *Handlers) SetLiteralResolver(l literalResolver) { h.lit = l }

// resolveLiterals resolves {{...}} placeholders on a scholarship DTO or
// slice. Best-effort — failures are logged inside the resolver.
func (h *Handlers) resolveLiterals(r *http.Request, v any) {
	if literals.IsRawRequest(r) {
		return
	}

	if h.lit == nil {
		return
	}

	h.lit.ResolveFields(r.Context(), v, literals.NewRequestContext(r, ""))
}

// HandleFindScholarships searches published scholarship guides.
// GET /scholarships.
func (h *Handlers) HandleFindScholarships(w http.ResponseWriter, r *http.Request) {
	// Global killswitch (scholarship_finder.enabled, ADR-073 §73).
	if !h.svc.Enabled(r.Context()) {
		errpkg.WriteError(w, http.StatusNotFound, "scholarship_finder_disabled", "Scholarship Finder is not available")
		return
	}

	q := r.URL.Query()
	filters := ScholarshipFilters{
		Country:      q.Get("country"),
		Level:        q.Get("level"),
		Q:            q.Get("q"),
		Sort:         q.Get("sort"),
		DeadlineFrom: q.Get("deadline_from"),
		DeadlineTo:   q.Get("deadline_to"),
	}

	if v := q.Get("include_expired"); v != "" {
		filters.IncludeExpired, _ = strconv.ParseBool(v)
	}

	if v := q.Get("min_amount"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_amount", "min_amount must be a number")
			return
		}

		filters.MinAmount = f
	}

	if v := q.Get("max_amount"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_amount", "max_amount must be a number")
			return
		}

		filters.MaxAmount = f
	}

	if v := q.Get("renewable"); v != "" {
		b, _ := strconv.ParseBool(v)
		filters.Renewable = &b
	}
	// Offset pagination per conventions/api-response-format.md
	// (?page_size=N&page_offset=N). Back-compat: also accept `page` + `limit`.
	page, limit := parsePagination(r)
	filters.Page = page
	filters.Limit = limit
	pageSize := limit
	pageOffset := (page - 1) * limit

	results, total, err := h.svc.FindScholarships(r.Context(), filters)
	if err != nil {
		slog.Error("scholarships: search_failed", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "search_failed", "The server encountered an error — please try again")
		return
	}

	if results == nil {
		results = []ScholarshipResult{}
	}

	h.resolveLiterals(r, &results)

	errpkg.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"data": results,
		"meta": map[string]interface{}{
			"total":       total,
			"page_size":   pageSize,
			"page_offset": pageOffset,
		},
	})
}

// HandleScholarshipDetail returns a single scholarship guide.
// GET /scholarships/{id}.
func (h *Handlers) HandleScholarshipDetail(w http.ResponseWriter, r *http.Request) {
	// Global killswitch (scholarship_finder.enabled, ADR-073 §73).
	if !h.svc.Enabled(r.Context()) {
		errpkg.WriteError(w, http.StatusNotFound, "scholarship_finder_disabled", "Scholarship Finder is not available")
		return
	}

	// Polymorphic key: canonical /scholarship/{slug} slugs resolve alongside
	// the projection id and the legacy guide id (migration 000906).
	raw := chi.URLParam(r, "id")

	var (
		result ScholarshipResult
		err    error
	)

	var guideID pgtype.UUID
	if scanErr := guideID.Scan(raw); scanErr == nil && raw != "" {
		result, err = h.svc.GetScholarshipDetail(r.Context(), guideID)
	} else {
		result, err = h.svc.GetScholarshipDetailBySlug(r.Context(), raw)
	}

	if err != nil {
		errpkg.WriteError(w, http.StatusNotFound, "not_found", "Scholarship not found")
		return
	}

	h.resolveLiterals(r, &result)

	errpkg.WriteJSON(w, http.StatusOK, map[string]interface{}{"data": result})
}

// HandleStatuses returns the canonical saved-scholarship status options.
// GET /scholarships/statuses (Rule 16).
func (h *Handlers) HandleStatuses(w http.ResponseWriter, r *http.Request) {
	// Global killswitch (scholarship_finder.enabled, ADR-073 §73).
	if !h.svc.Enabled(r.Context()) {
		errpkg.WriteError(w, http.StatusNotFound, "scholarship_finder_disabled", "Scholarship Finder is not available")
		return
	}

	statuses := h.svc.Statuses()
	errpkg.WriteJSON(w, http.StatusOK, map[string]interface{}{"data": statuses})
}

// HandleLevels returns the distinct degree levels present on published
// scholarship guides — the option list for the finder's level filter
// (Rule 16). GET /scholarships/levels.
func (h *Handlers) HandleLevels(w http.ResponseWriter, r *http.Request) {
	// Global killswitch (scholarship_finder.enabled, ADR-073 §73).
	if !h.svc.Enabled(r.Context()) {
		errpkg.WriteError(w, http.StatusNotFound, "scholarship_finder_disabled", "Scholarship Finder is not available")
		return
	}

	levels, err := h.svc.ListLevels(r.Context())
	if err != nil {
		slog.Error("scholarships: levels_failed", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "levels_failed", "The server encountered an error — please try again")
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]interface{}{"data": levels})
}

// HandleSaveScholarship saves a scholarship to the user's tracker.
// POST /scholarships/{id}/save.
func (h *Handlers) HandleSaveScholarship(w http.ResponseWriter, r *http.Request) {
	// Auth before platform: an unauthenticated request must get 401, not 503.
	userID, ok := requireUser(w, r)
	if !ok {
		return
	}

	// Global killswitch (scholarship_finder.enabled, ADR-073 §73).
	if !h.svc.Enabled(r.Context()) {
		errpkg.WriteError(w, http.StatusNotFound, "scholarship_finder_disabled", "Scholarship Finder is not available")
		return
	}

	guideID, ok := scanUUIDParam(w, r, "id")
	if !ok {
		return
	}

	saved, err := h.svc.SaveScholarship(r.Context(), userID, guideID)
	if err != nil {
		if errors.Is(err, ErrGuideNotFound) {
			errpkg.WriteError(w, http.StatusNotFound, "guide_not_found", err.Error())
			return
		}

		errpkg.WriteError(w, http.StatusBadRequest, "save_failed", err.Error())

		return
	}

	errpkg.WriteJSON(w, http.StatusCreated, map[string]interface{}{
		"data": map[string]interface{}{
			"id":                 pgtypeUUIDString(saved.ID),
			"guide_id":           pgtypeUUIDString(saved.GuideID),
			"scholarship_id":     pgtypeUUIDString(saved.ScholarshipID),
			"status":             saved.Status,
			"remind_before_days": saved.RemindBeforeDays,
		},
	})
}

// HandleUpdateSavedScholarship updates a saved scholarship's status/notes.
// PATCH /scholarships/{id}/save.
func (h *Handlers) HandleUpdateSavedScholarship(w http.ResponseWriter, r *http.Request) {
	// Auth before platform: an unauthenticated request must get 401, not 503.
	userID, ok := requireUser(w, r)
	if !ok {
		return
	}

	// Global killswitch (scholarship_finder.enabled, ADR-073 §73).
	if !h.svc.Enabled(r.Context()) {
		errpkg.WriteError(w, http.StatusNotFound, "scholarship_finder_disabled", "Scholarship Finder is not available")
		return
	}

	guideID, ok := scanUUIDParam(w, r, "id")
	if !ok {
		return
	}

	var body struct {
		Status           string  `json:"status"`
		Notes            *string `json:"notes"`
		RemindBeforeDays *int32  `json:"remind_before_days"`
	}

	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON body")
		return
	}

	saved, err := h.svc.UpdateSavedScholarship(r.Context(), userID, guideID, body.Status, body.Notes, body.RemindBeforeDays)
	if err != nil {
		if !errors.Is(err, errpkg.ErrInvalid) {
			slog.Error("scholarships: update_failed", "error", err)
		}

		errpkg.HandleServiceError(w, err)
		return
	}

	resp, err := h.svc.SavedScholarshipResponse(r.Context(), userID, guideID)
	if err != nil {
		errpkg.WriteJSON(w, http.StatusOK, map[string]interface{}{"data": saved})
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]interface{}{"data": resp})
}

// HandleDeleteSavedScholarship removes a scholarship from the tracker.
// DELETE /scholarships/{id}/save.
func (h *Handlers) HandleDeleteSavedScholarship(w http.ResponseWriter, r *http.Request) {
	// Auth before platform: an unauthenticated request must get 401, not 503.
	userID, ok := requireUser(w, r)
	if !ok {
		return
	}

	// Global killswitch (scholarship_finder.enabled, ADR-073 §73).
	if !h.svc.Enabled(r.Context()) {
		errpkg.WriteError(w, http.StatusNotFound, "scholarship_finder_disabled", "Scholarship Finder is not available")
		return
	}

	guideID, ok := scanUUIDParam(w, r, "id")
	if !ok {
		return
	}

	if err := h.svc.DeleteSavedScholarship(r.Context(), userID, guideID); err != nil {
		if !errors.Is(err, errpkg.ErrInvalid) {
			slog.Error("scholarships: delete_failed", "error", err)
		}

		errpkg.HandleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]interface{}{"data": map[string]interface{}{"deleted": true}})
}

// HandleListSavedScholarships lists the user's saved scholarships.
// GET /scholarships/saved.
func (h *Handlers) HandleListSavedScholarships(w http.ResponseWriter, r *http.Request) {
	// Auth before platform: an unauthenticated request must get 401, not 503.
	userID, ok := requireUser(w, r)
	if !ok {
		return
	}

	// Global killswitch (scholarship_finder.enabled, ADR-073 §73).
	if !h.svc.Enabled(r.Context()) {
		errpkg.WriteError(w, http.StatusNotFound, "scholarship_finder_disabled", "Scholarship Finder is not available")
		return
	}

	status := r.URL.Query().Get("status")
	// Optional target_id filter — lets a detail page check saved state for a
	// single scholarship without paging through the whole tracker. guide_id is
	// accepted as the legacy alias; either a projection id or a guide id works.
	targetID := r.URL.Query().Get("target_id")
	if targetID == "" {
		targetID = r.URL.Query().Get("guide_id")
	}
	if targetID != "" {
		var probe pgtype.UUID
		if err := probe.Scan(targetID); err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_uuid", "Invalid target_id")
			return
		}
	}

	page, limit := parsePagination(r)

	rows, total, err := h.svc.ListSavedScholarships(r.Context(), userID, status, targetID, page, limit)
	if err != nil {
		slog.Error("scholarships: list_failed", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "list_failed", "The server encountered an error — please try again")
		return
	}

	if rows == nil {
		rows = []SavedScholarshipResponse{}
	}

	h.resolveLiterals(r, &rows)

	errpkg.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"data": rows,
		"meta": map[string]interface{}{
			"total":       total,
			"page_size":   limit,
			"page_offset": (page - 1) * limit,
		},
	})
}

// HandleAdminStatusDistribution returns admin aggregate stats
// (total_scholarships, upcoming_deadlines, reminders_sent, unique_users,
// and the per-status distribution).
// GET /admin/scholarships/stats.
func (h *Handlers) HandleAdminStatusDistribution(w http.ResponseWriter, r *http.Request) {
	// Auth before platform: an unauthenticated request must get 401, not 503.
	if _, ok := requireUser(w, r); !ok {
		return
	}

	stats, err := h.svc.AdminStats(r.Context())
	if err != nil {
		slog.Error("scholarships: stats_failed", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "stats_failed", "The server encountered an error — please try again")
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]interface{}{"data": stats})
}

// handleAdminReport runs the shared auth + pagination + report flow used by
// the admin scholarship report endpoints.
func handleAdminReport[T any](w http.ResponseWriter, r *http.Request, report func(ctx context.Context, page, limit int) ([]T, error)) {
	// Auth before platform: an unauthenticated request must get 401, not 503.
	if _, ok := requireUser(w, r); !ok {
		return
	}

	page, limit := parsePagination(r)

	rows, err := report(r.Context(), page, limit)
	if err != nil {
		slog.Error("scholarships: report_failed", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "report_failed", "The server encountered an error — please try again")
		return
	}

	if rows == nil {
		rows = []T{}
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"data": rows,
		"meta": map[string]interface{}{
			"page_size":   limit,
			"page_offset": (page - 1) * limit,
		},
	})
}

// HandleAdminTopSaved returns admin top-saved report.
// GET /admin/scholarships/top-saved.
func (h *Handlers) HandleAdminTopSaved(w http.ResponseWriter, r *http.Request) {
	handleAdminReport(w, r, h.svc.AdminTopSaved)
}

// HandleAdminUpcomingDeadlines returns admin upcoming deadlines report
// mapped to the AdminDeadlineItem shape (id, title, deadline, days_until,
// status) that the admin panel's DeadlineItem contract expects.
// GET /admin/scholarships/deadlines.
func (h *Handlers) HandleAdminUpcomingDeadlines(w http.ResponseWriter, r *http.Request) {
	handleAdminReport(w, r, h.svc.AdminDeadlines)
}

// HandleAdminReminderLog returns admin reminder delivery history.
// GET /admin/scholarships/reminder-log.
func (h *Handlers) HandleAdminReminderLog(w http.ResponseWriter, r *http.Request) {
	handleAdminReport(w, r, h.svc.AdminReminderLog)
}

// --- shared helpers ---

// scholarshipBody is the JSON payload for admin scholarship create/update.
type scholarshipBody struct {
	Title             *string         `json:"title"`
	Description       *string         `json:"description"`
	Country           *string         `json:"country"`
	University        *string         `json:"university"`
	DegreeLevel       *string         `json:"degree_level"`
	FieldsOfStudy     []string        `json:"fields_of_study"`
	EligibleCountries []string        `json:"eligible_countries"`
	Funding           json.RawMessage `json:"funding"`
	Deadline          *string         `json:"deadline"`
	ApplicationURL    *string         `json:"application_url"`
	RequiredDocuments []string        `json:"required_documents"`
	LanguageReqs      json.RawMessage `json:"language_requirements"`
	SourceURL         *string         `json:"source_url"`
	SourceType        *string         `json:"source_type"`
	TrustLevel        *int16          `json:"trust_level"`
}

// decodeScholarshipBody decodes the request body into a scholarshipBody.
func decodeScholarshipBody(r *http.Request) (*scholarshipBody, error) {
	var body scholarshipBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return nil, err
	}

	return &body, nil
}

// sanitizeScholarshipURL validates an application/source URL field. Only
// absolute http(s) URLs with a host are accepted — anything else
// (javascript:, data:, protocol-relative, bare strings) is rejected so the
// stored value is safe to render as a link.
func sanitizeScholarshipURL(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", true
	}

	if strings.HasPrefix(v, "/") && !strings.HasPrefix(v, "//") {
		return "", false
	}

	lower := strings.ToLower(v)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return "", false
	}

	if len(v) <= len("https://") {
		return "", false
	}

	host := v[strings.Index(v, "://")+3:]
	if host == "" || strings.HasPrefix(host, "/") {
		return "", false
	}

	return v, true
}

// requireScholarshipFields enforces the required create fields.
func requireScholarshipFields(w http.ResponseWriter, body *scholarshipBody) bool {
	if body.Title == nil || *body.Title == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_field", "title is required")
		return false
	}

	if body.Country == nil || *body.Country == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_field", "country is required")
		return false
	}

	return true
}

// parseScholarshipDeadline parses the optional deadline string into a pgtype.Date.
func parseScholarshipDeadline(w http.ResponseWriter, body *scholarshipBody) (pgtype.Date, bool) {
	var deadline pgtype.Date
	if body.Deadline == nil || *body.Deadline == "" {
		return deadline, true
	}

	if err := deadline.Scan(*body.Deadline); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_deadline", "Invalid deadline date format")
		return pgtype.Date{}, false
	}

	return deadline, true
}

// scholarshipGuideBody returns the guide body for the content row.
func scholarshipGuideBody(body *scholarshipBody) string {
	if body.Description != nil && *body.Description != "" {
		return *body.Description
	}

	return *body.Title
}

// normalizeScholarshipSlices normalises nil slices and empty jsonb to the
// empty defaults the NOT NULL columns require.
func normalizeScholarshipSlices(body *scholarshipBody) (fieldsOfStudy, eligibleCountries, requiredDocuments []string, funding, languageReqs json.RawMessage) {
	fieldsOfStudy = body.FieldsOfStudy
	if fieldsOfStudy == nil {
		fieldsOfStudy = []string{}
	}

	eligibleCountries = body.EligibleCountries
	if eligibleCountries == nil {
		eligibleCountries = []string{}
	}

	requiredDocuments = body.RequiredDocuments
	if requiredDocuments == nil {
		requiredDocuments = []string{}
	}

	funding = body.Funding
	if len(funding) == 0 {
		funding = json.RawMessage("{}")
	}

	languageReqs = body.LanguageReqs
	if len(languageReqs) == 0 {
		languageReqs = json.RawMessage("{}")
	}

	return fieldsOfStudy, eligibleCountries, requiredDocuments, funding, languageReqs
}

// strDeref returns the dereferenced string or the empty string.
func strDeref(p *string) string {
	if p == nil {
		return ""
	}

	return *p
}

// int16Deref returns the dereferenced int16 or zero.
func int16Deref(p *int16) int16 {
	if p == nil {
		return 0
	}

	return *p
}

// buildScholarshipCreateParams builds the sqlc params for a new scholarship row.
func buildScholarshipCreateParams(
	guideID pgtype.UUID,
	body *scholarshipBody,
	deadline pgtype.Date,
) gen.CreateScholarshipParams {
	fieldsOfStudy, eligibleCountries, requiredDocuments, funding, languageReqs := normalizeScholarshipSlices(body)

	return gen.CreateScholarshipParams{
		GuideID:              guideID,
		Title:                *body.Title,
		Description:          body.Description,
		Country:              *body.Country,
		University:           body.University,
		DegreeLevel:          body.DegreeLevel,
		FieldsOfStudy:        fieldsOfStudy,
		EligibleCountries:    eligibleCountries,
		Funding:              funding,
		Deadline:             deadline,
		ApplicationUrl:       body.ApplicationURL,
		RequiredDocuments:    requiredDocuments,
		LanguageRequirements: languageReqs,
		SourceUrl:            strDeref(body.SourceURL),
		SourceType:           strDeref(body.SourceType),
		TrustLevel:           int16Deref(body.TrustLevel),
		ConfidenceOverall:    1.0,
		VerificationStatus:   "verified",
		FreshnessScore:       100,
		OverrideSource:       "editorial",
		EditorialOverrides:   []byte("{}"),
	}
}

// applyScholarshipUpdate overlays the core scholarship fields onto the merged
// gen.UpdateScholarshipParams (fields initialised from the existing row).
func applyScholarshipUpdate(arg *gen.UpdateScholarshipParams, body *scholarshipBody) {
	if body.Title != nil {
		arg.Title = *body.Title
	}

	if body.Description != nil {
		arg.Description = body.Description
	}

	if body.Country != nil {
		arg.Country = *body.Country
	}

	if body.University != nil {
		arg.University = body.University
	}

	if body.DegreeLevel != nil {
		arg.DegreeLevel = body.DegreeLevel
	}

	if body.FieldsOfStudy != nil {
		arg.FieldsOfStudy = body.FieldsOfStudy
	}

	if body.EligibleCountries != nil {
		arg.EligibleCountries = body.EligibleCountries
	}
}

// mergeScholarshipAdminOverrides records the sparse field/value pairs an
// admin deliberately edited. Promoter re-crawls treat these values as
// authoritative; without persisting the keys, the direct admin edit updated
// the row once but remained vulnerable to the next intelligence refresh.
func mergeScholarshipAdminOverrides(existing json.RawMessage, body *scholarshipBody) json.RawMessage {
	merged := make(map[string]json.RawMessage)
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &merged)
	}

	add := func(key string, value any) {
		raw, err := json.Marshal(value)
		if err == nil {
			merged[key] = raw
		}
	}

	addStr := func(key string, value *string) {
		if value != nil {
			add(key, *value)
		}
	}

	addSlice := func(key string, value []string) {
		if value != nil {
			add(key, value)
		}
	}

	addRaw := func(key string, value json.RawMessage) {
		if len(value) > 0 {
			merged[key] = value
		}
	}

	addStr("title", body.Title)
	addStr("description", body.Description)
	addStr("country", body.Country)
	addStr("university", body.University)
	addStr("degree_level", body.DegreeLevel)
	addSlice("fields_of_study", body.FieldsOfStudy)
	addSlice("eligible_countries", body.EligibleCountries)
	addRaw("funding", body.Funding)
	addStr("deadline", body.Deadline)
	addStr("application_url", body.ApplicationURL)
	addSlice("required_documents", body.RequiredDocuments)
	addRaw("language_requirements", body.LanguageReqs)

	if len(merged) == 0 {
		return []byte(`{}`)
	}

	raw, err := json.Marshal(merged)
	if err != nil {
		return existing
	}

	return raw
}

// applyScholarshipUpdateDetails overlays the funding/deadline/document fields.
func applyScholarshipUpdateDetails(arg *gen.UpdateScholarshipParams, body *scholarshipBody) {
	if body.Funding != nil {
		arg.Funding = body.Funding
	}

	if body.Deadline != nil && *body.Deadline != "" {
		var d pgtype.Date
		if err := d.Scan(*body.Deadline); err == nil {
			arg.Deadline = d
		}
	}

	if body.ApplicationURL != nil {
		arg.ApplicationUrl = body.ApplicationURL
	}

	if body.RequiredDocuments != nil {
		arg.RequiredDocuments = body.RequiredDocuments
	}

	if body.LanguageReqs != nil {
		arg.LanguageRequirements = body.LanguageReqs
	}
}

// applyScholarshipUpdateSource overlays the source/trust metadata fields.
func applyScholarshipUpdateSource(arg *gen.UpdateScholarshipParams, body *scholarshipBody) {
	if body.SourceURL != nil && *body.SourceURL != "" {
		arg.SourceUrl = *body.SourceURL
	}

	if body.SourceType != nil && *body.SourceType != "" {
		arg.SourceType = *body.SourceType
	}

	if body.TrustLevel != nil {
		arg.TrustLevel = *body.TrustLevel
	}
}

func requireUser(w http.ResponseWriter, r *http.Request) (pgtype.UUID, bool) {
	u := auth.FromContext(r.Context())
	if u == nil || !u.UserID.Valid {
		errpkg.WriteError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return pgtype.UUID{}, false
	}

	return u.UserID, true
}

func scanUUIDParam(w http.ResponseWriter, r *http.Request, param string) (pgtype.UUID, bool) {
	raw := chi.URLParam(r, param)
	if raw == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_param", param+" is required")
		return pgtype.UUID{}, false
	}

	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_uuid", "Invalid "+param)
		return pgtype.UUID{}, false
	}

	return id, true
}

// parsePagination reads the offset-pagination convention params
// (`page_size` + `page_offset`) per conventions/api-response-format.md, with
// back-compat for the legacy `limit` + `page` (1-based) pair. Returns a
// 1-based page and a clamped page size so callers can compute
// `offset = (page-1) * limit` unchanged.
func parsePagination(r *http.Request) (int, int) {
	q := r.URL.Query()
	pageSize, _ := strconv.Atoi(q.Get("page_size"))

	if pageSize <= 0 {
		pageSize, _ = strconv.Atoi(q.Get("limit"))
	}

	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}

	maxPage := math.MaxInt32 / pageSize

	pageOffset := -1
	if raw := q.Get("page_offset"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			pageOffset = v
		}
	}
	if pageOffset < 0 {
		// Legacy back-compat: derive offset from 1-based `page` when
		// page_offset is absent (an empty page_offset parses to 0, so key
		// presence — not sign — must select the legacy branch).
		page, _ := strconv.Atoi(q.Get("page"))
		if page <= 0 {
			page = 1
		}

		if page > maxPage {
			page = maxPage
		}

		pageOffset = (page - 1) * pageSize
	} else if pageOffset > math.MaxInt32 {
		pageOffset = math.MaxInt32
	}

	page := (pageOffset / pageSize) + 1
	if page > maxPage {
		page = maxPage
	}

	return page, pageSize
}

// --- Admin CRUD handlers ---

// HandleAdminListScholarships returns a paginated, filtered list of all
// scholarships for the admin management page. Supports text search via the
// `q` query param (title/university/country) and status filter via
// `verification_status`.
//
// GET /admin/scholarships
// Requires: scholarship.manage.
func (h *Handlers) HandleAdminListScholarships(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireUser(w, r); !ok {
		return
	}

	q := r.URL.Query()
	page, limit := parsePagination(r)
	offset := safeOffset(page, limit)

	search := q.Get("q")
	status := q.Get("verification_status")
	// Geo-aware destination filter: the admin UI sends `dest` with the
	// canonical country name; it must filter rows or the filter silently
	// no-ops while the UI implies otherwise.
	dest := q.Get("dest")

	rows, err := h.svc.store.AdminListScholarships(r.Context(), gen.AdminListScholarshipsParams{
		Column1: search, Column2: status, Limit: safeInt32(limit),
		Offset: offset, Column5: dest,
	})
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "list_failed", "Failed to list scholarships")
		return
	}

	total, err := h.svc.store.AdminCountScholarships(r.Context(), gen.AdminCountScholarshipsParams{Column1: search, Column2: status, Column3: dest})
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "list_failed", "Failed to count scholarships")
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"data": rows,
		"meta": map[string]interface{}{
			"page_size":   limit,
			"page_offset": offset,
			"count":       total,
		},
	})
}

// HandleAdminCreateScholarship creates a new scholarship record. A guide
// content row (content_type='guide', guide_category='scholarship') is
// inserted first because scholarships.guide_id is NOT NULL and references
// contents(id). The scholarship projection row is then inserted with the
// guide_id pointing to the new content row.
//
// POST /admin/scholarships
// Requires: scholarship.manage.
func (h *Handlers) HandleAdminCreateScholarship(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUser(w, r)
	if !ok {
		return
	}

	body, err := decodeScholarshipBody(r)
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON body")
		return
	}

	if !requireScholarshipFields(w, body) {
		return
	}

	deadline, ok := parseScholarshipDeadline(w, body)
	if !ok {
		return
	}

	if body.ApplicationURL != nil && *body.ApplicationURL != "" {
		if _, ok := sanitizeScholarshipURL(*body.ApplicationURL); !ok {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_application_url", "application_url must be an absolute http(s) URL")
			return
		}
	}

	// Build the guide body from the description or title.
	guideBody := scholarshipGuideBody(body)
	slug := content.Slugify(*body.Title)
	hash := content.ComputeContentHash(guideBody)
	canonicalURL := strDeref(body.SourceURL)
	guideCategory := "scholarship"
	now := time.Now().UTC()

	// This path bypasses content.Service (BL-01), so the registered-
	// category check runs here explicitly rather than relying on the
	// guide_category trigger to reject the insert.
	if _, err := h.svc.store.queries.GetCustomFieldEntityTypeByValue(r.Context(), "guide_category:"+guideCategory); err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "create_failed", "Scholarship guide category is not configured")

		return
	}

	// 1. Insert the guide content row.
	contentParams := gen.CreateContentParams{
		AuthorID:        userID,
		ContentType:     "guide",
		Title:           *body.Title,
		Slug:            slug,
		Body:            guideBody,
		BodyHtml:        "<p>" + guideBody + "</p>",
		FieldValues:     []byte("{}"),
		ContentHash:     &hash,
		CanonicalUrl:    &canonicalURL,
		Status:          "published",
		Visibility:      "public",
		SeoIndexable:    true,
		ReadTimeMinutes: content.ComputeReadTime(guideBody),
		GuideCategory:   &guideCategory,
		PublishAt:       pgtype.Timestamptz{Time: now, Valid: true},
		PublishedAt:     pgtype.Timestamptz{Time: now, Valid: true},
	}

	// Guide insert + media-ref sync + scholarship projection commit
	// atomically — a failure past the first insert must not leave an
	// orphaned guide row.
	var sch gen.Scholarship
	err = db.WithTx(r.Context(), h.svc.store.pool.Writer, func(q *gen.Queries) error {
		contentRow, err := q.CreateContent(r.Context(), contentParams)
		if err != nil {
			return err
		}

		// §14: this insert bypasses content.Service, so the media-field sync
		// runs here — the guide body could carry /media/serve/ embeds.
		if err := content.SyncMediaRefs(r.Context(), q, q, contentRow.ID, content.MediaRefSource{
			ContentType:   contentParams.ContentType,
			GuideCategory: contentParams.GuideCategory,
			FieldValues:   contentParams.FieldValues,
			Body:          contentParams.Body,
			BodyHTML:      contentParams.BodyHtml,
			OgImageURL:    strDeref(contentParams.OgImageUrl),
		}); err != nil {
			return err
		}

		// 2. Insert the scholarship projection row with guide_id. The slug
		// column is NOT NULL + UNIQUE, so it is derived from the title and
		// deduplicated against existing scholarship rows.
		arg := buildScholarshipCreateParams(contentRow.ID, body, deadline)

		schSlug, err := ensureUniqueScholarshipSlug(r.Context(), q, slug)
		if err != nil {
			return err
		}

		arg.Slug = schSlug

		sch, err = q.CreateScholarship(r.Context(), arg)
		return err
	})
	if err != nil {
		if strings.Contains(err.Error(), "duplicate") {
			errpkg.WriteError(w, http.StatusConflict, "duplicate_content", "A scholarship with this content already exists")
			return
		}

		errpkg.WriteError(w, http.StatusInternalServerError, "create_failed", "Failed to create scholarship")

		return
	}

	errpkg.WriteJSON(w, http.StatusCreated, map[string]interface{}{"data": sch})
}

// HandleAdminUpdateScholarship updates an existing scholarship record.
//
// PATCH /admin/scholarships/{id}
// Requires: scholarship.manage.
func (h *Handlers) HandleAdminUpdateScholarship(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireUser(w, r); !ok {
		return
	}

	id, ok := scanUUIDParam(w, r, "id")
	if !ok {
		return
	}

	// Load existing record to merge with updates.
	existing, err := h.svc.store.AdminGetScholarship(r.Context(), id)
	if err != nil {
		errpkg.WriteError(w, http.StatusNotFound, "not_found", "Scholarship not found")
		return
	}

	body, err := decodeScholarshipBody(r)
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON body")
		return
	}

	if body.ApplicationURL != nil && *body.ApplicationURL != "" {
		if _, ok := sanitizeScholarshipURL(*body.ApplicationURL); !ok {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_application_url", "application_url must be an absolute http(s) URL")
			return
		}
	}

	// Merge: use provided values or fall back to existing.
	arg := gen.UpdateScholarshipParams{
		ID:                   id,
		Title:                existing.Title,
		Description:          existing.Description,
		Country:              existing.Country,
		CountrySpaceID:       existing.CountrySpaceID,
		University:           existing.University,
		DegreeLevel:          existing.DegreeLevel,
		FieldsOfStudy:        existing.FieldsOfStudy,
		EligibleCountries:    existing.EligibleCountries,
		Funding:              existing.Funding,
		Deadline:             existing.Deadline,
		ApplicationUrl:       existing.ApplicationUrl,
		RequiredDocuments:    existing.RequiredDocuments,
		MinimumGpa:           existing.MinimumGpa,
		LanguageRequirements: existing.LanguageRequirements,
		ConfidenceOverall:    existing.ConfidenceOverall,
		VerificationStatus:   existing.VerificationStatus,
		FreshnessScore:       existing.FreshnessScore,
		OverrideSource:       "editorial",
		EditorialOverrides:   mergeScholarshipAdminOverrides(existing.EditorialOverrides, body),
		SourceUrl:            existing.SourceUrl,
		SourceType:           existing.SourceType,
		TrustLevel:           existing.TrustLevel,
	}

	applyScholarshipUpdate(&arg, body)
	applyScholarshipUpdateDetails(&arg, body)
	applyScholarshipUpdateSource(&arg, body)

	if err := h.svc.store.AdminUpdateScholarship(r.Context(), arg); err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "update_failed", "Failed to update scholarship")
		return
	}

	// Re-fetch so the admin panel receives the updated row.
	updated, err := h.svc.store.AdminGetScholarship(r.Context(), id)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "refetch_failed", "Scholarship updated but refetch failed")
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]interface{}{"data": updated})
}

// HandleAdminDeleteScholarship deletes a scholarship record.
//
// DELETE /admin/scholarships/{id}
// Requires: scholarship.manage.
func (h *Handlers) HandleAdminDeleteScholarship(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireUser(w, r); !ok {
		return
	}

	id, ok := scanUUIDParam(w, r, "id")
	if !ok {
		return
	}

	if err := h.svc.store.AdminDeleteScholarship(r.Context(), id); err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "delete_failed", "Failed to delete scholarship")
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]interface{}{"data": "ok"})
}
