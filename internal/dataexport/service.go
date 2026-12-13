package dataexport

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Enqueuer is the interface for enqueuing background tasks.
type Enqueuer interface {
	Enqueue(taskType string, payload []byte, opts ...interface{}) error
}

// noopEnqueuer is a no-op implementation for development.
type noopEnqueuer struct{}

func (n *noopEnqueuer) Enqueue(_ string, _ []byte, _ ...interface{}) error { return nil }

// Storage is the interface for storing export files and retrieving their
// download URLs. The default implementation (LocalStorage) writes to
// data/exports/{ID}/ and returns a relative download-endpoint URL.
// In production this can be replaced with an S3/SeaweedFS-backed adapter.
type Storage interface {
	Store(ctx context.Context, exportID pgtype.UUID, filename, mimeType string, data []byte) (url string, size int64, err error)
	GetPath(exportID pgtype.UUID, filename string) (string, error)
}

// LocalStorage writes export files to data/exports/{ID}/ and returns
// a download URL of the form /api/v1/admin/data-exports/{exportID}/download.
// Files are created with 0600 permissions because they contain PII.
type LocalStorage struct {
	root string
}

// NewLocalStorage creates a LocalStorage rooted at the given directory
// (default "data/exports").
func NewLocalStorage(root string) *LocalStorage {
	if root == "" {
		root = "data/exports"
	}

	return &LocalStorage{root: root}
}

func (ls *LocalStorage) dirForPlatform() (string, error) {
	abs, err := filepath.Abs(ls.root)
	if err != nil {
		return "", fmt.Errorf("resolving export root: %w", err)
	}

	dir := filepath.Join(abs, "")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("creating export directory: %w", err)
	}

	return dir, nil
}

// Store is an exported method.
func (ls *LocalStorage) Store(_ context.Context, exportID pgtype.UUID, filename, mimeType string, data []byte) (string, int64, error) {
	dir, err := ls.dirForPlatform()
	if err != nil {
		return "", 0, err
	}

	// Traversal re-check (same Abs+prefix guard as GetPath): the filename
	// is reconstructed server-side, but a compromised caller must still
	// never escape the export root.
	full, err := absWithinDir(dir, filename)
	if err != nil {
		return "", 0, err
	}

	if err := os.WriteFile(full, data, 0o600); err != nil {
		return "", 0, fmt.Errorf("writing export file: %w", err)
	}

	info, err := os.Stat(full)
	if err != nil {
		return "", 0, fmt.Errorf("statting export file: %w", err)
	}

	url := fmt.Sprintf("/api/v1/admin/data-exports/%s/download", exportID.String())
	_ = mimeType // reserved for future S3 content-type header

	return url, info.Size(), nil
}

// GetPath returns the local filesystem path for a platform's export file.
func (ls *LocalStorage) GetPath(exportID pgtype.UUID, filename string) (string, error) {
	dir, err := ls.dirForPlatform()
	if err != nil {
		return "", err
	}

	return absWithinDir(dir, filename)
}

// absWithinDir joins name onto dir and verifies the absolute result stays
// under dir (Abs+prefix traversal guard shared by Store and GetPath).
func absWithinDir(dir, name string) (string, error) {
	full := filepath.Join(dir, name)
	// Path-traversal guard: ensure the resolved path stays under the platform dir.
	abs, err := filepath.Abs(full)
	if err != nil {
		return "", err
	}

	if abs != dir && !strings.HasPrefix(abs, dir+string(os.PathSeparator)) {
		return "", errors.New("path escapes export directory")
	}

	return abs, nil
}

// Valid export types and formats.
const (
	TypeUsers        = "users"
	TypePosts        = "posts"
	TypeComments     = "comments"
	TypeOrders       = "orders"
	TypeTransactions = "transactions"
	TypeAnalytics    = "analytics"
	TypeModeration   = "moderation"

	FormatCSV  = "csv"
	FormatJSON = "json"
	FormatXLSX = "xlsx"
)

