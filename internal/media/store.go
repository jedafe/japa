package media

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
)

// Store provides low-level database access for media.
type Store struct {
	write     *gen.Queries
	read      *gen.Queries
	writePool *pgxpool.Pool
	readPool  *pgxpool.Pool
}

// NewStore creates a Store backed by the given gen.Queries and pool instances.
func NewStore(read, write *gen.Queries, readPool, writePool *pgxpool.Pool) *Store {
	return &Store{read: read, write: write, readPool: readPool, writePool: writePool}
}

// InsertMedia creates a new media row and returns it.
func (s *Store) InsertMedia(ctx context.Context, params gen.InsertMediaParams) (gen.Medium, error) {
	m, err := s.write.InsertMedia(ctx, params)
	if err != nil {
		return gen.Medium{}, fmt.Errorf("inserting media: %w", err)
	}

	return m, nil
}

// GetMediaByID returns a media item by ID (excludes soft-deleted).
func (s *Store) GetMediaByIDs(ctx context.Context, ids []pgtype.UUID) ([]gen.Medium, error) {
	return s.read.GetMediaByIDs(ctx, ids)
}

func (s *Store) GetMediaByID(ctx context.Context, id pgtype.UUID) (gen.Medium, error) {
	m, err := s.read.GetMediaByID(ctx,
		id,
	)
	if err != nil {
		return gen.Medium{}, fmt.Errorf("getting media by ID: %w", err)
	}

	return m, nil
}

// GetMediaByIDWriter reads through the writer pool for post-mutation
// confirmation readbacks. With asynchronous replication, a read through the
// reader pool microseconds after COMMIT can lose the race against the WAL
// stream — the row returned is pre-mutation or, for a fresh insert, absent
// entirely. Mutation flows that report the resulting row back to the caller
// must read it where they wrote it (precedent: content store write-flow
// reads through s.write).
func (s *Store) GetMediaByIDWriter(ctx context.Context, id pgtype.UUID) (gen.Medium, error) {
	m, err := s.write.GetMediaByID(ctx,
		id,
	)
	if err != nil {
		return gen.Medium{}, fmt.Errorf("getting media by ID (writer): %w", err)
	}

	return m, nil
}

// GetMediaByIDAny returns a media item by ID including soft-deleted rows —
// needed by hard-delete and GC paths that must locate the storage object
// for a row GetMediaByID would filter out.
func (s *Store) GetMediaByIDAny(ctx context.Context, id pgtype.UUID) (gen.Medium, error) {
	m, err := s.read.GetMediaByIDAny(ctx,
		id,
	)
	if err != nil {
		return gen.Medium{}, fmt.Errorf("getting media by ID: %w", err)
	}

	return m, nil
}

// GetMediaByStoragePath returns a media item by its storage path.
func (s *Store) GetMediaByStoragePath(ctx context.Context, storagePath string) (gen.Medium, error) {
	m, err := s.read.GetMediaByStoragePath(ctx,
		storagePath,
	)
	if err != nil {
		return gen.Medium{}, fmt.Errorf("getting media by storage path: %w", err)
	}

	return m, nil
}

// ConfirmMedia marks a media item as confirmed.
func (s *Store) ConfirmMedia(ctx context.Context, id pgtype.UUID) error {
	if err := s.write.ConfirmMedia(ctx,
		id,
	); err != nil {
		return fmt.Errorf("confirming media: %w", err)
	}

	return nil
}

// UpdateMediaMetadata updates metadata fields on a media item (admin — no ownership check).
func (s *Store) UpdateMediaMetadata(ctx context.Context, params gen.UpdateMediaMetadataParams) error {
	if err := s.write.UpdateMediaMetadata(ctx, params); err != nil {
		return fmt.Errorf("updating media metadata: %w", err)
	}

	return nil
}

// UpdateMediaMetadataOwn updates metadata fields scoped to the uploader.
// Returns ErrMediaNotFound when the row is missing, already deleted, or
// owned by someone else — the owner-scoped update is :execrows, so the
// zero-row outcome is detected atomically inside the mutating statement
// itself rather than by a racy read-then-write.
func (s *Store) UpdateMediaMetadataOwn(ctx context.Context, params gen.UpdateMediaMetadataOwnParams) error {
	affected, err := s.write.UpdateMediaMetadataOwn(ctx, params)
	if err != nil {
		return fmt.Errorf("updating own media metadata: %w", err)
	}
	if affected == 0 {
		return ErrMediaNotFound
	}

	return nil
}

