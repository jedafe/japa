package tips

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/ledger"
)

// settleWalletParams describes a completed credits tip for the atomic
// ledger-pair write.
type settleWalletParams struct {
	senderID         pgtype.UUID
	walletOwnerID    pgtype.UUID // user the wallet credits land on (recipient user, or org owner)
	recipientUserID  pgtype.UUID // set when recipient_type='user'
	ledgerType       string      // 'credits' — the only wallet method (ADR-136)
	gross            int64       // debited from sender
	net              int64       // credited to recipient (gross − fee)
	fee              int64
	method           string
	recipientType    string
	recipientOrgID   pgtype.UUID
	recipientSpaceID pgtype.UUID
	contentID        pgtype.UUID
	message          string
	isAnonymous      bool
	idempotencyKey   string
}

// lockWalletUsers acquires the per-user advisory locks in uuid order so two
// reciprocal tips (A→B and B→A) cannot interlock. Mirrors the AUDIT-BE-005
// wallet lock key.
func lockWalletUsers(ctx context.Context, tx pgx.Tx, ids ...pgtype.UUID) error {
	keys := make([]string, 0, len(ids))
	for _, id := range ids {
		if id.Valid {
			keys = append(keys, "wallet::"+id.String())
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", k); err != nil {
			return fmt.Errorf("acquiring wallet lock: %w", err)
		}
	}
	return nil
}

// latestBalance reads the current ledger balance inside a transaction.
func latestBalance(ctx context.Context, qtx *ledger.Ledger, userID pgtype.UUID, ledgerType string) (int64, error) {
	bal, err := qtx.GetLatestBalance(ctx, gen.GetLatestBalanceParams{UserID: userID, LedgerType: ledgerType})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	return bal, nil
}

