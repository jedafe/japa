// Package stores provides sqlc-backed CRUD for the intelligence spine
// tables not owned by the sources sub-package: intel_raw_documents,
// intel_records, intel_review_log, and the scholarships projection table.
// // It follows the same adapter pattern as internal/scholarships/store.go and
// internal/intelligence/sources/store.go: a thin wrapper around gen.Queries
// that stamps each error with the "stores: <op>: %w" prefix so callers get a
// consistent, traceable error chain.
// // All queries are platform-scoped (ADR-112 Amendment 2). Every wrapper method
// takes a ID pgtype.UUID as its first argument (after ctx) and stamps it
// into the sqlc query params, guaranteeing data isolation across platforms
// regardless of what the caller populated in the params struct.
// // Ref: docs/superpowers/specs/2026-08-12-japa-intelligence-system-design.md
package stores

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/slugredirect"
)

// Store wraps the sqlc-generated Queries for the intelligence spine tables
// (raw documents, records, review log) and the scholarships projection.
// All four table groups are served by one store because they are
// intelligence-related and commonly used together by the extractor,
// dedup, promoter, and freshness workers.
type Store struct {
	queries *gen.Queries
	pool    *db.DB
}

// NewStore creates a stores backed by the given database. The queries field
// uses database.Writer (the primary) because the store performs both reads
// and writes through s.queries — approve/reject/edit handlers call
// UpdateIntelRecordStatus and UpdateIntelRecordEditorialOverrides directly
// (not through WithTx). Using database.Reader (the read-only replica) for
// these writes caused "cannot execute UPDATE in a read-only transaction"
// errors (SQLSTATE 25006) on every review mutation. WithTx already uses
// database.Writer, so transactional writes were unaffected.
func NewStore(database *db.DB) *Store {
	return &Store{
		queries: gen.New(database.Writer),
		pool:    database,
	}
}

// WithTx executes fn inside a database transaction. If fn returns an error,
// the transaction rolls back; otherwise it commits. The fn callback receives
// a transactional *Store whose queries run against the transaction, so all
// writes inside fn are atomic (BUG-01/02 fix: §6.2 transaction boundary).
// // The transactional Store does not carry ID itself: the caller passes
// ID to each method invoked inside fn, preserving the explicit
// per-call platform-scoping contract (ADR-112 Amendment 2).
func (s *Store) WithTx(ctx context.Context, fn func(*Store) error) error {
	return db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		return fn(&Store{queries: q, pool: s.pool})
	})
}

// GetGuideSlug returns the slug and content_type of a public contents row by
// id — used to resolve a radar item's guide_id to its canonical frontend route.
// Draft and unpublished guides have no public canonical route; Radar must keep
// the projection detail instead of redirecting users to an inaccessible page.
func (s *Store) GetGuideSlug(ctx context.Context, id pgtype.UUID) (string, string, error) {
	row, err := gen.New(s.pool.Reader).GetPublishedContentSlugType(ctx, id)
	return row.Slug, row.ContentType, err
}

// ---------------------------------------------------------------------------
// IntelRawDocuments
// ---------------------------------------------------------------------------

// CreateIntelRawDocument inserts a fetched raw document (headers + body) and
// returns the persisted row, including its server-generated id and
// retrieved_at timestamp. The ID is stamped into the row regardless of
// any value the caller set on arg.
func (s *Store) CreateIntelRawDocument(ctx context.Context, arg gen.CreateIntelRawDocumentParams) (gen.IntelRawDocument, error) {
	row, err := s.queries.CreateIntelRawDocument(ctx, arg)
	if err != nil {
		return gen.IntelRawDocument{}, fmt.Errorf("stores: create intel raw document: %w", err)
	}

	return row, nil
}

// GetLatestIntelRawDocHash returns the content_hash of the most recently
// retrieved raw document for a source. Callers use this to short-circuit
// unchanged upstream content (dedup, Task 17).
func (s *Store) GetLatestIntelRawDocHash(ctx context.Context, sourceID pgtype.UUID) (string, error) {
	hash, err := s.queries.GetLatestIntelRawDocHash(ctx,

		sourceID,
	)
	if err != nil {
		return "", fmt.Errorf("stores: get latest intel raw doc hash: %w", err)
	}

	return hash, nil
}

// GetLatestIntelRawDocHashForChannel returns the content_hash of the most
// recently retrieved raw document for a channel. detect_changes uses this
// so two channels of the same source compare against their own prior crawl
// instead of cross-contaminating each other's hash.
func (s *Store) GetLatestIntelRawDocHashForChannel(ctx context.Context, channelID pgtype.UUID) (string, error) {
	hash, err := s.queries.GetLatestIntelRawDocHashByChannel(ctx, channelID)
	if err != nil {
		return "", fmt.Errorf("stores: get latest intel raw doc hash by channel: %w", err)
	}

	return hash, nil
}

// GetLatestIntelRawDocHashForChannelURL returns the content_hash of the most
// recently retrieved raw document a channel captured from a specific URL —
// the prior hash for derived fetches (Phase-2 manifest fan-out), whose pages
// compare against their own previous capture rather than the manifest's.
func (s *Store) GetLatestIntelRawDocHashForChannelURL(ctx context.Context, channelID pgtype.UUID, url string) (string, error) {
	hash, err := s.queries.GetLatestIntelRawDocHashForChannelURL(ctx, gen.GetLatestIntelRawDocHashForChannelURLParams{
		ChannelID: channelID,
		Url:       url,
	})
	if err != nil {
		return "", fmt.Errorf("stores: get latest intel raw doc hash by channel+url: %w", err)
	}

	return hash, nil
}

// GetIntelRawDocIDByChannelURLHash finds an already-materialized inbound doc
// for (channel, url, content_hash) — the deterministic address an email or
// websub event writes under. A re-run that already persisted the doc reuses
// it instead of stacking a duplicate row (Phase-3 redrive idempotency).
// false = no matching doc.
func (s *Store) GetIntelRawDocIDByChannelURLHash(ctx context.Context, channelID pgtype.UUID, url, hash string) (pgtype.UUID, bool, error) {
	id, err := s.queries.GetIntelRawDocIDByChannelURLHash(ctx, gen.GetIntelRawDocIDByChannelURLHashParams{
		ChannelID:   channelID,
		Url:         url,
		ContentHash: hash,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, false, nil
		}

		return pgtype.UUID{}, false, fmt.Errorf("stores: get raw doc id by channel+url+hash: %w", err)
	}

	return id, true, nil
}

// GetLatestIntelManifestDocHashByChannel returns the content_hash of the
// newest manifest document for a channel — the prior hash for sitemap/
// wayback crawls (Phase 2). The content_type marker keeps a non-manifest
// fallback-ladder doc from becoming the manifest's diff baseline.
func (s *Store) GetLatestIntelManifestDocHashByChannel(ctx context.Context, channelID pgtype.UUID) (string, error) {
	hash, err := s.queries.GetLatestIntelManifestDocHashByChannel(ctx, channelID)
	if err != nil {
		return "", fmt.Errorf("stores: get latest intel manifest doc hash by channel: %w", err)
	}

	return hash, nil
}

// GetLatestIntelRawDocBodyLenByChannel returns the byte size of the
// channel's previous top-level HTML capture — the content-collapse guard's
// baseline (bot-wall hardening). intelFetchChannel compares a new capture
// against it: a body that shrank past the collapse bounds reads as a wall
// stub, not editorial change.
func (s *Store) GetLatestIntelRawDocBodyLenByChannel(ctx context.Context, channelID pgtype.UUID) (int64, error) {
	n, err := s.queries.GetLatestIntelRawDocBodyLenByChannel(ctx, channelID)
	if err != nil {
		return 0, fmt.Errorf("stores: get latest intel raw doc body len by channel: %w", err)
	}

	return int64(n), nil
}

// GetLatestIntelRawDocHTTPHeadersByChannel returns the stored response
// headers of the channel's previous top-level capture — the validators
// the worker forwards as conditional-GET headers so an unchanged upstream
// can answer 304 instead of re-shipping the body. Keys keep the flattened
// http.Header form ("Etag", "Last-Modified"); nil map when no prior doc
// or no stored headers exist.
func (s *Store) GetLatestIntelRawDocHTTPHeadersByChannel(ctx context.Context, channelID pgtype.UUID) (map[string]string, error) {
	raw, err := s.queries.GetLatestIntelRawDocHTTPHeadersByChannel(ctx, channelID)
	if err != nil {
		return nil, fmt.Errorf("stores: get latest intel raw doc headers by channel: %w", err)
	}

	if len(raw) == 0 {
		return nil, nil
	}

	var headers map[string]string
	if err := json.Unmarshal(raw, &headers); err != nil {
		return nil, fmt.Errorf("stores: decode latest intel raw doc headers: %w", err)
	}

	return headers, nil
}

// GetPrevIntelRawDocByChannel returns the newest manifest document for a
// channel excluding the given one — the previous manifest a sitemap/wayback
// diff compares against during Phase-2 fan-out.
func (s *Store) GetPrevIntelRawDocByChannel(ctx context.Context, channelID, excludeID pgtype.UUID) (gen.IntelRawDocument, error) {
	row, err := s.queries.GetPrevIntelRawDocByChannel(ctx, gen.GetPrevIntelRawDocByChannelParams{
		ChannelID: channelID,
		ID:        excludeID,
	})
	if err != nil {
		return gen.IntelRawDocument{}, fmt.Errorf("stores: get prev intel raw doc by channel: %w", err)
	}

	return row, nil
}

// GetPrevIntelRawDocForChannelURL returns the newest manifest document a
// channel captured from a specific URL excluding the given one — the diff
// baseline for nested manifest expansion (a sitemapindex member fetched as
// a derived sitemap doc compares against the previous capture of that URL,
// not the channel's top-level manifest).
func (s *Store) GetPrevIntelRawDocForChannelURL(ctx context.Context, channelID pgtype.UUID, url string, excludeID pgtype.UUID) (gen.IntelRawDocument, error) {
	row, err := s.queries.GetPrevIntelRawDocForChannelURL(ctx, gen.GetPrevIntelRawDocForChannelURLParams{
		ChannelID: channelID,
		Url:       url,
		ID:        excludeID,
	})
	if err != nil {
		return gen.IntelRawDocument{}, fmt.Errorf("stores: get prev intel raw doc by channel+url: %w", err)
	}

	return row, nil
}

// GetIntelRawDocument fetches a single raw document by its primary key. Used
// by the control panel moderation surface (raw content pane) to render the
// fetched HTML/JSON/PDF body for reviewer inspection.
func (s *Store) GetIntelRawDocument(ctx context.Context, id pgtype.UUID) (gen.IntelRawDocument, error) {
	row, err := s.queries.GetIntelRawDocument(ctx,

		id,
	)
	if err != nil {
		return gen.IntelRawDocument{}, fmt.Errorf("stores: get intel raw document: %w", err)
	}

	return row, nil
}

// ---------------------------------------------------------------------------
// IntelSources
// ---------------------------------------------------------------------------

// GetIntelSource fetches a single intel source by its primary key. Used by the
// promoter (Task 19) to resolve source_url, source_type, and trust_level for a
// promoted projection row.
func (s *Store) GetIntelSource(ctx context.Context, id pgtype.UUID) (gen.IntelSource, error) {
	row, err := s.queries.GetIntelSource(ctx,

		id,
	)
	if err != nil {
		return gen.IntelSource{}, fmt.Errorf("stores: get intel source: %w", err)
	}

	return row, nil
}

