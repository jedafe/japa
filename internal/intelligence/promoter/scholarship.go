package promoter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/reviewerctx"
	"github.com/jedafe/japa/internal/intelligence/services"
	slugpkg "github.com/jedafe/japa/internal/slug"
)

// Store is the persistence surface the ScholarshipPromoter needs.
// *stores.Store satisfies this interface; tests substitute a mock.
// // WithTx runs a callback inside a transaction. The callback receives a
// TxStore — a narrower interface that only exposes the write methods needed
// inside the transaction. This ensures createPath and updatePath perform
// their multi-table writes atomically (BUG-01/02 fix, §6.2 transaction
// boundary).
type Store interface {
	PersonaResolver
	GetIntelRecord(ctx context.Context, id pgtype.UUID) (gen.IntelRecord, error)
	GetIntelSource(ctx context.Context, id pgtype.UUID) (gen.IntelSource, error)
	GetScholarshipByIntelRecord(ctx context.Context, intelRecordID pgtype.UUID) (gen.Scholarship, error)
	CreateScholarship(ctx context.Context, arg gen.CreateScholarshipParams) (gen.Scholarship, error)
	UpdateScholarship(ctx context.Context, arg gen.UpdateScholarshipParams) error
	TransitionIntelRecordStatus(ctx context.Context, id pgtype.UUID, from, to string) (bool, error)
	TransitionIntelRecordPromoted(ctx context.Context, id, promotedRecordID pgtype.UUID, from string) (bool, error)
	CreateIntelReviewLog(ctx context.Context, arg gen.CreateIntelReviewLogParams) error
	ListIntelReviewLog(ctx context.Context, intelRecordID pgtype.UUID) ([]gen.IntelReviewLog, error)
	// GetCountrySpace resolves the country-level geo space (§05) id for an
	// ISO-3 country code, so the promoter can stamp scholarships.country_space_id.
	// Returns (pgtype.UUID{}, nil) when no country space exists yet; the
	// promoter treats that as a nullable country_space_id (spec §455). BUG-005 fix.
	GetCountrySpace(ctx context.Context, countryCode string) (pgtype.UUID, error)
	// Content operations for creating and updating the guide entry.
	CreateContent(ctx context.Context, arg gen.CreateContentParams) (gen.CreateContentRow, error)
	GetContentByID(ctx context.Context, id pgtype.UUID) (gen.GetContentByIDRow, error)
	GetContentBySlug(ctx context.Context, slug string) (gen.GetContentBySlugRow, error)
	ContentSlugExists(ctx context.Context, slug string) (bool, error)
	UpdateContent(ctx context.Context, arg gen.UpdateContentParams) (gen.UpdateContentRow, error)
	WithTx(ctx context.Context, fn func(TxStore) error) error
}

// TxStore is the subset of Store needed inside a transaction. It exposes
// only the write methods that createPath and updatePath call, so the
// transactional store can be a narrower type. *stores.Store satisfies this
// interface (via WithTx's callback), and the test mock satisfies it
// directly.
type TxStore interface {
	GetIntelRecordForUpdate(ctx context.Context, id pgtype.UUID) (gen.IntelRecord, error)
	CreateScholarship(ctx context.Context, arg gen.CreateScholarshipParams) (gen.Scholarship, error)
	ScholarshipSlugExists(ctx context.Context, slug string) (bool, error)
	TransitionIntelRecordStatus(ctx context.Context, id pgtype.UUID, from, to string) (bool, error)
	TransitionIntelRecordPromoted(ctx context.Context, id, promotedRecordID pgtype.UUID, from string) (bool, error)
	UpdateScholarship(ctx context.Context, arg gen.UpdateScholarshipParams) error
	CreateContent(ctx context.Context, arg gen.CreateContentParams) (gen.CreateContentRow, error)
	GetContentByID(ctx context.Context, id pgtype.UUID) (gen.GetContentByIDRow, error)
	GetContentBySlug(ctx context.Context, slug string) (gen.GetContentBySlugRow, error)
	ContentSlugExists(ctx context.Context, slug string) (bool, error)
	UpdateContent(ctx context.Context, arg gen.UpdateContentParams) (gen.UpdateContentRow, error)
	CreateIntelReviewLog(ctx context.Context, arg gen.CreateIntelReviewLogParams) error
}

// Default freshness score for a freshly promoted / re-verified row. The
// freshness worker (Task 21) decays this over time; the promoter resets it to
// full whenever a re-crawl confirms or updates the projection.
const freshScore int32 = 100

// ScholarshipPromoter promotes scholarship intel_records into the
// scholarships projection table. High-confidence, trusted records also create
// a published contents guide entry and link it through scholarships.guide_id.
// Lower-confidence records are created with guide_id NULL and routed to review.
// // It implements the editorial-override-respect invariant: on the update path,
// any field present in scholarships.editorial_overrides is left untouched so a
// human edit always wins over a re-crawl.
type ScholarshipPromoter struct {
	store                Store
	authorID             pgtype.UUID // system/automation user credited as the guide author
	aiModel              *string     // AI model used for extraction; set by WithAIModel
	autoThreshold        float64     // intel.extraction_confidence_auto, set by WithConfidenceThresholds
	reviewThreshold      float64     // intel.extraction_confidence_review, set by WithConfidenceThresholds
	thresholdsConfigured bool        // true once WithConfidenceThresholds has been applied
	now                  func() time.Time
	guideMinWords        int
	composer             *GuideComposer // nil = deterministic stub bodies only
}

// ScholarshipPromoterOption configures a ScholarshipPromoter.
type ScholarshipPromoterOption func(*ScholarshipPromoter)

// WithClock overrides the clock used for publish timestamps (tests).
func WithClock(fn func() time.Time) ScholarshipPromoterOption {
	return func(p *ScholarshipPromoter) { p.now = fn }
}

// WithAIModel sets the AI model name stamped on created content rows (ADR-088).
func WithAIModel(model string) ScholarshipPromoterOption {
	return func(p *ScholarshipPromoter) { p.aiModel = &model }
}

// WithConfidenceThresholds sets the auto-publish and review thresholds read
// from system_settings. The server wires these from
// intel.extraction_confidence_auto and intel.extraction_confidence_review.
// Callers that do not apply this option cannot promote records.
func WithConfidenceThresholds(auto, review float64) ScholarshipPromoterOption {
	return func(p *ScholarshipPromoter) {
		p.autoThreshold = auto
		p.reviewThreshold = review
		p.thresholdsConfigured = true
	}
}

// WithGuideMinWords sets the §43 guide substance gate (word count) used to
// derive seo_indexable on created and refreshed rows — the server wires it
// from seo.sitemap.guide_min_words. Unset falls back to the spec default,
// matching the service-layer derivation's fallback chain.
func WithGuideMinWords(n int) ScholarshipPromoterOption {
	return func(p *ScholarshipPromoter) { p.guideMinWords = n }
}

// WithComposer wires the guide composition engine. When set, promotion
// replaces the deterministic stub body with one comprehensive agent-written
// guide per composing promotion, and supplementary structured fields the
// composition turn evidences merge fill-empty-only into the extraction
// before params build. Nil keeps pure-stub behavior (tests, minimal wiring).
func WithComposer(c *GuideComposer) ScholarshipPromoterOption {
	return func(p *ScholarshipPromoter) { p.composer = c }
}

// NewScholarshipPromoter creates a promoter backed by the given store. The
// authorID identifies the system author used for review-log actor stamps on
// the update path.
func NewScholarshipPromoter(store Store, authorID pgtype.UUID, opts ...ScholarshipPromoterOption) *ScholarshipPromoter {
	p := &ScholarshipPromoter{
		store:    store,
		authorID: authorID,
		// Thresholds and the AI model are intentionally not defaulted here.
		// AGENTS.md Rule 3 prohibits hard-coding config values; the server
		// must supply them via WithConfidenceThresholds / WithAIModel.
		now: time.Now,
	}
	for _, opt := range opts {
		opt(p)
	}

	return p
}

func (p *ScholarshipPromoter) seoGuideMinWords() int {
	if p.guideMinWords > 0 {
		return p.guideMinWords
	}
	return content.DefaultGuideMinWords()
}

// Entity returns the entity_type this promoter handles.
func (p *ScholarshipPromoter) Entity() string { return "scholarship" }

// ErrNotScholarship is returned when Promote is called on an intel record whose
// entity_type is not "scholarship".
var ErrNotScholarship = errors.New("promoter: intel record is not a scholarship")

// ErrThresholdsNotConfigured is returned when Promote is called on a promoter
// that was not configured with confidence thresholds.
var ErrThresholdsNotConfigured = errors.New("promoter: confidence thresholds not configured")

// Promote maps the intel record identified by recordID to a scholarships
// projection row, creating it or updating it in place while respecting
// editorial overrides. High-confidence, trusted records create a published
// contents guide row immediately; lower-confidence records are routed to
// review with a NULL guide_id.
func (p *ScholarshipPromoter) Promote(ctx context.Context, recordID uuid.UUID) (PromoteResult, error) {
	pgID := uuidToPg(recordID)

	record, err := p.store.GetIntelRecord(ctx, pgID)
	if err != nil {
		return PromoteResult{}, fmt.Errorf("promoter: load intel record: %w", err)
	}

	if err := ensurePromotableIntelRecord(record); err != nil {
		return PromoteResult{}, err
	}

	if record.EntityType != p.Entity() {
		return PromoteResult{}, ErrNotScholarship
	}

	if !p.thresholdsConfigured {
		return PromoteResult{}, ErrThresholdsNotConfigured
	}

	ext, err := parseExtraction(record.Extracted)
	if err != nil {
		return PromoteResult{}, fmt.Errorf("promoter: parse extracted: %w", err)
	}

	source, err := p.store.GetIntelSource(ctx, record.SourceID)
	if err != nil {
		return PromoteResult{}, fmt.Errorf("promoter: load intel source: %w", err)
	}

	// Does a projection row already exist for this intel record? A not-found
	// error means we take the create path; any other error propagates.
	existing, err := p.store.GetScholarshipByIntelRecord(ctx, pgID)
	if err != nil {
		if !isNotFound(err) {
			return PromoteResult{}, fmt.Errorf("promoter: load existing scholarship: %w", err)
		}
	}

	var result PromoteResult
	if isNotFound(err) {
		result, err = p.createPath(ctx, record, source, ext)
	} else {
		result, err = p.updatePath(ctx, record, source, existing, ext)
	}

	return result, err
}

