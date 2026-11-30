// Package calendar — service.go orchestrates calendar entry browsing,
// submission, save/subscribe, and admin review. Feature-flagged via
// calendar.enabled system_setting (§86).
// // Ref: japaconnect-engineering/sections/86-community-calendar.md
// //	japaconnect-engineering/adr/ADR-094-community-calendar.md
package calendar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/valkey"

	"github.com/valkey-io/valkey-go/valkeycompat"
)

// Notifier is the interface used by the calendar service to dispatch
// reminder notifications. It is satisfied by *notifications.Service.
// Defined here (rather than importing notifications directly) to avoid
// an import cycle: notifications → worker → calendar.
// Ref: japaconnect-engineering/sections/35-notification-system.md.
type Notifier interface {
	CreateNotification(ctx context.Context, recipientID pgtype.UUID, nType, actorType string, actorID pgtype.UUID, subjectType string, subjectID pgtype.UUID, title, body, actionURL string) error
}

// CalendarEntryDTO is the API response shape for a calendar entry (list).
// //nolint:revive // exported: stutter naming is intentional.
type CalendarEntryDTO struct {
	ID                   string `json:"id"`
	Title                string `json:"title"`
	Description          string `json:"description,omitempty"`
	Category             string `json:"category"`
	DestinationSpaceID   string `json:"destination_space_id,omitempty"`
	DestinationSpaceName string `json:"destination_space_name,omitempty"`
	OriginSpaceID        string `json:"origin_space_id,omitempty"`
	OriginSpaceName      string `json:"origin_space_name,omitempty"`
	OccursAt             string `json:"occurs_at"`
	EndsAt               string `json:"ends_at,omitempty"`
	// Timezone is the IANA zone the wall time was entered against — render
	// occurs_at/ends_at in this zone so every viewer sees the destination-
	// local wall time (§86/ADR-094 destination-tz modeling).
	Timezone             string `json:"timezone,omitempty"`
	IsRecurring          bool   `json:"is_recurring"`
	RecurrencePattern    string `json:"recurrence_pattern,omitempty"`
	SourceURL            string `json:"source_url,omitempty"`
	Status               string `json:"status,omitempty"`
	SubmittedBy          string `json:"submitted_by,omitempty"`
	ReviewedBy           string `json:"reviewed_by,omitempty"`
	ReviewedAt           string `json:"reviewed_at,omitempty"`
	// ADR-088 universal AI content generation columns.
	AiGenerated     bool   `json:"ai_generated"`
	AiModel         string `json:"ai_model,omitempty"`
	HitlReviewedBy  string `json:"hitl_reviewed_by,omitempty"`
	AiGeneratedAt   string `json:"ai_generated_at,omitempty"`
	AiPromptHash    string `json:"ai_prompt_hash,omitempty"`
	HitlReviewedAt  string `json:"hitl_reviewed_at,omitempty"`
	HitlReviewNotes string `json:"hitl_review_notes,omitempty"`
	IsSaved         bool   `json:"is_saved,omitempty"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at,omitempty"`
}

// SubmitEntryInput is the request body for POST /calendar.
type SubmitEntryInput struct {
	Title              string `json:"title"`
	Description        string `json:"description"`
	Category           string `json:"category"`
	DestinationSpaceID string `json:"destination_space_id"`
	OriginSpaceID      string `json:"origin_space_id"`
	OccursAt           string `json:"occurs_at"`
	EndsAt             string `json:"ends_at"`
	IsRecurring        bool   `json:"is_recurring"`
	RecurrencePattern  string `json:"recurrence_pattern"`
	SourceURL          string `json:"source_url"`
}

// GenerateDraftRequest is the input for AI-generated calendar entry drafts
// (ADR-088, routed from the Content Studio).
type GenerateDraftRequest struct {
	DestinationSpaceID string `json:"destination_space_id"`
	Category           string `json:"category"`
	Prompt             string `json:"prompt"`
}

// GenerateDraftResponse is the response from Content Agent draft generation.
type GenerateDraftResponse struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	EntryID string `json:"entry_id"`
}

// SubscribeInput is the request body for POST /calendar/subscribe.
// Accepts both destination_space_id (canonical) and destination_country
// (frontend alias) for the destination field.
type SubscribeInput struct {
	DestinationSpaceID string `json:"destination_space_id"`
	DestinationCountry string `json:"destination_country"`
	Category           string `json:"category"`
}

// AdminUpdateEntryInput is the request body for PATCH /admin/calendar/:id.
// Status is the moderation transition (published|archived|unverified); the
// content fields are an optional moderation edit path — reviewers must be
// able to correct an entry before publication, because AI drafts are
// created with an empty source_url and the HITL gate (correctly) refuses
// to publish until a verifiable official source is filled in. Without this
// path AI drafts could never be published (dead-end). Any content field
// present triggers a full validated entry update BEFORE the status gate.
type AdminUpdateEntryInput struct {
	Status             string  `json:"status"`
	Reason             string  `json:"reason"`
	Title              *string `json:"title"`
	Description        *string `json:"description"`
	Category           *string `json:"category"`
	DestinationSpaceID *string `json:"destination_space_id"`
	OriginSpaceID      *string `json:"origin_space_id"`
	OccursAt           *string `json:"occurs_at"`
	EndsAt             *string `json:"ends_at"`
	IsRecurring        *bool   `json:"is_recurring"`
	RecurrencePattern  *string `json:"recurrence_pattern"`
	SourceURL          *string `json:"source_url"`
}