// ListIntelSourcesByIDs batch-fetches sources for the blocked-sources list
// (BLK-018 — replaces the per-ID Get loop in HandleListBlockedSources).
func (s *Store) ListIntelSourcesByIDs(ctx context.Context, ids []pgtype.UUID) ([]gen.IntelSource, error) {
	rows, err := s.queries.ListIntelSourcesByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("stores: list intel sources by ids: %w", err)
	}

	return rows, nil
}

// GetPersonaUserID resolves the backing user_id for an AI persona. Used by
// promoters to stamp contents.author_id with the persona's bot user instead
// of the invalid default author ID (FK violation fix). Returns an invalid
// pgtype.UUID when the persona does not exist so the caller can fall back
// to the default author.
func (s *Store) GetPersonaUserID(ctx context.Context, personaID pgtype.UUID) (pgtype.UUID, error) {
	row, err := s.queries.GetIntelPersonaUserID(ctx,

		personaID,
	)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("stores: get persona user_id: %w", err)
	}

	return row, nil
}

// GetCountrySpace resolves the country-level geo space (§05) id for an
// extracted country value. Extractions carry ISO-3 codes ("USA"), ISO-2
// codes ("US"), and English names ("Japan", "United Kingdom") while
// spaces.geo_code stores ISO-2 — so the value is normalized through the
// ISO-3 map and common aliases first, then matched by geo_code, then by
// name as a last resort. Returns an invalid pgtype.UUID (NULL) when no
// country space matches so the caller can leave country_space_id nullable.
// BUG-005 fix (spec §455).
func (s *Store) GetCountrySpace(ctx context.Context, countryCode string) (pgtype.UUID, error) {
	raw := strings.TrimSpace(countryCode)
	if raw == "" {
		return pgtype.UUID{}, nil
	}

	for _, code := range countryCodeCandidates(raw) {
		row, err := s.queries.GetSpaceByGeoCode(ctx, &code)
		if err == nil {
			return row.ID, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, fmt.Errorf("stores: get country space: %w", err)
		}
	}

	name := countryNameCandidate(raw)
	row, err := s.queries.GetCountrySpaceByName(ctx, name)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, nil
		}
		return pgtype.UUID{}, fmt.Errorf("stores: get country space by name: %w", err)
	}

	return row, nil
}

// GetSpacesByIDs returns id/name/geo_code for a set of spaces — used by the
// radar handler to resolve canonical country display names for geo-linked
// intel items in one batch query.
func (s *Store) GetSpacesByIDs(ctx context.Context, ids []pgtype.UUID) ([]gen.GetSpacesByIDsRow, error) {
	rows, err := s.queries.GetSpacesByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("stores: get spaces by ids: %w", err)
	}

	return rows, nil
}

// ---------------------------------------------------------------------------
// IntelRecords
// ---------------------------------------------------------------------------

// CreateIntelRecord inserts a newly extracted intel record in the
// 'extracted' status and returns the persisted row. The ID is stamped
// into the row regardless of any value the caller set on arg.
func (s *Store) CreateIntelRecord(ctx context.Context, arg gen.CreateIntelRecordParams) (gen.IntelRecord, error) {
	row, err := s.queries.CreateIntelRecord(ctx, arg)
	if err != nil {
		return gen.IntelRecord{}, fmt.Errorf("stores: create intel record: %w", err)
	}

	return row, nil
}

// GetIntelRecord fetches a single intel record by its primary key.
func (s *Store) GetIntelRecord(ctx context.Context, id pgtype.UUID) (gen.IntelRecord, error) {
	row, err := s.queries.GetIntelRecord(ctx,

		id,
	)
	if err != nil {
		return gen.IntelRecord{}, fmt.Errorf("stores: get intel record: %w", err)
	}

	return row, nil
}

// GetIntelRecordForUpdate loads one record under a row lock inside the
// caller's transaction.
func (s *Store) GetIntelRecordForUpdate(ctx context.Context, id pgtype.UUID) (gen.IntelRecord, error) {
	row, err := s.queries.GetIntelRecordForUpdate(ctx, id)
	if err != nil {
		return gen.IntelRecord{}, fmt.Errorf("stores: get intel record for update: %w", err)
	}

	return row, nil
}

// GetIntelRecordByExternalKey fetches a single intel record by the
// (source_id, external_key) natural key. Used by the dedup stage (Task 17)
// to detect re-extractions of the same upstream entity. The ID is
// stamped into the query params regardless of any value the caller set on
// arg.
func (s *Store) GetIntelRecordByExternalKey(ctx context.Context, arg gen.GetIntelRecordByExternalKeyParams) (gen.IntelRecord, error) {
	row, err := s.queries.GetIntelRecordByExternalKey(ctx, arg)
	if err != nil {
		return gen.IntelRecord{}, fmt.Errorf("stores: get intel record by external key: %w", err)
	}

	return row, nil
}

// ListIntelRecordsByExternalKey fetches all intel records matching the given
// external_key across ALL sources (within the platform). Used by the dedup
// stage's CheckAcrossSources (BUG-20 fix) to detect when the same upstream
// entity has already been extracted from a different source — a cross-source
// conflict that should be held for human review.
func (s *Store) ListIntelRecordsByExternalKey(ctx context.Context, externalKey string) ([]gen.IntelRecord, error) {
	rows, err := s.queries.ListIntelRecordsByExternalKey(ctx,

		externalKey,
	)
	if err != nil {
		return nil, fmt.Errorf("stores: list intel records by external key: %w", err)
	}

	return rows, nil
}

// ListIntelRecordsByStatus returns a page of intel records filtered by
// entity_type and status, newest extraction first. The ID is stamped
// into the query params regardless of any value the caller set on
// arg.
func (s *Store) ListIntelRecordsByStatus(ctx context.Context, arg gen.ListIntelRecordsByStatusParams) ([]gen.IntelRecord, error) {
	rows, err := s.queries.ListIntelRecordsByStatus(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list intel records by status: %w", err)
	}

	return rows, nil
}

// ListIntelRecordsByStatusAll returns a page of intel records filtered by
// status only (across all entity types), newest extraction first. Used by
// the review-queue handler when no entity_type filter is supplied
// (BUG-001 fix). The ID is stamped into the query params regardless
// of any value the caller set on arg.
func (s *Store) ListIntelRecordsByStatusAll(ctx context.Context, arg gen.ListIntelRecordsByStatusAllParams) ([]gen.IntelRecord, error) {
	rows, err := s.queries.ListIntelRecordsByStatusAll(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list intel records by status (all types): %w", err)
	}

	return rows, nil
}

// CountIntelRecordsByStatus returns the total number of intel records for
// the given entity_type+status — the matching total for
// ListIntelRecordsByStatus so moderation list pagination can be computed.
func (s *Store) CountIntelRecordsByStatus(ctx context.Context, arg gen.CountIntelRecordsByStatusParams) (int64, error) {
	n, err := s.queries.CountIntelRecordsByStatus(ctx, arg)
	if err != nil {
		return 0, fmt.Errorf("stores: count intel records by status: %w", err)
	}

	return n, nil
}

// CountIntelRecordsByStatusAll returns the total number of intel records
// for the given status across all entity types — the matching total for
// ListIntelRecordsByStatusAll.
func (s *Store) CountIntelRecordsByStatusAll(ctx context.Context, status string) (int64, error) {
	n, err := s.queries.CountIntelRecordsByStatusAll(ctx, status)
	if err != nil {
		return 0, fmt.Errorf("stores: count intel records by status (all types): %w", err)
	}

	return n, nil
}

// UpdateIntelRecordStatus sets the status of an intel record and stamps
// last_verified_at to now(). The ID is stamped into the query params
// regardless of any value the caller set on arg.
func (s *Store) UpdateIntelRecordStatus(ctx context.Context, arg gen.UpdateIntelRecordStatusParams) error {
	if err := s.queries.UpdateIntelRecordStatus(ctx, arg); err != nil {
		return fmt.Errorf("stores: update intel record status: %w", err)
	}

	return nil
}

// TransitionIntelRecordStatus atomically moves a record from `from` to `to`
// — the UPDATE only applies while the record is still in `from`, so a
// racing transition returns false instead of silently winning. Callers map
// false to a 409 invalid_record_state.
func (s *Store) TransitionIntelRecordStatus(ctx context.Context, id pgtype.UUID, from, to string) (bool, error) {
	affected, err := s.queries.TransitionIntelRecordStatus(ctx, gen.TransitionIntelRecordStatusParams{
		ID:       id,
		Status:   to,
		Status_2: from,
	})
	if err != nil {
		return false, fmt.Errorf("stores: transition intel record status: %w", err)
	}

	return affected > 0, nil
}

// UpdateIntelRecordConfidence replaces the machine diagnostic confidence
// envelope without touching canonical extraction values or freshness. Pipeline
// routing uses it to annotate an existing System One assessment (for example
// with a cross-source conflict marker); it must never be used to rewrite the
// extraction itself.
func (s *Store) UpdateIntelRecordConfidence(ctx context.Context, arg gen.UpdateIntelRecordConfidenceParams) error {
	if err := s.queries.UpdateIntelRecordConfidence(ctx, arg); err != nil {
		return fmt.Errorf("stores: update intel record confidence: %w", err)
	}

	return nil
}

// UpdateIntelRecordFreshness sets the freshness score of an intel record and
// automatically transitions the status to 'stale' when the score drops to
// 40 or below. The ID is stamped into the query params regardless of
// any value the caller set on arg.
func (s *Store) UpdateIntelRecordFreshness(ctx context.Context, arg gen.UpdateIntelRecordFreshnessParams) error {
	if err := s.queries.UpdateIntelRecordFreshness(ctx, arg); err != nil {
		return fmt.Errorf("stores: update intel record freshness: %w", err)
	}

	return nil
}

// UpdateIntelRecordPromoted records the promoted projection row id for an
// intel record and flips its status to 'published'. Used by the promoter
// (Task 19). The ID is stamped into the query params regardless of any
// value the caller set on arg.
func (s *Store) UpdateIntelRecordPromoted(ctx context.Context, arg gen.UpdateIntelRecordPromotedParams) error {
	if err := s.queries.UpdateIntelRecordPromoted(ctx, arg); err != nil {
		return fmt.Errorf("stores: update intel record promoted: %w", err)
	}

	return nil
}

// PublishIntelRecord performs the bounded terminal publication transition.
// False means the row is missing or already in a terminal non-publishable
// moderation state (rejected/off_topic); callers treat that as a lifecycle
// warning rather than retrying automation over a human terminal decision.
func (s *Store) PublishIntelRecord(ctx context.Context, id pgtype.UUID) (bool, error) {
	affected, err := s.queries.PublishIntelRecord(ctx, id)
	if err != nil {
		return false, fmt.Errorf("stores: publish intel record: %w", err)
	}

	return affected > 0, nil
}

