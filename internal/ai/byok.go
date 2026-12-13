// Package ai — byok.go implements BYOK (bring-your-own-key): an
// admin-curated allowlist of provider types (ai_byok_providers) plus
// encrypted per-user credentials (user_ai_keys). A BYOK turn resolves the
// caller's key into an ephemeral Provider and dispatches to it directly —
// never through the platform Dispatcher, so a rejected user key can never
// silently fall back to platform keys or burn platform quota.
//
// Ref: docs/superpowers/specs/2026-10-19-ai-byok-design.md
package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jedafe/japa/internal/crypto"
	"github.com/jedafe/japa/internal/db/gen"
)

// ErrByokKeyInUse is returned when the submitted key is already attached to
// a different account — the same credential appearing on multiple Japa
// accounts is a strong stolen-key laundering signal.
var ErrByokKeyInUse = errors.New("ai: byok key already in use on another account")

// byokKeyHash fingerprints a submitted key for the cross-account dedup
// check. sha256 over the trimmed plaintext — high-entropy input, no salt.
func byokKeyHash(apiKey string) string {
	sum := sha256.Sum256([]byte(apiKey))
	return hex.EncodeToString(sum[:])
}

// BYOK sentinels — mapped to HTTP codes by byokErrorStatus (byok_handlers.go)
// and writeAgentError (agent_handlers.go).
var (
	ErrByokProviderNotFound = errors.New("ai: byok provider not found")
	ErrByokProviderDisabled = errors.New("ai: byok provider is disabled")
	ErrAIKeyNotFound        = errors.New("ai: user ai key not found")
	ErrByokModelNotAllowed  = errors.New("ai: model is not in the byok provider catalog")
	// ErrByokKeyAlreadyAdded is the same-account duplicate: the caller already
	// has a row for this exact credential. Distinct from ErrByokKeyInUse so the
	// client gets an accurate "you already added it" message rather than the
	// stolen-key laundering warning.
	ErrByokKeyAlreadyAdded = errors.New("ai: byok key already added to this account")
)

// SupportedByokProviderTypes returns the provider_type values users may
// attach keys for — the subset of SupportedProviderTypes whose auth and
// endpoint shapes work without an admin-configured base URL. Keep in sync
// with the ai_byok_providers CHECK constraint (migration 000890).
func SupportedByokProviderTypes() []string {
	return []string{"openai", "anthropic", "groq", "perplexity"}
}

// ByokProvider is one row of the admin-curated BYOK allowlist: the
// "storefront" entry describing which provider type a user may attach a
// key for, which models that key unlocks, and the affiliate signup link.
type ByokProvider struct {
	ID             pgtype.UUID `json:"id"`
	ProviderType   string      `json:"provider_type"`
	DisplayName    string      `json:"display_name"`
	Models         []ModelInfo `json:"models"`
	SignupURL      string      `json:"signup_url"`
	SignupLabel    string      `json:"signup_label"`
	Enabled        bool        `json:"enabled"`
	ReferralClicks int         `json:"referral_clicks"`
	CreatedAt      time.Time   `json:"created_at"`
	UpdatedAt      time.Time   `json:"updated_at"`
}

// HasModel reports whether model is in the provider's curated catalog.
func (p ByokProvider) HasModel(model string) bool {
	if model == "" {
		return false
	}

	for _, m := range p.Models {
		if m.ID == model {
			return true
		}
	}

	return false
}

// ByokProviderStore provides DB access for the ai_byok_providers table.
type ByokProviderStore struct {
	read  *pgxpool.Pool
	write *pgxpool.Pool
}

// NewByokProviderStore creates a ByokProviderStore backed by the given pools.
func NewByokProviderStore(read, write *pgxpool.Pool) *ByokProviderStore {
	return &ByokProviderStore{read: read, write: write}
}

// --- generated-row adapters -------------------------------------------------
// pgtype.Timestamptz → time.Time conversion preserves validity: invalid
// scans zero time, matching the pre-conversion pgx scan semantics.

