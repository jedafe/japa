package tips

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// tipStore is the persistence boundary for tips. *Store satisfies it against
// Postgres; unit tests substitute fakes (mentorship BookingBackend pattern).
type tipStore interface {
	getSettings(ctx context.Context, ownerType string, ownerID pgtype.UUID) (gen.TipSetting, error)
	upsertSettings(ctx context.Context, p gen.UpsertTipSettingsParams) (gen.TipSetting, error)
	getSettingsByOCWebhookSecret(ctx context.Context, secret string) (gen.TipSetting, error)
	setOCCredentials(ctx context.Context, p gen.SetOCCredentialsParams) error
	clearOCCredentials(ctx context.Context, ownerType string, ownerID pgtype.UUID) error
	listSettingsWithOCToken(ctx context.Context) ([]gen.TipSetting, error)
	getSettingsByKofiWebhookSecret(ctx context.Context, secret string) (gen.TipSetting, error)
	setKofiSecret(ctx context.Context, ownerType string, ownerID pgtype.UUID, secret string) error
	clearKofiSecret(ctx context.Context, ownerType string, ownerID pgtype.UUID) error
	setBMCCredentials(ctx context.Context, ownerType string, ownerID pgtype.UUID, slug, token *string) error
	clearBMCCredentials(ctx context.Context, ownerType string, ownerID pgtype.UUID) error
	listSettingsWithBMCToken(ctx context.Context) ([]gen.TipSetting, error)

	createLink(ctx context.Context, p gen.CreateTipExternalLinkParams) (gen.TipExternalLink, error)
	updateLink(ctx context.Context, p gen.UpdateTipExternalLinkParams) (gen.TipExternalLink, error)
	deleteLink(ctx context.Context, id, settingsID pgtype.UUID) error
	listLinks(ctx context.Context, settingsID pgtype.UUID) ([]gen.TipExternalLink, error)
	getLinkByID(ctx context.Context, id pgtype.UUID) (gen.TipExternalLink, error)

	getTip(ctx context.Context, id pgtype.UUID) (gen.Tip, error)
	getTipByIdempotencyKey(ctx context.Context, senderID pgtype.UUID, key string) (gen.Tip, error)
	getTipByOCContributionID(ctx context.Context, ocID string) (gen.Tip, error)
	insertTip(ctx context.Context, p gen.InsertTipParams) (gen.Tip, error)
	refundPendingTip(ctx context.Context, id pgtype.UUID) (int64, error)
	attachTipPayment(ctx context.Context, id, paymentID pgtype.UUID, checkoutURL string) error
	// claimTipSettle transitions pending/failed → settling before money
	// moves; false means the tip already reached a terminal state.
	claimTipSettle(ctx context.Context, id pgtype.UUID) (bool, error)
	settleTip(ctx context.Context, id pgtype.UUID, netCredits int64, settledVia string) error
	// failTip marks a pending tip failed and releases its idempotency key.
	failTip(ctx context.Context, id pgtype.UUID) error
	// insertAuditLog writes a moderation audit trail row (admin refund).
	insertAuditLog(ctx context.Context, actorID pgtype.UUID, action, targetType, targetID, metadata string) error

	listTipsSent(ctx context.Context, senderID pgtype.UUID, limit, offset int32) ([]gen.Tip, error)
	countTipsSent(ctx context.Context, senderID pgtype.UUID) (int32, error)
	listTipsReceived(ctx context.Context, userID pgtype.UUID, limit, offset int32) ([]gen.Tip, error)
	countTipsReceived(ctx context.Context, userID pgtype.UUID) (int32, error)
	getContentTitle(ctx context.Context, contentID pgtype.UUID) (string, error)
	contentTipSummary(ctx context.Context, contentID pgtype.UUID) (gen.ContentTipSummaryRow, error)
	adminListTips(ctx context.Context, p gen.AdminListTipsParams) ([]gen.Tip, error)
	adminCountTips(ctx context.Context, p gen.AdminCountTipsParams) (int32, error)
	adminTipStats(ctx context.Context, since pgtype.Timestamptz) (gen.AdminTipStatsRow, error)
	adminTipStatsByCurrency(ctx context.Context, since pgtype.Timestamptz) ([]gen.AdminTipStatsByCurrencyRow, error)
	listStalePendingTips(ctx context.Context, hours, lim int32) ([]pgtype.UUID, error)
	getUserDisplayNames(ctx context.Context, ids []pgtype.UUID) ([]gen.GetUserDisplayNamesRow, error)
	getOrgDisplayNames(ctx context.Context, ids []pgtype.UUID) ([]gen.GetOrgDisplayNamesRow, error)
	getSpaceNames(ctx context.Context, ids []pgtype.UUID) ([]gen.GetSpacesByIDsRow, error)
	getLegacyTipPoints(ctx context.Context, ids []pgtype.UUID) ([]gen.GetLegacyTipPointsRow, error)
	isMentor(ctx context.Context, userID pgtype.UUID) (bool, error)
	getCurrencyByCode(ctx context.Context, code string) (gen.Currency, error)
	getSpaceTipRecipient(ctx context.Context, spaceID pgtype.UUID) (pgtype.UUID, error)
	checkSpaceMembership(ctx context.Context, spaceID, userID pgtype.UUID) (bool, error)
	checkSpaceOwnership(ctx context.Context, spaceID, userID pgtype.UUID) (bool, error)
	getSpaceModerator(ctx context.Context, spaceID, userID pgtype.UUID) (bool, error)
	getSpaceTipOwner(ctx context.Context, spaceID pgtype.UUID) (pgtype.UUID, error)
	getSpaceBySlug(ctx context.Context, slug string) (gen.GetSpaceBySlugRow, error)
	listTipsBySpace(ctx context.Context, p gen.ListTipsBySpaceParams) ([]gen.Tip, error)
	countTipsBySpace(ctx context.Context, spaceID pgtype.UUID) (int64, error)
	getContentAuthorID(ctx context.Context, contentID pgtype.UUID) (pgtype.UUID, error)
	getUserIDByUsername(ctx context.Context, username string) (pgtype.UUID, error)
	getUserIDByEmail(ctx context.Context, email string) (pgtype.UUID, error)
	getUserEmail(ctx context.Context, userID pgtype.UUID) (string, error)
	getOrgOwnerID(ctx context.Context, orgID pgtype.UUID) (pgtype.UUID, error)

	// settleWalletTip atomically debits sender + credits recipient on the
	// wallet_ledger (advisory-locked pair, deterministic lock order) and
	// inserts the completed tip row — the §125 points/credits path.
	settleWalletTip(ctx context.Context, p settleWalletParams) (gen.Tip, error)
	// settleFiatTip credits the recipient's credits balance and marks the
	// tip completed — the post-payment branch of the fiat path.
	settleFiatTip(ctx context.Context, tipID pgtype.UUID, netCredits int64, walletOwnerID pgtype.UUID) error
	// clawbackTip debits the recipient's credits balance (clawback op) and
	// marks the tip refunded — the §125 refund path.
	clawbackTip(ctx context.Context, tipID pgtype.UUID, walletOwnerID pgtype.UUID) error
}