// TransitionIntelRecordPromoted atomically records the promoted projection
// row id and flips the record to published only while it remains in the
// expected prior state. Promoters use the false result as a rollback signal
// so a racing human/ingestion transition is never overwritten.
func (s *Store) TransitionIntelRecordPromoted(ctx context.Context, id, promotedRecordID pgtype.UUID, from string) (bool, error) {
	affected, err := s.queries.TransitionIntelRecordPromoted(ctx, gen.TransitionIntelRecordPromotedParams{
		ID:               id,
		PromotedRecordID: promotedRecordID,
		Status:           from,
	})
	if err != nil {
		return false, fmt.Errorf("stores: transition intel record promoted: %w", err)
	}

	return affected > 0, nil
}

// PurgeRejectedIntelRecords permanently deletes records that have sat in
// status='rejected' for longer than retentionDays — the write side of the
// intel:prune_rejected_records sweep (intel.rejected_retention_days).
// Returns the deleted row count.
func (s *Store) PurgeRejectedIntelRecords(ctx context.Context, retentionDays int32) (int64, error) {
	n, err := s.queries.PurgeRejectedIntelRecords(ctx, retentionDays)
	if err != nil {
		return 0, fmt.Errorf("stores: purge rejected intel records: %w", err)
	}

	return n, nil
}

// UpdateIntelRecordExtracted replaces the extracted payload of an intel
// record and stamps last_verified_at to now(). Used by the review-edit
// endpoint so reviewer edits persist on records that have no domain
// projection row yet (INTEL-009 fix).
func (s *Store) UpdateIntelRecordExtracted(ctx context.Context, arg gen.UpdateIntelRecordExtractedParams) error {
	if err := s.queries.UpdateIntelRecordExtracted(ctx, arg); err != nil {
		return fmt.Errorf("stores: update intel record extracted: %w", err)
	}

	return nil
}

// UpdateIntelRecordEnrichedExtraction replaces the extracted payload with
// the composition-enriched version without advancing pipeline_generation —
// enrichment is additive machine data over the same extraction snapshot, so
// pipeline edges carrying the extraction-time generation stay valid.
func (s *Store) UpdateIntelRecordEnrichedExtraction(ctx context.Context, arg gen.UpdateIntelRecordEnrichedExtractionParams) error {
	if err := s.queries.UpdateIntelRecordEnrichedExtraction(ctx, arg); err != nil {
		return fmt.Errorf("stores: update intel record enriched extraction: %w", err)
	}

	return nil
}

// UpdateIntelRecordRecrawl refreshes one existing record from a same-key
// re-crawl. The SQL itself preserves extracted_at for an unchanged payload.
func (s *Store) UpdateIntelRecordRecrawl(ctx context.Context, arg gen.UpdateIntelRecordRecrawlParams) error {
	if err := s.queries.UpdateIntelRecordRecrawl(ctx, arg); err != nil {
		return fmt.Errorf("stores: update intel record recrawl: %w", err)
	}

	return nil
}

// UpsertIntelPipelineOutbox inserts or refreshes one durable pipeline-edge
// intent. It is safe to call inside the caller's state-transition transaction.
func (s *Store) UpsertIntelPipelineOutbox(ctx context.Context, arg gen.UpsertIntelPipelineOutboxParams) error {
	if err := s.queries.UpsertIntelPipelineOutbox(ctx, arg); err != nil {
		return fmt.Errorf("stores: upsert intel pipeline outbox: %w", err)
	}

	return nil
}

// ListDueIntelPipelineOutbox returns due pipeline-edge intents for the relay.
func (s *Store) ListDueIntelPipelineOutbox(ctx context.Context, limit int32) ([]gen.IntelPipelineOutbox, error) {
	rows, err := s.queries.ListDueIntelPipelineOutbox(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("stores: list due intel pipeline outbox: %w", err)
	}

	return rows, nil
}

// DeleteIntelPipelineOutbox removes the exact payload generation that was
// successfully dispatched. If a producer refreshed the payload concurrently,
// the delete affects no row and the newer generation remains for a later sweep.
func (s *Store) DeleteIntelPipelineOutbox(ctx context.Context, arg gen.DeleteIntelPipelineOutboxParams) error {
	if err := s.queries.DeleteIntelPipelineOutbox(ctx, arg); err != nil {
		return fmt.Errorf("stores: delete intel pipeline outbox: %w", err)
	}

	return nil
}

// MarkIntelPipelineOutboxRetry preserves a failed dispatch attempt for the
// next relay sweep and records diagnostic metadata.
func (s *Store) MarkIntelPipelineOutboxRetry(ctx context.Context, arg gen.MarkIntelPipelineOutboxRetryParams) error {
	if err := s.queries.MarkIntelPipelineOutboxRetry(ctx, arg); err != nil {
		return fmt.Errorf("stores: mark intel pipeline outbox retry: %w", err)
	}

	return nil
}

// UpsertIntelProjectionLink records that an intel record has been projected.
func (s *Store) UpsertIntelProjectionLink(ctx context.Context, arg gen.UpsertIntelProjectionLinkParams) error {
	if err := s.queries.UpsertIntelProjectionLink(ctx, arg); err != nil {
		return fmt.Errorf("stores: upsert intel projection link: %w", err)
	}

	return nil
}

// GetIntelProjectionLink loads the projection marker for one intel record.
func (s *Store) GetIntelProjectionLink(ctx context.Context, intelRecordID pgtype.UUID) (gen.IntelProjectionLink, error) {
	row, err := s.queries.GetIntelProjectionLink(ctx, intelRecordID)
	if err != nil {
		return gen.IntelProjectionLink{}, fmt.Errorf("stores: get intel projection link: %w", err)
	}

	return row, nil
}

// ListIntelRecordsFiltered returns a page of intel records filtered by
// status (required) plus optional entity_type and free-text search, ordered
// by a whitelisted CASE sort key (or extracted_at DESC by default). Used by
// the review queue and records list handlers.
func (s *Store) ListIntelRecordsFiltered(ctx context.Context, arg gen.ListIntelRecordsFilteredParams) ([]gen.IntelRecord, error) {
	rows, err := s.queries.ListIntelRecordsFiltered(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list intel records filtered: %w", err)
	}

	return rows, nil
}

// CountIntelRecordsFiltered returns the total number of intel records
// matching the same status/entity_type/search filters as
// ListIntelRecordsFiltered, so list pagination can be computed.
func (s *Store) CountIntelRecordsFiltered(ctx context.Context, arg gen.CountIntelRecordsFilteredParams) (int64, error) {
	n, err := s.queries.CountIntelRecordsFiltered(ctx, arg)
	if err != nil {
		return 0, fmt.Errorf("stores: count intel records filtered: %w", err)
	}

	return n, nil
}

// ListStaleIntelRecords returns up to limit published intel records whose
// freshness score has decayed to 40 or below, for re-verification by the
// freshness worker.
func (s *Store) ListStaleIntelRecords(ctx context.Context, limit int32) ([]gen.IntelRecord, error) {
	rows, err := s.queries.ListStaleIntelRecords(ctx,

		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("stores: list stale intel records: %w", err)
	}

	return rows, nil
}

// CountPromotedIntelRecordsBySource returns the number of intel_records for a
// source that have been promoted (promoted_record_id IS NOT NULL). The
// source-delete handler uses this to enforce the spec §650 invariant
// "promoted records preserved" — deleting a source with promoted records
// would CASCADE-wipe the promoted scholarships + their contents guides
// (BUG-004 fix).
func (s *Store) CountPromotedIntelRecordsBySource(ctx context.Context, sourceID pgtype.UUID) (int64, error) {
	count, err := s.queries.CountPromotedIntelRecordsBySource(ctx,

		sourceID,
	)
	if err != nil {
		return 0, fmt.Errorf("stores: count promoted intel records by source: %w", err)
	}

	return count, nil
}

// ---------------------------------------------------------------------------
// IntelReviewLog
// ---------------------------------------------------------------------------

// CreateIntelReviewLog appends an audit entry to the intel review log for a
// human-in-the-loop action (approve, reject, edit, override). The ID
// is stamped into the row regardless of any value the caller set on
// arg.
func (s *Store) CreateIntelReviewLog(ctx context.Context, arg gen.CreateIntelReviewLogParams) error {
	if err := s.queries.CreateIntelReviewLog(ctx, arg); err != nil {
		return fmt.Errorf("stores: create intel review log: %w", err)
	}

	return nil
}

// ListIntelReviewLog returns the review history for an intel record,
// newest action first.
func (s *Store) ListIntelReviewLog(ctx context.Context, intelRecordID pgtype.UUID) ([]gen.IntelReviewLog, error) {
	rows, err := s.queries.ListIntelReviewLog(ctx,

		intelRecordID,
	)
	if err != nil {
		return nil, fmt.Errorf("stores: list intel review log: %w", err)
	}

	return rows, nil
}

// ---------------------------------------------------------------------------
// Scholarships
// ---------------------------------------------------------------------------

// CreateScholarship inserts a promoted scholarship projection row and
// returns the persisted record. The ID is stamped into the row
// regardless of any value the caller set on arg.
func (s *Store) CreateScholarship(ctx context.Context, arg gen.CreateScholarshipParams) (gen.Scholarship, error) {
	row, err := s.queries.CreateScholarship(ctx, arg)
	if err != nil {
		return gen.Scholarship{}, fmt.Errorf("stores: create scholarship: %w", err)
	}

	return row, nil
}

// GetScholarship fetches a single scholarship by its primary key.
func (s *Store) GetScholarship(ctx context.Context, id pgtype.UUID) (gen.Scholarship, error) {
	row, err := s.queries.GetScholarship(ctx,

		id,
	)
	if err != nil {
		return gen.Scholarship{}, fmt.Errorf("stores: get scholarship: %w", err)
	}

	return row, nil
}

// GetScholarshipByIntelRecord fetches the scholarship projection row
// associated with a given intel record. Used by the promoter to check
// whether a record has already been promoted.
func (s *Store) GetScholarshipByIntelRecord(ctx context.Context, intelRecordID pgtype.UUID) (gen.Scholarship, error) {
	row, err := s.queries.GetScholarshipByIntelRecord(ctx,

		intelRecordID,
	)
	if err != nil {
		return gen.Scholarship{}, fmt.Errorf("stores: get scholarship by intel record: %w", err)
	}

	return row, nil
}

// GetScholarshipByGuide fetches the scholarship projection row for a given
// guide entry, if one has been promoted.
func (s *Store) GetScholarshipByGuide(ctx context.Context, guideID pgtype.UUID) (gen.Scholarship, error) {
	row, err := s.queries.GetScholarshipByGuide(ctx,

		guideID,
	)
	if err != nil {
		return gen.Scholarship{}, fmt.Errorf("stores: get scholarship by guide: %w", err)
	}

	return row, nil
}

// GetScholarshipBySourceURL fetches a scholarship by its canonical
// source_url. Used for dedup against existing promoted rows.
func (s *Store) GetScholarshipBySourceURL(ctx context.Context, sourceURL string) (gen.Scholarship, error) {
	row, err := s.queries.GetScholarshipBySourceURL(ctx,

		sourceURL,
	)
	if err != nil {
		return gen.Scholarship{}, fmt.Errorf("stores: get scholarship by source url: %w", err)
	}

	return row, nil
}