// ValidExportType returns true if the given type is a supported export type.
func ValidExportType(t string) bool {
	switch t {
	case TypeUsers, TypePosts, TypeComments, TypeOrders, TypeTransactions, TypeAnalytics, TypeModeration:
		return true
	}

	return false
}

// ValidFormat returns true if the given format is supported and actually
// implemented. XLSX is accepted by the schema (Section 67) but not yet
// implemented — callers must reject it with a clear error rather than
// silently producing a CSV file labelled as XLSX.
func ValidFormat(f string) bool {
	return f == FormatCSV || f == FormatJSON
}

// ImplementedFormat returns true if the format can actually be generated.
// Used by the handler to reject unsupported-but-schema-valid formats (xlsx)
// with a 400 instead of silently downgrading.
func ImplementedFormat(f string) bool {
	return f == FormatCSV || f == FormatJSON
}

// Service provides platform data export operations.
type Service struct {
	store    *Store
	db       *db.DB
	enqueuer Enqueuer
	storage  Storage
}

// NewService creates a Service backed by the given database.
func NewService(database *db.DB) *Service {
	return &Service{
		store:    NewStore(database),
		db:       database,
		enqueuer: &noopEnqueuer{},
		storage:  NewLocalStorage(""),
	}
}

// SetEnqueuer injects the Asynq enqueuer for background task dispatch.
func (s *Service) SetEnqueuer(e Enqueuer) {
	s.enqueuer = e
}

// SetStorage injects the file storage backend used to persist export files
// and generate download URLs. Defaults to LocalStorage ("data/exports").
func (s *Service) SetStorage(st Storage) {
	s.storage = st
}

// CreateExport creates a new export job and enqueues a background task.
func (s *Service) CreateExport(ctx context.Context, userID pgtype.UUID, name, exportType, format string, includeMetadata bool) (gen.PlatformDataExport, error) {
	if !ValidExportType(exportType) {
		return gen.PlatformDataExport{}, fmt.Errorf("invalid export_type: %s", exportType)
	}

	if !ValidFormat(format) {
		return gen.PlatformDataExport{}, fmt.Errorf("invalid format: %s", format)
	}

	exp, err := s.store.Create(ctx, gen.CreatePlatformDataExportParams{
		Name:            name,
		ExportType:      exportType,
		Format:          format,
		IncludeMetadata: includeMetadata,
		CreatedBy:       userID,
	})
	if err != nil {
		return gen.PlatformDataExport{}, fmt.Errorf("creating export: %w", err)
	}

	// Enqueue background task (fire-and-forget, Rule 8).
	payload, _ := json.Marshal(map[string]string{
		"export_id": exp.ID.String(),
	})
	if err := s.enqueuer.Enqueue("platform:data_export", payload); err != nil {
		slog.Error("dataexport: enqueue failed", "error", err)
	}

	return exp, nil
}

// GetExport retrieves a single export by ID.
func (s *Service) GetExport(ctx context.Context, id pgtype.UUID) (gen.PlatformDataExport, error) {
	return s.store.Get(ctx, id)
}

// ListExports returns paginated exports for a platform.
func (s *Service) ListExports(ctx context.Context, status string, page, limit int) ([]gen.PlatformDataExport, int64, error) {
	offset := int32((page - 1) * limit) // #nosec

	rows, err := s.store.List(ctx, status, int32(limit), offset) // #nosec
	if err != nil {
		return nil, 0, err
	}

	total, err := s.store.Count(ctx, status)
	if err != nil {
		return nil, 0, err
	}

	return rows, total, nil
}

// DeleteExport removes an export record.
func (s *Service) DeleteExport(ctx context.Context, id pgtype.UUID) error {
	return s.store.Delete(ctx, id)
}