func byokProviderFromGen(id pgtype.UUID, providerType, displayName, signupURL, signupLabel string, models json.RawMessage, enabled bool, referralClicks int32, createdAt, updatedAt pgtype.Timestamptz) ByokProvider {
	bp := ByokProvider{
		ID:             id,
		ProviderType:   providerType,
		DisplayName:    displayName,
		SignupURL:      signupURL,
		SignupLabel:    signupLabel,
		Enabled:        enabled,
		ReferralClicks: int(referralClicks),
		CreatedAt:      createdAt.Time,
		UpdatedAt:      updatedAt.Time,
		Models:         []ModelInfo{},
	}
	if len(models) > 0 {
		_ = json.Unmarshal(models, &bp.Models)
	}
	return bp
}

func byokProviderFromListRow(r gen.ListAIByokProvidersRow) ByokProvider {
	return byokProviderFromGen(r.ID, r.ProviderType, r.DisplayName, r.SignupUrl, r.SignupLabel, r.Models, r.Enabled, r.ReferralClicks, r.CreatedAt, r.UpdatedAt)
}

func byokProviderFromEnabledRow(r gen.ListEnabledAIByokProvidersRow) ByokProvider {
	return byokProviderFromGen(r.ID, r.ProviderType, r.DisplayName, r.SignupUrl, r.SignupLabel, r.Models, r.Enabled, r.ReferralClicks, r.CreatedAt, r.UpdatedAt)
}

func byokProviderFromGetRow(r gen.GetAIByokProviderRow) ByokProvider {
	return byokProviderFromGen(r.ID, r.ProviderType, r.DisplayName, r.SignupUrl, r.SignupLabel, r.Models, r.Enabled, r.ReferralClicks, r.CreatedAt, r.UpdatedAt)
}

func byokProviderFromCreateRow(r gen.CreateAIByokProviderRow) ByokProvider {
	return byokProviderFromGen(r.ID, r.ProviderType, r.DisplayName, r.SignupUrl, r.SignupLabel, r.Models, r.Enabled, r.ReferralClicks, r.CreatedAt, r.UpdatedAt)
}

func byokProviderFromUpdateRow(r gen.UpdateAIByokProviderRow) ByokProvider {
	return byokProviderFromGen(r.ID, r.ProviderType, r.DisplayName, r.SignupUrl, r.SignupLabel, r.Models, r.Enabled, r.ReferralClicks, r.CreatedAt, r.UpdatedAt)
}

// userAIKeyFromGen rebuilds the joined key row including the decrypt-for-
// masking step — the masked placeholder contract is unchanged.
func userAIKeyFromGen(id, userID, byokProviderID pgtype.UUID, label, encryptedKey, status, lastError string, createdAt, updatedAt pgtype.Timestamptz, provider ByokProvider) UserAIKey {
	k := UserAIKey{
		ID:             id,
		UserID:         userID,
		ByokProviderID: byokProviderID,
		Label:          label,
		Status:         status,
		LastError:      lastError,
		CreatedAt:      createdAt.Time,
		UpdatedAt:      updatedAt.Time,
		Provider:       provider,
	}
	if encryptedKey != "" {
		if plain, err := crypto.Decrypt(encryptedKey); err == nil {
			k.APIKeyMasked = maskAPIKey(plain)
		} else {
			k.APIKeyMasked = "****"
		}
	}
	return k
}

func userAIKeyFromListRow(r gen.ListUserAIKeysRow) UserAIKey {
	bp := byokProviderFromGen(r.ProviderID, r.ProviderType, r.DisplayName, r.SignupUrl, r.SignupLabel, r.Models, r.Enabled, r.ReferralClicks, r.ProviderCreatedAt, r.ProviderUpdatedAt)
	return userAIKeyFromGen(r.ID, r.UserID, r.ByokProviderID, r.Label, r.ApiKeyEncrypted, r.Status, r.LastError, r.CreatedAt, r.UpdatedAt, bp)
}

