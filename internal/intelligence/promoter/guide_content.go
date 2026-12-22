package promoter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/extriple"
	"github.com/jedafe/japa/internal/intelligence/reviewerctx"
)

// use content package to avoid unused import in the create path.
var _ = content.Slugify

// extractedFieldValues flattens a validated extraction to a {name: value}
// map for contents.field_values — the structured-data column guide types
// render from (spec: "all structured data in custom_field_values"). Null
// fields are omitted so only evidence-backed values persist. Prior code
// wrote '{}' — every extracted schema field was lost on promote.
func extractedFieldValues(ext extractor.Extraction) []byte {
	out := make(map[string]any, len(ext))
	for name, fe := range ext {
		if strings.HasPrefix(name, "_") {
			continue
		}
		if fe.Value != nil {
			// URL-like fields can become rendered hrefs downstream. Never
			// persist non-http(s) schemes — a hostile feed must not smuggle
			// javascript:/data: into public content through either schema
			// fields or additional facts.
			if !extriple.URLLikeFieldValueSafe(name, fe.Value) {
				continue
			}
			out[name] = fe.Value
		}
	}

	b, err := json.Marshal(out)
	if err != nil || len(out) == 0 {
		return []byte(`{}`)
	}

	return b
}

// GuideContentStore is the persistence surface for the GuideContentPromoter,
// which handles the pure guide content type domains (travel_routes,
// grants, admission, banking, work_career, health_insurance,
// culture_lifestyle, internship, import_export). These domains have no
// standalone projection table —
// the promoter creates a contents row (content_type='guide',
// guide_category=<category>) and the extraction is the projection. The
// intel_record itself carries the confidence/freshness provenance.
type GuideContentStore interface {
	PersonaResolver
	GetIntelRecord(ctx context.Context, id pgtype.UUID) (gen.IntelRecord, error)
	GetIntelSource(ctx context.Context, id pgtype.UUID) (gen.IntelSource, error)
	CreateContent(ctx context.Context, arg gen.CreateContentParams) (gen.CreateContentRow, error)
	TransitionIntelRecordPromoted(ctx context.Context, id, promotedRecordID pgtype.UUID, from string) (bool, error)
	CreateIntelReviewLog(ctx context.Context, arg gen.CreateIntelReviewLogParams) error
	WithTx(ctx context.Context, fn func(GuideContentTxStore) error) error
}

// GuideContentTxStore is the transactional subset.
type GuideContentTxStore interface {
	CreateContent(ctx context.Context, arg gen.CreateContentParams) (gen.CreateContentRow, error)
	GetContentByID(ctx context.Context, id pgtype.UUID) (gen.GetContentByIDRow, error)
	UpdateContent(ctx context.Context, arg gen.UpdateContentParams) (gen.UpdateContentRow, error)
	TransitionIntelRecordPromoted(ctx context.Context, id, promotedRecordID pgtype.UUID, from string) (bool, error)
	CreateIntelReviewLog(ctx context.Context, arg gen.CreateIntelReviewLogParams) error
}

// GuideContentPromoter promotes content-projection intel_records into
// contents rows (content_type='guide', guide_category=<category>). It
// handles the pure guide domains: travel_routes, grants, admission,
// banking, work_career, health_insurance, culture_lifestyle, internship,
// import_export — and, via WithGuideContentType, the 'news' domain which
// promotes to content_type='news' with no guide_category. Each domain
// is a separate promoter instance with a different entityType +
// guideCategory (+ contentType when not 'guide').
//
// On the update path, the promoter re-derives title/body/field_values/
// canonical_url from the extraction and writes them back to the contents
// row while preserving editorial columns (slug, status, images, meta/seo,
// publish stamps). contents has no per-field override tracking, so the
// guard rails are the is_locked flag (locked rows are skipped entirely)
// and the auto_update review log, which records the real field-level diff.
type GuideContentPromoter struct {
	store         GuideContentStore
	authorID      pgtype.UUID
	entityType    string  // e.g. "travel_routes", "grants", ...
	guideCategory string  // e.g. "travel_routes", "grants", ... (empty = none)
	contentType   string  // contents.content_type to write; default "guide"
	aiModel       *string // AI model used for extraction (ADR-088, INTEL-003)
	now           func() time.Time

	seoGuideMinWords   int            // §43 gate for guide rows — wired from seo.sitemap.guide_min_words
	seoContentMinWords int            // §43 fallback for other prose types (news) — seo.sitemap.content_min_words
	composer           *GuideComposer // guide composition (nil disables)
}