// createPath inserts the scholarships projection row. High-confidence,
// trusted records also create a published contents guide and link it through
// scholarships.guide_id. Lower-confidence records are created in review
// status with guide_id NULL and the intel record is routed to review_required.
func (p *ScholarshipPromoter) createPath(ctx context.Context, record gen.IntelRecord, source gen.IntelSource, ext extractor.Extraction) (PromoteResult, error) {
	// Resolve the destination country's geo space (§05) so the space-scoped
	// radar feed (ListScholarshipsBySpace) can match this scholarship. The
	// lookup is best-effort: when no country space exists for the extracted
	// ISO-3 code, country_space_id stays NULL and the radar falls back to the
	// ?country= filter. BUG-005 fix (spec §455).
	countryCode := firstCountry(ext, "country")

	var countrySpaceID pgtype.UUID

	if countryCode != "" {
		if id, err := p.store.GetCountrySpace(ctx, countryCode); err == nil && id.Valid {
			countrySpaceID = id
		}
	}

	reviewerID, hasReviewer := reviewerctx.ReviewerFromContext(ctx)

	reviewLogs, err := p.store.ListIntelReviewLog(ctx, record.ID)
	if err != nil {
		return PromoteResult{}, fmt.Errorf("promoter: load review edit history: %w", err)
	}

	reviewEditOverrides := editorialOverridesFromReviewEdits(reviewLogs)
	if len(reviewEditOverrides) > 0 && string(reviewEditOverrides) != `{}` {
		ext, err = extractionWithEditorialOverrides(ext, reviewEditOverrides)
		if err != nil {
			return PromoteResult{}, fmt.Errorf("promoter: apply review edit overrides: %w", err)
		}
	}

	// Composition runs before the transaction: minute-scale agent work must
	// never hold a database transaction open. New projections always compose
	// — the reader-facing body is born comprehensive rather than born a stub
	// awaiting enrichment. On failure the composed body is empty and every
	// downstream body falls back to the deterministic stub unchanged.
	composed, ext, composeErr := p.composeBodyAndEnrich(ctx, source, ext)
	if composeErr != nil {
		return PromoteResult{}, fmt.Errorf("promoter: composition capacity: %w", composeErr)
	}

	composedBody := composed.Body

	// status='approved' is itself proof of the human boundary crossing. The
	// reviewer id normally rides the promote payload so HITL provenance can be
	// stamped, but a legacy/operator requeue without it must still publish —
	// never reinterpret the approved row as a machine candidate and pull it
	// back into review.
	humanApproved := hasReviewer || record.Status == statusApproved
	// published/stale are post-projection editorial states even when a legacy
	// row is awaiting projection-link repair. A missing domain row must be
	// recreated as published; low machine confidence must not pull terminal
	// editorial state back into review.
	editoriallyPublished := record.Status == statusPublished || record.Status == statusStale

	autoPublish := p.shouldAutoPublish(record, source, false)
	if p.composer != nil && composed.Body == "" {
		autoPublish = false
	}
	now := p.now()

	var result PromoteResult

	err = p.store.WithTx(ctx, func(tx TxStore) error {
		var guideID pgtype.UUID

		verificationStatus := "needs_review"
		overrideSource := overrideSourceIngestion
		intelStatus := "review_required"

		if autoPublish || humanApproved || editoriallyPublished {
			g, err := p.createScholarshipGuide(ctx, tx, record, source, ext, composed, hasReviewer, reviewerID, countrySpaceID, now)
			if err != nil {
				return err
			}

			guideID = g

			verificationStatus = ActionVerified
			overrideSource = overrideSourceIngestion

			if humanApproved || editoriallyPublished {
				overrideSource = overrideSourceEditorial
			}

			intelStatus = statusPublished
		} else {
			// Every projection carries an editorial wrapper — even an
			// unpublished one. Review-required rows get a draft stub built
			// from the extraction so a human or AI editor can enrich it in
			// Studio and publish, instead of starting from a blank page.
			// The draft fails every public-visibility gate (status !=
			// 'published'), so finder/detail/sitemap behavior is unchanged.
			g, err := p.createScholarshipGuideStub(ctx, tx, record, source, ext, composed, countrySpaceID, now)
			if err != nil {
				return err
			}

			guideID = g
		}

		scholarshipParams := buildCreateParams(record, source, guideID, ext, verificationStatus, overrideSource)
		scholarshipParams.CountrySpaceID = countrySpaceID
		scholarshipParams.EditorialOverrides = reviewEditOverrides

		slug, err := p.ensureUniqueScholarshipSlug(ctx, tx, scholarshipSlugBase(record, source, ext))
		if err != nil {
			return fmt.Errorf("promoter: ensure unique scholarship slug on create: %w", err)
		}

		scholarshipParams.Slug = slug

		scholarship, err := tx.CreateScholarship(ctx, scholarshipParams)
		if err != nil {
			return fmt.Errorf("promoter: create scholarship: %w", err)
		}

		if intelStatus == statusPublished {
			if err := transitionIntelRecordPromotedForPromotion(ctx, tx, record, scholarship.ID); err != nil {
				return fmt.Errorf("promoter: mark intel record promoted: %w", err)
			}

			result = PromoteResult{
				DomainID:  pgToUUID(scholarship.ID),
				ContentID: pgToUUID(guideID),
				Action:    ActionCreated,
			}
		} else {
			if err := transitionIntelRecordForPromotion(ctx, tx, record, "review_required"); err != nil {
				return fmt.Errorf("promoter: mark intel record review required: %w", err)
			}

			result = PromoteResult{
				DomainID:  pgToUUID(scholarship.ID),
				ContentID: uuid.Nil,
				Action:    ActionCreated,
			}
		}

		return nil
	})

	// Prose-path write-back ordering (see GuideContentPromoter): the marker
	// must not persist before the projection commits — a lost projection
	// would otherwise strand the row on the deterministic body forever.
	if err == nil && composedBody != "" {
		record = p.writeBackEnriched(ctx, record, ext)
	}

	return result, err
}

// createScholarshipGuide creates the published contents guide for a
// scholarship inside the promotion transaction and returns the content row
// ID to link through scholarships.guide_id.
func (p *ScholarshipPromoter) createScholarshipGuide(ctx context.Context, tx TxStore, record gen.IntelRecord, source gen.IntelSource, ext extractor.Extraction, composed ComposeResult, hasReviewer bool, reviewerID, countrySpaceID pgtype.UUID, now time.Time) (pgtype.UUID, error) {
	title := stringField(ext, fieldTitle)
	if title == "" {
		title = source.Name
	}

	bodyText := bodyForGuide(composed.Body, ext)

	slug := content.Slugify(title)
	if slug == "" || slug == "untitled" {
		slug = content.Slugify(source.Name)
	}

	slug, err := p.ensureUniqueSlug(ctx, tx, slug, pgtype.UUID{})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("promoter: ensure unique slug on create: %w", err)
	}

	hash := content.ComputeContentHash(bodyText)

	canonicalURL := source.SourceUrl
	if u := stringPtrField(ext, "source_url"); u != nil && *u != "" {
		canonicalURL = *u
	}

	contentParams := gen.CreateContentParams{
		AuthorID:     resolveAuthorID(ctx, p.store, source, p.authorID),
		ContentType:  defaultComposeContentType,
		Title:        title,
		Slug:         slug,
		Body:         bodyText,
		BodyHtml:     content.RenderBodyHTML(bodyText),
		FieldValues:  scholarshipFieldValues(ext),
		ContentHash:  &hash,
		GeoSpaceID:   countrySpaceID,
		CanonicalUrl: &canonicalURL,
		Status:       statusPublished,
		Visibility:   "public",
		// §43 derivation, not a hardcoded true: machine rows obey the same
		// substance gate as editorial ones — thin extractions stay out of the
		// index, substantial guides index. Born published+public, so the gate
		// reduces to the word count.
		SeoIndexable:    content.ProseSeoIndexable(statusPublished, "public", bodyText, p.seoGuideMinWords()),
		ReadTimeMinutes: content.ComputeReadTime(bodyText),
		GuideCategory:   ptr("scholarship"),
		PublishAt:       pgtype.Timestamptz{Time: now, Valid: true},
		PublishedAt:     pgtype.Timestamptz{Time: now, Valid: true},
		AiGenerated:     true,
		AiModel:         p.aiModel,
		AiGeneratedAt:   pgtype.Timestamptz{Time: now, Valid: true},
		IntelSourceID:   source.ID,
		IntelRecordID:   record.ID,
	}
	applyComposePresentationCreate(&contentParams, composed)

	if hasReviewer {
		contentParams.HitlReviewedBy = reviewerID
		contentParams.HitlReviewedAt = pgtype.Timestamptz{Time: now, Valid: true}
	}

	contentRow, err := tx.CreateContent(ctx, contentParams)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("promoter: create guide content: %w", err)
	}

	if err := syncCreateMediaRefs(ctx, tx, contentRow); err != nil {
		return pgtype.UUID{}, fmt.Errorf("promoter: sync media fields: %w", err)
	}

	return contentRow.ID, nil
}

// createScholarshipGuideStub creates the draft contents wrapper for a
// review-required scholarship. The body carries the machine extraction as
// raw material — the editor's job is enrichment, not transcription. Born
// draft + non-indexable; publishing happens through the review-approval
// flow or directly in Studio.
func (p *ScholarshipPromoter) createScholarshipGuideStub(ctx context.Context, tx TxStore, record gen.IntelRecord, source gen.IntelSource, ext extractor.Extraction, composed ComposeResult, countrySpaceID pgtype.UUID, now time.Time) (pgtype.UUID, error) {
	title := stringField(ext, fieldTitle)
	if title == "" {
		title = source.Name
	}

	bodyText := bodyForGuide(composed.Body, ext)

	slug := content.Slugify(title)
	if slug == "" || slug == "untitled" {
		slug = content.Slugify(source.Name)
	}

	slug, err := p.ensureUniqueSlug(ctx, tx, slug, pgtype.UUID{})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("promoter: ensure unique slug on stub create: %w", err)
	}

	hash := content.ComputeContentHash(bodyText)

	canonicalURL := source.SourceUrl
	if u := stringPtrField(ext, "source_url"); u != nil && *u != "" {
		canonicalURL = *u
	}

	contentParams := gen.CreateContentParams{
		AuthorID:        resolveAuthorID(ctx, p.store, source, p.authorID),
		ContentType:     defaultComposeContentType,
		Title:           title,
		Slug:            slug,
		Body:            bodyText,
		BodyHtml:        content.RenderBodyHTML(bodyText),
		FieldValues:     scholarshipFieldValues(ext),
		ContentHash:     &hash,
		GeoSpaceID:      countrySpaceID,
		CanonicalUrl:    &canonicalURL,
		Status:          "draft",
		Visibility:      "public",
		SeoIndexable:    false,
		ReadTimeMinutes: content.ComputeReadTime(bodyText),
		GuideCategory:   ptr("scholarship"),
		AiGenerated:     true,
		AiModel:         p.aiModel,
		AiGeneratedAt:   pgtype.Timestamptz{Time: now, Valid: true},
		IntelSourceID:   source.ID,
		IntelRecordID:   record.ID,
	}

	applyComposePresentationCreate(&contentParams, composed)

	contentRow, err := tx.CreateContent(ctx, contentParams)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("promoter: create stub guide content: %w", err)
	}

	if err := syncCreateMediaRefs(ctx, tx, contentRow); err != nil {
		return pgtype.UUID{}, fmt.Errorf("promoter: sync media fields on stub: %w", err)
	}

	return contentRow.ID, nil
}