// SoftDeleteMedia soft-deletes a media item (admin — no ownership check).
func (s *Store) SoftDeleteMedia(ctx context.Context, id pgtype.UUID) error {
	if err := s.write.SoftDeleteMedia(ctx,
		id,
	); err != nil {
		return fmt.Errorf("soft-deleting media: %w", err)
	}

	return nil
}

// SoftDeleteMediaOwn soft-deletes a media item scoped to the uploader.
// Returns ErrMediaNotFound if the media belongs to a different user or
// does not exist, so the caller can return a 404 without leaking existence.
func (s *Store) SoftDeleteMediaOwn(ctx context.Context, id, uploaderID pgtype.UUID) error {
	affected, err := s.write.SoftDeleteMediaOwn(ctx, gen.SoftDeleteMediaOwnParams{
		ID: id,

		UploaderUserID: uploaderID,
	})
	if err != nil {
		return fmt.Errorf("soft-deleting own media: %w", err)
	}
	if affected == 0 {
		return ErrMediaNotFound
	}

	return nil
}

// HardDeleteMedia permanently removes a soft-deleted media item (admin
// ?force=true — gated by admin.hard_delete). Returns pgx.ErrNoRows when
// missing and errpkg.ErrNotDeleted while live.
func (s *Store) HardDeleteMedia(ctx context.Context, id pgtype.UUID) error {
	affected, err := s.write.HardDeleteMedia(ctx, id)
	if err != nil {
		return fmt.Errorf("hard deleting media: %w", err)
	}

	if affected == 0 {
		if _, err := s.read.GetMediaByIDAny(ctx, id); err != nil {
			return pgx.ErrNoRows
		}

		return errpkg.ErrNotDeleted
	}

	return nil
}

// ListMediaByUploader returns paginated media for a specific uploader.
func (s *Store) ListMediaByUploader(ctx context.Context, uploaderID pgtype.UUID, limit, offset int32) ([]gen.Medium, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	items, err := s.read.ListMediaByUploader(ctx, gen.ListMediaByUploaderParams{
		UploaderUserID: uploaderID,
		PageOffset:     offset,
		PageLimit:      limit,
	})
	if err != nil {
		return nil, fmt.Errorf("listing media by uploader: %w", err)
	}

	return items, nil
}

// ListMedia returns all non-deleted media for a platform.
func (s *Store) ListMedia(ctx context.Context, limit, offset int32) ([]gen.Medium, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	items, err := s.read.ListMedia(ctx, gen.ListMediaParams{
		PageOffset: offset,
		PageLimit:  limit,
	})
	if err != nil {
		return nil, fmt.Errorf("listing media by platform: %w", err)
	}

	return items, nil
}

// ListMediaByType returns paginated media matching a MIME type prefix.
func (s *Store) ListMediaByType(ctx context.Context, mimePattern string, limit, offset int32) ([]gen.Medium, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	items, err := s.read.ListMediaByType(ctx, gen.ListMediaByTypeParams{
		MimePattern: &mimePattern,
		PageOffset:  offset,
		PageLimit:   limit,
	})
	if err != nil {
		return nil, fmt.Errorf("listing media by type: %w", err)
	}

	return items, nil
}

// SearchMedia searches media by filename, alt_text, and caption.
func (s *Store) SearchMedia(ctx context.Context, query string, limit, offset int32) ([]gen.Medium, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	items, err := s.read.SearchMedia(ctx, gen.SearchMediaParams{
		Query:      &query,
		PageOffset: offset,
		PageLimit:  limit,
	})
	if err != nil {
		return nil, fmt.Errorf("searching media: %w", err)
	}

	return items, nil
}

// CountMediaByUploader returns the count of non-deleted media for an uploader.
func (s *Store) CountMediaByUploader(ctx context.Context, uploaderID pgtype.UUID) (int32, error) {
	count, err := s.read.CountMediaByUploader(ctx,

		uploaderID,
	)
	if err != nil {
		return 0, fmt.Errorf("counting media by uploader: %w", err)
	}

	return count, nil
}

// CountMedia returns the count of all non-deleted media for a platform.
func (s *Store) CountMedia(ctx context.Context) (int32, error) {
	count, err := s.read.CountMedia(ctx)
	if err != nil {
		return 0, fmt.Errorf("counting media by platform: %w", err)
	}

	return count, nil
}

