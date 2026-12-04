package stablecoin

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

type fakeRecoveryStore struct {
	settlement *BackedTipSettlement
	prepared   []PrepareTipSettlementInput
	finalized  []pgtype.UUID
	marked     []pgtype.UUID
	opened     []OpenRecoveryCaseInput
	cancelled  []pgtype.UUID
	open       bool
}

func (f *fakeRecoveryStore) PrepareTipSettlement(_ context.Context, in PrepareTipSettlementInput) (*BackedTipSettlement, error) {
	f.prepared = append(f.prepared, in)
	if f.settlement != nil {
		return f.settlement, nil
	}
	return &BackedTipSettlement{TipID: in.TipID.String(), RecipientUserID: in.RecipientUserID.String(), WalletID: in.WalletID.String(), Chain: in.Chain, Asset: in.Asset, AmountMinor: in.AmountMinor, TransferMinor: in.AmountMinor, Status: recoverySettlementPending}, nil
}
func (f *fakeRecoveryStore) MarkTipSettlementSubmitted(_ context.Context, tipID pgtype.UUID, _ string) error {
	f.marked = append(f.marked, tipID)
	return nil
}
func (f *fakeRecoveryStore) GetTipSettlement(_ context.Context, tipID pgtype.UUID) (*BackedTipSettlement, error) {
	if f.settlement == nil || f.settlement.TipID != tipID.String() {
		return nil, ErrTipSettlementEvidenceMissing
	}
	return f.settlement, nil
}
func (f *fakeRecoveryStore) CancelTipSettlement(_ context.Context, tipID pgtype.UUID) error {
	f.cancelled = append(f.cancelled, tipID)
	return nil
}
func (f *fakeRecoveryStore) FinalizeTipRecoveryApplications(_ context.Context, tipID pgtype.UUID) error {
	f.finalized = append(f.finalized, tipID)
	return nil
}
func (f *fakeRecoveryStore) OpenRecoveryCase(_ context.Context, in OpenRecoveryCaseInput) error {
	f.opened = append(f.opened, in)
	return nil
}
func (f *fakeRecoveryStore) HasOpenRecoveryCase(context.Context, pgtype.UUID) (bool, error) {
	return f.open, nil
}
func (f *fakeRecoveryStore) ListRecoveryCases(context.Context, string, string, string, int32, int32) ([]RecoveryCase, int64, error) {
	return nil, 0, nil
}
func (f *fakeRecoveryStore) GetRecoveryCase(context.Context, pgtype.UUID) (*RecoveryCase, error) {
	return nil, ErrRecoveryCaseNotFound
}
func (f *fakeRecoveryStore) ListRecoveryApplications(context.Context, pgtype.UUID) ([]RecoveryApplication, error) {
	return nil, nil
}
func (f *fakeRecoveryStore) WriteOffRecoveryCase(context.Context, pgtype.UUID, pgtype.UUID, string) (*RecoveryCase, error) {
	return nil, ErrRecoveryCaseNotFound
}

func TestSettleTipBacked_NetsOpenRecoveryBeforeTreasurySend(t *testing.T) {
	t.Parallel()
	st := newFakeStore()
	p := &fakeProvider{}
	svc := newBackedSvc(st, p, newFakeVK())
	uid := seedTipRecipient(t, st, WalletStatusActive)
	tipID := newUUID()
	rs := &fakeRecoveryStore{settlement: &BackedTipSettlement{
		TipID: tipID.String(), AmountMinor: 9_500_000, TransferMinor: 3_500_000,
		RecoveryMinor: 6_000_000, Status: recoverySettlementPending, Asset: AssetUSDC,
	}}
	svc.recoveryStore = rs

	done, err := svc.SettleTipBacked(context.Background(), tipID, uid, 950)
	if err != nil || !done {
		t.Fatalf("done=%v err=%v", done, err)
	}
	if len(p.transfers) != 1 || p.transfers[0].AmountMinor != 3_500_000 {
		t.Fatalf("transfers = %+v, want one 3500000-minor remainder send", p.transfers)
	}
	if len(rs.finalized) != 1 || len(rs.marked) != 1 {
		t.Fatalf("finalize/mark calls = %v/%v, want exactly one each", rs.finalized, rs.marked)
	}
	if len(st.inserted) != 1 || st.inserted[0].AmountMinor != 3_500_000 {
		t.Fatalf("mirror = %+v, want only the actual onchain remainder", st.inserted)
	}
}

func TestSettleTipBacked_SubmittedPlanIsIdempotentNoOp(t *testing.T) {
	t.Parallel()
	st := newFakeStore()
	p := &fakeProvider{}
	svc := newBackedSvc(st, p, newFakeVK())
	uid := seedTipRecipient(t, st, WalletStatusActive)
	tipID := newUUID()
	svc.recoveryStore = &fakeRecoveryStore{settlement: &BackedTipSettlement{
		TipID: tipID.String(), AmountMinor: 9_500_000, TransferMinor: 0,
		RecoveryMinor: 9_500_000, Status: recoverySettlementSubmitted, Asset: AssetUSDC,
	}}

	done, err := svc.SettleTipBacked(context.Background(), tipID, uid, 950)
	if err != nil || !done {
		t.Fatalf("done=%v err=%v", done, err)
	}
	if len(p.transfers) != 0 {
		t.Fatal("submitted settlement must not send again")
	}
}

