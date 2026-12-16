// Package attestationguide implements the Document Attestation &
// Apostille Guide (§97, ADR-105).
// // The guide publishes curated attestation pathways for documents that
// must be legalized/apostilled before use in a destination jurisdiction
// (e.g. a Jamaican birth certificate attested for use in the UAE). Each
// pathway records the issuing space, destination space, document type,
// whether an apostille is required, and an ordered list of steps
// (agency, what to bring, fee estimate, turnaround, official URL).
// Community members can submit updates to individual steps, which flow
// through a pending/approved/rejected moderation queue. AI-drafted
// pathways are supported via the Content Agent and gated by a
// human-in-the-loop (HITL) approval step before publication.
// // Ref: japaconnect-engineering/sections/97-attestation-guide.md
// //	japaconnect-engineering/adr/ADR-105-attestation-guide.md
package attestationguide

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
	"github.com/jedafe/japa/internal/repeater"
)

// Document types (§97) — kept in sync with the
// attestation_pathways_document_type_check CHECK constraint.
const (
	DocumentTypeBirthCertificate    = "birth_certificate"
	DocumentTypeDegree              = "degree"
	DocumentTypeAcademicTranscript  = "academic_transcript"
	DocumentTypeMarriage            = "marriage"
	DocumentTypeDeathCertificate    = "death_certificate"
	DocumentTypeDivorceCertificate  = "divorce_certificate"
	DocumentTypeSingleStatus        = "single_status"
	DocumentTypeAdoptionPapers      = "adoption_papers"
	DocumentTypePoliceClearance     = "police_clearance"
	DocumentTypeProfessionalLicence = "professional_licence"
	DocumentTypePowerOfAttorney     = "power_of_attorney"
	DocumentTypeDrivingLicence      = "driving_licence"
	DocumentTypeEmploymentLetter    = "employment_letter"
	DocumentTypeCompanyRegistration = "company_registration"
	DocumentTypeMedicalCertificate  = "medical_certificate"
	DocumentTypeOther               = "other"
)

// Pathway statuses (§97).
const (
	PathwayStatusDraft     = "draft"
	PathwayStatusAIDraft   = "ai_draft"
	PathwayStatusPending   = "pending"
	PathwayStatusPublished = "published"
	PathwayStatusRejected  = "rejected"
)

// Community update statuses (§97).
const (
	UpdateStatusPending  = "pending"
	UpdateStatusApproved = "approved"
	UpdateStatusRejected = "rejected"
)