// updatePath applies the new extraction to the existing scholarship row,
// skipping any field present in editorial_overrides, and records an
// auto_update review-log entry when fields actually change. It also syncs the
// linked contents row (if any) with the new extraction, preserving editorial
// edits. When a human reviewer approves a review-required record, it creates
// the contents guide and publishes the scholarship in one transaction.
func (p *ScholarshipPromoter) updatePath(ctx context.Context, record gen.IntelRecord, source gen.IntelSource, existing gen.Scholarship, ext extractor.Extraction) (PromoteResult, error) {
	// editorial_overrides is the durable human-correction contract, not merely
	// a skip-list: a value-bearing override is the authoritative field value,
	// while marker-only entries (for example guide-authored true markers) pin
	// the existing projection column. Materializing those semantics into the
	// extraction here lets the ordinary update/body machinery correct stale
	// projection columns after a review edit instead of preserving whatever
	// value happened to be present before the override was written.
	effectiveExt, err := extractionWithEditorialOverrides(ext, existing.EditorialOverrides)
	if err != nil {
		return PromoteResult{}, fmt.Errorf("promoter: parse editorial overrides: %w", err)
	}

	// The skip-list has already been applied to effectiveExt, so downstream
	// helpers must not skip the materialized override values a second time.
	effectiveOverrides := map[string]struct{}{}

	params, changed := buildUpdateParams(existing, effectiveExt, effectiveOverrides)
	params.ConfidenceOverall = record.ConfidenceOverall
	params.FreshnessScore = freshScore
	reviewerID, hasReviewer := reviewerctx.ReviewerFromContext(ctx)
	// Approval publishes the wrapper: before the stub invariant the signal
	// was a missing guide_id; now every projection carries a linked draft
	// stub, so the review state lives in verification_status instead. The
	// approved lifecycle status is authoritative even when a legacy payload
	// lacks the reviewer id used for HITL metadata.
	approving := (hasReviewer || record.Status == statusApproved) && existing.VerificationStatus != ActionVerified
	now := p.now()

	if approving {
		params.VerificationStatus = ActionVerified
		params.OverrideSource = overrideSourceForApproval(existing)

		changed = append(changed, "verification_status", "override_source")
	}

	// The guide row loads before the freshness shortcut because its body
	// state is itself a composition trigger: a row still carrying the exact
	// deterministic stub has never been composed (rows predating the
	// composer, plus rows whose composition failed and fell back), and a
	// no-change re-crawl is exactly the cheap moment to fix that.
	var contentRow gen.GetContentByIDRow
	if existing.GuideID.Valid {
		contentRow, err = p.store.GetContentByID(ctx, existing.GuideID)
		if err != nil {
			return PromoteResult{}, fmt.Errorf("promoter: load existing guide content: %w", err)
		}
	}

	// Composition triggers on the update path — always before the
	// transaction, never inside it:
	//   - approval: the publication moment — readers are about to see this
	//   - extraction fields changed: the body must reflect the new state
	//   - the body still equals the deterministic stub: never composed
	//   - the extraction lacks the composition marker: this extraction
	//     snapshot never passed through composition (legacy rows composed
	//     before the write-back contract, or enrichment that failed to
	//     persist) — one recompose heals them, and the marker then skips
	//     every unchanged re-crawl forever after
	// Editor-locked rows never compose — the lock is the human-ownership
	// marker and machine regeneration would overwrite human work.
	composed := ComposeResult{}
	composedBody := ""
	if p.composer != nil && existing.GuideID.Valid && !contentRow.IsLocked {
		stubOfCurrentState := buildScholarshipBody(bodyExtractionFrom(existing, effectiveExt, effectiveOverrides))
		stillStub := contentRow.Body == stubOfCurrentState
		if approving || len(changed) > 0 || stillStub || !hasCompositionMarker(effectiveExt) {
			var (
				enriched      extractor.Extraction
				composeErr    error
				composeResult ComposeResult
			)

			composeResult, enriched, composeErr = p.composeBodyAndEnrich(ctx, source, effectiveExt)
			composed = composeResult
			composedBody = composeResult.Body
			if composeErr != nil {
				return PromoteResult{}, fmt.Errorf("promoter: composition capacity: %w", composeErr)
			}
			if composedBody != "" {
				// Supplement fields are part of the machine projection, so
				// the update params must be rebuilt over the enriched
				// extraction — a fill-empty-only merge can surface new
				// columns (deadline, application_url) the first pass missed.
				effectiveExt = enriched
				params, changed = buildUpdateParams(existing, effectiveExt, effectiveOverrides)
				params.ConfidenceOverall = record.ConfidenceOverall
				params.FreshnessScore = freshScore
				if approving {
					params.VerificationStatus = ActionVerified
					params.OverrideSource = overrideSourceForApproval(existing)
					changed = append(changed, "verification_status", "override_source")
				}
			}
		}
	}

	if !approving && len(changed) == 0 && composedBody == "" {
		return p.bumpFreshness(ctx, existing, params)
	}

	reviewLogParams, err := p.buildAutoUpdateReviewLog(record, existing, params, changed, approving)
	if err != nil {
		return PromoteResult{}, err
	}

	var result PromoteResult

	err = p.store.WithTx(ctx, func(tx TxStore) error {
		var txErr error

		result, txErr = p.applyUpdateTx(ctx, tx, record, source, existing, effectiveExt, effectiveOverrides, &params, reviewLogParams, contentRow, composed, changed, approving, reviewerID, now)

		return txErr
	})

	if err == nil && composedBody != "" {
		record = p.writeBackEnriched(ctx, record, effectiveExt)
	}

	return result, err
}

// applyUpdateTx runs the scholarship-update transaction body: guide
// creation on first approval, guide-content sync, the scholarship update,
// intel-record promotion marking, and the auto_update review log. It returns
// the PromoteResult to assign on success.
//
//nolint:gocyclo // promotion transaction coordinates projection, contents prose, review, and approval branches explicitly.
func (p *ScholarshipPromoter) applyUpdateTx(ctx context.Context, tx TxStore, record gen.IntelRecord, source gen.IntelSource, existing gen.Scholarship, ext extractor.Extraction, overrides map[string]struct{}, params *gen.UpdateScholarshipParams, reviewLogParams *gen.CreateIntelReviewLogParams, contentRow gen.GetContentByIDRow, composed ComposeResult, changed []string, approving bool, reviewerID pgtype.UUID, now time.Time) (PromoteResult, error) {
	// Lock the intel row before touching the scholarship projection. This
	// keeps lock ordering consistent with review edits (intel → scholarship)
	// and, just as importantly, verifies that ingestion/review editing did not
	// advance the extraction snapshot while this promoter was building its
	// update params. Without the generation check a blocked stale writer could
	// commit after the edit and erase the editorial-overrides mirror.
	lockedRecord, err := tx.GetIntelRecordForUpdate(ctx, record.ID)
	if err != nil {
		return PromoteResult{}, fmt.Errorf("promoter: lock intel record for scholarship update: %w", err)
	}

	if lockedRecord.Status != record.Status || lockedRecord.PipelineGeneration != record.PipelineGeneration {
		return PromoteResult{}, fmt.Errorf("%w: intel record advanced during scholarship update", errIntelPromoteStateChanged)
	}

	if approving {
		if err := p.createGuideOnApprove(ctx, tx, source, existing, ext, overrides, params, composed, reviewerID, now); err != nil {
			return PromoteResult{}, err
		}
	}

	// If a published guide exists and source-derived title/body changed,
	// update the contents row while preserving any editorial overrides.
	// Skipped on approval: publishGuideStubOnApprove has already refreshed
	// the body and stamped publication state — and the pre-loaded contentRow
	// still carries the draft status the sync would revert.
	if existing.GuideID.Valid && !approving {
		if err := p.syncGuideContent(ctx, tx, contentRow, existing, ext, overrides, *params, composed, changed); err != nil {
			return PromoteResult{}, err
		}
	}

	if err := tx.UpdateScholarship(ctx, *params); err != nil {
		return PromoteResult{}, fmt.Errorf("promoter: update scholarship: %w", err)
	}

	if approving {
		if err := transitionIntelRecordPromotedForPromotion(ctx, tx, record, existing.ID); err != nil {
			return PromoteResult{}, fmt.Errorf("promoter: mark intel record promoted on approve: %w", err)
		}
	}

	if reviewLogParams != nil {
		if err := tx.CreateIntelReviewLog(ctx, *reviewLogParams); err != nil {
			return PromoteResult{}, fmt.Errorf("promoter: write auto_update review log: %w", err)
		}
	}

	action := ActionUpdated
	if !approving && len(changed) == 0 {
		action = ActionVerified
	}

	return PromoteResult{
		DomainID:      pgToUUID(existing.ID),
		ContentID:     pgToUUID(params.GuideID),
		Action:        action,
		ChangedFields: changed,
	}, nil
}

// publishGuideStubOnApprove transitions the linked draft stub to a
// published guide: refreshed extraction body, publication timestamps, the
// §43 substance derivation, and the reviewer HITL stamps. The stub's slug is
// retained — it was never public, but stability is free.
func (p *ScholarshipPromoter) publishGuideStubOnApprove(ctx context.Context, tx TxStore, _ gen.IntelSource, existing gen.Scholarship, ext extractor.Extraction, bodyText string, composed ComposeResult, params *gen.UpdateScholarshipParams, reviewerID pgtype.UUID, now time.Time) error {
	contentRow, err := tx.GetContentByID(ctx, existing.GuideID)
	if err != nil {
		return fmt.Errorf("promoter: load stub guide on approve: %w", err)
	}

	// With the composer wired, an absent composed body means composition
	// failed. Never replace the reviewer-visible draft with a freshly
	// rebuilt thin substitution body in that case; keep the existing draft
	// text as the human-owned starting point. Legacy composer-disabled
	// deployments retain the deterministic refresh behavior.
	if p.composer != nil && composed.Body == "" {
		bodyText = contentRow.Body
	}

	hash := content.ComputeContentHash(bodyText)
	status := statusPublished
	visibility := "public"
	seoIndexable := content.ProseSeoIndexable(statusPublished, "public", bodyText, p.seoGuideMinWords())
	publishTs := pgtype.Timestamptz{Time: now, Valid: true}

	updateParams := buildContentUpdateParams(contentRow, params.Title, contentRow.Slug, bodyText, hash, p.seoGuideMinWords())
	updateParams.Status = status
	updateParams.Visibility = visibility
	updateParams.SeoIndexable = &seoIndexable
	updateParams.PublishAt = publishTs
	updateParams.PublishedAt = publishTs
	updateParams.HitlReviewedBy = reviewerID
	updateParams.HitlReviewedAt = publishTs
	updateParams.FieldValues = scholarshipFieldValues(ext)
	applyComposePresentationUpdate(&updateParams, contentRow, composed)

	if _, err := tx.UpdateContent(ctx, updateParams); err != nil {
		return fmt.Errorf("promoter: publish stub guide on approve: %w", err)
	}

	params.GuideID = existing.GuideID

	return nil
}

// bumpFreshness re-stamps the scholarship row at full freshness when a
// re-crawl produced no field-level changes — the auto_update review log is
// skipped, only last_verified_at + freshness_score move.
func (p *ScholarshipPromoter) bumpFreshness(ctx context.Context, existing gen.Scholarship, params gen.UpdateScholarshipParams) (PromoteResult, error) {
	if err := p.store.WithTx(ctx, func(tx TxStore) error {
		return tx.UpdateScholarship(ctx, params)
	}); err != nil {
		return PromoteResult{}, fmt.Errorf("promoter: bump scholarship freshness: %w", err)
	}

	return PromoteResult{
		DomainID:  pgToUUID(existing.ID),
		ContentID: pgToUUID(existing.GuideID),
		Action:    ActionVerified,
	}, nil
}

// buildAutoUpdateReviewLog builds the review-log params for a non-approving
// re-crawl that produced field changes; it returns nil when no log is needed.
func (p *ScholarshipPromoter) buildAutoUpdateReviewLog(record gen.IntelRecord, existing gen.Scholarship, params gen.UpdateScholarshipParams, changed []string, approving bool) (*gen.CreateIntelReviewLogParams, error) {
	if approving || len(changed) == 0 {
		return nil, nil
	}

	changesJSON, err := marshalFieldChanges(existing, params, changed)
	if err != nil {
		return nil, fmt.Errorf("promoter: marshal field changes: %w", err)
	}

	note := noteAutoRecrawl

	return &gen.CreateIntelReviewLogParams{
		IntelRecordID: record.ID,
		ActorUserID:   p.authorID,
		Action:        "auto_update",
		FieldChanges:  changesJSON,
		Note:          &note,
	}, nil
}

