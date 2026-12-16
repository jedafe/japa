// Package remittance implements the Remittance Rate Tracker (Section 74,
// ADR-075). It provides live remittance rate comparison across providers,
// historical trends, a send-amount calculator, and user-configurable rate
// alerts. The data model is a hybrid system: live provider APIs where
// available and manual admin curation as fallback.
//
// Ref: japaconnect-engineering/sections/74-remittance-tracker.md
//
//	japaconnect-engineering/adr/ADR-075-remittance-rate-tracker.md
package remittance

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Store wraps the sqlc-generated Queries for remittance operations.
// It is the data-access layer — no business logic here.
type Store struct {
	queries      *gen.Queries
	writeQueries *gen.Queries
	pool         *db.DB
}

// NewStore creates a remittance store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{
		queries:      gen.New(database.Reader),
		writeQueries: gen.New(database.Writer),
		pool:         database,
	}
}

// CreateProvider inserts a new remittance provider.
func (s *Store) CreateProvider(ctx context.Context, arg gen.CreateRemittanceProviderParams) (gen.RemittanceProvider, error) {
	if arg.IsBenchmark == nil {
		// is_benchmark is NOT NULL (migration 000780); a nil insert param
		// violates the constraint rather than falling back to the column
		// default, so normalize it here.
		f := false
		arg.IsBenchmark = &f
	}

	return s.writeQueries.CreateRemittanceProvider(ctx, arg)
}

// UpdateProvider updates a remittance provider's mutable fields.
func (s *Store) UpdateProvider(ctx context.Context, arg gen.UpdateRemittanceProviderParams) (gen.RemittanceProvider, error) {
	return s.writeQueries.UpdateRemittanceProvider(ctx, arg)
}

// GetProviderByID fetches a single provider by ID within a platform.
func (s *Store) GetProviderByID(ctx context.Context, id pgtype.UUID) (gen.RemittanceProvider, error) {
	return s.queries.GetRemittanceProviderByID(ctx,

		id,
	)
}

// MapSourcesByRecordIDs returns a map of source attribution keyed by intel record ID.
func (s *Store) MapSourcesByRecordIDs(ctx context.Context, recordIDs []pgtype.UUID) (map[string]gen.ListSourcesByRecordIDsRow, error) {
	rows, err := s.queries.ListSourcesByRecordIDs(ctx, recordIDs)
	if err != nil {
		return nil, fmt.Errorf("remittance: map sources by record ids: %w", err)
	}

	m := make(map[string]gen.ListSourcesByRecordIDsRow, len(rows))
	for _, r := range rows {
		m[r.RecordID.String()] = r
	}

	return m, nil
}

// DeleteProvider deletes a remittance provider by ID. Deletion is
// blocked while the provider still has remittance_rates rows so that historical
// rate data is not accidentally destroyed (the FK cascades on delete).
func (s *Store) DeleteProvider(ctx context.Context, id pgtype.UUID) error {
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	rateCount, err := gen.New(tx).CountRemittanceRatesByProvider(ctx, id)
	if err != nil {
		return fmt.Errorf("count dependent rates: %w", err)
	}

	if rateCount > 0 {
		return fmt.Errorf("provider has %d dependent rate(s)", rateCount)
	}

	affected, err := gen.New(tx).DeleteRemittanceProvider(ctx, id)
	if err != nil {
		return fmt.Errorf("exec: %w", err)
	}

	if affected == 0 {
		return errors.New("not found")
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}

	return nil
}

// ListProviders lists providers for a platform, optionally filtering to active only.
func (s *Store) ListProviders(ctx context.Context, activeOnly bool) ([]gen.RemittanceProvider, error) {
	return s.queries.ListRemittanceProviders(ctx,

		activeOnly,
	)
}