// Store provides low-level database access for tip operations.
type Store struct {
	read  *gen.Queries
	write *gen.Queries
	db    *db.DB
}

// NewStore creates a Store backed by the given database pool.
func NewStore(database *db.DB) *Store {
	return &Store{
		read:  gen.New(database.Reader),
		write: gen.New(database.Writer),
		db:    database,
	}
}

// isBlocked runs the §41 user_blocks EXISTS check (concrete *Store only —
// test fakes don't reach this path).
func (s *Store) isBlocked(ctx context.Context, a, b pgtype.UUID) (bool, error) {
	return s.read.IsBlocked(ctx, gen.IsBlockedParams{BlockerID: a, BlockedID: b})
}

func (s *Store) getSettings(ctx context.Context, ownerType string, ownerID pgtype.UUID) (gen.TipSetting, error) {
	row, err := s.read.GetTipSettings(ctx, gen.GetTipSettingsParams{OwnerType: ownerType, OwnerID: ownerID})
	if err != nil {
		return gen.TipSetting{}, mapNotFound(err, ErrNotFound)
	}
	return row, nil
}

func (s *Store) upsertSettings(ctx context.Context, p gen.UpsertTipSettingsParams) (gen.TipSetting, error) {
	row, err := s.write.UpsertTipSettings(ctx, p)
	if err != nil {
		return gen.TipSetting{}, fmt.Errorf("upserting tip settings: %w", err)
	}
	return row, nil
}