// createGuideOnApprove creates the published guide contents row on first
// reviewer approval and stamps params.GuideID to the new row.
func (p *ScholarshipPromoter) createGuideOnApprove(ctx context.Context, tx TxStore, source gen.IntelSource, existing gen.Scholarship, ext extractor.Extraction, overrides map[string]struct{}, params *gen.UpdateScholarshipParams, composed ComposeResult, reviewerID pgtype.UUID, now time.Time) error {
	mergedExt := bodyExtractionFrom(existing, ext, overrides)
	bodyText := bodyForGuide(composed.Body, mergedExt)

	// Stub invariant: approval publishes the linked draft wrapper in place —
	// same row the editor may already have enriched — rather than inserting
	// a parallel contents row. Legacy rows predating the invariant fall
	// through to the create path below.
	if existing.GuideID.Valid {
		return p.publishGuideStubOnApprove(ctx, tx, source, existing, ext, bodyText, composed, params, reviewerID, now)
	}

	slug := content.Slugify(params.Title)
	if slug == "" || slug == "untitled" {
		slug = content.Slugify(source.Name)
	}

	slug, err := p.ensureUniqueSlug(ctx, tx, slug, pgtype.UUID{})
	if err != nil {
		return fmt.Errorf("promoter: ensure unique slug on approve: %w", err)
	}

	hash := content.ComputeContentHash(bodyText)

	canonicalURL := source.SourceUrl
	if u := stringPtrField(ext, "source_url"); u != nil && *u != "" {
		canonicalURL = *u
	}

	contentParams := gen.CreateContentParams{
		AuthorID:     resolveAuthorID(ctx, p.store, source, p.authorID),
		ContentType:  defaultComposeContentType,
		Title:        params.Title,
		Slug:         slug,
		Body:         bodyText,
		BodyHtml:     content.RenderBodyHTML(bodyText),
		FieldValues:  scholarshipFieldValues(ext),
		ContentHash:  &hash,
		GeoSpaceID:   params.CountrySpaceID,
		CanonicalUrl: &canonicalURL,
		Status:       statusPublished,
		Visibility:   "public",
		// §43 derivation, not a hardcoded true: machine rows obey the same
		// substance gate as editorial ones — thin extractions stay out of the
		// index, substantial guides index. Born published+public, so the gate
		// reduces to the word count.
		SeoIndexable:    content.ProseSeoIndexable(statusPublished, "public", bodyText, p.seoGuideMinWords()),
		ReadTimeMinutes: content.ComputeReadTime(bodyText),
		GuideCategory:   ptr("scholarship"),
		PublishAt:       pgtype.Timestamptz{Time: now, Valid: true},
		PublishedAt:     pgtype.Timestamptz{Time: now, Valid: true},
		AiGenerated:     true,
		AiModel:         p.aiModel,
		AiGeneratedAt:   pgtype.Timestamptz{Time: now, Valid: true},
		HitlReviewedBy:  reviewerID,
		HitlReviewedAt:  pgtype.Timestamptz{Time: now, Valid: true},
	}

	applyComposePresentationCreate(&contentParams, composed)

	newContent, err := tx.CreateContent(ctx, contentParams)
	if err != nil {
		return fmt.Errorf("promoter: create guide content on approve: %w", err)
	}

	if err := syncCreateMediaRefs(ctx, tx, newContent); err != nil {
		return fmt.Errorf("promoter: sync media fields: %w", err)
	}

	params.GuideID = newContent.ID

	return nil
}

// syncGuideContent updates the published guide contents row when
// source-derived title/body changed, preserving editorial overrides.
func (p *ScholarshipPromoter) syncGuideContent(ctx context.Context, tx TxStore, contentRow gen.GetContentByIDRow, existing gen.Scholarship, ext extractor.Extraction, overrides map[string]struct{}, params gen.UpdateScholarshipParams, composed ComposeResult, changed []string) error {
	newTitle := contentRow.Title
	if sliceContains(changed, fieldTitle) && !isOverridden(overrides, fieldTitle) {
		newTitle = params.Title
	}

	mergedExt := bodyExtractionFrom(existing, ext, overrides)

	newBody := bodyForGuide(composed.Body, mergedExt)
	if p.composer != nil && composed.Body == "" {
		// Composition is the only machine license to rewrite prose once the
		// composer is enabled. A failed or unnecessary composition must never
		// degrade an existing composed/human body back to the deterministic
		// field list; retry state remains in the unmarked extraction.
		newBody = contentRow.Body
	}
	newHash := content.ComputeContentHash(newBody)

	newSlug, err := p.ensureUniqueSlug(ctx, tx, content.Slugify(newTitle), existing.GuideID)
	if err != nil {
		return fmt.Errorf("promoter: ensure unique slug on update: %w", err)
	}

	contentNeedsUpdate := newBody != contentRow.Body || newTitle != contentRow.Title || newSlug != contentRow.Slug
	updateParams := buildContentUpdateParams(contentRow, newTitle, newSlug, newBody, newHash, p.seoGuideMinWords())

	_, presentationChanged := applyComposePresentationUpdate(&updateParams, contentRow, composed)
	if !contentNeedsUpdate && len(presentationChanged) == 0 {
		return nil
	}

	updateParams.FieldValues = mergeFieldValuesPreserveEditorial(contentRow.FieldValues, scholarshipFieldValues(ext))
	updated, err := tx.UpdateContent(ctx, updateParams)
	if err != nil {
		return fmt.Errorf("promoter: update guide content: %w", err)
	}

	if err := syncUpdateMediaRefs(ctx, tx, updated); err != nil {
		return fmt.Errorf("promoter: sync media fields: %w", err)
	}

	return nil
}

// ---------------------------------------------------------------------------
// Extraction -> scholarship params
// ---------------------------------------------------------------------------

// buildCreateParams maps a validated extraction to a CreateScholarshipParams.
// The verificationStatus and overrideSource are set by the caller based on
// the publish gate (verified/ingestion for auto-publish, needs_review for
// review-required records).
func buildCreateParams(record gen.IntelRecord, source gen.IntelSource, guideID pgtype.UUID, ext extractor.Extraction, verificationStatus, overrideSource string) gen.CreateScholarshipParams {
	return gen.CreateScholarshipParams{
		IntelRecordID:               record.ID,
		GuideID:                     guideID,
		SourceUrl:                   source.SourceUrl,
		SourceType:                  source.SourceType,
		TrustLevel:                  source.TrustLevel,
		Title:                       stringField(ext, fieldTitle),
		Description:                 descriptionField(ext),
		Country:                     firstCountry(ext, "country"),
		CountrySpaceID:              pgtype.UUID{}, // caller resolves and overrides
		University:                  stringPtrField(ext, "university"),
		DegreeLevel:                 stringPtrField(ext, "degree_level"),
		FieldsOfStudy:               orEmptySlice(stringSliceField(ext, "fields_of_study")),
		EligibleCountries:           orEmptySlice(stringSliceField(ext, "eligible_countries")),
		Funding:                     orEmptyJSON(jsonbField(ext, "funding")),
		Deadline:                    dateField(ext, "deadline"),
		ApplicationUrl:              stringPtrField(ext, "application_url"),
		RequiredDocuments:           orEmptySlice(stringSliceField(ext, "required_documents")),
		MinimumGpa:                  numericField(ext, "minimum_gpa"),
		LanguageRequirements:        orEmptyJSON(jsonbField(ext, "language_requirements")),
		ConfidenceOverall:           record.ConfidenceOverall,
		ScholarshipType:             stringPtrField(ext, "scholarship_type"),
		StudyMode:                   stringPtrField(ext, "study_mode"),
		NumberOfAwards:              intPtrField(ext, "number_of_awards"),
		ApplicationFee:              stringPtrField(ext, "application_fee"),
		Renewable:                   boolField(ext, "renewable"),
		DurationYears:               numericField(ext, "duration_years"),
		StartDate:                   dateField(ext, "start_date"),
		OpenToInternationalStudents: boolField(ext, "open_to_international_students"),
		ContactEmail:                stringPtrField(ext, "contact_email"),
		// The scholarships CHECK constraint (migration 000429) only allows
		// verification_status IN ('verified','needs_review','conflict','stale')
		// and override_source IN ('ingestion','editorial','mixed'); the prior
		// 'auto' values violated the CHECK and rejected every insert.
		VerificationStatus: verificationStatus,
		FreshnessScore:     freshScore,
		OverrideSource:     overrideSource,
		EditorialOverrides: emptyJSONObject(),
	}
}

// buildUpdateParams produces an UpdateScholarshipParams seeded from the
// existing row, then applies each extraction field that is NOT in overrides
// and whose value actually changed. It returns the params and the list of
// changed column names. Fields in editorial_overrides keep the existing value
// (human edit wins).
func buildUpdateParams(existing gen.Scholarship, ext extractor.Extraction, overrides map[string]struct{}) (gen.UpdateScholarshipParams, []string) {
	params := gen.UpdateScholarshipParams{
		ID:                          existing.ID,
		Title:                       existing.Title,
		Description:                 existing.Description,
		Country:                     existing.Country,
		CountrySpaceID:              existing.CountrySpaceID,
		University:                  existing.University,
		DegreeLevel:                 existing.DegreeLevel,
		FieldsOfStudy:               existing.FieldsOfStudy,
		EligibleCountries:           existing.EligibleCountries,
		Funding:                     existing.Funding,
		Deadline:                    existing.Deadline,
		ApplicationUrl:              existing.ApplicationUrl,
		RequiredDocuments:           existing.RequiredDocuments,
		MinimumGpa:                  existing.MinimumGpa,
		LanguageRequirements:        existing.LanguageRequirements,
		ConfidenceOverall:           existing.ConfidenceOverall,
		VerificationStatus:          existing.VerificationStatus,
		FreshnessScore:              existing.FreshnessScore,
		OverrideSource:              existing.OverrideSource,
		EditorialOverrides:          existing.EditorialOverrides,
		SourceUrl:                   existing.SourceUrl,
		SourceType:                  existing.SourceType,
		TrustLevel:                  existing.TrustLevel,
		GuideID:                     existing.GuideID,
		ScholarshipType:             existing.ScholarshipType,
		StudyMode:                   existing.StudyMode,
		NumberOfAwards:              existing.NumberOfAwards,
		ApplicationFee:              existing.ApplicationFee,
		Renewable:                   existing.Renewable,
		DurationYears:               existing.DurationYears,
		StartDate:                   existing.StartDate,
		OpenToInternationalStudents: existing.OpenToInternationalStudents,
		ContactEmail:                existing.ContactEmail,
	}

	var changed []string

	applyStrField(overrides, ext, fieldTitle, &params.Title, existing.Title, &changed)
	// description (description_summary, description, eligibility, abstract)
	applyStrPtrFieldFn(overrides, "description", func() *string { return descriptionField(ext) }, &params.Description, existing.Description, &changed)
	applyStrFieldFn(overrides, "country", func() string { return firstCountry(ext, "country") }, &params.Country, existing.Country, &changed)
	applyStrPtrField(overrides, ext, "university", &params.University, existing.University, &changed)
	applyStrPtrField(overrides, ext, "degree_level", &params.DegreeLevel, existing.DegreeLevel, &changed)
	applyStrSliceField(overrides, ext, "fields_of_study", &params.FieldsOfStudy, existing.FieldsOfStudy, &changed)
	applyStrSliceField(overrides, ext, "eligible_countries", &params.EligibleCountries, existing.EligibleCountries, &changed)
	applyJSONField(overrides, ext, "funding", &params.Funding, existing.Funding, &changed)
	applyDateField(overrides, ext, "deadline", &params.Deadline, existing.Deadline, &changed)
	applyStrPtrField(overrides, ext, "application_url", &params.ApplicationUrl, existing.ApplicationUrl, &changed)
	applyStrSliceField(overrides, ext, "required_documents", &params.RequiredDocuments, existing.RequiredDocuments, &changed)
	applyNumericField(overrides, ext, "minimum_gpa", &params.MinimumGpa, existing.MinimumGpa, &changed)
	applyJSONField(overrides, ext, "language_requirements", &params.LanguageRequirements, existing.LanguageRequirements, &changed)
	applyStrPtrField(overrides, ext, "scholarship_type", &params.ScholarshipType, existing.ScholarshipType, &changed)
	applyStrPtrField(overrides, ext, "study_mode", &params.StudyMode, existing.StudyMode, &changed)
	applyIntPtrField(overrides, ext, "number_of_awards", &params.NumberOfAwards, existing.NumberOfAwards, &changed)
	applyStrPtrField(overrides, ext, "application_fee", &params.ApplicationFee, existing.ApplicationFee, &changed)
	applyBoolPtrField(overrides, "renewable", func() *bool { return boolField(ext, "renewable") }, &params.Renewable, existing.Renewable, &changed)
	applyNumericField(overrides, ext, "duration_years", &params.DurationYears, existing.DurationYears, &changed)
	applyDateField(overrides, ext, "start_date", &params.StartDate, existing.StartDate, &changed)
	applyBoolPtrField(overrides, "open_to_international_students", func() *bool { return boolField(ext, "open_to_international_students") }, &params.OpenToInternationalStudents, existing.OpenToInternationalStudents, &changed)
	applyStrPtrField(overrides, ext, "contact_email", &params.ContactEmail, existing.ContactEmail, &changed)

	return params, changed
}