// ListProvidersPaginated returns a page of providers and the total count.
func (s *Store) ListProvidersPaginated(ctx context.Context, activeOnly bool, limit, offset int32) ([]gen.RemittanceProvider, int64, error) {
	rows, err := s.queries.ListRemittanceProvidersPaginated(ctx, gen.ListRemittanceProvidersPaginatedParams{
		ActiveOnly: activeOnly,
		PageLimit:  limit,
		PageOffset: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("remittance: list providers paginated: %w", err)
	}

	total, err := s.queries.CountRemittanceProviders(ctx,

		activeOnly,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("remittance: count providers: %w", err)
	}

	return rows, total, nil
}

// InsertRate inserts a new rate snapshot row.
func (s *Store) InsertRate(ctx context.Context, arg gen.InsertRemittanceRateParams) (gen.RemittanceRate, error) {
	return s.writeQueries.InsertRemittanceRate(ctx, arg)
}

// GetLatestRates returns the latest rate per active provider for a corridor.
func (s *Store) GetLatestRates(ctx context.Context, sendCurrency, receiveCurrency string) ([]gen.GetLatestRatesForCorridorRow, error) {
	return s.queries.GetLatestRatesForCorridor(ctx, gen.GetLatestRatesForCorridorParams{
		SendCurrency:    sendCurrency,
		ReceiveCurrency: receiveCurrency,
	})
}

// GetHistory returns daily best-rate aggregates for a corridor over a date range.
func (s *Store) GetHistory(ctx context.Context, sendCurrency, receiveCurrency string, fromDate time.Time) ([]gen.GetRateHistoryRow, error) {
	return s.queries.GetRateHistory(ctx, gen.GetRateHistoryParams{
		SendCurrency:    sendCurrency,
		ReceiveCurrency: receiveCurrency,
		FromDate:        pgtype.Timestamptz{Time: fromDate, Valid: true},
	})
}

// GetCorridors returns the distinct send/receive currency pairs with rate data.
func (s *Store) GetCorridors(ctx context.Context) ([]gen.GetCorridorsRow, error) {
	return s.queries.GetCorridors(ctx)
}

// CreateAlert inserts a new rate alert for a user.
func (s *Store) CreateAlert(ctx context.Context, arg gen.CreateRateAlertParams) (gen.RemittanceRateAlert, error) {
	return s.writeQueries.CreateRateAlert(ctx, arg)
}

// UpdateAlert updates a rate alert's mutable fields.
func (s *Store) UpdateAlert(ctx context.Context, arg gen.UpdateRateAlertParams) (gen.RemittanceRateAlert, error) {
	return s.writeQueries.UpdateRateAlert(ctx, arg)
}

// DeleteAlert deletes a rate alert owned by the given user.
func (s *Store) DeleteAlert(ctx context.Context, id, userID pgtype.UUID) error {
	return s.writeQueries.DeleteRateAlert(ctx, gen.DeleteRateAlertParams{
		ID:     id,
		UserID: userID,
	})
}

// GetAlertByID fetches a single alert owned by the given user.
func (s *Store) GetAlertByID(ctx context.Context, id, userID pgtype.UUID) (gen.RemittanceRateAlert, error) {
	return s.queries.GetRateAlertByID(ctx, gen.GetRateAlertByIDParams{
		ID:     id,
		UserID: userID,
	})
}

// ListUserAlerts lists a user's rate alerts, optionally filtering to active only.
func (s *Store) ListUserAlerts(ctx context.Context, userID pgtype.UUID, activeOnly bool) ([]gen.RemittanceRateAlert, error) {
	return s.queries.ListUserRateAlerts(ctx, gen.ListUserRateAlertsParams{
		UserID:     userID,
		ActiveOnly: activeOnly,
	})
}

// ListActiveAlertsForCorridor returns active alerts for a corridor that are
// eligible for notification (last_triggered_at is null or > 24h ago).
func (s *Store) ListActiveAlertsForCorridor(ctx context.Context, sendCurrency, receiveCurrency string) ([]gen.RemittanceRateAlert, error) {
	return s.queries.ListActiveAlertsForCorridor(ctx, gen.ListActiveAlertsForCorridorParams{
		SendCurrency:    sendCurrency,
		ReceiveCurrency: receiveCurrency,
	})
}

// ListAllActiveAlerts returns all active alerts for a platform that are
// eligible for notification (last_triggered_at is null or > 24h ago). Used by
// the remittance:check_alerts task to evaluate every corridor in one pass.
func (s *Store) ListAllActiveAlerts(ctx context.Context) ([]gen.RemittanceRateAlert, error) {
	return s.queries.ListAllActiveAlerts(ctx)
}

// MarkAlertTriggered sets last_triggered_at to now() for the given alert.
func (s *Store) MarkAlertTriggered(ctx context.Context, id pgtype.UUID) error {
	return s.writeQueries.MarkAlertTriggered(ctx, id)
}

// PruneOldRates deletes rate rows older than the cutoff, keeping one snapshot
// per provider per corridor per day for older data (daily downsampling).
func (s *Store) PruneOldRates(ctx context.Context, cutoffDate time.Time) error {
	return s.writeQueries.PruneOldRates(ctx,

		pgtype.Timestamptz{Time: cutoffDate, Valid: true},
	)
}

// CreateRate inserts a new remittance rate snapshot and returns the row.
func (s *Store) CreateRate(ctx context.Context, arg gen.InsertRemittanceRateParams) (gen.RemittanceRate, error) {
	return s.writeQueries.InsertRemittanceRate(ctx, arg)
}

// UpdateRateStoreInput is the data-access input for updating a remittance rate.
// Pointer/nil fields mean "leave unchanged"; non-pointer pgtype.UUID is checked
// with Valid. The float fields are converted to pgtype.Numeric before SQL.
type UpdateRateStoreInput struct {
	ProviderID      pgtype.UUID `json:"provider_id,omitempty"`
	SendCurrency    *string     `json:"send_currency,omitempty"`
	ReceiveCurrency *string     `json:"receive_currency,omitempty"`
	Rate            *float64    `json:"rate,omitempty"`
	FeeFlat         *float64    `json:"fee_flat,omitempty"`
	FeePct          *float64    `json:"fee_pct,omitempty"`
	TransferTime    *string     `json:"transfer_time,omitempty"`
	SourceURL       *string     `json:"source_url,omitempty"`
}

// GetRateByID returns a single remittance rate by id and platform.
func (s *Store) GetRateByID(ctx context.Context, id pgtype.UUID) (gen.RemittanceRate, error) {
	r, err := gen.New(s.pool.Reader).GetRemittanceRateByID(ctx, id)
	if err != nil {
		return gen.RemittanceRate{}, fmt.Errorf("remittance: get rate by id: %w", err)
	}

	return r, nil
}

// UpdateRate updates a remittance_rate row by id and platform, returning the row.
func (s *Store) UpdateRate(ctx context.Context, id pgtype.UUID, in UpdateRateStoreInput) (gen.RemittanceRate, gen.RemittanceProvider, error) {
	existing, err := s.GetRateByID(ctx, id)
	if err != nil {
		return gen.RemittanceRate{}, gen.RemittanceProvider{}, fmt.Errorf("remittance: update rate: %w", err)
	}

	providerID := existing.ProviderID
	if in.ProviderID.Valid {
		providerID = in.ProviderID
	}

	sendCurrency := existing.SendCurrency
	if in.SendCurrency != nil {
		sendCurrency = *in.SendCurrency
	}

	receiveCurrency := existing.ReceiveCurrency
	if in.ReceiveCurrency != nil {
		receiveCurrency = *in.ReceiveCurrency
	}

	transferTime := existing.TransferTime
	if in.TransferTime != nil {
		transferTime = in.TransferTime
	}

	sourceURL := existing.SourceUrl
	if in.SourceURL != nil {
		sourceURL = in.SourceURL
	}

	var rateNum, feeFlatNum, feePctNum pgtype.Numeric
	if in.Rate != nil {
		rateNum = numericFromFloat(*in.Rate)
	}
	if in.FeeFlat != nil {
		feeFlatNum = numericFromFloat(*in.FeeFlat)
	}
	if in.FeePct != nil {
		feePctNum = numericFromFloat(*in.FeePct)
	}

	var r gen.RemittanceRate
	var provider gen.RemittanceProvider
	err = db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		r, err = q.UpdateRemittanceRate(ctx, gen.UpdateRemittanceRateParams{
			ProviderID:      providerID,
			SendCurrency:    sendCurrency,
			ReceiveCurrency: receiveCurrency,
			Rate:            rateNum,
			FeeFlat:         feeFlatNum,
			FeePct:          feePctNum,
			TransferTime:    transferTime,
			SourceUrl:       sourceURL,
			ID:              id,
		})
		if err != nil {
			return fmt.Errorf("remittance: update rate: %w", err)
		}

		// The response carries the provider's display fields — read inside
		// the transaction so a transient failure rolls back instead of
		// erroring a committed update.
		provider, err = q.GetRemittanceProviderByID(ctx,
			r.ProviderID,
		)
		if err != nil {
			return fmt.Errorf("remittance: update rate: get provider: %w", err)
		}

		return nil
	})
	if err != nil {
		return gen.RemittanceRate{}, gen.RemittanceProvider{}, err
	}

	return r, provider, nil
}

// DeleteRate deletes a remittance_rate row by id and platform.
func (s *Store) DeleteRate(ctx context.Context, id pgtype.UUID) error {
	rows, err := gen.New(s.pool.Writer).DeleteRemittanceRate(ctx, id)
	if err != nil {
		return fmt.Errorf("remittance: delete rate: %w", err)
	}

	if rows == 0 {
		return errors.New("remittance: delete rate: no rows affected")
	}

	return nil
}