// GuideContentPromoterOption configures a GuideContentPromoter.
type GuideContentPromoterOption func(*GuideContentPromoter)

// WithGuideContentClock overrides the clock (tests).
func WithGuideContentClock(fn func() time.Time) GuideContentPromoterOption {
	return func(p *GuideContentPromoter) { p.now = fn }
}

// WithGuideContentAIModel sets the AI model name stamped on created content rows (ADR-088).
func WithGuideContentAIModel(model string) GuideContentPromoterOption {
	return func(p *GuideContentPromoter) { p.aiModel = &model }
}

// WithGuideContentType overrides the contents.content_type written on
// promotion. Used by non-guide domains that still project to a contents row —
// e.g. the 'news' entity_type promotes to content_type='news' so
// extracted articles surface on the source feed and /news/{slug}.
func WithGuideContentType(contentType string) GuideContentPromoterOption {
	return func(p *GuideContentPromoter) { p.contentType = contentType }
}

// WithGuideContentSeoMinWords wires the §43 substance gates used to derive
// seo_indexable on created and refreshed rows — from
// seo.sitemap.guide_min_words / seo.sitemap.content_min_words. Unset values
// fall back to the spec defaults, matching the service-layer derivation.
func WithGuideContentSeoMinWords(guide, fallback int) GuideContentPromoterOption {
	return func(p *GuideContentPromoter) {
		p.seoGuideMinWords = guide
		p.seoContentMinWords = fallback
	}
}

// seoMinWords picks the §43 gate for the row's content type: guides use
// their own key, other prose types (news) the content fallback — the same
// dispatch the service derivation performs.
func (p *GuideContentPromoter) seoMinWords() int {
	if p.contentType == "" || p.contentType == content.TypeGuide {
		if p.seoGuideMinWords > 0 {
			return p.seoGuideMinWords
		}
		return content.DefaultGuideMinWords()
	}
	if p.seoContentMinWords > 0 {
		return p.seoContentMinWords
	}
	return content.DefaultContentMinWords()
}

// WithGuideContentComposer injects the shared composer for guide-mode
// composition — prose body plus structured enrichment in one turn.
func WithGuideContentComposer(c *GuideComposer) GuideContentPromoterOption {
	return func(p *GuideContentPromoter) { p.composer = c }
}

// NewGuideContentPromoter creates a promoter for the given guide content
// type. entityType is the intel_records.entity_type value;
// guideCategory is the contents.guide_category value (they are usually
// the same, e.g. "travel_routes" → "travel_routes"). Pass an empty
// guideCategory with WithGuideContentType for non-guide domains.
func NewGuideContentPromoter(store GuideContentStore, authorID pgtype.UUID, entityType, guideCategory string, opts ...GuideContentPromoterOption) *GuideContentPromoter {
	p := &GuideContentPromoter{store: store, authorID: authorID, entityType: entityType, guideCategory: guideCategory, contentType: defaultComposeContentType, aiModel: ptr("gpt-4o-mini"), now: time.Now}
	for _, opt := range opts {
		opt(p)
	}

	return p
}

// Entity is an exported method.
func (p *GuideContentPromoter) Entity() string { return p.entityType }