// ---------------------------------------------------------------------------
// Update-params field applicators
// // Each helper applies a single extraction field to a params struct: skipped
// when the field is in editorial_overrides, and only assigned when the new
// value differs from the existing column. Changed fields are recorded in
// `changed` so the caller can build an accurate review-log entry.
// ---------------------------------------------------------------------------

// applyStrField applies a plain-string extraction field.
func applyStrField(overrides map[string]struct{}, ext extractor.Extraction, key string, dst *string, current string, changed *[]string) {
	applyStrFieldFn(overrides, key, func() string { return stringField(ext, key) }, dst, current, changed)
}

// applyStrFieldFn applies a string extraction via a custom getter (e.g.
// firstCountry) used when the field needs more than a direct stringField read.
func applyStrFieldFn(overrides map[string]struct{}, key string, get func() string, dst *string, current string, changed *[]string) {
	if _, ov := overrides[key]; ov {
		return
	}

	if v := get(); v != "" && v != current {
		*dst = v

		*changed = append(*changed, key)
	}
}

// applyStrPtrField applies a *string extraction field.
func applyStrPtrField(overrides map[string]struct{}, ext extractor.Extraction, key string, dst **string, current *string, changed *[]string) {
	applyStrPtrFieldFn(overrides, key, func() *string { return stringPtrField(ext, key) }, dst, current, changed)
}

// applyStrPtrFieldFn applies a *string extraction via a custom getter.
func applyStrPtrFieldFn(overrides map[string]struct{}, key string, get func() *string, dst **string, current *string, changed *[]string) {
	if _, ov := overrides[key]; ov {
		return
	}

	if v := get(); v != nil && !strPtrEqual(v, current) {
		*dst = v

		*changed = append(*changed, key)
	}
}

// applyStrSliceField applies a []string extraction field.
func applyStrSliceField(overrides map[string]struct{}, ext extractor.Extraction, key string, dst *[]string, current []string, changed *[]string) {
	applyStrSliceFieldFn(overrides, key, func() []string { return stringSliceField(ext, key) }, dst, current, changed)
}

// applyStrSliceFieldFn applies a []string extraction via a custom getter.
func applyStrSliceFieldFn(overrides map[string]struct{}, key string, get func() []string, dst *[]string, current []string, changed *[]string) {
	if _, ov := overrides[key]; ov {
		return
	}

	if v := get(); v != nil && !stringSliceEqual(v, current) {
		*dst = orEmptySlice(v)

		*changed = append(*changed, key)
	}
}

// applyJSONField applies a JSONB extraction field.
func applyJSONField(overrides map[string]struct{}, ext extractor.Extraction, key string, dst *json.RawMessage, current json.RawMessage, changed *[]string) {
	applyJSONFieldFn(overrides, key, func() json.RawMessage { return jsonbField(ext, key) }, dst, current, changed)
}

// applyJSONFieldFn applies a JSONB extraction via a custom getter, used when
// the extraction key differs from the override/column key.
func applyJSONFieldFn(overrides map[string]struct{}, key string, get func() json.RawMessage, dst *json.RawMessage, current json.RawMessage, changed *[]string) {
	if _, ov := overrides[key]; ov {
		return
	}

	if v := get(); v != nil && !bytesEqual(v, current) {
		*dst = orEmptyJSON(v)

		*changed = append(*changed, key)
	}
}

// applyDateField applies a date extraction field.
func applyDateField(overrides map[string]struct{}, ext extractor.Extraction, key string, dst *pgtype.Date, current pgtype.Date, changed *[]string) {
	applyDateFieldFn(overrides, key, func() pgtype.Date { return dateField(ext, key) }, dst, current, changed)
}

// applyDateFieldFn applies a date extraction via a custom getter.
func applyDateFieldFn(overrides map[string]struct{}, key string, get func() pgtype.Date, dst *pgtype.Date, current pgtype.Date, changed *[]string) {
	if _, ov := overrides[key]; ov {
		return
	}

	if v := get(); v.Valid && !dateEqual(v, current) {
		*dst = v

		*changed = append(*changed, key)
	}
}

// applyNumericField applies a numeric extraction field.
func applyNumericField(overrides map[string]struct{}, ext extractor.Extraction, key string, dst *pgtype.Numeric, current pgtype.Numeric, changed *[]string) {
	applyNumericFieldFn(overrides, key, func() pgtype.Numeric { return numericField(ext, key) }, dst, current, changed)
}

// applyNumericFieldFn applies a numeric extraction via a custom getter.
func applyNumericFieldFn(overrides map[string]struct{}, key string, get func() pgtype.Numeric, dst *pgtype.Numeric, current pgtype.Numeric, changed *[]string) {
	if _, ov := overrides[key]; ov {
		return
	}

	if v := get(); v.Valid && !numericEqual(v, current) {
		*dst = v

		*changed = append(*changed, key)
	}
}

// applyIntPtrField applies an integer extraction field to a nullable
// integer column via intPtrField.
func applyIntPtrField(overrides map[string]struct{}, ext extractor.Extraction, key string, dst **int32, current *int32, changed *[]string) {
	applyIntPtrFieldFn(overrides, key, func() *int32 { return intPtrField(ext, key) }, dst, current, changed)
}

// applyIntPtrFieldFn applies a *int32 extraction via a custom getter.
func applyIntPtrFieldFn(overrides map[string]struct{}, key string, get func() *int32, dst **int32, current *int32, changed *[]string) {
	if _, ov := overrides[key]; ov {
		return
	}

	if v := get(); v != nil && !intPtrEqual(v, current) {
		*dst = v

		*changed = append(*changed, key)
	}
}

// applyBoolField applies a bool extraction field to a non-pointer column.
func applyBoolField(overrides map[string]struct{}, key string, get func() *bool, dst *bool, current bool, changed *[]string) {
	if _, ov := overrides[key]; ov {
		return
	}

	if v := get(); v != nil && *v != current {
		*dst = *v

		*changed = append(*changed, key)
	}
}

// applyBoolPtrField applies a *bool extraction field to a pointer column.
func applyBoolPtrField(overrides map[string]struct{}, key string, get func() *bool, dst **bool, current *bool, changed *[]string) {
	if _, ov := overrides[key]; ov {
		return
	}

	if v := get(); v != nil && !boolPtrEqual(v, current) {
		*dst = v

		*changed = append(*changed, key)
	}
}

// ---------------------------------------------------------------------------
// Body / content helpers
// ---------------------------------------------------------------------------

// composeBodyAndEnrich runs one composition turn for this promotion when the
// composer is wired, returning the comprehensive body and the extraction
// enriched with the composition's supplementary fields (fill-empty-only).
// Composition is strictly additive and transactionless by design — it runs
// before the promotion transaction opens, and any failure degrades to the
// deterministic stub body with the extraction untouched. The composed body
// is markdown; the deterministic fallback is plain text — both are valid
// contents.body shapes in this pipeline.
func (p *ScholarshipPromoter) composeBodyAndEnrich(ctx context.Context, source gen.IntelSource, ext extractor.Extraction) (ComposeResult, extractor.Extraction, error) {
	if p.composer == nil {
		return ComposeResult{}, ext, nil
	}

	title := stringField(ext, fieldTitle)
	if title == "" {
		title = source.Name
	}

	composed, err := p.composer.Compose(ctx, ComposeInput{
		EntityType:    "scholarship",
		ContentType:   defaultComposeContentType,
		GuideCategory: "scholarship",
		Title:         title,
		Extraction:    ext,
		SourceID:      source.ID.String(),
		SourceURL:     source.SourceUrl,
		SourceName:    source.Name,
		Schema:        schemas.Scholarship,
	})
	if err != nil {
		// Cli saturation is a scheduling condition, not a composition-quality
		// failure: extraction and composition share the single one-shot gauge
		// slot, so crawl-wave promotions contend by design. Degrading to the
		// stub here would leave thin content until the next re-crawl — propagate
		// instead so the promote task retries on backoff when capacity exists.
		if errors.Is(err, ai.ErrCliBusy) {
			return ComposeResult{}, ext, err
		}
		slog.Warn("promoter: guide composition failed — falling back to deterministic stub",
			"source", source.Name, "error", err)

		return ComposeResult{}, ext, nil
	}

	merged := mergeSupplementFillEmpty(ext, composed.Supplement)
	merged = mergeFactsFillEmpty(merged, composed.Facts)
	merged[compositionMarkerKey] = compositionMarker(defaultComposeContentType, composed.Passages, time.Now(), composed.Outline)

	return composed, merged, nil
}

// writeBackEnriched persists the composition-enriched extraction onto the
// intel record and returns the record unchanged — the write does not advance
// pipeline_generation, so the copy the transaction staleness checks compare
// against stays valid. Write failure degrades to projection-only enrichment:
// the in-memory extraction still drives the projection, the unpersisted
// marker simply means a later promote composes again.
func (p *ScholarshipPromoter) writeBackEnriched(ctx context.Context, record gen.IntelRecord, ext extractor.Extraction) gen.IntelRecord {
	wb, ok := p.store.(extractionWritebacker)
	if !ok {
		return record
	}

	if err := writeBackEnrichedExtraction(ctx, wb, record, ext); err != nil {
		slog.Warn("promoter: enrichment write-back failed — enrichment is projection-only",
			"record", pgToUUID(record.ID), "error", err)
	}

	return record
}

// bodyForGuide returns the composed body when composition produced one, the
// deterministic stub otherwise — the single decision point every guide-write
// path shares.
func bodyForGuide(composed string, ext extractor.Extraction) string {
	if composed != "" {
		return composed
	}
	return buildScholarshipBody(ext)
}

// buildScholarshipBody turns a scholarship extraction into a plain-text guide
// body. It includes title, description, university, degree level, deadline,
// funding, eligible countries and application URL. Empty or collection-only
// fields are omitted. The resulting text is HTML-escaped when wrapped by the
// caller (bodyHTML).
func buildScholarshipBody(ext extractor.Extraction) string {
	var b strings.Builder
	if t := stringField(ext, fieldTitle); t != "" {
		b.WriteString(t)
		b.WriteString("\n\n")
	}

	if d := descriptionField(ext); d != nil && *d != "" {
		b.WriteString(*d)
		b.WriteString("\n\n")
	}

	writeField(&b, ext, "country", "Country")
	writeField(&b, ext, "university", "Host institution")
	writeField(&b, ext, "degree_level", "Level")
	writeField(&b, ext, "deadline", "Deadline")
	writeField(&b, ext, "funding", "Funding")
	writeField(&b, ext, "eligible_countries", "Eligible countries")

	if u := stringPtrField(ext, "application_url"); u != nil && *u != "" {
		b.WriteString("Apply at: ")
		b.WriteString(*u)
		b.WriteString("\n")
	}

	return strings.TrimSpace(b.String())
}