// Store is the data-access layer for attestation_pathways and
// attestation_community_updates. It uses direct pgx queries because
// these tables do not have sqlc-generated queries yet. No business
// logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates an attestation guide store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// GetSpaceName returns the name of a space scoped by platform. It is used by
// the service to build human-readable, jurisdiction-specific web research
// queries. If the space is missing, not valid, or soft-deleted, it returns an
// empty string with no error.
// pathwayFromGen copies one attestation_pathways row. sqlc emits distinct
// row types per query; the Pathway shape is shared.
func pathwayFromGen(id pgtype.UUID, documentType string, issuingSpaceID, destinationSpaceID pgtype.UUID,
	apostilleRequired bool, pathwaySteps []byte, communityLastVerified pgtype.Date, status string,
	isActive, aiGenerated bool, aiModel, aiPromptHash *string,
	hitlReviewedBy pgtype.UUID, hitlReviewedAt pgtype.Timestamptz, hitlReviewNotes *string,
	isJapabotIndexed bool, createdAt, updatedAt pgtype.Timestamptz) Pathway {
	return Pathway{
		ID: id, DocumentType: documentType, IssuingSpaceID: issuingSpaceID, DestinationSpaceID: destinationSpaceID,
		ApostilleRequired: apostilleRequired, PathwaySteps: pathwaySteps, CommunityLastVerified: communityLastVerified,
		Status: status, IsActive: isActive, AIGenerated: aiGenerated, AIModel: aiModel, AIPromptHash: aiPromptHash,
		HITLReviewedBy: hitlReviewedBy, HITLReviewedAt: hitlReviewedAt, HITLReviewNotes: hitlReviewNotes,
		IsJapabotIndexed: isJapabotIndexed, CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
}

func pathwayRowFromFields(pw Pathway, issName, issCode, destName, destCode *string) PathwayRow {
	return PathwayRow{
		Pathway:          pw,
		IssuingSpaceName: issName,
		IssuingSpaceCode: issCode,
		DestSpaceName:    destName,
		DestSpaceCode:    destCode,
	}
}

func pathwayRowFromGen(r gen.ListAttestationPathwaysRow) PathwayRow {
	return pathwayRowFromFields(pathwayFromGen(
		r.ID, r.DocumentType, r.IssuingSpaceID, r.DestinationSpaceID,
		r.ApostilleRequired, r.PathwaySteps, r.CommunityLastVerified, r.Status,
		r.IsActive, r.AiGenerated, r.AiModel, r.AiPromptHash,
		r.HitlReviewedBy, r.HitlReviewedAt, r.HitlReviewNotes,
		isJapabotIndexed(r.IsJapabotIndexed), r.CreatedAt, r.UpdatedAt,
	), r.IssuingSpaceName, r.IssuingSpaceCode, r.DestSpaceName, r.DestSpaceCode)
}

func pathwayRowFromGetGen(r gen.GetAttestationPathwayByIDRow) PathwayRow {
	return pathwayRowFromFields(pathwayFromGen(
		r.ID, r.DocumentType, r.IssuingSpaceID, r.DestinationSpaceID,
		r.ApostilleRequired, r.PathwaySteps, r.CommunityLastVerified, r.Status,
		r.IsActive, r.AiGenerated, r.AiModel, r.AiPromptHash,
		r.HitlReviewedBy, r.HitlReviewedAt, r.HitlReviewNotes,
		isJapabotIndexed(r.IsJapabotIndexed), r.CreatedAt, r.UpdatedAt,
	), r.IssuingSpaceName, r.IssuingSpaceCode, r.DestSpaceName, r.DestSpaceCode)
}

func pathwayRowFromPublishedGen(r gen.GetPublishedAttestationPathwayByIDRow) PathwayRow {
	return pathwayRowFromFields(pathwayFromGen(
		r.ID, r.DocumentType, r.IssuingSpaceID, r.DestinationSpaceID,
		r.ApostilleRequired, r.PathwaySteps, r.CommunityLastVerified, r.Status,
		r.IsActive, r.AiGenerated, r.AiModel, r.AiPromptHash,
		r.HitlReviewedBy, r.HitlReviewedAt, r.HitlReviewNotes,
		isJapabotIndexed(r.IsJapabotIndexed), r.CreatedAt, r.UpdatedAt,
	), r.IssuingSpaceName, r.IssuingSpaceCode, r.DestSpaceName, r.DestSpaceCode)
}

func pathwayRowFromAdminGen(r gen.AdminListAttestationPathwaysRow) PathwayRow {
	return pathwayRowFromFields(pathwayFromGen(
		r.ID, r.DocumentType, r.IssuingSpaceID, r.DestinationSpaceID,
		r.ApostilleRequired, r.PathwaySteps, r.CommunityLastVerified, r.Status,
		r.IsActive, r.AiGenerated, r.AiModel, r.AiPromptHash,
		r.HitlReviewedBy, r.HitlReviewedAt, r.HitlReviewNotes,
		isJapabotIndexed(r.IsJapabotIndexed), r.CreatedAt, r.UpdatedAt,
	), r.IssuingSpaceName, r.IssuingSpaceCode, r.DestSpaceName, r.DestSpaceCode)
}

// isJapabotIndexed reads the schema-nullable flag — the original direct
// scan would error on NULL, the nil-safe read is the benign superset.
func isJapabotIndexed(v *bool) bool {
	return v != nil && *v
}

func strAddr(v string) *string {
	return &v
}

func communityUpdateFromJoined(r gen.GetAttestationCommunityUpdateByIDRow) CommunityUpdate {
	return CommunityUpdate{
		ID: r.ID, PathwayID: r.PathwayID, UserID: r.UserID, StepIndex: r.StepIndex,
		StepID: r.StepID, FeeEstimate: r.FeeEstimate, TurnaroundDays: r.TurnaroundDays,
		Note: r.Note, Status: r.Status, ReviewedBy: r.ReviewedBy, CreatedAt: r.CreatedAt,
		PathwayDocumentType: r.DocumentType, IssuingSpaceName: r.IssuingSpaceName,
		DestinationSpaceName: r.DestinationSpaceName, SubmitterName: strAddr(r.SubmitterName), ReviewerName: strAddr(r.ReviewerName),
	}
}

func communityUpdateFromListGen(r gen.ListAttestationCommunityUpdatesRow) CommunityUpdate {
	return CommunityUpdate{
		ID: r.ID, PathwayID: r.PathwayID, UserID: r.UserID, StepIndex: r.StepIndex,
		StepID: r.StepID, FeeEstimate: r.FeeEstimate, TurnaroundDays: r.TurnaroundDays,
		Note: r.Note, Status: r.Status, ReviewedBy: r.ReviewedBy, CreatedAt: r.CreatedAt,
		PathwayDocumentType: r.DocumentType, IssuingSpaceName: r.IssuingSpaceName,
		DestinationSpaceName: r.DestinationSpaceName, SubmitterName: strAddr(r.SubmitterName), ReviewerName: strAddr(r.ReviewerName),
	}
}

func (s *Store) GetSpaceName(ctx context.Context, spaceID pgtype.UUID) (string, error) {
	if !spaceID.Valid {
		return "", nil
	}

	name, err := gen.New(s.pool.Reader).AttestationSpaceName(ctx, spaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}

		return "", fmt.Errorf("attestationguide: get space name: %w", err)
	}

	return name, nil
}

// GetSpaceNames returns id → name for a batch of spaces in one query. Used
// by draft generation to resolve issuing + destination jurisdictions
// without two round-trips.
func (s *Store) GetSpaceNames(ctx context.Context, ids []pgtype.UUID) (map[pgtype.UUID]string, error) {
	out := make(map[pgtype.UUID]string, len(ids))

	uuids := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		if id.Valid {
			uuids = append(uuids, id)
		}
	}

	if len(uuids) == 0 {
		return out, nil
	}

	rows, err := gen.New(s.pool.Reader).AttestationSpaceNamesByIDs(ctx, uuids)
	if err != nil {
		return nil, fmt.Errorf("attestationguide: get space names: %w", err)
	}

	for _, row := range rows {
		out[row.ID] = row.Name
	}

	return out, nil
}