// HasContentEdit reports whether any moderation content field is set.
func (in AdminUpdateEntryInput) HasContentEdit() bool {
	return in.Title != nil || in.Description != nil || in.Category != nil ||
		in.DestinationSpaceID != nil || in.OriginSpaceID != nil || in.OccursAt != nil ||
		in.EndsAt != nil || in.IsRecurring != nil || in.RecurrencePattern != nil ||
		in.SourceURL != nil
}

// UpdateEntryInput is the request body for PATCH /calendar/:id.
// It mirrors SubmitEntryInput but omits immutable ownership/admin fields.
type UpdateEntryInput SubmitEntryInput

// AIDispatcher is the subset of the AI Gateway the calendar service needs
// to generate draft entries (content_generation category).
type AIDispatcher interface {
	Dispatch(ctx context.Context, category string, req ai.Request) (ai.Response, error)
}

// ErrHITLReviewRequired is returned by AdminUpdate when an AI-generated
// entry is being published without prior HITL review (ADR-088 gate).
var ErrHITLReviewRequired = errors.New("calendar: HITL review required before publishing AI-generated content")

// ErrSourceURLRequired is returned by AdminUpdate when an AI-generated
// entry with a placeholder source_url is being published (§86 requires a
// verifiable official source link).
var ErrSourceURLRequired = errors.New("calendar: a verifiable official source_url is required before publishing")

// ErrEditForbidden is returned when a user attempts to edit a calendar entry
// they do not own and they do not hold calendar.edit_any.
var ErrEditForbidden = errors.New("calendar: edit forbidden")

// ValidationError marks input-validation failures so handlers can map them to
// a 400 invalid_input envelope instead of a generic 500.
type ValidationError struct{ msg string }

func (e *ValidationError) Error() string { return e.msg }

func validationErr(format string, args ...any) error {
	return &ValidationError{msg: fmt.Sprintf(format, args...)}
}

// permissionChecker is the subset of rbac.RBAC used for edit authorization.
type permissionChecker interface {
	HasPermission(ctx context.Context, userID pgtype.UUID, permKey string) bool
}

// FeatureChecker resolves feature flag state from the feature_flags table —
// the single source of truth for feature reachability.
type FeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// Service holds the business logic for the Community Calendar.
type Service struct {
	store      *Store
	settings   *config.Settings
	checker    FeatureChecker
	notifier   Notifier
	dispatcher AIDispatcher
	rbac       permissionChecker
	vk         *valkey.Client
}

// NewService creates a calendar service.
func NewService(store *Store, settings *config.Settings) *Service {
	return &Service{store: store, settings: settings}
}

// SetNotifier injects the notification service used to dispatch calendar
// reminder notifications (§86, ADR-094). Called once at startup from
// server.go after the notification service is constructed.
func (s *Service) SetNotifier(n Notifier) {
	s.notifier = n
}

// SetDispatcher injects the AI Gateway dispatcher for draft generation.
func (s *Service) SetDispatcher(d AIDispatcher) { s.dispatcher = d }

// SetValkey injects the Valkey client used for reminder idempotency
// markers (jc:calendar:reminded:{entry}:{user}:{mark}, catalog-conventions).
// Optional: when nil (or degraded), reminder dispatch proceeds best-effort.
func (s *Service) SetValkey(vk *valkey.Client) { s.vk = vk }

// valkeyCompat returns the go-redis-compatible adapter or nil when Valkey
// is absent/degraded — reminder idempotency is best-effort either way.
func (s *Service) valkeyCompat() valkeycompat.Cmdable {
	if s.vk == nil {
		return nil
	}

	return s.vk.Redis()
}

// SetRBAC injects the permission resolver used for edit authorization
// (calendar.edit_own / calendar.edit_any).
func (s *Service) SetRBAC(r permissionChecker) { s.rbac = r }

// SetFeatureChecker injects the feature flag checker so Enabled reads the
// feature_flags table (the single source of truth for feature reachability)
// instead of system_settings. Falls back to system_settings when nil.
func (s *Service) SetFeatureChecker(c FeatureChecker) { s.checker = c }

// Enabled reads the calendar.enabled feature flag; system_settings is
// consulted only as a fallback when no checker is injected.
func (s *Service) Enabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "calendar.enabled")
	}

	if s.settings == nil {
		return false
	}

	return s.settings.GetBoolOr(ctx, "calendar.enabled", false)
}

// CategoryOption is a single allowed calendar category (§86).
// BUG-009: categories are served from the calendar.categories
// system_setting (jsonb array of {value, label}) so they are
// admin-configurable and consumed via the API (Rule 3, Rule 16).
type CategoryOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// defaultCategories is the fallback when the system_setting is not set.
var defaultCategories = []CategoryOption{
	{Value: "visa_window", Label: "Visa window"},
	{Value: "embassy_closure", Label: "Embassy closure"},
	{Value: "application_deadline", Label: "Application deadline"},
	{Value: "exam_window", Label: "Exam window"},
	{Value: "immigration_office", Label: "Immigration office"},
	{Value: "other", Label: "Other"},
}

// Categories returns the allowed calendar categories from the
// calendar.categories system_setting, falling back to the default list.
// The fallback also covers the case where the settings store is not
// fully initialised (e.g. in unit tests with a zero-value Settings).
func (s *Service) Categories(ctx context.Context) []CategoryOption {
	if s.settings == nil {
		return defaultCategories
	}

	raw, err := s.safeGetSetting(ctx, "calendar.categories")
	if err != nil || raw == "" {
		return defaultCategories
	}

	var cats []CategoryOption
	if err := json.Unmarshal([]byte(raw), &cats); err != nil || len(cats) == 0 {
		return defaultCategories
	}

	return cats
}

