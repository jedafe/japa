package stablecoin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
)

func domainTipSettlement(r gen.StablecoinTipSettlement) *BackedTipSettlement {
	out := &BackedTipSettlement{
		TipID: uuidStr(r.TipID), RecipientUserID: uuidStr(r.RecipientUserID), WalletID: uuidStr(r.WalletID),
		Chain: r.Chain, Asset: r.Asset, AmountMinor: r.AmountMinor, TransferMinor: r.TransferMinor,
		RecoveryMinor: r.RecoveryMinor, Status: r.Status, CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time,
	}
	if r.TxSignature != nil {
		out.TxSignature = *r.TxSignature
	}
	return out
}

func domainRecoveryCase(r gen.StablecoinRecoveryCase) *RecoveryCase {
	out := &RecoveryCase{
		ID: uuidStr(r.ID), UserID: uuidStr(r.UserID), SourceType: r.SourceType, SourceID: uuidStr(r.SourceID),
		Chain: r.Chain, Asset: r.Asset, AmountMinor: r.AmountMinor, RecoveredMinor: r.RecoveredMinor,
		Status: r.Status, Reason: r.Reason, Metadata: r.Metadata, CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time,
	}
	out.RemainingMinor = r.AmountMinor - r.RecoveredMinor
	if r.PaymentID.Valid {
		out.PaymentID = uuidStr(r.PaymentID)
	}
	if r.ResolvedBy.Valid {
		out.ResolvedBy = uuidStr(r.ResolvedBy)
	}
	if r.ResolvedAt.Valid {
		t := r.ResolvedAt.Time
		out.ResolvedAt = &t
	}
	if r.ResolutionNote != nil {
		out.ResolutionNote = *r.ResolutionNote
	}
	return out
}

func domainRecoveryApplication(r gen.StablecoinRecoveryApplication) RecoveryApplication {
	out := RecoveryApplication{
		ID: uuidStr(r.ID), CaseID: uuidStr(r.CaseID), SourceType: r.SourceType, SourceID: uuidStr(r.SourceID),
		AmountMinor: r.AmountMinor, Status: r.Status, CreatedAt: r.CreatedAt.Time,
	}
	if r.AppliedAt.Valid {
		t := r.AppliedAt.Time
		out.AppliedAt = &t
	}
	return out
}