func (s *Store) getSettingsByOCWebhookSecret(ctx context.Context, secret string) (gen.TipSetting, error) {
	row, err := s.read.GetTipSettingsByOCWebhookSecret(ctx, &secret)
	if err != nil {
		return gen.TipSetting{}, mapNotFound(err, ErrNotFound)
	}
	return row, nil
}

func (s *Store) setOCCredentials(ctx context.Context, p gen.SetOCCredentialsParams) error {
	return s.write.SetOCCredentials(ctx, p)
}

func (s *Store) clearOCCredentials(ctx context.Context, ownerType string, ownerID pgtype.UUID) error {
	return s.write.ClearOCCredentials(ctx, gen.ClearOCCredentialsParams{OwnerType: ownerType, OwnerID: ownerID})
}

func (s *Store) listSettingsWithOCToken(ctx context.Context) ([]gen.TipSetting, error) {
	return s.read.ListTipSettingsWithOCToken(ctx)
}

func (s *Store) getSettingsByKofiWebhookSecret(ctx context.Context, secret string) (gen.TipSetting, error) {
	row, err := s.read.GetTipSettingsByKofiWebhookSecret(ctx, &secret)
	if err != nil {
		return gen.TipSetting{}, mapNotFound(err, ErrNotFound)
	}
	return row, nil
}

func (s *Store) setKofiSecret(ctx context.Context, ownerType string, ownerID pgtype.UUID, secret string) error {
	return s.write.SetKofiCredentials(ctx, gen.SetKofiCredentialsParams{OwnerType: ownerType, OwnerID: ownerID, KofiWebhookSecret: &secret})
}

func (s *Store) clearKofiSecret(ctx context.Context, ownerType string, ownerID pgtype.UUID) error {
	return s.write.ClearKofiCredentials(ctx, gen.ClearKofiCredentialsParams{OwnerType: ownerType, OwnerID: ownerID})
}

func (s *Store) setBMCCredentials(ctx context.Context, ownerType string, ownerID pgtype.UUID, slug, token *string) error {
	return s.write.SetBMCCredentials(ctx, gen.SetBMCCredentialsParams{OwnerType: ownerType, OwnerID: ownerID, BmcPageSlug: slug, BmcApiTokenEncrypted: token})
}

func (s *Store) clearBMCCredentials(ctx context.Context, ownerType string, ownerID pgtype.UUID) error {
	return s.write.ClearBMCCredentials(ctx, gen.ClearBMCCredentialsParams{OwnerType: ownerType, OwnerID: ownerID})
}

func (s *Store) listSettingsWithBMCToken(ctx context.Context) ([]gen.TipSetting, error) {
	return s.read.ListTipSettingsWithBMCToken(ctx)
}

func (s *Store) createLink(ctx context.Context, p gen.CreateTipExternalLinkParams) (gen.TipExternalLink, error) {
	return s.write.CreateTipExternalLink(ctx, p)
}

func (s *Store) updateLink(ctx context.Context, p gen.UpdateTipExternalLinkParams) (gen.TipExternalLink, error) {
	row, err := s.write.UpdateTipExternalLink(ctx, p)
	if err != nil {
		return gen.TipExternalLink{}, mapNotFound(err, ErrNotFound)
	}
	return row, nil
}

func (s *Store) deleteLink(ctx context.Context, id, settingsID pgtype.UUID) error {
	return s.write.DeleteTipExternalLink(ctx, gen.DeleteTipExternalLinkParams{ID: id, TipSettingsID: settingsID})
}

func (s *Store) listLinks(ctx context.Context, settingsID pgtype.UUID) ([]gen.TipExternalLink, error) {
	return s.read.ListTipExternalLinks(ctx, settingsID)
}

func (s *Store) getLinkByID(ctx context.Context, id pgtype.UUID) (gen.TipExternalLink, error) {
	row, err := s.read.GetTipExternalLinkByID(ctx, id)
	if err != nil {
		return gen.TipExternalLink{}, mapNotFound(err, ErrNotFound)
	}
	return row, nil
}

