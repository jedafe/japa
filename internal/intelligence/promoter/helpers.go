// Package promoter — shared extraction field accessors and comparison
// helpers used by all domain promoters. Extracted from scholarship.go so
// each domain promoter (job, visa, housing, remittance, cost_of_living,
// and the 7 guide content types) can reuse them without duplication.
package promoter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
)

// PersonaResolver is the minimal interface a promoter store needs to resolve
// an AI persona's backing user_id. All promoter Store interfaces embed this
// so the createPath can resolve the source's persona → author_id.
type PersonaResolver interface {
	GetPersonaUserID(ctx context.Context, personaID pgtype.UUID) (pgtype.UUID, error)
}

// resolveAuthorID resolves the author_id for a promoted content row. If the
// source has a persona_id, it looks up the persona's backing user_id and
// uses that as the author. If the persona lookup fails or the source has no
// persona, it falls back to the promoter's default authorID. This fixes the
// FK violation where a default platform UUID was incorrectly used as contents.author_id.
func resolveAuthorID(ctx context.Context, resolver PersonaResolver, source gen.IntelSource, fallbackAuthorID pgtype.UUID) pgtype.UUID {
	if !source.PersonaID.Valid {
		return fallbackAuthorID
	}

	userID, err := resolver.GetPersonaUserID(ctx, source.PersonaID)
	if err != nil || !userID.Valid {
		slog.Warn("promoter: persona user_id lookup failed, using fallback author",
			"persona_id", source.PersonaID.String(),
			"error", err)

		return fallbackAuthorID
	}

	return userID
}

// applyComposePresentationCreate fills machine-generated SEO and feature-image
// fields on a new contents row. These are presentation metadata, not editorial
// truth: they come only from a successful composition result and remain empty
// when image/SEO enrichment degraded.
func applyComposePresentationCreate(params *gen.CreateContentParams, composed ComposeResult) {
	if params == nil {
		return
	}

	if strings.TrimSpace(composed.MetaTitle) != "" {
		params.MetaTitle = ptr(strings.TrimSpace(composed.MetaTitle))
	}

	if strings.TrimSpace(composed.MetaDescription) != "" {
		params.MetaDescription = ptr(strings.TrimSpace(composed.MetaDescription))
	}

	if composed.FeaturedImageID.Valid {
		params.FeaturedImageID = composed.FeaturedImageID
	}

	if strings.TrimSpace(composed.Model) != "" {
		params.AiModel = ptr(strings.TrimSpace(composed.Model))
	}
}

// applyComposePresentationUpdate fills only empty SEO/image fields on an
// existing contents row. Non-empty stored values are editorially significant
// even when they originally came from an earlier machine draft, so refresh
// never overwrites them. It returns review-log-shaped changes for callers that
// already track content diffs.
func applyComposePresentationUpdate(params *gen.UpdateContentParams, existing gen.GetContentByIDRow, composed ComposeResult) ([]fieldChange, []string) {
	if params == nil {
		return nil, nil
	}

	var (
		changes []fieldChange
		changed []string
	)

	if blankStringPtr(existing.MetaTitle) && strings.TrimSpace(composed.MetaTitle) != "" {
		value := strings.TrimSpace(composed.MetaTitle)
		params.MetaTitle = ptr(value)
		changes = append(changes, fieldChange{Field: "meta_title", From: "", To: value})
		changed = append(changed, "meta_title")
	}

	if blankStringPtr(existing.MetaDescription) && strings.TrimSpace(composed.MetaDescription) != "" {
		value := strings.TrimSpace(composed.MetaDescription)
		params.MetaDescription = ptr(value)
		changes = append(changes, fieldChange{Field: "meta_description", From: "", To: value})
		changed = append(changed, "meta_description")
	}

	if !existing.FeaturedImageID.Valid && composed.FeaturedImageID.Valid {
		params.FeaturedImageID = composed.FeaturedImageID
		changes = append(changes, fieldChange{Field: "featured_image_id", From: "", To: composed.FeaturedImageID.String()})
		changed = append(changed, "featured_image_id")
	}

	if strings.TrimSpace(composed.Model) != "" {
		params.AiModel = ptr(strings.TrimSpace(composed.Model))
	}

	return changes, changed
}

func blankStringPtr(value *string) bool {
	return value == nil || strings.TrimSpace(*value) == ""
}