// safeGetSetting wraps Settings.GetSetting with a panic recover so that
// a zero-value Settings (no DB pool) returns an error instead of crashing.
// This keeps unit tests that construct NewService(nil, &config.Settings{})
// working without a full DB harness.
func (s *Service) safeGetSetting(ctx context.Context, key string) (val string, err error) {
	defer func() {
		if r := recover(); r != nil {
			val = ""
			err = fmt.Errorf("settings: panic: %v", r)
		}
	}()

	return s.settings.GetSetting(ctx, key)
}

// ValidCategory checks whether a category value is in the allowed list.
func (s *Service) ValidCategory(ctx context.Context, category string) bool {
	for _, c := range s.Categories(ctx) {
		if c.Value == category {
			return true
		}
	}

	return false
}

// List returns published calendar entries matching the given filters.
func (s *Service) List(ctx context.Context, destSpaceID, originSpaceID pgtype.UUID, category string, from, to pgtype.Timestamptz, page, limit int32, userID pgtype.UUID) ([]CalendarEntryDTO, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := (page - 1) * limit

	entries, total, err := s.store.ListEntries(ctx, ListEntriesFilter{
		DestinationSpaceID: destSpaceID,
		OriginSpaceID:      originSpaceID,
		Category:           category,
		From:               from,
		To:                 to,
		Limit:              limit,
		Offset:             offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("calendar: list: %w", err)
	}

	// Batch the per-entry is_saved lookup — a single IN query for the whole
	// page instead of an N+1 EXISTS loop.
	var saved map[string]bool

	if userID.Valid && len(entries) > 0 {
		ids := make([]pgtype.UUID, 0, len(entries))
		for _, e := range entries {
			ids = append(ids, e.ID)
		}

		saved, err = s.store.SavedEntryIDs(ctx, userID, ids)
		if err != nil {
			slog.Warn("calendar: list: failed to batch check is_saved", "error", err)

			saved = nil
		}
	}

	dtos := make([]CalendarEntryDTO, 0, len(entries))

	for _, e := range entries {
		dto := entryToDTO(e)
		if userID.Valid && saved != nil {
			dto.IsSaved = saved[e.ID.String()]
		}

		dtos = append(dtos, dto)
	}

	s.populateSpaceNames(ctx, dtos)

	return dtos, total, nil
}

// Get returns a single calendar entry by id. Published and unverified entries
// are public (ADR-094: unverified entries display a warning rather than being
// removed). Pending and archived entries are only visible to the submitter
// and to reviewers (calendar.review / calendar.edit_any).
func (s *Service) Get(ctx context.Context, id, userID pgtype.UUID) (CalendarEntryDTO, error) {
	entry, err := s.store.GetEntryAnyStatus(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CalendarEntryDTO{}, pgx.ErrNoRows
		}

		return CalendarEntryDTO{}, fmt.Errorf("calendar: get: %w", err)
	}

	public := entry.Status == "published" || entry.Status == "unverified"
	if !public {
		allowed := false
		if userID.Valid {
			allowed = entry.SubmittedBy.Valid && entry.SubmittedBy == userID
			if !allowed && s.rbac != nil {
				allowed = s.rbac.HasPermission(ctx, userID, "calendar.review") ||
					s.rbac.HasPermission(ctx, userID, "calendar.edit_any")
			}
		}

		if !allowed {
			return CalendarEntryDTO{}, pgx.ErrNoRows
		}
	}

	dto := entryToDTO(entry)

	if userID.Valid {
		saved, err := s.store.IsSaved(ctx, userID, entry.ID)
		if err != nil {
			slog.Warn("calendar: get: failed to check is_saved", "entry_id", entry.ID, "error", err)
		}

		dto.IsSaved = saved
	}

	dtos := []CalendarEntryDTO{dto}
	s.populateSpaceNames(ctx, dtos)

	return dtos[0], nil
}

// populateSpaceNames fills DestinationSpaceName / OriginSpaceName on DTOs via
// a single batch lookup against the spaces table.
func (s *Service) populateSpaceNames(ctx context.Context, dtos []CalendarEntryDTO) {
	seen := make(map[string]bool)

	var ids []pgtype.UUID

	for _, dto := range dtos {
		for _, raw := range []string{dto.DestinationSpaceID, dto.OriginSpaceID} {
			if raw == "" || seen[raw] {
				continue
			}

			var id pgtype.UUID
			if err := id.Scan(raw); err == nil {
				seen[raw] = true

				ids = append(ids, id)
			}
		}
	}

	if len(ids) == 0 {
		return
	}

	names, err := s.store.SpaceNames(ctx, ids)
	if err != nil {
		slog.Warn("calendar: failed to resolve space names", "error", err)
		return
	}

	for i := range dtos {
		if n, ok := names[dtos[i].DestinationSpaceID]; ok {
			dtos[i].DestinationSpaceName = n
		}

		if n, ok := names[dtos[i].OriginSpaceID]; ok {
			dtos[i].OriginSpaceName = n
		}
	}
}

// IsSubscribed reports whether the user is subscribed to the exact
// (destination, category) pair — used to render the list page's Subscribe
// button state.
func (s *Service) IsSubscribed(ctx context.Context, userID, destSpaceID pgtype.UUID, category string) bool {
	subscribed, err := s.store.IsSubscribed(ctx, userID, destSpaceID, category)
	if err != nil {
		slog.Warn("calendar: is subscribed failed", "error", err)
		return false
	}

	return subscribed
}