// ProcessExport is called by the Asynq worker. It queries the relevant data,
// generates the file in the requested format, and updates the export record
// with the download URL. It is idempotent on retry: an export that is already
// `completed` is left untouched (the asynq-tasks catalog marks
// `platform:data_export` as idempotent on export ID), and an export already
// `processing` is skipped to avoid two concurrent workers racing on the same
// file.
func (s *Service) ProcessExport(ctx context.Context, exportID pgtype.UUID) error {
	exp, err := s.store.GetByID(ctx, exportID)
	if err != nil {
		return fmt.Errorf("fetching export: %w", err)
	}

	// Idempotency guard: a completed export is not re-processed.
	if exp.Status == "completed" {
		slog.Info("dataexport: export already completed, skipping", "export_id", exportID.String())
		return nil
	}
	// Avoid racing with another worker that is already processing this export.
	if exp.Status == "processing" {
		slog.Warn("dataexport: export already processing, skipping", "export_id", exportID.String())
		return nil
	}

	// Mark as processing.
	_, err = s.store.UpdateStatus(ctx, gen.UpdatePlatformDataExportStatusParams{
		ID:     exportID,
		Status: "processing",
	})
	if err != nil {
		return fmt.Errorf("marking export as processing: %w", err)
	}

	// Collect data from the relevant table.
	rows, colNames, err := s.collectData(ctx, exp.ExportType, exp.IncludeMetadata)
	if err != nil {
		s.markFailed(ctx, exportID, fmt.Sprintf("collecting data: %v", err))
		return fmt.Errorf("collecting data: %w", err)
	}

	// Generate the file in the requested format.
	fileURL, fileSize, err := s.generateFile(ctx, exp, rows, colNames)
	if err != nil {
		s.markFailed(ctx, exportID, fmt.Sprintf("generating file: %v", err))
		return fmt.Errorf("generating file: %w", err)
	}

	// Mark as completed.
	_, err = s.store.UpdateStatus(ctx, gen.UpdatePlatformDataExportStatusParams{
		ID:          exportID,
		Status:      "completed",
		FileUrl:     &fileURL,
		FileSize:    &fileSize,
		CompletedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
	})
	if err != nil {
		return fmt.Errorf("marking export as completed: %w", err)
	}

	slog.Info("dataexport: export completed", "export_id", exportID.String(), "type", exp.ExportType, "format", exp.Format, "rows", len(rows), "size", fileSize)

	return nil
}

// markFailed updates the export status to 'failed' with an error message.
func (s *Service) markFailed(ctx context.Context, exportID pgtype.UUID, errMsg string) {
	errMsgPtr := errMsg

	_, err := s.store.UpdateStatus(ctx, gen.UpdatePlatformDataExportStatusParams{
		ID:           exportID,
		Status:       "failed",
		ErrorMessage: &errMsgPtr,
	})
	if err != nil {
		slog.Error("dataexport: failed to mark export as failed", "error", err)
	}
}

