// Package scamalert implements the Scam Alert Board (§81, ADR-089).
// // Community-driven scam reports filed against a destination space. Reports
// enter a pending moderation queue; moderators confirm or reject them.
// Confirmed reports are publicly browsable and can be pinned to a space.
// Users can subscribe to a destination space to receive notifications when
// new confirmed scam alerts are posted.
// // Ref: japaconnect-engineering/sections/81-scam-alert-board.md
// //	japaconnect-engineering/adr/ADR-089-scam-alert-board.md
package scamalert

import (
	"context"
	"errors"
	"fmt"
	gen "github.com/jedafe/japa/internal/db/gen"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
)

// Store is the data-access layer for scam_reports and
// scam_alert_subscriptions. It uses direct pgx queries because these are
// new tables without sqlc-generated queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a scam-alert store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// ScamReport holds a single row from the scam_reports table.
type ScamReport struct {
	ID pgtype.UUID

	ReporterID            pgtype.UUID
	ScamType              string
	DestinationSpaceID    pgtype.UUID
	OriginSpaceID         pgtype.UUID
	OriginCommunity       *string
	PlatformUsed          *string
	ApproximateDate       pgtype.Date
	AmountRange           *string
	Description           string
	ReportedToAuthorities bool
	Status                string
	ModeratorNote         *string
	IsPinned              bool
	PinnedSpaceID         pgtype.UUID
	ReviewedBy            pgtype.UUID
	ReviewedAt            pgtype.Timestamptz
	// BUG-002: accused-entity linkage — the org/user/service listing the
	// report is about (prefilled by profile/org/service CTAs). Moderation
	// context only; redacted on public surfaces like reporter identity.
	SubjectType  *string // user|organization|service|other
	SubjectID    pgtype.UUID
	SubjectLabel *string // display name snapshot (org name, username, listing title)
	// PlatformRef is the external contact reference (social URL, number,
	// site URL, email). Moderation context only; redacted publicly.
	PlatformRef *string
	// BUG-012: which earlier report this was marked a duplicate of.
	DuplicateOfReportID pgtype.UUID
	// ADR-088 universal AI-generation columns.
	AiGenerated    bool
	AiModel        *string
	AiGeneratedAt  pgtype.Timestamptz
	HitlReviewedBy pgtype.UUID
	HitlReviewedAt pgtype.Timestamptz
	CreatedAt      pgtype.Timestamptz
	UpdatedAt      pgtype.Timestamptz
	DeletedAt      pgtype.Timestamptz
}

// ScamReportRow is the joined result of scam_reports + spaces (destination +
// origin) + users (reporter name), returned by list and get queries.
type ScamReportRow struct {
	ScamReport
	DestSpaceName   *string
	DestSpaceCode   *string
	OriginSpaceName *string
	OriginSpaceCode *string
	ReporterName    *string
}

func scamReportRowFromGetConfirmedScamReportRow(r gen.GetConfirmedScamReportRow) ScamReportRow {
	return ScamReportRow{
		ScamReport: ScamReport{
			ID:                    r.ID,
			ReporterID:            r.ReporterID,
			ScamType:              r.ScamType,
			DestinationSpaceID:    r.DestinationSpaceID,
			OriginSpaceID:         r.OriginSpaceID,
			OriginCommunity:       r.OriginCommunity,
			PlatformUsed:          r.PlatformUsed,
			ApproximateDate:       r.ApproximateDate,
			AmountRange:           r.AmountRange,
			Description:           r.Description,
			ReportedToAuthorities: r.ReportedToAuthorities,
			Status:                r.Status,
			ModeratorNote:         r.ModeratorNote,
			IsPinned:              r.IsPinned,
			PinnedSpaceID:         r.PinnedSpaceID,
			ReviewedBy:            r.ReviewedBy,
			ReviewedAt:            r.ReviewedAt,
			SubjectType:           r.SubjectType,
			SubjectID:             r.SubjectID,
			SubjectLabel:          r.SubjectLabel,
			PlatformRef:           r.PlatformRef,
			DuplicateOfReportID:   r.DuplicateOfReportID,
			AiGenerated:           r.AiGenerated,
			AiModel:               r.AiModel,
			AiGeneratedAt:         r.AiGeneratedAt,
			HitlReviewedBy:        r.HitlReviewedBy,
			HitlReviewedAt:        r.HitlReviewedAt,
			CreatedAt:             r.CreatedAt,
			UpdatedAt:             r.UpdatedAt,
			DeletedAt:             r.DeletedAt,
		},
		DestSpaceName:   r.DestSpaceName,
		DestSpaceCode:   r.DestSpaceCode,
		OriginSpaceName: r.OriginSpaceName,
		OriginSpaceCode: r.OriginSpaceCode,
		ReporterName:    r.ReporterName,
	}
}

