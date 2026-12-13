package stock

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// ErrProviderNotFound is returned when a provider update affects no rows.
var ErrProviderNotFound = errors.New("stock provider not found")

// Store manages stock_providers database operations.
type Store struct {
	pool *pgxpool.Pool // writer — used for INSERT/UPDATE
	read *pgxpool.Pool // reader — used for SELECT (read-replica aware)
}

// NewStore creates a Store backed by the database pool.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database.Writer, read: database.Reader}
}

// ListProviders returns all configured stock providers.
func (s *Store) ListProviders(ctx context.Context) ([]ProviderConfigRow, error) {
	genRows, err := gen.New(s.read).ListStockProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing stock providers: %w", err)
	}

	var providers []ProviderConfigRow

	for _, gr := range genRows {
		providers = append(providers, ProviderConfigRow{
			ProviderName:    gr.ProviderName,
			Enabled:         gr.Enabled,
			APIKeyEncrypted: gr.ApiKeyEncrypted,
			CreatedAt:       gr.CreatedAt.Time,
			UpdatedAt:       gr.UpdatedAt.Time,
		})
	}

	return providers, nil
}

// ToggleProvider enables or disables a provider.
func (s *Store) ToggleProvider(ctx context.Context, name string, enabled bool) error {
	affected, err := gen.New(s.pool).ToggleStockProvider(ctx, gen.ToggleStockProviderParams{Enabled: enabled, Name: name})
	if err != nil {
		return fmt.Errorf("toggling provider %s: %w", name, err)
	}

	if affected == 0 {
		return fmt.Errorf("provider %s: %w", name, ErrProviderNotFound)
	}

	return nil
}

// SetAPIKey updates the encrypted API key for a provider.
func (s *Store) SetAPIKey(ctx context.Context, name, encryptedKey string) error {
	affected, err := gen.New(s.pool).SetStockProviderAPIKey(ctx, gen.SetStockProviderAPIKeyParams{Key: &encryptedKey, Name: name})
	if err != nil {
		return fmt.Errorf("setting API key for %s: %w", name, err)
	}

	if affected == 0 {
		return fmt.Errorf("provider %s: %w", name, ErrProviderNotFound)
	}

	return nil
}

// SeedProvider inserts a provider row if it doesn't exist, and seeds the API key
// from an environment variable if the row has no key yet.
func (s *Store) SeedProvider(ctx context.Context, name, apiKey string) error {
	err := gen.New(s.pool).SeedStockProvider(ctx, name)
	if err != nil {
		return fmt.Errorf("seeding provider %s: %w", name, err)
	}

	if apiKey == "" {
		return nil
	}

	// Only set the key if the row currently has no encrypted value.
	err = gen.New(s.pool).SeedStockProviderAPIKeyIfEmpty(ctx, gen.SeedStockProviderAPIKeyIfEmptyParams{Key: &apiKey, Name: name})
	if err != nil {
		return fmt.Errorf("seeding API key for %s: %w", name, err)
	}

	return nil
}
