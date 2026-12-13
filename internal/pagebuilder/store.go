package pagebuilder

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

// Store provides pagebuilder data access with reader/writer pool separation.
type Store struct {
	reader *pgxpool.Pool
	writer *pgxpool.Pool
}

// NewStore creates a Store backed by the given database pools.
func NewStore(database *db.DB) *Store {
	return &Store{
		reader: database.Reader,
		writer: database.Writer,
	}
}

// uuidPtr maps the generated nullable-uuid shape (Valid flag) onto the
// domain pointer shape — NULL becomes nil exactly as the direct scan did.
func uuidPtr(u pgtype.UUID) *pgtype.UUID {
	if !u.Valid {
		return nil
	}

	return &u
}

// uuidVal is the inverse of uuidPtr for write params: a nil pointer writes
// SQL NULL through the invalid zero value.
func uuidVal(u *pgtype.UUID) pgtype.UUID {
	if u == nil {
		return pgtype.UUID{}
	}

	return *u
}

// tstzPtr maps the generated nullable-timestamptz shape onto the domain
// pointer shape.
func tstzPtr(t pgtype.Timestamptz) *pgtype.Timestamptz {
	if !t.Valid {
		return nil
	}

	return &t
}

// ---------------------------------------------------------------------------
// Blocks CRUD
// ---------------------------------------------------------------------------