// Update edits a calendar entry's content fields. Ownership is enforced unless
// the caller holds calendar.edit_any. Status, moderation and AI provenance
// metadata are not modified by this endpoint.
func (s *Service) Update(ctx context.Context, id, callerID pgtype.UUID, input UpdateEntryInput) (CalendarEntryDTO, error) {
	existing, err := s.store.GetEntryForUpdate(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CalendarEntryDTO{}, pgx.ErrNoRows
		}

		return CalendarEntryDTO{}, fmt.Errorf("calendar: update: %w", err)
	}

	editAny := s.rbac != nil && s.rbac.HasPermission(ctx, callerID, "calendar.edit_any")
	if !editAny && (!existing.SubmittedBy.Valid || existing.SubmittedBy != callerID) {
		return CalendarEntryDTO{}, ErrEditForbidden
	}

	entry, err := s.buildEntry(ctx, SubmitEntryInput(input))
	if err != nil {
		return CalendarEntryDTO{}, err
	}

	updated, err := s.store.UpdateEntry(ctx, id, entry)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CalendarEntryDTO{}, pgx.ErrNoRows
		}

		return CalendarEntryDTO{}, fmt.Errorf("calendar: update: %w", err)
	}

	// ADR-094: publication is moderator-verified. An owner edit to a live
	// (published/unverified) entry rewrites exactly the verified content —
	// dates, source URL, category — so leaving the status untouched would
	// let anyone bypass moderation by submitting a benign entry, getting it
	// published, then editing it into something else. Owner edits reset the
	// entry to pending for re-moderation; edit_any callers are moderators
	// themselves, so their edits keep the current status.
	if !editAny && (existing.Status == "published" || existing.Status == "unverified") {
		if err := s.store.ResetStatusToPending(ctx, id); err != nil {
			slog.Warn("calendar: update: failed to reset status to pending", "entry_id", id, "error", err)
		} else {
			updated.Status = "pending"
		}
	}

	return entryToDTO(updated), nil
}

// validRecurrencePatterns is the L3 allow-list for recurrence_pattern.
// Only these patterns are accepted; anything else is rejected with
// invalid_recurrence_pattern so garbage strings never get recurring
// treatment from the staleness logic.
var validRecurrencePatterns = map[string]bool{
	"daily":   true,
	"weekly":  true,
	"monthly": true,
	"yearly":  true,
}

func isValidRecurrencePattern(pattern string) bool {
	return validRecurrencePatterns[strings.ToLower(strings.TrimSpace(pattern))]
}

// parseEntryTimestamp parses a datetime write value under the §86/ADR-094
// destination-tz contract: a full RFC3339 timestamp with an offset is an
// instant and used as-is (backward compatible with API clients that convert
// themselves), while a wall time without offset ("2006-01-02T15:04" or a
// bare date) is interpreted in the destination's timezone — the user means
// "9am in the destination", not 9am UTC or 9am in their own timezone.
func parseEntryTimestamp(v string, loc *time.Location) (pgtype.Timestamptz, error) {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return pgtype.Timestamptz{Time: t, Valid: true}, nil
	}

	if loc == nil {
		loc = time.UTC
	}

	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, v, loc); err == nil {
			return pgtype.Timestamptz{Time: t.UTC(), Valid: true}, nil
		}
	}

	return pgtype.Timestamptz{}, fmt.Errorf("invalid timestamp: %s", v)
}

// resolveEntryTimezone loads the IANA location for a timezone name, falling
// back to UTC when the name is empty or unknown — resolution data comes from
// migration 001261 country seeds and a bad value must never reject a write.
func resolveEntryLocation(tz string) *time.Location {
	if tz == "" {
		return time.UTC
	}

	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}

	return loc
}

// buildEntry validates a submit/update input and converts it into a
// CalendarEntry value. The caller is responsible for setting Status,
// SubmittedBy and ID (for update) as appropriate.
func (s *Service) buildEntry(ctx context.Context, input SubmitEntryInput) (CalendarEntry, error) {
	if input.Title == "" {
		return CalendarEntry{}, validationErr("title is required")
	}

	if input.Category == "" {
		return CalendarEntry{}, validationErr("category is required")
	}
	// BUG-009: validate category against the dynamic calendar.categories
	// system_setting list (Rule 3: no hardcoded config).
	if !s.ValidCategory(ctx, input.Category) {
		return CalendarEntry{}, validationErr("invalid category: %s", input.Category)
	}

	if input.OccursAt == "" {
		return CalendarEntry{}, validationErr("occurs_at is required")
	}
	// §86: "Every entry must include a verifiable official source link."
	if input.SourceURL == "" {
		return CalendarEntry{}, validationErr("source_url is required")
	}
	// BUG-011: validate source_url scheme is http or https to prevent
	// stored XSS via javascript:/data: URIs rendered as <a href> in the
	// frontend. Ref: japaconnect-engineering/sections/5.1-xss-prevention.md
	parsedURL, err := url.Parse(input.SourceURL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
		return CalendarEntry{}, validationErr("source_url must be a valid http or https URL")
	}

	// §86 Geo Awareness: destination country is the primary data axis —
	// every entry requires a destination (spec column is NOT NULL). The
	// destination must be resolved before the temporal fields because wall
	// times are interpreted in the destination's timezone.
	var destSpaceID pgtype.UUID

	if input.DestinationSpaceID == "" {
		return CalendarEntry{}, validationErr("destination_space_id is required")
	}

	if err := destSpaceID.Scan(input.DestinationSpaceID); err != nil {
		return CalendarEntry{}, validationErr("invalid destination_space_id: %v", err)
	}

	// §86/ADR-094 destination-tz modeling: resolve the destination's IANA
	// timezone by walking its parent chain to the country ancestor. Wall
	// times without an offset are interpreted in this zone; the zone is
	// stored on the entry so rendering converts the instant back into the
	// destination-local wall time for every viewer.
	tzName := s.store.ResolveSpaceTimezone(ctx, destSpaceID)
	loc := resolveEntryLocation(tzName)

	occursAt, err := parseEntryTimestamp(input.OccursAt, loc)
	if err != nil {
		return CalendarEntry{}, validationErr("invalid occurs_at: %v", err)
	}

	var endsAt pgtype.Timestamptz
	if input.EndsAt != "" {
		endsAt, err = parseEntryTimestamp(input.EndsAt, loc)
		if err != nil {
			return CalendarEntry{}, validationErr("invalid ends_at: %v", err)
		}
		// An end date before the start date is always a data-entry error.
		if endsAt.Valid && endsAt.Time.Before(occursAt.Time) {
			return CalendarEntry{}, validationErr("ends_at must not be before occurs_at")
		}
	}

	var originSpaceID pgtype.UUID
	if input.OriginSpaceID != "" {
		if err := originSpaceID.Scan(input.OriginSpaceID); err != nil {
			return CalendarEntry{}, validationErr("invalid origin_space_id: %v", err)
		}
	}

	entry := CalendarEntry{
		Title:              input.Title,
		Category:           input.Category,
		DestinationSpaceID: destSpaceID,
		OriginSpaceID:      originSpaceID,
		OccursAt:           occursAt,
		EndsAt:             endsAt,
		IsRecurring:        input.IsRecurring,
		Timezone:           tzName,
		SourceURL:          input.SourceURL,
	}

	if input.Description != "" {
		entry.Description = &input.Description
	}

	if input.RecurrencePattern != "" {
		if !isValidRecurrencePattern(input.RecurrencePattern) {
			return CalendarEntry{}, validationErr("recurrence_pattern must be one of: daily, weekly, monthly, yearly")
		}

		// A pattern on a non-recurring entry is contradictory data — it
		// implies recurrence treatment the staleness logic will never apply
		// (that keys off is_recurring). Store it only when recurring.
		if input.IsRecurring {
			entry.RecurrencePattern = &input.RecurrencePattern
		}
	}

	// BUG-002: compute staleness_check_due BEFORE the write. For recurring
	// entries the staleness check is due 60 days before the occurrence (§86
	// Staleness Management). Non-recurring entries get a NULL value.
	if input.IsRecurring {
		entry.StalenessCheckDue = pgtype.Timestamptz{
			Time:  occursAt.Time.AddDate(0, 0, -60),
			Valid: true,
		}
	}

	return entry, nil
}