func scamReportRowFromGetScamReportAnyStatusRow(r gen.GetScamReportAnyStatusRow) ScamReportRow {
	return ScamReportRow{
		ScamReport: ScamReport{
			ID:                    r.ID,
			ReporterID:            r.ReporterID,
			ScamType:              r.ScamType,
			DestinationSpaceID:    r.DestinationSpaceID,
			OriginSpaceID:         r.OriginSpaceID,
			OriginCommunity:       r.OriginCommunity,
			PlatformUsed:          r.PlatformUsed,
			ApproximateDate:       r.ApproximateDate,
			AmountRange:           r.AmountRange,
			Description:           r.Description,
			ReportedToAuthorities: r.ReportedToAuthorities,
			Status:                r.Status,
			ModeratorNote:         r.ModeratorNote,
			IsPinned:              r.IsPinned,
			PinnedSpaceID:         r.PinnedSpaceID,
			ReviewedBy:            r.ReviewedBy,
			ReviewedAt:            r.ReviewedAt,
			SubjectType:           r.SubjectType,
			SubjectID:             r.SubjectID,
			SubjectLabel:          r.SubjectLabel,
			PlatformRef:           r.PlatformRef,
			DuplicateOfReportID:   r.DuplicateOfReportID,
			AiGenerated:           r.AiGenerated,
			AiModel:               r.AiModel,
			AiGeneratedAt:         r.AiGeneratedAt,
			HitlReviewedBy:        r.HitlReviewedBy,
			HitlReviewedAt:        r.HitlReviewedAt,
			CreatedAt:             r.CreatedAt,
			UpdatedAt:             r.UpdatedAt,
			DeletedAt:             r.DeletedAt,
		},
		DestSpaceName:   r.DestSpaceName,
		DestSpaceCode:   r.DestSpaceCode,
		OriginSpaceName: r.OriginSpaceName,
		OriginSpaceCode: r.OriginSpaceCode,
		ReporterName:    r.ReporterName,
	}
}

func scamReportRowFromListConfirmedScamReportsRow(r gen.ListConfirmedScamReportsRow) ScamReportRow {
	return ScamReportRow{
		ScamReport: ScamReport{
			ID:                    r.ID,
			ReporterID:            r.ReporterID,
			ScamType:              r.ScamType,
			DestinationSpaceID:    r.DestinationSpaceID,
			OriginSpaceID:         r.OriginSpaceID,
			OriginCommunity:       r.OriginCommunity,
			PlatformUsed:          r.PlatformUsed,
			ApproximateDate:       r.ApproximateDate,
			AmountRange:           r.AmountRange,
			Description:           r.Description,
			ReportedToAuthorities: r.ReportedToAuthorities,
			Status:                r.Status,
			ModeratorNote:         r.ModeratorNote,
			IsPinned:              r.IsPinned,
			PinnedSpaceID:         r.PinnedSpaceID,
			ReviewedBy:            r.ReviewedBy,
			ReviewedAt:            r.ReviewedAt,
			SubjectType:           r.SubjectType,
			SubjectID:             r.SubjectID,
			SubjectLabel:          r.SubjectLabel,
			PlatformRef:           r.PlatformRef,
			DuplicateOfReportID:   r.DuplicateOfReportID,
			AiGenerated:           r.AiGenerated,
			AiModel:               r.AiModel,
			AiGeneratedAt:         r.AiGeneratedAt,
			HitlReviewedBy:        r.HitlReviewedBy,
			HitlReviewedAt:        r.HitlReviewedAt,
			CreatedAt:             r.CreatedAt,
			UpdatedAt:             r.UpdatedAt,
			DeletedAt:             r.DeletedAt,
		},
		DestSpaceName:   r.DestSpaceName,
		DestSpaceCode:   r.DestSpaceCode,
		OriginSpaceName: r.OriginSpaceName,
		OriginSpaceCode: r.OriginSpaceCode,
		ReporterName:    r.ReporterName,
	}
}