// UpdateScholarship overwrites the mutable fields of a scholarship
// projection row and stamps last_verified_at and updated_at to now(). The
// ID is stamped into the query params regardless of any value the
// caller set on arg.
func (s *Store) UpdateScholarship(ctx context.Context, arg gen.UpdateScholarshipParams) error {
	if err := s.queries.UpdateScholarship(ctx, arg); err != nil {
		return fmt.Errorf("stores: update scholarship: %w", err)
	}

	return nil
}

// UpdateScholarshipFreshness sets the freshness score of a scholarship
// projection row and stamps last_verified_at and updated_at to now(). The
// ID is stamped into the query params regardless of any value the
// caller set on arg.
func (s *Store) UpdateScholarshipFreshness(ctx context.Context, arg gen.UpdateScholarshipFreshnessParams) error {
	if err := s.queries.UpdateScholarshipFreshness(ctx, arg); err != nil {
		return fmt.Errorf("stores: update scholarship freshness: %w", err)
	}

	return nil
}

// UpdateScholarshipEditorialOverrides merges admin-edited fields into the
// scholarship's editorial_overrides JSONB and flips override_source to
// 'editorial' (or 'mixed' if the row was previously 'auto'-overridden). This
// is the persistence side of the "Approve with edits" / "Edit published"
// moderation action (spec §6). The ID is stamped into the query params.
func (s *Store) UpdateScholarshipEditorialOverrides(ctx context.Context, id pgtype.UUID, overrides []byte) error {
	if err := s.queries.UpdateScholarshipEditorialOverrides(ctx, gen.UpdateScholarshipEditorialOverridesParams{
		ID:                 id,
		EditorialOverrides: overrides,
	}); err != nil {
		return fmt.Errorf("stores: update scholarship editorial overrides: %w", err)
	}

	return nil
}

// ListScholarships returns a page of scholarships ordered by created_at
// descending. The ID is stamped into the query params regardless of
// any value the caller set on arg.
func (s *Store) ListScholarships(ctx context.Context, arg gen.ListScholarshipsParams) ([]gen.Scholarship, error) {
	rows, err := s.queries.ListScholarships(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list scholarships: %w", err)
	}

	return rows, nil
}

// ListScholarshipsKeyset returns a page of scholarships ordered by
// (created_at DESC, id DESC), resuming after the (cursorCreatedAt, cursorID)
// tuple for keyset pagination (spec §731-733, BUG-006 fix). When the cursor
// timestamp is invalid (first page), the keyset clause is skipped.
func (s *Store) ListScholarshipsKeyset(ctx context.Context, arg gen.ListScholarshipsKeysetParams) ([]gen.Scholarship, error) {
	rows, err := s.queries.ListScholarshipsKeyset(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list scholarships keyset: %w", err)
	}

	return rows, nil
}

// ListScholarshipsBySpaces returns scholarships whose country_space_id is in
// the given set, for the followed-countries radar feed (spec §739,
// BUG-008b fix — replaces the per-space N+1 loop).
func (s *Store) ListScholarshipsBySpaces(ctx context.Context, arg gen.ListScholarshipsBySpacesParams) ([]gen.Scholarship, error) {
	rows, err := s.queries.ListScholarshipsBySpaces(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list scholarships by spaces: %w", err)
	}

	return rows, nil
}

// SearchScholarships runs the multi-filter search against the scholarships
// projection. NULL filter values are treated as wildcards by the query. The
// ID is stamped into the query params regardless of any value the
// caller set on arg.
func (s *Store) SearchScholarships(ctx context.Context, arg gen.SearchScholarshipsParams) ([]gen.Scholarship, error) {
	rows, err := s.queries.SearchScholarships(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: search scholarships: %w", err)
	}

	return rows, nil
}

// ListScholarshipsBySpace returns a page of scholarships for a given
// country_space_id, newest first. The ID is stamped into the query
// params regardless of any value the caller set on arg.
func (s *Store) ListScholarshipsBySpace(ctx context.Context, arg gen.ListScholarshipsBySpaceParams) ([]gen.Scholarship, error) {
	rows, err := s.queries.ListScholarshipsBySpace(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list scholarships by space: %w", err)
	}

	return rows, nil
}

// ListScholarshipsByCountry returns a page of scholarships for a given
// country, newest first. The ID is stamped into the query params
// regardless of any value the caller set on arg.
func (s *Store) ListScholarshipsByCountry(ctx context.Context, arg gen.ListScholarshipsByCountryParams) ([]gen.Scholarship, error) {
	rows, err := s.queries.ListScholarshipsByCountry(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list scholarships by country: %w", err)
	}

	return rows, nil
}

// CountScholarshipsByCountry returns the per-country scholarship counts,
// used to populate the scholarship finder facet panel.
func (s *Store) CountScholarshipsByCountry(ctx context.Context) ([]gen.CountScholarshipsByCountryRow, error) {
	rows, err := s.queries.CountScholarshipsByCountry(ctx)
	if err != nil {
		return nil, fmt.Errorf("stores: count scholarships by country: %w", err)
	}

	return rows, nil
}

// CountIntelRadarByType returns per-domain promoted-item totals for the
// radar counts endpoint (GET /intel/radar/counts).
func (s *Store) CountIntelRadarByType(ctx context.Context, spaceID pgtype.UUID) ([]gen.CountIntelRadarByTypeRow, error) {
	rows, err := s.queries.CountIntelRadarByType(ctx, spaceID)
	if err != nil {
		return nil, fmt.Errorf("stores: count radar by type: %w", err)
	}

	return rows, nil
}

// CountIntelRadarByCountry returns per-country promoted-item totals across
// the geo-scopable domains for the radar counts endpoint.
func (s *Store) CountIntelRadarByCountry(ctx context.Context, spaceID pgtype.UUID) ([]gen.CountIntelRadarByCountryRow, error) {
	rows, err := s.queries.CountIntelRadarByCountry(ctx, spaceID)
	if err != nil {
		return nil, fmt.Errorf("stores: count radar by country: %w", err)
	}

	return rows, nil
}

// ---------------------------------------------------------------------------
// Contents (guide projection)
// ---------------------------------------------------------------------------

// CreateContent inserts a contents row and returns the persisted projection.
// Used by the promoter (Task 19) to create the guide entry that backs a
// promoted scholarship projection row. The ID is stamped into the row
// regardless of any value the caller set on arg.
func (s *Store) CreateContent(ctx context.Context, arg gen.CreateContentParams) (gen.CreateContentRow, error) {
	row, err := s.queries.CreateContent(ctx, arg)
	if err != nil {
		return gen.CreateContentRow{}, fmt.Errorf("stores: create content: %w", err)
	}

	return row, nil
}

// Queries exposes the store's query handle so callers that bypass
// content.Service can run the §14 media-field sync on the same
// connection — inside WithTx this is the transaction's querier.
func (s *Store) Queries() *gen.Queries {
	return s.queries
}

// GetContentByID fetches a single contents row by primary key. Used by the
// promoter (Task 3) to load an existing guide for update.
func (s *Store) GetContentByID(ctx context.Context, id pgtype.UUID) (gen.GetContentByIDRow, error) {
	row, err := s.queries.GetContentByID(ctx, id)
	if err != nil {
		return gen.GetContentByIDRow{}, fmt.Errorf("stores: get content by id: %w", err)
	}

	return row, nil
}

// GetContentByIntelRecord fetches a contents row by its linked intel record.
func (s *Store) GetContentByIntelRecord(ctx context.Context, intelRecordID pgtype.UUID) (gen.GetContentByIntelRecordRow, error) {
	row, err := s.queries.GetContentByIntelRecord(ctx, intelRecordID)
	if err != nil {
		return gen.GetContentByIntelRecordRow{}, fmt.Errorf("stores: get content by intel record: %w", err)
	}

	return row, nil
}

// GetContentBySlug fetches a single contents row by slug. Used by
// the promoter (Task 3) to check whether an existing non-deleted guide already
// occupies a candidate slug.
func (s *Store) GetContentBySlug(ctx context.Context, slug string) (gen.GetContentBySlugRow, error) {
	row, err := s.queries.GetContentBySlug(ctx, slug)
	if err != nil {
		return gen.GetContentBySlugRow{}, fmt.Errorf("stores: get content by slug: %w", err)
	}

	return row, nil
}

// ContentSlugExists reports whether any contents row uses the
// given slug, including soft-deleted rows, because the slug
// unique index is not partial.
func (s *Store) ContentSlugExists(ctx context.Context, slug string) (bool, error) {
	exists, err := s.queries.ContentSlugExists(ctx, slug)
	if err != nil {
		return false, fmt.Errorf("stores: check content slug exists: %w", err)
	}

	return exists, nil
}

// ScholarshipSlugExists reports whether any scholarships row uses the given
// slug. The slug unique index is total, so every row counts.
func (s *Store) ScholarshipSlugExists(ctx context.Context, slug string) (bool, error) {
	exists, err := s.queries.ScholarshipSlugExists(ctx, slug)
	if err != nil {
		return false, fmt.Errorf("stores: check scholarship slug exists: %w", err)
	}

	return exists, nil
}

// UpdateContent overwrites the mutable fields of a contents row and stamps
// updated_at to now(). Used by the promoter (Task 3) to sync guide content
// with a re-crawled scholarship extraction. The ID is stamped into the
// query params regardless of any value the caller set on arg.
func (s *Store) UpdateContent(ctx context.Context, arg gen.UpdateContentParams) (gen.UpdateContentRow, error) {
	row, err := s.queries.UpdateContent(ctx, arg)
	if err != nil {
		return gen.UpdateContentRow{}, fmt.Errorf("stores: update content: %w", err)
	}

	return row, nil
}

// ListSpaceFollowerIDs returns the ids of active users following an entity
// (entity_type='space'), newest first, capped at limit. Used by the intel
// discovery fan-out to resolve the notification recipient cohort for a
// promoted record's geo space.
func (s *Store) ListSpaceFollowerIDs(ctx context.Context, entityType string, entityID pgtype.UUID, limit int32) ([]pgtype.UUID, error) {
	ids, err := s.queries.ListSpaceFollowerIDs(ctx, gen.ListSpaceFollowerIDsParams{
		EntityType: entityType,
		EntityID:   entityID,
		PageLimit:  limit,
	})
	if err != nil {
		return nil, fmt.Errorf("stores: list space follower ids: %w", err)
	}

	return ids, nil
}

// ---------------------------------------------------------------------------
// IntelJobs (domain projection for the jobs domain)
// ---------------------------------------------------------------------------

// CreateIntelJob is an exported method.
func (s *Store) CreateIntelJob(ctx context.Context, arg gen.CreateIntelJobParams) (gen.IntelJob, error) {
	row, err := s.queries.CreateIntelJob(ctx, arg)
	if err != nil {
		return gen.IntelJob{}, fmt.Errorf("stores: create intel job: %w", err)
	}

	return row, nil
}

// GetIntelJob is an exported method.
func (s *Store) GetIntelJob(ctx context.Context, id pgtype.UUID) (gen.IntelJob, error) {
	row, err := s.queries.GetIntelJob(ctx, id)
	if err != nil {
		return gen.IntelJob{}, fmt.Errorf("stores: get intel job: %w", err)
	}

	return row, nil
}

