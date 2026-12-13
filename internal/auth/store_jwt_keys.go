package auth

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jedafe/japa/internal/crypto"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// JWTKeyRow represents an active JWT signing key loaded from the database.
type JWTKeyRow struct {
	KID       string
	Secret    []byte
	CreatedAt time.Time
}

// JWTKeyStore provides DB-backed persistence for JWT signing keys.
type JWTKeyStore struct {
	db *db.DB
}

// NewJWTKeyStore creates a JWTKeyStore backed by the given database.
func NewJWTKeyStore(database *db.DB) *JWTKeyStore {
	return &JWTKeyStore{db: database}
}

// GetActiveKeys loads all active signing keys from the database, ordered
// by created_at descending so the most recently added key is first.
// Secrets are decrypted using internal/crypto (AES-256-GCM via JC_ENCRYPTION_KEY).
func (s *JWTKeyStore) GetActiveKeys(ctx context.Context) ([]JWTKeyRow, error) {
	rows, err := gen.New(s.db.Reader).GetActiveJWTSigningKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("querying active JWT signing keys: %w", err)
	}

	var keys []JWTKeyRow

	for _, gr := range rows {
		plaintext, err := crypto.Decrypt(gr.Secret)
		if err != nil {
			slog.Error("decrypting JWT signing key secret", "kid", gr.Kid, "error", err)
			continue
		}

		keys = append(keys, JWTKeyRow{
			KID:       gr.Kid,
			Secret:    []byte(plaintext),
			CreatedAt: gr.CreatedAt.Time,
		})
	}

	return keys, nil
}

// InsertKey persists a new signing key to the database. The secret is
// encrypted before storage. If a key with the same kid already exists,
// the insert is skipped (upsert semantics via ON CONFLICT).
func (s *JWTKeyStore) InsertKey(ctx context.Context, kid string, secret []byte) error {
	encrypted, err := crypto.Encrypt(string(secret))
	if err != nil {
		return fmt.Errorf("encrypting JWT signing key: %w", err)
	}

	err = gen.New(s.db.Writer).InsertJWTSigningKey(ctx, gen.InsertJWTSigningKeyParams{
		Kid:    kid,
		Secret: encrypted,
	})
	if err != nil {
		return fmt.Errorf("inserting JWT signing key: %w", err)
	}

	return nil
}

// RetireKey marks a signing key as inactive. Tokens signed with this kid
// will no longer validate after this call. Only call this after all tokens
// using this kid have expired (wait at least AccessTokenTTL after stopping use).
func (s *JWTKeyStore) RetireKey(ctx context.Context, kid string) error {
	err := gen.New(s.db.Writer).RetireJWTSigningKey(ctx, kid)
	if err != nil {
		return fmt.Errorf("retiring JWT signing key: %w", err)
	}

	return nil
}