// ListBlocks returns a paginated list of blocks for a platform, ordered by
// the whitelisted orderBy fragment ("col ASC|DESC"). page is 1-based; limit
// is the page size. Returns the items and the total row count (before
// pagination) so the handler can compute total_pages.
func (s *Store) ListBlocks(ctx context.Context, q, orderBy string, page, limit int32) ([]Block, int64, error) {
	offset := (page - 1) * limit
	if offset < 0 {
		offset = 0
	}

	genRows, err := gen.New(s.reader).ListPagebuilderBlocks(ctx, gen.ListPagebuilderBlocksParams{
		Q:          q,
		SortKey:    orderBy,
		OffsetRows: offset,
		LimitRows:  limit,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("listing blocks: %w", err)
	}

	blocks := make([]Block, 0, len(genRows))
	for _, gr := range genRows {
		blocks = append(blocks, blockRowFromGen(gr))
	}

	total, err := gen.New(s.reader).CountPagebuilderBlocks(ctx, q)
	if err != nil {
		return nil, 0, fmt.Errorf("counting blocks: %w", err)
	}

	return blocks, total, nil
}

// blockRowFromGen collapses the row mapping shared by every block projection.
// Field-for-field identity — the gen rows scan the same COALESCE-armed
// column list the inline scan read.
type blockGenRow = gen.PagebuilderBlock

func blockRowFromGen(gr blockGenRow) Block {
	return Block{
		ID:            gr.ID,
		Name:          gr.Name,
		Slug:          gr.Slug,
		Category:      gr.Category,
		Component:     gr.Component,
		DefaultConfig: gr.DefaultConfig,
		ConfigSchema:  gr.ConfigSchema,
		PreviewImage:  gr.PreviewImage,
		IsSystem:      gr.IsSystem,
		IsEnabled:     gr.IsEnabled,
		CreatedAt:     gr.CreatedAt,
		UpdatedAt:     gr.UpdatedAt,
	}
}

// GetBlock returns a single block by ID, scoped to the platform.
func (s *Store) GetBlock(ctx context.Context, id pgtype.UUID) (Block, error) {
	gr, err := gen.New(s.reader).GetPagebuilderBlock(ctx, id)
	if err != nil {
		return Block{}, fmt.Errorf("getting block: %w", err)
	}

	return blockRowFromGen(blockGenRow(gr)), nil
}

// CreateBlock inserts a new block row.
func (s *Store) CreateBlock(ctx context.Context, input CreateBlockInput) (Block, error) {
	defaultConfig := input.DefaultConfig
	if defaultConfig == nil {
		defaultConfig = json.RawMessage(`{}`)
	}

	configSchema := input.ConfigSchema
	if configSchema == nil {
		configSchema = json.RawMessage(`{}`)
	}

	gr, err := gen.New(s.writer).InsertPagebuilderBlock(ctx, gen.InsertPagebuilderBlockParams{
		Name:          input.Name,
		Slug:          input.Slug,
		Category:      input.Category,
		Component:     input.Component,
		DefaultConfig: defaultConfig,
		ConfigSchema:  configSchema,
		PreviewImage:  input.PreviewImage,
		IsEnabled:     input.IsEnabled,
	})
	if err != nil {
		return Block{}, fmt.Errorf("creating block: %w", err)
	}

	return blockRowFromGen(blockGenRow(gr)), nil
}

// UpdateBlock updates an existing block row.
func (s *Store) UpdateBlock(ctx context.Context, id pgtype.UUID, input UpdateBlockInput) (Block, error) {
	defaultConfig := input.DefaultConfig
	if defaultConfig == nil {
		defaultConfig = json.RawMessage(`{}`)
	}

	configSchema := input.ConfigSchema
	if configSchema == nil {
		configSchema = json.RawMessage(`{}`)
	}

	gr, err := gen.New(s.writer).UpdatePagebuilderBlock(ctx, gen.UpdatePagebuilderBlockParams{
		Name:          input.Name,
		Slug:          input.Slug,
		Category:      input.Category,
		Component:     input.Component,
		DefaultConfig: defaultConfig,
		ConfigSchema:  configSchema,
		PreviewImage:  input.PreviewImage,
		IsEnabled:     input.IsEnabled,
		ID:            id,
	})
	if err != nil {
		return Block{}, fmt.Errorf("updating block: %w", err)
	}

	return blockRowFromGen(blockGenRow(gr)), nil
}

// DeleteBlock removes a block row. System blocks cannot be deleted.
func (s *Store) DeleteBlock(ctx context.Context, id pgtype.UUID) error {
	affected, err := gen.New(s.writer).DeletePagebuilderBlock(ctx, id)
	if err != nil {
		return fmt.Errorf("deleting block: %w", err)
	}

	if affected == 0 {
		return fmt.Errorf("%w: block not found or is a system block", errpkg.ErrForbidden)
	}

	return nil
}

// ---------------------------------------------------------------------------
// Templates CRUD
// ---------------------------------------------------------------------------

// templateRowFromGen collapses the shared template row mapping — nullable
// uuids convert to the domain pointer shape.
func templateRowFromGen(gr gen.ListPagebuilderTemplatesRow) Template {
	return Template{
		ID:               gr.ID,
		Name:             gr.Name,
		Slug:             gr.Slug,
		Description:      gr.Description,
		PageType:         gr.PageType,
		Blocks:           gr.Blocks,
		IsActive:         gr.IsActive,
		ThumbnailMediaID: uuidPtr(gr.ThumbnailMediaID),
		SchemaVersion:    gr.SchemaVersion,
		IsSystem:         gr.IsSystem,
		CreatedBy:        uuidPtr(gr.CreatedBy),
		CreatedAt:        gr.CreatedAt,
		UpdatedAt:        gr.UpdatedAt,
	}
}

// ListTemplates returns a paginated list of templates for a platform,
// optionally filtered by q, category (page_type), and isSystem
// (nil = all, &true = system only, &false = custom only). page is 1-based;
// limit is the page size. orderBy is a whitelisted "col ASC|DESC" fragment.
func (s *Store) ListTemplates(ctx context.Context, q, category string, isSystem *bool, orderBy string, page, limit int32) ([]Template, int64, error) {
	offset := (page - 1) * limit
	if offset < 0 {
		offset = 0
	}

	genRows, err := gen.New(s.reader).ListPagebuilderTemplates(ctx, gen.ListPagebuilderTemplatesParams{
		Q:          q,
		Category:   category,
		IsSystem:   isSystem,
		SortKey:    orderBy,
		OffsetRows: offset,
		LimitRows:  limit,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("listing templates: %w", err)
	}

	templates := make([]Template, 0, len(genRows))
	for _, gr := range genRows {
		templates = append(templates, templateRowFromGen(gr))
	}

	total, err := gen.New(s.reader).CountPagebuilderTemplates(ctx, gen.CountPagebuilderTemplatesParams{
		Q:        q,
		Category: category,
		IsSystem: isSystem,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("counting templates: %w", err)
	}

	return templates, total, nil
}

// GetTemplate returns a single template by ID, scoped to the platform.
func (s *Store) GetTemplate(ctx context.Context, id pgtype.UUID) (Template, error) {
	gr, err := gen.New(s.reader).GetPagebuilderTemplate(ctx, id)
	if err != nil {
		return Template{}, fmt.Errorf("getting template: %w", err)
	}

	return templateRowFromGen(gen.ListPagebuilderTemplatesRow(gr)), nil
}

// CreateTemplate inserts a new template row.
func (s *Store) CreateTemplate(ctx context.Context, input CreateTemplateInput) (Template, error) {
	blocks := input.Blocks
	if blocks == nil {
		blocks = json.RawMessage(`[]`)
	}

	gr, err := gen.New(s.writer).InsertPagebuilderTemplate(ctx, gen.InsertPagebuilderTemplateParams{
		Name:             input.Name,
		Slug:             input.Slug,
		Description:      input.Description,
		PageType:         input.PageType,
		Blocks:           blocks,
		IsActive:         input.IsActive,
		ThumbnailMediaID: uuidVal(input.ThumbnailMediaID),
		CreatedBy:        uuidVal(input.CreatedBy),
	})
	if err != nil {
		return Template{}, fmt.Errorf("creating template: %w", err)
	}

	return templateRowFromGen(gen.ListPagebuilderTemplatesRow(gr)), nil
}

// UpdateTemplate updates an existing template row.
func (s *Store) UpdateTemplate(ctx context.Context, id pgtype.UUID, input UpdateTemplateInput) (Template, error) {
	blocks := input.Blocks
	if blocks == nil {
		blocks = json.RawMessage(`[]`)
	}

	gr, err := gen.New(s.writer).UpdatePagebuilderTemplate(ctx, gen.UpdatePagebuilderTemplateParams{
		Name:             input.Name,
		Slug:             input.Slug,
		Description:      input.Description,
		PageType:         input.PageType,
		Blocks:           blocks,
		IsActive:         input.IsActive,
		ThumbnailMediaID: uuidVal(input.ThumbnailMediaID),
		ID:               id,
	})
	if err != nil {
		return Template{}, fmt.Errorf("updating template: %w", err)
	}

	return templateRowFromGen(gen.ListPagebuilderTemplatesRow(gr)), nil
}

// DeleteTemplate removes a template row. System templates cannot be deleted.
func (s *Store) DeleteTemplate(ctx context.Context, id pgtype.UUID) error {
	affected, err := gen.New(s.writer).DeletePagebuilderTemplate(ctx, id)
	if err != nil {
		return fmt.Errorf("deleting template: %w", err)
	}

	if affected == 0 {
		return fmt.Errorf("%w: template not found or is a system template", errpkg.ErrForbidden)
	}

	return nil
}

// ---------------------------------------------------------------------------
// Themes CRUD
// ---------------------------------------------------------------------------

func themeRowFromGen(gr gen.PagebuilderTheme) Theme {
	return Theme{
		ID:          gr.ID,
		Name:        gr.Name,
		Slug:        gr.Slug,
		Description: gr.Description,
		Colors:      gr.Colors,
		Typography:  gr.Typography,
		Spacing:     gr.Spacing,
		IsDefault:   gr.IsDefault,
		CreatedAt:   gr.CreatedAt,
		UpdatedAt:   gr.UpdatedAt,
	}
}

// ListThemes returns a paginated list of themes for a platform, ordered by
// the whitelisted orderBy fragment ("col ASC|DESC").
func (s *Store) ListThemes(ctx context.Context, q, orderBy string, page, limit int32) ([]Theme, int64, error) {
	offset := (page - 1) * limit
	if offset < 0 {
		offset = 0
	}

	genRows, err := gen.New(s.reader).ListPagebuilderThemes(ctx, gen.ListPagebuilderThemesParams{
		Q:          q,
		SortKey:    orderBy,
		OffsetRows: offset,
		LimitRows:  limit,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("listing themes: %w", err)
	}

	themes := make([]Theme, 0, len(genRows))
	for _, gr := range genRows {
		themes = append(themes, themeRowFromGen(gr))
	}

	total, err := gen.New(s.reader).CountPagebuilderThemes(ctx, q)
	if err != nil {
		return nil, 0, fmt.Errorf("counting themes: %w", err)
	}

	return themes, total, nil
}

// GetTheme returns a single theme by ID, scoped to the platform.
func (s *Store) GetTheme(ctx context.Context, id pgtype.UUID) (Theme, error) {
	gr, err := gen.New(s.reader).GetPagebuilderTheme(ctx, id)
	if err != nil {
		return Theme{}, fmt.Errorf("getting theme: %w", err)
	}

	return themeRowFromGen(gr), nil
}

// CreateTheme inserts a new theme row.
func (s *Store) CreateTheme(ctx context.Context, input CreateThemeInput) (Theme, error) {
	colors := input.Colors
	if colors == nil {
		colors = json.RawMessage(`{}`)
	}

	typography := input.Typography
	if typography == nil {
		typography = json.RawMessage(`{}`)
	}

	spacing := input.Spacing
	if spacing == nil {
		spacing = json.RawMessage(`{}`)
	}

	gr, err := gen.New(s.writer).InsertPagebuilderTheme(ctx, gen.InsertPagebuilderThemeParams{
		Name:        input.Name,
		Slug:        input.Slug,
		Description: input.Description,
		Colors:      colors,
		Typography:  typography,
		Spacing:     spacing,
		IsDefault:   input.IsDefault,
	})
	if err != nil {
		return Theme{}, fmt.Errorf("creating theme: %w", err)
	}

	return themeRowFromGen(gr), nil
}

// UpdateTheme updates an existing theme row.
func (s *Store) UpdateTheme(ctx context.Context, id pgtype.UUID, input UpdateThemeInput) (Theme, error) {
	colors := input.Colors
	if colors == nil {
		colors = json.RawMessage(`{}`)
	}

	typography := input.Typography
	if typography == nil {
		typography = json.RawMessage(`{}`)
	}

	spacing := input.Spacing
	if spacing == nil {
		spacing = json.RawMessage(`{}`)
	}

	gr, err := gen.New(s.writer).UpdatePagebuilderTheme(ctx, gen.UpdatePagebuilderThemeParams{
		Name:        input.Name,
		Slug:        input.Slug,
		Description: input.Description,
		Colors:      colors,
		Typography:  typography,
		Spacing:     spacing,
		IsDefault:   input.IsDefault,
		ID:          id,
	})
	if err != nil {
		return Theme{}, fmt.Errorf("updating theme: %w", err)
	}

	return themeRowFromGen(gr), nil
}

// DeleteTheme removes a theme row.
func (s *Store) DeleteTheme(ctx context.Context, id pgtype.UUID) error {
	affected, err := gen.New(s.writer).DeletePagebuilderTheme(ctx, id)
	if err != nil {
		return fmt.Errorf("deleting theme: %w", err)
	}

	if affected == 0 {
		return fmt.Errorf("%w: theme not found", errpkg.ErrNotFound)
	}

	return nil
}

// SetDefaultTheme clears the default flag for all themes in the platform,
// then sets the given theme as default.
func (s *Store) SetDefaultTheme(ctx context.Context, id pgtype.UUID) error {
	tx, err := s.writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	q := gen.New(tx)

	if err := q.ClearPagebuilderDefaultThemes(ctx); err != nil {
		return fmt.Errorf("clearing default themes: %w", err)
	}

	affected, err := q.SetPagebuilderDefaultTheme(ctx, id)
	if err != nil {
		return fmt.Errorf("setting default theme: %w", err)
	}

	if affected == 0 {
		return fmt.Errorf("%w: theme not found", errpkg.ErrNotFound)
	}

	return tx.Commit(ctx)
}

// ---------------------------------------------------------------------------
// Pages CRUD
// ---------------------------------------------------------------------------

func pageRowFromGen(gr gen.ListPagesRow) Page {
	return Page{
		ID:          gr.ID,
		Title:       gr.Title,
		Slug:        gr.Slug,
		Description: gr.Description,
		TemplateID:  uuidPtr(gr.TemplateID),
		ThemeID:     uuidPtr(gr.ThemeID),
		Blocks:      gr.Blocks,
		Meta:        gr.Meta,
		Status:      gr.Status,
		PageType:    gr.PageType,
		PublishedAt: tstzPtr(gr.PublishedAt),
		CreatedBy:   uuidPtr(gr.CreatedBy),
		CreatedAt:   gr.CreatedAt,
		UpdatedAt:   gr.UpdatedAt,
	}
}

// PageListFilter narrows a ListPages query. Empty fields are ignored.
type PageListFilter struct {
	Q        string // free-text match on title/slug/description
	PageType string // exact match on page_type (e.g. "landing")
	Slug     string // exact match on slug
	Status   string // exact match on status
}

// ListPages returns a paginated list of pages for a platform, ordered by the
// whitelisted orderBy fragment ("col ASC|DESC"), optionally narrowed by the
// supplied filter.
func (s *Store) ListPages(ctx context.Context, f PageListFilter, orderBy string, page, limit int32) ([]Page, int64, error) {
	offset := (page - 1) * limit
	if offset < 0 {
		offset = 0
	}

	genRows, err := gen.New(s.reader).ListPages(ctx, gen.ListPagesParams{
		Q:              f.Q,
		PageTypeFilter: f.PageType,
		SlugFilter:     f.Slug,
		StatusFilter:   f.Status,
		SortKey:        orderBy,
		OffsetRows:     offset,
		LimitRows:      limit,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("listing pages: %w", err)
	}

	pages := make([]Page, 0, len(genRows))
	for _, gr := range genRows {
		pages = append(pages, pageRowFromGen(gr))
	}

	total, err := gen.New(s.reader).CountPages(ctx, gen.CountPagesParams{
		Q:              f.Q,
		PageTypeFilter: f.PageType,
		SlugFilter:     f.Slug,
		StatusFilter:   f.Status,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("counting pages: %w", err)
	}

	return pages, total, nil
}

// ListPublishedPages returns published pages for public consumption.
func (s *Store) ListPublishedPages(ctx context.Context) ([]Page, error) {
	genRows, err := gen.New(s.reader).ListPublishedPages(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing published pages: %w", err)
	}

	pages := make([]Page, 0, len(genRows))
	for _, gr := range genRows {
		pages = append(pages, pageRowFromGen(gen.ListPagesRow(gr)))
	}

	return pages, nil
}

// GetPage returns a single page by ID, scoped to the platform.
func (s *Store) GetPage(ctx context.Context, id pgtype.UUID) (Page, error) {
	gr, err := gen.New(s.reader).GetPage(ctx, id)
	if err != nil {
		return Page{}, fmt.Errorf("getting page: %w", err)
	}

	return pageRowFromGen(gen.ListPagesRow(gr)), nil
}

// GetPageBySlug returns a published page by slug for public consumption.
func (s *Store) GetPageBySlug(ctx context.Context, slug string) (Page, error) {
	gr, err := gen.New(s.reader).GetPublishedPageBySlug(ctx, slug)
	if err != nil {
		return Page{}, fmt.Errorf("getting page by slug: %w", err)
	}

	return pageRowFromGen(gen.ListPagesRow(gr)), nil
}

// SlugExists reports whether any page (any status) already uses slug for this
// platform. Used by DuplicatePage to derive a unique slug for the copy.
func (s *Store) SlugExists(ctx context.Context, slug string) (bool, error) {
	exists, err := gen.New(s.reader).PageSlugExists(ctx, slug)
	if err != nil {
		return false, fmt.Errorf("checking slug existence: %w", err)
	}

	return exists, nil
}

// CreatePage inserts a new page row.
func (s *Store) CreatePage(ctx context.Context, createdBy pgtype.UUID, input CreatePageInput) (Page, error) {
	blocks := input.Blocks
	if blocks == nil {
		blocks = json.RawMessage(`[]`)
	}

	meta := input.Meta
	if meta == nil {
		meta = json.RawMessage(`{}`)
	}

	status := input.Status
	if status == "" {
		status = PageStatusDraft
	}

	pageType := input.PageType
	if pageType == "" {
		pageType = "page"
	}

	gr, err := gen.New(s.writer).InsertPage(ctx, gen.InsertPageParams{
		Title:       input.Title,
		Slug:        input.Slug,
		Description: input.Description,
		TemplateID:  uuidVal(input.TemplateID),
		ThemeID:     uuidVal(input.ThemeID),
		Blocks:      blocks,
		Meta:        meta,
		Status:      status,
		PageType:    pageType,
		CreatedBy:   createdBy,
	})
	if err != nil {
		return Page{}, fmt.Errorf("creating page: %w", err)
	}

	return pageRowFromGen(gen.ListPagesRow(gr)), nil
}

// UpdatePage updates an existing page row.
// // Omitted fields are preserved: when the client sends only title+blocks (the
// common admin-editor save), description/template_id/theme_id/meta are kept
// intact via COALESCE. A nil json.RawMessage is passed as SQL NULL so COALESCE
// falls back to the existing column value; a non-nil RawMessage (including `[]`
// or `{}`) overwrites. Ref: §16; §1.3 data-loss fix.
func (s *Store) UpdatePage(ctx context.Context, id pgtype.UUID, input UpdatePageInput) (Page, error) {
	gr, err := gen.New(s.writer).UpdatePage(ctx, gen.UpdatePageParams{
		Title:       input.Title,
		Slug:        input.Slug,
		Description: input.Description,
		TemplateID:  uuidVal(input.TemplateID),
		ThemeID:     uuidVal(input.ThemeID),
		Blocks:      input.Blocks,
		Meta:        input.Meta,
		Status:      input.Status,
		PageType:    input.PageType,
		ID:          id,
	})
	if err != nil {
		return Page{}, fmt.Errorf("updating page: %w", err)
	}

	return pageRowFromGen(gen.ListPagesRow(gr)), nil
}

// DeletePage removes a page row.
func (s *Store) DeletePage(ctx context.Context, id pgtype.UUID) error {
	affected, err := gen.New(s.writer).DeletePage(ctx, id)
	if err != nil {
		return fmt.Errorf("deleting page: %w", err)
	}

	if affected == 0 {
		return fmt.Errorf("%w: page not found", errpkg.ErrNotFound)
	}

	return nil
}

// PublishPage sets the page status to 'published' and stamps published_at.
func (s *Store) PublishPage(ctx context.Context, id pgtype.UUID) (Page, error) {
	gr, err := gen.New(s.writer).PublishPage(ctx, id)
	if err != nil {
		return Page{}, fmt.Errorf("publishing page: %w", err)
	}

	return pageRowFromGen(gen.ListPagesRow(gr)), nil
}

// ArchivePage sets the page status to 'archived'.
func (s *Store) ArchivePage(ctx context.Context, id pgtype.UUID) (Page, error) {
	gr, err := gen.New(s.writer).ArchivePage(ctx, id)
	if err != nil {
		return Page{}, fmt.Errorf("archiving page: %w", err)
	}

	return pageRowFromGen(gen.ListPagesRow(gr)), nil
}