// GetIntelJobByIntelRecord is an exported method.
func (s *Store) GetIntelJobByIntelRecord(ctx context.Context, intelRecordID pgtype.UUID) (gen.IntelJob, error) {
	row, err := s.queries.GetIntelJobByIntelRecord(ctx, intelRecordID)
	if err != nil {
		return gen.IntelJob{}, fmt.Errorf("stores: get intel job by intel record: %w", err)
	}

	return row, nil
}

// UpdateIntelJob is an exported method.
func (s *Store) UpdateIntelJob(ctx context.Context, arg gen.UpdateIntelJobParams) error {
	if err := s.queries.UpdateIntelJob(ctx, arg); err != nil {
		return fmt.Errorf("stores: update intel job: %w", err)
	}

	return nil
}

// ListIntelJobsKeyset is an exported method.
func (s *Store) ListIntelJobsKeyset(ctx context.Context, arg gen.ListIntelJobsKeysetParams) ([]gen.IntelJob, error) {
	rows, err := s.queries.ListIntelJobsKeyset(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list intel jobs keyset: %w", err)
	}

	return rows, nil
}

// ListIntelJobsBySpaces is an exported method.
func (s *Store) ListIntelJobsBySpaces(ctx context.Context, arg gen.ListIntelJobsBySpacesParams) ([]gen.IntelJob, error) {
	rows, err := s.queries.ListIntelJobsBySpaces(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list intel jobs by spaces: %w", err)
	}

	return rows, nil
}

// ---------------------------------------------------------------------------
// VisaRoutes (intelligence columns — domain projection for the visa domain)
// ---------------------------------------------------------------------------

// CreateVisaRouteIntel is an exported method.
func (s *Store) CreateVisaRouteIntel(ctx context.Context, arg gen.CreateVisaRouteIntelParams) (gen.VisaRoute, error) {
	row, err := s.queries.CreateVisaRouteIntel(ctx, arg)
	if err != nil {
		return gen.VisaRoute{}, fmt.Errorf("stores: create visa route intel: %w", err)
	}

	return row, nil
}

// GetVisaRouteByIntelRecord is an exported method.
func (s *Store) GetVisaRouteByIntelRecord(ctx context.Context, intelRecordID pgtype.UUID) (gen.VisaRoute, error) {
	row, err := s.queries.GetVisaRouteByIntelRecord(ctx, intelRecordID)
	if err != nil {
		return gen.VisaRoute{}, fmt.Errorf("stores: get visa route by intel record: %w", err)
	}

	return row, nil
}

// UpdateVisaRouteIntel is an exported method.
func (s *Store) UpdateVisaRouteIntel(ctx context.Context, arg gen.UpdateVisaRouteIntelParams) error {
	if err := s.queries.UpdateVisaRouteIntel(ctx, arg); err != nil {
		return fmt.Errorf("stores: update visa route intel: %w", err)
	}

	return nil
}

// ListVisaRoutesIntelKeyset is an exported method.
func (s *Store) ListVisaRoutesIntelKeyset(ctx context.Context, arg gen.ListVisaRoutesIntelKeysetParams) ([]gen.VisaRoute, error) {
	rows, err := s.queries.ListVisaRoutesIntelKeyset(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list visa routes intel keyset: %w", err)
	}

	return rows, nil
}

// ListVisaRoutesBySpaces returns intel visa routes whose destination space
// is in the given set, for the followed-countries radar feed.
func (s *Store) ListVisaRoutesBySpaces(ctx context.Context, arg gen.ListVisaRoutesBySpacesParams) ([]gen.VisaRoute, error) {
	rows, err := s.queries.ListVisaRoutesBySpaces(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list visa routes by spaces: %w", err)
	}

	return rows, nil
}

// GetIntelVisaRouteByID returns a single visa route row by its primary key
// (used by the radar item detail endpoint for non-scholarship types).
func (s *Store) GetIntelVisaRouteByID(ctx context.Context, id pgtype.UUID) (gen.VisaRoute, error) {
	row, err := s.queries.GetIntelVisaRouteByID(ctx, id)
	if err != nil {
		return gen.VisaRoute{}, fmt.Errorf("stores: get visa route by id: %w", err)
	}

	return row, nil
}

// ---------------------------------------------------------------------------
// HousingGuides (intelligence columns — domain projection for the housing domain)
// ---------------------------------------------------------------------------

// CreateHousingGuideIntel is an exported method.
func (s *Store) CreateHousingGuideIntel(ctx context.Context, arg gen.CreateHousingGuideIntelParams) (gen.HousingGuide, error) {
	row, err := s.queries.CreateHousingGuideIntel(ctx, arg)
	if err != nil {
		return gen.HousingGuide{}, fmt.Errorf("stores: create housing guide intel: %w", err)
	}

	return row, nil
}

// GetHousingGuideByIntelRecord is an exported method.
func (s *Store) GetHousingGuideByIntelRecord(ctx context.Context, intelRecordID pgtype.UUID) (gen.HousingGuide, error) {
	row, err := s.queries.GetHousingGuideByIntelRecord(ctx, intelRecordID)
	if err != nil {
		return gen.HousingGuide{}, fmt.Errorf("stores: get housing guide by intel record: %w", err)
	}

	return row, nil
}

// UpdateHousingGuideIntel is an exported method.
func (s *Store) UpdateHousingGuideIntel(ctx context.Context, arg gen.UpdateHousingGuideIntelParams) error {
	if err := s.queries.UpdateHousingGuideIntel(ctx, arg); err != nil {
		return fmt.Errorf("stores: update housing guide intel: %w", err)
	}

	return nil
}

// ListHousingGuidesIntelKeyset is an exported method.
func (s *Store) ListHousingGuidesIntelKeyset(ctx context.Context, arg gen.ListHousingGuidesIntelKeysetParams) ([]gen.HousingGuide, error) {
	rows, err := s.queries.ListHousingGuidesIntelKeyset(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list housing guides intel keyset: %w", err)
	}

	return rows, nil
}

// ListHousingGuidesBySpaces returns intel housing guides whose destination
// or city space is in the given set, for the followed-countries radar feed.
func (s *Store) ListHousingGuidesBySpaces(ctx context.Context, arg gen.ListHousingGuidesBySpacesParams) ([]gen.HousingGuide, error) {
	rows, err := s.queries.ListHousingGuidesBySpaces(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list housing guides by spaces: %w", err)
	}

	return rows, nil
}

// GetIntelHousingGuideByID returns a single housing guide row by its primary
// key (used by the radar item detail endpoint for non-scholarship types).
func (s *Store) GetIntelHousingGuideByID(ctx context.Context, id pgtype.UUID) (gen.HousingGuide, error) {
	row, err := s.queries.GetIntelHousingGuideByID(ctx, id)
	if err != nil {
		return gen.HousingGuide{}, fmt.Errorf("stores: get housing guide by id: %w", err)
	}

	return row, nil
}

// ---------------------------------------------------------------------------
// RemittanceRates (intelligence columns — domain projection for the remittance domain)
// ---------------------------------------------------------------------------

// CreateRemittanceRateIntel is an exported method.
func (s *Store) CreateRemittanceRateIntel(ctx context.Context, arg gen.CreateRemittanceRateIntelParams) (gen.RemittanceRate, error) {
	row, err := s.queries.CreateRemittanceRateIntel(ctx, arg)
	if err != nil {
		return gen.RemittanceRate{}, fmt.Errorf("stores: create remittance rate intel: %w", err)
	}

	return row, nil
}

// GetRemittanceRateByIntelRecord is an exported method.
func (s *Store) GetRemittanceRateByIntelRecord(ctx context.Context, intelRecordID pgtype.UUID) (gen.RemittanceRate, error) {
	row, err := s.queries.GetRemittanceRateByIntelRecord(ctx, intelRecordID)
	if err != nil {
		return gen.RemittanceRate{}, fmt.Errorf("stores: get remittance rate by intel record: %w", err)
	}

	return row, nil
}

// UpdateRemittanceRateIntel is an exported method.
func (s *Store) UpdateRemittanceRateIntel(ctx context.Context, arg gen.UpdateRemittanceRateIntelParams) error {
	if err := s.queries.UpdateRemittanceRateIntel(ctx, arg); err != nil {
		return fmt.Errorf("stores: update remittance rate intel: %w", err)
	}

	return nil
}

// ListRemittanceRatesIntelKeyset is an exported method.
func (s *Store) ListRemittanceRatesIntelKeyset(ctx context.Context, arg gen.ListRemittanceRatesIntelKeysetParams) ([]gen.RemittanceRate, error) {
	rows, err := s.queries.ListRemittanceRatesIntelKeyset(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list remittance rates intel keyset: %w", err)
	}

	return rows, nil
}

// GetIntelRemittanceRateByID returns a single remittance rate row by its
// primary key (used by the radar item detail endpoint for non-scholarship
// types).
func (s *Store) GetIntelRemittanceRateByID(ctx context.Context, id pgtype.UUID) (gen.RemittanceRate, error) {
	row, err := s.queries.GetIntelRemittanceRateByID(ctx, id)
	if err != nil {
		return gen.RemittanceRate{}, fmt.Errorf("stores: get remittance rate by id: %w", err)
	}

	return row, nil
}

// ---------------------------------------------------------------------------
// ComparisonItems (intelligence columns — domain projection for the cost_of_living domain)
// ---------------------------------------------------------------------------

// CreateComparisonItemIntel is an exported method.
func (s *Store) CreateComparisonItemIntel(ctx context.Context, arg gen.CreateComparisonItemIntelParams) (gen.ComparisonItem, error) {
	row, err := s.queries.CreateComparisonItemIntel(ctx, arg)
	if err != nil {
		return gen.ComparisonItem{}, fmt.Errorf("stores: create comparison item intel: %w", err)
	}

	return row, nil
}

// GetComparisonItemByIntelRecord is an exported method.
func (s *Store) GetComparisonItemByIntelRecord(ctx context.Context, intelRecordID pgtype.UUID) (gen.ComparisonItem, error) {
	row, err := s.queries.GetComparisonItemByIntelRecord(ctx, intelRecordID)
	if err != nil {
		return gen.ComparisonItem{}, fmt.Errorf("stores: get comparison item by intel record: %w", err)
	}

	return row, nil
}

// UpdateComparisonItemIntel is an exported method.
func (s *Store) UpdateComparisonItemIntel(ctx context.Context, arg gen.UpdateComparisonItemIntelParams) error {
	if err := s.queries.UpdateComparisonItemIntel(ctx, arg); err != nil {
		return fmt.Errorf("stores: update comparison item intel: %w", err)
	}

	return nil
}

// ListComparisonItemsIntelKeyset is an exported method.
func (s *Store) ListComparisonItemsIntelKeyset(ctx context.Context, arg gen.ListComparisonItemsIntelKeysetParams) ([]gen.ComparisonItem, error) {
	rows, err := s.queries.ListComparisonItemsIntelKeyset(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list comparison items intel keyset: %w", err)
	}

	return rows, nil
}

// ListComparisonItemsBySpaces returns intel comparison items whose geo
// space is in the given set, for the followed-countries radar feed.
func (s *Store) ListComparisonItemsBySpaces(ctx context.Context, arg gen.ListComparisonItemsBySpacesParams) ([]gen.ComparisonItem, error) {
	rows, err := s.queries.ListComparisonItemsBySpaces(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list comparison items by spaces: %w", err)
	}

	return rows, nil
}