// Submit creates a new pending calendar entry. The caller must have the
// calendar.submit permission (checked by the handler before calling).
func (s *Service) Submit(ctx context.Context, userID pgtype.UUID, input SubmitEntryInput) (string, error) {
	entry, err := s.buildEntry(ctx, input)
	if err != nil {
		return "", err
	}

	entry.Status = "pending"
	entry.SubmittedBy = userID

	entryID, err := s.store.CreateEntry(ctx, entry)
	if err != nil {
		return "", fmt.Errorf("calendar: submit: %w", err)
	}

	return entryID.String(), nil
}

// Save bookmarks a calendar entry for the given user.
func (s *Service) Save(ctx context.Context, userID, entryID pgtype.UUID) error {
	if err := s.store.SaveEntry(ctx, userID, entryID); err != nil {
		return fmt.Errorf("calendar: save: %w", err)
	}

	return nil
}

// Unsave removes a bookmarked calendar entry for the given user.
func (s *Service) Unsave(ctx context.Context, userID, entryID pgtype.UUID) error {
	if err := s.store.UnsaveEntry(ctx, userID, entryID); err != nil {
		return fmt.Errorf("calendar: unsave: %w", err)
	}

	return nil
}

// ListSaved returns the calendar entries saved by the given user.
// Used by GET /me/calendar/saved (§86 Integration: "Saved entries appear on
// the user dashboard alongside visa checklists.").
func (s *Service) ListSaved(ctx context.Context, userID pgtype.UUID, page, limit int) ([]CalendarEntryDTO, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	if page < 1 {
		page = 1
	}

	offset := (page - 1) * limit

	entries, total, err := s.store.ListSavedEntries(ctx, userID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("calendar: list saved: %w", err)
	}

	dtos := make([]CalendarEntryDTO, 0, len(entries))

	for _, e := range entries {
		dto := entryToDTO(e)
		dto.IsSaved = true
		dtos = append(dtos, dto)
	}

	s.populateSpaceNames(ctx, dtos)

	return dtos, total, nil
}

// Subscribe creates a category/destination subscription for the given user.
func (s *Service) Subscribe(ctx context.Context, userID, destSpaceID pgtype.UUID, category string) error {
	if err := s.store.Subscribe(ctx, userID, destSpaceID, category); err != nil {
		return fmt.Errorf("calendar: subscribe: %w", err)
	}

	return nil
}

// Unsubscribe removes a category/destination subscription for the given user.
func (s *Service) Unsubscribe(ctx context.Context, userID, destSpaceID pgtype.UUID, category string) error {
	if err := s.store.Unsubscribe(ctx, userID, destSpaceID, category); err != nil {
		return fmt.Errorf("calendar: unsubscribe: %w", err)
	}

	return nil
}