func (s *Store) getTip(ctx context.Context, id pgtype.UUID) (gen.Tip, error) {
	row, err := s.read.GetTip(ctx, id)
	if err != nil {
		return gen.Tip{}, mapNotFound(err, ErrNotFound)
	}
	return row, nil
}

func (s *Store) getTipByIdempotencyKey(ctx context.Context, senderID pgtype.UUID, key string) (gen.Tip, error) {
	row, err := s.read.GetTipByIdempotencyKey(ctx, gen.GetTipByIdempotencyKeyParams{SenderUserID: senderID, IdempotencyKey: &key})
	if err != nil {
		return gen.Tip{}, mapNotFound(err, ErrNotFound)
	}
	return row, nil
}

func (s *Store) getTipByOCContributionID(ctx context.Context, ocID string) (gen.Tip, error) {
	row, err := s.read.GetTipByOCContributionID(ctx, &ocID)
	if err != nil {
		return gen.Tip{}, mapNotFound(err, ErrNotFound)
	}
	return row, nil
}

func (s *Store) insertTip(ctx context.Context, p gen.InsertTipParams) (gen.Tip, error) {
	t, err := s.write.InsertTip(ctx, p)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return gen.Tip{}, ErrDuplicateKey
		}
		return gen.Tip{}, err
	}
	return t, nil
}

// refundPendingTip flips pending→refunded atomically and reports rows
// affected — 0 means the tip moved on (settled/refunded) and the caller
// re-dispatches on the real status instead of overwriting it.
func (s *Store) refundPendingTip(ctx context.Context, id pgtype.UUID) (int64, error) {
	return s.write.RefundPendingTip(ctx, id)
}

func (s *Store) attachTipPayment(ctx context.Context, id, paymentID pgtype.UUID, checkoutURL string) error {
	return s.write.AttachTipPayment(ctx, gen.AttachTipPaymentParams{ID: id, PaymentID: paymentID, CheckoutUrl: &checkoutURL})
}

func (s *Store) listStalePendingTips(ctx context.Context, hours int32, lim int32) ([]pgtype.UUID, error) {
	return s.read.ListStalePendingTips(ctx, gen.ListStalePendingTipsParams{Hours: hours, Lim: lim})
}

func (s *Store) adminTipStatsByCurrency(ctx context.Context, since pgtype.Timestamptz) ([]gen.AdminTipStatsByCurrencyRow, error) {
	return s.read.AdminTipStatsByCurrency(ctx, since)
}

func (s *Store) claimTipSettle(ctx context.Context, id pgtype.UUID) (bool, error) {
	n, err := s.write.ClaimTipSettle(ctx, id)
	return n > 0, err
}

func (s *Store) settleTip(ctx context.Context, id pgtype.UUID, netCredits int64, settledVia string) error {
	return s.write.SettleTip(ctx, gen.SettleTipParams{ID: id, NetCredits: netCredits, SettledVia: settledVia})
}

func (s *Store) failTip(ctx context.Context, id pgtype.UUID) error {
	return s.write.FailTip(ctx, id)
}

// insertAuditLog records the admin refund in audit_logs (same shape as the
// other moderation writes — actor, action, target, jsonb metadata). The
// string target scans into its uuid form client-side exactly as the
// server-side cast did — an unparseable value errors before the write.
func (s *Store) insertAuditLog(ctx context.Context, actorID pgtype.UUID, action, targetType, targetID, metadata string) error {
	var targetUUID pgtype.UUID

	if err := targetUUID.Scan(targetID); err != nil {
		return err
	}

	_, err := gen.New(s.db.Writer).CreateAuditLog(ctx, gen.CreateAuditLogParams{
		ActorUserID: actorID,
		ActionType:  action,
		TargetType:  &targetType,
		TargetID:    targetUUID,
		Metadata:    json.RawMessage(metadata),
	})

	return err
}

func (s *Store) listTipsSent(ctx context.Context, senderID pgtype.UUID, limit, offset int32) ([]gen.Tip, error) {
	return s.read.ListTipsSent(ctx, gen.ListTipsSentParams{SenderUserID: senderID, PageLimit: limit, PageOffset: offset})
}

