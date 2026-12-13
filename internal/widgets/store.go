package widgets

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
)

// Store handles widget_configurations database operations.
type Store struct {
	reader *pgxpool.Pool
	writer *pgxpool.Pool
}

// NewStore creates a Store from the database pool.
func NewStore(database *db.DB) *Store {
	return &Store{
		reader: database.Reader,
		writer: database.Writer,
	}
}

// widgetFromGen maps the generated row into the domain widget — the
// COALESCE-armed config projection means Config is never nil, and the
// NOT NULL timestamps convert losslessly.
func widgetFromGen(gr gen.WidgetConfiguration) Widget {
	return Widget{
		ID:           gr.ID,
		Name:         gr.Name,
		WidgetType:   gr.WidgetType,
		Config:       gr.Config,
		CacheTTLSecs: gr.CacheTtlSecs,
		IsActive:     gr.IsActive,
		CreatedAt:    gr.CreatedAt.Time,
		UpdatedAt:    gr.UpdatedAt.Time,
	}
}

// List returns a paginated list of widget configurations for a platform.
// isActive is a tri-state filter: nil → all, non-nil → only that state.
func (s *Store) List(ctx context.Context, q string, isActive *bool, page, limit int32) ([]Widget, int64, error) {
	offset := (page - 1) * limit
	if offset < 0 {
		offset = 0
	}

	genRows, err := gen.New(s.reader).ListWidgetConfigurations(ctx, gen.ListWidgetConfigurationsParams{
		Q:          q,
		IsActive:   isActive,
		LimitRows:  limit,
		OffsetRows: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("listing widgets: %w", err)
	}

	widgets := make([]Widget, 0, len(genRows))
	for _, gr := range genRows {
		widgets = append(widgets, widgetFromGen(gr))
	}

	var total int64

	total, err = gen.New(s.reader).CountWidgetConfigurations(ctx, gen.CountWidgetConfigurationsParams{Q: q, IsActive: isActive})
	if err != nil {
		return nil, 0, fmt.Errorf("counting widgets: %w", err)
	}

	return widgets, total, nil
}

// Get returns a single widget by ID, scoped to the platform.
func (s *Store) Get(ctx context.Context, id pgtype.UUID) (Widget, error) {
	gr, err := gen.New(s.reader).GetWidgetConfiguration(ctx, id)
	if err != nil {
		return Widget{}, fmt.Errorf("getting widget: %w", err)
	}

	return widgetFromGen(gr), nil
}

// GetPublic returns a single active widget by ID (no platform scope — public
// render endpoint resolves platform from the widget row itself).
func (s *Store) GetPublic(ctx context.Context, id pgtype.UUID) (Widget, error) {
	gr, err := gen.New(s.reader).GetPublicWidgetConfiguration(ctx, id)
	if err != nil {
		return Widget{}, fmt.Errorf("getting public widget: %w", err)
	}

	return widgetFromGen(gr), nil
}

// Create inserts a new widget configuration.
func (s *Store) Create(ctx context.Context, input CreateWidgetInput) (Widget, error) {
	config := input.Config
	if len(config) == 0 {
		config = json.RawMessage(`{}`)
	}

	ttl := int32(300)
	if input.CacheTTLSecs != nil && *input.CacheTTLSecs > 0 {
		ttl = *input.CacheTTLSecs
	}

	active := true
	if input.IsActive != nil {
		active = *input.IsActive
	}

	gr, err := gen.New(s.writer).InsertWidgetConfiguration(ctx, gen.InsertWidgetConfigurationParams{
		Name:         input.Name,
		WidgetType:   input.WidgetType,
		Config:       config,
		CacheTtlSecs: ttl,
		IsActive:     active,
	})
	if err != nil {
		return Widget{}, fmt.Errorf("creating widget: %w", err)
	}

	return widgetFromGen(gr), nil
}

// Update modifies an existing widget configuration. Nil fields are preserved.
func (s *Store) Update(ctx context.Context, id pgtype.UUID, input UpdateWidgetInput) (Widget, error) {
	params := gen.UpdateWidgetConfigurationParams{
		ID:           id,
		Name:         input.Name,
		WidgetType:   input.WidgetType,
		CacheTtlSecs: input.CacheTTLSecs,
		IsActive:     input.IsActive,
	}
	if input.Config != nil {
		params.Config = *input.Config
	}

	gr, err := gen.New(s.writer).UpdateWidgetConfiguration(ctx, params)
	if err != nil {
		return Widget{}, fmt.Errorf("updating widget: %w", err)
	}

	return widgetFromGen(gr), nil
}

// Delete removes a widget configuration.
func (s *Store) Delete(ctx context.Context, id pgtype.UUID) error {
	rows, err := gen.New(s.writer).DeleteWidgetConfiguration(ctx, id)
	if err != nil {
		return fmt.Errorf("deleting widget: %w", err)
	}

	if rows == 0 {
		return errpkg.ErrNotFound
	}

	return nil
}