// descriptionField returns the first non-empty summary/description field from
// the extraction, trying description_summary, description, eligibility and
// abstract in order.
func descriptionField(ext extractor.Extraction) *string {
	for _, key := range []string{"description_summary", "description", "eligibility", "abstract"} {
		if v := stringPtrField(ext, key); v != nil && *v != "" {
			return v
		}
	}

	return nil
}

// writeField appends a "Label: value\n" line to b when the extraction field
// is present and non-empty. It skips empty collections rendered as "[]" or
// empty maps rendered as "{}".
func writeField(b *strings.Builder, ext extractor.Extraction, name, label string) {
	v, ok := ext[name]
	if !ok || v.Value == nil {
		return
	}

	s := formatFieldValue(v.Value)
	if s == "" || s == "[]" || s == "{}" {
		return
	}

	b.WriteString(label)
	b.WriteString(": ")
	b.WriteString(s)
	b.WriteString("\n")
}

// formatFieldValue renders an extraction field value as a human-readable string.
// Strings are returned as-is, slices and maps are JSON-encoded to avoid Go's
// default map formatting like "map[amount:full]".
func formatFieldValue(value any) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case []any:
		if len(v) == 0 {
			return "[]"
		}
		// If the slice is a list of strings, render as a comma-separated list.
		allStrings := true

		for _, e := range v {
			if _, ok := e.(string); !ok {
				allStrings = false
				break
			}
		}

		if allStrings {
			a := make([]string, 0, len(v))

			for _, e := range v {
				if s, ok := e.(string); ok {
					a = append(a, strings.TrimSpace(s))
				}
			}

			return strings.Join(a, ", ")
		}

		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Sprintf("%v", v)
		}

		return string(b)
	case map[string]any:
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Sprintf("%v", v)
		}

		return string(b)
	default:
		s := fmt.Sprint(v)
		return strings.TrimSpace(s)
	}
}

// bodyExtractionFrom builds an extraction that drives buildScholarshipBody for
// the update path. Fields present in editorial_overrides use the existing
// scholarship value, so a human edit is never overwritten. Fields not
// overridden prefer the latest extraction, but fall back to the existing value
// when the re-crawl no longer returns them.
func bodyExtractionFrom(existing gen.Scholarship, ext extractor.Extraction, overrides map[string]struct{}) extractor.Extraction {
	out := make(extractor.Extraction)

	// title: an override only pins the existing value when it's non-empty —
	// an override on an empty existing title still lets the extraction through.
	titleOverrides := overrides
	if existing.Title == "" {
		titleOverrides = map[string]struct{}{}
	}

	mergeExtractedField(out, titleOverrides, fieldTitle, fieldTitle,
		strVal(existing.Title), extStr(ext, fieldTitle))
	// country passes through verbatim: writeField renders list values
	// comma-joined at creation time, and the still-stub comparison must
	// reproduce that rendering byte-for-byte — normalizing to the first
	// element here would break the match for every country-carried stub.
	mergeExtractedField(out, overrides, "country", "country",
		strVal(existing.Country), extRawValue(ext, "country"))
	// description (extraction key: description_summary)
	mergeExtractedField(out, overrides, "description", "description_summary",
		strPtrVal(existing.Description), extDescription(ext))
	mergeExtractedField(out, overrides, "university", "university",
		strPtrVal(existing.University), extStrPtr(ext, "university"))
	mergeExtractedField(out, overrides, "degree_level", "degree_level",
		strPtrVal(existing.DegreeLevel), extStrPtr(ext, "degree_level"))
	mergeExtractedField(out, overrides, "deadline", "deadline",
		dateVal(existing.Deadline), extDate(ext, "deadline"))

	// funding
	if v := bodyFundingValue(existing, ext, overrides); v != nil {
		out["funding"] = extractor.FieldExtraction{Value: v, Confidence: 1}
	}

	// eligible_countries passes through verbatim for the same reason as
	// country: formatFieldValue comma-joins the extraction's []any at
	// creation, but a normalized []string renders as "[a b]" — drift that
	// breaks the still-stub byte comparison.
	mergeExtractedField(out, overrides, "eligible_countries", "eligible_countries",
		strSliceVal(existing.EligibleCountries), extRawValue(ext, "eligible_countries"))
	mergeExtractedField(out, overrides, "application_url", "application_url",
		strPtrVal(existing.ApplicationUrl), extStrPtr(ext, "application_url"))

	return out
}

// mergeExtractedField applies the override → extraction → existing precedence
// used by bodyExtractionFrom: an editorial override pins the existing value, a
// fresh extraction wins next, and the existing value is the final fallback.
func mergeExtractedField(out extractor.Extraction, overrides map[string]struct{}, overrideKey, outKey string, existing, extracted func() (any, bool)) {
	if _, ov := overrides[overrideKey]; !ov {
		if v, ok := extracted(); ok {
			out[outKey] = extractor.FieldExtraction{Value: v, Confidence: 1}

			return
		}
	}

	if v, ok := existing(); ok {
		out[outKey] = extractor.FieldExtraction{Value: v, Confidence: 1}
	}
}

// strVal adapts a plain string to the mergeExtractedField value signature.
func strVal(s string) func() (any, bool) {
	return func() (any, bool) {
		return s, s != ""
	}
}

// strPtrVal adapts a *string to the mergeExtractedField value signature.
func strPtrVal(p *string) func() (any, bool) {
	return func() (any, bool) {
		if p != nil && *p != "" {
			return *p, true
		}

		return nil, false
	}
}

// strSliceVal adapts a []string to the mergeExtractedField value signature.
func strSliceVal(s []string) func() (any, bool) {
	return func() (any, bool) {
		return s, len(s) > 0
	}
}

// dateVal adapts a pgtype.Date to the mergeExtractedField value signature,
// rendering valid dates as ISO strings.
func dateVal(d pgtype.Date) func() (any, bool) {
	return func() (any, bool) {
		if d.Valid {
			return d.Time.Format("2006-01-02"), true
		}

		return nil, false
	}
}

// extStr reads a non-empty string extraction for key.
func extStr(ext extractor.Extraction, key string) func() (any, bool) {
	return func() (any, bool) {
		if f, ok := ext[key]; ok && f.Value != nil {
			if s := stringField(ext, key); s != "" {
				return s, true
			}
		}

		return nil, false
	}
}

// extRawValue reads the extraction value for key verbatim — unlike extStr it
// does not normalize list values to the first element, so writeField renders
// the merged extraction exactly as it rendered the raw extraction at
// creation time (comma-joined lists).
func extRawValue(ext extractor.Extraction, key string) func() (any, bool) {
	return func() (any, bool) {
		if f, ok := ext[key]; ok && f.Value != nil {
			return f.Value, true
		}

		return nil, false
	}
}

// extStrPtr reads a *string extraction for key.
func extStrPtr(ext extractor.Extraction, key string) func() (any, bool) {
	return func() (any, bool) {
		if f, ok := ext[key]; ok && f.Value != nil {
			if s := stringPtrField(ext, key); s != nil {
				return *s, true
			}
		}

		return nil, false
	}
}

// extDate reads a valid date extraction for key, rendered as ISO.
func extDate(ext extractor.Extraction, key string) func() (any, bool) {
	return func() (any, bool) {
		if f, ok := ext[key]; ok && f.Value != nil {
			if d := dateField(ext, key); d.Valid {
				return d.Time.Format("2006-01-02"), true
			}
		}

		return nil, false
	}
}

// extDescription reads the description extraction (descriptionField handles
// the description_summary key variants internally).
func extDescription(ext extractor.Extraction) func() (any, bool) {
	return func() (any, bool) {
		if d := descriptionField(ext); d != nil {
			return *d, true
		}

		return nil, false
	}
}

// bodyFundingValue returns the display value to use for the funding body line,
// respecting editorial overrides. JSON values are unmarshalled to a generic any
// so fmt.Sprint renders them sensibly.
func bodyFundingValue(existing gen.Scholarship, ext extractor.Extraction, overrides map[string]struct{}) any {
	var raw []byte
	if _, ov := overrides["funding"]; ov {
		raw = existing.Funding
	} else if f, ok := ext["funding"]; ok && f.Value != nil {
		if b, ok := f.Value.([]byte); ok {
			raw = b
		} else {
			// Already a map/slice from JSON decode.
			return f.Value
		}
	} else {
		raw = existing.Funding
	}

	if len(raw) == 0 || bytes.Equal(raw, []byte(`{}`)) || bytes.Equal(raw, []byte(`null`)) {
		return nil
	}

	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}

	return v
}

// buildContentUpdateParams returns a contents row update that preserves
// existing metadata and only replaces title, slug, body, body_html and hash.

// seoForPromotedUpdate re-derives the flag on refresh: same gate as create,
// except that a sticky editor override (the _seo_indexable_manual marker in
// field_values) is respected — a machine refresh must not clobber a
// deliberate editorial pin any more than a service write may.
func seoForPromotedUpdate(contentRow gen.GetContentByIDRow, body string, guideMinWords int) *bool {
	if content.SeoManualLocked(contentRow.FieldValues) {
		return &contentRow.SeoIndexable
	}
	derived := content.ProseSeoIndexable(contentRow.Status, contentRow.Visibility, body, guideMinWords)
	return &derived
}

// mergeFieldValuesPreserveEditorial rebuilds the machine-owned field_values
// bag from the (enriched) extraction while overlaying the editorially owned
// underscore keys the existing row carries — _seo_indexable_manual and its
// kin are human pins a machine refresh must never clobber, and machine
// writes never mint them (extractedFieldValues drops underscore keys).
func mergeFieldValuesPreserveEditorial(existing, fresh []byte) []byte {
	freshMap := map[string]any{}
	if err := json.Unmarshal(fresh, &freshMap); err != nil {
		return fresh
	}

	existingMap := map[string]any{}
	if err := json.Unmarshal(existing, &existingMap); err == nil {
		for key, value := range existingMap {
			if strings.HasPrefix(key, "_") {
				freshMap[key] = value
			}
		}
	}

	merged, err := json.Marshal(freshMap)
	if err != nil {
		return fresh
	}

	return merged
}

func buildContentUpdateParams(contentRow gen.GetContentByIDRow, title, slug, body, hash string, guideMinWords int) gen.UpdateContentParams {
	return gen.UpdateContentParams{
		ID: contentRow.ID,

		// author_id is unconditionally set by the UpdateContent query — it
		// must be carried over or the NOT NULL constraint rejects the write.
		AuthorID:        contentRow.AuthorID,
		Title:           title,
		Slug:            slug,
		Body:            body,
		BodyHtml:        content.RenderBodyHTML(body),
		FieldValues:     contentRow.FieldValues,
		ContentHash:     &hash,
		GeoSpaceID:      contentRow.GeoSpaceID,
		CanonicalUrl:    contentRow.CanonicalUrl,
		HeaderImageID:   contentRow.HeaderImageID,
		FeaturedImageID: contentRow.FeaturedImageID,
		MetaTitle:       contentRow.MetaTitle,
		MetaDescription: contentRow.MetaDescription,
		OgImageUrl:      contentRow.OgImageUrl,
		SeoIndexable:    seoForPromotedUpdate(contentRow, body, guideMinWords),
		Status:          contentRow.Status,
		Visibility:      contentRow.Visibility,
		ReadTimeMinutes: content.ComputeReadTime(body),
		PublishAt:       contentRow.PublishAt,
		PublishedAt:     contentRow.PublishedAt,
		IsLocked:        contentRow.IsLocked,
		IsPinned:        contentRow.IsPinned,
		OrganizationID:  contentRow.OrganizationID,
		GuideCategory:   contentRow.GuideCategory,
		AiGeneratedAt:   contentRow.AiGeneratedAt,
		AiModel:         contentRow.AiModel,
		JourneyStage:    contentRow.JourneyStage,
		VisaRoute:       contentRow.VisaRoute,
		SourceCountry:   contentRow.SourceCountry,
		TargetCountry:   contentRow.TargetCountry,
	}
}