// Promote is an exported method.
func (p *GuideContentPromoter) Promote(ctx context.Context, recordID uuid.UUID) (PromoteResult, error) {
	pgID := uuidToPg(recordID)

	record, err := p.store.GetIntelRecord(ctx, pgID)
	if err != nil {
		return PromoteResult{}, fmt.Errorf("promoter: load intel record: %w", err)
	}

	if err := ensurePromotableIntelRecord(record); err != nil {
		return PromoteResult{}, err
	}

	if record.EntityType != p.entityType {
		return PromoteResult{}, fmt.Errorf("promoter: intel record entity_type %q != %q", record.EntityType, p.entityType)
	}

	ext, err := parseExtraction(record.Extracted)
	if err != nil {
		return PromoteResult{}, fmt.Errorf("promoter: parse extracted: %w", err)
	}

	source, err := p.store.GetIntelSource(ctx, record.SourceID)
	if err != nil {
		return PromoteResult{}, fmt.Errorf("promoter: load intel source: %w", err)
	}

	// High-quality composition (operator directive 2026-12-21): one synthesis
	// turn over the multi-page source corpus produces the comprehensive
	// reader-facing body plus the structured supplement/facts enrichment in
	// the same turn. This applies to every contents-backed projection —
	// guides, news briefs, syndicated articles, and events alike — because
	// the deterministic extraction serialization is evidence for editors,
	// not reader-facing copy. Marker semantics match the shared skeleton:
	// present = already composed, re-crawl wipes = recompose. Capacity
	// saturation propagates as retryable so a busy cli never silently pins
	// the thin stub.
	composed := ComposeResult{}
	composeSucceeded := false
	composeAttempted := false

	var composeFailure error

	if p.composer != nil && !hasCompositionMarker(ext) {
		composeAttempted = true

		composedResult, enriched, composeErr := p.composeGuide(ctx, source, record, ext)
		if composeErr != nil {
			if errors.Is(composeErr, ai.ErrCliBusy) {
				return PromoteResult{}, fmt.Errorf("promoter: composition capacity: %w", composeErr)
			}

			composeFailure = composeErr
			slog.Warn("promoter: guide composition failed — published bodies are preserved; new published projections wait for retry",
				"entity_type", record.EntityType, "record", recordID, "error", composeErr)
		} else {
			composed = composedResult
			ext = enriched
			composeSucceeded = true
		}
	}

	// A new guide-content projection is born published by contract. If the
	// composing turn was required but failed, there is no honest public body
	// to publish; fail the promotion so Asynq retries instead of silently
	// shipping the thin deterministic substitution body. Existing published
	// rows take the update path below, where their prose is preserved while
	// structured fields can still refresh.
	_, humanApproved := reviewerctx.ReviewerFromContext(ctx)
	if composeAttempted && composed.Body == "" && !record.PromotedRecordID.Valid && !humanApproved {
		return PromoteResult{}, fmt.Errorf("promoter: guide composition unavailable for new published projection: %w", composeFailure)
	}

	// For guide content types, the promoted_record_id on the intel_record
	// points to the contents row ID. If it's already set, this is an
	// update; otherwise it's a create.
	var result PromoteResult
	if record.PromotedRecordID.Valid {
		result, err = p.guideUpdatePath(ctx, record, source, ext, composed)
	} else {
		result, err = p.guideCreatePath(ctx, record, source, ext, composed)
	}

	// The write-back lands only after the projection commits. Prose-path
	// ordering is the inverse of the structured skeleton's: the composed
	// body does not ride the write-back, so persisting the marker before
	// the projection would let a projection failure strand the row — the
	// retry would skip composition and pin the deterministic body. Writing
	// back after success keeps every failure mode self-healing: a lost
	// write-back simply means the next promote composes again.
	if err == nil && composeSucceeded {
		if wb, ok := p.store.(extractionWritebacker); ok {
			if writeErr := writeBackEnrichedExtraction(ctx, wb, record, ext); writeErr != nil {
				slog.Warn("promoter: enrichment write-back failed — enrichment is projection-only",
					"record", recordID, "error", writeErr)
			}
		}
	}

	return result, err
}

