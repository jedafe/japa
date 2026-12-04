package wallet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
)

const (
	RecoveryKindCreditPurchaseRefund = "credit_purchase_refund"
	RecoveryKindTipClawback          = "tip_clawback"
)

type tipClawbackFunc func(context.Context, pgtype.UUID, pgtype.UUID) error

// SetTipClawbacker wires the tips clawback seam without creating a wallet→tips
// package dependency. Used by the operator recovery retry action.
func (s *Service) SetTipClawbacker(fn tipClawbackFunc) { s.tipClawback = fn }

// RecordWalletRecoveryCase records or refreshes a blocked monetary reversal.
func (s *Service) RecordWalletRecoveryCase(ctx context.Context, userID pgtype.UUID, kind string, sourceID pgtype.UUID, amount int64, reason string, metadata map[string]any) error {
	if amount <= 0 {
		return nil
	}
	raw, _ := json.Marshal(metadata)
	_, err := s.store.write.UpsertWalletRecoveryCase(ctx, gen.UpsertWalletRecoveryCaseParams{
		UserID: userID, Kind: kind, SourceID: sourceID, Amount: amount, Reason: reason, Metadata: raw,
	})
	return err
}

func (s *Service) ResolveWalletRecoveryCaseBySource(ctx context.Context, kind string, sourceID pgtype.UUID, actor pgtype.UUID, note string) error {
	c, err := s.store.write.GetOpenWalletRecoveryCaseBySource(ctx, gen.GetOpenWalletRecoveryCaseBySourceParams{Kind: kind, SourceID: sourceID})
	if err != nil {
		return nil
	}
	_, err = s.store.write.ResolveWalletRecoveryCase(ctx, gen.ResolveWalletRecoveryCaseParams{ID: c.ID, Status: "resolved", ResolvedBy: actor, ResolutionNote: &note})
	return err
}

type RecoveryCaseList struct {
	Cases []gen.ListWalletRecoveryCasesRow `json:"cases"`
	Total int64                            `json:"total"`
}

func (s *Service) AdminListWalletRecoveryCases(ctx context.Context, status, query, sort string, userID pgtype.UUID, limit, offset int32) (RecoveryCaseList, error) {
	var st *string
	if status != "" {
		st = &status
	}
	var q *string
	if query != "" {
		q = &query
	}
	switch sort {
	case "created_at:asc", "created_at:desc", "amount:asc", "amount:desc", "kind:asc", "kind:desc", "status:asc", "status:desc", "username:asc", "username:desc":
	default:
		sort = ""
	}
	rows, err := s.store.read.ListWalletRecoveryCases(ctx, gen.ListWalletRecoveryCasesParams{Status: st, UserID: userID, Q: q, Sort: sort, PageLimit: limit, PageOffset: offset})
	if err != nil {
		return RecoveryCaseList{}, err
	}
	total, err := s.store.read.CountWalletRecoveryCases(ctx, gen.CountWalletRecoveryCasesParams{Status: st, UserID: userID, Q: q})
	return RecoveryCaseList{Cases: rows, Total: total}, err
}

func (s *Service) AdminGetWalletRecoveryCase(ctx context.Context, id pgtype.UUID) (gen.WalletRecoveryCase, error) {
	c, err := s.store.read.GetWalletRecoveryCase(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, errpkg.ErrNotFound
	}
	return c, err
}

// AdminRetryWalletRecoveryCase re-runs the blocked reversal and resolves the
// case only after the ledger clawback actually commits. Resolution and the
// operator audit entry commit atomically; because both reversal paths are
// idempotent, a failure here can be retried safely.
func (s *Service) AdminRetryWalletRecoveryCase(ctx context.Context, actor, id pgtype.UUID) error {
	c, err := s.AdminGetWalletRecoveryCase(ctx, id)
	if err != nil {
		return err
	}
	if c.Status != "open" {
		return fmt.Errorf("%w: recovery case is not open", errpkg.ErrInvalid)
	}
	switch c.Kind {
	case RecoveryKindCreditPurchaseRefund:
		err = s.reverseCreditsFromPurchaseWithResolution(ctx, c.UserID, ProcessCreditPurchasePayload{PaymentID: c.SourceID.String(), UserID: c.UserID.String(), CreditsToGrant: -1}, false)
	case RecoveryKindTipClawback:
		if s.tipClawback == nil {
			return errors.New("tip clawback seam not configured")
		}
		var meta struct {
			PaymentID string `json:"payment_id"`
		}
		_ = json.Unmarshal(c.Metadata, &meta)
		var paymentID pgtype.UUID
		if meta.PaymentID != "" {
			_ = paymentID.Scan(meta.PaymentID)
		}
		err = s.tipClawback(ctx, c.SourceID, paymentID)
	default:
		err = fmt.Errorf("%w: unknown recovery kind", errpkg.ErrInvalid)
	}
	if err != nil {
		return err
	}

	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning recovery resolution transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := s.store.write.WithTx(tx)

	note := "reversal completed by operator retry"
	if _, err = qtx.ResolveWalletRecoveryCase(ctx, gen.ResolveWalletRecoveryCaseParams{ID: id, Status: "resolved", ResolvedBy: actor, ResolutionNote: &note}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("resolving recovery case: %w", err)
	}
	meta, _ := json.Marshal(map[string]any{"case_id": id.String(), "kind": c.Kind, "source_id": c.SourceID.String(), "amount": c.Amount, "resolution": "retry"})
	if err := qtx.InsertWalletAuditLog(ctx, gen.InsertWalletAuditLogParams{ActorUserID: actor, ActionType: "wallet.recovery_case.resolve", TargetType: strPtr("wallet_recovery_case"), TargetID: id, Metadata: meta}); err != nil {
		return fmt.Errorf("writing recovery resolution audit log: %w", err)
	}
	return tx.Commit(ctx)
}

// AdminWriteOffWalletRecoveryCase closes a case without recovering the
// credits. The operator note is mandatory, the case status and audit entry
// commit atomically, and tip cases are flipped to refunded so future webhook
// retries do not restart a reversal the operator explicitly abandoned.
func (s *Service) AdminWriteOffWalletRecoveryCase(ctx context.Context, actor, id pgtype.UUID, note string) error {
	if strings.TrimSpace(note) == "" {
		return fmt.Errorf("%w: write-off note is required", errpkg.ErrInvalid)
	}

	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning recovery write-off transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := s.store.write.WithTx(tx)

	row, err := qtx.ResolveWalletRecoveryCase(ctx, gen.ResolveWalletRecoveryCaseParams{ID: id, Status: "written_off", ResolvedBy: actor, ResolutionNote: &note})
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: recovery case is not open", errpkg.ErrInvalid)
	}
	if err != nil {
		return fmt.Errorf("writing off recovery case: %w", err)
	}
	if row.Kind == RecoveryKindTipClawback {
		if err := qtx.MarkTipRefundedForRecoveryWriteoff(ctx, row.SourceID); err != nil {
			return fmt.Errorf("marking written-off tip refunded: %w", err)
		}
	}
	meta, _ := json.Marshal(map[string]any{"case_id": id.String(), "kind": row.Kind, "source_id": row.SourceID.String(), "amount": row.Amount, "resolution": "write_off", "note": note})
	if err := qtx.InsertWalletAuditLog(ctx, gen.InsertWalletAuditLogParams{ActorUserID: actor, ActionType: "wallet.recovery_case.write_off", TargetType: strPtr("wallet_recovery_case"), TargetID: id, Metadata: meta}); err != nil {
		return fmt.Errorf("writing recovery write-off audit log: %w", err)
	}
	return tx.Commit(ctx)
}