// GuideSlugForPathway returns the slug of the published editorial guide
// (guide_category='attestation') linked to the given pathway — the
// tool→guide half of the cross-link (§97 editorial integration). A guide
// links either explicitly via field_values.pathway_id or implicitly via
// the matching field combination (document_type + issuing_country +
// destination_country geo codes) — the pathway's natural key, so an
// editor-written guide resolves without anyone pasting a UUID. An
// explicit pathway_id claim wins over a combination match on conflicts.
// Returns "" with nil error when no guide claims the pathway.
func (s *Store) GuideSlugForPathway(ctx context.Context, p PathwayRow) (string, error) {
	if !p.ID.Valid {
		return "", nil
	}

	// Canonical editorial link first (§97 CFV/four-surface integration).
	// Legacy mirror/natural-key matching below is fallback resolution only.
	canonicalSlug, err := gen.New(s.pool.Reader).AttestationCanonicalGuideSlug(ctx, p.ID)
	if err == nil {
		return canonicalSlug, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("attestationguide: canonical guide slug for pathway: %w", err)
	}

	var issGeo, destGeo *string
	if p.IssuingSpaceCode != nil && *p.IssuingSpaceCode != "" {
		issGeo = p.IssuingSpaceCode
	}
	if p.DestSpaceCode != nil && *p.DestSpaceCode != "" {
		destGeo = p.DestSpaceCode
	}

	slug, err := gen.New(s.pool.Reader).AttestationFallbackGuideSlug(ctx, gen.AttestationFallbackGuideSlugParams{
		PathwayText:  p.ID.String(),
		DocumentType: p.DocumentType,
		IssuingGeo:   issGeo,
		DestGeo:      destGeo,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}

		return "", fmt.Errorf("attestationguide: guide slug for pathway: %w", err)
	}

	return slug, nil
}