func userAIKeyFromGetRow(r gen.GetUserAIKeyRow) UserAIKey {
	bp := byokProviderFromGen(r.ProviderID, r.ProviderType, r.DisplayName, r.SignupUrl, r.SignupLabel, r.Models, r.Enabled, r.ReferralClicks, r.ProviderCreatedAt, r.ProviderUpdatedAt)
	return userAIKeyFromGen(r.ID, r.UserID, r.ByokProviderID, r.Label, r.ApiKeyEncrypted, r.Status, r.LastError, r.CreatedAt, r.UpdatedAt, bp)
}

// List returns all BYOK provider rows ordered by display_name.
func (s *ByokProviderStore) List(ctx context.Context) ([]ByokProvider, error) {
	rows, err := gen.New(s.read).ListAIByokProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing ai_byok_providers: %w", err)
	}

	out := make([]ByokProvider, 0, len(rows))
	for _, r := range rows {
		out = append(out, byokProviderFromListRow(r))
	}

	return out, nil
}

// ListEnabled returns enabled BYOK providers only — the user-facing
// storefront list.
func (s *ByokProviderStore) ListEnabled(ctx context.Context) ([]ByokProvider, error) {
	rows, err := gen.New(s.read).ListEnabledAIByokProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing enabled ai_byok_providers: %w", err)
	}

	out := make([]ByokProvider, 0, len(rows))
	for _, r := range rows {
		out = append(out, byokProviderFromEnabledRow(r))
	}

	return out, nil
}

// Get returns a single BYOK provider by ID.
func (s *ByokProviderStore) Get(ctx context.Context, id pgtype.UUID) (ByokProvider, error) {
	row, err := gen.New(s.read).GetAIByokProvider(ctx, id)
	if err != nil {
		return ByokProvider{}, ErrByokProviderNotFound
	}

	return byokProviderFromGetRow(row), nil
}

// CreateByokProviderInput is the payload for creating a BYOK provider row.
type CreateByokProviderInput struct {
	ProviderType string
	DisplayName  string
	Models       []ModelInfo
	SignupURL    string
	SignupLabel  string
	Enabled      bool
}

// Create inserts a BYOK provider row and returns it.
func (s *ByokProviderStore) Create(ctx context.Context, input CreateByokProviderInput) (ByokProvider, error) {
	modelsJSON, _ := json.Marshal(input.Models)
	if input.Models == nil {
		modelsJSON = []byte("[]")
	}

	row, err := gen.New(s.write).CreateAIByokProvider(ctx, gen.CreateAIByokProviderParams{
		ProviderType: input.ProviderType,
		DisplayName:  input.DisplayName,
		Models:       modelsJSON,
		SignupUrl:    input.SignupURL,
		SignupLabel:  input.SignupLabel,
		Enabled:      input.Enabled,
	})
	if err != nil {
		return ByokProvider{}, err
	}

	return byokProviderFromCreateRow(row), nil
}

// UpdateByokProviderInput carries optional fields — nil means preserve.
type UpdateByokProviderInput struct {
	ID           pgtype.UUID
	ProviderType *string
	DisplayName  *string
	Models       *[]ModelInfo
	SignupURL    *string
	SignupLabel  *string
	Enabled      *bool
}

// Update updates a BYOK provider row and returns it.
func (s *ByokProviderStore) Update(ctx context.Context, input UpdateByokProviderInput) (ByokProvider, error) {
	// Each nil-able input rides a COALESCE arm — nil means preserve. models
	// pre-marshals Go-side exactly as before; a nil slice means untouched.
	var models json.RawMessage
	if input.Models != nil {
		models, _ = json.Marshal(*input.Models)
	}

	row, err := gen.New(s.write).UpdateAIByokProvider(ctx, gen.UpdateAIByokProviderParams{
		ProviderType: input.ProviderType,
		DisplayName:  input.DisplayName,
		Models:       models,
		SignupUrl:    input.SignupURL,
		SignupLabel:  input.SignupLabel,
		Enabled:      input.Enabled,
		ID:           input.ID,
	})
	if err != nil {
		// Preserve constraint/scan errors so control-plane handlers can map
		// duplicate provider_type to 409 instead of a misleading 404/500.
		if errors.Is(err, pgx.ErrNoRows) {
			return ByokProvider{}, ErrByokProviderNotFound
		}
		return ByokProvider{}, fmt.Errorf("updating ai_byok_provider: %w", err)
	}

	return byokProviderFromUpdateRow(row), nil
}

