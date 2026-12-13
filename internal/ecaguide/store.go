// Package ecaguide implements the Educational Credential Assessment
// (ECA) Guide (§109, ADR-120).
//
// eca_providers is a global lookup (WES, IQAS, ICAS, CES, ECCTIS…);
// eca_guides holds destination × provider × purpose step-by-step guides;
// eca_community_updates carries member-submitted fee/timeline reports
// through a moderation queue.
// // Ref: japaconnect-engineering/sections/109-eca-guide.md
// //	japaconnect-engineering/adr/ADR-120-eca-guide.md
package ecaguide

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
	"github.com/jedafe/japa/internal/guideprop"
	"github.com/jedafe/japa/internal/repeater"
)

// Guide/update statuses.
const (
	StatusDraft     = "draft"
	StatusAIDraft   = "ai_draft"
	StatusPending   = "pending"
	StatusPublished = "published"
	StatusApproved  = "approved"
	StatusRejected  = "rejected"
)

// Store is the data-access layer for eca_providers, eca_guides and
// eca_community_updates. Direct pgx — no sqlc queries for these tables
// yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates an ECA store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// ProviderRow is a single eca_providers row.
type ProviderRow struct {
	ID       pgtype.UUID
	Slug     string
	Name     string
	Website  *string
	IsActive bool
}

// GuideRow is an eca_guides row joined to provider + destination names.
type GuideRow struct {
	ID                   pgtype.UUID
	DestinationSpaceID   pgtype.UUID
	DestinationSpaceName *string
	ProviderID           pgtype.UUID
	ProviderSlug         *string
	ProviderName         *string
	Purpose              string
	PathwaySteps         []byte // jsonb
	FeeEstimate          *string
	Currency             *string
	TimelineEstimate     *string
	DocumentsRequired    []byte // jsonb
	AcceptedFor          []byte // jsonb
	OfficialURL          *string
	SourceURLLastChecked pgtype.Date
	Status               string
	IsActive             pgtype.Bool
	AIGenerated          bool
	AIModel              *string
	AIPromptHash         *string
	HITLReviewedAt       pgtype.Timestamptz
	IsJapabotIndexed     bool
	GuideID              pgtype.UUID // editorial guide cross-link (§109)
	CreatedAt            pgtype.Timestamptz
	UpdatedAt            pgtype.Timestamptz
}

// UpdateRow is a single eca_community_updates row.
// DestinationSpaceName/ProviderName/GuidePurpose are populated only on the
// admin moderation list so reviewers see the guide's context.
type UpdateRow struct {
	ID                   pgtype.UUID
	GuideID              pgtype.UUID
	UserID               pgtype.UUID
	UserName             *string
	UserVerified         *bool
	UserVerificationType *string
	StepIndex            pgtype.Int4
	// StepID is the authoritative locator for step-targeted submissions
	// (guide-tool-binding.md — stable step identity); StepIndex is display
	// context only. NULL on legacy rows, which fall back to index patching.
	StepID               pgtype.Text
	DestinationSpaceName *string
	ProviderName         *string
	GuidePurpose         *string
	FeeEstimate          *string
	TurnaroundDays       pgtype.Int4
	Note                 *string
	Status               string
	CreatedAt            pgtype.Timestamptz
}

const guideSelect = `
	SELECT g.id, g.destination_space_id, s.name,
	       g.provider_id, p.slug, p.name,
	       g.purpose, g.pathway_steps, g.fee_estimate, g.currency,
	       g.timeline_estimate, g.documents_required, g.accepted_for,
	       g.official_url, g.source_url_last_checked, g.status, g.is_active,
	       g.ai_generated, g.hitl_reviewed_at, g.is_japabot_indexed,
	       g.created_at, g.updated_at, g.ai_model, g.ai_prompt_hash
	FROM eca_guides g
	LEFT JOIN spaces s ON s.id = g.destination_space_id
	LEFT JOIN eca_providers p ON p.id = g.provider_id`

// strPtr keeps a non-nil pointer so empty-disable filter arms in the
// generated queries see ” rather than NULL — the pre-conversion truth
// table keyed on empty strings.
func strPtr(v string) *string { return &v }

func int4FromPtr(v *int32) pgtype.Int4 {
	if v == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: *v, Valid: true}
}

func textFromPtr(v *string) pgtype.Text {
	if v == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *v, Valid: true}
}

func int32Ptr(v pgtype.Int4) *int32 {
	if !v.Valid {
		return nil
	}
	return &v.Int32
}

// nullBytesJSON replicates the pre-conversion nullBytes contract for the
// jsonb COALESCE arms: empty input encodes SQL NULL (leave unchanged).
func nullBytesJSON(b []byte) json.RawMessage {
	if len(b) == 0 {
		return nil
	}
	return json.RawMessage(b)
}

func boolFromPgtype(v pgtype.Bool) *bool {
	if !v.Valid {
		return nil
	}
	return &v.Bool
}

// canonicalSort validates an admin "key:dir" sort param against the
// whitelist keys and returns it canonicalized for the CASE-ordering arms
// in the generated queries; anything absent/invalid yields def — the
// pre-conversion fallback ordering.
func canonicalSort(param string, keys map[string]bool, def string) string {
	key, dir, _ := strings.Cut(param, ":")
	if !keys[key] {
		return def
	}
	if dir != "asc" {
		dir = "desc"
	}
	return key + ":" + dir
}

var guideSortKeys = map[string]bool{
	"destination_space_name": true, "provider_name": true, "purpose": true,
	"status": true, "created_at": true, "updated_at": true,
}