// parseExtractionShared decodes the raw extracted JSON blob into an
// extractor.Extraction map. Shared across all domain promoters.
// Handles both the current format ({field: {value, confidence, evidence}})
// and the legacy format ({field: "plain string value"}) by wrapping bare
// values into FieldExtraction{Value: v}.
func parseExtractionShared(raw []byte) (extractor.Extraction, error) {
	if len(raw) == 0 {
		return extractor.Extraction{}, nil
	}

	var ext extractor.Extraction
	if err := json.Unmarshal(raw, &ext); err == nil {
		return ext, nil
	}
	// Fallback: try legacy format where values are plain strings/scalars
	// instead of {value, confidence, evidence} objects.
	var legacy map[string]json.RawMessage
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return nil, fmt.Errorf("parse extraction: %w", err)
	}

	ext = make(extractor.Extraction, len(legacy))

	for k, rawVal := range legacy {
		var fe extractor.FieldExtraction
		if err := json.Unmarshal(rawVal, &fe); err == nil && fe.Value != nil {
			ext[k] = fe
			continue
		}
		// Bare scalar — wrap it.
		var scalar any
		if err := json.Unmarshal(rawVal, &scalar); err != nil {
			continue
		}

		ext[k] = extractor.FieldExtraction{Value: scalar, Confidence: 0.5}
	}

	return ext, nil
}

// ---------------------------------------------------------------------------
// Comparison helpers (shared)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Editorial overrides + review log helpers (shared)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Misc helpers (shared)
// ---------------------------------------------------------------------------

// intelReader is the minimal read interface every domain promoter store
// exposes for the Promote skeleton: loading the intel record and its source.
// The concrete per-domain Store interfaces all embed these methods.
type intelReader interface {
	GetIntelRecord(ctx context.Context, id pgtype.UUID) (gen.IntelRecord, error)
	GetIntelSource(ctx context.Context, id pgtype.UUID) (gen.IntelSource, error)
}

// domainPromoteOps carries the per-domain closures and labels for the shared
// Promote skeleton. E is the domain projection row type.
type domainPromoteOps[E any] struct {
	entityType  string
	notErr      error
	loadLabel   string
	composer    *GuideComposer // nil disables structured-enrichment composition
	getExisting func(ctx context.Context, pgID pgtype.UUID) (E, error)
	createPath  func(ctx context.Context, record gen.IntelRecord, source gen.IntelSource, ext extractor.Extraction) (PromoteResult, error)
	updatePath  func(ctx context.Context, record gen.IntelRecord, existing E, ext extractor.Extraction) (PromoteResult, error)
}

// extractionWritebacker is the write-back surface the enrichment step needs.
// The concrete stores satisfy it; test mocks that do not simply skip
// persistence (the in-memory enrichment still drives projection either way).
type extractionWritebacker interface {
	UpdateIntelRecordEnrichedExtraction(ctx context.Context, arg gen.UpdateIntelRecordEnrichedExtractionParams) error
}

// enrichExtractionViaComposition runs one enrich-mode composition turn and
// merges the result into a copy of the extraction: schema supplement and
// additional facts fill-empty, then the composition marker stamps provenance.
// The input extraction is never mutated — the caller swaps the reference.
func enrichExtractionViaComposition(ctx context.Context, composer *GuideComposer, source gen.IntelSource, record gen.IntelRecord, ext extractor.Extraction) (extractor.Extraction, error) {
	schema, ok := schemas.ForEntityType(record.EntityType)
	if !ok {
		return nil, fmt.Errorf("composer: no schema registered for entity type %q", record.EntityType)
	}

	// Schemas name their identity field differently — title for most,
	// course_title for university courses, and so on. Probe the common
	// shapes before falling back to the source name: the title drives
	// title-aware link boosting in the context builder, so specificity
	// here decides which detail pages the turn actually reads.
	title := ""
	for _, key := range []string{"title", "course_title", "name", "org_name", "job_title", "profession_name"} {
		if v := stringField(ext, key); v != "" {
			title = v
			break
		}
	}
	if title == "" {
		title = source.Name
	}

	composed, err := composer.ComposeEnrich(ctx, ComposeInput{
		EntityType: record.EntityType,
		Title:      title,
		Extraction: ext,
		SourceID:   source.ID.String(),
		SourceURL:  ComposeResearchURL(source.SourceUrl, ext),
		SourceName: source.Name,
		Schema:     schema,
	})
	if err != nil {
		return nil, err
	}

	// Copy-on-merge: callers upstream may hold the original reference.
	merged := make(extractor.Extraction, len(ext)+len(composed.Supplement)+len(composed.Facts)+1)
	for k, v := range ext {
		merged[k] = v
	}
	merged = mergeSupplementFillEmpty(merged, composed.Supplement)
	merged = mergeFactsFillEmpty(merged, composed.Facts)
	merged[compositionMarkerKey] = compositionMarker("enrich", composed.Passages, time.Now())

	return merged, nil
}