// Delete removes a BYOK provider row. user_ai_keys referencing it cascade.
func (s *ByokProviderStore) Delete(ctx context.Context, id pgtype.UUID) error {
	rows, err := gen.New(s.write).DeleteAIByokProvider(ctx, id)
	if err != nil {
		return fmt.Errorf("deleting ai_byok_provider: %w", err)
	}

	if rows == 0 {
		return ErrByokProviderNotFound
	}

	return nil
}

// IncrementReferralClicks bumps the affiliate click counter for a provider.
func (s *ByokProviderStore) IncrementReferralClicks(ctx context.Context, id pgtype.UUID) error {
	return gen.New(s.write).IncrementByokReferralClicks(ctx, id)
}

// ---------------------------------------------------------------------------
// User keys
// ---------------------------------------------------------------------------

// UserAIKey is one user-owned credential row joined with its BYOK provider
// allowlist entry. api_key_masked is derived — plaintext never leaves the
// backend.
type UserAIKey struct {
	ID             pgtype.UUID `json:"id"`
	UserID         pgtype.UUID `json:"-"`
	ByokProviderID pgtype.UUID `json:"byok_provider_id"`
	Label          string      `json:"label"`
	APIKeyMasked   string      `json:"api_key_masked"`
	Status         string      `json:"status"`
	LastError      string      `json:"last_error,omitempty"`
	CreatedAt      time.Time   `json:"created_at"`
	UpdatedAt      time.Time   `json:"updated_at"`

	Provider ByokProvider `json:"provider"`
}

// UserAIKeyStore provides DB access for the user_ai_keys table.
type UserAIKeyStore struct {
	read  *pgxpool.Pool
	write *pgxpool.Pool
}

// NewUserAIKeyStore creates a UserAIKeyStore backed by the given pools.
func NewUserAIKeyStore(read, write *pgxpool.Pool) *UserAIKeyStore {
	return &UserAIKeyStore{read: read, write: write}
}

// ListForUser returns the caller's keys, newest first, each joined with its
// BYOK provider row.
func (s *UserAIKeyStore) ListForUser(ctx context.Context, userID pgtype.UUID) ([]UserAIKey, error) {
	rows, err := gen.New(s.read).ListUserAIKeys(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("listing user_ai_keys: %w", err)
	}

	out := make([]UserAIKey, 0, len(rows))
	for _, r := range rows {
		out = append(out, userAIKeyFromListRow(r))
	}

	return out, nil
}

func (s *UserAIKeyStore) getForUser(ctx context.Context, pool *pgxpool.Pool, userID, keyID pgtype.UUID) (UserAIKey, error) {
	row, err := gen.New(pool).GetUserAIKey(ctx, gen.GetUserAIKeyParams{
		ID:     keyID,
		UserID: userID,
	})
	if err != nil {
		return UserAIKey{}, ErrAIKeyNotFound
	}

	return userAIKeyFromGetRow(row), nil
}

// GetForUser returns one key scoped to the caller — a foreign id is a 404,
// never a permission leak about the row's existence.
func (s *UserAIKeyStore) GetForUser(ctx context.Context, userID, keyID pgtype.UUID) (UserAIKey, error) {
	return s.getForUser(ctx, s.read, userID, keyID)
}

// getForUserWrite reads through the primary pool. Mutation responses use it
// so create/update never depend on read-replica replication having caught up
// before the API returns the row the caller just wrote.
func (s *UserAIKeyStore) getForUserWrite(ctx context.Context, userID, keyID pgtype.UUID) (UserAIKey, error) {
	return s.getForUser(ctx, s.write, userID, keyID)
}