// collectData queries the relevant table through the generated export
// projections and returns rows as a slice of map[string]any (column name →
// value) plus the ordered column names. The map values reproduce exactly
// what pgx's generic rows.Values() decoding produced when these queries ran
// as raw SQL — uuid columns as [16]byte, timestamps as time.Time, jsonb as
// the unmarshaled document — because renderCSV/renderJSON are value-type
// sensitive. Every projection selects the metadata columns unconditionally
// and the includeMetadata=false path drops them here, reproducing the exact
// column order the old concatenated queries emitted.
func (s *Service) collectData(ctx context.Context, exportType string, includeMetadata bool) ([]map[string]any, []string, error) {
	qr := gen.New(s.db.Reader)

	var rows []map[string]any

	var colNames []string

	var err error

	switch exportType {
	case TypeUsers:
		var genRows []gen.DataExportUsersRow
		genRows, err = qr.DataExportUsers(ctx)
		colNames = []string{"username", "email", "profile_type", "status", "display_name", "bio", "id", "created_at", "updated_at"}

		for _, gr := range genRows {
			rows = append(rows, map[string]any{
				"username": gr.Username, "email": gr.Email, "profile_type": gr.ProfileType, "status": gr.Status,
				"display_name": pgxStrVal(gr.DisplayName), "bio": pgxStrVal(gr.Bio),
				"id": pgxUUIDVal(gr.ID), "created_at": pgxTstzVal(gr.CreatedAt), "updated_at": pgxTstzVal(gr.UpdatedAt),
			})
		}
	case TypePosts:
		var genRows []gen.DataExportPostsRow
		genRows, err = qr.DataExportPosts(ctx)
		colNames = []string{"title", "body", "content_type", "status", "visibility", "slug", "canonical_url", "id", "created_at", "updated_at", "author"}

		for _, gr := range genRows {
			rows = append(rows, map[string]any{
				"title": gr.Title, "body": gr.Body, "content_type": gr.ContentType, "status": gr.Status,
				"visibility": gr.Visibility, "slug": gr.Slug, "canonical_url": pgxStrVal(gr.CanonicalUrl),
				"id": pgxUUIDVal(gr.ID), "created_at": pgxTstzVal(gr.CreatedAt), "updated_at": pgxTstzVal(gr.UpdatedAt),
				"author": gr.Author,
			})
		}
	case TypeComments:
		var genRows []gen.DataExportCommentsRow
		genRows, err = qr.DataExportComments(ctx)
		colNames = []string{"body", "id", "created_at", "updated_at", "author", "content_title"}

		for _, gr := range genRows {
			rows = append(rows, map[string]any{
				"body":          pgxJSONVal(gr.Body),
				"id":            pgxUUIDVal(gr.ID),
				"created_at":    pgxTstzVal(gr.CreatedAt),
				"updated_at":    pgxTstzVal(gr.UpdatedAt),
				"author":        gr.Author,
				"content_title": gr.ContentTitle,
			})
		}
	case TypeOrders:
		var genRows []gen.DataExportOrdersRow
		genRows, err = qr.DataExportOrders(ctx)
		colNames = []string{"provider", "purpose_type", "status", "amount", "currency", "id", "created_at", "updated_at", "buyer"}

		for _, gr := range genRows {
			rows = append(rows, map[string]any{
				"provider": gr.Provider, "purpose_type": gr.PurposeType, "status": gr.Status,
				"amount": gr.Amount, "currency": gr.Currency,
				"id": pgxUUIDVal(gr.ID), "created_at": pgxTstzVal(gr.CreatedAt), "updated_at": pgxTstzVal(gr.UpdatedAt),
				"buyer": gr.Buyer,
			})
		}
	case TypeTransactions:
		var genRows []gen.DataExportTransactionsRow
		genRows, err = qr.DataExportTransactions(ctx)
		colNames = []string{"ledger_type", "operation", "amount", "source", "reason", "id", "created_at", "user"}

		for _, gr := range genRows {
			rows = append(rows, map[string]any{
				"ledger_type": gr.LedgerType, "operation": gr.Operation, "amount": gr.Amount,
				"source": pgxStrVal(gr.Source), "reason": pgxStrVal(gr.Reason),
				"id": pgxUUIDVal(gr.ID), "created_at": pgxTstzVal(gr.CreatedAt),
				"user": gr.User,
			})
		}
	case TypeAnalytics:
		var genRows []gen.DataExportAnalyticsRow
		genRows, err = qr.DataExportAnalytics(ctx)
		colNames = []string{"event_type", "entity_type", "entity_id", "event_count", "day", "id", "first_seen", "last_seen"}

		for _, gr := range genRows {
			rows = append(rows, map[string]any{
				"event_type": gr.EventType, "entity_type": pgxStrVal(gr.EntityType), "entity_id": pgxUUIDVal(gr.EntityID),
				"event_count": gr.EventCount, "day": pgxTstzVal(gr.Day),
				"id": pgxUUIDVal(gr.ID), "first_seen": pgxTstzVal(gr.FirstSeen), "last_seen": pgxTstzVal(gr.LastSeen),
			})
		}
	case TypeModeration:
		var genRows []gen.DataExportModerationRow
		genRows, err = qr.DataExportModeration(ctx)
		colNames = []string{"entity_type", "reason", "status", "id", "created_at", "reporter"}

		for _, gr := range genRows {
			rows = append(rows, map[string]any{
				"entity_type": gr.EntityType, "reason": gr.Reason, "status": gr.Status,
				"id": pgxUUIDVal(gr.ID), "created_at": pgxTstzVal(gr.CreatedAt),
				"reporter": pgxStrVal(gr.Reporter),
			})
		}
	default:
		return nil, nil, fmt.Errorf("unsupported export type: %s", exportType)
	}

	if err != nil {
		return nil, nil, fmt.Errorf("querying %s: %w", exportType, err)
	}

	if !includeMetadata {
		dropExportMetadata(exportType, rows, &colNames)
	}

	return rows, colNames, nil
}