// PublishedPathwayIDForContent resolves the canonical editorial reverse
// link — the published, active pathway whose guide_content_id points at
// this content row (conventions/guide-tool-binding.md precedence step 1).
// Returns pgx.ErrNoRows when nothing is canonically bound.
func (s *Store) PublishedPathwayIDForContent(ctx context.Context, contentID pgtype.UUID) (pgtype.UUID, error) {
	id, err := gen.New(s.pool.Reader).AttestationPublishedPathwayIDForContent(ctx, contentID)
	if err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// SpaceIDByCountryGeoCode resolves a country-level geo space by its
// geo_code (case-insensitive) — the reverse of the /geo/countries list
// the editorial guide fields are sourced from. Returns pgx.ErrNoRows
// when the code is unknown.
func (s *Store) SpaceIDByCountryGeoCode(ctx context.Context, geoCode string) (pgtype.UUID, error) {
	id, err := gen.New(s.pool.Reader).AttestationSpaceIDByCountryGeoCode(ctx, geoCode)
	if err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// PathwayIDForCombination returns the id of the pathway matching the
// (document_type, issuing_space, destination_space) natural key, in any
// status — a draft still claims the corridor so the publish hook never
// duplicates it. Read off Writer: this feeds a write decision (claim
// vs. create), where replica lag would duplicate a just-committed row.
// Returns pgx.ErrNoRows when no pathway matches.
func (s *Store) PathwayIDForCombination(ctx context.Context, documentType string, issuingSpaceID, destinationSpaceID pgtype.UUID) (pgtype.UUID, error) {
	id, err := gen.New(s.pool.Writer).AttestationPathwayIDForCombination(ctx, gen.AttestationPathwayIDForCombinationParams{
		DocumentType:       documentType,
		IssuingSpaceID:     issuingSpaceID,
		DestinationSpaceID: destinationSpaceID,
	})
	if err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// BackfillGuidePathwayID links an editorial guide to a pathway. The
// first-class attestation_pathways.guide_content_id column is canonical;
// field_values.pathway_id is still JSONB-merged as a compatibility mirror for
// older readers. content_hash is untouched (Rule 12 covers body only).
func (s *Store) BackfillGuidePathwayID(ctx context.Context, contentID, pathwayID pgtype.UUID) error {
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("attestationguide: backfill guide link: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := gen.New(tx).BackfillAttestationGuidePathwayID(ctx, gen.BackfillAttestationGuidePathwayIDParams{
		PathwayText: pathwayID.String(),
		ContentID:   contentID,
	}); err != nil {
		return fmt.Errorf("attestationguide: backfill guide pathway_id mirror: %w", err)
	}

	// Do not steal a pathway already canonically linked to another guide.
	// COALESCE makes repeated publication idempotent while preserving the
	// oldest claimed editorial relationship.
	cmd, err := gen.New(tx).LinkAttestationPathwayGuideID(ctx, gen.LinkAttestationPathwayGuideIDParams{
		ContentID: contentID,
		PathwayID: pathwayID,
	})
	if err != nil {
		return fmt.Errorf("attestationguide: backfill canonical guide link: %w", err)
	}
	if cmd == 0 {
		return pgx.ErrNoRows
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("attestationguide: backfill guide link: commit: %w", err)
	}

	return nil
}

// Pathway holds a single attestation_pathways row.
type Pathway struct {
	ID pgtype.UUID

	DocumentType          string
	IssuingSpaceID        pgtype.UUID
	DestinationSpaceID    pgtype.UUID
	ApostilleRequired     bool
	PathwaySteps          []byte // JSON array of step objects
	CommunityLastVerified pgtype.Date
	Status                string
	IsActive              bool
	AIGenerated           bool
	AIModel               *string
	AIPromptHash          *string
	HITLReviewedBy        pgtype.UUID
	HITLReviewedAt        pgtype.Timestamptz
	HITLReviewNotes       *string
	IsJapabotIndexed      bool
	CreatedAt             pgtype.Timestamptz
	UpdatedAt             pgtype.Timestamptz
}

// PathwayRow is the joined result of attestation_pathways + spaces
// (issuing + destination), returned by list and get-by-id queries.
type PathwayRow struct {
	Pathway
	IssuingSpaceName *string
	IssuingSpaceCode *string
	DestSpaceName    *string
	DestSpaceCode    *string
}

// CommunityUpdate holds a single attestation_community_updates row.
// The Pathway*/UserDisplayName fields are populated only by
// ListCommunityUpdates (the admin moderation queue needs pathway context to
// review a submission without a second lookup).
type CommunityUpdate struct {
	ID        pgtype.UUID
	PathwayID pgtype.UUID
	UserID    pgtype.UUID
	StepIndex *int32
	// StepID is the authoritative locator for step-targeted submissions
	// (guide-tool-binding.md — stable step identity); StepIndex is display
	// context only. NULL on legacy rows, which fall back to index patching.
	StepID         *string
	FeeEstimate    *string
	TurnaroundDays *int32
	Note           *string
	Status         string
	ReviewedBy     pgtype.UUID
	CreatedAt      pgtype.Timestamptz

	PathwayDocumentType  string
	IssuingSpaceName     *string
	DestinationSpaceName *string
	SubmitterName        *string
	ReviewerName         *string
}

// ListPathwaysFilter holds the filter parameters for listing pathways.
type ListPathwaysFilter struct {
	DestinationSpaceID pgtype.UUID // optional
	DocumentType       string      // optional
	IssuingSpaceID     pgtype.UUID // optional
	Status             string      // default: published
	IsActive           *bool       // default: true
	Limit              int32
	Offset             int32
}

// ListPathways returns a paginated, filtered list of attestation
// pathways. The query joins attestation_pathways with spaces for the
// issuing and destination jurisdictions.
func (s *Store) ListPathways(ctx context.Context, f ListPathwaysFilter) ([]PathwayRow, int64, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}

	if limit > 100 {
		limit = 100
	}

	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	params := gen.ListAttestationPathwaysParams{
		Status:       f.Status,
		IsActive:     f.IsActive,
		DestSpace:    f.DestinationSpaceID,
		HasDoctype:   f.DocumentType != "",
		DocumentType: strings.TrimSpace(f.DocumentType),
		IssuingSpace: f.IssuingSpaceID,
		LimitRows:    limit,
		OffsetRows:   offset,
	}

	rows, err := gen.New(s.pool.Reader).ListAttestationPathways(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("attestationguide: list pathways: %w", err)
	}

	out := make([]PathwayRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, pathwayRowFromGen(row))
	}

	total, err := gen.New(s.pool.Reader).CountAttestationPathways(ctx, gen.CountAttestationPathwaysParams{
		Status:       params.Status,
		IsActive:     params.IsActive,
		DestSpace:    params.DestSpace,
		HasDoctype:   params.HasDoctype,
		DocumentType: params.DocumentType,
		IssuingSpace: params.IssuingSpace,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("attestationguide: count pathways: %w", err)
	}

	return out, total, nil
}

// GetPathwayByID returns a single attestation pathway by its id, joining
// spaces for the issuing and destination jurisdictions. Returns any status
// (used by admin handlers). Public handlers must use GetPublishedPathwayByID
// to avoid leaking draft/ai_draft/pending/rejected pathways (BUG-001).
func (s *Store) GetPathwayByID(ctx context.Context, id pgtype.UUID) (PathwayRow, error) {
	return getPathwayRowQ(ctx, gen.New(s.pool.Reader), id)
}

// getPathwayRowQ loads the pathway through any querier so write paths can
// reload inside the write transaction — a post-commit reload can error
// after the write committed, reporting failure for a write that succeeded.
func getPathwayRowQ(ctx context.Context, q *gen.Queries, id pgtype.UUID) (PathwayRow, error) {
	row, err := q.GetAttestationPathwayByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PathwayRow{}, pgx.ErrNoRows
		}

		return PathwayRow{}, fmt.Errorf("attestationguide: get pathway by id: %w", err)
	}

	return pathwayRowFromGetGen(row), nil
}