var providerSortKeys = map[string]bool{
	"name": true, "slug": true, "website": true, "is_active": true, "created_at": true,
}

var updateSortKeys = map[string]bool{
	"created_at": true, "status": true, "step_index": true, "turnaround_days": true,
	"user_name": true, "provider_name": true, "destination_space_name": true,
}

// sqlc row mappers — the generated per-query row types are shape-identical
// (the shared 24-column projection), mapped field-for-field with pgtype
// validity reconstruction.

func guideRowFromListPublishedECAGuidesRow(r gen.ListPublishedECAGuidesRow) GuideRow {
	return GuideRow{
		ID:                   r.ID,
		DestinationSpaceID:   r.DestinationSpaceID,
		DestinationSpaceName: r.DestinationSpaceName,
		ProviderID:           r.ProviderID,
		ProviderSlug:         r.ProviderSlug,
		ProviderName:         r.ProviderName,
		Purpose:              r.Purpose,
		PathwaySteps:         []byte(r.PathwaySteps),
		FeeEstimate:          r.FeeEstimate,
		Currency:             r.Currency,
		TimelineEstimate:     r.TimelineEstimate,
		DocumentsRequired:    []byte(r.DocumentsRequired),
		AcceptedFor:          []byte(r.AcceptedFor),
		OfficialURL:          r.OfficialUrl,
		SourceURLLastChecked: r.SourceUrlLastChecked,
		Status:               r.Status,
		IsActive:             pgtype.Bool{Bool: r.IsActive, Valid: true},
		AIGenerated:          r.AiGenerated,
		HITLReviewedAt:       r.HitlReviewedAt,
		IsJapabotIndexed:     r.IsJapabotIndexed != nil && *r.IsJapabotIndexed,
		CreatedAt:            r.CreatedAt,
		UpdatedAt:            r.UpdatedAt,
		AIModel:              r.AiModel,
		AIPromptHash:         r.AiPromptHash,
	}
}

func guideRowFromGetPublishedECAGuideRow(r gen.GetPublishedECAGuideRow) GuideRow {
	return GuideRow{
		ID:                   r.ID,
		DestinationSpaceID:   r.DestinationSpaceID,
		DestinationSpaceName: r.DestinationSpaceName,
		ProviderID:           r.ProviderID,
		ProviderSlug:         r.ProviderSlug,
		ProviderName:         r.ProviderName,
		Purpose:              r.Purpose,
		PathwaySteps:         []byte(r.PathwaySteps),
		FeeEstimate:          r.FeeEstimate,
		Currency:             r.Currency,
		TimelineEstimate:     r.TimelineEstimate,
		DocumentsRequired:    []byte(r.DocumentsRequired),
		AcceptedFor:          []byte(r.AcceptedFor),
		OfficialURL:          r.OfficialUrl,
		SourceURLLastChecked: r.SourceUrlLastChecked,
		Status:               r.Status,
		IsActive:             pgtype.Bool{Bool: r.IsActive, Valid: true},
		AIGenerated:          r.AiGenerated,
		HITLReviewedAt:       r.HitlReviewedAt,
		IsJapabotIndexed:     r.IsJapabotIndexed != nil && *r.IsJapabotIndexed,
		CreatedAt:            r.CreatedAt,
		UpdatedAt:            r.UpdatedAt,
		AIModel:              r.AiModel,
		AIPromptHash:         r.AiPromptHash,
	}
}

func guideRowFromGetECAGuideAnyStatusRow(r gen.GetECAGuideAnyStatusRow) GuideRow {
	return GuideRow{
		ID:                   r.ID,
		DestinationSpaceID:   r.DestinationSpaceID,
		DestinationSpaceName: r.DestinationSpaceName,
		ProviderID:           r.ProviderID,
		ProviderSlug:         r.ProviderSlug,
		ProviderName:         r.ProviderName,
		Purpose:              r.Purpose,
		PathwaySteps:         []byte(r.PathwaySteps),
		FeeEstimate:          r.FeeEstimate,
		Currency:             r.Currency,
		TimelineEstimate:     r.TimelineEstimate,
		DocumentsRequired:    []byte(r.DocumentsRequired),
		AcceptedFor:          []byte(r.AcceptedFor),
		OfficialURL:          r.OfficialUrl,
		SourceURLLastChecked: r.SourceUrlLastChecked,
		Status:               r.Status,
		IsActive:             pgtype.Bool{Bool: r.IsActive, Valid: true},
		AIGenerated:          r.AiGenerated,
		HITLReviewedAt:       r.HitlReviewedAt,
		IsJapabotIndexed:     r.IsJapabotIndexed != nil && *r.IsJapabotIndexed,
		CreatedAt:            r.CreatedAt,
		UpdatedAt:            r.UpdatedAt,
		AIModel:              r.AiModel,
		AIPromptHash:         r.AiPromptHash,
	}
}