// composeGuide runs the guide-mode composition turn and merges the result
// into a copy of the extraction — supplement and facts fill-empty, marker
// stamped — returning the composed prose body alongside.
func (p *GuideContentPromoter) composeGuide(ctx context.Context, source gen.IntelSource, record gen.IntelRecord, ext extractor.Extraction) (ComposeResult, extractor.Extraction, error) {
	schema, ok := schemas.ForEntityType(record.EntityType)
	if !ok {
		return ComposeResult{}, nil, fmt.Errorf("composer: no schema registered for entity type %q", record.EntityType)
	}

	composed, err := p.composer.Compose(ctx, ComposeInput{
		EntityType:    record.EntityType,
		ContentType:   p.contentType,
		GuideCategory: p.guideCategory,
		Title:         guideTitle(ext, source),
		Extraction:    ext,
		SourceID:      source.ID.String(),
		SourceURL:     ComposeResearchURL(source.SourceUrl, ext),
		SourceName:    source.Name,
		Schema:        schema,
	})
	if err != nil {
		return ComposeResult{}, nil, err
	}

	merged := make(extractor.Extraction, len(ext)+len(composed.Supplement)+len(composed.Facts)+1)
	for k, v := range ext {
		merged[k] = v
	}
	merged = mergeSupplementFillEmpty(merged, composed.Supplement)
	merged = mergeFactsFillEmpty(merged, composed.Facts)
	merged[compositionMarkerKey] = compositionMarker(defaultComposeContentType, composed.Passages, time.Now(), composed.Outline)

	return composed, merged, nil
}

func (p *GuideContentPromoter) guideCreatePath(ctx context.Context, record gen.IntelRecord, source gen.IntelSource, ext extractor.Extraction, composed ComposeResult) (PromoteResult, error) {
	title := guideTitle(ext, source)
	contentParams := p.buildCreateContentParams(ctx, record, source, ext, title, composed)

	var result PromoteResult

	err := p.store.WithTx(ctx, func(tx GuideContentTxStore) error {
		contentRow, err := tx.CreateContent(ctx, contentParams)
		if err != nil {
			return fmt.Errorf("promoter: create guide content: %w", err)
		}

		if err := syncCreateMediaRefs(ctx, tx, contentRow); err != nil {
			return fmt.Errorf("promoter: sync media fields: %w", err)
		}

		if err := transitionIntelRecordPromotedForPromotion(ctx, tx, record, contentRow.ID); err != nil {
			return fmt.Errorf("promoter: mark intel record promoted: %w", err)
		}

		result = PromoteResult{DomainID: pgToUUID(contentRow.ID), ContentID: pgToUUID(contentRow.ID), Action: ActionCreated}

		return nil
	})

	return result, err
}

// guideTitle resolves the extraction title, falling back to the source name.
func guideTitle(ext extractor.Extraction, source gen.IntelSource) string {
	title := stringField(ext, "title")
	if title == "" {
		title = source.Name
	}

	return title
}