// Create inserts a key for the caller, encrypting the plaintext API key.
// The BYOK provider row must exist and be enabled.
func (s *UserAIKeyStore) Create(ctx context.Context, userID, providerID pgtype.UUID, apiKey, label string) (UserAIKey, error) {
	enabled, err := gen.New(s.read).GetBYOKProviderEnabled(ctx, providerID)
	if err != nil {
		return UserAIKey{}, ErrByokProviderNotFound
	}

	if !enabled {
		return UserAIKey{}, ErrByokProviderDisabled
	}

	encryptedKey, err := crypto.Encrypt(apiKey)
	if err != nil {
		return UserAIKey{}, fmt.Errorf("encrypting api key: %w", err)
	}

	// Dedup: the same credential on another user's row means the key is
	// shared or stolen — refuse to attach it. A duplicate on the caller's
	// own rows is reported distinctly so the client can say "you already
	// added this key" instead of the laundering warning (the global
	// ux_user_ai_keys_key_hash index rejects both paths at the constraint
	// layer, so without this branch same-account dupes surfaced the wrong
	// message).
	keyHash := byokKeyHash(apiKey)

	var owner pgtype.UUID

	if owner, err = gen.New(s.read).GetUserAIKeyOwnerByHash(ctx, keyHash); err == nil {
		if owner == userID {
			return UserAIKey{}, ErrByokKeyAlreadyAdded
		}

		return UserAIKey{}, ErrByokKeyInUse
	}

	var id pgtype.UUID

	id, err = gen.New(s.write).InsertUserAIKey(ctx, gen.InsertUserAIKeyParams{
		UserID:          userID,
		ByokProviderID:  providerID,
		Label:           label,
		ApiKeyEncrypted: encryptedKey,
		ApiKeyHash:      keyHash,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "key_hash") {
			return UserAIKey{}, ErrByokKeyInUse
		}

		return UserAIKey{}, fmt.Errorf("inserting user_ai_key: %w", err)
	}

	s.auditByok(ctx, "ai.byok.key_created", userID, id,
		fmt.Sprintf(`{"byok_provider_id":%q}`, providerID.String()))

	return s.getForUserWrite(ctx, userID, id)
}

// Update renames the label and/or rotates the key. Rotating resets
// status/last_error so a fixed key is no longer flagged invalid.
func (s *UserAIKeyStore) Update(ctx context.Context, userID, keyID pgtype.UUID, label, apiKey *string) (UserAIKey, error) {
	rotating := apiKey != nil && *apiKey != ""

	var encrypted, keyHash *string
	if rotating {
		h := byokKeyHash(*apiKey)

		if ownerID, err := gen.New(s.read).GetUserAIKeyOwnerByHashExcluding(ctx, gen.GetUserAIKeyOwnerByHashExcludingParams{
			ApiKeyHash: h,
			ID:         keyID,
		}); err == nil {
			if ownerID == userID {
				return UserAIKey{}, ErrByokKeyAlreadyAdded
			}

			return UserAIKey{}, ErrByokKeyInUse
		}

		enc, err := crypto.Encrypt(*apiKey)
		if err != nil {
			return UserAIKey{}, fmt.Errorf("encrypting api key: %w", err)
		}
		encrypted, keyHash = &enc, &h
	}

	tag, err := gen.New(s.write).UpdateUserAIKey(ctx, gen.UpdateUserAIKeyParams{
		Label:           label,
		ApiKeyEncrypted: encrypted,
		ApiKeyHash:      keyHash,
		ID:              keyID,
		UserID:          userID,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "key_hash") {
			return UserAIKey{}, ErrByokKeyInUse
		}

		return UserAIKey{}, fmt.Errorf("updating user_ai_key: %w", err)
	}

	if tag == 0 {
		return UserAIKey{}, ErrAIKeyNotFound
	}

	// Rotating replaces credential material — audit it like create/delete
	// so the trail covers every api_key_encrypted write.
	s.auditByok(ctx, "ai.byok.key_updated", userID, keyID,
		fmt.Sprintf(`{"rotated":%t}`, rotating))

	return s.getForUserWrite(ctx, userID, keyID)
}