func guideRowFromCompareECAGuidesRow(r gen.CompareECAGuidesRow) GuideRow {
	return GuideRow{
		ID:                   r.ID,
		DestinationSpaceID:   r.DestinationSpaceID,
		DestinationSpaceName: r.DestinationSpaceName,
		ProviderID:           r.ProviderID,
		ProviderSlug:         r.ProviderSlug,
		ProviderName:         r.ProviderName,
		Purpose:              r.Purpose,
		PathwaySteps:         []byte(r.PathwaySteps),
		FeeEstimate:          r.FeeEstimate,
		Currency:             r.Currency,
		TimelineEstimate:     r.TimelineEstimate,
		DocumentsRequired:    []byte(r.DocumentsRequired),
		AcceptedFor:          []byte(r.AcceptedFor),
		OfficialURL:          r.OfficialUrl,
		SourceURLLastChecked: r.SourceUrlLastChecked,
		Status:               r.Status,
		IsActive:             pgtype.Bool{Bool: r.IsActive, Valid: true},
		AIGenerated:          r.AiGenerated,
		HITLReviewedAt:       r.HitlReviewedAt,
		IsJapabotIndexed:     r.IsJapabotIndexed != nil && *r.IsJapabotIndexed,
		CreatedAt:            r.CreatedAt,
		UpdatedAt:            r.UpdatedAt,
		AIModel:              r.AiModel,
		AIPromptHash:         r.AiPromptHash,
	}
}

func guideRowFromListAdminECAGuidesRow(r gen.ListAdminECAGuidesRow) GuideRow {
	return GuideRow{
		ID:                   r.ID,
		DestinationSpaceID:   r.DestinationSpaceID,
		DestinationSpaceName: r.DestinationSpaceName,
		ProviderID:           r.ProviderID,
		ProviderSlug:         r.ProviderSlug,
		ProviderName:         r.ProviderName,
		Purpose:              r.Purpose,
		PathwaySteps:         []byte(r.PathwaySteps),
		FeeEstimate:          r.FeeEstimate,
		Currency:             r.Currency,
		TimelineEstimate:     r.TimelineEstimate,
		DocumentsRequired:    []byte(r.DocumentsRequired),
		AcceptedFor:          []byte(r.AcceptedFor),
		OfficialURL:          r.OfficialUrl,
		SourceURLLastChecked: r.SourceUrlLastChecked,
		Status:               r.Status,
		IsActive:             pgtype.Bool{Bool: r.IsActive, Valid: true},
		AIGenerated:          r.AiGenerated,
		HITLReviewedAt:       r.HitlReviewedAt,
		IsJapabotIndexed:     r.IsJapabotIndexed != nil && *r.IsJapabotIndexed,
		CreatedAt:            r.CreatedAt,
		UpdatedAt:            r.UpdatedAt,
		AIModel:              r.AiModel,
		AIPromptHash:         r.AiPromptHash,
	}
}

// ListProviders returns active providers, optionally filtered to those
// with a published guide at a destination.
func (s *Store) ListProviders(ctx context.Context, destSpaceID pgtype.UUID) ([]ProviderRow, error) {

	rows, err := gen.New(s.pool.Reader).ListActiveECAProviders(ctx, destSpaceID)
	if err != nil {
		return nil, err
	}

	out := make([]ProviderRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, ProviderRow{
			ID: r.ID, Slug: r.Slug, Name: r.Name, Website: r.Website, IsActive: r.IsActive,
		})
	}

	return out, nil
}

// ListGuides returns published guides filtered by dest/purpose/provider.
// The provider filter accepts either the provider slug ("wes") or the
// provider UUID — both public surfaces send the UUID.
func (s *Store) ListGuides(ctx context.Context, destSpaceID pgtype.UUID, purpose, provider string) ([]GuideRow, error) {

	params := gen.ListPublishedECAGuidesParams{
		DestinationSpaceID: destSpaceID,
		Purpose:            strPtr(purpose),
	}

	if provider != "" {
		var pid pgtype.UUID
		if err := pid.Scan(provider); err == nil && pid.Valid {
			params.ProviderID = pid
		} else {
			params.ProviderSlug = strPtr(provider)
		}
	}

	rows, err := gen.New(s.pool.Reader).ListPublishedECAGuides(ctx, params)
	if err != nil {
		return nil, err
	}

	out := make([]GuideRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, guideRowFromListPublishedECAGuidesRow(r))
	}

	return out, nil
}

// GetGuide returns one published guide by id. Draft/rejected guides are
// admin-surface only — the public detail route must not expose them.
func (s *Store) GetGuide(ctx context.Context, id pgtype.UUID) (GuideRow, error) {

	rows, err := gen.New(s.pool.Reader).GetPublishedECAGuide(ctx, id)
	if err != nil {
		return GuideRow{}, err
	}

	if len(rows) == 0 {
		return GuideRow{}, pgx.ErrNoRows
	}

	return guideRowFromGetPublishedECAGuideRow(rows[0]), nil
}

// GetGuideAnyStatus returns a guide by id regardless of status — the
// editorial hook's explicit guide_id claim must resolve draft rows too:
// a draft owns its combination even before publication (attestation
// precedent: GetPathwayByID is any-status).
func (s *Store) GetGuideAnyStatus(ctx context.Context, id pgtype.UUID) (GuideRow, error) {

	rows, err := gen.New(s.pool.Reader).GetECAGuideAnyStatus(ctx, id)
	if err != nil {
		return GuideRow{}, err
	}

	if len(rows) == 0 {
		return GuideRow{}, pgx.ErrNoRows
	}

	return guideRowFromGetECAGuideAnyStatusRow(rows[0]), nil
}

// CompareGuides returns published guides for a destination across a set
// of provider ids (side-by-side comparison).
func (s *Store) CompareGuides(ctx context.Context, destSpaceID pgtype.UUID, providerIDs []pgtype.UUID) ([]GuideRow, error) {

	rows, err := gen.New(s.pool.Reader).CompareECAGuides(ctx, gen.CompareECAGuidesParams{
		DestinationSpaceID: destSpaceID,
		ProviderIds:        providerIDs,
	})
	if err != nil {
		return nil, err
	}

	out := make([]GuideRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, guideRowFromCompareECAGuidesRow(r))
	}

	return out, nil
}

