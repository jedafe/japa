package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// TOTPStoreImpl implements TOTPStore using the application database.
type TOTPStoreImpl struct {
	db *db.DB
}

// NewTOTPStore creates a TOTPStoreImpl backed by the given database.
func NewTOTPStore(database *db.DB) *TOTPStoreImpl {
	return &TOTPStoreImpl{db: database}
}

// GetTOTPSecret retrieves the TOTP credential for a user.
func (s *TOTPStoreImpl) GetTOTPSecret(ctx context.Context, userID pgtype.UUID) (*TOTPRecord, error) {
	row, err := gen.New(s.db.Reader).GetTOTPSecretEncrypted(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("querying TOTP secret: %w", err)
	}

	return &TOTPRecord{
		SecretEncrypted: row.SecretEncrypted,
		Enabled:         row.Enabled,
	}, nil
}

// UpsertTOTPSecret inserts or updates the TOTP secret for a user.
// The secret is stored encrypted; enabled_at is left NULL until EnableTOTP.
func (s *TOTPStoreImpl) UpsertTOTPSecret(ctx context.Context, userID pgtype.UUID, secretEncrypted string) error {
	if err := gen.New(s.db.Writer).UpsertTOTPSecret(ctx, gen.UpsertTOTPSecretParams{
		UserID:          userID,
		SecretEncrypted: secretEncrypted,
	}); err != nil {
		return fmt.Errorf("upserting TOTP secret: %w", err)
	}

	return nil
}

// EnableTOTP marks 2FA as enabled for a user by setting enabled_at.
func (s *TOTPStoreImpl) EnableTOTP(ctx context.Context, userID pgtype.UUID) error {
	tag, err := gen.New(s.db.Writer).EnableTOTPConditional(ctx, userID)
	if err != nil {
		return fmt.Errorf("enabling TOTP: %w", err)
	}

	if tag == 0 {
		return errors.New("TOTP credential not found or already enabled")
	}

	return nil
}

// DisableTOTP marks 2FA as disabled for a user by clearing enabled_at.
func (s *TOTPStoreImpl) DisableTOTP(ctx context.Context, userID pgtype.UUID) error {
	tag, err := gen.New(s.db.Writer).DisableTOTP(ctx, userID)
	if err != nil {
		return fmt.Errorf("disabling TOTP: %w", err)
	}

	if tag == 0 {
		return errors.New("TOTP is not enabled for this user")
	}

	return nil
}

// HasTOTPEnrolled reports whether the user has an active (enabled) TOTP
// enrollment. Implements auth.TOTPEnrollmentChecker for the
// RequireTOTPForAdmin middleware (Section 02 — auth.totp.required_for_admin).
// Returns false when no credential row exists or when enabled_at IS NULL.
func (s *TOTPStoreImpl) HasTOTPEnrolled(ctx context.Context, userID pgtype.UUID) (bool, error) {
	enabled, err := gen.New(s.db.Reader).GetTOTPEnrolled(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}

		return false, fmt.Errorf("querying TOTP enrollment: %w", err)
	}

	return enabled, nil
}

// SaveBackupCodes stores hashed backup codes for a user.
func (s *TOTPStoreImpl) SaveBackupCodes(ctx context.Context, userID pgtype.UUID, hashedCodes []string) error {
	encoded, err := encodeBackupHashes(hashedCodes)
	if err != nil {
		return fmt.Errorf("encoding backup codes: %w", err)
	}

	err = gen.New(s.db.Writer).UpdateTOTPBackupCodes(ctx, gen.UpdateTOTPBackupCodesParams{
		BackupCodes: encoded,
		UserID:      userID,
	})
	if err != nil {
		return fmt.Errorf("saving backup codes: %w", err)
	}

	return nil
}

// GetUserEmail retrieves the email for a user, used as the account label
// in the TOTP QR code so authenticator apps display the correct identity.
func (s *TOTPStoreImpl) GetUserEmail(ctx context.Context, userID pgtype.UUID) (string, error) {
	email, err := gen.New(s.db.Reader).GetUserEmail(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("querying user email: %w", err)
	}

	return email, nil
}

// OAuthStoreImpl implements OAuthStore using the application database.
type OAuthStoreImpl struct {
	db *db.DB
}

// NewOAuthStore creates an OAuthStoreImpl backed by the given database.
func NewOAuthStore(database *db.DB) *OAuthStoreImpl {
	return &OAuthStoreImpl{db: database}
}

// pgtextFromPtr adapts sqlc's *string nullable-text shape to the domain's
// pgtype.Text — same NULL semantics, different representation.
func pgtextFromPtr(p *string) pgtype.Text {
	if p == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *p, Valid: true}
}

// GetOAuthAccount retrieves a linked OAuth account by provider and provider user ID.
func (s *OAuthStoreImpl) GetOAuthAccount(ctx context.Context, provider, providerUserID string) (*OAuthAccount, error) {
	row, err := gen.New(s.db.Reader).GetOAuthAccount(ctx, gen.GetOAuthAccountParams{
		Provider:       provider,
		ProviderUserID: providerUserID,
	})
	if err != nil {
		return nil, fmt.Errorf("querying OAuth account: %w", err)
	}

	return &OAuthAccount{
		ID:             row.ID,
		UserID:         row.UserID,
		Provider:       row.Provider,
		ProviderUserID: row.ProviderUserID,
	}, nil
}

// LinkOAuthAccount creates a new OAuth account linkage. ON CONFLICT DO
// NOTHING keeps the call idempotent — callers verify the resolved owner via
// GetOAuthAccount afterwards so a (provider, provider_user_id) link pointing
// at a different user surfaces as a conflict, not a silent session grant.
func (s *OAuthStoreImpl) LinkOAuthAccount(ctx context.Context, userID pgtype.UUID, provider, providerUserID string) error {
	if err := gen.New(s.db.Writer).LinkOAuthAccountIfFree(ctx, gen.LinkOAuthAccountIfFreeParams{
		UserID:         userID,
		Provider:       provider,
		ProviderUserID: providerUserID,
	}); err != nil {
		return fmt.Errorf("linking OAuth account: %w", err)
	}

	return nil
}

// GetUserByEmail looks up a user by email within a platform.
// Delegates to the auth DBStore query pattern.
func (s *OAuthStoreImpl) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	row, err := gen.New(s.db.Reader).GetUserAuthRecordByEmail(ctx, email)
	if err != nil {
		return nil, fmt.Errorf("querying user by email: %w", err)
	}

	return &User{
		ID:              row.ID,
		Email:           row.Email,
		PasswordHash:    pgtextFromPtr(row.PasswordHash),
		Username:        row.Username,
		ProfileType:     row.ProfileType,
		Status:          row.Status,
		EmailVerifiedAt: row.EmailVerifiedAt,
		IsBot:           row.IsBot,
	}, nil
}

// GetUserByID looks up a user by primary key — the OAuth callback needs the
// full status/bot/email-verification fields to enforce the same login gates
// as the password path (§02, ADR-068).
func (s *OAuthStoreImpl) GetUserByID(ctx context.Context, userID pgtype.UUID) (*User, error) {
	row, err := gen.New(s.db.Reader).GetUserAuthRecordByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("querying user by id: %w", err)
	}

	return &User{
		ID:              row.ID,
		Email:           row.Email,
		PasswordHash:    pgtextFromPtr(row.PasswordHash),
		Username:        row.Username,
		ProfileType:     row.ProfileType,
		Status:          row.Status,
		EmailVerifiedAt: row.EmailVerifiedAt,
		IsBot:           row.IsBot,
	}, nil
}