// GetIntelComparisonItemByID returns a single comparison item row by its
// primary key (used by the radar item detail endpoint for non-scholarship
// types).
func (s *Store) GetIntelComparisonItemByID(ctx context.Context, id pgtype.UUID) (gen.ComparisonItem, error) {
	row, err := s.queries.GetIntelComparisonItemByID(ctx, id)
	if err != nil {
		return gen.ComparisonItem{}, fmt.Errorf("stores: get comparison item by id: %w", err)
	}

	return row, nil
}

// ---------------------------------------------------------------------------
// WikiPages (intelligence columns — domain projection for the wiki domain)
// ---------------------------------------------------------------------------

// CreateWikiPageIntel is an exported method.
func (s *Store) CreateWikiPageIntel(ctx context.Context, arg gen.CreateWikiPageIntelParams) (gen.WikiPage, error) {
	row, err := s.queries.CreateWikiPageIntel(ctx, arg)
	if err != nil {
		return gen.WikiPage{}, fmt.Errorf("stores: create wiki page intel: %w", err)
	}

	return row, nil
}

// GetWikiPageByIntelRecord is an exported method.
func (s *Store) GetWikiPageByIntelRecord(ctx context.Context, intelRecordID pgtype.UUID) (gen.WikiPage, error) {
	row, err := s.queries.GetWikiPageByIntelRecord(ctx, intelRecordID)
	if err != nil {
		return gen.WikiPage{}, fmt.Errorf("stores: get wiki page by intel record: %w", err)
	}

	return row, nil
}

// GetWikiPageByIntelRecordWithSpace loads a wiki page by intel record, joining
// its owning space so the public URL can be built as /wiki/{space}/{page}.
func (s *Store) GetWikiPageByIntelRecordWithSpace(ctx context.Context, intelRecordID pgtype.UUID) (gen.GetWikiPageByIntelRecordWithSpaceRow, error) {
	row, err := s.queries.GetWikiPageByIntelRecordWithSpace(ctx, intelRecordID)
	if err != nil {
		return gen.GetWikiPageByIntelRecordWithSpaceRow{}, fmt.Errorf("stores: get wiki page by intel record with space: %w", err)
	}

	return row, nil
}

// UpdateWikiPageIntel is an exported method.
func (s *Store) UpdateWikiPageIntel(ctx context.Context, arg gen.UpdateWikiPageIntelParams) error {
	if err := s.queries.UpdateWikiPageIntel(ctx, arg); err != nil {
		return fmt.Errorf("stores: update wiki page intel: %w", err)
	}

	return nil
}

// WikiPageSlugExists probes the (space_id, slug) unique index — the wiki
// promoter's suffix loop uses it before inserting a promoted page.
func (s *Store) WikiPageSlugExists(ctx context.Context, arg gen.WikiPageSlugExistsParams) (bool, error) {
	exists, err := s.queries.WikiPageSlugExists(ctx, arg)
	if err != nil {
		return false, fmt.Errorf("stores: wiki page slug exists: %w", err)
	}

	return exists, nil
}

// GetSpaceByID loads a space by id. The wiki promoter uses it to verify an
// extracted space_id points at a real space before stamping the NOT NULL
// wiki_pages.space_id column (§80 Intel ingestion → wiki_pages).
func (s *Store) GetSpaceByID(ctx context.Context, id pgtype.UUID) (gen.GetSpaceByIDRow, error) {
	row, err := s.queries.GetSpaceByID(ctx, id)
	if err != nil {
		return gen.GetSpaceByIDRow{}, fmt.Errorf("stores: get space by id: %w", err)
	}

	return row, nil
}

// GetSpaceBySlug loads a space by slug — the wiki promoter's space_slug /
// name-hint resolution path.
func (s *Store) GetSpaceBySlug(ctx context.Context, slug string) (gen.GetSpaceBySlugRow, error) {
	row, err := s.queries.GetSpaceBySlug(ctx, slug)
	if err != nil {
		return gen.GetSpaceBySlugRow{}, fmt.Errorf("stores: get space by slug: %w", err)
	}

	return row, nil
}

// GetSpaceTypeRef returns the space_type id + slug for a space — used to
// resolve which wiki_type_categories template a promoted page must match.
func (s *Store) GetSpaceTypeRef(ctx context.Context, spaceID pgtype.UUID) (gen.GetSpaceTypeRefRow, error) {
	row, err := s.queries.GetSpaceTypeRef(ctx, spaceID)
	if err != nil {
		return gen.GetSpaceTypeRefRow{}, fmt.Errorf("stores: get space type ref: %w", err)
	}

	return row, nil
}

// ResolveWikiTypeCategoryToken canonicalizes an extracted category token to
// the managed wiki_type_categories row for a wiki type (§80 Intel ingestion
// → wiki_pages).
func (s *Store) ResolveWikiTypeCategoryToken(ctx context.Context, arg gen.ResolveWikiTypeCategoryTokenParams) (gen.WikiTypeCategory, error) {
	row, err := s.queries.ResolveWikiTypeCategoryToken(ctx, arg)
	if err != nil {
		return gen.WikiTypeCategory{}, fmt.Errorf("stores: resolve wiki type category token: %w", err)
	}

	return row, nil
}

// ---------------------------------------------------------------------------
// LanguageTestRequirements (intelligence columns — domain projection for the language test domain)
// ---------------------------------------------------------------------------

// CreateLanguageTestRequirementIntel is an exported method.
func (s *Store) CreateLanguageTestRequirementIntel(ctx context.Context, arg gen.CreateLanguageTestRequirementIntelParams) (gen.LanguageTestRequirement, error) {
	row, err := s.queries.CreateLanguageTestRequirementIntel(ctx, arg)
	if err != nil {
		return gen.LanguageTestRequirement{}, fmt.Errorf("stores: create language test requirement intel: %w", err)
	}

	return row, nil
}

// GetLanguageTestRequirementByIntelRecord is an exported method.
func (s *Store) GetLanguageTestRequirementByIntelRecord(ctx context.Context, intelRecordID pgtype.UUID) (gen.LanguageTestRequirement, error) {
	row, err := s.queries.GetLanguageTestRequirementByIntelRecord(ctx, intelRecordID)
	if err != nil {
		return gen.LanguageTestRequirement{}, fmt.Errorf("stores: get language test requirement by intel record: %w", err)
	}

	return row, nil
}

// UpdateLanguageTestRequirementIntel is an exported method.
func (s *Store) UpdateLanguageTestRequirementIntel(ctx context.Context, arg gen.UpdateLanguageTestRequirementIntelParams) error {
	if err := s.queries.UpdateLanguageTestRequirementIntel(ctx, arg); err != nil {
		return fmt.Errorf("stores: update language test requirement intel: %w", err)
	}

	return nil
}

// GetLanguageTestByName resolves the language_tests(id) FK from a test name
// extracted as free text. language_tests is a global reference table, so
// the query filter does not use a platform ID.
func (s *Store) GetLanguageTestByName(ctx context.Context, name string) (gen.LanguageTest, error) {
	row, err := s.queries.GetLanguageTestByName(ctx, name)
	if err != nil {
		return gen.LanguageTest{}, fmt.Errorf("stores: get language test by name: %w", err)
	}

	return row, nil
}

// ---------------------------------------------------------------------------
// TaxObligationGuides (intelligence columns — domain projection for the tax domain)
// ---------------------------------------------------------------------------

// CreateTaxObligationGuideIntel is an exported method.
func (s *Store) CreateTaxObligationGuideIntel(ctx context.Context, arg gen.CreateTaxObligationGuideIntelParams) (gen.TaxObligationGuide, error) {
	row, err := s.queries.CreateTaxObligationGuideIntel(ctx, arg)
	if err != nil {
		return gen.TaxObligationGuide{}, fmt.Errorf("stores: create tax obligation guide intel: %w", err)
	}

	return row, nil
}

// GetTaxObligationGuideByIntelRecord is an exported method.
func (s *Store) GetTaxObligationGuideByIntelRecord(ctx context.Context, intelRecordID pgtype.UUID) (gen.TaxObligationGuide, error) {
	row, err := s.queries.GetTaxObligationGuideByIntelRecord(ctx, intelRecordID)
	if err != nil {
		return gen.TaxObligationGuide{}, fmt.Errorf("stores: get tax obligation guide by intel record: %w", err)
	}

	return row, nil
}

// UpdateTaxObligationGuideIntel is an exported method.
func (s *Store) UpdateTaxObligationGuideIntel(ctx context.Context, arg gen.UpdateTaxObligationGuideIntelParams) error {
	if err := s.queries.UpdateTaxObligationGuideIntel(ctx, arg); err != nil {
		return fmt.Errorf("stores: update tax obligation guide intel: %w", err)
	}

	return nil
}

// ---------------------------------------------------------------------------
// CommunityOrganisations (intelligence columns — domain projection for the community org domain)
// ---------------------------------------------------------------------------

// CreateCommunityOrganisationIntel is an exported method.
func (s *Store) CreateCommunityOrganisationIntel(ctx context.Context, arg gen.CreateCommunityOrganisationIntelParams) (gen.CommunityOrganisation, error) {
	row, err := s.queries.CreateCommunityOrganisationIntel(ctx, arg)
	if err != nil {
		return gen.CommunityOrganisation{}, fmt.Errorf("stores: create community organisation intel: %w", err)
	}

	return row, nil
}

// GetCommunityOrganisationByIntelRecord is an exported method.
func (s *Store) GetCommunityOrganisationByIntelRecord(ctx context.Context, intelRecordID pgtype.UUID) (gen.CommunityOrganisation, error) {
	row, err := s.queries.GetCommunityOrganisationByIntelRecord(ctx, intelRecordID)
	if err != nil {
		return gen.CommunityOrganisation{}, fmt.Errorf("stores: get community organisation by intel record: %w", err)
	}

	return row, nil
}

// UpdateCommunityOrganisationIntel is an exported method.
func (s *Store) UpdateCommunityOrganisationIntel(ctx context.Context, arg gen.UpdateCommunityOrganisationIntelParams) error {
	if err := s.queries.UpdateCommunityOrganisationIntel(ctx, arg); err != nil {
		return fmt.Errorf("stores: update community organisation intel: %w", err)
	}

	return nil
}

// ---------------------------------------------------------------------------
// CredentialPathways (intelligence columns — domain projection for the credential checker)
// ---------------------------------------------------------------------------

// CreateCredentialPathwayIntel creates a credential_pathways row from an intelligence extraction.
func (s *Store) CreateCredentialPathwayIntel(ctx context.Context, arg gen.CreateCredentialPathwayIntelParams) (gen.CredentialPathway, error) {
	row, err := s.queries.CreateCredentialPathwayIntel(ctx, arg)
	if err != nil {
		return gen.CredentialPathway{}, fmt.Errorf("stores: create credential pathway intel: %w", err)
	}

	return row, nil
}

// GetCredentialPathwayByIntelRecord returns the credential_pathways row linked to an intel record.
func (s *Store) GetCredentialPathwayByIntelRecord(ctx context.Context, intelRecordID pgtype.UUID) (gen.CredentialPathway, error) {
	row, err := s.queries.GetCredentialPathwayByIntelRecord(ctx, intelRecordID)
	if err != nil {
		return gen.CredentialPathway{}, fmt.Errorf("stores: get credential pathway by intel record: %w", err)
	}

	return row, nil
}