// exportMetadataColumns lists the per-type column names the include_metadata
// toggle appends — the same columns the concatenated queries used to add.
var exportMetadataColumns = map[string][]string{
	TypeUsers:        {"id", "created_at", "updated_at"},
	TypePosts:        {"id", "created_at", "updated_at"},
	TypeComments:     {"id", "created_at", "updated_at"},
	TypeOrders:       {"id", "created_at", "updated_at"},
	TypeTransactions: {"id", "created_at"},
	TypeAnalytics:    {"id", "first_seen", "last_seen"},
	TypeModeration:   {"id", "created_at"},
}

// dropExportMetadata removes the metadata columns from the rows and the
// ordered column list when include_metadata is false, reproducing the exact
// projection the concatenated queries emitted.
func dropExportMetadata(exportType string, rows []map[string]any, colNames *[]string) {
	meta := exportMetadataColumns[exportType]
	if len(meta) == 0 {
		return
	}

	drop := make(map[string]struct{}, len(meta))
	for _, c := range meta {
		drop[c] = struct{}{}
	}

	kept := (*colNames)[:0]
	for _, c := range *colNames {
		if _, isMeta := drop[c]; !isMeta {
			kept = append(kept, c)
		}
	}

	*colNames = kept

	for _, row := range rows {
		for _, c := range meta {
			delete(row, c)
		}
	}
}

// pgxUUIDVal reproduces pgx's generic uuid decode — [16]byte — so the
// value-type-sensitive renderers emit the same bytes the raw-SQL export did.
func pgxUUIDVal(u pgtype.UUID) any {
	if !u.Valid {
		return nil
	}

	return u.Bytes
}

// pgxTstzVal reproduces pgx's generic timestamptz decode — time.Time.
func pgxTstzVal(t pgtype.Timestamptz) any {
	if !t.Valid {
		return nil
	}

	return t.Time
}

// pgxStrVal reproduces pgx's generic nullable-text decode — string or nil.
func pgxStrVal(s *string) any {
	if s == nil {
		return nil
	}

	return *s
}

// pgxJSONVal reproduces pgx's generic jsonb decode — the document unmarshaled
// into map/slice/scalars, not the raw bytes.
func pgxJSONVal(raw []byte) any {
	if raw == nil {
		return nil
	}

	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}

	return v
}