// shouldAutoPublish runs the same confidence + trust gate used by the worker.
// A human reviewer (reviewer context) always wins and publishes.
func (p *ScholarshipPromoter) shouldAutoPublish(record gen.IntelRecord, source gen.IntelSource, hasReviewer bool) bool {
	if hasReviewer {
		return true
	}

	decision := services.Classify(services.GateInput{
		EntityType:        record.EntityType,
		ConfidenceOverall: float64(record.ConfidenceOverall),
		TrustLevel:        source.TrustLevel,
		AutoThreshold:     p.autoThreshold,
		ReviewThreshold:   p.reviewThreshold,
	})

	return decision == services.GateAutoPublish
}

// overrideSourceForApproval returns the correct override_source when a human
// reviewer approves a scholarship. Ingestion-only rows become editorial; rows
// already carrying human edits become mixed.
func overrideSourceForApproval(existing gen.Scholarship) string {
	if existing.OverrideSource == overrideSourceEditorial || existing.OverrideSource == "mixed" {
		return "mixed"
	}

	return overrideSourceEditorial
}

// sliceContains reports whether s contains v.
func sliceContains(s []string, v string) bool {
	for _, e := range s {
		if e == v {
			return true
		}
	}

	return false
}

// isOverridden reports whether key is in the editorial override set.
func isOverridden(overrides map[string]struct{}, key string) bool {
	_, ok := overrides[key]
	return ok
}

// ---------------------------------------------------------------------------
// Extraction field accessors
// ---------------------------------------------------------------------------

func parseExtraction(raw []byte) (extractor.Extraction, error) {
	return parseExtractionShared(raw)
}

// orEmptySlice returns s if non-nil/non-empty, or []string{} otherwise.
// Prevents NULL insertion into NOT NULL array columns with DEFAULT '{}'.
func orEmptySlice(s []string) []string {
	if s == nil {
		return []string{}
	}

	return s
}

// orEmptyJSON returns b if non-nil, or []byte(`{}`) otherwise.
// Prevents NULL insertion into NOT NULL jsonb columns with DEFAULT '{}'.
func orEmptyJSON(b []byte) []byte {
	if b == nil {
		return []byte(`{}`)
	}

	return b
}

// stringField returns the string form of an extraction field, or "".
func stringField(ext extractor.Extraction, key string) string {
	f, ok := ext[key]
	if !ok || f.Value == nil {
		return ""
	}

	switch v := f.Value.(type) {
	case string:
		return strings.TrimSpace(v)
	case []any:
		// country_array may arrive as a slice; take the first element.
		if len(v) > 0 {
			if s, ok := v[0].(string); ok {
				return strings.TrimSpace(s)
			}
		}
	}

	return ""
}

// firstCountry returns the first element of a country_array field, or "".
func firstCountry(ext extractor.Extraction, key string) string {
	f, ok := ext[key]
	if !ok || f.Value == nil {
		return ""
	}

	if arr, ok := f.Value.([]any); ok && len(arr) > 0 {
		if s, ok := arr[0].(string); ok {
			return strings.TrimSpace(s)
		}
	}

	if s, ok := f.Value.(string); ok {
		return strings.TrimSpace(s)
	}

	return ""
}

func stringPtrField(ext extractor.Extraction, key string) *string {
	s := stringField(ext, key)
	if s == "" {
		return nil
	}

	return &s
}

func stringSliceField(ext extractor.Extraction, key string) []string {
	f, ok := ext[key]
	if !ok || f.Value == nil {
		return nil
	}

	arr, ok := f.Value.([]any)
	if !ok {
		return nil
	}

	out := make([]string, 0, len(arr))

	for _, item := range arr {
		if s, ok := item.(string); ok {
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, t)
			}
		}
	}

	if len(out) == 0 {
		return []string{}
	}

	return out
}

func dateField(ext extractor.Extraction, key string) pgtype.Date {
	f, ok := ext[key]
	if !ok || f.Value == nil {
		return pgtype.Date{}
	}

	s, ok := f.Value.(string)
	if !ok {
		return pgtype.Date{}
	}

	t, err := time.Parse("2006-01-02", strings.TrimSpace(s))
	if err != nil {
		return pgtype.Date{}
	}

	return pgtype.Date{Time: t, Valid: true}
}

func numericField(ext extractor.Extraction, key string) pgtype.Numeric {
	f, ok := ext[key]
	if !ok || f.Value == nil {
		return pgtype.Numeric{}
	}

	s := ""
	switch v := f.Value.(type) {
	case string:
		s = strings.TrimSpace(v)
	case float64:
		s = fmt.Sprintf("%g", v)
	default:
		s = fmt.Sprintf("%v", v)
	}

	if s == "" {
		return pgtype.Numeric{}
	}

	rat, ok := new(big.Rat).SetString(s)
	if !ok {
		return pgtype.Numeric{}
	}
	// Express the value as integer mantissa * 10^exp so pgtype can encode it.
	// For decimal inputs the denominator is a power of ten; for non-decimal
	// rationals we scale until the denominator is 1 (losing precision beyond
	// what the column stores, which is acceptable for a GPA field).
	num := new(big.Int).Set(rat.Num())
	den := new(big.Int).Set(rat.Denom())
	exp := int32(0)

	ten := big.NewInt(10)
	for den.Cmp(big.NewInt(1)) > 0 {
		if new(big.Int).Mod(den, ten).Sign() != 0 {
			// Non-power-of-ten denominator: scale by 10 until integral.
			num.Mul(num, ten)

			exp--

			den.Quo(den, ten)

			continue
		}

		num.Mul(num, ten)

		exp--

		den.Quo(den, ten)
	}

	return pgtype.Numeric{Int: num, Exp: exp, Valid: true}
}

// intPtrField returns a nullable int32 for numeric extraction fields bound
// to integer columns (e.g. number_of_awards).
func intPtrField(ext extractor.Extraction, key string) *int32 {
	f, ok := ext[key]
	if !ok || f.Value == nil {
		return nil
	}

	var v float64

	switch n := f.Value.(type) {
	case float64:
		v = n
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		if err != nil {
			return nil
		}
		v = parsed
	default:
		return nil
	}

	i := int32(math.Round(v))
	return &i
}

func intPtrEqual(a, b *int32) bool {
	if a == nil || b == nil {
		return a == b
	}

	return *a == *b
}

func jsonbField(ext extractor.Extraction, key string) []byte {
	f, ok := ext[key]
	if !ok || f.Value == nil {
		return nil
	}

	b, err := json.Marshal(f.Value)
	if err != nil {
		return nil
	}

	return b
}

// ---------------------------------------------------------------------------
// Comparison helpers
// ---------------------------------------------------------------------------

func strPtrEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return *a == *b
}

func stringSliceEqual(a, b []string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}

	if len(a) != len(b) {
		return false
	}

	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}

	return true
}

func bytesEqual(a, b []byte) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}

	if len(a) != len(b) {
		return false
	}

	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}

	return true
}

func dateEqual(a, b pgtype.Date) bool {
	if !a.Valid && !b.Valid {
		return true
	}

	if a.Valid != b.Valid {
		return false
	}

	return a.Time.Equal(b.Time)
}

func numericEqual(a, b pgtype.Numeric) bool {
	if !a.Valid && !b.Valid {
		return true
	}

	if a.Valid != b.Valid {
		return false
	}

	return numericBigFloat(a).Cmp(numericBigFloat(b)) == 0
}

func numericBigFloat(n pgtype.Numeric) *big.Float {
	if !n.Valid || n.Int == nil {
		return new(big.Float)
	}

	f := new(big.Float).SetInt(n.Int)
	// Multiply by 10^exp.
	exp := int(n.Exp)
	base := big.NewFloat(1)
	ten := big.NewFloat(10)

	for range exp {
		base.Mul(base, ten)
	}

	for i := 0; i > exp; i-- {
		base.Quo(base, ten)
	}

	f.Mul(f, base)

	return f
}

// ---------------------------------------------------------------------------
// Editorial overrides + review log
// ---------------------------------------------------------------------------

// parseOverrideKeys decodes the editorial_overrides JSONB into the set of
// field names that are under human editorial control. A nil/empty blob means
// no overrides.
func parseOverrideKeys(raw []byte) (map[string]struct{}, error) {
	out := make(map[string]struct{})
	if len(raw) == 0 {
		return out, nil
	}

	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}

	for k := range m {
		out[k] = struct{}{}
	}

	return out, nil
}

// editorialOverridesFromReviewEdits reconstructs the sparse override object
// for a record whose projection does not exist yet. Review-edit audit rows
// carry the exact field map the reviewer submitted; merging them oldest-first
// preserves the normal "latest edit wins" behavior and lets the initial
// scholarship projection protect approve-with-edit values from later crawls.
func editorialOverridesFromReviewEdits(logs []gen.IntelReviewLog) json.RawMessage {
	merged := make(map[string]json.RawMessage)

	// ListIntelReviewLog is newest-first; apply oldest-first so a later edit
	// of the same key replaces the earlier value.
	for i := len(logs) - 1; i >= 0; i-- {
		if logs[i].Action != "edit" {
			continue
		}
		// External extraction deliberately reuses action='edit' for audit
		// compatibility, but it is machine-supplied pre-review data rather
		// than an editorial correction. Its note prefix is the only actor-type
		// signal available in the legacy audit schema.
		if logs[i].Note != nil && strings.HasPrefix(*logs[i].Note, "external extraction") {
			continue
		}

		var fields map[string]json.RawMessage
		if err := json.Unmarshal(logs[i].FieldChanges, &fields); err != nil {
			continue
		}

		for key, value := range fields {
			merged[key] = value
		}
	}

	if len(merged) == 0 {
		return emptyJSONObject()
	}

	raw, err := json.Marshal(merged)
	if err != nil {
		return emptyJSONObject()
	}

	return raw
}

// extractionWithEditorialOverrides materializes the editorial-overrides
// contract into the extraction the promoter is about to apply. Every override
// key first removes the same-named crawled field: even a marker-only override
// means "do not let the crawler write this field". Value-bearing overrides
// are then overlaid as extraction fields so stale projection columns and the
// guide body converge back to the human-corrected value. Boolean true is the
// established marker-only encoding used by guide-authored rows; boolean false
// remains value-bearing because false is a legitimate edited value.
func extractionWithEditorialOverrides(ext extractor.Extraction, rawOverrides []byte) (extractor.Extraction, error) {
	overrideKeys, err := parseOverrideKeys(rawOverrides)
	if err != nil {
		return nil, err
	}

	out := make(extractor.Extraction, len(ext)+len(overrideKeys))
	for key, field := range ext {
		out[key] = field
	}

	deleteOverriddenKeys(out, overrideKeys)

	if len(rawOverrides) == 0 {
		return out, nil
	}

	if err := overlayValueBearingOverrides(out, rawOverrides); err != nil {
		return nil, err
	}

	return out, nil
}

// descriptionFieldAliases are the accepted extraction aliases for the
// description concept. The editorial override key is conventionally
// "description", but deleting only the exact override key would let
// description_summary leak back through and defeat a marker-only human
// edit, so an override on any alias suppresses them all.
var descriptionFieldAliases = []string{"description_summary", "description", "eligibility", "abstract"}

