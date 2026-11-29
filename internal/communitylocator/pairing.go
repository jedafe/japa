// Package communitylocator — pairing.go implements the ADR-141 phase-2
// pairing ceremony backend: credential generation (displayed once, stored
// encrypted), the discriminating secret resolver, and round-trip verification
// stamping.
//
// Ref: japaconnect-engineering/adr/ADR-141-oga9-community-locator-integration.md
package communitylocator

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/crypto"
)

// GeneratePairing creates a fresh pairing credential for an organisation,
// stores it encrypted in pairing_credential_ref, and clears any prior
// round-trip verification — a re-paired org must prove the new credential.
// The raw credential is returned exactly once, for display to the claiming
// admin; it is never retrievable again.
func (s *SyncService) GeneratePairing(ctx context.Context, orgID pgtype.UUID) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("pairing: entropy: %w", err)
	}
	credential := base64.RawURLEncoding.EncodeToString(raw)
	ciphertext, err := crypto.Encrypt(credential)
	if err != nil {
		return "", fmt.Errorf("pairing: encrypt: %w", err)
	}
	if err := s.store.setPairingCredential(ctx, orgID, ciphertext); err != nil {
		return "", fmt.Errorf("pairing: persist: %w", err)
	}
	return credential, nil
}

// PairingSecretResolver resolves pairing credential references in both
// supported forms: env:NAME references (manual pairing) and v1:… AES-256-GCM
// ciphertext (ceremony-generated, platform crypto idiom). Anything else fails
// closed.
func PairingSecretResolver() SecretResolver {
	env := EnvSecretResolver()
	return func(ctx context.Context, ref string) (string, error) {
		switch {
		case strings.HasPrefix(ref, "env:"):
			return env(ctx, ref)
		case strings.HasPrefix(ref, "v1:"):
			return crypto.Decrypt(ref)
		default:
			return "", fmt.Errorf("unrecognised credential reference form")
		}
	}
}