// buildCreateContentParams assembles the contents-row insert for a guide
// promotion — shared by the create path and the update path's
// recreate-when-missing branch.
func (p *GuideContentPromoter) buildCreateContentParams(ctx context.Context, record gen.IntelRecord, source gen.IntelSource, ext extractor.Extraction, title string, composed ComposeResult) gen.CreateContentParams {
	body := p.bodyFromExtraction(ext, title)
	if composed.Body != "" {
		body = composed.Body
	}
	hash := content.ComputeContentHash(body)
	// Prefer the extraction's own article link (news schema carries
	// article_url — the per-item URL is a better canonical than the feed
	// URL); fall back to the source URL when absent.
	canonicalURL := source.SourceUrl
	if u := httpURLField(ext, "article_url"); u != "" {
		canonicalURL = u
	}

	// guide_category only applies to the 'guide' content type; other
	// content-projection domains (e.g. news) leave it NULL.
	var guideCategory *string
	if p.guideCategory != "" {
		guideCategory = &p.guideCategory
	}

	params := gen.CreateContentParams{
		AuthorID:     resolveAuthorID(ctx, p.store, source, p.authorID),
		FieldValues:  extractedFieldValues(ext),
		ContentType:  p.contentType,
		Title:        title,
		Slug:         content.Slugify(title),
		Body:         body,
		BodyHtml:     p.guideBodyHTML(ext, body, composed.Body),
		ContentHash:  &hash,
		CanonicalUrl: &canonicalURL,
		Status:       "published",
		Visibility:   "public",
		// §43 derivation — machine rows obey the same substance gate as
		// editorial ones; thin extractions stay out of the index.
		SeoIndexable:    content.ProseSeoIndexable(statusPublished, "public", body, p.seoMinWords()),
		ReadTimeMinutes: content.ComputeReadTime(body),
		GuideCategory:   guideCategory,
		PublishAt:       pgtype.Timestamptz{Time: p.now(), Valid: true},
		PublishedAt:     pgtype.Timestamptz{Time: p.now(), Valid: true},
		AiGenerated:     true,      // ADR-088: mark as AI-generated (INTEL-003)
		AiModel:         p.aiModel, // from intel.extraction_model system setting
		AiGeneratedAt:   pgtype.Timestamptz{Time: p.now(), Valid: true},
		IntelSourceID:   source.ID,
		IntelRecordID:   record.ID,
	}
	applyComposePresentationCreate(&params, composed)

	// INTEL-026 fix: stamp hitl_reviewed_by when a human approved the record.
	if reviewerID, ok := reviewerctx.ReviewerFromContext(ctx); ok {
		params.HitlReviewedBy = reviewerID
		params.HitlReviewedAt = pgtype.Timestamptz{Time: p.now(), Valid: true}
	}

	return params
}