// PrepareTipSettlement creates the exact settlement plan and reserved
// recovery applications atomically. The external send happens only after
// this commit; retries reuse the row and therefore never re-plan netting.
func (st *Store) PrepareTipSettlement(ctx context.Context, in PrepareTipSettlementInput) (*BackedTipSettlement, error) {
	if st.pool == nil {
		return nil, ErrRecoveryStoreUnavailable
	}
	tx, err := st.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("stablecoin: begin settlement plan: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := st.q.WithTx(tx)

	lockKey := "stablecoin:recovery:" + in.RecipientUserID.String()
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", lockKey); err != nil {
		return nil, fmt.Errorf("stablecoin: recovery lock: %w", err)
	}
	if existing, err := qtx.GetStablecoinTipSettlement(ctx, in.TipID); err == nil {
		if cerr := tx.Commit(ctx); cerr != nil {
			return nil, cerr
		}
		return domainTipSettlement(existing), nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("stablecoin: existing settlement: %w", err)
	}

	cases, err := qtx.ListOpenStablecoinRecoveryCasesForUserAssetForUpdate(ctx, gen.ListOpenStablecoinRecoveryCasesForUserAssetForUpdateParams{
		UserID: in.RecipientUserID, Chain: in.Chain, Asset: in.Asset,
	})
	if err != nil {
		return nil, fmt.Errorf("stablecoin: open recovery cases: %w", err)
	}

	remaining := in.AmountMinor
	type allocation struct {
		caseID pgtype.UUID
		amount int64
	}
	var allocations []allocation
	for _, c := range cases {
		if remaining == 0 {
			break
		}
		reserved, err := qtx.SumReservedStablecoinRecoveryApplicationsByCase(ctx, c.ID)
		if err != nil {
			return nil, fmt.Errorf("stablecoin: reserved recovery total: %w", err)
		}
		openAmount := c.AmountMinor - c.RecoveredMinor - reserved
		if openAmount <= 0 {
			continue
		}
		apply := min(openAmount, remaining)
		allocations = append(allocations, allocation{caseID: c.ID, amount: apply})
		remaining -= apply
	}
	recoveryTotal := in.AmountMinor - remaining

	row, err := qtx.UpsertStablecoinTipSettlement(ctx, gen.UpsertStablecoinTipSettlementParams{
		TipID: in.TipID, RecipientUserID: in.RecipientUserID, WalletID: in.WalletID,
		Chain: in.Chain, Asset: in.Asset, AmountMinor: in.AmountMinor,
		TransferMinor: remaining, RecoveryMinor: recoveryTotal,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// A same-tip retry won the insert race. Its committed row is the plan.
		row, err = qtx.GetStablecoinTipSettlement(ctx, in.TipID)
	}
	if err != nil {
		return nil, fmt.Errorf("stablecoin: insert settlement plan: %w", err)
	}

	// If this transaction actually created the plan, persist its reserved
	// applications. On a conflict-replay the reservations already exist.
	if row.Status == recoverySettlementPending && row.RecoveryMinor == recoveryTotal {
		for _, a := range allocations {
			if _, err := qtx.InsertStablecoinRecoveryApplication(ctx, gen.InsertStablecoinRecoveryApplicationParams{
				CaseID: a.caseID, SourceType: RecoveryApplicationTipSettlement, SourceID: in.TipID, AmountMinor: a.amount,
			}); err != nil {
				return nil, fmt.Errorf("stablecoin: reserve recovery application: %w", err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return domainTipSettlement(row), nil
}

// FinalizeTipRecoveryApplications converts the settlement's reserved
// applications into case recoveries exactly once after the external send is
// accepted. Rows already applied make retries idempotent no-ops.
func (st *Store) FinalizeTipRecoveryApplications(ctx context.Context, tipID pgtype.UUID) error {
	if st.pool == nil {
		return ErrRecoveryStoreUnavailable
	}
	tx, err := st.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("stablecoin: begin recovery finalize: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := st.q.WithTx(tx)
	rows, err := qtx.ClaimStablecoinRecoveryApplications(ctx, gen.ClaimStablecoinRecoveryApplicationsParams{
		SourceType: RecoveryApplicationTipSettlement, SourceID: tipID,
	})
	if err != nil {
		return fmt.Errorf("stablecoin: claim recovery applications: %w", err)
	}
	for _, app := range rows {
		if _, err := qtx.IncrementStablecoinRecoveryCaseRecovered(ctx, gen.IncrementStablecoinRecoveryCaseRecoveredParams{
			ID: app.CaseID, AmountMinor: app.AmountMinor,
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrRecoveryCaseNotOpen
			}
			return fmt.Errorf("stablecoin: apply recovery: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// CancelTipSettlement cancels a plan whose external send was never accepted
// and voids its still-reserved netting applications atomically.
func (st *Store) CancelTipSettlement(ctx context.Context, tipID pgtype.UUID) error {
	if st.pool == nil {
		return ErrRecoveryStoreUnavailable
	}
	tx, err := st.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := st.q.WithTx(tx)
	if _, err := qtx.CancelStablecoinTipSettlement(ctx, tipID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err := qtx.VoidStablecoinRecoveryApplicationsForSettlement(ctx, gen.VoidStablecoinRecoveryApplicationsForSettlementParams{SourceType: RecoveryApplicationTipSettlement, SourceID: tipID}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (st *Store) MarkTipSettlementSubmitted(ctx context.Context, tipID pgtype.UUID, txSig string) error {
	var sig *string
	if txSig != "" {
		sig = &txSig
	}
	_, err := st.q.MarkStablecoinTipSettlementSubmitted(ctx, gen.MarkStablecoinTipSettlementSubmittedParams{TipID: tipID, TxSignature: sig})
	return err
}

func (st *Store) GetTipSettlement(ctx context.Context, tipID pgtype.UUID) (*BackedTipSettlement, error) {
	row, err := st.q.GetStablecoinTipSettlement(ctx, tipID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrTipSettlementEvidenceMissing
	}
	if err != nil {
		return nil, err
	}
	return domainTipSettlement(row), nil
}

func (st *Store) OpenRecoveryCase(ctx context.Context, in OpenRecoveryCaseInput) error {
	meta, _ := json.Marshal(in.Metadata)
	_, err := st.q.InsertStablecoinRecoveryCase(ctx, gen.InsertStablecoinRecoveryCaseParams{
		UserID: in.UserID, SourceType: in.SourceType, SourceID: in.SourceID, PaymentID: in.PaymentID,
		Chain: in.Chain, Asset: in.Asset, AmountMinor: in.AmountMinor, Reason: in.Reason, Metadata: meta,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

func (st *Store) HasOpenRecoveryCase(ctx context.Context, userID pgtype.UUID) (bool, error) {
	return st.q.HasOpenStablecoinRecoveryCase(ctx, userID)
}

func (st *Store) ListRecoveryCases(ctx context.Context, status, query, sort string, limit, offset int32) ([]RecoveryCase, int64, error) {
	var stt *string
	if status != "" {
		stt = &status
	}
	var q *string
	if query != "" {
		q = &query
	}
	switch sort {
	case "created_at:asc", "created_at:desc", "amount_minor:asc", "amount_minor:desc", "status:asc", "status:desc", "username:asc", "username:desc":
	default:
		sort = ""
	}
	rows, err := st.q.ListStablecoinRecoveryCases(ctx, gen.ListStablecoinRecoveryCasesParams{Status: stt, Q: q, Sort: sort, PageLimit: limit, PageOffset: offset})
	if err != nil {
		return nil, 0, err
	}
	total, err := st.q.CountStablecoinRecoveryCases(ctx, gen.CountStablecoinRecoveryCasesParams{Status: stt, Q: q})
	if err != nil {
		return nil, 0, err
	}
	out := make([]RecoveryCase, 0, len(rows))
	for _, r := range rows {
		c := domainRecoveryCase(gen.StablecoinRecoveryCase{
			ID: r.ID, UserID: r.UserID, SourceType: r.SourceType, SourceID: r.SourceID, PaymentID: r.PaymentID,
			Chain: r.Chain, Asset: r.Asset, AmountMinor: r.AmountMinor, RecoveredMinor: r.RecoveredMinor,
			Status: r.Status, Reason: r.Reason, Metadata: r.Metadata, ResolvedBy: r.ResolvedBy,
			ResolvedAt: r.ResolvedAt, ResolutionNote: r.ResolutionNote, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		})
		c.Username = r.Username
		c.Email = r.Email
		out = append(out, *c)
	}
	return out, total, nil
}

func (st *Store) GetRecoveryCase(ctx context.Context, id pgtype.UUID) (*RecoveryCase, error) {
	row, err := st.q.GetStablecoinRecoveryCase(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRecoveryCaseNotFound
	}
	if err != nil {
		return nil, err
	}
	return domainRecoveryCase(row), nil
}

func (st *Store) ListRecoveryApplications(ctx context.Context, caseID pgtype.UUID) ([]RecoveryApplication, error) {
	rows, err := st.q.ListStablecoinRecoveryApplicationsByCase(ctx, caseID)
	if err != nil {
		return nil, err
	}
	out := make([]RecoveryApplication, 0, len(rows))
	for _, r := range rows {
		out = append(out, domainRecoveryApplication(r))
	}
	return out, nil
}

func (st *Store) WriteOffRecoveryCase(ctx context.Context, id pgtype.UUID, actor pgtype.UUID, note string) (*RecoveryCase, error) {
	if st.pool == nil {
		return nil, ErrRecoveryStoreUnavailable
	}
	tx, err := st.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := st.q.WithTx(tx)
	if _, err := qtx.GetStablecoinRecoveryCaseForUpdate(ctx, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrRecoveryCaseNotFound
		}
		return nil, err
	}
	reserved, err := qtx.CountReservedStablecoinRecoveryApplicationsByCase(ctx, id)
	if err != nil {
		return nil, err
	}
	if reserved > 0 {
		return nil, ErrRecoverySettlementInProgress
	}
	row, err := qtx.ResolveStablecoinRecoveryCase(ctx, gen.ResolveStablecoinRecoveryCaseParams{
		ID: id, Status: RecoveryStatusWrittenOff, ResolvedBy: actor, ResolutionNote: &note,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRecoveryCaseNotOpen
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return domainRecoveryCase(row), nil
}