func (s *Store) countTipsSent(ctx context.Context, senderID pgtype.UUID) (int32, error) {
	return s.read.CountTipsSent(ctx, senderID)
}

func (s *Store) listTipsReceived(ctx context.Context, userID pgtype.UUID, limit, offset int32) ([]gen.Tip, error) {
	return s.read.ListTipsReceived(ctx, gen.ListTipsReceivedParams{WalletUserID: userID, PageLimit: limit, PageOffset: offset})
}

func (s *Store) countTipsReceived(ctx context.Context, userID pgtype.UUID) (int32, error) {
	return s.read.CountTipsReceived(ctx, userID)
}

func (s *Store) getContentTitle(ctx context.Context, contentID pgtype.UUID) (string, error) {
	t, err := s.read.GetContentTitle(ctx, contentID)
	if err != nil {
		return "", mapNotFound(err, ErrNotFound)
	}
	return t, nil
}

func (s *Store) contentTipSummary(ctx context.Context, contentID pgtype.UUID) (gen.ContentTipSummaryRow, error) {
	return s.read.ContentTipSummary(ctx, contentID)
}

func (s *Store) adminListTips(ctx context.Context, p gen.AdminListTipsParams) ([]gen.Tip, error) {
	return s.read.AdminListTips(ctx, p)
}

func (s *Store) adminCountTips(ctx context.Context, p gen.AdminCountTipsParams) (int32, error) {
	return s.read.AdminCountTips(ctx, p)
}

func (s *Store) adminTipStats(ctx context.Context, since pgtype.Timestamptz) (gen.AdminTipStatsRow, error) {
	return s.read.AdminTipStats(ctx, since)
}

func (s *Store) getUserDisplayNames(ctx context.Context, ids []pgtype.UUID) ([]gen.GetUserDisplayNamesRow, error) {
	return s.read.GetUserDisplayNames(ctx, ids)
}

func (s *Store) getOrgDisplayNames(ctx context.Context, ids []pgtype.UUID) ([]gen.GetOrgDisplayNamesRow, error) {
	return s.read.GetOrgDisplayNames(ctx, ids)
}

func (s *Store) getSpaceNames(ctx context.Context, ids []pgtype.UUID) ([]gen.GetSpacesByIDsRow, error) {
	return s.read.GetSpacesByIDs(ctx, ids)
}

func (s *Store) getLegacyTipPoints(ctx context.Context, ids []pgtype.UUID) ([]gen.GetLegacyTipPointsRow, error) {
	return s.read.GetLegacyTipPoints(ctx, ids)
}