// AdminList returns all calendar entries (any status) for admin management.
// deleted selects the soft-delete view: "" = live only, "only" = deleted only,
// "all" = both.
func (s *Service) AdminList(ctx context.Context, destSpaceID, originSpaceID pgtype.UUID, category, status, q, deleted string, from, to pgtype.Timestamptz, sort, order string, page, limit int32) ([]CalendarEntryDTO, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := (page - 1) * limit

	entries, total, err := s.store.AdminListEntries(ctx, AdminListEntriesFilter{
		DestinationSpaceID: destSpaceID,
		OriginSpaceID:      originSpaceID,
		Category:           category,
		Status:             status,
		From:               from,
		To:                 to,
		Q:                  q,
		Deleted:            deleted,
		Sort:               sort,
		Order:              order,
		Limit:              limit,
		Offset:             offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("calendar: admin list: %w", err)
	}

	dtos := make([]CalendarEntryDTO, 0, len(entries))
	for _, e := range entries {
		dtos = append(dtos, entryToDTO(e))
	}

	s.populateSpaceNames(ctx, dtos)

	return dtos, total, nil
}

// AdminEditContent applies a moderation content correction to a calendar
// entry (calendar.review). Fields left nil in the input keep their existing
// values; provided fields are overlaid and the merged entry goes through
// the same validation as a public submit/edit (buildEntry). This is the
// moderation edit path the review queue needs to fix entries before
// publication — without it, AI drafts (created with an empty source_url)
// could never satisfy the HITL gate and be published.
func (s *Service) AdminEditContent(ctx context.Context, id pgtype.UUID, input AdminUpdateEntryInput) error {
	existing, err := s.store.GetEntryForUpdate(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("calendar: admin edit: %w", err)
	}

	// Merge: start from the existing row, overlay provided fields.
	merged := SubmitEntryInput{
		Title:       existing.Title,
		Category:    existing.Category,
		IsRecurring: existing.IsRecurring,
		SourceURL:   existing.SourceURL,
	}
	if existing.OccursAt.Valid {
		merged.OccursAt = existing.OccursAt.Time.UTC().Format(time.RFC3339)
	}

	if existing.EndsAt.Valid {
		merged.EndsAt = existing.EndsAt.Time.UTC().Format(time.RFC3339)
	}

	if existing.Description != nil {
		merged.Description = *existing.Description
	}

	if existing.DestinationSpaceID.Valid {
		merged.DestinationSpaceID = existing.DestinationSpaceID.String()
	}

	if existing.OriginSpaceID.Valid {
		merged.OriginSpaceID = existing.OriginSpaceID.String()
	}

	if existing.RecurrencePattern != nil {
		merged.RecurrencePattern = *existing.RecurrencePattern
	}

	if input.Title != nil {
		merged.Title = *input.Title
	}

	if input.Description != nil {
		merged.Description = *input.Description
	}

	if input.Category != nil {
		merged.Category = *input.Category
	}

	if input.DestinationSpaceID != nil {
		merged.DestinationSpaceID = *input.DestinationSpaceID
	}

	if input.OriginSpaceID != nil {
		merged.OriginSpaceID = *input.OriginSpaceID
	}

	if input.OccursAt != nil {
		merged.OccursAt = *input.OccursAt
	}

	if input.EndsAt != nil {
		merged.EndsAt = *input.EndsAt
	}

	if input.IsRecurring != nil {
		merged.IsRecurring = *input.IsRecurring
	}

	if input.RecurrencePattern != nil {
		merged.RecurrencePattern = *input.RecurrencePattern
	}

	if input.SourceURL != nil {
		merged.SourceURL = *input.SourceURL
	}

	entry, err := s.buildEntry(ctx, merged)
	if err != nil {
		return err
	}

	if _, err := s.store.UpdateEntry(ctx, id, entry); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("calendar: admin edit: %w", err)
	}

	return nil
}

// AdminUpdate updates the status of a calendar entry (moderator+).
// Valid statuses: published, archived, unverified.
// BUG-003 / ADR-088: AI-generated entries must pass HITL review before
// publication, and §86 requires a verifiable source_url for every published
// entry. The reason, when provided, is persisted as hitl_review_notes.
func (s *Service) AdminUpdate(ctx context.Context, id, reviewerID pgtype.UUID, status, reason string) error {
	switch status {
	case "published", "archived", "unverified":
	default:
		return fmt.Errorf("invalid status: %s", status)
	}

	row, err := s.store.GetEntryForReview(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("calendar: admin update: %w", err)
	}

	if status == "published" {
		if row.SourceUrl == "" {
			return ErrSourceURLRequired
		}

		if row.AiGenerated && !row.HitlReviewedBy.Valid {
			if reason == "" {
				return ErrHITLReviewRequired
			}
		}
	}

	if err := s.store.AdminUpdateEntry(ctx, id, reviewerID, status, reason); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("calendar: admin update: %w", err)
	}

	// When an entry is re-verified (published), reset staleness_check_due for
	// recurring entries per §86 Staleness Management.
	if status == "published" {
		if err := s.store.SetStalenessCheckDue(ctx, id); err != nil {
			slog.Warn("calendar: admin update: failed to reset staleness_check_due", "entry_id", id, "error", err)
		}
	}

	return nil
}

// AdminSoftDelete soft-deletes a calendar entry (admin+). Per Rule 11, user
// content is soft-deleted, never hard-deleted. Gated by calendar.manage.
// Ref: japaconnect-engineering/sections/86-community-calendar.md
// Ref: japaconnect-engineering/AGENTS.md Rule 11.
func (s *Service) AdminSoftDelete(ctx context.Context, id pgtype.UUID) error {
	if err := s.store.AdminSoftDeleteEntry(ctx, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("calendar: admin soft delete: %w", err)
	}

	return nil
}

// AdminHardDelete permanently removes a soft-deleted calendar entry (admin
// ?force=true — gated by admin.hard_delete). Returns pgx.ErrNoRows when
// missing and errpkg.ErrNotDeleted while live.
func (s *Service) AdminHardDelete(ctx context.Context, id pgtype.UUID) error {
	if err := s.store.AdminHardDeleteEntry(ctx, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("calendar: admin hard delete: %w", err)
	}

	return nil
}