// GetPublishedPathwayByID returns a single PUBLISHED, ACTIVE attestation
// pathway by its id. Used by public handlers (HandleGet, HandleExportPDF,
// SubmitCommunityUpdate) to prevent leaking draft/ai_draft/pending/rejected
// pathways to anonymous users (BUG-001).
func (s *Store) GetPublishedPathwayByID(ctx context.Context, id pgtype.UUID) (PathwayRow, error) {
	row, err := gen.New(s.pool.Reader).GetPublishedAttestationPathwayByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PathwayRow{}, pgx.ErrNoRows
		}

		return PathwayRow{}, fmt.Errorf("attestationguide: get published pathway by id: %w", err)
	}

	return pathwayRowFromPublishedGen(row), nil
}

// CreatePathway inserts a new attestation_pathways row.
// is_japabot_indexed is a GENERATED column and is NOT inserted.
func (s *Store) CreatePathway(ctx context.Context, p Pathway) (PathwayRow, error) {
	steps := p.PathwaySteps
	if steps == nil {
		steps = []byte("[]")
	}
	// Stable step identity (guide-tool-binding.md) — creation is a write
	// chokepoint for every pipeline (admin, generation, provisioning).
	steps, _ = repeater.EnsureIDs(steps)

	status := p.Status
	if status == "" {
		status = PathwayStatusPublished
	}

	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return PathwayRow{}, fmt.Errorf("attestationguide: create pathway: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	row, err := gen.New(tx).CreateAttestationPathway(ctx, gen.CreateAttestationPathwayParams{
		DocumentType:          p.DocumentType,
		IssuingSpaceID:        p.IssuingSpaceID,
		DestinationSpaceID:    p.DestinationSpaceID,
		ApostilleRequired:     p.ApostilleRequired,
		PathwaySteps:          steps,
		CommunityLastVerified: p.CommunityLastVerified,
		Status:                status,
		IsActive:              p.IsActive,
		AiGenerated:           p.AIGenerated,
		AiModel:               p.AIModel,
		AiPromptHash:          p.AIPromptHash,
		HitlReviewedBy:        p.HITLReviewedBy,
		HitlReviewedAt:        p.HITLReviewedAt,
		HitlReviewNotes:       p.HITLReviewNotes,
	})
	if err != nil {
		return PathwayRow{}, fmt.Errorf("attestationguide: create pathway: %w", err)
	}
	out := pathwayFromGen(
		row.ID, row.DocumentType, row.IssuingSpaceID, row.DestinationSpaceID,
		row.ApostilleRequired, row.PathwaySteps, row.CommunityLastVerified, row.Status,
		row.IsActive, row.AiGenerated, row.AiModel, row.AiPromptHash,
		row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes,
		isJapabotIndexed(row.IsJapabotIndexed), row.CreatedAt, row.UpdatedAt,
	)

	// New tool rows seed the CFV copy in the same transaction. Thereafter CFV
	// can win on public reads without risking a stale backfill shadowing later
	// admin edits — MutatePathway keeps the two write paths convergent.
	if err := syncPathwayStepsCFV(ctx, tx, out.ID, steps, "seed"); err != nil {
		return PathwayRow{}, err
	}

	// Reload inside the transaction — callers build their responses from
	// the joined row, and a post-commit reload failure must not error a
	// write that already committed.
	full, err := getPathwayRowQ(ctx, gen.New(tx), out.ID)
	if err != nil {
		return PathwayRow{}, fmt.Errorf("attestationguide: create pathway: reload: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return PathwayRow{}, fmt.Errorf("attestationguide: create pathway: commit: %w", err)
	}

	return full, nil
}

// GetPathwayForUpdate locks a pathway row inside the given transaction and
// returns it — the read-modify-write pair for UpdatePathwayInTx. Without the
// lock, two concurrent PATCHes each overwrite the other's changes (the
// update writes the full row).
func (s *Store) GetPathwayForUpdate(ctx context.Context, tx pgx.Tx, id pgtype.UUID) (Pathway, error) {
	row, err := gen.New(tx).GetAttestationPathwayForUpdate(ctx, id)
	if err != nil {
		return Pathway{}, err
	}

	return pathwayFromGen(
		row.ID, row.DocumentType, row.IssuingSpaceID, row.DestinationSpaceID,
		row.ApostilleRequired, row.PathwaySteps, row.CommunityLastVerified, row.Status,
		row.IsActive, row.AiGenerated, row.AiModel, row.AiPromptHash,
		row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes,
		isJapabotIndexed(row.IsJapabotIndexed), row.CreatedAt, row.UpdatedAt,
	), nil
}

// UpdatePathwayInTx is the only writer of mutable pathway fields — always
// pair it with GetPathwayForUpdate (see MutatePathway) so the
// read-modify-write happens under one row lock. A non-tx variant is
// deliberately omitted: calling it would silently lose concurrent updates
// because the UPDATE writes the full row.
// is_japabot_indexed is a GENERATED column and is NOT updated.
func (s *Store) UpdatePathwayInTx(ctx context.Context, tx pgx.Tx, id pgtype.UUID, p Pathway) error {
	return updatePathwayExec(ctx, tx, id, p)
}

