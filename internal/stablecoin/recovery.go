package stablecoin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

const (
	RecoverySourceFiatTip            = "fiat_tip"
	RecoveryApplicationTipSettlement = "tip_settlement"
	RecoveryStatusOpen               = "open"
	RecoveryStatusResolved           = "resolved"
	RecoveryStatusWrittenOff         = "written_off"
	recoverySettlementPending        = "pending_send"
	recoverySettlementSubmitted      = "submitted"
)

var (
	ErrRecoveryCaseNotFound         = errors.New("stablecoin: recovery case not found")
	ErrRecoveryCaseNotOpen          = errors.New("stablecoin: recovery case is not open")
	ErrRecoverySettlementInProgress = errors.New("stablecoin: recovery case has a settlement in progress")
	ErrTipSettlementEvidenceMissing = errors.New("stablecoin: backed tip settlement evidence missing")
	ErrBackedRecoveryOpen           = errors.New("stablecoin: open backed recovery case")
	ErrRecoveryStoreUnavailable     = errors.New("stablecoin: recovery store not configured")
)

// BackedTipSettlement is the exact treasury-send plan/evidence for one
// fiat-funded backed tip. amount_minor is the recipient's full economic
// inflow; transfer_minor is the portion that still moves onchain, while
// recovery_minor is withheld as repayment of older backed-refund debt.
type BackedTipSettlement struct {
	TipID           string    `json:"tip_id"`
	RecipientUserID string    `json:"recipient_user_id"`
	WalletID        string    `json:"wallet_id"`
	Chain           string    `json:"chain"`
	Asset           string    `json:"asset"`
	AmountMinor     int64     `json:"amount_minor"`
	TransferMinor   int64     `json:"transfer_minor"`
	RecoveryMinor   int64     `json:"recovery_minor"`
	Status          string    `json:"status"`
	TxSignature     string    `json:"tx_signature,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// RecoveryCase is a durable backed-value recovery obligation. It is not a
// claim on self-custody funds; it is satisfied only by netting future
// platform-controlled inflows or by explicit operator write-off.
type RecoveryCase struct {
	ID             string          `json:"id"`
	UserID         string          `json:"user_id"`
	Username       string          `json:"username,omitempty"`
	Email          string          `json:"email,omitempty"`
	SourceType     string          `json:"source_type"`
	SourceID       string          `json:"source_id"`
	PaymentID      string          `json:"payment_id,omitempty"`
	Chain          string          `json:"chain"`
	Asset          string          `json:"asset"`
	AmountMinor    int64           `json:"amount_minor"`
	RecoveredMinor int64           `json:"recovered_minor"`
	RemainingMinor int64           `json:"remaining_minor"`
	Status         string          `json:"status"`
	Reason         string          `json:"reason"`
	Metadata       json.RawMessage `json:"metadata"`
	ResolvedBy     string          `json:"resolved_by,omitempty"`
	ResolvedAt     *time.Time      `json:"resolved_at,omitempty"`
	ResolutionNote string          `json:"resolution_note,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

// RecoveryApplication records one reserved/applied netting application.
type RecoveryApplication struct {
	ID          string     `json:"id"`
	CaseID      string     `json:"case_id"`
	SourceType  string     `json:"source_type"`
	SourceID    string     `json:"source_id"`
	AmountMinor int64      `json:"amount_minor"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"created_at"`
	AppliedAt   *time.Time `json:"applied_at,omitempty"`
}

// recoveryStore is the transactional persistence seam for §128.12. The
// concrete Store implements it when constructed with the writer pool; unit
// tests can substitute a focused fake without expanding the broad wallet
// store seam.
type recoveryStore interface {
	PrepareTipSettlement(ctx context.Context, in PrepareTipSettlementInput) (*BackedTipSettlement, error)
	MarkTipSettlementSubmitted(ctx context.Context, tipID pgtype.UUID, txSig string) error
	GetTipSettlement(ctx context.Context, tipID pgtype.UUID) (*BackedTipSettlement, error)
	FinalizeTipRecoveryApplications(ctx context.Context, tipID pgtype.UUID) error
	CancelTipSettlement(ctx context.Context, tipID pgtype.UUID) error
	OpenRecoveryCase(ctx context.Context, in OpenRecoveryCaseInput) error
	HasOpenRecoveryCase(ctx context.Context, userID pgtype.UUID) (bool, error)
	ListRecoveryCases(ctx context.Context, status, query, sort string, limit, offset int32) ([]RecoveryCase, int64, error)
	GetRecoveryCase(ctx context.Context, id pgtype.UUID) (*RecoveryCase, error)
	ListRecoveryApplications(ctx context.Context, caseID pgtype.UUID) ([]RecoveryApplication, error)
	WriteOffRecoveryCase(ctx context.Context, id pgtype.UUID, actor pgtype.UUID, note string) (*RecoveryCase, error)
}

// PrepareTipSettlementInput is the recovery-aware gross settlement plan for
// one fiat-backed tip.
type PrepareTipSettlementInput struct {
	TipID           pgtype.UUID
	RecipientUserID pgtype.UUID
	WalletID        pgtype.UUID
	Chain           string
	Asset           string
	AmountMinor     int64
}

// OpenRecoveryCaseInput records a refunded backed settlement.
type OpenRecoveryCaseInput struct {
	UserID      pgtype.UUID
	SourceType  string
	SourceID    pgtype.UUID
	PaymentID   pgtype.UUID
	Chain       string
	Asset       string
	AmountMinor int64
	Reason      string
	Metadata    map[string]any
}

func (s *Service) recovery() recoveryStore {
	if s.recoveryStore == nil {
		if rs, ok := s.store.(recoveryStore); ok {
			return rs
		}
		return nil
	}
	return s.recoveryStore
}

// RecordBackedTipRefund opens the durable recovery obligation for a
// fiat-funded backed tip whose upstream payment was refunded after the
// treasury send. It is idempotent on (source_type, source_id).
func (s *Service) RecordBackedTipRefund(ctx context.Context, tipID, paymentID pgtype.UUID) error {
	rs := s.recovery()
	if rs == nil {
		return ErrRecoveryStoreUnavailable
	}
	settlement, err := rs.GetTipSettlement(ctx, tipID)
	if err != nil {
		if errors.Is(err, ErrTipSettlementEvidenceMissing) {
			return nil // refund won before any treasury settlement plan existed
		}
		return fmt.Errorf("stablecoin: recovery settlement evidence: %w", err)
	}
	if settlement.Status != recoverySettlementSubmitted {
		// The plan may exist before the external provider call. No accepted
		// send means no recipient economic inflow, so cancel the plan and void
		// its reservations rather than manufacturing a recovery obligation.
		if err := rs.CancelTipSettlement(ctx, tipID); err != nil {
			return fmt.Errorf("stablecoin: cancel unsettled backed tip: %w", err)
		}
		return nil
	}
	var userID pgtype.UUID
	if err := userID.Scan(settlement.RecipientUserID); err != nil {
		return fmt.Errorf("stablecoin: recovery recipient: %w", err)
	}
	meta := map[string]any{
		"tip_id":        tipID.String(),
		"payment_id":    paymentID.String(),
		"settlement":    settlement,
		"recovery_mode": "future_platform_inflow_netting",
	}
	// Only the remainder actually broadcast to the recipient can become a new
	// recovery obligation. The netted portion never left treasury; it already
	// satisfied prior obligations when the settlement was finalized.
	if settlement.TransferMinor <= 0 {
		return nil
	}
	return rs.OpenRecoveryCase(ctx, OpenRecoveryCaseInput{
		UserID: userID, SourceType: RecoverySourceFiatTip, SourceID: tipID, PaymentID: paymentID,
		Chain: settlement.Chain, Asset: settlement.Asset, AmountMinor: settlement.TransferMinor,
		Reason: "fiat tip refunded after backed settlement", Metadata: meta,
	})
}

// AdminListRecoveryCases pages the operator queue.
func (s *Service) AdminListRecoveryCases(ctx context.Context, status, query, sort string, limit, offset int32) ([]RecoveryCase, int64, error) {
	rs := s.recovery()
	if rs == nil {
		return nil, 0, ErrRecoveryStoreUnavailable
	}
	return rs.ListRecoveryCases(ctx, status, query, sort, limit, offset)
}

// AdminGetRecoveryCase returns one case plus its applications.
func (s *Service) AdminGetRecoveryCase(ctx context.Context, id pgtype.UUID) (*RecoveryCase, []RecoveryApplication, error) {
	rs := s.recovery()
	if rs == nil {
		return nil, nil, ErrRecoveryStoreUnavailable
	}
	c, err := rs.GetRecoveryCase(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	apps, err := rs.ListRecoveryApplications(ctx, id)
	return c, apps, err
}

// AdminWriteOffRecoveryCase permanently accepts the remaining shortfall.
// Reserved in-flight netting must finish first so a write-off cannot race a
// reduced transfer that has not yet been accounted.
func (s *Service) AdminWriteOffRecoveryCase(ctx context.Context, actor, id pgtype.UUID, note string) (*RecoveryCase, error) {
	rs := s.recovery()
	if rs == nil {
		return nil, ErrRecoveryStoreUnavailable
	}
	c, err := rs.WriteOffRecoveryCase(ctx, id, actor, note)
	if err != nil {
		return nil, err
	}
	if s.auditor != nil {
		s.auditor.LogAction(ctx, actor, "stablecoin.recovery_case.write_off", "stablecoin_recovery_case", map[string]interface{}{
			"case_id": c.ID, "source_type": c.SourceType, "source_id": c.SourceID,
			"amount_minor": c.AmountMinor, "recovered_minor": c.RecoveredMinor, "note": note,
		})
	}
	return c, nil
}