//nolint:gocyclo,funlen // update orchestration keeps recreate/lock/preserve/diff transaction branches explicit.
func (p *GuideContentPromoter) guideUpdatePath(ctx context.Context, record gen.IntelRecord, source gen.IntelSource, ext extractor.Extraction, composed ComposeResult) (PromoteResult, error) {
	title := guideTitle(ext, source)
	body := p.bodyFromExtraction(ext, title)
	if composed.Body != "" {
		body = composed.Body
	}
	hash := content.ComputeContentHash(body)
	fieldValues := extractedFieldValues(ext)
	canonicalURL := source.SourceUrl
	if u := httpURLField(ext, "article_url"); u != "" {
		canonicalURL = u
	}

	var result PromoteResult

	err := p.store.WithTx(ctx, func(tx GuideContentTxStore) error {
		existing, gerr := tx.GetContentByID(ctx, record.PromotedRecordID)
		if errors.Is(gerr, pgx.ErrNoRows) {
			// The promoted contents row was deleted — recreate it so the
			// record still resolves to a live contents row.
			created, cerr := tx.CreateContent(ctx, p.buildCreateContentParams(ctx, record, source, ext, title, composed))
			if cerr != nil {
				return fmt.Errorf("promoter: recreate guide content: %w", cerr)
			}

			if err := syncCreateMediaRefs(ctx, tx, created); err != nil {
				return fmt.Errorf("promoter: sync media fields: %w", err)
			}

			if err := transitionIntelRecordPromotedForPromotion(ctx, tx, record, created.ID); err != nil {
				return fmt.Errorf("promoter: mark intel record promoted: %w", err)
			}

			result = PromoteResult{DomainID: pgToUUID(created.ID), ContentID: pgToUUID(created.ID), Action: ActionCreated}

			return nil
		}

		if gerr != nil {
			return fmt.Errorf("promoter: load guide content: %w", gerr)
		}

		// An editor-locked row is never auto-updated — the lock is the
		// moderation surface's "human owns this content" marker (there is
		// no per-field override tracking on contents).
		if existing.IsLocked {
			note := "auto_update skipped: contents row is editor-locked"
			if lerr := tx.CreateIntelReviewLog(ctx, gen.CreateIntelReviewLogParams{
				IntelRecordID: record.ID,
				ActorUserID:   p.authorID,
				Action:        "auto_update",
				FieldChanges:  []byte(`[]`),
				Note:          &note,
			}); lerr != nil {
				return fmt.Errorf("promoter: write lock-skip review log: %w", lerr)
			}

			result = PromoteResult{DomainID: pgToUUID(existing.ID), ContentID: pgToUUID(existing.ID), Action: ActionVerified}

			return nil
		}

		if p.composer != nil && composed.Body == "" {
			// The composer, when enabled, is the only machine license to
			// rewrite prose. A failed recomposition must not overwrite an
			// existing composed or human-edited public body with the thin
			// deterministic field list; the missing marker keeps a later
			// retry eligible while structured field_values still refresh.
			body = existing.Body
			hash = content.ComputeContentHash(body)
		}

		// A re-crawl that yields no evidence-backed fields must not wipe the
		// existing projection — a sparse page would otherwise blank every
		// previously-extracted field. Preserve the current projection and
		// drop it from the diff.
		updateFieldValues := fieldValues
		if len(fieldValues) <= 2 {
			updateFieldValues = existing.FieldValues
		}

		changes, changed := diffGuideContent(existing, title, body, updateFieldValues, canonicalURL)
		params := buildContentUpdateParams(existing, title, existing.Slug, body, hash, p.seoMinWords())
		presentationChanges, presentationChanged := applyComposePresentationUpdate(&params, existing, composed)
		changes = append(changes, presentationChanges...)

		changed = append(changed, presentationChanged...)
		if len(changed) == 0 {
			result = PromoteResult{DomainID: pgToUUID(existing.ID), ContentID: pgToUUID(existing.ID), Action: ActionVerified}

			return nil
		}

		if p.contentType == content.TypeNews && composed.Body == "" {
			// The deterministic news projection has its own structured HTML
			// rendering. A composed body is markdown, though — replacing its
			// goldmark/FAQ-aware rendering with the deterministic projection
			// would make the stored body and the public body_html diverge.
			params.BodyHtml = p.bodyHTMLFromExtraction(ext, body)
		}
		params.FieldValues = updateFieldValues
		params.CanonicalUrl = &canonicalURL
		params.AiGeneratedAt = pgtype.Timestamptz{Time: p.now(), Valid: true}
		if strings.TrimSpace(composed.Model) == "" && blankStringPtr(existing.AiModel) {
			params.AiModel = p.aiModel
		}

		updated, uerr := tx.UpdateContent(ctx, params)
		if uerr != nil {
			return fmt.Errorf("promoter: update guide content: %w", uerr)
		}

		if err := syncUpdateMediaRefs(ctx, tx, updated); err != nil {
			return fmt.Errorf("promoter: sync media fields: %w", err)
		}

		changesJSON, merr := json.Marshal(changes)
		if merr != nil {
			return fmt.Errorf("promoter: marshal field changes: %w", merr)
		}

		note := noteAutoRecrawl
		if lerr := tx.CreateIntelReviewLog(ctx, gen.CreateIntelReviewLogParams{
			IntelRecordID: record.ID,
			ActorUserID:   p.authorID,
			Action:        "auto_update",
			FieldChanges:  changesJSON,
			Note:          &note,
		}); lerr != nil {
			return fmt.Errorf("promoter: write auto_update review log: %w", lerr)
		}

		result = PromoteResult{
			DomainID:      pgToUUID(existing.ID),
			ContentID:     pgToUUID(existing.ID),
			Action:        ActionUpdated,
			ChangedFields: changed,
		}

		return nil
	})

	return result, err
}