// UpdateCredentialPathwayIntel updates a credential_pathways projection row from a re-crawl.
func (s *Store) UpdateCredentialPathwayIntel(ctx context.Context, arg gen.UpdateCredentialPathwayIntelParams) error {
	if err := s.queries.UpdateCredentialPathwayIntel(ctx, arg); err != nil {
		return fmt.Errorf("stores: update credential pathway intel: %w", err)
	}

	return nil
}

// GetCredentialProfessionBySlug resolves a credential profession by slug.
func (s *Store) GetCredentialProfessionBySlug(ctx context.Context, slug string) (gen.CredentialProfession, error) {
	row, err := s.queries.GetCredentialProfessionBySlug(ctx, slug)
	if err != nil {
		return gen.CredentialProfession{}, fmt.Errorf("stores: get credential profession by slug: %w", err)
	}

	return row, nil
}

// GetCredentialProfessionByName resolves a credential profession by display name.
func (s *Store) GetCredentialProfessionByName(ctx context.Context, name string) (gen.CredentialProfession, error) {
	row, err := s.queries.GetCredentialProfessionByName(ctx, name)
	if err != nil {
		return gen.CredentialProfession{}, fmt.Errorf("stores: get credential profession by name: %w", err)
	}

	return row, nil
}

// ---------------------------------------------------------------------------
// Public Source Directory
// ---------------------------------------------------------------------------

// GetPublicSourceBySlugWithLinkedEntity loads an enabled source by slug,
// joining any linked space, organization, or user.
func (s *Store) GetPublicSourceBySlugWithLinkedEntity(ctx context.Context, slug string) (gen.GetIntelSourceBySlugWithLinkedEntityRow, error) {
	row, err := s.queries.GetIntelSourceBySlugWithLinkedEntity(ctx, slug)
	if err != nil && errors.Is(err, pgx.ErrNoRows) {
		if renamed, ok := slugredirect.Resolve(ctx, s.queries, "intel_source", slug); ok {
			row, err = s.queries.GetIntelSourceBySlugWithLinkedEntity(ctx, renamed)
		}
	}
	if err != nil {
		return gen.GetIntelSourceBySlugWithLinkedEntityRow{}, fmt.Errorf("stores: get public source by slug: %w", err)
	}

	return row, nil
}

// ListPublicSources returns a paginated list of public sources ordered by
// the requested sort mode. It returns the source rows and the total count.
func (s *Store) ListPublicSources(ctx context.Context, category, sourceKind, q, sort string, limit, offset int32) ([]gen.IntelSource, int64, error) {
	count, err := s.queries.CountPublicSources(ctx, gen.CountPublicSourcesParams{Column1: category, Column2: sourceKind, Column3: q})
	if err != nil {
		return nil, 0, fmt.Errorf("stores: count public sources: %w", err)
	}

	var rows []gen.IntelSource

	switch sort {
	case "recent":
		rows, err = s.queries.ListPublicSourcesRecent(ctx, gen.ListPublicSourcesRecentParams{
			Column1: category, Column2: sourceKind, Column3: q, Limit: limit,
			Offset: offset,
		})
	case "trending":
		rows, err = s.queries.ListPublicSourcesTrending(ctx, gen.ListPublicSourcesTrendingParams{
			Column1: category, Column2: sourceKind, Column3: q, Limit: limit,
			Offset: offset,
		})
	case "rising":
		rows, err = s.queries.ListPublicSourcesRising(ctx, gen.ListPublicSourcesRisingParams{
			Column1: category, Column2: sourceKind, Column3: q, Limit: limit,
			Offset: offset,
		})
	default:
		rows, err = s.queries.ListPublicSourcesPopular(ctx, gen.ListPublicSourcesPopularParams{
			Column1: category, Column2: sourceKind, Column3: q, Limit: limit,
			Offset: offset,
		})
	}

	if err != nil {
		return nil, 0, fmt.Errorf("stores: list public sources: %w", err)
	}

	return rows, count, nil
}

// ListIntelRecordsBySource returns published intel records for a source,
// optionally filtered by entity_type and sorted at the DB level. Valid sort
// values are: latest, popular, discussed, upvoted.
func (s *Store) ListIntelRecordsBySource(ctx context.Context, sourceID pgtype.UUID, entityType, sort string, limit, offset int32) ([]gen.IntelRecord, error) {
	rows, err := s.queries.ListIntelRecordsBySource(ctx, gen.ListIntelRecordsBySourceParams{
		SourceID: sourceID, Column2: entityType, Limit: limit,
		Offset: offset, Column5: sort,
	})
	if err != nil {
		return nil, fmt.Errorf("stores: list intel records by source: %w", err)
	}

	return rows, nil
}

// CountIntelRecordsBySource returns the total number of published intel
// records for a source, optionally filtered by entity_type. Used for accurate
// source item feed pagination.
func (s *Store) CountIntelRecordsBySource(ctx context.Context, sourceID pgtype.UUID, entityType string) (int64, error) {
	count, err := s.queries.CountIntelRecordsBySource(ctx, gen.CountIntelRecordsBySourceParams{
		SourceID: sourceID, Column2: entityType,
	})
	if err != nil {
		return 0, fmt.Errorf("stores: count intel records by source: %w", err)
	}

	return count, nil
}

// ListDistinctIntelRecordEntityTypesBySource returns the distinct entity
// types of a source's published records. Used to scope the detail page's
// entity-type filter pills to types that actually have items.
func (s *Store) ListDistinctIntelRecordEntityTypesBySource(ctx context.Context, sourceID pgtype.UUID) ([]string, error) {
	types, err := s.queries.ListDistinctIntelRecordEntityTypesBySource(ctx, sourceID)
	if err != nil {
		return nil, fmt.Errorf("stores: list distinct intel record entity types: %w", err)
	}

	return types, nil
}

// IncrementSourcePostCount bumps the post_count for a source.
func (s *Store) IncrementSourcePostCount(ctx context.Context, sourceID pgtype.UUID) error {
	if err := s.queries.IncrementSourcePostCount(ctx, sourceID); err != nil {
		return fmt.Errorf("stores: increment source post count: %w", err)
	}

	return nil
}

// DecrementSourcePostCount decrements the post_count for a source, never below 0.
func (s *Store) DecrementSourcePostCount(ctx context.Context, sourceID pgtype.UUID) error {
	if err := s.queries.DecrementSourcePostCount(ctx, sourceID); err != nil {
		return fmt.Errorf("stores: decrement source post count: %w", err)
	}

	return nil
}

// DomainSourceAttribution is a lightweight source snapshot used by domain
// responses (scholarship, job, remittance, etc.).
type DomainSourceAttribution struct {
	RecordID   string `json:"-"`
	SourceID   string `json:"id"`
	Name       string `json:"name"`
	Slug       string `json:"slug"`
	LogoUrl    string `json:"logo_url"`
	SourceUrl  string `json:"source_url"`
	TrustLevel int16  `json:"trust_level"`
}

// ListSourcesByRecordIDs returns source attribution for a batch of intel record IDs.
func (s *Store) ListSourcesByRecordIDs(ctx context.Context, recordIDs []pgtype.UUID) ([]DomainSourceAttribution, error) {
	rows, err := s.queries.ListSourcesByRecordIDs(ctx, recordIDs)
	if err != nil {
		return nil, fmt.Errorf("stores: list sources by record ids: %w", err)
	}

	result := make([]DomainSourceAttribution, 0, len(rows))
	for _, r := range rows {
		result = append(result, DomainSourceAttribution{
			RecordID:   r.RecordID.String(),
			SourceID:   r.SourceID.String(),
			Name:       r.Name,
			Slug:       maybeString(r.Slug),
			LogoUrl:    maybeString(r.LogoUrl),
			SourceUrl:  r.SourceUrl,
			TrustLevel: r.TrustLevel,
		})
	}

	return result, nil
}

// MapSourcesByRecordIDs returns a map from record ID to source attribution.
func (s *Store) MapSourcesByRecordIDs(ctx context.Context, recordIDs []pgtype.UUID) (map[string]DomainSourceAttribution, error) {
	rows, err := s.ListSourcesByRecordIDs(ctx, recordIDs)
	if err != nil {
		return nil, err
	}

	m := make(map[string]DomainSourceAttribution, len(rows))
	for _, r := range rows {
		m[r.RecordID] = r
	}

	return m, nil
}

func maybeString(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}

// ListSourceCollections returns platform collections ordered by slug.
func (s *Store) ListSourceCollections(ctx context.Context) ([]gen.SourceCollection, error) {
	rows, err := s.queries.ListSourceCollections(ctx)
	if err != nil {
		return nil, fmt.Errorf("stores: list source collections: %w", err)
	}

	return rows, nil
}

// ListSourceCollectionItems returns the sources in a manual collection, ordered
// by position. It returns the full intel_sources rows so the handler can reuse
// the public-source mapping.
func (s *Store) ListSourceCollectionItems(ctx context.Context, collectionID pgtype.UUID) ([]gen.IntelSource, error) {
	rows, err := s.queries.ListSourceCollectionItems(ctx,

		collectionID,
	)
	if err != nil {
		return nil, fmt.Errorf("stores: list source collection items: %w", err)
	}

	sources := make([]gen.IntelSource, 0, len(rows))
	for _, r := range rows {
		sources = append(sources, gen.IntelSource{
			ID:                  r.ID,
			Name:                r.Name,
			Domain:              r.Domain,
			SourceUrl:           r.SourceUrl,
			Category:            r.Category,
			SourceType:          r.SourceType,
			TrustLevel:          r.TrustLevel,
			CrawlMethod:         r.CrawlMethod,
			CrawlFrequency:      r.CrawlFrequency,
			CrawlFrequencyMins:  r.CrawlFrequencyMins,
			RobotsPolicy:        r.RobotsPolicy,
			SourceLicense:       r.SourceLicense,
			AttributionRequired: r.AttributionRequired,
			UsageRestriction:    r.UsageRestriction,
			ProviderConfig:      r.ProviderConfig,
			Enabled:             r.Enabled,
			LastCrawledAt:       r.LastCrawledAt,
			LastSuccessAt:       r.LastSuccessAt,
			LastErrorAt:         r.LastErrorAt,
			LastErrorMessage:    r.LastErrorMessage,
			LastChangedAt:       r.LastChangedAt,
			ConsecutiveFailures: r.ConsecutiveFailures,
			CreatedAt:           r.CreatedAt,
			UpdatedAt:           r.UpdatedAt,

			PersonaID:     r.PersonaID,
			Status:        r.Status,
			ProposedBy:    r.ProposedBy,
			ProposedAt:    r.ProposedAt,
			ApprovedBy:    r.ApprovedBy,
			ApprovedAt:    r.ApprovedAt,
			Slug:          r.Slug,
			Description:   r.Description,
			LogoUrl:       r.LogoUrl,
			FollowerCount: r.FollowerCount,
			PostCount:     r.PostCount,
			SourceKind:    r.SourceKind,
		})
	}

	return sources, nil
}

// ---------------------------------------------------------------------------
// University domain (spaces + university_intel_links + custom_field_values)
// ---------------------------------------------------------------------------

