package wallet

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
	errpkg "github.com/jedafe/japa/internal/errors"
)

func seedCreditPurchase(t *testing.T, ctx context.Context, d *db.DB, userID pgtype.UUID, credits int64) pgtype.UUID {
	t.Helper()
	var paymentID pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO payments (user_id, provider, purpose_type, amount, currency, status)
		 VALUES ($1, 'paystack', 'credit_purchase', 100000, 'NGN', 'succeeded') RETURNING id`,
		userID).Scan(&paymentID); err != nil {
		t.Fatalf("inserting payment: %v", err)
	}
	key := "credit_purchase:" + paymentID.String()
	if _, err := d.Writer.Exec(ctx,
		`INSERT INTO credits_ledger (user_id, operation, amount, resulting_balance, source, payment_id, idempotency_key)
		 VALUES ($1, 'purchase', $2, $2, 'credit_purchase', $3, $4)`,
		userID, credits, paymentID, key); err != nil {
		t.Fatalf("inserting purchase ledger entry: %v", err)
	}
	return paymentID
}

func TestDBCreditPurchaseRecoveryLifecycle(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	svc := NewService(d)
	user := newRefundUser(t, ctx, d)
	paymentID := seedCreditPurchase(t, ctx, d, user, 100)

	// Spend part of the purchase, leaving less than the full reversal amount.
	if _, err := d.Writer.Exec(ctx,
		`INSERT INTO credits_ledger (user_id, operation, amount, resulting_balance, source)
		 VALUES ($1, 'spend', -60, 40, 'recovery_test')`, user); err != nil {
		t.Fatalf("seeding spend: %v", err)
	}

	err := svc.reverseCreditsFromPurchase(ctx, user, ProcessCreditPurchasePayload{PaymentID: paymentID.String(), UserID: user.String(), CreditsToGrant: -1})
	if !errors.Is(err, errpkg.ErrInsufficientBalance) {
		t.Fatalf("blocked reversal error = %v, want ErrInsufficientBalance", err)
	}

	var caseID pgtype.UUID
	var amount int64
	var status string
	if err := d.Reader.QueryRow(ctx,
		`SELECT id, amount, status FROM wallet_recovery_cases WHERE kind='credit_purchase_refund' AND source_id=$1`,
		paymentID).Scan(&caseID, &amount, &status); err != nil {
		t.Fatalf("loading recovery case: %v", err)
	}
	if amount != 100 || status != "open" {
		t.Fatalf("case amount/status = %d/%s, want 100/open", amount, status)
	}

	// Replenish the balance. A retry must post the reversal exactly once and
	// close the operator case automatically.
	if _, err := d.Writer.Exec(ctx,
		`INSERT INTO credits_ledger (user_id, operation, amount, resulting_balance, source)
		 VALUES ($1, 'earn', 60, 100, 'recovery_test')`, user); err != nil {
		t.Fatalf("replenishing balance: %v", err)
	}
	if err := svc.reverseCreditsFromPurchase(ctx, user, ProcessCreditPurchasePayload{PaymentID: paymentID.String(), UserID: user.String(), CreditsToGrant: -1}); err != nil {
		t.Fatalf("retrying reversal: %v", err)
	}
	if bal := creditBalance(t, ctx, d, user); bal != 0 {
		t.Fatalf("balance after recovery reversal = %d, want 0", bal)
	}
	if err := d.Reader.QueryRow(ctx, `SELECT status FROM wallet_recovery_cases WHERE id=$1`, caseID).Scan(&status); err != nil {
		t.Fatalf("reloading case: %v", err)
	}
	if status != "resolved" {
		t.Fatalf("case status = %s, want resolved", status)
	}
}

func TestDBCreditPurchaseWriteoffGuardsReversal(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	svc := NewService(d)
	user := newRefundUser(t, ctx, d)
	paymentID := seedCreditPurchase(t, ctx, d, user, 100)

	if err := svc.RecordWalletRecoveryCase(ctx, user, RecoveryKindCreditPurchaseRefund, paymentID, 100, "test writeoff", map[string]any{"payment_id": paymentID.String()}); err != nil {
		t.Fatalf("recording case: %v", err)
	}
	var caseID pgtype.UUID
	if err := d.Reader.QueryRow(ctx, `SELECT id FROM wallet_recovery_cases WHERE source_id=$1`, paymentID).Scan(&caseID); err != nil {
		t.Fatalf("loading case: %v", err)
	}
	if err := svc.AdminWriteOffWalletRecoveryCase(ctx, user, caseID, "accepted unrecoverable shortfall"); err != nil {
		t.Fatalf("writeoff: %v", err)
	}

	// The written-off case is a permanent guard: even though the balance is
	// sufficient here, the refund reversal must not debit the member later.
	if err := svc.reverseCreditsFromPurchase(ctx, user, ProcessCreditPurchasePayload{PaymentID: paymentID.String(), UserID: user.String(), CreditsToGrant: -1}); err != nil {
		t.Fatalf("written-off reversal should be a no-op: %v", err)
	}
	if bal := creditBalance(t, ctx, d, user); bal != 100 {
		t.Fatalf("balance after written-off reversal = %d, want 100", bal)
	}

	var audits int
	if err := d.Reader.QueryRow(ctx, `SELECT count(*) FROM wallet_audit_logs WHERE action_type='wallet.recovery_case.write_off' AND target_id=$1`, caseID).Scan(&audits); err != nil {
		t.Fatalf("counting audit rows: %v", err)
	}
	if audits != 1 {
		t.Fatalf("writeoff audit rows = %d, want 1", audits)
	}
}