// FlagStaleEntries is called by the calendar:staleness_check Asynq task.
// Returns the entries flipped to 'unverified' so the worker can fan
// re-verification notifications out to calendar.review holders (§86
// Staleness Management: "admin notified to re-verify").
func (s *Service) FlagStaleEntries(ctx context.Context) ([]StaleEntry, error) {
	out, err := s.store.FlagStaleEntries(ctx)
	if err != nil {
		return nil, fmt.Errorf("calendar: flag stale: %w", err)
	}

	return out, nil
}

// SendReminders is called by the calendar:send_reminders Asynq task.
// It finds published entries occurring at the 90/30/7-day marks and
// dispatches reminder notifications to subscribers per §86, ADR-094.
// Uses the notification system (§35) to create in-app + email + push
// notifications based on user preferences.
// // BUG-012: the store now pre-filters in SQL to only entries at the
// 90/30/7-day marks, so the Go loop only processes entries that are
// actually due a reminder.
func (s *Service) SendReminders(ctx context.Context) (int, error) {
	// §86, ADR-094: reminders fire at 90/30/7-day marks.
	dayMarks := []int{90, 30, 7}

	entries, err := s.store.UpcomingEntriesForReminders(ctx, dayMarks)
	if err != nil {
		return 0, fmt.Errorf("calendar: send reminders: %w", err)
	}

	dispatched := 0

	for _, e := range entries {
		// Calculate whole CALENDAR days until the event for the notification
		// body in the ENTRY's timezone — the same zone the SQL window matched
		// against, so daysUntil is always the exact day-mark that fired (and
		// keys the idempotency marker below). UTC-anchored math would
		// undercount by a day for destinations ahead of Greenwich.
		loc := resolveEntryLocation(e.Timezone)
		now := time.Now().In(loc)
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		occursLocal := e.OccursAt.Time.In(loc)
		occursDay := time.Date(occursLocal.Year(), occursLocal.Month(), occursLocal.Day(), 0, 0, 0, 0, loc)

		daysUntil := int(occursDay.Sub(today).Hours() / 24)
		if daysUntil < 0 {
			daysUntil = 0
		}

		// Query subscribers for this entry's destination+category.
		subscribers, err := s.store.SubscribersForEntry(ctx, e)
		if err != nil {
			slog.Warn("calendar: failed to get subscribers for reminder", "entry_id", e.ID.String(), "error", err)
			continue
		}

		if len(subscribers) == 0 {
			continue
		}

		title := "Upcoming event: " + e.Title
		body := fmt.Sprintf("A calendar event you subscribed to is happening in %d days (on %s).",
			daysUntil, e.OccursAt.Time.UTC().Format("2006-01-02"))
		actionURL := "/calendar/" + e.ID.String()

		for _, userID := range subscribers {
			if s.notifier == nil {
				break
			}

			// Guide §10 idempotency: a same-day retry or manual re-run of the
			// task must not re-notify. Check-then-dispatch-then-mark per
			// (entry, user, day-mark) — the mark can only match on one
			// calendar day ever, so a 48h TTL is ample. The marker must be
			// written AFTER a successful dispatch, never before: reserving
			// it up front would convert a transient CreateNotification
			// failure into a permanently lost reminder (the retry would skip
			// the user). The check-then-set race between concurrent runs is
			// benign by comparison — its failure mode is a duplicate, the
			// same behaviour as having no marker at all.
			rdb := s.valkeyCompat()
			markKey := valkey.MustKey("calendar:reminded:%s:%s:%d", e.ID.String(), userID.String(), daysUntil)
			if rdb != nil {
				exists, gerr := rdb.Exists(ctx, markKey).Result()
				if gerr != nil {
					slog.Warn("calendar: reminder idempotency check failed, dispatching anyway", "entry_id", e.ID.String(), "user_id", userID.String(), "error", gerr)
				} else if exists > 0 {
					continue
				}
			}

			if err := s.notifier.CreateNotification(
				ctx,

				userID,
				"calendar_reminder",
				"system",
				pgtype.UUID{},
				"calendar_entry",
				e.ID,
				title,
				body,
				actionURL,
			); err != nil {
				slog.Warn("calendar: failed to dispatch reminder notification", "entry_id", e.ID.String(), "user_id", userID.String(), "error", err)
				continue
			}

			if rdb != nil {
				if _, serr := rdb.SetNX(ctx, markKey, "1", 48*time.Hour).Result(); serr != nil {
					slog.Warn("calendar: reminder idempotency marker write failed", "entry_id", e.ID.String(), "user_id", userID.String(), "error", serr)
				}
			}

			dispatched++
		}
	}

	return dispatched, nil
}

// entryToDTO converts a CalendarEntry to a CalendarEntryDTO.
func entryToDTO(e CalendarEntry) CalendarEntryDTO {
	dto := CalendarEntryDTO{
		ID:          e.ID.String(),
		Title:       e.Title,
		Category:    e.Category,
		IsRecurring: e.IsRecurring,
		Status:      e.Status,
		OccursAt:    formatTs(e.OccursAt),
		Timezone:    e.Timezone,
		CreatedAt:   formatTs(e.CreatedAt),
		// ADR-088 AI generation columns.
		AiGenerated: e.AiGenerated,
	}
	if e.Description != nil {
		dto.Description = *e.Description
	}

	if e.DestinationSpaceID.Valid {
		dto.DestinationSpaceID = e.DestinationSpaceID.String()
	}

	if e.OriginSpaceID.Valid {
		dto.OriginSpaceID = e.OriginSpaceID.String()
	}

	if e.RecurrencePattern != nil {
		dto.RecurrencePattern = *e.RecurrencePattern
	}

	dto.SourceURL = e.SourceURL
	if e.SubmittedBy.Valid {
		dto.SubmittedBy = e.SubmittedBy.String()
	}

	if e.ReviewedBy.Valid {
		dto.ReviewedBy = e.ReviewedBy.String()
	}

	if e.AiModel != nil {
		dto.AiModel = *e.AiModel
	}

	if e.HitlReviewedBy.Valid {
		dto.HitlReviewedBy = e.HitlReviewedBy.String()
	}

	if e.AiPromptHash != nil {
		dto.AiPromptHash = *e.AiPromptHash
	}

	if e.HitlReviewNotes != nil {
		dto.HitlReviewNotes = *e.HitlReviewNotes
	}

	dto.EndsAt = formatTs(e.EndsAt)
	dto.ReviewedAt = formatTs(e.ReviewedAt)
	dto.AiGeneratedAt = formatTs(e.AiGeneratedAt)
	dto.HitlReviewedAt = formatTs(e.HitlReviewedAt)
	dto.UpdatedAt = formatTs(e.UpdatedAt)

	return dto
}