func scamReportRowFromAdminListScamReportsRow(r gen.AdminListScamReportsRow) ScamReportRow {
	return ScamReportRow{
		ScamReport: ScamReport{
			ID:                    r.ID,
			ReporterID:            r.ReporterID,
			ScamType:              r.ScamType,
			DestinationSpaceID:    r.DestinationSpaceID,
			OriginSpaceID:         r.OriginSpaceID,
			OriginCommunity:       r.OriginCommunity,
			PlatformUsed:          r.PlatformUsed,
			ApproximateDate:       r.ApproximateDate,
			AmountRange:           r.AmountRange,
			Description:           r.Description,
			ReportedToAuthorities: r.ReportedToAuthorities,
			Status:                r.Status,
			ModeratorNote:         r.ModeratorNote,
			IsPinned:              r.IsPinned,
			PinnedSpaceID:         r.PinnedSpaceID,
			ReviewedBy:            r.ReviewedBy,
			ReviewedAt:            r.ReviewedAt,
			SubjectType:           r.SubjectType,
			SubjectID:             r.SubjectID,
			SubjectLabel:          r.SubjectLabel,
			PlatformRef:           r.PlatformRef,
			DuplicateOfReportID:   r.DuplicateOfReportID,
			AiGenerated:           r.AiGenerated,
			AiModel:               r.AiModel,
			AiGeneratedAt:         r.AiGeneratedAt,
			HitlReviewedBy:        r.HitlReviewedBy,
			HitlReviewedAt:        r.HitlReviewedAt,
			CreatedAt:             r.CreatedAt,
			UpdatedAt:             r.UpdatedAt,
			DeletedAt:             r.DeletedAt,
		},
		DestSpaceName:   r.DestSpaceName,
		DestSpaceCode:   r.DestSpaceCode,
		OriginSpaceName: r.OriginSpaceName,
		OriginSpaceCode: r.OriginSpaceCode,
		ReporterName:    r.ReporterName,
	}
}

func scamReportRowFromListScamReportsByReporterRow(r gen.ListScamReportsByReporterRow) ScamReportRow {
	return ScamReportRow{
		ScamReport: ScamReport{
			ID:                    r.ID,
			ReporterID:            r.ReporterID,
			ScamType:              r.ScamType,
			DestinationSpaceID:    r.DestinationSpaceID,
			OriginSpaceID:         r.OriginSpaceID,
			OriginCommunity:       r.OriginCommunity,
			PlatformUsed:          r.PlatformUsed,
			ApproximateDate:       r.ApproximateDate,
			AmountRange:           r.AmountRange,
			Description:           r.Description,
			ReportedToAuthorities: r.ReportedToAuthorities,
			Status:                r.Status,
			ModeratorNote:         r.ModeratorNote,
			IsPinned:              r.IsPinned,
			PinnedSpaceID:         r.PinnedSpaceID,
			ReviewedBy:            r.ReviewedBy,
			ReviewedAt:            r.ReviewedAt,
			SubjectType:           r.SubjectType,
			SubjectID:             r.SubjectID,
			SubjectLabel:          r.SubjectLabel,
			PlatformRef:           r.PlatformRef,
			DuplicateOfReportID:   r.DuplicateOfReportID,
			AiGenerated:           r.AiGenerated,
			AiModel:               r.AiModel,
			AiGeneratedAt:         r.AiGeneratedAt,
			HitlReviewedBy:        r.HitlReviewedBy,
			HitlReviewedAt:        r.HitlReviewedAt,
			CreatedAt:             r.CreatedAt,
			UpdatedAt:             r.UpdatedAt,
			DeletedAt:             r.DeletedAt,
		},
		DestSpaceName:   r.DestSpaceName,
		DestSpaceCode:   r.DestSpaceCode,
		OriginSpaceName: r.OriginSpaceName,
		OriginSpaceCode: r.OriginSpaceCode,
		ReporterName:    r.ReporterName,
	}
}