// ListApprovedUpdates returns approved community updates for a guide.
// Bounded — a heavily-reported guide must not grow the public detail
// payload without limit.
func (s *Store) ListApprovedUpdates(ctx context.Context, guideID pgtype.UUID) ([]UpdateRow, error) {

	rows, err := gen.New(s.pool.Reader).ListApprovedECAUpdates(ctx, guideID)
	if err != nil {
		return nil, err
	}

	out := make([]UpdateRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, UpdateRow{
			ID: r.ID, GuideID: r.GuideID, UserID: r.UserID,
			UserName: r.DisplayName, UserVerified: r.Verified, UserVerificationType: r.VerificationType,
			StepIndex: int4FromPtr(r.StepIndex), StepID: textFromPtr(r.StepID), FeeEstimate: r.FeeEstimate,
			TurnaroundDays: int4FromPtr(r.TurnaroundDays), Note: r.Note, Status: r.Status, CreatedAt: r.CreatedAt,
		})
	}

	return out, nil
}

// CreateCommunityUpdate inserts a pending community update (auth member).
// The guide must be published — otherwise pgx.ErrNoRows.
func (s *Store) CreateCommunityUpdate(ctx context.Context, guideID, userID pgtype.UUID, stepIndex *int32, stepID string, feeEstimate string, turnaroundDays *int32, note string) (pgtype.UUID, error) {

	return gen.New(s.pool.Writer).CreateECACommunityUpdate(ctx, gen.CreateECACommunityUpdateParams{
		GuideID:        guideID,
		UserID:         userID,
		StepIndex:      stepIndex,
		StepID:         stepID,
		FeeEstimate:    feeEstimate,
		TurnaroundDays: turnaroundDays,
		Note:           note,
	})
}

// AdminListGuides returns guides in any status (admin). sort is the admin
// "key:dir" param canonicalized into the generated CASE-ordering arms; q is a free-text
// ILIKE on purpose/provider/destination.
func (s *Store) AdminListGuides(ctx context.Context, destSpaceID pgtype.UUID, status, sort, q string, page, limit int32) ([]GuideRow, int64, error) {

	search := ""
	if q != "" {
		search = "%" + q + "%"
	}

	filter := gen.CountAdminECAGuidesParams{
		DestinationSpaceID: destSpaceID,
		Status:             strPtr(status),
		Search:             strPtr(search),
	}
	total, err := gen.New(s.pool.Reader).CountAdminECAGuides(ctx, filter)
	if err != nil {
		return nil, 0, err
	}

	rows, err := gen.New(s.pool.Reader).ListAdminECAGuides(ctx, gen.ListAdminECAGuidesParams{
		DestinationSpaceID: destSpaceID,
		Status:             strPtr(status),
		Search:             strPtr(search),
		Sort:               canonicalSort(sort, guideSortKeys, "updated_at:desc"),
		Lim:                limit,
		Off:                (page - 1) * limit,
	})
	if err != nil {
		return nil, 0, err
	}

	out := make([]GuideRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, guideRowFromListAdminECAGuidesRow(r))
	}

	return out, total, nil
}

// CreateGuide inserts a guide (admin).
func (s *Store) CreateGuide(ctx context.Context, g GuideRow) (pgtype.UUID, error) {
	// pathway_steps is NOT NULL — an empty/nil value must land as '[]',
	// never NULL (attestation/credential stores guard the same way).
	steps := g.PathwaySteps
	if len(steps) == 0 {
		steps = []byte("[]")
	}
	// Stable step identity (guide-tool-binding.md) — creation is a write
	// chokepoint for every pipeline (admin, generation, provisioning).
	steps, _ = repeater.EnsureIDs(steps)

	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("ecaguide: create guide: begin tx: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	id, err := gen.New(tx).CreateECAGuide(ctx, gen.CreateECAGuideParams{
		DestinationSpaceID: g.DestinationSpaceID,
		ProviderID:         g.ProviderID,
		Purpose:            g.Purpose,
		PathwaySteps:       steps,
		FeeEstimate:        g.FeeEstimate,
		Currency:           g.Currency,
		TimelineEstimate:   g.TimelineEstimate,
		DocumentsRequired:  g.DocumentsRequired,
		AcceptedFor:        g.AcceptedFor,
		OfficialUrl:        strOrEmpty(g.OfficialURL),
		Status:             g.Status,
		AiGenerated:        g.AIGenerated,
		AiModel:            g.AIModel,
		AiPromptHash:       g.AIPromptHash,
		GuideIDText:        uuidOrEmpty(g.GuideID),
	})
	if err != nil {
		return pgtype.UUID{}, err
	}

	// Seed the canonical CFV row in the same transaction (§109 CFV/surface
	// integration) so the community-editable value never diverges from the
	// admin-authored base at creation time.
	if err := syncGuideStepsCFV(ctx, tx, id, steps, "seed"); err != nil {
		return pgtype.UUID{}, fmt.Errorf("ecaguide: create guide: seed pathway_steps cfv: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return pgtype.UUID{}, fmt.Errorf("ecaguide: create guide: commit: %w", err)
	}

	return id, nil
}

// uuidOrEmpty renders a pgtype.UUID for NULLIF inserts — an invalid UUID
// yields "" so the column lands NULL instead of a zero-value.
func uuidOrEmpty(id pgtype.UUID) string {
	if !id.Valid {
		return ""
	}

	return id.String()
}

