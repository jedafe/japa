// Package appointmentalert implements the Embassy Appointment Alerter
// (§91, ADR-099).
// // The package manages two tables created by migration 000327:
// monitored_embassies (admin-configured embassy booking pages that the
// Asynq worker polls for open appointment slots) and appointment_alerts
// (per-user subscriptions that fire a notification when a matching slot
// appears). This package provides the CRUD, listing, and admin config
// endpoints; the actual scraping/polling is performed by an Asynq worker
// outside this package.
// // Ref: japaconnect-engineering/sections/91-embassy-appointment-alerter.md
// //	japaconnect-engineering/adr/ADR-099-embassy-appointment-alerter.md
package appointmentalert

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Alert statuses (§91).
const (
	StatusActive  = "active"
	StatusPaused  = "paused"
	StatusFired   = "fired"
	StatusExpired = "expired"
)

// Default notification channels when none are specified.
var defaultNotificationChannels = []string{"in_app", "email"}

// Store is the data-access layer for monitored_embassies and
// appointment_alerts. It uses direct pgx queries because these are new
// tables without sqlc-generated queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates an appointment alerter store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// EmbassyRow is a row from monitored_embassies, optionally joined to
// spaces for the destination name.
type EmbassyRow struct {
	ID pgtype.UUID

	DestinationSpaceID  pgtype.UUID
	DestSpaceName       *string
	Slug                string
	Name                string
	BookingURL          string
	PollIntervalSeconds int32
	IsActive            bool
	LastPolledAt        pgtype.Timestamptz
	CreatedAt           pgtype.Timestamptz
	UpdatedAt           pgtype.Timestamptz
}

// AlertRow is a row from appointment_alerts.
type AlertRow struct {
	ID pgtype.UUID

	UserID               pgtype.UUID
	DestinationSpaceID   pgtype.UUID
	DestSpaceName        *string
	EmbassySlug          string
	VisaCategory         *string
	DateRangeStart       pgtype.Date
	DateRangeEnd         pgtype.Date
	Status               string
	LastCheckedAt        pgtype.Timestamptz
	FiredAt              pgtype.Timestamptz
	ExpiresAt            pgtype.Date
	NotificationChannels []string
	CreatedAt            pgtype.Timestamptz
	UpdatedAt            pgtype.Timestamptz
	DeletedAt            pgtype.Timestamptz
}

// ListEmbassiesFilter holds the filter parameters for listing monitored
// embassies.
type ListEmbassiesFilter struct {
	DestinationSpaceID pgtype.UUID // optional
	ActiveOnly         bool
	Limit              int32
	Offset             int32
	Search             string // optional ILIKE search on name/slug
	SortBy             string // optional: "name", "slug", "last_polled_at", "created_at"
	SortOrder          string // optional: "asc" or "desc" (default "asc")
}

// ListEmbassies returns a paginated list of monitored embassies for a
// platform, optionally filtered by destination space. When ActiveOnly is
// true only rows with is_active = true are returned.
// datePtrToDate bridges the nil-means-unchanged pointer input to sqlc's
// Valid-aware narg — a nil pointer rides as an invalid (NULL) date through
// the COALESCE arm exactly like an omitted SET clause.
func datePtrToDate(d *pgtype.Date) pgtype.Date {
	if d == nil {
		return pgtype.Date{}
	}
	return *d
}