// deleteOverriddenKeys removes every override-named field from the crawled
// extraction: even a marker-only override means "do not let the crawler
// write this field".
func deleteOverriddenKeys(out extractor.Extraction, overrideKeys map[string]struct{}) {
	for key := range overrideKeys {
		if isDescriptionAlias(key) {
			for _, alias := range descriptionFieldAliases {
				delete(out, alias)
			}

			continue
		}

		delete(out, key)
	}
}

// isDescriptionAlias reports whether key names any of the description
// concept's extraction aliases.
func isDescriptionAlias(key string) bool {
	for _, alias := range descriptionFieldAliases {
		if key == alias {
			return true
		}
	}

	return false
}

// overlayValueBearingOverrides parses the override document as an extraction
// and overlays each value-bearing field so stale projection columns and the
// guide body converge back to the human-corrected value. Boolean true is the
// established marker-only encoding used by guide-authored rows; boolean
// false remains value-bearing because false is a legitimate edited value.
func overlayValueBearingOverrides(out extractor.Extraction, rawOverrides []byte) error {
	overrideExt, err := parseExtraction(rawOverrides)
	if err != nil {
		return err
	}

	for key, field := range overrideExt {
		if field.Value == nil {
			continue
		}

		if marker, ok := field.Value.(bool); ok && marker {
			continue
		}

		out[key] = field
	}

	return nil
}

// fieldChange is one entry in the intel_review_log.field_changes JSON array.
type fieldChange struct {
	Field string `json:"field"`
	From  any    `json:"from"`
	To    any    `json:"to"`
	// Suppressed marks a change the re-crawl computed but did not write
	// because the field is editorially overridden — the review-log signal
	// that a human-edited value has gone stale against the source.
	Suppressed bool `json:"suppressed,omitempty"`
}

func marshalFieldChanges(existing gen.Scholarship, params gen.UpdateScholarshipParams, changed []string) ([]byte, error) {
	changes := make([]fieldChange, 0, len(changed))

	for _, c := range changed {
		fc := fieldChange{Field: c}
		fc.From, fc.To = snapshotField(existing, params, c)
		changes = append(changes, fc)
	}

	return json.Marshal(changes)
}

// scholarshipFieldAccessors maps each changeable scholarship column to a
// function returning its (before, after) values for the auto_update review
// log.
var scholarshipFieldAccessors = map[string]func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any){
	fieldTitle: func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) { return e.Title, p.Title },
	"description": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return derefStr(e.Description), derefStr(p.Description)
	},
	"country": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) { return e.Country, p.Country },
	"university": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return derefStr(e.University), derefStr(p.University)
	},
	"degree_level": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return derefStr(e.DegreeLevel), derefStr(p.DegreeLevel)
	},
	"fields_of_study": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return e.FieldsOfStudy, p.FieldsOfStudy
	},
	"eligible_countries": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return e.EligibleCountries, p.EligibleCountries
	},
	"funding": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return jsonOrNull(e.Funding), jsonOrNull(p.Funding)
	},
	"deadline": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return dateStr(e.Deadline), dateStr(p.Deadline)
	},
	"application_url": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return derefStr(e.ApplicationUrl), derefStr(p.ApplicationUrl)
	},
	"required_documents": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return e.RequiredDocuments, p.RequiredDocuments
	},
	"minimum_gpa": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return numericStr(e.MinimumGpa), numericStr(p.MinimumGpa)
	},
	"language_requirements": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return jsonOrNull(e.LanguageRequirements), jsonOrNull(p.LanguageRequirements)
	},
	"scholarship_type": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return derefStr(e.ScholarshipType), derefStr(p.ScholarshipType)
	},
	"study_mode": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return derefStr(e.StudyMode), derefStr(p.StudyMode)
	},
	"number_of_awards": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return derefInt(e.NumberOfAwards), derefInt(p.NumberOfAwards)
	},
	"application_fee": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return derefStr(e.ApplicationFee), derefStr(p.ApplicationFee)
	},
	"renewable": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return derefBool(e.Renewable), derefBool(p.Renewable)
	},
	"duration_years": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return numericStr(e.DurationYears), numericStr(p.DurationYears)
	},
	"start_date": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return dateStr(e.StartDate), dateStr(p.StartDate)
	},
	"open_to_international_students": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return derefBool(e.OpenToInternationalStudents), derefBool(p.OpenToInternationalStudents)
	},
	"contact_email": func(e gen.Scholarship, p gen.UpdateScholarshipParams) (any, any) {
		return derefStr(e.ContactEmail), derefStr(p.ContactEmail)
	},
}

// snapshotField returns (before, after) values for a changed column name.
func snapshotField(existing gen.Scholarship, params gen.UpdateScholarshipParams, col string) (any, any) {
	if get, ok := scholarshipFieldAccessors[col]; ok {
		return get(existing, params)
	}

	return nil, nil
}

func derefStr(s *string) any {
	if s == nil {
		return nil
	}

	return *s
}

// derefInt renders a nullable int column for review-log diffs.
func derefInt(v *int32) any {
	if v == nil {
		return nil
	}

	return *v
}

func dateStr(d pgtype.Date) any {
	if !d.Valid {
		return nil
	}

	return d.Time.Format("2006-01-02")
}

func numericStr(n pgtype.Numeric) any {
	if !n.Valid {
		return nil
	}

	return numericBigFloat(n).Text('f', -1)
}

func jsonOrNull(b []byte) any {
	if len(b) == 0 {
		return nil
	}

	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return string(b)
	}

	return v
}

// ---------------------------------------------------------------------------
// Content body helpers
// ---------------------------------------------------------------------------

// bodyHTML renders a minimal HTML wrapper around the plain-text body. The
// body column is the source of truth; body_html is a best-effort render.
// Shared with other promoters (e.g. visa) that still create contents rows.
// maxSlugAttempts bounds the number of suffix candidates tried when a
// generated scholarship title slug collides with an existing contents row.
const maxSlugAttempts = 100

// ensureUniqueSlug appends a numeric suffix to the candidate (-2, -3, ...) until
// no contents row in the platform uses the same slug. The optional excludeID
// allows an existing content's own slug to be reused during an update. The
// check includes soft-deleted rows because the unique index on (,
// slug) is not partial.
func (p *ScholarshipPromoter) ensureUniqueSlug(ctx context.Context, tx TxStore, slug string, excludeID pgtype.UUID) (string, error) {
	if slug == "" {
		return "", errors.New("promoter: cannot ensure unique empty slug")
	}

	base := slug
	for i := 2; i <= maxSlugAttempts+1; i++ {
		candidate := base
		if i > 2 {
			candidate = slugpkg.WithSuffix(base, i-1)
		}

		exists, err := tx.ContentSlugExists(ctx, candidate)
		if err != nil {
			return "", fmt.Errorf("promoter: checking slug %q: %w", candidate, err)
		}

		if !exists {
			return candidate, nil
		}
		// Allow the excluded content's own non-deleted slug to be reused (e.g.
		// title changed back to the same slug). Soft-deleted rows are not
		// returned by GetContentBySlug, and their slugs cannot be reused.
		if excludeID.Valid {
			row, err := tx.GetContentBySlug(ctx, candidate)
			if err == nil && row.ID == excludeID {
				return candidate, nil
			}

			if err != nil && !isNotFound(err) {
				return "", fmt.Errorf("promoter: resolving slug %q: %w", candidate, err)
			}
		}
	}

	return "", fmt.Errorf("promoter: could not find unique slug after %d attempts", maxSlugAttempts)
}

// scholarshipSlugBase derives the candidate slug for a new scholarships row:
// the extractor's slug when present, else the title, else the source name,
// else a deterministic record-derived value so promotion never wedges on an
// empty slug.
func scholarshipSlugBase(record gen.IntelRecord, source gen.IntelSource, ext extractor.Extraction) string {
	// An extraction-supplied slug is still AI output — slugify it like the
	// title/source candidates instead of trusting it as a valid URL part.
	if slug := content.Slugify(stringField(ext, "slug")); slug != "" && slug != "untitled" {
		return slug
	}

	if title := stringField(ext, fieldTitle); title != "" {
		if slug := content.Slugify(title); slug != "" && slug != "untitled" {
			return slug
		}
	}

	if slug := content.Slugify(source.Name); slug != "" && slug != "untitled" {
		return slug
	}

	return fmt.Sprintf("scholarship-%s", pgToUUID(record.ID).String()[:8])
}

// ensureUniqueScholarshipSlug appends a numeric suffix (-2, -3, ...) until no
// scholarships row uses the candidate. The slug is immutable afterwards — the
// UpdateScholarship query does not touch the column — so this only runs on the
// create path.
func (p *ScholarshipPromoter) ensureUniqueScholarshipSlug(ctx context.Context, tx TxStore, base string) (string, error) {
	if base == "" {
		return "", errors.New("promoter: cannot ensure unique empty scholarship slug")
	}

	for i := 2; i <= maxSlugAttempts+1; i++ {
		candidate := base
		if i > 2 {
			candidate = slugpkg.WithSuffix(base, i-1)
		}

		exists, err := tx.ScholarshipSlugExists(ctx, candidate)
		if err != nil {
			return "", fmt.Errorf("promoter: checking scholarship slug %q: %w", candidate, err)
		}

		if !exists {
			return candidate, nil
		}
	}

	return "", fmt.Errorf("promoter: could not find unique scholarship slug after %d attempts", maxSlugAttempts)
}

// ---------------------------------------------------------------------------
// Misc helpers
// ---------------------------------------------------------------------------

func ptr[T any](v T) *T { return &v }

func emptyJSONObject() []byte { return []byte("{}") }

func uuidToPg(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}

func pgToUUID(id pgtype.UUID) uuid.UUID {
	if !id.Valid {
		return uuid.Nil
	}

	return uuid.UUID(id.Bytes)
}

// isNotFound reports whether err is a pgx no-rows error. We avoid importing
// pgx directly here by matching the error message, keeping the promoter
// package decoupled from the driver for mock-based tests.
func isNotFound(err error) bool {
	if err == nil {
		return false
	}

	msg := err.Error()

	return strings.Contains(msg, "no rows in result set")
}

// scholarshipFieldValues serializes the extraction into contents.field_values
// JSONB, aliasing intel-schema keys onto the guide_scholarship_fields
// vocabulary so the same values hydrate comparison matrix cells and the
// guide-sync projection under the canonical guide keys (§30 Sub-spec 5).
// Aliases never clobber a key the extraction already carries.
func scholarshipFieldValues(ext extractor.Extraction) []byte {
	raw := extractedFieldValues(ext)

	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || len(m) == 0 {
		return raw
	}

	alias := func(from, to string) {
		if v, ok := m[from]; ok && v != nil {
			if _, exists := m[to]; !exists {
				m[to] = v
			}
		}
	}

	alias("deadline", "application_deadline")
	alias("application_url", "application_link")
	alias("degree_level", "level_of_study")
	alias("eligible_countries", "countries_eligible")
	alias("university", "provider_institution")
	alias("title", "scholarship_name")

	if f, ok := m["funding"].(map[string]any); ok {
		if _, exists := m["award_amount_usd"]; !exists {
			if v, ok := f["award_amount_usd"]; ok && v != nil {
				m["award_amount_usd"] = v
			}
		}
		if _, exists := m["is_renewable"]; !exists {
			if v, ok := f["is_renewable"]; ok && v != nil {
				m["is_renewable"] = v
			}
		}
		if _, exists := m["coverage"]; !exists {
			if v, ok := f["coverage"]; ok && v != nil {
				m["coverage"] = v
			}
		}
	}

	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}

	return out
}