// writeBackEnrichedExtraction persists the enriched payload onto the intel
// record. The query deliberately does NOT advance pipeline_generation:
// enrichment is additive machine data over the same extraction snapshot, so
// pipeline edges carrying the extraction-time generation remain valid — a
// bump would stale-skip the very retries that must complete the projection.
func writeBackEnrichedExtraction(ctx context.Context, wb extractionWritebacker, record gen.IntelRecord, ext extractor.Extraction) error {
	payload, err := json.Marshal(ext)
	if err != nil {
		return fmt.Errorf("promoter: marshal enriched extraction: %w", err)
	}

	if err := wb.UpdateIntelRecordEnrichedExtraction(ctx, gen.UpdateIntelRecordEnrichedExtractionParams{
		ID:        record.ID,
		Extracted: payload,
	}); err != nil {
		return fmt.Errorf("promoter: write back enriched extraction: %w", err)
	}

	return nil
}

// promoteDomain is the shared Promote skeleton for the domain promoters:
// load the intel record, verify the entity type, parse the extraction, load
// the source, then dispatch to the create or update path depending on whether
// a projection row already exists for this intel record.
func promoteDomain[E any](ctx context.Context, store intelReader, recordID uuid.UUID, ops domainPromoteOps[E]) (PromoteResult, error) {
	pgID := uuidToPg(recordID)

	record, err := store.GetIntelRecord(ctx, pgID)
	if err != nil {
		return PromoteResult{}, fmt.Errorf("promoter: load intel record: %w", err)
	}

	if err := ensurePromotableIntelRecord(record); err != nil {
		return PromoteResult{}, err
	}

	if record.EntityType != ops.entityType {
		return PromoteResult{}, ops.notErr
	}

	ext, err := parseExtraction(record.Extracted)
	if err != nil {
		return PromoteResult{}, fmt.Errorf("promoter: parse extracted: %w", err)
	}

	source, err := store.GetIntelSource(ctx, record.SourceID)
	if err != nil {
		return PromoteResult{}, fmt.Errorf("promoter: load intel source: %w", err)
	}

	// Structured-enrichment composition (operator directive 2026-12-21): the
	// landing-page extraction only evidences what one captured page states —
	// the multi-page corpus almost always carries more schema fields plus the
	// reader-relevant facts no schema declares. One bounded enrich-mode turn
	// fills both, the merged payload drives projection in-memory here, and
	// the write-back persists it onto the intel record so every downstream
	// consumer (Studio guide generation, admin views) reads the enriched
	// truth. The _compose marker is the recompose trigger: present = skip,
	// and re-crawls wipe it wholesale, so extraction advances re-enrich
	// naturally. Capacity saturation propagates as a retryable failure — a
	// busy cli must never silently pin the sparse extraction.
	if ops.composer != nil && !hasCompositionMarker(ext) {
		enriched, enrichErr := enrichExtractionViaComposition(ctx, ops.composer, source, record, ext)
		if enrichErr != nil {
			if errors.Is(enrichErr, ai.ErrCliBusy) {
				return PromoteResult{}, fmt.Errorf("promoter: enrichment capacity: %w", enrichErr)
			}
			slog.Warn("promoter: enrichment composition failed — projecting unenriched extraction",
				"entity_type", record.EntityType, "record", recordID, "error", enrichErr)
		} else {
			ext = enriched
			if wb, ok := store.(extractionWritebacker); ok {
				if writeErr := writeBackEnrichedExtraction(ctx, wb, record, ext); writeErr != nil {
					slog.Warn("promoter: enrichment write-back failed — enrichment is projection-only",
						"record", recordID, "error", writeErr)
				}
			}
		}
	}

	// Does a projection row already exist for this intel record? A not-found
	// error means we take the create path; any other error propagates.
	existing, err := ops.getExisting(ctx, pgID)
	if err != nil {
		if isNotFound(err) {
			return ops.createPath(ctx, record, source, ext)
		}

		return PromoteResult{}, fmt.Errorf("promoter: load existing %s: %w", ops.loadLabel, err)
	}

	return ops.updatePath(ctx, record, existing, ext)
}

// ---------------------------------------------------------------------------
// Shared update-path transaction (shared)
// ---------------------------------------------------------------------------