// UpdateGuide applies a partial update (admin). A non-nil g.PathwaySteps is
// an intentional steps edit and replaces the CFV row transactionally (§109
// CFV/surface integration); a nil PathwaySteps is a lifecycle/scalar patch
// that must not overwrite community CFV with the older typed base.
func (s *Store) UpdateGuide(ctx context.Context, id pgtype.UUID, g GuideRow) error {
	// Stable step identity — new steps introduced by an admin replacement
	// gain ids here; existing ids are never rewritten. Normalizing before
	// the tx keeps the typed write and the CFV sync byte-identical.
	g.PathwaySteps, _ = repeater.EnsureIDs(g.PathwaySteps)

	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("ecaguide: update guide: begin tx: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	// Write convergence (guide-tool-binding.md rule 4): pre-update scalar
	// values are read inside the tx so provenance mirrors only flip for
	// values the admin actually changed — a form echoing an unchanged field
	// must not steal provenance from the true last writer.
	var prev struct {
		fee, currency, timeline, officialURL *string
		docs, acceptedFor                    []byte
	}
	prevRow, err := gen.New(tx).GetECAGuideScalarsForUpdate(ctx, id)
	if err != nil {
		return fmt.Errorf("ecaguide: update guide: pre-read: %w", err)
	}
	prev.fee, prev.currency, prev.timeline, prev.officialURL = prevRow.FeeEstimate, prevRow.Currency, prevRow.TimelineEstimate, prevRow.OfficialUrl
	prev.docs, prev.acceptedFor = []byte(prevRow.DocumentsRequired), []byte(prevRow.AcceptedFor)

	rows, err := gen.New(tx).UpdateECAGuide(ctx, gen.UpdateECAGuideParams{
		Purpose:           strPtr(g.Purpose),
		PathwaySteps:      nullBytesJSON(g.PathwaySteps),
		FeeEstimate:       g.FeeEstimate,
		Currency:          g.Currency,
		TimelineEstimate:  g.TimelineEstimate,
		DocumentsRequired: nullBytesJSON(g.DocumentsRequired),
		AcceptedFor:       nullBytesJSON(g.AcceptedFor),
		OfficialUrl:       g.OfficialURL,
		Status:            strPtr(g.Status),
		IsActive:          boolFromPgtype(g.IsActive),
		ID:                id,
	})
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	if g.PathwaySteps != nil {
		if err := syncGuideStepsCFV(ctx, tx, id, g.PathwaySteps, "admin"); err != nil {
			return fmt.Errorf("ecaguide: update guide: sync pathway_steps cfv: %w", err)
		}
	}

	// Scalar provenance mirrors — only for values this write changed.
	mirrors := []struct {
		key     string
		changed bool
		value   any
	}{
		{"fee_estimate", g.FeeEstimate != nil && strPtrDiff(prev.fee, g.FeeEstimate), strPtrVal(g.FeeEstimate)},
		{"currency", g.Currency != nil && strPtrDiff(prev.currency, g.Currency), strPtrVal(g.Currency)},
		{"timeline_estimate", g.TimelineEstimate != nil && strPtrDiff(prev.timeline, g.TimelineEstimate), strPtrVal(g.TimelineEstimate)},
		{"official_url", g.OfficialURL != nil && strPtrDiff(prev.officialURL, g.OfficialURL), strPtrVal(g.OfficialURL)},
		{"documents_required", g.DocumentsRequired != nil && jsonbDiff(prev.docs, g.DocumentsRequired), any(g.DocumentsRequired)},
		{"accepted_for", g.AcceptedFor != nil && jsonbDiff(prev.acceptedFor, g.AcceptedFor), any(g.AcceptedFor)},
	}
	for _, m := range mirrors {
		if !m.changed {
			continue
		}
		if err := guideprop.MirrorScalar(ctx, tx, propagationSpec, id, m.key, m.value, "admin"); err != nil {
			return fmt.Errorf("ecaguide: update guide: mirror %s: %w", m.key, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("ecaguide: update guide: commit: %w", err)
	}

	return nil
}

// strPtrDiff reports whether two nullable strings differ.
func strPtrDiff(a, b *string) bool {
	if a == nil || b == nil {
		return (a == nil) != (b == nil)
	}
	return *a != *b
}

// strPtrVal unwraps a nullable string for the mirror value union.
func strPtrVal(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

// jsonbDiff compares nullable jsonb byte slices semantically — key order
// and whitespace must not read as a change.
func jsonbDiff(a, b []byte) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) != len(b)
	}
	var va, vb any
	if json.Unmarshal(a, &va) != nil || json.Unmarshal(b, &vb) != nil {
		return string(a) != string(b)
	}
	ba, _ := json.Marshal(va)
	bb, _ := json.Marshal(vb)
	return string(ba) != string(bb)
}

// ApproveGuide publishes a guide (HITL).
func (s *Store) ApproveGuide(ctx context.Context, id, reviewerID pgtype.UUID, notes string) error {

	rows, err := gen.New(s.pool.Writer).ApproveECAGuide(ctx, gen.ApproveECAGuideParams{ID: id, ReviewerID: reviewerID, Notes: notes})
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// AdminListUpdates returns community updates for moderation (admin).
// Supports status filter, free-text q (note/fee/reporter/guide context)
// and whitelisted "key:dir" sort — same contract as AdminListGuides.
func (s *Store) AdminListUpdates(ctx context.Context, status, sort, q string, page, limit int32) ([]UpdateRow, int64, error) {

	search := ""
	if q != "" {
		search = "%" + q + "%"
	}

	filter := gen.CountAdminECAUpdatesParams{
		Status: strPtr(status),
		Search: strPtr(search),
	}
	total, err := gen.New(s.pool.Reader).CountAdminECAUpdates(ctx, filter)
	if err != nil {
		return nil, 0, err
	}

	rows, err := gen.New(s.pool.Reader).ListAdminECAUpdates(ctx, gen.ListAdminECAUpdatesParams{
		Status: strPtr(status),
		Search: strPtr(search),
		Sort:   canonicalSort(sort, updateSortKeys, "created_at:desc"),
		Lim:    limit,
		Off:    (page - 1) * limit,
	})
	if err != nil {
		return nil, 0, err
	}

	updates := make([]UpdateRow, 0, len(rows))
	for _, r := range rows {
		updates = append(updates, UpdateRow{
			ID: r.ID, GuideID: r.GuideID, UserID: r.UserID,
			UserName: r.DisplayName, UserVerified: r.Verified, UserVerificationType: r.VerificationType,
			StepIndex: int4FromPtr(r.StepIndex), StepID: textFromPtr(r.StepID),
			FeeEstimate: r.FeeEstimate, TurnaroundDays: int4FromPtr(r.TurnaroundDays),
			Note: r.Note, Status: r.Status, CreatedAt: r.CreatedAt,
			DestinationSpaceName: r.DestinationSpaceName, ProviderName: r.ProviderName, GuidePurpose: r.Purpose,
		})
	}

	return updates, total, nil
}

// ModerateUpdate approves or rejects a community update (admin).
func (s *Store) ModerateUpdate(ctx context.Context, id, reviewerID pgtype.UUID, status string) error {

	rows, err := gen.New(s.pool.Writer).ModerateECAUpdate(ctx, gen.ModerateECAUpdateParams{ID: id, Status: status, ReviewerID: reviewerID})
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// guideStepsFieldID resolves the shared guide_eca_fields schema field used
// for the tool entity's pathway_steps CFV row.
func guideStepsFieldID(ctx context.Context, tx pgx.Tx) (pgtype.UUID, error) {

	return gen.New(tx).GetECAGuideStepsFieldID(ctx)
}

// syncGuideStepsCFV mirrors the guide steps into CFV when the shared schema
// is installed. A missing field definition means the custom-field surface is
// not configured; the typed base write still succeeds rather than making
// tool administration depend on removable seed data.
func syncGuideStepsCFV(ctx context.Context, tx pgx.Tx, guideID pgtype.UUID, steps []byte, source string) error {
	fieldID, err := guideStepsFieldID(ctx, tx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}

	return upsertGuideStepsCFV(ctx, tx, fieldID, guideID, steps, source)
}

// upsertGuideStepsCFV writes the canonical tool-entity custom field value in
// the same transaction as the compatibility projection update. The insert
// leaves the typed value columns NULL; conflict updates clear them so a
// repeater value can never split across storage slots.
func upsertGuideStepsCFV(ctx context.Context, tx pgx.Tx, fieldID, guideID pgtype.UUID, steps []byte, source string) error {

	if err := gen.New(tx).UpsertECAGuideStepsCFV(ctx, gen.UpsertECAGuideStepsCFVParams{
		FieldID:   fieldID,
		EntityID:  guideID,
		ValueJson: steps,
		Source:    source,
	}); err != nil {
		return fmt.Errorf("ecaguide: upsert pathway_steps cfv: %w", err)
	}

	return nil
}

// GetUpdateByID loads a single community update row (any status).
func (s *Store) GetUpdateByID(ctx context.Context, id pgtype.UUID) (UpdateRow, error) {

	r, err := gen.New(s.pool.Reader).GetECAUpdateByID(ctx, id)
	if err != nil {
		return UpdateRow{}, err
	}

	return UpdateRow{
		ID: r.ID, GuideID: r.GuideID, UserID: r.UserID,
		StepIndex: int4FromPtr(r.StepIndex), StepID: textFromPtr(r.StepID),
		FeeEstimate: r.FeeEstimate, TurnaroundDays: int4FromPtr(r.TurnaroundDays),
		Note: r.Note, Status: r.Status, CreatedAt: r.CreatedAt,
	}, nil
}

// ApplyApprovedUpdateToGuide patches the parent guide's pathway_steps JSONB
// with the approved community update values (fee_estimate / turnaround_days
// at the given step). If both locators are absent the steps are not patched
// (general note update). Read-modify-write inside one transaction: CFV is
// canonical, so a present valid CFV array is the patch base; the typed
// projection and the CFV row commit or roll back together.
//
// stepID is the authoritative locator (guide-tool-binding.md — stable step
// identity): it is resolved to an array position HERE, under the row lock
// on the effective patch base, so an admin reorder anywhere in the pipeline
// cannot redirect the patch to the wrong step. An id that no longer
// resolves is a visible error. stepIndex is the legacy fallback for rows
// recorded before ids existed.
func (s *Store) ApplyApprovedUpdateToGuide(ctx context.Context, guideID pgtype.UUID, stepID string, stepIndex pgtype.Int4, feeEstimate *string, turnaroundDays pgtype.Int4) error {
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("ecaguide: apply update: begin tx: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	stepsRaw, err := gen.New(tx).LoadECAGuideStepsForUpdate(ctx, guideID)
	if err != nil {
		return fmt.Errorf("ecaguide: apply update: load steps: %w", err)
	}
	steps := []byte(stepsRaw)

	fieldID, err := guideStepsFieldID(ctx, tx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("ecaguide: apply update: pathway_steps field lookup: %w", err)
	}

	// CFV is canonical for community-editable pathway steps. Use it as the
	// patch base when present so an intervening change is not overwritten by
	// a stale compatibility projection.
	if fieldID.Valid {
		if cfvRaw, err := gen.New(tx).LoadECAGuideStepsCFV(ctx, gen.LoadECAGuideStepsCFVParams{
			FieldID:  fieldID,
			EntityID: guideID,
		}); err == nil {
			cfvSteps := []byte(cfvRaw)
			if isJSONArrayBytes(cfvSteps) {
				steps = cfvSteps
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("ecaguide: apply update: load pathway_steps cfv: %w", err)
		}
	}

	if stepID != "" || stepIndex.Valid {
		var arr []map[string]any
		if err := json.Unmarshal(steps, &arr); err != nil {
			return fmt.Errorf("ecaguide: apply update: decode steps: %w", err)
		}

		idx := -1
		if stepID != "" {
			// Resolve against the effective patch base inside this tx — the
			// array may have been reordered or edited since submission.
			raw, _ := json.Marshal(arr)
			idx = repeater.IndexOfID(raw, stepID)
			if idx < 0 {
				return fmt.Errorf("ecaguide: apply update: step_id %q no longer exists in this guide", stepID)
			}
		} else {
			idx = int(stepIndex.Int32)
			if idx < 0 || idx >= len(arr) {
				return fmt.Errorf("ecaguide: apply update: step_index %d out of range (%d steps)", idx, len(arr))
			}
		}

		if arr[idx] == nil {
			return fmt.Errorf("ecaguide: apply update: step_index %d is not a step object", idx)
		}

		if feeEstimate != nil {
			arr[idx]["fee_estimate"] = *feeEstimate
		}

		if turnaroundDays.Valid {
			arr[idx]["turnaround_days"] = turnaroundDays.Int32
		}

		patched, err := json.Marshal(arr)
		if err != nil {
			return fmt.Errorf("ecaguide: apply update: encode steps: %w", err)
		}

		steps = patched
	}

	rows, err := gen.New(tx).UpdateECAGuidePathwaySteps(ctx, gen.UpdateECAGuidePathwayStepsParams{
		PathwaySteps: steps,
		ID:           guideID,
	})
	if err != nil {
		return fmt.Errorf("ecaguide: apply update: %w", err)
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	if fieldID.Valid {
		if err := upsertGuideStepsCFV(ctx, tx, fieldID, guideID, steps, "community"); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("ecaguide: apply update: commit: %w", err)
	}

	return nil
}

// isJSONArrayBytes reports whether raw decodes as a JSON array.
func isJSONArrayBytes(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}

	var arr []json.RawMessage
	return json.Unmarshal(raw, &arr) == nil
}

// helpers

func strOrEmpty(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}

// RejectGuide marks a pending/draft guide rejected (HITL).
func (s *Store) RejectGuide(ctx context.Context, id, reviewerID pgtype.UUID, notes string) error {

	rows, err := gen.New(s.pool.Writer).RejectECAGuide(ctx, gen.RejectECAGuideParams{ID: id, ReviewerID: reviewerID, Notes: notes})
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// DeleteGuide removes a non-published guide. Published guides are
// protected — deactivate them instead (is_active=false).
func (s *Store) DeleteGuide(ctx context.Context, id pgtype.UUID) error {

	rows, err := gen.New(s.pool.Writer).DeleteECAGuide(ctx, id)
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// AdminListProviders returns providers including inactive, paginated
// (admin). The catalog is small but the contract matches the other admin
// list endpoints.
func (s *Store) AdminListProviders(ctx context.Context, sort, q string, page, limit int32) ([]ProviderRow, int64, error) {

	search := ""
	if q != "" {
		search = "%" + q + "%"
	}

	// The pre-conversion builder wrapped the term in ILIKE wildcards
	// Go-side; empty q stays empty so the query's ''-check disables the
	// filter arm — same truth table as the dynamic WHERE.
	total, err := gen.New(s.pool.Reader).CountECAProvidersAdmin(ctx, search)
	if err != nil {
		return nil, 0, err
	}

	rows, err := gen.New(s.pool.Reader).ListAdminECAProviders(ctx, gen.ListAdminECAProvidersParams{
		Search: strPtr(search),
		Sort:   canonicalSort(sort, providerSortKeys, "name:asc"),
		Lim:    limit,
		Off:    (page - 1) * limit,
	})
	if err != nil {
		return nil, 0, err
	}

	out := make([]ProviderRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, ProviderRow{
			ID: r.ID, Slug: r.Slug, Name: r.Name, Website: r.Website, IsActive: r.IsActive,
		})
	}

	return out, total, nil
}

// CreateProvider inserts a provider (admin).
func (s *Store) CreateProvider(ctx context.Context, slug, name string, website *string, isActive pgtype.Bool) (pgtype.UUID, error) {

	return gen.New(s.pool.Writer).CreateECAProvider(ctx, gen.CreateECAProviderParams{
		Slug:     slug,
		Name:     name,
		Website:  website,
		IsActive: boolFromPgtype(isActive),
	})
}

// UpdateProvider applies a partial update (admin). Empty strings and
// invalid pgtype values leave the column unchanged.
func (s *Store) UpdateProvider(ctx context.Context, id pgtype.UUID, slug, name string, website *string, isActive pgtype.Bool) error {

	rows, err := gen.New(s.pool.Writer).UpdateECAProvider(ctx, gen.UpdateECAProviderParams{
		Slug:     strPtr(slug),
		Name:     strPtr(name),
		Website:  website,
		IsActive: boolFromPgtype(isActive),
		ID:       id,
	})
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// DeleteProvider removes a provider — eca_guides.provider_id is
// RESTRICT, so a referenced provider raises SQLSTATE 23001 rather than
// orphaning guides (the service maps it to ErrInUse).
func (s *Store) DeleteProvider(ctx context.Context, id pgtype.UUID) error {

	rows, err := gen.New(s.pool.Writer).DeleteECAProvider(ctx, id)
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ── Editorial integration helpers (§109 — /studio/create?type=guide) ────
// Mirror the §97 attestation pattern: guide→tool resolution runs on the
// (destination, provider, purpose) natural key; the tool→guide half
// resolves an explicit claim (contents.field_values.guide_id or
// eca_guides.guide_id) before falling back to the combination match.

// PublishedGuideIDForContent resolves the canonical editorial reverse
// link — the published, active guide whose guide_id points at this
// content row (conventions/guide-tool-binding.md precedence step 1).
// Returns pgx.ErrNoRows when nothing is canonically bound.
func (s *Store) PublishedGuideIDForContent(ctx context.Context, contentID pgtype.UUID) (pgtype.UUID, error) {

	return gen.New(s.pool.Reader).PublishedECAGuideIDForContent(ctx, contentID)
}

// SpaceIDByCountryGeoCode resolves a country-level geo space by its
// geo_code (case-insensitive) — the reverse of the /geo/countries list
// the editorial guide fields are sourced from.
func (s *Store) SpaceIDByCountryGeoCode(ctx context.Context, geoCode string) (pgtype.UUID, error) {

	return gen.New(s.pool.Reader).SpaceIDByCountryGeoCode(ctx, geoCode)
}

// ProviderIDBySlug resolves an eca_providers row by slug
// (case-insensitive) — the provider field in editorial guides stores the
// slug, matching the ?provider= public filter convention.
func (s *Store) ProviderIDBySlug(ctx context.Context, slug string) (pgtype.UUID, error) {

	return gen.New(s.pool.Reader).ECAProviderIDBySlug(ctx, slug)
}

// GuideIDForCombination returns the id of the guide matching the
// (destination_space, provider, purpose) natural key, in any status — a
// draft still claims the combination so the publish hook never
// duplicates it. Read off Writer: this feeds a write decision.
// Returns pgx.ErrNoRows when no guide matches.
func (s *Store) GuideIDForCombination(ctx context.Context, destSpaceID, providerID pgtype.UUID, purpose string) (pgtype.UUID, error) {

	return gen.New(s.pool.Writer).ECAGuideIDForCombination(ctx, gen.ECAGuideIDForCombinationParams{
		DestinationSpaceID: destSpaceID,
		ProviderID:         providerID,
		Purpose:            purpose,
	})
}

// LinkGuideToContent stamps the bidirectional editorial link: the
// eca_guides row's guide_id points at the guide content, and the
// guide's field_values.guide_id is backfilled so the link becomes
// explicit rather than computed (§97 precedent). field_values is
// JSONB-merged, not rewritten — concurrent edits to other keys survive.
func (s *Store) LinkGuideToContent(ctx context.Context, guideID, contentID pgtype.UUID) error {
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("ecaguide: link guide to content: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := gen.New(tx).BackfillContentGuideID(ctx, gen.BackfillContentGuideIDParams{
		GuideIDText: guideID.String(),
		ID:          contentID,
	}); err != nil {
		return fmt.Errorf("ecaguide: backfill guide guide_id: %w", err)
	}

	// Do not steal a guide row already canonically linked to another editorial
	// guide. COALESCE keeps repeated publication idempotent and preserves the
	// oldest claimed relationship; the new content still carries its explicit
	// mirror for fallback resolution.
	rows, err := gen.New(tx).LinkECAGuideToContent(ctx, gen.LinkECAGuideToContentParams{
		ContentID: contentID,
		ID:        guideID,
	})
	if err != nil {
		return fmt.Errorf("ecaguide: link guide to content: %w", err)
	}
	if rows == 0 {
		return pgx.ErrNoRows
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("ecaguide: link guide to content: commit: %w", err)
	}
	return nil
}

// GuideSlugForGuide returns the slug of the published editorial guide
// (guide_category='eca') linked to the given eca_guides row — the
// tool→guide half of the cross-link. A guide claims the row either
// explicitly (field_values.guide_id, or the row's guide_id column
// pointing at the content) or via the matching natural key
// (destination geo code + provider slug + purpose). Explicit claims win
// over combination matches. Returns "" with nil error when unclaimed.
func (s *Store) GuideSlugForGuide(ctx context.Context, g GuideRow) (string, error) {
	if !g.ID.Valid {
		return "", nil
	}

	var destGeo, providerSlug *string
	if geo, err := gen.New(s.pool.Reader).GetSpaceGeoCode(ctx, g.DestinationSpaceID); err == nil {
		destGeo = geo
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("ecaguide: dest geo lookup: %w", err)
	}
	if g.ProviderSlug != nil && *g.ProviderSlug != "" {
		providerSlug = g.ProviderSlug
	}

	slug, err := gen.New(s.pool.Reader).ECAGuideSlugForGuide(ctx, gen.ECAGuideSlugForGuideParams{
		GuideIDText:  g.ID.String(),
		DestGeo:      destGeo,
		ProviderSlug: providerSlug,
		Purpose:      g.Purpose,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}

		return "", fmt.Errorf("ecaguide: guide slug for guide: %w", err)
	}

	return slug, nil
}