// generateFile renders the export data in the requested format and stores it
// via the configured Storage backend. It returns the download URL and file
// size. Export files contain PII (e.g. user emails) and the storage backend
// is responsible for restricting file permissions (LocalStorage uses 0600).
func (s *Service) generateFile(ctx context.Context, exp gen.PlatformDataExport, rows []map[string]any, colNames []string) (string, int64, error) {
	baseName := sanitizeFilename(exp.Name)
	filename := fmt.Sprintf("export_%s_%s.%s", baseName, exp.ID.String()[:8], exp.Format)

	var data []byte

	var mimeType string

	var err error

	switch exp.Format {
	case FormatJSON:
		data, err = renderJSON(rows)
		mimeType = "application/json"
	case FormatCSV:
		data, err = renderCSV(rows, colNames)
		mimeType = "text/csv"
	default:
		// xlsx and any other value are rejected here. The handler also
		// rejects xlsx at request time (see ImplementedFormat), but the
		// worker must guard against rows that were queued before the
		// handler gained that check.
		return "", 0, fmt.Errorf("unsupported format: %s", exp.Format)
	}

	if err != nil {
		return "", 0, err
	}

	return s.storage.Store(ctx, exp.ID, filename, mimeType, data)
}

// renderJSON marshals rows as pretty-printed JSON bytes.
func renderJSON(rows []map[string]any) ([]byte, error) {
	data, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshaling JSON: %w", err)
	}

	return data, nil
}

// renderCSV writes rows as CSV bytes. The header row is derived from colNames
// (the ordered column names from the query's field descriptions), ensuring
// deterministic column ordering across runs. When there are no data rows the
// real column header is still written so downstream consumers know the
// schema; only when the query yielded no column descriptions at all does it
// fall back to a single `no_data` placeholder row.
func renderCSV(rows []map[string]any, colNames []string) ([]byte, error) {
	var buf strings.Builder
	w := csv.NewWriter(&buf)

	if len(colNames) == 0 {
		// No column descriptions at all — write a single placeholder so the
		// file is not empty and the reader can detect the no-data case.
		if err := w.Write([]string{"no_data"}); err != nil {
			return nil, fmt.Errorf("writing CSV placeholder: %w", err)
		}

		w.Flush()

		return []byte(buf.String()), nil
	}

	// Write header using the ordered column names, even when there are no
	// data rows, so the schema is discoverable.
	if err := w.Write(colNames); err != nil {
		return nil, fmt.Errorf("writing CSV header: %w", err)
	}

	// Write data rows.
	for _, row := range rows {
		record := make([]string, len(colNames))

		for i, col := range colNames {
			val := row[col]
			if val == nil {
				record[i] = ""
			} else {
				record[i] = fmt.Sprintf("%v", val)
			}
		}

		if err := w.Write(record); err != nil {
			return nil, fmt.Errorf("writing CSV row: %w", err)
		}
	}

	w.Flush()

	if err := w.Error(); err != nil {
		return nil, fmt.Errorf("flushing CSV: %w", err)
	}

	return []byte(buf.String()), nil
}

// sanitizeFilename replaces spaces and other filesystem-unsafe characters in
// the export name so the resulting filename is safe to use on disk. Only
// alphanumerics, dashes, and underscores are kept; everything else becomes
// an underscore.
func sanitizeFilename(name string) string {
	var b strings.Builder

	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}

	s := b.String()
	if s == "" {
		s = "export"
	}

	return s
}

// GetFilePath returns the on-disk path for an export's generated file. Used
// by the download handler to serve the file. The filename is reconstructed
// from the export record's name and ID using the same sanitization logic as
// generateFile.
func (s *Service) GetFilePath(ctx context.Context, id pgtype.UUID) (string, error) {
	exp, err := s.store.Get(ctx, id)
	if err != nil {
		return "", fmt.Errorf("fetching export: %w", err)
	}

	if exp.Status != "completed" || exp.FileUrl == nil || *exp.FileUrl == "" {
		return "", errors.New("export file not available")
	}

	baseName := sanitizeFilename(exp.Name)
	filename := fmt.Sprintf("export_%s_%s.%s", baseName, exp.ID.String()[:8], exp.Format)

	return s.storage.GetPath(exp.ID, filename)
}

// ListPendingExports returns pending exports for the worker.
func (s *Service) ListPendingExports(ctx context.Context, limit int32) ([]gen.PlatformDataExport, error) {
	return s.store.ListPending(ctx, limit)
}