// reviewLogWriter is the subset of every domain TxStore used by the shared
// update-path transaction: writing the auto_update review log.
type reviewLogWriter interface {
	CreateIntelReviewLog(ctx context.Context, arg gen.CreateIntelReviewLogParams) error
}

// domainUpdateTx runs the shared update-path transaction for the domain
// promoters. The caller has already merged the extraction over the existing
// row (respecting editorial overrides), re-stamped freshness on params, and
// produced the changed-field list + JSON for the review log. This helper then
// applies the update atomically: a bare re-stamp when nothing changed, or
// update + auto_update review log in one transaction (BUG-02, §6.2).
// // P is the domain's UpdateXIntelParams type and T its TxStore; update is the
// domain's UpdateXIntel method expression and withTx wraps p.store.WithTx.
func domainUpdateTx[P any, T reviewLogWriter](
	ctx context.Context,
	record gen.IntelRecord,
	authorID pgtype.UUID,
	label string,
	domainID, contentID uuid.UUID,
	params P,
	changed []string,
	changesJSON []byte,
	withTx func(ctx context.Context, fn func(T) error) error,
	update func(tx T, ctx context.Context, p P) error,
) (PromoteResult, error) {
	if len(changed) == 0 {
		// No field-level changes: skip the auto_update log, just re-stamp
		// the row at full freshness.
		if err := withTx(ctx, func(tx T) error { return update(tx, ctx, params) }); err != nil {
			return PromoteResult{}, fmt.Errorf("promoter: bump %s freshness: %w", label, err)
		}

		return PromoteResult{DomainID: domainID, ContentID: contentID, Action: ActionVerified}, nil
	}

	note := noteAutoRecrawl
	reviewLog := gen.CreateIntelReviewLogParams{
		IntelRecordID: record.ID,
		ActorUserID:   authorID,
		Action:        "auto_update",
		FieldChanges:  changesJSON,
		Note:          &note,
	}

	err := withTx(ctx, func(tx T) error {
		if err := update(tx, ctx, params); err != nil {
			return fmt.Errorf("promoter: update %s: %w", label, err)
		}

		if err := tx.CreateIntelReviewLog(ctx, reviewLog); err != nil {
			return fmt.Errorf("promoter: write auto_update review log: %w", err)
		}

		return nil
	})
	if err != nil {
		return PromoteResult{}, err
	}

	return PromoteResult{
		DomainID:      domainID,
		ContentID:     contentID,
		Action:        ActionUpdated,
		ChangedFields: changed,
	}, nil
}

// txQueriesProvider exposes the *gen.Queries backing a promoter tx store —
// *stores.Store implements it; the in-memory test mocks don't, so the §14
// media-field sync no-ops where there's no real database.
type txQueriesProvider interface {
	Queries() *gen.Queries
}

// syncCreateMediaRefs / syncUpdateMediaRefs re-derive a contents row's
// content_media_fields after a direct write that bypassed content.Service
// (§14). The RETURNING row carries the resolved post-write values —
// preserve-on-omit and clears already applied — so it is the sync source.
func syncCreateMediaRefs(ctx context.Context, tx any, row gen.CreateContentRow) error {
	q, ok := txQueries(tx)
	if !ok {
		return nil
	}

	return content.SyncMediaRefs(ctx, q, q, row.ID, content.MediaRefSource{
		ContentType:     row.ContentType,
		GuideCategory:   row.GuideCategory,
		FieldValues:     row.FieldValues,
		Body:            row.Body,
		BodyHTML:        row.BodyHtml,
		OgImageURL:      strFromPtr(row.OgImageUrl),
		HeaderImageID:   row.HeaderImageID,
		FeaturedImageID: row.FeaturedImageID,
	})
}

func syncUpdateMediaRefs(ctx context.Context, tx any, row gen.UpdateContentRow) error {
	q, ok := txQueries(tx)
	if !ok {
		return nil
	}

	return content.SyncMediaRefs(ctx, q, q, row.ID, content.MediaRefSource{
		ContentType:     row.ContentType,
		GuideCategory:   row.GuideCategory,
		FieldValues:     row.FieldValues,
		Body:            row.Body,
		BodyHTML:        row.BodyHtml,
		OgImageURL:      strFromPtr(row.OgImageUrl),
		HeaderImageID:   row.HeaderImageID,
		FeaturedImageID: row.FeaturedImageID,
	})
}

// strFromPtr dereferences a *string for sync sources ("" when nil).
func strFromPtr(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}

func txQueries(tx any) (*gen.Queries, bool) {
	p, ok := tx.(txQueriesProvider)
	if !ok {
		return nil, false
	}

	return p.Queries(), true
}