func (s *Store) ListEmbassies(ctx context.Context, f ListEmbassiesFilter) ([]EmbassyRow, int64, error) {
	// Sort whitelist resolution exactly as the original switch — unknown
	// keys ride the name default with ASC.
	sortKey := "name"
	switch f.SortBy {
	case "name":
		sortKey = "name"
	case "slug":
		sortKey = "slug"
	case "last_polled_at":
		sortKey = "last_polled_at"
	case "created_at":
		sortKey = "created_at"
	}
	sortDir := "asc"
	if strings.EqualFold(f.SortOrder, "desc") {
		sortDir = "desc"
	}

	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	search := ""
	if f.Search != "" {
		search = "%" + f.Search + "%"
	}

	rows, err := gen.New(s.pool.Reader).ListMonitoredEmbassies(ctx, gen.ListMonitoredEmbassiesParams{
		DestSpace:  f.DestinationSpaceID,
		ActiveOnly: f.ActiveOnly,
		Search:     search,
		SortKey:    sortKey,
		SortDir:    sortDir,
		LimitRows:  limit,
		OffsetRows: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("appointmentalert: list embassies: %w", err)
	}

	out := make([]EmbassyRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, EmbassyRow{
			ID: row.ID, DestinationSpaceID: row.DestinationSpaceID, DestSpaceName: row.DestSpaceName,
			Slug: row.Slug, Name: row.Name, BookingURL: row.BookingUrl, PollIntervalSeconds: row.PollIntervalSeconds,
			IsActive: row.IsActive, LastPolledAt: row.LastPolledAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		})
	}

	total, err := gen.New(s.pool.Reader).CountMonitoredEmbassies(ctx, gen.CountMonitoredEmbassiesParams{
		DestSpace:  f.DestinationSpaceID,
		ActiveOnly: f.ActiveOnly,
		Search:     search,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("appointmentalert: count embassies: %w", err)
	}

	return out, total, nil
}

// GetEmbassyBySlug returns a single monitored embassy by its slug within
// the platform.
func (s *Store) GetEmbassyBySlug(ctx context.Context, slug string) (EmbassyRow, error) {
	row, err := gen.New(s.pool.Reader).GetEmbassyBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return EmbassyRow{}, pgx.ErrNoRows
		}

		return EmbassyRow{}, fmt.Errorf("appointmentalert: get embassy by slug: %w", err)
	}

	return EmbassyRow{
		ID: row.ID, DestinationSpaceID: row.DestinationSpaceID, DestSpaceName: row.DestSpaceName,
		Slug: row.Slug, Name: row.Name, BookingURL: row.BookingUrl, PollIntervalSeconds: row.PollIntervalSeconds,
		IsActive: row.IsActive, LastPolledAt: row.LastPolledAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}, nil
}

// CreateEmbassy inserts a new monitored_embassies row.
func (s *Store) CreateEmbassy(ctx context.Context, r EmbassyRow) (EmbassyRow, error) {
	row, err := gen.New(s.pool.Writer).CreateMonitoredEmbassy(ctx, gen.CreateMonitoredEmbassyParams{
		DestinationSpaceID:  r.DestinationSpaceID,
		Slug:                r.Slug,
		Name:                r.Name,
		BookingUrl:          r.BookingURL,
		PollIntervalSeconds: r.PollIntervalSeconds,
		IsActive:            r.IsActive,
	})
	if err != nil {
		return EmbassyRow{}, fmt.Errorf("appointmentalert: create embassy: %w", err)
	}

	return EmbassyRow{
		ID: row.ID, DestinationSpaceID: row.DestinationSpaceID,
		Slug: row.Slug, Name: row.Name, BookingURL: row.BookingUrl, PollIntervalSeconds: row.PollIntervalSeconds,
		IsActive: row.IsActive, LastPolledAt: row.LastPolledAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}, nil
}

// UpdateEmbassy updates the mutable config fields on a monitored_embassies
// row. Only non-nil/non-zero fields in the input are applied.
func (s *Store) UpdateEmbassy(ctx context.Context, id pgtype.UUID, name, bookingURL *string, pollInterval *int32, isActive *bool) (EmbassyRow, error) {
	if name == nil && bookingURL == nil && pollInterval == nil && isActive == nil {
		return s.GetEmbassyByID(ctx, id)
	}

	row, err := gen.New(s.pool.Writer).UpdateMonitoredEmbassy(ctx, gen.UpdateMonitoredEmbassyParams{
		Name:                name,
		BookingUrl:          bookingURL,
		PollIntervalSeconds: pollInterval,
		IsActive:            isActive,
		ID:                  id,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return EmbassyRow{}, pgx.ErrNoRows
		}

		return EmbassyRow{}, fmt.Errorf("appointmentalert: update embassy: %w", err)
	}

	return EmbassyRow{
		ID: row.ID, DestinationSpaceID: row.DestinationSpaceID,
		Slug: row.Slug, Name: row.Name, BookingURL: row.BookingUrl, PollIntervalSeconds: row.PollIntervalSeconds,
		IsActive: row.IsActive, LastPolledAt: row.LastPolledAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}, nil
}