// CountMediaByType returns the count of non-deleted media matching a MIME type prefix.
func (s *Store) CountMediaByType(ctx context.Context, mimePattern string) (int32, error) {
	count, err := s.read.CountMediaByType(ctx,

		&mimePattern,
	)
	if err != nil {
		return 0, fmt.Errorf("counting media by type: %w", err)
	}

	return count, nil
}

// CountSearchMedia returns the count of non-deleted media matching a search query.
func (s *Store) CountSearchMedia(ctx context.Context, query string) (int32, error) {
	count, err := s.read.CountSearchMedia(ctx,

		&query,
	)
	if err != nil {
		return 0, fmt.Errorf("counting search media: %w", err)
	}

	return count, nil
}

// ListMediaFiltered returns paginated media matching the given filters
// (uploader, mime type, search query, status, flagged, deleted, missing).
// Empty/zero values mean "no filter on this field". Used by the admin and
// own-library media list endpoints.
func (s *Store) ListMediaFiltered(ctx context.Context, uploaderID pgtype.UUID, mimePattern, query, status, flagged, deleted, missing string, limit, offset int32) ([]gen.Medium, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	items, err := s.read.ListMediaFiltered(ctx, gen.ListMediaFilteredParams{
		Deleted:        deleted,
		Missing:        missing,
		UploaderUserID: uploaderID,
		MimePattern:    mimePattern,
		Query:          query,
		Status:         status,
		Flagged:        flagged,
		PageOffset:     offset,
		PageLimit:      limit,
	})
	if err != nil {
		return nil, fmt.Errorf("listing filtered media: %w", err)
	}

	return items, nil
}

// CountMediaFiltered returns the count of media matching the given filters,
// ignoring limit/offset. Used to compute total_pages for the admin list.
func (s *Store) CountMediaFiltered(ctx context.Context, uploaderID pgtype.UUID, mimePattern, query, status, flagged, deleted, missing string) (int32, error) {
	count, err := s.read.CountMediaFiltered(ctx, gen.CountMediaFilteredParams{
		Deleted:        deleted,
		Missing:        missing,
		UploaderUserID: uploaderID,
		MimePattern:    mimePattern,
		Query:          query,
		Status:         status,
		Flagged:        flagged,
	})
	if err != nil {
		return 0, fmt.Errorf("counting filtered media: %w", err)
	}

	return count, nil
}

// MarkMediaMissingByObject flags the row at bucket/path as missing its
// storage object. Idempotent — a no-op once flagged.
func (s *Store) MarkMediaMissingByObject(ctx context.Context, bucket, storagePath string) error {
	if err := s.write.MarkMediaMissingByObject(ctx, gen.MarkMediaMissingByObjectParams{
		StorageBucket: bucket,
		StoragePath:   storagePath,
	}); err != nil {
		return fmt.Errorf("marking media missing: %w", err)
	}

	return nil
}

// ClearMediaMissingByObject clears the missing flag on the row at
// bucket/path — called when an object lands or verifies present.
func (s *Store) ClearMediaMissingByObject(ctx context.Context, bucket, storagePath string) error {
	if err := s.write.ClearMediaMissingByObject(ctx, gen.ClearMediaMissingByObjectParams{
		StorageBucket: bucket,
		StoragePath:   storagePath,
	}); err != nil {
		return fmt.Errorf("clearing media missing flag: %w", err)
	}

	return nil
}