// Delete removes the caller's key.
func (s *UserAIKeyStore) Delete(ctx context.Context, userID, keyID pgtype.UUID) error {
	tag, err := gen.New(s.write).DeleteUserAIKey(ctx, gen.DeleteUserAIKeyParams{
		ID:     keyID,
		UserID: userID,
	})
	if err != nil {
		return fmt.Errorf("deleting user_ai_key: %w", err)
	}

	if tag == 0 {
		return ErrAIKeyNotFound
	}

	s.auditByok(ctx, "ai.byok.key_deleted", userID, keyID, "{}")

	return nil
}

// MarkStatus sets the key's status flag and last_error. Called by the
// verify endpoint and by the agent loop when the provider rejects the key
// with a 401 (credential rejection).
func (s *UserAIKeyStore) MarkStatus(ctx context.Context, keyID pgtype.UUID, status, lastError string) error {
	// Provider error bodies can be large or echo request details — cap what
	// we persist so last_error stays a diagnostic, not a data sink.
	const maxErrLen = 512
	if len(lastError) > maxErrLen {
		lastError = lastError[:maxErrLen]
	}

	return gen.New(s.write).MarkUserAIKeyStatus(ctx, gen.MarkUserAIKeyStatusParams{
		Status:    status,
		LastError: lastError,
		ID:        keyID,
	})
}

// auditByok writes an audit_logs row for BYOK credential lifecycle events.
// Failures are logged and swallowed — audit must not break the operation.
func (s *UserAIKeyStore) auditByok(ctx context.Context, action string, userID, keyID pgtype.UUID, meta string) {
	if err := gen.New(s.write).InsertByokAuditLog(ctx, gen.InsertByokAuditLogParams{
		ActionType:  action,
		ActorUserID: userID,
		TargetID:    keyID,
		Metadata:    []byte(meta),
	}); err != nil {
		slog.Warn("ai: byok audit write failed", "action", action, "error", err)
	}
}

// decryptedKey returns the plaintext API key for internal provider
// construction — never crosses the HTTP boundary.
func (s *UserAIKeyStore) decryptedKey(ctx context.Context, keyID pgtype.UUID) (string, error) {
	cred, err := gen.New(s.read).GetUserAIKeyCredential(ctx, keyID)
	if err != nil {
		return "", fmt.Errorf("getting api key: %w", err)
	}
	encrypted, hash := cred.ApiKeyEncrypted, cred.ApiKeyHash

	plaintext, err := crypto.Decrypt(encrypted)
	if err != nil {
		return "", fmt.Errorf("ai: decrypt user api key: %w", err)
	}

	// Lazy backfill: rows predating api_key_hash get hashed on first use so
	// the dedup index covers them without a migration-time decrypt (the
	// encryption key lives in app env, not in SQL).
	if hash == "" {
		if uerr := gen.New(s.write).BackfillUserAIKeyHash(ctx, gen.BackfillUserAIKeyHashParams{
			ApiKeyHash: byokKeyHash(plaintext),
			ID:         keyID,
		}); uerr != nil {
			slog.Warn("ai: byok key-hash backfill failed", "key_id", keyID, "error", uerr)
		}
	}

	return plaintext, nil
}

// ResolveProvider loads the caller's key, checks the BYOK provider is still
// enabled and the model is in its catalog, decrypts, and constructs an
// ephemeral Provider. It never touches the platform Dispatcher — a BYOK
// turn can never fall back to platform keys. A key flagged 'invalid' still
// resolves: status is advisory (the user may have rotated the underlying
// provider-side key out-of-band); dispatch failures re-mark it.
func (s *UserAIKeyStore) ResolveProvider(ctx context.Context, userID, keyID pgtype.UUID, model string) (Provider, error) {
	k, err := s.GetForUser(ctx, userID, keyID)
	if err != nil {
		return nil, ErrAIKeyNotFound
	}

	if !k.Provider.Enabled {
		return nil, ErrByokProviderDisabled
	}

	if model != "" && !k.Provider.HasModel(model) {
		return nil, ErrByokModelNotAllowed
	}

	plain, err := s.decryptedKey(ctx, keyID)
	if err != nil {
		return nil, err
	}

	return NewProviderFromConfig(ProviderConfig{
		Name:         k.Provider.DisplayName,
		ProviderType: k.Provider.ProviderType,
		Model:        model,
	}, plain)
}