// GetUniversitySpaceBySlug returns the university space (education type,
// level='university') with the given slug. pgx.ErrNoRows propagates so the
// promoter can distinguish "create" from "adopt".
func (s *Store) GetUniversitySpaceBySlug(ctx context.Context, slug string) (gen.GetUniversitySpaceBySlugRow, error) {
	row, err := s.queries.GetUniversitySpaceBySlug(ctx, slug)
	if err != nil {
		return gen.GetUniversitySpaceBySlugRow{}, err
	}

	return row, nil
}

// GetUniversitySpaceByName returns university spaces whose name matches
// (case-insensitive) — the course promoter's university_name fallback.
func (s *Store) GetUniversitySpaceByName(ctx context.Context, name string) ([]gen.GetUniversitySpaceByNameRow, error) {
	rows, err := s.queries.GetUniversitySpaceByName(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("stores: university space by name: %w", err)
	}

	return rows, nil
}

// GetUniversityIntelLinkBySpace returns the intel link row for a university
// space.
func (s *Store) GetUniversityIntelLinkBySpace(ctx context.Context, spaceID pgtype.UUID) (gen.UniversityIntelLink, error) {
	row, err := s.queries.GetUniversityIntelLinkBySpace(ctx, spaceID)
	if err != nil {
		return gen.UniversityIntelLink{}, err
	}

	return row, nil
}

// GetUniversityIntelLinkByIntelRecord returns the intel link row created for
// a given intel record — the university promoter's getExisting probe.
func (s *Store) GetUniversityIntelLinkByIntelRecord(ctx context.Context, intelRecordID pgtype.UUID) (gen.UniversityIntelLink, error) {
	row, err := s.queries.GetUniversityIntelLinkByIntelRecord(ctx, intelRecordID)
	if err != nil {
		return gen.UniversityIntelLink{}, err
	}

	return row, nil
}

// UpsertUniversityIntelLink creates the space↔record link or repoints it at
// the newest promoted record, preserving editorial overrides.
func (s *Store) UpsertUniversityIntelLink(ctx context.Context, arg gen.UpsertUniversityIntelLinkParams) (gen.UniversityIntelLink, error) {
	row, err := s.queries.UpsertUniversityIntelLink(ctx, arg)
	if err != nil {
		return gen.UniversityIntelLink{}, fmt.Errorf("stores: upsert university intel link: %w", err)
	}

	return row, nil
}

// AddUniversityIntelOverrides merges field keys into a university link's
// editorial_overrides set — called when a human edits the field.
func (s *Store) AddUniversityIntelOverrides(ctx context.Context, arg gen.AddUniversityIntelOverridesParams) error {
	if err := s.queries.AddUniversityIntelOverrides(ctx, arg); err != nil {
		return fmt.Errorf("stores: add university intel overrides: %w", err)
	}

	return nil
}

// ---------------------------------------------------------------------------
// University course offerings (catalog + offerings)
// ---------------------------------------------------------------------------

// GetCourseOfferingByCourseUniversity returns the offering row for the
// (course_id, university_id) pair — the course promoter's dedupe probe.
// pgx.ErrNoRows propagates.
func (s *Store) GetCourseOfferingByCourseUniversity(ctx context.Context, arg gen.GetCourseOfferingByCourseUniversityParams) (gen.GetCourseOfferingByCourseUniversityRow, error) {
	row, err := s.queries.GetCourseOfferingByCourseUniversity(ctx, arg)
	if err != nil {
		return gen.GetCourseOfferingByCourseUniversityRow{}, err
	}

	return row, nil
}

// GetCourseCatalogBySlug returns the canonical catalog course by slug.
// pgx.ErrNoRows propagates.
func (s *Store) GetCourseCatalogBySlug(ctx context.Context, slug string) (gen.GetCourseCatalogBySlugRow, error) {
	row, err := s.queries.GetCourseCatalogBySlug(ctx, slug)
	if err != nil {
		return gen.GetCourseCatalogBySlugRow{}, err
	}

	return row, nil
}

// CreateCourseCatalogIntel inserts a minimal catalog row for a course the
// pipeline has not seen before and returns its id.
func (s *Store) CreateCourseCatalogIntel(ctx context.Context, arg gen.CreateCourseCatalogIntelParams) (pgtype.UUID, error) {
	id, err := s.queries.CreateCourseCatalogIntel(ctx, arg)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("stores: create course catalog intel: %w", err)
	}

	return id, nil
}

// CreateCourseOfferingIntel inserts a course offering promoted from an intel
// record and returns its id.
func (s *Store) CreateCourseOfferingIntel(ctx context.Context, arg gen.CreateCourseOfferingIntelParams) (pgtype.UUID, error) {
	id, err := s.queries.CreateCourseOfferingIntel(ctx, arg)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("stores: create course offering intel: %w", err)
	}

	return id, nil
}

// UpdateCourseOfferingIntel applies a re-crawl refresh to an offering row;
// the promoter pre-resolves editorial overrides into the params.
func (s *Store) UpdateCourseOfferingIntel(ctx context.Context, arg gen.UpdateCourseOfferingIntelParams) error {
	if err := s.queries.UpdateCourseOfferingIntel(ctx, arg); err != nil {
		return fmt.Errorf("stores: update course offering intel: %w", err)
	}

	return nil
}

// ---------------------------------------------------------------------------
// Spaces + custom fields passthroughs used by the university promoters
// ---------------------------------------------------------------------------

// GetSpaceTypeBySlug returns a space_types row by slug ("education" for
// universities).
func (s *Store) GetSpaceTypeBySlug(ctx context.Context, slug string) (gen.SpaceType, error) {
	row, err := s.queries.GetSpaceTypeBySlug(ctx, slug)
	if err != nil {
		return gen.SpaceType{}, err
	}

	return row, nil
}

// CreateSpace inserts a spaces row (university projection create path).
func (s *Store) CreateSpace(ctx context.Context, arg gen.CreateSpaceParams) (gen.CreateSpaceRow, error) {
	row, err := s.queries.CreateSpace(ctx, arg)
	if err != nil {
		return gen.CreateSpaceRow{}, fmt.Errorf("stores: create space: %w", err)
	}

	return row, nil
}

// UpdateSpace applies the space-column half of a university re-crawl update.
func (s *Store) UpdateSpace(ctx context.Context, arg gen.UpdateSpaceParams) (gen.UpdateSpaceRow, error) {
	row, err := s.queries.UpdateSpace(ctx, arg)
	if err != nil {
		return gen.UpdateSpaceRow{}, fmt.Errorf("stores: update space: %w", err)
	}

	return row, nil
}

// GetCustomFieldGroupBySlug resolves a custom_field_groups row by slug
// ("wiki_university_overview" for university CFVs — consolidated 001060).
func (s *Store) GetCustomFieldGroupBySlug(ctx context.Context, slug string) (gen.CustomFieldGroup, error) {
	row, err := s.queries.GetCustomFieldGroupBySlug(ctx, slug)
	if err != nil {
		return gen.CustomFieldGroup{}, err
	}

	return row, nil
}

// GetCustomFieldByGroupAndKey resolves a field definition inside a group —
// keys are only unique per group (§80).
func (s *Store) GetCustomFieldByGroupAndKey(ctx context.Context, arg gen.GetCustomFieldByGroupAndKeyParams) (gen.GetCustomFieldByGroupAndKeyRow, error) {
	row, err := s.queries.GetCustomFieldByGroupAndKey(ctx, arg)
	if err != nil {
		return gen.GetCustomFieldByGroupAndKeyRow{}, err
	}

	return row, nil
}

// ListCustomFieldValuesByEntity returns every stored field value on an
// entity — including fields hidden from the frontend — for the university
// promoter's re-crawl differ (the WithDefs variant filters show_in_frontend
// which would hide admin-only fields from the diff).
func (s *Store) ListCustomFieldValuesByEntity(ctx context.Context, arg gen.ListCustomFieldValuesByEntityParams) ([]gen.CustomFieldValue, error) {
	rows, err := s.queries.ListCustomFieldValuesByEntity(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list cfvs: %w", err)
	}

	return rows, nil
}

// UpsertCustomFieldValue creates or replaces one field value on an entity.
func (s *Store) UpsertCustomFieldValue(ctx context.Context, arg gen.UpsertCustomFieldValueParams) (gen.CustomFieldValue, error) {
	row, err := s.queries.UpsertCustomFieldValue(ctx, arg)
	if err != nil {
		return gen.CustomFieldValue{}, fmt.Errorf("stores: upsert cfv: %w", err)
	}

	return row, nil
}

// ListCourseOfferingsIntelKeyset pages promoted course offerings for the
// merged radar feed.
func (s *Store) ListCourseOfferingsIntelKeyset(ctx context.Context, arg gen.ListCourseOfferingsIntelKeysetParams) ([]gen.ListCourseOfferingsIntelKeysetRow, error) {
	rows, err := s.queries.ListCourseOfferingsIntelKeyset(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list course offerings keyset: %w", err)
	}

	return rows, nil
}

// ListCourseOfferingsIntelBySpaces pages promoted course offerings scoped
// to followed university spaces for the followed radar feed.
func (s *Store) ListCourseOfferingsIntelBySpaces(ctx context.Context, arg gen.ListCourseOfferingsIntelBySpacesParams) ([]gen.ListCourseOfferingsIntelBySpacesRow, error) {
	rows, err := s.queries.ListCourseOfferingsIntelBySpaces(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("stores: list course offerings by spaces: %w", err)
	}

	return rows, nil
}

// RemoveUniversityIntelOverrides releases field keys from a university
// space's editorial-overrides set.
func (s *Store) RemoveUniversityIntelOverrides(ctx context.Context, arg gen.RemoveUniversityIntelOverridesParams) error {
	if err := s.queries.RemoveUniversityIntelOverrides(ctx, arg); err != nil {
		return fmt.Errorf("stores: remove university overrides: %w", err)
	}

	return nil
}

// RemoveCourseOfferingIntelOverrides releases field keys from a course
// offering's editorial-overrides set.
func (s *Store) RemoveCourseOfferingIntelOverrides(ctx context.Context, arg gen.RemoveCourseOfferingIntelOverridesParams) error {
	if err := s.queries.RemoveCourseOfferingIntelOverrides(ctx, arg); err != nil {
		return fmt.Errorf("stores: remove offering overrides: %w", err)
	}

	return nil
}

// GetCourseOfferingIntelByID loads one promoted offering for radar detail.
func (s *Store) GetCourseOfferingIntelByID(ctx context.Context, id pgtype.UUID) (gen.GetCourseOfferingIntelByIDRow, error) {
	row, err := s.queries.GetCourseOfferingIntelByID(ctx, id)
	if err != nil {
		return gen.GetCourseOfferingIntelByIDRow{}, fmt.Errorf("stores: get course offering: %w", err)
	}

	return row, nil
}

// ListCustomFieldsByGroup returns all field definitions in a group — the
// university promoter resolves its field set in one query per promote.
func (s *Store) ListCustomFieldsByGroup(ctx context.Context, groupID pgtype.UUID) ([]gen.ListCustomFieldsByGroupRow, error) {
	rows, err := s.queries.ListCustomFieldsByGroup(ctx, groupID)
	if err != nil {
		return nil, fmt.Errorf("stores: list fields by group: %w", err)
	}

	return rows, nil
}