func (s *Store) isMentor(ctx context.Context, userID pgtype.UUID) (bool, error) {
	v, err := s.read.IsMentorProfile(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return v, nil
}

func (s *Store) getCurrencyByCode(ctx context.Context, code string) (gen.Currency, error) {
	row, err := s.read.GetCurrencyByCode(ctx, code)
	if err != nil {
		return gen.Currency{}, mapNotFound(err, ErrNotFound)
	}
	return row, nil
}

func (s *Store) getContentAuthorID(ctx context.Context, contentID pgtype.UUID) (pgtype.UUID, error) {
	id, err := s.read.GetContentAuthorID(ctx, contentID)
	if err != nil {
		return pgtype.UUID{}, mapNotFound(err, ErrNotFound)
	}
	return id, nil
}

func (s *Store) getUserIDByUsername(ctx context.Context, username string) (pgtype.UUID, error) {
	row, err := s.read.GetUserByUsername(ctx, username)
	if err != nil {
		return pgtype.UUID{}, mapNotFound(err, ErrNotFound)
	}
	return row.UserID, nil
}

func (s *Store) getUserIDByEmail(ctx context.Context, email string) (pgtype.UUID, error) {
	id, err := s.read.GetUserIDByEmail(ctx, email)
	if err != nil {
		return pgtype.UUID{}, mapNotFound(err, ErrNotFound)
	}
	return id, nil
}

func (s *Store) getUserEmail(ctx context.Context, userID pgtype.UUID) (string, error) {
	return s.read.GetUserEmail(ctx, userID)
}

// getSpaceTipOwner resolves who administers a space's tips — approved owner,
// falling back to creator_user_id. Unlike getSpaceTipRecipient it performs NO
// eligibility checks — owners must retain write access to DISABLE tips even
// when the space has become ineligible (suspended, archived, turned paid).
func (s *Store) getSpaceTipOwner(ctx context.Context, spaceID pgtype.UUID) (pgtype.UUID, error) {
	ownerID, err := s.read.GetSpaceOwnerUserID(ctx, spaceID)
	if err == nil && ownerID.Valid {
		return ownerID, nil
	}
	row, rerr := s.read.GetSpaceTipEligibility(ctx, spaceID)
	if rerr != nil || !row.CreatorUserID.Valid {
		return pgtype.UUID{}, ErrNotFound
	}
	return row.CreatorUserID, nil
}

// checkSpaceOwnership reports whether the user is an approved owner member.
func (s *Store) checkSpaceOwnership(ctx context.Context, spaceID, userID pgtype.UUID) (bool, error) {
	return s.read.CheckSpaceOwnership(ctx, gen.CheckSpaceOwnershipParams{SpaceID: spaceID, UserID: userID})
}

// getSpaceModerator returns whether the user is an assigned space moderator.
func (s *Store) getSpaceModerator(ctx context.Context, spaceID, userID pgtype.UUID) (bool, error) {
	_, err := s.read.GetSpaceModerator(ctx, gen.GetSpaceModeratorParams{SpaceID: spaceID, UserID: userID})
	if err != nil {
		return false, nil // sql.ErrNoRows → not a moderator
	}
	return true, nil
}

// getSpaceTipRecipient resolves the wallet owner for a space tip — the
// space's approved owner, falling back to creator_user_id. Eligibility per
// §05: member-created custom spaces only (level='custom' +
// creator_user_id set + active + not wiki_only).
func (s *Store) getSpaceTipRecipient(ctx context.Context, spaceID pgtype.UUID) (pgtype.UUID, error) {
	space, err := s.read.GetSpaceTipEligibility(ctx, spaceID)
	if err != nil {
		return pgtype.UUID{}, ErrNotFound
	}
	if space.Level != "custom" || !space.CreatorUserID.Valid ||
		space.Status != "active" || space.DeletedAt.Valid || space.WikiOnly {
		return pgtype.UUID{}, ErrTipsNotAllowed
	}
	// Monetization is mutually exclusive (§05): a space either accepts
	// voluntary tips OR charges a compulsory membership fee — never both.
	if space.Visibility == "paid" || space.JoiningPerm == "paid" {
		return pgtype.UUID{}, ErrTipsNotAllowed
	}
	ownerID, err := s.read.GetSpaceOwnerUserID(ctx, spaceID)
	if err != nil || !ownerID.Valid {
		return space.CreatorUserID, nil
	}
	return ownerID, nil
}

func (s *Store) checkSpaceMembership(ctx context.Context, spaceID, userID pgtype.UUID) (bool, error) {
	return s.read.CheckSpaceMembership(ctx, gen.CheckSpaceMembershipParams{SpaceID: spaceID, UserID: userID})
}

func (s *Store) getSpaceBySlug(ctx context.Context, slug string) (gen.GetSpaceBySlugRow, error) {
	return s.read.GetSpaceBySlug(ctx, slug)
}

func (s *Store) listTipsBySpace(ctx context.Context, p gen.ListTipsBySpaceParams) ([]gen.Tip, error) {
	return s.read.ListTipsBySpace(ctx, p)
}

func (s *Store) countTipsBySpace(ctx context.Context, spaceID pgtype.UUID) (int64, error) {
	return s.read.CountTipsBySpace(ctx, spaceID)
}

func (s *Store) getOrgOwnerID(ctx context.Context, orgID pgtype.UUID) (pgtype.UUID, error) {
	org, err := s.read.GetOrganizationByID(ctx, orgID)
	if err != nil {
		return pgtype.UUID{}, mapNotFound(err, ErrNotFound)
	}
	return org.OwnerUserID, nil
}

// mapNotFound converts pgx.ErrNoRows into the package sentinel while
// preserving other errors.
func mapNotFound(err error, sentinel error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return sentinel
	}
	return err
}