func TestRecordBackedTipRefundOpensObligationFromSettlementEvidence(t *testing.T) {
	t.Parallel()
	st := newFakeStore()
	p := &fakeProvider{}
	svc := newBackedSvc(st, p, newFakeVK())
	tipID, paymentID := newUUID(), newUUID()
	recipient := newUUID()
	rs := &fakeRecoveryStore{settlement: &BackedTipSettlement{
		TipID: tipID.String(), RecipientUserID: recipient.String(), Chain: "solana", Asset: AssetUSDC,
		AmountMinor: 9_500_000, TransferMinor: 9_500_000, Status: recoverySettlementSubmitted,
	}}
	svc.recoveryStore = rs

	if err := svc.RecordBackedTipRefund(context.Background(), tipID, paymentID); err != nil {
		t.Fatalf("record refund: %v", err)
	}
	if len(rs.opened) != 1 {
		t.Fatalf("opened = %d, want 1", len(rs.opened))
	}
	got := rs.opened[0]
	if got.UserID != recipient || got.SourceID != tipID || got.PaymentID != paymentID || got.AmountMinor != 9_500_000 {
		t.Fatalf("bad recovery case: %+v", got)
	}
}

func TestRecordBackedTipRefundRecoversOnlyBroadcastRemainder(t *testing.T) {
	t.Parallel()
	st := newFakeStore()
	p := &fakeProvider{}
	svc := newBackedSvc(st, p, newFakeVK())
	tipID, paymentID := newUUID(), newUUID()
	rs := &fakeRecoveryStore{settlement: &BackedTipSettlement{
		TipID: tipID.String(), RecipientUserID: newUUID().String(), Chain: "solana", Asset: AssetUSDC,
		AmountMinor: 9_500_000, TransferMinor: 3_500_000, RecoveryMinor: 6_000_000,
		Status: recoverySettlementSubmitted,
	}}
	svc.recoveryStore = rs

	if err := svc.RecordBackedTipRefund(context.Background(), tipID, paymentID); err != nil {
		t.Fatalf("record refund: %v", err)
	}
	if len(rs.opened) != 1 || rs.opened[0].AmountMinor != 3_500_000 {
		t.Fatalf("opened = %+v, want obligation only for 3500000 broadcast remainder", rs.opened)
	}

	rs.opened = nil
	rs.settlement.TransferMinor = 0
	rs.settlement.RecoveryMinor = 9_500_000
	if err := svc.RecordBackedTipRefund(context.Background(), tipID, paymentID); err != nil {
		t.Fatalf("zero-transfer refund: %v", err)
	}
	if len(rs.opened) != 0 {
		t.Fatalf("zero-transfer settlement opened recovery: %+v", rs.opened)
	}
}

func TestBuildMemberWithdrawal_OpenRecoveryGatesPlatformMediatedOp(t *testing.T) {
	t.Parallel()
	st := newFakeStore()
	p := &fakeProvider{}
	svc := newSvc(st, p, newFakeVK(), &fakeSettings{})
	uid := seedTipRecipient(t, st, WalletStatusActive)
	svc.recoveryStore = &fakeRecoveryStore{open: true}

	_, err := svc.BuildMemberWithdrawal(context.Background(), uid, WithdrawalInput{AmountMinor: 1_000_000, Asset: AssetUSDC})
	if !errors.Is(err, ErrBackedRecoveryOpen) {
		t.Fatalf("err = %v, want ErrBackedRecoveryOpen", err)
	}
}

func TestRecordBackedTipRefund_BeforeSendCancelsPlanWithoutCase(t *testing.T) {
	t.Parallel()
	st := newFakeStore()
	p := &fakeProvider{}
	svc := newBackedSvc(st, p, newFakeVK())
	tipID, paymentID := newUUID(), newUUID()
	rs := &fakeRecoveryStore{settlement: &BackedTipSettlement{
		TipID: tipID.String(), RecipientUserID: newUUID().String(), Chain: "solana", Asset: AssetUSDC,
		AmountMinor: 9_500_000, TransferMinor: 9_500_000, Status: recoverySettlementPending,
	}}
	svc.recoveryStore = rs

	if err := svc.RecordBackedTipRefund(context.Background(), tipID, paymentID); err != nil {
		t.Fatalf("record refund: %v", err)
	}
	if len(rs.cancelled) != 1 {
		t.Fatalf("cancelled = %v, want one cancellation", rs.cancelled)
	}
	if len(rs.opened) != 0 {
		t.Fatalf("no recovery case may open before value moves: %+v", rs.opened)
	}
}