// CreateReport inserts a new scam report in 'pending' status.
func (s *Store) CreateReport(ctx context.Context, report ScamReport) (pgtype.UUID, error) {
	id, err := gen.New(s.pool.Writer).CreateScamReport(ctx, gen.CreateScamReportParams{
		ReporterID:            report.ReporterID,
		ScamType:              report.ScamType,
		DestinationSpaceID:    report.DestinationSpaceID,
		OriginSpaceID:         report.OriginSpaceID,
		OriginCommunity:       report.OriginCommunity,
		PlatformUsed:          report.PlatformUsed,
		ApproximateDate:       report.ApproximateDate,
		AmountRange:           report.AmountRange,
		Description:           report.Description,
		ReportedToAuthorities: report.ReportedToAuthorities,
		SubjectType:           report.SubjectType,
		SubjectID:             report.SubjectID,
		SubjectLabel:          report.SubjectLabel,
		PlatformRef:           report.PlatformRef,
		AiGenerated:           report.AiGenerated,
		AiModel:               report.AiModel,
		AiGeneratedAt:         report.AiGeneratedAt,
	})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("scamalert: create report: %w", err)
	}

	return id, nil
}

// GetReport returns a single confirmed report by id (public view).
func (s *Store) GetReport(ctx context.Context, id pgtype.UUID) (ScamReportRow, error) {
	row, err := gen.New(s.pool.Reader).GetConfirmedScamReport(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ScamReportRow{}, pgx.ErrNoRows
		}

		return ScamReportRow{}, fmt.Errorf("scamalert: get report: %w", err)
	}

	return scamReportRowFromGetConfirmedScamReportRow(row), nil
}

// GetReportForUpdate returns a single non-deleted report by id, regardless of
// status. Used by the public edit path before an ownership/permission check.
func (s *Store) GetReportForUpdate(ctx context.Context, id pgtype.UUID) (ScamReportRow, error) {
	return getReportForUpdateQ(ctx, gen.New(s.pool.Reader), id)
}

// getReportForUpdateQ loads the report through any querier so write paths
// can reload inside the write transaction — a post-commit reload can error
// after the write committed, reporting failure for a write that succeeded.
func getReportForUpdateQ(ctx context.Context, q *gen.Queries, id pgtype.UUID) (ScamReportRow, error) {
	row, err := q.GetScamReportAnyStatus(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ScamReportRow{}, pgx.ErrNoRows
		}

		return ScamReportRow{}, fmt.Errorf("scamalert: get report for update: %w", err)
	}

	return scamReportRowFromGetScamReportAnyStatusRow(row), nil
}

// UpdateReport updates the editable content fields of a scam report and
// returns the refreshed row. Status, moderation metadata and ownership fields
// are not changed.
func (s *Store) UpdateReport(ctx context.Context, id pgtype.UUID, report ScamReport) (ScamReportRow, error) {
	var row ScamReportRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		rowsAffected, err := q.UpdateScamReport(ctx, gen.UpdateScamReportParams{
			ScamType:              report.ScamType,
			DestinationSpaceID:    report.DestinationSpaceID,
			OriginSpaceID:         report.OriginSpaceID,
			OriginCommunity:       report.OriginCommunity,
			PlatformUsed:          report.PlatformUsed,
			ApproximateDate:       report.ApproximateDate,
			AmountRange:           report.AmountRange,
			Description:           report.Description,
			ReportedToAuthorities: report.ReportedToAuthorities,
			ID:                    id,
		})
		if err != nil {
			return fmt.Errorf("scamalert: update report: %w", err)
		}

		if rowsAffected == 0 {
			return pgx.ErrNoRows
		}

		row, err = getReportForUpdateQ(ctx, q, id)
		return err
	})
	if err != nil {
		return ScamReportRow{}, err
	}

	return row, nil
}