// formatTs renders a pgtype.Timestamptz as RFC 3339 UTC, or "" if NULL.
func formatTs(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}

	return t.Time.UTC().Format(time.RFC3339)
}

// parseTimestamp parses an RFC 3339 string or a date-only "2006-01-02" into a
// pgtype.Timestamptz. Date-only values are interpreted as midnight UTC —
// frontend <input type="date"> filters emit this format (§86 occurs_at is a
// calendar date, not a timestamp).
func parseTimestamp(s string) (pgtype.Timestamptz, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return pgtype.Timestamptz{Time: t, Valid: true}, nil
	}

	if t, err := time.Parse("2006-01-02", s); err == nil {
		return pgtype.Timestamptz{Time: t.UTC(), Valid: true}, nil
	}

	return pgtype.Timestamptz{}, fmt.Errorf("invalid timestamp: %s", s)
}

// isDateOnly reports whether the value used date-only ("2006-01-02") syntax.
func isDateOnly(s string) bool {
	return len(s) == len("2006-01-02")
}

// GenerateDraft creates a calendar entry draft via the Content Agent (§86,
// ADR-088). The draft is inserted with status='pending', then stamped with
// ai_generated=true, ai_model='content_agent_v1'. It requires HITL approval
// before publication. Admin-only (community_calendar.manage permission).
// // When an AI dispatcher is wired (SetDispatcher), the method calls the AI
// Gateway via the "content_generation" category. If the dispatcher is nil,
// the draft is still created with the prompt as description so a reviewer
// can fill it manually (graceful degradation).
func (s *Service) GenerateDraft(ctx context.Context, input GenerateDraftRequest) (GenerateDraftResponse, error) {
	if input.DestinationSpaceID == "" {
		return GenerateDraftResponse{}, errors.New("destination_space_id is required")
	}

	var destSpaceID pgtype.UUID
	if err := destSpaceID.Scan(input.DestinationSpaceID); err != nil {
		return GenerateDraftResponse{}, fmt.Errorf("invalid destination_space_id: %w", err)
	}

	category := input.Category
	if category == "" || !s.ValidCategory(ctx, category) {
		category = "other"
	}

	// Build the prompt sent to the Content Agent.
	prompt := input.Prompt
	if prompt == "" {
		prompt = fmt.Sprintf(
			"Generate a community calendar entry for destination_space_id=%s, category=%s. Include title, description, date, and source URL.",
			input.DestinationSpaceID, category,
		)
	}

	// ai_prompt_hash = SHA256(prompt) for audit traceability.
	sum := sha256.Sum256([]byte(prompt))
	promptHash := hex.EncodeToString(sum[:])

	// Call the AI Gateway when a dispatcher is wired.
	description := prompt
	title := "AI Draft: " + category

	if s.dispatcher != nil {
		resp, aiErr := s.dispatcher.Dispatch(ctx, "content_generation", ai.Request{
			Category: "content_generation",
			Payload: map[string]any{
				"prompt": prompt,

				"guide_type": "calendar_entry",
			},
		})
		if aiErr != nil {
			return GenerateDraftResponse{}, fmt.Errorf("calendar: AI generation failed: %w", aiErr)
		}

		if text, ok := resp.Raw["text"].(string); ok {
			description = text
		} else if text, ok := resp.Raw["content"].(string); ok {
			description = text
		} else if text, ok := resp.Raw["output"].(string); ok {
			description = text
		}

		slog.Info("calendar: AI Gateway generated draft", "destination_space_id", input.DestinationSpaceID, "category", category, "prompt_hash", promptHash)
	}

	descPtr := &description
	// Create the calendar entry with status='pending'.
	// BUG-005: use an empty source_url for AI drafts — the reviewer must
	// fill in the real verifiable official source URL before publication.
	// The AdminUpdate HITL gate (BUG-003/BUG-005) blocks publishing AI
	// entries with an empty or placeholder source_url.
	entryID, err := s.store.CreateEntry(ctx, CalendarEntry{
		Title:              title,
		Description:        descPtr,
		Category:           category,
		DestinationSpaceID: destSpaceID,
		SourceURL:          "",
		Status:             "pending",
	})
	if err != nil {
		return GenerateDraftResponse{}, fmt.Errorf("calendar: generate draft: %w", err)
	}

	// Stamp the AI provenance columns (CreateEntry doesn't set them).
	// BUG-004: pass ai_prompt_hash for audit reproducibility (ADR-088).
	aiModel := "content_agent_v1"
	if err := s.store.MarkAIGenerated(ctx, entryID, aiModel, promptHash); err != nil {
		slog.Warn("calendar: mark ai generated failed, draft remains", "entry_id", entryID, "error", err)
	}

	return GenerateDraftResponse{
		Status:  "accepted",
		Message: "Content Agent draft created in 'pending' status. Review and approve to publish.",
		EntryID: entryID.String(),
	}, nil
}