func updatePathwayExec(ctx context.Context, ex gen.DBTX, id pgtype.UUID, p Pathway) error {
	steps := p.PathwaySteps
	if steps == nil {
		steps = []byte("[]")
	}
	// Stable step identity — new steps introduced by an admin replacement
	// gain ids here; existing ids are never rewritten.
	steps, _ = repeater.EnsureIDs(steps)

	cmd, err := gen.New(ex).UpdateAttestationPathway(ctx, gen.UpdateAttestationPathwayParams{
		DocumentType:          p.DocumentType,
		IssuingSpaceID:        p.IssuingSpaceID,
		DestinationSpaceID:    p.DestinationSpaceID,
		ApostilleRequired:     p.ApostilleRequired,
		PathwaySteps:          steps,
		CommunityLastVerified: p.CommunityLastVerified,
		Status:                p.Status,
		IsActive:              p.IsActive,
		AiGenerated:           p.AIGenerated,
		AiModel:               p.AIModel,
		AiPromptHash:          p.AIPromptHash,
		HitlReviewNotes:       p.HITLReviewNotes,
		ID:                    id,
	})
	if err != nil {
		return fmt.Errorf("attestationguide: update pathway: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// MutatePathway locks a pathway row FOR UPDATE, applies fn to it, writes
// it back, and commits — one atomic read-modify-write. fn mutates the
// locked row in place; a fn error rolls the transaction back untouched.
// syncStepsToCFV must be true only when the caller intentionally edited
// pathway_steps; lifecycle-only patches must not overwrite community CFV
// with the stale admin-authored base. pgx.ErrNoRows propagates for a missing id.
func (s *Store) MutatePathway(ctx context.Context, id pgtype.UUID, syncStepsToCFV bool, fn func(*Pathway) error) error {
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("attestationguide: mutate pathway: begin tx: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	p, err := s.GetPathwayForUpdate(ctx, tx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("attestationguide: mutate pathway: lock: %w", err)
	}

	if err := fn(&p); err != nil {
		return err
	}

	if err := s.UpdatePathwayInTx(ctx, tx, id, p); err != nil {
		return err
	}

	if syncStepsToCFV {
		steps := p.PathwaySteps
		if steps == nil {
			steps = []byte("[]")
		}
		if err := syncPathwayStepsCFV(ctx, tx, id, steps, "admin"); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("attestationguide: mutate pathway: commit: %w", err)
	}

	return nil
}

// ApprovePathway performs the HITL approval: sets hitl_reviewed_by,
// hitl_reviewed_at = now(), status = 'published', recomputes
// apostille_required from the Hague Convention lookup (BUG-002), and sets
// community_last_verified = now()::date if it was NULL (BUG-003).
// Optionally records review notes.
func (s *Store) ApprovePathway(ctx context.Context, id, reviewerID pgtype.UUID, apostilleRequired bool, notes *string) error {
	// status != 'published' in the WHERE closes the TOCTOU window: two
	// concurrent approvals can both pass the service-level check, but only
	// the first write lands — the second affects 0 rows.
	cmd, err := gen.New(s.pool.Writer).ApproveAttestationPathway(ctx, gen.ApproveAttestationPathwayParams{
		Reviewer:          reviewerID,
		Notes:             notes,
		ApostilleRequired: apostilleRequired,
		ID:                id,
	})
	if err != nil {
		return fmt.Errorf("attestationguide: approve pathway: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// CreateCommunityUpdate inserts a new attestation_community_updates row
// in 'pending' status.
func (s *Store) CreateCommunityUpdate(ctx context.Context, u CommunityUpdate) (CommunityUpdate, error) {
	row, err := gen.New(s.pool.Writer).CreateAttestationCommunityUpdate(ctx, gen.CreateAttestationCommunityUpdateParams{
		PathwayID:      u.PathwayID,
		UserID:         u.UserID,
		StepIndex:      u.StepIndex,
		StepID:         u.StepID,
		FeeEstimate:    u.FeeEstimate,
		TurnaroundDays: u.TurnaroundDays,
		Note:           u.Note,
		Status:         u.Status,
	})
	if err != nil {
		return CommunityUpdate{}, fmt.Errorf("attestationguide: create community update: %w", err)
	}

	return CommunityUpdate{
		ID: row.ID, PathwayID: row.PathwayID, UserID: row.UserID, StepIndex: row.StepIndex,
		StepID: row.StepID, FeeEstimate: row.FeeEstimate, TurnaroundDays: row.TurnaroundDays,
		Note: row.Note, Status: row.Status, ReviewedBy: row.ReviewedBy, CreatedAt: row.CreatedAt,
	}, nil
}

// ReviewCommunityUpdate sets the status of a community update to
// approved or rejected and records the reviewer. The ID scopes
// the update through its parent pathway to prevent cross-platform access.
func (s *Store) ReviewCommunityUpdate(ctx context.Context, id, reviewerID pgtype.UUID, status string) error {
	// status='pending' in the WHERE closes the TOCTOU window: two
	// concurrent reviews can both pass the service-level pending check,
	// but only the first write lands — the second affects 0 rows.
	cmd, err := gen.New(s.pool.Writer).ReviewAttestationCommunityUpdate(ctx, gen.ReviewAttestationCommunityUpdateParams{
		Status:   status,
		Reviewer: reviewerID,
		ID:       id,
	})
	if err != nil {
		return fmt.Errorf("attestationguide: review community update: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// pathwayStepsFieldID resolves the shared guide_attestation_fields schema
// field used for the tool entity's pathway_steps CFV row.
func pathwayStepsFieldID(ctx context.Context, tx pgx.Tx) (pgtype.UUID, error) {

	id, err := gen.New(tx).GetAttestationPathwayStepsFieldID(ctx)
	if err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// syncPathwayStepsCFV mirrors the pathway steps into CFV when the shared
// schema is installed. A missing field definition means the wiki/custom-field
// surface is not configured; the typed base write still succeeds rather than
// making tool administration depend on removable seed data.
func syncPathwayStepsCFV(ctx context.Context, tx pgx.Tx, pathwayID pgtype.UUID, steps []byte, source string) error {
	fieldID, err := pathwayStepsFieldID(ctx, tx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}

	return upsertPathwayStepsCFV(ctx, tx, fieldID, pathwayID, steps, source)
}

// upsertPathwayStepsCFV writes the canonical tool-entity custom field value
// in the same transaction as the compatibility projection update. The insert
// leaves the typed value columns NULL; conflict updates clear them so a
// repeater value can never split across storage slots.
func upsertPathwayStepsCFV(ctx context.Context, tx pgx.Tx, fieldID, pathwayID pgtype.UUID, steps []byte, source string) error {

	if err := gen.New(tx).UpsertAttestationStepsCFV(ctx, gen.UpsertAttestationStepsCFVParams{
		FieldID:   fieldID,
		EntityID:  pathwayID,
		ValueJson: steps,
		Source:    source,
	}); err != nil {
		return fmt.Errorf("attestationguide: upsert pathway_steps cfv: %w", err)
	}

	return nil
}

// ApplyApprovedUpdateToPathway patches the parent pathway's pathway_steps
// JSONB with the approved community update values (fee_estimate /
// turnaround_days at the given step) and bumps community_last_verified
// to today (BUG-003 + BUG-004). If both locators are absent the steps are
// not patched (general note update) but community_last_verified is still
// bumped.
//
// stepID is the authoritative locator (guide-tool-binding.md — stable step
// identity): it is resolved to an array position HERE, under the row lock
// on the effective patch base, so an admin reorder anywhere in the pipeline
// cannot redirect the patch to the wrong step. An id that no longer
// resolves is a visible error. stepIndex is the legacy fallback for rows
// recorded before ids existed.
func (s *Store) ApplyApprovedUpdateToPathway(ctx context.Context, pathwayID pgtype.UUID, stepID string, stepIndex *int32, feeEstimate *string, turnaroundDays *int32) error {
	// Read-modify-write inside a writer transaction with FOR UPDATE so a
	// concurrent approval cannot clobber an in-flight steps patch.
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("attestationguide: apply update: begin tx: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	// Load current pathway_steps so we can patch in Go (cleaner than nested
	// jsonb_set SQL for conditional fields).
	steps, err := gen.New(tx).LoadAttestationPathwayStepsForUpdate(ctx, pathwayID)
	if err != nil {
		return fmt.Errorf("attestationguide: apply update: load steps: %w", err)
	}

	fieldID, err := pathwayStepsFieldID(ctx, tx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("attestationguide: apply update: pathway_steps field lookup: %w", err)
	}

	// CFV is canonical for community-editable pathway steps. Use it as the
	// patch base when present so a wiki/field-ops change is not overwritten by
	// a stale compatibility projection.
	var cfvSteps []byte
	if fieldID.Valid {
		if cfvSteps, err = gen.New(tx).LoadAttestationStepsCFV(ctx, gen.LoadAttestationStepsCFVParams{
			FieldID:  fieldID,
			EntityID: pathwayID,
		}); err == nil {
			if isJSONArray(cfvSteps) {
				steps = cfvSteps
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("attestationguide: apply update: load pathway_steps cfv: %w", err)
		}
	}

	if stepID != "" || stepIndex != nil {
		var arr []map[string]any
		if err := json.Unmarshal(steps, &arr); err != nil {
			return fmt.Errorf("attestationguide: apply update: decode steps: %w", err)
		}

		idx := -1
		if stepID != "" {
			// Resolve against the effective patch base inside this tx — the
			// array may have been reordered or edited since submission.
			raw, _ := json.Marshal(arr)
			idx = repeater.IndexOfID(raw, stepID)
			if idx < 0 {
				return fmt.Errorf("attestationguide: apply update: step_id %q no longer exists in this pathway", stepID)
			}
		} else {
			idx = int(*stepIndex)
			if idx < 0 || idx >= len(arr) {
				// Submit-side validation covers this, but a step list can shrink
				// between submission and review — fail visibly rather than bump
				// community_last_verified on a no-op patch.
				return fmt.Errorf("attestationguide: apply update: step_index %d out of range (%d steps)", idx, len(arr))
			}
		}

		// A JSON null element decodes as a nil map — assigning into it would
		// panic. A null step has no place to put fee/turnaround fields, so
		// fail visibly instead.
		if arr[idx] == nil {
			return fmt.Errorf("attestationguide: apply update: step_index %d is not a step object", idx)
		}

		if feeEstimate != nil {
			arr[idx]["fee_estimate"] = *feeEstimate
		}

		if turnaroundDays != nil {
			arr[idx]["turnaround_days"] = *turnaroundDays
		}

		patched, err := json.Marshal(arr)
		if err != nil {
			return fmt.Errorf("attestationguide: apply update: encode steps: %w", err)
		}

		steps = patched
	}

	cmd, err := gen.New(tx).WriteAttestationPatchedSteps(ctx, gen.WriteAttestationPatchedStepsParams{
		Steps: steps,
		ID:    pathwayID,
	})
	if err != nil {
		return fmt.Errorf("attestationguide: apply update: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	if fieldID.Valid {
		if err := upsertPathwayStepsCFV(ctx, tx, fieldID, pathwayID, steps, "community"); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("attestationguide: apply update: commit: %w", err)
	}

	return nil
}

// GetCommunityUpdateByID returns a single attestation_community_updates
// row by its id, scoped through the parent pathway's platform.
func (s *Store) GetCommunityUpdateByID(ctx context.Context, id pgtype.UUID) (CommunityUpdate, error) {
	row, err := gen.New(s.pool.Reader).GetAttestationCommunityUpdateByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CommunityUpdate{}, pgx.ErrNoRows
		}

		return CommunityUpdate{}, fmt.Errorf("attestationguide: get community update by id: %w", err)
	}

	return communityUpdateFromJoined(row), nil
}

// ListCommunityUpdatesFilter holds filter parameters for listing community
// updates in the admin moderation queue (BUG-005).
type ListCommunityUpdatesFilter struct {
	Status string // optional; default: pending
	Limit  int32
	Offset int32
}

// ListCommunityUpdates returns a paginated list of attestation_community_updates
// scoped to the platform via the parent pathway. Used by the admin moderation
// queue (GET /admin/attestation/updates — BUG-005).
func (s *Store) ListCommunityUpdates(ctx context.Context, f ListCommunityUpdatesFilter) ([]CommunityUpdate, int64, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}

	if limit > 200 {
		limit = 200
	}

	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	rows, err := gen.New(s.pool.Reader).ListAttestationCommunityUpdates(ctx, gen.ListAttestationCommunityUpdatesParams{
		Status:     f.Status,
		LimitRows:  limit,
		OffsetRows: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("attestationguide: list community updates: %w", err)
	}

	out := make([]CommunityUpdate, 0, len(rows))
	for _, row := range rows {
		out = append(out, communityUpdateFromListGen(row))
	}

	total, err := gen.New(s.pool.Reader).CountAttestationCommunityUpdates(ctx, f.Status)
	if err != nil {
		return nil, 0, fmt.Errorf("attestationguide: count community updates: %w", err)
	}

	return out, total, nil
}

// AdminListFilter holds filter parameters for the admin pathway list.
type AdminListFilter struct {
	Status             string      // optional
	DocumentType       string      // optional
	DestinationSpaceID pgtype.UUID // optional
	IsActive           *bool       // optional
	Search             string      // optional — q param (BUG-004)
	SortBy             string      // optional — column key (BUG-004)
	SortDir            string      // optional — "asc" | "desc" (BUG-004)
	Limit              int32
	Offset             int32
}

// adminSortColumn maps a frontend column key to a qualified SQL column.
// Only whitelisted columns are accepted to prevent SQL injection (BUG-004).
var adminSortColumns = map[string]string{
	"document_type":          "p.document_type",
	"issuing_space_name":     "iss.name",
	"destination_space_name": "ds.name",
	"status":                 "p.status",
	"updated_at":             "p.updated_at",
	"created_at":             "p.created_at",
}

// AdminList returns all attestation pathways (any status) for the
// moderation queue.
func (s *Store) AdminList(ctx context.Context, f AdminListFilter) ([]PathwayRow, int64, error) {
	// BUG-004: search wildcards are escaped here so the static ILIKE sees
	// literal-only input; sort keys are whitelist-validated before binding.
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Search)

	sortKey := ""
	if _, ok := adminSortColumns[f.SortBy]; ok {
		sortKey = f.SortBy
	}

	orderDir := "desc"
	if strings.ToLower(f.SortDir) == "asc" {
		orderDir = "asc"
	}

	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}

	if limit > 200 {
		limit = 200
	}

	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	params := gen.AdminListAttestationPathwaysParams{
		Status:       f.Status,
		HasDoctype:   f.DocumentType != "",
		DocumentType: strings.TrimSpace(f.DocumentType),
		DestSpace:    f.DestinationSpaceID,
		IsActive:     f.IsActive,
		Search:       escaped,
		SortKey:      sortKey,
		SortDir:      orderDir,
		LimitRows:    limit,
		OffsetRows:   offset,
	}

	rows, err := gen.New(s.pool.Reader).AdminListAttestationPathways(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("attestationguide: admin list pathways: %w", err)
	}

	out := make([]PathwayRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, pathwayRowFromAdminGen(row))
	}

	total, err := gen.New(s.pool.Reader).CountAdminAttestationPathways(ctx, gen.CountAdminAttestationPathwaysParams{
		Status:       params.Status,
		HasDoctype:   params.HasDoctype,
		DocumentType: params.DocumentType,
		DestSpace:    params.DestSpace,
		IsActive:     params.IsActive,
		Search:       params.Search,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("attestationguide: count admin pathways: %w", err)
	}

	return out, total, nil
}