// ListReportsFilter holds the filter parameters for listing confirmed reports.
type ListReportsFilter struct {
	DestinationSpaceID pgtype.UUID // optional
	ScamType           string      // optional
	Limit              int32
	Offset             int32
}

// ListReports returns a paginated, filtered list of confirmed reports.
// Only rows with status='confirmed' AND deleted_at IS NULL are returned.
func (s *Store) ListReports(ctx context.Context, f ListReportsFilter) ([]ScamReportRow, int64, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	q := gen.New(s.pool.Reader)
	rows, err := q.ListConfirmedScamReports(ctx, gen.ListConfirmedScamReportsParams{
		DestinationSpaceID: f.DestinationSpaceID,
		ScamType:           f.ScamType,
		Lim:                limit,
		Off:                offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("scamalert: list reports: %w", err)
	}

	var out []ScamReportRow
	for _, row := range rows {
		out = append(out, scamReportRowFromListConfirmedScamReportsRow(row))
	}

	total, err := q.CountConfirmedScamReports(ctx, gen.CountConfirmedScamReportsParams{
		DestinationSpaceID: f.DestinationSpaceID,
		ScamType:           f.ScamType,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("scamalert: count reports: %w", err)
	}

	return out, total, nil
}

// Subscribe inserts a scam-alert subscription for a user + destination space.
func (s *Store) Subscribe(ctx context.Context, userID, destSpaceID pgtype.UUID) error {
	err := gen.New(s.pool.Writer).SubscribeScamAlert(ctx, gen.SubscribeScamAlertParams{
		UserID:             userID,
		DestinationSpaceID: destSpaceID,
	})
	if err != nil {
		return fmt.Errorf("scamalert: subscribe: %w", err)
	}

	return nil
}

// CountrySpaceExists reports whether the given id resolves to a live
// country-level space — the geo-aware pattern (§§79–101) makes destination
// country the primary data axis, so a space at any other level (state, city,
// custom) is rejected as a report destination/origin.
func (s *Store) CountrySpaceExists(ctx context.Context, spaceID pgtype.UUID) (bool, error) {
	exists, err := gen.New(s.pool.Reader).CountrySpaceExists(ctx, spaceID)
	if err != nil {
		return false, fmt.Errorf("scamalert: country space exists: %w", err)
	}

	return exists, nil
}

// IsSubscribed returns true if the user is subscribed to scam alerts for the
// given destination space.
func (s *Store) IsSubscribed(ctx context.Context, userID, destSpaceID pgtype.UUID) (bool, error) {
	exists, err := gen.New(s.pool.Reader).IsScamAlertSubscribed(ctx, gen.IsScamAlertSubscribedParams{
		UserID:             userID,
		DestinationSpaceID: destSpaceID,
	})
	if err != nil {
		return false, fmt.Errorf("scamalert: is subscribed: %w", err)
	}

	return exists, nil
}

// Unsubscribe deletes a scam-alert subscription for a user + destination space.
func (s *Store) Unsubscribe(ctx context.Context, userID, destSpaceID pgtype.UUID) error {
	err := gen.New(s.pool.Writer).UnsubscribeScamAlert(ctx, gen.UnsubscribeScamAlertParams{
		UserID:             userID,
		DestinationSpaceID: destSpaceID,
	})
	if err != nil {
		return fmt.Errorf("scamalert: unsubscribe: %w", err)
	}

	return nil
}

// ListSubscribersByDestination returns all user IDs subscribed to scam
// alerts for the given destination space. Used by the
// scam_alert:notify_subscribers task to fan out notifications on confirm.
func (s *Store) ListSubscribersByDestination(ctx context.Context, destSpaceID pgtype.UUID) ([]pgtype.UUID, error) {
	userIDs, err := gen.New(s.pool.Reader).ListScamAlertSubscribers(ctx, destSpaceID)
	if err != nil {
		return nil, fmt.Errorf("scamalert: list subscribers: %w", err)
	}

	return userIDs, nil
}

// GetReportForNotification returns the report's destination_space_id and
// reporter_id for the notify_subscribers task. Returns pgx.ErrNoRows if
// the report does not exist or does not belong to the platform.
func (s *Store) GetReportForNotification(ctx context.Context, id pgtype.UUID) (destSpaceID, reporterID pgtype.UUID, scamType, description, status string, err error) {
	row, qerr := gen.New(s.pool.Reader).GetScamReportForNotification(ctx, id)
	if qerr != nil {
		err = qerr
		return pgtype.UUID{}, pgtype.UUID{}, "", "", "", err
	}
	destSpaceID, reporterID, scamType, description, status = row.DestinationSpaceID, row.ReporterID, row.ScamType, row.Description, row.Status

	return destSpaceID, reporterID, scamType, description, status, nil
}

// AdminListReportsFilter holds filter parameters for the admin moderation list.
type AdminListReportsFilter struct {
	Status             string      // optional: under_review|confirmed|debunked|duplicate
	DestinationSpaceID pgtype.UUID // optional
	ScamType           string      // optional
	Query              string      // optional: ?q= free-text search (ILIKE)
	Sort               string      // optional: allowlisted sort key
	Order              string      // optional: asc|desc (default desc)
	Limit              int32
	Offset             int32
}

// AdminListReports returns all reports (any status) for the moderation queue.
func (s *Store) AdminListReports(ctx context.Context, f AdminListReportsFilter) ([]ScamReportRow, int64, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	// Canonicalize the allowlisted sort into a 'col:dir' key — every input
	// produces exactly one of the ten valid keys, defaulting to
	// created_at:desc, so exactly one CASE arm always fires. Direction
	// respects f.Order even for unrecognized columns, as before.
	column := "created_at"
	switch f.Sort {
	case "scam_type", "status", "destination_space_name", "updated_at":
		column = f.Sort
	}
	dir := "desc"
	if f.Order == "asc" {
		dir = "asc"
	}
	sortKey := column + ":" + dir

	q := strings.TrimSpace(f.Query)

	qry := gen.New(s.pool.Reader)
	rows, err := qry.AdminListScamReports(ctx, gen.AdminListScamReportsParams{
		Status:             f.Status,
		DestinationSpaceID: f.DestinationSpaceID,
		ScamType:           f.ScamType,
		Q:                  q,
		SortKey:            sortKey,
		Lim:                limit,
		Off:                offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("scamalert: admin list reports: %w", err)
	}

	var out []ScamReportRow
	for _, row := range rows {
		out = append(out, scamReportRowFromAdminListScamReportsRow(row))
	}

	total, err := qry.AdminCountScamReports(ctx, gen.AdminCountScamReportsParams{
		Status:             f.Status,
		DestinationSpaceID: f.DestinationSpaceID,
		ScamType:           f.ScamType,
		Q:                  q,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("scamalert: count reports: %w", err)
	}

	return out, total, nil
}

// UpdateReportStatus updates the status of a report and stamps the reviewer.
// status must be 'confirmed', 'debunked' or 'duplicate'.
// ADR-088: the review action itself is the human-in-the-loop approval — when
// an AI-generated report is reviewed for the first time, hitl_reviewed_by /
// hitl_reviewed_at are stamped with the reviewing moderator.
func (s *Store) UpdateReportStatus(ctx context.Context, id pgtype.UUID, status, moderatorNote string, reviewerID, duplicateOf pgtype.UUID) error {
	var notePtr *string
	if moderatorNote != "" {
		notePtr = &moderatorNote
	}

	rowsAffected, err := gen.New(s.pool.Writer).UpdateScamReportStatus(ctx, gen.UpdateScamReportStatusParams{
		Status:              status,
		ModeratorNote:       notePtr,
		ReviewedBy:          reviewerID,
		DuplicateOfReportID: duplicateOf,
		ID:                  id,
	})
	if err != nil {
		return fmt.Errorf("scamalert: update report status: %w", err)
	}

	if rowsAffected == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// PinReport pins a confirmed report to a space.
func (s *Store) PinReport(ctx context.Context, id, pinnedSpaceID pgtype.UUID) error {
	rowsAffected, err := gen.New(s.pool.Writer).PinScamReport(ctx, gen.PinScamReportParams{
		PinnedSpaceID: pinnedSpaceID,
		ID:            id,
	})
	if err != nil {
		return fmt.Errorf("scamalert: pin report: %w", err)
	}

	if rowsAffected == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// UnpinReport removes the pin from a report.
func (s *Store) UnpinReport(ctx context.Context, id pgtype.UUID) error {
	rowsAffected, err := gen.New(s.pool.Writer).UnpinScamReport(ctx, id)
	if err != nil {
		return fmt.Errorf("scamalert: unpin report: %w", err)
	}

	if rowsAffected == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// SpaceExists reports whether the given id resolves to a live space (any
// level) — used to validate pin targets.
func (s *Store) SpaceExists(ctx context.Context, spaceID pgtype.UUID) (bool, error) {
	exists, err := gen.New(s.pool.Reader).SpaceExistsLive(ctx, spaceID)
	if err != nil {
		return false, fmt.Errorf("scamalert: space exists: %w", err)
	}
	return exists, nil
}

// ResetReportReview returns a report to 'under_review' and clears the
// reviewer stamps — used when a reporter edits an already-decided report so
// the changed content goes back through moderation (§81 status machine).
func (s *Store) ResetReportReview(ctx context.Context, id pgtype.UUID) error {
	err := gen.New(s.pool.Writer).ResetScamReportReview(ctx, id)
	if err != nil {
		return fmt.Errorf("scamalert: reset report review: %w", err)
	}
	return nil
}

// ListReportsByReporter returns a reporter's own reports in any status —
// powers the "My reports" surface so submitters can track review state.
func (s *Store) ListReportsByReporter(ctx context.Context, reporterID pgtype.UUID, limit, offset int32) ([]ScamReportRow, int64, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := gen.New(s.pool.Reader).ListScamReportsByReporter(ctx, gen.ListScamReportsByReporterParams{
		ReporterID: reporterID,
		Lim:        limit,
		Off:        offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("scamalert: list reports by reporter: %w", err)
	}

	var out []ScamReportRow
	for _, row := range rows {
		out = append(out, scamReportRowFromListScamReportsByReporterRow(row))
	}

	total, err := gen.New(s.pool.Reader).CountScamReportsByReporter(ctx, reporterID)
	if err != nil {
		return nil, 0, fmt.Errorf("scamalert: count own reports: %w", err)
	}
	return out, total, nil
}

// SubscriptionRow is a user's scam-alert subscription joined to its
// destination space for display.
type SubscriptionRow struct {
	DestinationSpaceID   pgtype.UUID
	DestinationSpaceName *string
	DestinationSpaceCode *string
	CreatedAt            pgtype.Timestamptz
}

// ListSubscriptionsByUser returns every scam-alert subscription a user holds,
// with destination space names for display.
func (s *Store) ListSubscriptionsByUser(ctx context.Context, userID pgtype.UUID) ([]SubscriptionRow, error) {
	rows, err := gen.New(s.pool.Reader).ListScamAlertSubscriptionsByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("scamalert: list subscriptions: %w", err)
	}

	out := make([]SubscriptionRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, SubscriptionRow{
			DestinationSpaceID:   r.DestinationSpaceID,
			DestinationSpaceName: r.Name,
			DestinationSpaceCode: r.GeoCode,
			CreatedAt:            r.CreatedAt,
		})
	}
	return out, nil
}