// MarkEmbassyPolled sets last_polled_at = now() for the given embassy.
// The actual scraping is performed by the Asynq worker; this just records
// that a poll cycle has been triggered.
func (s *Store) MarkEmbassyPolled(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).MarkEmbassyPolled(ctx, id)
	if err != nil {
		return fmt.Errorf("appointmentalert: mark embassy polled: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ListUserAlertsFilter holds the filter parameters for a user's alerts.
type ListUserAlertsFilter struct {
	UserID pgtype.UUID
	Status string // optional: active|paused|fired|expired
	Limit  int32
	Offset int32
}

// ListUserAlerts returns a paginated list of a user's appointment alerts.
func (s *Store) ListUserAlerts(ctx context.Context, f ListUserAlertsFilter) ([]AlertRow, int64, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	rows, err := gen.New(s.pool.Reader).ListUserAppointmentAlerts(ctx, gen.ListUserAppointmentAlertsParams{
		UserID:     f.UserID,
		Status:     f.Status,
		LimitRows:  limit,
		OffsetRows: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("appointmentalert: list user alerts: %w", err)
	}

	out := make([]AlertRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, AlertRow{
			ID: row.ID, UserID: row.UserID, DestinationSpaceID: row.DestinationSpaceID, DestSpaceName: row.DestSpaceName,
			EmbassySlug: row.EmbassySlug, VisaCategory: row.VisaCategory, DateRangeStart: row.DateRangeStart, DateRangeEnd: row.DateRangeEnd,
			Status: row.Status, LastCheckedAt: row.LastCheckedAt, FiredAt: row.FiredAt, ExpiresAt: row.ExpiresAt,
			NotificationChannels: row.NotificationChannels, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, DeletedAt: row.DeletedAt,
		})
	}

	total, err := gen.New(s.pool.Reader).CountUserAppointmentAlerts(ctx, gen.CountUserAppointmentAlertsParams{
		UserID: f.UserID,
		Status: f.Status,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("appointmentalert: count user alerts: %w", err)
	}

	return out, total, nil
}

// GetAlertByID returns a single appointment alert by its PK.
func (s *Store) GetAlertByID(ctx context.Context, id pgtype.UUID) (AlertRow, error) {
	row, err := gen.New(s.pool.Reader).GetAppointmentAlertByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AlertRow{}, pgx.ErrNoRows
		}

		return AlertRow{}, fmt.Errorf("appointmentalert: get alert by id: %w", err)
	}

	return AlertRow{
		ID: row.ID, UserID: row.UserID, DestinationSpaceID: row.DestinationSpaceID, DestSpaceName: row.DestSpaceName,
		EmbassySlug: row.EmbassySlug, VisaCategory: row.VisaCategory, DateRangeStart: row.DateRangeStart, DateRangeEnd: row.DateRangeEnd,
		Status: row.Status, LastCheckedAt: row.LastCheckedAt, FiredAt: row.FiredAt, ExpiresAt: row.ExpiresAt,
		NotificationChannels: row.NotificationChannels, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, DeletedAt: row.DeletedAt,
	}, nil
}

// CreateAlert inserts a new appointment_alerts row and returns the full row.
func (s *Store) CreateAlert(ctx context.Context, r AlertRow) (AlertRow, error) {
	channels := r.NotificationChannels
	if len(channels) == 0 {
		channels = defaultNotificationChannels
	}
	status := r.Status
	if status == "" {
		status = StatusActive
	}

	row, err := gen.New(s.pool.Writer).CreateAppointmentAlert(ctx, gen.CreateAppointmentAlertParams{
		UserID:               r.UserID,
		DestinationSpaceID:   r.DestinationSpaceID,
		EmbassySlug:          r.EmbassySlug,
		VisaCategory:         r.VisaCategory,
		DateRangeStart:       r.DateRangeStart,
		DateRangeEnd:         r.DateRangeEnd,
		Status:               status,
		ExpiresAt:            r.ExpiresAt,
		NotificationChannels: channels,
	})
	if err != nil {
		return AlertRow{}, fmt.Errorf("appointmentalert: create alert: %w", err)
	}

	return AlertRow{
		ID: row.ID, UserID: row.UserID, DestinationSpaceID: row.DestinationSpaceID,
		EmbassySlug: row.EmbassySlug, VisaCategory: row.VisaCategory, DateRangeStart: row.DateRangeStart, DateRangeEnd: row.DateRangeEnd,
		Status: row.Status, LastCheckedAt: row.LastCheckedAt, FiredAt: row.FiredAt, ExpiresAt: row.ExpiresAt,
		NotificationChannels: row.NotificationChannels, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, DeletedAt: row.DeletedAt,
	}, nil
}

// UpdateAlert updates the mutable fields on an appointment_alerts row.
// Only non-nil fields in the input are applied. Returns the updated row.
func (s *Store) UpdateAlert(ctx context.Context, id pgtype.UUID, status, visaCategory *string, dateRangeStart, dateRangeEnd, expiresAt *pgtype.Date, channels []string) (AlertRow, error) {
	if status == nil && visaCategory == nil && dateRangeStart == nil && dateRangeEnd == nil && expiresAt == nil && channels == nil {
		return s.GetAlertByID(ctx, id)
	}

	row, err := gen.New(s.pool.Writer).UpdateAppointmentAlert(ctx, gen.UpdateAppointmentAlertParams{
		Status:               status,
		VisaCategory:         visaCategory,
		DateRangeStart:       datePtrToDate(dateRangeStart),
		DateRangeEnd:         datePtrToDate(dateRangeEnd),
		ExpiresAt:            datePtrToDate(expiresAt),
		NotificationChannels: channels,
		ID:                   id,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AlertRow{}, pgx.ErrNoRows
		}

		return AlertRow{}, fmt.Errorf("appointmentalert: update alert: %w", err)
	}

	return AlertRow{
		ID: row.ID, UserID: row.UserID, DestinationSpaceID: row.DestinationSpaceID,
		EmbassySlug: row.EmbassySlug, VisaCategory: row.VisaCategory, DateRangeStart: row.DateRangeStart, DateRangeEnd: row.DateRangeEnd,
		Status: row.Status, LastCheckedAt: row.LastCheckedAt, FiredAt: row.FiredAt, ExpiresAt: row.ExpiresAt,
		NotificationChannels: row.NotificationChannels, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, DeletedAt: row.DeletedAt,
	}, nil
}

// DeleteAlert soft-deletes an appointment_alerts row (Rule 11 — no hard
// delete of user content in V1 app code; only account:deletion_cleanup may
// hard-delete). Returns pgx.ErrNoRows if the row does not exist, is already
// soft-deleted, or belongs to a different platform.
func (s *Store) DeleteAlert(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).DeleteAppointmentAlert(ctx, id)
	if err != nil {
		return fmt.Errorf("appointmentalert: delete alert: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ExpireAlerts transitions all active appointment_alerts whose expires_at is
// in the past (or whose date_range_end is in the past when expires_at is
// NULL) from 'active' to 'expired'. Returns the number of rows transitioned.
// Called by the embassy:expire_checks Asynq nightly sweep (§91, ADR-099).
func (s *Store) ExpireAlerts(ctx context.Context) (int64, error) {
	cmd, err := gen.New(s.pool.Writer).ExpireAppointmentAlerts(ctx)
	if err != nil {
		return 0, fmt.Errorf("appointmentalert: expire alerts: %w", err)
	}

	return cmd, nil
}

// ListActiveAlertsByEmbassySlug returns all active (non-deleted, status =
// 'active') appointment_alerts for a given embassy_slug within a platform.
// Used by DispatchAlerts to notify users when availability is detected
// (§91, ADR-099). Only alerts whose date range covers the current date
// are returned.
func (s *Store) ListActiveAlertsByEmbassySlug(ctx context.Context, embassySlug string) ([]AlertRow, error) {
	rows, err := gen.New(s.pool.Reader).ListActiveAlertsByEmbassySlug(ctx, embassySlug)
	if err != nil {
		return nil, fmt.Errorf("appointmentalert: list active alerts by embassy slug: %w", err)
	}

	out := make([]AlertRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, AlertRow{
			ID: row.ID, UserID: row.UserID, DestinationSpaceID: row.DestinationSpaceID, DestSpaceName: row.DestSpaceName,
			EmbassySlug: row.EmbassySlug, VisaCategory: row.VisaCategory, DateRangeStart: row.DateRangeStart, DateRangeEnd: row.DateRangeEnd,
			Status: row.Status, LastCheckedAt: row.LastCheckedAt, FiredAt: row.FiredAt, ExpiresAt: row.ExpiresAt,
			NotificationChannels: row.NotificationChannels, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, DeletedAt: row.DeletedAt,
		})
	}

	return out, nil
}

// MarkAlertFired sets fired_at = now() and status = 'fired' on an active
// appointment_alert. The 24-hour pause-after-fire (ADR-099) is enforced by
// the caller: DispatchAlerts only re-fires an alert if fired_at is NULL or
// older than 24 hours. Returns pgx.ErrNoRows if the alert is not active.
func (s *Store) MarkAlertFired(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).MarkAppointmentAlertFired(ctx, id)
	if err != nil {
		return fmt.Errorf("appointmentalert: mark alert fired: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ListEmbassiesDueForPoll returns all active monitored_embassies whose
// effective poll interval has elapsed since last_polled_at (or
// last_polled_at is NULL). Used by the recurring poll scheduler to enqueue
// embassy:poll tasks at each embassy's configured interval (§91, ADR-099).
// // The effective interval is computed per-embassy: if at least one
// premium-tier user (holding the appointment_alert.premium permission) has
// an active alert for the embassy, the effective interval is
// LEAST(e.poll_interval_seconds, premiumIntervalSeconds); otherwise it is
// e.poll_interval_seconds. This gives premium users faster polling without
// per-user poll tasks (§91, ADR-099).
func (s *Store) ListEmbassiesDueForPoll(ctx context.Context, premiumIntervalSeconds int32) ([]EmbassyRow, error) {
	rows, err := gen.New(s.pool.Reader).ListEmbassiesDueForPoll(ctx, premiumIntervalSeconds)
	if err != nil {
		return nil, fmt.Errorf("appointmentalert: list embassies due for poll: %w", err)
	}

	out := make([]EmbassyRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, EmbassyRow{
			ID: row.ID, DestinationSpaceID: row.DestinationSpaceID, DestSpaceName: row.DestSpaceName,
			Slug: row.Slug, Name: row.Name, BookingURL: row.BookingUrl, PollIntervalSeconds: row.PollIntervalSeconds,
			IsActive: row.IsActive, LastPolledAt: row.LastPolledAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		})
	}

	return out, nil
}

// GetEmbassyByID returns a single monitored embassy by its PK within the
// platform. Used by PollEmbassy to load the booking_url and slug.
func (s *Store) GetEmbassyByID(ctx context.Context, id pgtype.UUID) (EmbassyRow, error) {
	row, err := gen.New(s.pool.Reader).GetEmbassyByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return EmbassyRow{}, pgx.ErrNoRows
		}

		return EmbassyRow{}, fmt.Errorf("appointmentalert: get embassy by id: %w", err)
	}

	return EmbassyRow{
		ID: row.ID, DestinationSpaceID: row.DestinationSpaceID, DestSpaceName: row.DestSpaceName,
		Slug: row.Slug, Name: row.Name, BookingURL: row.BookingUrl, PollIntervalSeconds: row.PollIntervalSeconds,
		IsActive: row.IsActive, LastPolledAt: row.LastPolledAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}, nil
}