// settleWalletTip performs the §125 credits settlement: sender spend +
// recipient earn in one advisory-locked transaction, then the completed tip row.
func (s *Store) settleWalletTip(ctx context.Context, p settleWalletParams) (gen.Tip, error) {
	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return gen.Tip{}, fmt.Errorf("beginning transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	qtx := ledger.New(s.write.WithTx(tx))

	if err := lockWalletUsers(ctx, tx, p.senderID, p.walletOwnerID); err != nil {
		return gen.Tip{}, err
	}

	senderBal, err := latestBalance(ctx, qtx, p.senderID, p.ledgerType)
	if err != nil {
		return gen.Tip{}, fmt.Errorf("reading sender balance: %w", err)
	}
	if senderBal < p.gross {
		return gen.Tip{}, ErrInsufficientBalance
	}

	// Insert the tip first — its generated id becomes the ledger reference.
	tip, err := qtx.InsertTip(ctx, gen.InsertTipParams{
		SenderUserID:            p.senderID,
		RecipientType:           p.recipientType,
		RecipientUserID:         p.recipientUserID,
		RecipientWalletUserID:   p.walletOwnerID,
		RecipientOrganizationID: p.recipientOrgID,
		RecipientSpaceID:        p.recipientSpaceID,
		ContentID:               p.contentID,
		Method:                  p.method,
		CreditsAmount:           creditsFor(p),
		FeeAmount:               p.fee,
		NetCredits:              netCreditsFor(p),
		Message:                 strPtrOrNil(p.message),
		IsAnonymous:             p.isAnonymous,
		Status:                  StatusCompleted,
		IdempotencyKey:          strPtrOrNil(p.idempotencyKey),
		SettledVia:              p.ledgerType, // 'credits' — minted into the §28 ledger
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return gen.Tip{}, ErrDuplicateKey
		}
		return gen.Tip{}, fmt.Errorf("inserting tip: %w", err)
	}

	tipRef := tip.ID.String()
	source := LedgerSourceTip
	senderKey := "tip:s:" + tipRef

	if _, err = qtx.InsertLedgerEntry(ctx, gen.InsertLedgerEntryParams{
		UserID:           p.senderID,
		LedgerType:       p.ledgerType,
		Operation:        "spend",
		Amount:           -p.gross,
		ResultingBalance: senderBal - p.gross,
		Source:           &source,
		Reference:        &tipRef,
		IdempotencyKey:   &senderKey,
	}); err != nil {
		return gen.Tip{}, fmt.Errorf("inserting sender ledger entry: %w", err)
	}

	if p.net > 0 {
		recipientBal, err := latestBalance(ctx, qtx, p.walletOwnerID, p.ledgerType)
		if err != nil {
			return gen.Tip{}, fmt.Errorf("reading recipient balance: %w", err)
		}
		recipientKey := "tip:r:" + tipRef
		if _, err = qtx.InsertLedgerEntry(ctx, gen.InsertLedgerEntryParams{
			UserID:           p.walletOwnerID,
			LedgerType:       p.ledgerType,
			Operation:        "earn",
			Amount:           p.net,
			ResultingBalance: recipientBal + p.net,
			Source:           &source,
			Reference:        &tipRef,
			IdempotencyKey:   &recipientKey,
		}); err != nil {
			return gen.Tip{}, fmt.Errorf("inserting recipient ledger entry: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return gen.Tip{}, fmt.Errorf("committing settlement: %w", err)
	}
	return tip, nil
}

func creditsFor(p settleWalletParams) int64 {
	if p.ledgerType == "credits" {
		return p.gross
	}
	return 0
}

func netCreditsFor(p settleWalletParams) int64 {
	if p.ledgerType == "credits" {
		return p.net
	}
	return 0
}

func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// settleFiatTip credits the recipient's credits wallet with netCredits and
// marks the tip completed. Idempotent — a completed tip returns immediately.
func (s *Store) settleFiatTip(ctx context.Context, tipID pgtype.UUID, netCredits int64, walletOwnerID pgtype.UUID) error {
	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	qtx := ledger.New(s.write.WithTx(tx))

	// FOR UPDATE — the row stays locked until commit so a concurrent refund's
	// UPDATE can't slip between this read and SettleTip and leave a ledger
	// credit committed on a refunded tip.
	tip, err := qtx.GetTipForUpdate(ctx, tipID)
	if err != nil {
		return err
	}
	if tip.Status == StatusCompleted {
		return nil // already settled — idempotent
	}
	// 'failed' may revive on a genuine payment-success event — see the
	// service-level guard comment in SettleFiatTip. 'settling' is the
	// service's own claim state (SettleFiatTip claims before routing).
	if tip.Status != StatusPending && tip.Status != StatusFailed && tip.Status != StatusSettling {
		return ErrInvalidStatus
	}

	if netCredits > 0 && walletOwnerID.Valid {
		if err := lockWalletUsers(ctx, tx, walletOwnerID); err != nil {
			return err
		}
		bal, err := latestBalance(ctx, qtx, walletOwnerID, "credits")
		if err != nil {
			return fmt.Errorf("reading recipient balance: %w", err)
		}
		source := LedgerSourceTip
		ref := tipID.String()
		key := "tip:fr:" + tipID.String()
		if _, err = qtx.InsertLedgerEntry(ctx, gen.InsertLedgerEntryParams{
			UserID:           walletOwnerID,
			LedgerType:       "credits",
			Operation:        "earn",
			Amount:           netCredits,
			ResultingBalance: bal + netCredits,
			Source:           &source,
			Reference:        &ref,
			IdempotencyKey:   &key,
		}); err != nil {
			return fmt.Errorf("crediting recipient: %w", err)
		}
	}

	if err := qtx.SettleTip(ctx, gen.SettleTipParams{ID: tipID, NetCredits: netCredits, SettledVia: "credits"}); err != nil {
		return fmt.Errorf("marking tip completed: %w", err)
	}

	return tx.Commit(ctx)
}

// clawbackTip debits the recipient's credits wallet and marks the tip
// refunded — the §125 refund path (payment refunded upstream).
func (s *Store) clawbackTip(ctx context.Context, tipID pgtype.UUID, walletOwnerID pgtype.UUID) error {
	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	qtx := ledger.New(s.write.WithTx(tx))

	// FOR UPDATE — same race as settleFiatTip: the status check and the
	// refund flip must observe one serialized version of the row.
	tip, err := qtx.GetTipForUpdate(ctx, tipID)
	if err != nil {
		return err
	}
	if tip.Status == StatusRefunded {
		return nil // already clawed back
	}
	if tip.Status != StatusCompleted {
		return ErrInvalidStatus
	}

	// Credits-settled tips (fiat fallback, credits-method, OC) put
	// net_credits in the recipient's bonus ledger — reverse them there.
	// Backed-settled tips moved real USDC onchain: nothing was minted to
	// the credits ledger, so the clawback degenerates to a status flip
	// (the donor's payment refund is the payments side; an onchain
	// recovery is a treasury decision, not a ledger write). Historical
	// 'points' tips (ADR-136 — method retired) have net_credits=0 and
	// likewise flip status only.
	clawLedger := "credits"
	clawAmount := tip.NetCredits
	if tip.SettledVia == "backed" {
		clawAmount = 0
	}

	var lockIDs []pgtype.UUID
	if clawAmount > 0 && walletOwnerID.Valid {
		lockIDs = append(lockIDs, walletOwnerID)
	}
	if tip.SenderUserID.Valid && tip.Method == MethodCredits {
		lockIDs = append(lockIDs, tip.SenderUserID)
	}
	if err := lockWalletUsers(ctx, tx, lockIDs...); err != nil {
		return err
	}

	if clawAmount > 0 && walletOwnerID.Valid {
		bal, err := latestBalance(ctx, qtx, walletOwnerID, clawLedger)
		if err != nil {
			return fmt.Errorf("reading recipient balance: %w", err)
		}
		if bal < clawAmount {
			return fmt.Errorf("%w: tip clawback exceeds recipient credit balance (current=%d, clawback=%d)", errpkg.ErrInsufficientBalance, bal, clawAmount)
		}
		source := LedgerSourceTip
		ref := tipID.String()
		key := "tip:cl:" + tipID.String()
		if _, err = qtx.InsertLedgerEntry(ctx, gen.InsertLedgerEntryParams{
			UserID:           walletOwnerID,
			LedgerType:       clawLedger,
			Operation:        "clawback",
			Amount:           -clawAmount,
			ResultingBalance: bal - clawAmount,
			Source:           &source,
			Reference:        &ref,
			IdempotencyKey:   &key,
		}); err != nil {
			return fmt.Errorf("clawing back recipient credits: %w", err)
		}
	}

	// Wallet-method refunds return the sender's spend in the credits
	// ledger — previously a "refund" only clawed back the recipient and
	// the sender's credits were lost permanently.
	if tip.SenderUserID.Valid {
		var refundAmount int64
		ledgerType := tip.Method
		if tip.Method == MethodCredits {
			refundAmount = tip.CreditsAmount
		}
		if refundAmount > 0 {
			bal, err := latestBalance(ctx, qtx, tip.SenderUserID, ledgerType)
			if err != nil {
				return fmt.Errorf("reading sender balance: %w", err)
			}
			source := LedgerSourceTip
			ref := tipID.String()
			key := "tip:sr:" + tipID.String()
			if _, err = qtx.InsertLedgerEntry(ctx, gen.InsertLedgerEntryParams{
				UserID:           tip.SenderUserID,
				LedgerType:       ledgerType,
				Operation:        "refund",
				Amount:           refundAmount,
				ResultingBalance: bal + refundAmount,
				Source:           &source,
				Reference:        &ref,
				IdempotencyKey:   &key,
			}); err != nil {
				return fmt.Errorf("refunding sender: %w", err)
			}
		}
	}

	if err := qtx.UpdateTipStatus(ctx, gen.UpdateTipStatusParams{ID: tipID, Status: StatusRefunded}); err != nil {
		return fmt.Errorf("marking tip refunded: %w", err)
	}

	return tx.Commit(ctx)
}