// ListMediaObjectsForReconcile returns a keyset-paginated batch of
// storage-object coordinates for the reconcile-missing sweep.
func (s *Store) ListMediaObjectsForReconcile(ctx context.Context, afterID pgtype.UUID, limit int32) ([]gen.ListMediaObjectsForReconcileRow, error) {
	rows, err := s.read.ListMediaObjectsForReconcile(ctx, gen.ListMediaObjectsForReconcileParams{
		AfterID:  afterID,
		RowLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("listing media objects for reconcile: %w", err)
	}

	return rows, nil
}

// ListMediaFromPublicPostsByUser returns paginated media that is the
// featured/header image of the user's published, public posts. Public-safe:
// excludes unconfirmed media, group-restricted media, and draft/private-post
// media. Powers the public profile Media tab.
func (s *Store) ListMediaFromPublicPostsByUser(ctx context.Context, authorID pgtype.UUID, limit, offset int32) ([]gen.Medium, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	items, err := s.read.ListMediaFromPublicPostsByUser(ctx, gen.ListMediaFromPublicPostsByUserParams{
		AuthorID:   authorID,
		PageOffset: offset,
		PageLimit:  limit,
	})
	if err != nil {
		return nil, fmt.Errorf("listing media from public posts by user: %w", err)
	}

	return items, nil
}

// CountMediaFromPublicPostsByUser returns the count of media that is the
// featured/header image of the user's published, public posts.
func (s *Store) CountMediaFromPublicPostsByUser(ctx context.Context, authorID pgtype.UUID) (int32, error) {
	count, err := s.read.CountMediaFromPublicPostsByUser(ctx,

		authorID,
	)
	if err != nil {
		return 0, fmt.Errorf("counting media from public posts by user: %w", err)
	}

	return count, nil
}

// ListMediaFromOrgPublicPosts returns media used as featured/header images by
// the org's published-public posts, paginated. Powers the org Media tab.
func (s *Store) ListMediaFromOrgPublicPosts(ctx context.Context, orgID pgtype.UUID, limit, offset int32) ([]gen.Medium, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	items, err := s.read.ListMediaFromOrgPublicPosts(ctx, gen.ListMediaFromOrgPublicPostsParams{
		OrganizationID: orgID,
		PageOffset:     offset,
		PageLimit:      limit,
	})
	if err != nil {
		return nil, fmt.Errorf("listing media from org public posts: %w", err)
	}

	return items, nil
}

// CountMediaFromOrgPublicPosts returns the count of media that is the
// featured/header image of the org's published, public posts.
func (s *Store) CountMediaFromOrgPublicPosts(ctx context.Context, orgID pgtype.UUID) (int32, error) {
	count, err := s.read.CountMediaFromOrgPublicPosts(ctx,

		orgID,
	)
	if err != nil {
		return 0, fmt.Errorf("counting media from org public posts: %w", err)
	}

	return count, nil
}

// BulkSoftDeleteMedia soft-deletes multiple media items (admin — no ownership check).
func (s *Store) BulkSoftDeleteMedia(ctx context.Context, mediaIDs []pgtype.UUID) error {
	if len(mediaIDs) == 0 {
		return nil
	}

	if err := s.write.BulkSoftDeleteMedia(ctx,

		mediaIDs,
	); err != nil {
		return fmt.Errorf("bulk soft-deleting media: %w", err)
	}

	return nil
}

// BulkSoftDeleteMediaOwn soft-deletes multiple media items scoped to the
// uploader and reports how many rows were actually deleted — missing,
// foreign-owned, or already-deleted rows do not count.
func (s *Store) BulkSoftDeleteMediaOwn(ctx context.Context, uploaderID pgtype.UUID, mediaIDs []pgtype.UUID) (int64, error) {
	if len(mediaIDs) == 0 {
		return 0, nil
	}

	affected, err := s.write.BulkSoftDeleteMediaOwn(ctx, gen.BulkSoftDeleteMediaOwnParams{
		UploaderUserID: uploaderID,
		MediaIds:       mediaIDs,
	})
	if err != nil {
		return 0, fmt.Errorf("bulk soft-deleting own media: %w", err)
	}

	return affected, nil
}

// QuarantinedMedia holds the full media row including quarantine fields.
type QuarantinedMedia struct {
	ID pgtype.UUID `json:"id"`

	UploaderUserID   pgtype.UUID        `json:"uploader_user_id"`
	OriginalFilename string             `json:"original_filename"`
	MimeType         string             `json:"mime_type"`
	FileSizeBytes    int64              `json:"file_size_bytes"`
	WidthPx          *int32             `json:"width_px,omitempty"`
	HeightPx         *int32             `json:"height_px,omitempty"`
	DurationSecs     pgtype.Numeric     `json:"duration_secs,omitempty"`
	StoragePath      string             `json:"storage_path"`
	StorageBucket    string             `json:"storage_bucket"`
	AltText          *string            `json:"alt_text,omitempty"`
	Caption          *string            `json:"caption,omitempty"`
	Confirmed        bool               `json:"confirmed"`
	DeletedAt        pgtype.Timestamptz `json:"deleted_at,omitempty"`
	QuarantineReason *string            `json:"quarantine_reason,omitempty"`
	QuarantinedAt    pgtype.Timestamptz `json:"quarantined_at,omitempty"`
	ReviewedBy       pgtype.UUID        `json:"reviewed_by,omitempty"`
	ReviewedAt       pgtype.Timestamptz `json:"reviewed_at,omitempty"`
	CreatedAt        pgtype.Timestamptz `json:"created_at"`
	UserGroupID      pgtype.UUID        `json:"user_group_id,omitempty"`
}

// ScanMediaRow holds the minimal fields needed for virus scanning.
type ScanMediaRow struct {
	StorageBucket    string
	StoragePath      string
	OriginalFilename string
	UploaderUserID   string
}

// UpdateMediaStoragePath updates the storage path for a media item.
// Used after video processing to point to the new file location.
func (s *Store) UpdateMediaStoragePath(ctx context.Context, id pgtype.UUID, storagePath string) error {
	if err := s.write.UpdateMediaStoragePath(ctx, gen.UpdateMediaStoragePathParams{StoragePath: storagePath, ID: id}); err != nil {
		return fmt.Errorf("updating media storage path: %w", err)
	}

	return nil
}

// UpdateMediaStorage records a storage rewrite — used by image
// optimization (content:process_image) to store the re-encoded MIME,
// size, and storage path atomically.
func (s *Store) UpdateMediaStorage(ctx context.Context, params gen.UpdateMediaStorageParams) error {
	if err := s.write.UpdateMediaStorage(ctx, params); err != nil {
		return fmt.Errorf("updating media storage: %w", err)
	}

	return nil
}

// ListMediaDeletedForCleanup returns soft-deleted media rows past the
// retention window for the media:cleanup_deleted sweep.
func (s *Store) ListMediaDeletedForCleanup(ctx context.Context, params gen.ListMediaDeletedForCleanupParams) ([]gen.ListMediaDeletedForCleanupRow, error) {
	rows, err := s.read.ListMediaDeletedForCleanup(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("listing media deleted for cleanup: %w", err)
	}

	return rows, nil
}

// ListMediaForOptimization returns media rows holding optimizable raster
// content above the given size threshold.
func (s *Store) ListMediaForOptimization(ctx context.Context, params gen.ListMediaForOptimizationParams) ([]gen.ListMediaForOptimizationRow, error) {
	rows, err := s.read.ListMediaForOptimization(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("listing media for optimization: %w", err)
	}

	return rows, nil
}

// uuidBytesToPgtype converts the scan pipeline's raw 16-byte UUID form into
// the pgtype wrapper sqlc-generated queries bind.
func uuidBytesToPgtype(b []byte) (pgtype.UUID, error) {
	var u pgtype.UUID
	if len(b) != 16 {
		return u, fmt.Errorf("uuid byte length %d", len(b))
	}
	copy(u.Bytes[:], b)
	u.Valid = true
	return u, nil
}

// GetMediaForScan retrieves a media item by ID for the background virus
// scan worker.
func (s *Store) GetMediaForScan(ctx context.Context, mediaID []byte) (ScanMediaRow, error) {
	var row ScanMediaRow

	uid, err := uuidBytesToPgtype(mediaID)
	if err != nil {
		return ScanMediaRow{}, fmt.Errorf("getting media for scan: %w", err)
	}

	gr, err := s.read.GetMediaForScan(ctx, uid)
	if err != nil {
		return ScanMediaRow{}, fmt.Errorf("getting media for scan: %w", err)
	}

	row.StorageBucket = gr.StorageBucket
	row.StoragePath = gr.StoragePath
	row.OriginalFilename = gr.OriginalFilename
	row.UploaderUserID = gr.UploaderUserID

	return row, nil
}

// ConfirmMediaByID marks a media item as confirmed.
// Used by the background scan processor after a clean virus scan.
func (s *Store) ConfirmMediaByID(ctx context.Context, mediaID []byte) error {
	uid, err := uuidBytesToPgtype(mediaID)
	if err != nil {
		return fmt.Errorf("confirming media by ID: %w", err)
	}

	if err := s.write.ConfirmLiveMedia(ctx, uid); err != nil {
		return fmt.Errorf("confirming media by ID: %w", err)
	}

	return nil
}

// RejectMediaByID soft-deletes a media item and logs the virus name.
// Used by the background scan processor when ClamAV detects malware.
func (s *Store) RejectMediaByID(ctx context.Context, mediaID []byte, virusName string) error {
	uid, err := uuidBytesToPgtype(mediaID)
	if err != nil {
		return fmt.Errorf("rejecting media by ID: %w", err)
	}

	if err := s.write.RejectMediaByIDAndVirus(ctx, gen.RejectMediaByIDAndVirusParams{VirusName: &virusName, ID: uid}); err != nil {
		return fmt.Errorf("rejecting media by ID: %w", err)
	}

	return nil
}

// QuarantineMedia marks a media item as quarantined.
// This allows admins to review false positives before permanent removal.
func (s *Store) QuarantineMedia(ctx context.Context, mediaID []byte, reason string) error {
	uid, err := uuidBytesToPgtype(mediaID)
	if err != nil {
		return fmt.Errorf("quarantining media by ID: %w", err)
	}

	if err := s.write.QuarantineMediaByID(ctx, gen.QuarantineMediaByIDParams{Reason: &reason, ID: uid}); err != nil {
		return fmt.Errorf("quarantining media by ID: %w", err)
	}

	return nil
}

// ApproveQuarantined clears quarantine fields and confirms the media item.
func (s *Store) ApproveQuarantined(ctx context.Context, mediaID, reviewerID pgtype.UUID) error {
	if err := s.write.ApproveQuarantinedMedia(ctx, gen.ApproveQuarantinedMediaParams{
		ReviewedBy: reviewerID,
		ID:         mediaID,
	}); err != nil {
		return fmt.Errorf("approving quarantined media: %w", err)
	}

	return nil
}

// RejectQuarantined soft-deletes a quarantined media item after admin review.
func (s *Store) RejectQuarantined(ctx context.Context, mediaID, reviewerID pgtype.UUID) error {
	if err := s.write.RejectQuarantinedMedia(ctx, gen.RejectQuarantinedMediaParams{
		ReviewedBy: reviewerID,
		ID:         mediaID,
	}); err != nil {
		return fmt.Errorf("rejecting quarantined media: %w", err)
	}

	return nil
}

// AdminUpdateStatus allows admin to change media status for any item.
func (s *Store) AdminUpdateStatus(ctx context.Context, params gen.AdminUpdateMediaStatusParams) error {
	if err := s.write.AdminUpdateMediaStatus(ctx, params); err != nil {
		return fmt.Errorf("updating media status: %w", err)
	}

	return nil
}

// ListQuarantined returns all quarantined media items for a platform.
func (s *Store) ListQuarantined(ctx context.Context, limit, offset int32) ([]QuarantinedMedia, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	rows, err := s.read.ListQuarantinedMedia(ctx, gen.ListQuarantinedMediaParams{
		PageLimit:  limit,
		PageOffset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing quarantined media: %w", err)
	}

	items := make([]QuarantinedMedia, len(rows))
	for i, r := range rows {
		items[i] = QuarantinedMedia{
			ID: r.ID,

			UploaderUserID:   r.UploaderUserID,
			OriginalFilename: r.OriginalFilename,
			MimeType:         r.MimeType,
			FileSizeBytes:    r.FileSizeBytes,
			WidthPx:          r.WidthPx,
			HeightPx:         r.HeightPx,
			DurationSecs:     r.DurationSecs,
			StoragePath:      r.StoragePath,
			StorageBucket:    r.StorageBucket,
			AltText:          r.AltText,
			Caption:          r.Caption,
			Confirmed:        r.Confirmed,
			DeletedAt:        r.DeletedAt,
			QuarantineReason: r.QuarantineReason,
			QuarantinedAt:    r.QuarantinedAt,
			ReviewedBy:       r.ReviewedBy,
			ReviewedAt:       r.ReviewedAt,
			CreatedAt:        r.CreatedAt,
		}
	}

	return items, nil
}

// GetQuarantinedMedia returns a single quarantined media item by ID.
func (s *Store) GetQuarantinedMedia(ctx context.Context, mediaID pgtype.UUID) (QuarantinedMedia, error) {
	gr, err := s.read.GetQuarantinedMediaRow(ctx, mediaID)
	if err != nil {
		return QuarantinedMedia{}, fmt.Errorf("getting quarantined media: %w", err)
	}

	return QuarantinedMedia{
		ID:               gr.ID,
		UploaderUserID:   gr.UploaderUserID,
		OriginalFilename: gr.OriginalFilename,
		MimeType:         gr.MimeType,
		FileSizeBytes:    gr.FileSizeBytes,
		WidthPx:          gr.WidthPx,
		HeightPx:         gr.HeightPx,
		DurationSecs:     gr.DurationSecs,
		StoragePath:      gr.StoragePath,
		StorageBucket:    gr.StorageBucket,
		AltText:          gr.AltText,
		Caption:          gr.Caption,
		Confirmed:        gr.Confirmed,
		DeletedAt:        gr.DeletedAt,
		QuarantineReason: gr.QuarantineReason,
		QuarantinedAt:    gr.QuarantinedAt,
		ReviewedBy:       gr.ReviewedBy,
		ReviewedAt:       gr.ReviewedAt,
		CreatedAt:        gr.CreatedAt,
	}, nil
}