// diffGuideContent computes the real extraction-owned field diff between
// the live contents row and the re-derived extraction — the auto_update
// review log records these, not placeholders.
func diffGuideContent(existing gen.GetContentByIDRow, title, body string, fieldValues []byte, canonicalURL string) ([]fieldChange, []string) {
	changes := []fieldChange{}
	changed := []string{}

	if existing.Title != title {
		changes = append(changes, fieldChange{Field: fieldTitle, From: existing.Title, To: title})
		changed = append(changed, fieldTitle)
	}

	if existing.Body != body {
		changes = append(changes, fieldChange{Field: "body", From: fmt.Sprintf("%d chars", len(existing.Body)), To: fmt.Sprintf("%d chars", len(body))})
		changed = append(changed, "body")
	}

	// field_values is the projection for guide types — diff per key so the
	// review log names the field that moved, not a blob.
	changes, changed = diffFieldValues(existing.FieldValues, fieldValues, changes, changed)

	existingCanonical := ""
	if existing.CanonicalUrl != nil {
		existingCanonical = *existing.CanonicalUrl
	}

	if existingCanonical != canonicalURL {
		changes = append(changes, fieldChange{Field: "canonical_url", From: existingCanonical, To: canonicalURL})
		changed = append(changed, "canonical_url")
	}

	return changes, changed
}

// diffFieldValues appends one fieldChange per differing top-level key in
// contents.field_values ({name: value} map written by extractedFieldValues).
// Capped at 20 entries so a wholesale rewrite doesn't bloat the log row.
func diffFieldValues(oldJSON, newJSON []byte, changes []fieldChange, changed []string) ([]fieldChange, []string) {
	var oldMap, newMap map[string]any

	_ = json.Unmarshal(oldJSON, &oldMap)
	_ = json.Unmarshal(newJSON, &newMap)

	if len(oldMap) == 0 && len(newMap) == 0 {
		return changes, changed
	}

	keys := map[string]struct{}{}
	for k := range oldMap {
		keys[k] = struct{}{}
	}

	for k := range newMap {
		keys[k] = struct{}{}
	}

	sortedKeys := make([]string, 0, len(keys))
	for k := range keys {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)

	diffed := 0

	for _, k := range sortedKeys {
		oldV, okOld := oldMap[k]
		newV, okNew := newMap[k]

		if okOld && okNew {
			oldB, _ := json.Marshal(oldV)
			newB, _ := json.Marshal(newV)
			if string(oldB) == string(newB) {
				continue
			}
		}

		if diffed >= 20 {
			break
		}

		changes = append(changes, fieldChange{Field: "field_values." + k, From: oldV, To: newV})
		diffed++
	}

	if diffed > 0 {
		changed = append(changed, "field_values")
	}

	return changes, changed
}

// bodyFromExtraction picks the user-facing plain-text projection for the
// promoted content type. Guide domains historically serialize every extracted
// key so reviewers can trace the projection; news is a reading surface, so it
// gets an article-shaped summary + key-points body instead of a raw JSON
// debug dump.
func (p *GuideContentPromoter) bodyFromExtraction(ext extractor.Extraction, title string) string {
	if p.contentType == content.TypeNews {
		return newsBodyFromExtraction(ext, title)
	}

	return guideBodyFromExtraction(ext, title)
}

// bodyHTMLFromExtraction renders the matching HTML projection. News writes
// real paragraphs and a bullet list; other guide projections keep the legacy
// single-paragraph serialization.
// guideBodyHTML picks the HTML projection for a created row: composed
// markdown renders through the canonical goldmark pipeline, deterministic
// plain-text bodies keep the legacy escaping.
func (p *GuideContentPromoter) guideBodyHTML(ext extractor.Extraction, body, composedBody string) string {
	if composedBody != "" {
		return content.RenderBodyHTML(body)
	}

	return p.bodyHTMLFromExtraction(ext, body)
}

func (p *GuideContentPromoter) bodyHTMLFromExtraction(ext extractor.Extraction, body string) string {
	if p.contentType == content.TypeNews {
		return newsBodyHTMLFromExtraction(ext, body)
	}

	return "<p>" + html.EscapeString(body) + "</p>"
}

// httpURLField returns a validated http(s) extraction URL, or "" when the
// model/feed supplied a missing, malformed, or dangerous-scheme value.
func httpURLField(ext extractor.Extraction, key string) string {
	u := stringField(ext, key)
	if !isValidHTTPURL(u) {
		return ""
	}
	return u
}

func isValidHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && u.Host != "" && (u.Scheme == schemeHTTP || u.Scheme == schemeHTTPS)
}

// extractionStrings returns a trimmed string slice for text_array /
// country_array extraction fields. The extractor normally validates these
// into []any, but accepting []string keeps the projection tolerant of older
// rows and unit-test fixtures.
func extractionStrings(ext extractor.Extraction, key string) []string {
	f, ok := ext[key]
	if !ok || f.Value == nil {
		return nil
	}

	var raw []any
	switch v := f.Value.(type) {
	case []any:
		raw = v
	case []string:
		raw = make([]any, 0, len(v))
		for _, s := range v {
			raw = append(raw, s)
		}
	case string:
		if strings.TrimSpace(v) != "" {
			raw = []any{v}
		}
	}

	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, item := range raw {
		s, ok := item.(string)
		if !ok {
			continue
		}
		s = strings.TrimSpace(s)
		if s == "" || seen[strings.ToLower(s)] {
			continue
		}
		seen[strings.ToLower(s)] = true
		out = append(out, s)
	}

	return out
}

// newsBodyFromExtraction renders the news schema as article copy rather than
// exposing extraction internals. Summary leads, key points follow as readable
// lines, and sparse records fall back to the generic projection so a real
// extraction never produces an empty contents.body.
func newsBodyFromExtraction(ext extractor.Extraction, title string) string {
	var parts []string
	if summary := stringField(ext, "summary"); summary != "" {
		parts = append(parts, summary)
	}

	if points := extractionStrings(ext, "key_points"); len(points) > 0 {
		parts = append(parts, "Key points:\n- "+strings.Join(points, "\n- "))
	}

	if len(parts) > 0 {
		return strings.Join(parts, "\n\n")
	}

	// Sparse extraction fallback — keeps the row substantive and preserves
	// the old evidence trail when the feed item carried no summary/key points.
	return guideBodyFromExtraction(ext, title)
}

// newsBodyHTMLFromExtraction renders semantic HTML for the news projection.
// When the sparse fallback was used, the plain body is still wrapped safely
// paragraph-by-paragraph rather than embedded as raw extraction JSON.
func newsBodyHTMLFromExtraction(ext extractor.Extraction, fallbackBody string) string {
	var b strings.Builder
	if summary := stringField(ext, "summary"); summary != "" {
		b.WriteString("<p>" + html.EscapeString(summary) + "</p>")
	}

	if points := extractionStrings(ext, "key_points"); len(points) > 0 {
		b.WriteString("<ul>")
		for _, point := range points {
			b.WriteString("<li>" + html.EscapeString(point) + "</li>")
		}
		b.WriteString("</ul>")
	}

	if b.Len() > 0 {
		return b.String()
	}

	paras := strings.Split(strings.TrimSpace(fallbackBody), "\n\n")
	for i, para := range paras {
		escaped := html.EscapeString(para)
		escaped = strings.ReplaceAll(escaped, "\n", "<br>")
		paras[i] = "<p>" + escaped + "</p>"
	}
	return strings.Join(paras, "")
}

// guideBodyFromExtraction serializes the extraction as a JSON body for
// the contents row. The guide content types store structured data in
// custom_field_values, so the body is a human-readable summary plus the
// JSON extraction for downstream consumers.
func guideBodyFromExtraction(ext extractor.Extraction, title string) string {
	// Build a readable body from the extraction fields. Keys are sorted so
	// the same extraction always serializes identically — an unordered map
	// walk would produce a new content_hash on every re-crawl and trigger
	// a spurious auto_update diff on the update path.
	body := title + "\n\n"

	keys := make([]string, 0, len(ext))
	for key := range ext {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		field := ext[key]
		if field.Value == nil {
			continue
		}

		valBytes, _ := json.Marshal(field.Value)
		body += fmt.Sprintf("- %s: %s\n", key, string(valBytes))
	}

	return body
}
