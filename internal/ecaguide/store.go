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

func scanGuides(rows pgx.Rows) ([]GuideRow, error) {
	var out []GuideRow

	for rows.Next() {
		var g GuideRow
		if err := rows.Scan(&g.ID, &g.DestinationSpaceID, &g.DestinationSpaceName,
			&g.ProviderID, &g.ProviderSlug, &g.ProviderName,
			&g.Purpose, &g.PathwaySteps, &g.FeeEstimate, &g.Currency,
			&g.TimelineEstimate, &g.DocumentsRequired, &g.AcceptedFor,
			&g.OfficialURL, &g.SourceURLLastChecked, &g.Status, &g.IsActive,
			&g.AIGenerated, &g.HITLReviewedAt, &g.IsJapabotIndexed,
			&g.CreatedAt, &g.UpdatedAt, &g.AIModel, &g.AIPromptHash); err != nil {
			return nil, err
		}

		out = append(out, g)
	}

	return out, rows.Err()
}

// ListProviders returns active providers, optionally filtered to those
// with a published guide at a destination.
func (s *Store) ListProviders(ctx context.Context, destSpaceID pgtype.UUID) ([]ProviderRow, error) {
	q := `SELECT id, slug, name, website, is_active FROM eca_providers WHERE is_active`

	args := []any{}
	if destSpaceID.Valid {
		args = append(args, destSpaceID)
		q += ` AND id IN (SELECT provider_id FROM eca_guides
		        WHERE destination_space_id = $1 AND status = 'published' AND is_active)`
	}

	q += ` ORDER BY name`

	rows, err := s.pool.Reader.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ProviderRow

	for rows.Next() {
		var p ProviderRow
		if err := rows.Scan(&p.ID, &p.Slug, &p.Name, &p.Website, &p.IsActive); err != nil {
			return nil, err
		}

		out = append(out, p)
	}

	return out, rows.Err()
}

// ListGuides returns published guides filtered by dest/purpose/provider.
// The provider filter accepts either the provider slug ("wes") or the
// provider UUID — both public surfaces send the UUID.
func (s *Store) ListGuides(ctx context.Context, destSpaceID pgtype.UUID, purpose, provider string) ([]GuideRow, error) {
	q := guideSelect + ` WHERE g.status = 'published' AND g.is_active`
	args := []any{}

	add := func(cond string, v any) {
		args = append(args, v)
		q += ` AND ` + cond + ` = $` + itoa(len(args))
	}
	if destSpaceID.Valid {
		add(`g.destination_space_id`, destSpaceID)
	}

	if purpose != "" {
		add(`g.purpose`, purpose)
	}

	if provider != "" {
		var pid pgtype.UUID
		if err := pid.Scan(provider); err == nil && pid.Valid {
			add(`g.provider_id`, pid)
		} else {
			add(`p.slug`, provider)
		}
	}

	q += ` ORDER BY s.name, p.name`

	rows, err := s.pool.Reader.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}

	defer rows.Close()

	return scanGuides(rows)
}

// GetGuide returns one published guide by id. Draft/rejected guides are
// admin-surface only — the public detail route must not expose them.
func (s *Store) GetGuide(ctx context.Context, id pgtype.UUID) (GuideRow, error) {
	rows, err := s.pool.Reader.Query(ctx, guideSelect+` WHERE g.id = $1 AND g.status = 'published' AND g.is_active`, id)
	if err != nil {
		return GuideRow{}, err
	}

	defer rows.Close()

	guides, err := scanGuides(rows)
	if err != nil {
		return GuideRow{}, err
	}

	if len(guides) == 0 {
		return GuideRow{}, pgx.ErrNoRows
	}

	return guides[0], nil
}

// GetGuideAnyStatus returns a guide by id regardless of status — the
// editorial hook's explicit guide_id claim must resolve draft rows too:
// a draft owns its combination even before publication (attestation
// precedent: GetPathwayByID is any-status).
func (s *Store) GetGuideAnyStatus(ctx context.Context, id pgtype.UUID) (GuideRow, error) {
	rows, err := s.pool.Reader.Query(ctx, guideSelect+` WHERE g.id = $1`, id)
	if err != nil {
		return GuideRow{}, err
	}

	defer rows.Close()

	guides, err := scanGuides(rows)
	if err != nil {
		return GuideRow{}, err
	}

	if len(guides) == 0 {
		return GuideRow{}, pgx.ErrNoRows
	}

	return guides[0], nil
}

// CompareGuides returns published guides for a destination across a set
// of provider ids (side-by-side comparison).
func (s *Store) CompareGuides(ctx context.Context, destSpaceID pgtype.UUID, providerIDs []pgtype.UUID) ([]GuideRow, error) {
	rows, err := s.pool.Reader.Query(ctx,
		guideSelect+` WHERE g.destination_space_id = $1 AND g.provider_id = ANY($2)
		              AND g.status = 'published' AND g.is_active
		              ORDER BY p.name, g.purpose`, destSpaceID, providerIDs)
	if err != nil {
		return nil, err
	}

	defer rows.Close()

	return scanGuides(rows)
}

// ListApprovedUpdates returns approved community updates for a guide.
// Bounded — a heavily-reported guide must not grow the public detail
// payload without limit.
func (s *Store) ListApprovedUpdates(ctx context.Context, guideID pgtype.UUID) ([]UpdateRow, error) {
	rows, err := s.pool.Reader.Query(ctx, `
		SELECT u.id, u.guide_id, u.user_id, up.display_name,
		       usr.verified, usr.verification_type,
		       u.step_index, u.step_id, u.fee_estimate, u.turnaround_days, u.note, u.status, u.created_at
		FROM eca_community_updates u
		LEFT JOIN user_profiles up ON up.user_id = u.user_id
		LEFT JOIN users usr ON usr.id = u.user_id
		WHERE u.guide_id = $1 AND u.status = 'approved' AND u.deleted_at IS NULL
		ORDER BY u.created_at DESC
		LIMIT 200`, guideID)
	if err != nil {
		return nil, err
	}

	defer rows.Close()

	return scanUpdates(rows)
}

func scanUpdates(rows pgx.Rows) ([]UpdateRow, error) {
	var out []UpdateRow

	for rows.Next() {
		var u UpdateRow
		if err := rows.Scan(&u.ID, &u.GuideID, &u.UserID, &u.UserName,
			&u.UserVerified, &u.UserVerificationType,
			&u.StepIndex, &u.StepID, &u.FeeEstimate, &u.TurnaroundDays, &u.Note, &u.Status, &u.CreatedAt); err != nil {
			return nil, err
		}

		out = append(out, u)
	}

	return out, rows.Err()
}

// CreateCommunityUpdate inserts a pending community update (auth member).
// The guide must be published — otherwise pgx.ErrNoRows.
func (s *Store) CreateCommunityUpdate(ctx context.Context, guideID, userID pgtype.UUID, stepIndex *int32, stepID string, feeEstimate string, turnaroundDays *int32, note string) (pgtype.UUID, error) {
	var id pgtype.UUID
	err := s.pool.Writer.QueryRow(ctx, `
		INSERT INTO eca_community_updates
		  (guide_id, user_id, step_index, step_id, fee_estimate, turnaround_days, note)
		SELECT $1, $2, $3, NULLIF($4,''), NULLIF($5,''), $6, NULLIF($7,'')
		WHERE EXISTS (
			SELECT 1 FROM eca_guides g
			WHERE g.id = $1 AND g.status = 'published' AND g.is_active)
		RETURNING id`, guideID, userID, stepIndex, stepID, feeEstimate, turnaroundDays, note).Scan(&id)

	return id, err
}

// AdminListGuides returns guides in any status (admin). sort is the admin
// "key:dir" param resolved through guideSortColumns only; q is a free-text
// ILIKE on purpose/provider/destination.
func (s *Store) AdminListGuides(ctx context.Context, destSpaceID pgtype.UUID, status, sort, q string, page, limit int32) ([]GuideRow, int64, error) {
	where := ` WHERE true`

	args := []any{}
	if destSpaceID.Valid {
		args = append(args, destSpaceID)
		where += ` AND g.destination_space_id = $` + itoa(len(args))
	}

	if status != "" {
		args = append(args, status)
		where += ` AND g.status = $` + itoa(len(args))
	}

	if q != "" {
		args = append(args, "%"+q+"%")
		where += ` AND (g.purpose ILIKE $` + itoa(len(args)) +
			` OR p.name ILIKE $` + itoa(len(args)) +
			` OR s.name ILIKE $` + itoa(len(args)) + `)`
	}

	var total int64
	if err := s.pool.Reader.QueryRow(ctx,
		`SELECT count(*) FROM eca_guides g
		 LEFT JOIN eca_providers p ON p.id = g.provider_id
		 LEFT JOIN spaces s ON s.id = g.destination_space_id`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	orderBy := "g.updated_at DESC"
	if col, dir, ok := parseGuideSort(sort); ok {
		orderBy = col + " " + dir
	}

	args = append(args, limit, (page-1)*limit)

	rows, err := s.pool.Reader.Query(ctx,
		guideSelect+where+` ORDER BY `+orderBy+` LIMIT $`+itoa(len(args)-1)+` OFFSET $`+itoa(len(args)), args...)
	if err != nil {
		return nil, 0, err
	}

	defer rows.Close()

	guides, err := scanGuides(rows)

	return guides, total, err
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

	var id pgtype.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO eca_guides
		  (destination_space_id, provider_id, purpose, pathway_steps,
		   fee_estimate, currency, timeline_estimate, documents_required,
		   accepted_for, official_url, status, ai_generated, ai_model, ai_prompt_hash,
		   guide_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,''),$11,$12,$13,$14,NULLIF($15,'')::uuid)
		RETURNING id`,
		g.DestinationSpaceID, g.ProviderID, g.Purpose, steps,
		g.FeeEstimate, g.Currency, g.TimelineEstimate, g.DocumentsRequired,
		g.AcceptedFor, strOrEmpty(g.OfficialURL), g.Status, g.AIGenerated,
		g.AIModel, g.AIPromptHash, uuidOrEmpty(g.GuideID)).Scan(&id); err != nil {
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
	if err := tx.QueryRow(ctx,
		"SELECT fee_estimate, currency, timeline_estimate, official_url, documents_required, accepted_for FROM eca_guides WHERE id = $1",
		id,
	).Scan(&prev.fee, &prev.currency, &prev.timeline, &prev.officialURL, &prev.docs, &prev.acceptedFor); err != nil {
		return fmt.Errorf("ecaguide: update guide: pre-read: %w", err)
	}

	res, err := tx.Exec(ctx, `
		UPDATE eca_guides SET
		  purpose = COALESCE(NULLIF($2,''), purpose),
		  pathway_steps = COALESCE($3, pathway_steps),
		  fee_estimate = COALESCE($4, fee_estimate),
		  currency = COALESCE($5, currency),
		  timeline_estimate = COALESCE($6, timeline_estimate),
		  documents_required = COALESCE($7, documents_required),
		  accepted_for = COALESCE($8, accepted_for),
		  official_url = COALESCE($9, official_url),
		  status = COALESCE(NULLIF($10,''), status),
		  is_active = COALESCE($11, is_active),
		  updated_at = now()
		WHERE id = $1`,
		id, g.Purpose, nullBytes(g.PathwaySteps), g.FeeEstimate, g.Currency,
		g.TimelineEstimate, nullBytes(g.DocumentsRequired), nullBytes(g.AcceptedFor),
		g.OfficialURL, g.Status, g.IsActive)
	if err != nil {
		return err
	}

	if res.RowsAffected() == 0 {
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
	res, err := s.pool.Writer.Exec(ctx, `
		UPDATE eca_guides
		SET status = 'published', hitl_reviewed_by = $2, hitl_reviewed_at = now(),
		    is_active = true,
		    hitl_review_notes = NULLIF($3,''), updated_at = now()
		WHERE id = $1 AND status IN ('draft','ai_draft','pending')`, id, reviewerID, notes)
	if err != nil {
		return err
	}

	if res.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// AdminListUpdates returns community updates for moderation (admin).
// Supports status filter, free-text q (note/fee/reporter/guide context)
// and whitelisted "key:dir" sort — same contract as AdminListGuides.
func (s *Store) AdminListUpdates(ctx context.Context, status, sort, q string, page, limit int32) ([]UpdateRow, int64, error) {
	from := ` FROM eca_community_updates u
		LEFT JOIN user_profiles up ON up.user_id = u.user_id
		LEFT JOIN users usr ON usr.id = u.user_id
		LEFT JOIN eca_guides g ON g.id = u.guide_id
		LEFT JOIN eca_providers p ON p.id = g.provider_id
		LEFT JOIN spaces s ON s.id = g.destination_space_id`
	where := ` WHERE u.deleted_at IS NULL`

	args := []any{}
	if status != "" {
		args = append(args, status)
		where += ` AND u.status = $` + itoa(len(args))
	}

	if q != "" {
		args = append(args, "%"+q+"%")
		ph := `$` + itoa(len(args))
		where += ` AND (u.note ILIKE ` + ph + ` OR u.fee_estimate ILIKE ` + ph +
			` OR up.display_name ILIKE ` + ph + ` OR p.name ILIKE ` + ph + ` OR s.name ILIKE ` + ph + `)`
	}

	var total int64
	if err := s.pool.Reader.QueryRow(ctx,
		`SELECT count(*)`+from+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	orderBy := ` ORDER BY u.created_at DESC`
	if col, dir, ok := parseUpdateSort(sort); ok {
		orderBy = ` ORDER BY ` + col + ` ` + dir
	}

	args = append(args, limit, (page-1)*limit)

	rows, err := s.pool.Reader.Query(ctx, `
		SELECT u.id, u.guide_id, u.user_id, up.display_name,
		       usr.verified, usr.verification_type,
		       u.step_index, u.step_id, u.fee_estimate, u.turnaround_days, u.note, u.status, u.created_at,
		       s.name AS destination_space_name, p.name AS provider_name, g.purpose`+
		from+where+orderBy+` LIMIT $`+itoa(len(args)-1)+` OFFSET $`+itoa(len(args)), args...)
	if err != nil {
		return nil, 0, err
	}

	defer rows.Close()

	var updates []UpdateRow

	for rows.Next() {
		var u UpdateRow
		if err := rows.Scan(&u.ID, &u.GuideID, &u.UserID, &u.UserName,
			&u.UserVerified, &u.UserVerificationType,
			&u.StepIndex, &u.StepID, &u.FeeEstimate, &u.TurnaroundDays, &u.Note, &u.Status, &u.CreatedAt,
			&u.DestinationSpaceName, &u.ProviderName, &u.GuidePurpose); err != nil {
			return nil, 0, err
		}

		updates = append(updates, u)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	return updates, total, nil
}

// ModerateUpdate approves or rejects a community update (admin).
func (s *Store) ModerateUpdate(ctx context.Context, id, reviewerID pgtype.UUID, status string) error {
	res, err := s.pool.Writer.Exec(ctx, `
		UPDATE eca_community_updates
		SET status = $2, reviewed_by = $3
		WHERE id = $1 AND status = 'pending' AND deleted_at IS NULL`, id, status, reviewerID)
	if err != nil {
		return err
	}

	if res.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// guideStepsFieldID resolves the shared guide_eca_fields schema field used
// for the tool entity's pathway_steps CFV row.
func guideStepsFieldID(ctx context.Context, tx pgx.Tx) (pgtype.UUID, error) {
	const q = `
SELECT f.id
FROM custom_fields f
JOIN custom_field_groups g ON g.id = f.group_id
WHERE g.slug = 'guide_eca_fields'
  AND f.key = 'pathway_steps'
LIMIT 1
`

	var id pgtype.UUID
	if err := tx.QueryRow(ctx, q).Scan(&id); err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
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
	const q = `
INSERT INTO custom_field_values (
    field_id, entity_type, entity_id, value_json, source, created_at, updated_at
) VALUES ($1, 'eca_guide', $2, $3, NULLIF($4, ''), now(), now())
ON CONFLICT (field_id, entity_type, entity_id) DO UPDATE
SET value_text = NULL,
    value_number = NULL,
    value_bool = NULL,
    value_date = NULL,
    value_json = EXCLUDED.value_json,
    source = EXCLUDED.source,
    updated_at = now()
`

	if _, err := tx.Exec(ctx, q, fieldID, guideID, steps, source); err != nil {
		return fmt.Errorf("ecaguide: upsert pathway_steps cfv: %w", err)
	}

	return nil
}

// GetUpdateByID loads a single community update row (any status).
func (s *Store) GetUpdateByID(ctx context.Context, id pgtype.UUID) (UpdateRow, error) {
	var r UpdateRow
	err := s.pool.Reader.QueryRow(ctx, `
		SELECT id, guide_id, user_id, step_index, step_id, fee_estimate,
		       turnaround_days, note, status, created_at
		FROM eca_community_updates
		WHERE id = $1 AND deleted_at IS NULL`, id).Scan(
		&r.ID, &r.GuideID, &r.UserID, &r.StepIndex, &r.StepID, &r.FeeEstimate,
		&r.TurnaroundDays, &r.Note, &r.Status, &r.CreatedAt)

	return r, err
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

	const loadQ = `SELECT pathway_steps FROM eca_guides WHERE id = $1 FOR UPDATE`

	var steps []byte
	if err := tx.QueryRow(ctx, loadQ, guideID).Scan(&steps); err != nil {
		return fmt.Errorf("ecaguide: apply update: load steps: %w", err)
	}

	fieldID, err := guideStepsFieldID(ctx, tx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("ecaguide: apply update: pathway_steps field lookup: %w", err)
	}

	// CFV is canonical for community-editable pathway steps. Use it as the
	// patch base when present so an intervening change is not overwritten by
	// a stale compatibility projection.
	var cfvSteps []byte
	const cfvLoadQ = `
SELECT value_json
FROM custom_field_values
WHERE field_id = $1 AND entity_type = 'eca_guide' AND entity_id = $2
`
	if fieldID.Valid {
		if err := tx.QueryRow(ctx, cfvLoadQ, fieldID, guideID).Scan(&cfvSteps); err == nil {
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

	const q = `
UPDATE eca_guides
SET pathway_steps = $2,
    updated_at    = now()
WHERE id = $1`

	cmd, err := tx.Exec(ctx, q, guideID, steps)
	if err != nil {
		return fmt.Errorf("ecaguide: apply update: %w", err)
	}

	if cmd.RowsAffected() == 0 {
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

func itoa(i int) string {
	if i < 1 {
		return "1"
	}

	var buf [4]byte

	p := len(buf)
	for i > 0 {
		p--
		buf[p] = byte('0' + i%10)
		i /= 10
	}

	return string(buf[p:])
}

func strOrEmpty(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}

func nullBytes(b []byte) any {
	if len(b) == 0 {
		return nil
	}

	return b
}

// RejectGuide marks a pending/draft guide rejected (HITL).
func (s *Store) RejectGuide(ctx context.Context, id, reviewerID pgtype.UUID, notes string) error {
	res, err := s.pool.Writer.Exec(ctx, `
		UPDATE eca_guides
		SET status = 'rejected', hitl_reviewed_by = $2, hitl_reviewed_at = now(),
		    is_active = false,
		    hitl_review_notes = NULLIF($3,''), updated_at = now()
		WHERE id = $1 AND status IN ('draft','ai_draft','pending')`, id, reviewerID, notes)
	if err != nil {
		return err
	}

	if res.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// DeleteGuide removes a non-published guide. Published guides are
// protected — deactivate them instead (is_active=false).
func (s *Store) DeleteGuide(ctx context.Context, id pgtype.UUID) error {
	res, err := s.pool.Writer.Exec(ctx, `
		DELETE FROM eca_guides
		WHERE id = $1 AND status IN ('draft','ai_draft','pending','rejected')`, id)
	if err != nil {
		return err
	}

	if res.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// AdminListProviders returns providers including inactive, paginated
// (admin). The catalog is small but the contract matches the other admin
// list endpoints.
func (s *Store) AdminListProviders(ctx context.Context, sort, q string, page, limit int32) ([]ProviderRow, int64, error) {
	where := ` WHERE true`
	args := []any{}
	if q != "" {
		args = append(args, "%"+q+"%")
		ph := `$` + itoa(len(args))
		where += ` AND (name ILIKE ` + ph + ` OR slug ILIKE ` + ph + ` OR website ILIKE ` + ph + `)`
	}

	// The pre-conversion builder wrapped the term in ILIKE wildcards
	// Go-side; empty q stays empty so the query's ''-check disables the
	// filter arm — same truth table as the dynamic WHERE.
	search := q
	if search != "" {
		search = "%" + search + "%"
	}
	total, err := gen.New(s.pool.Reader).CountECAProvidersAdmin(ctx, search)
	if err != nil {
		return nil, 0, err
	}

	orderBy := ` ORDER BY name`
	if col, dir, ok := parseProviderSort(sort); ok {
		orderBy = ` ORDER BY ` + col + ` ` + dir
	}

	args = append(args, limit, (page-1)*limit)
	limitPh := `$` + itoa(len(args)-1)
	offsetPh := `$` + itoa(len(args))

	rows, err := s.pool.Reader.Query(ctx, `
		SELECT id, slug, name, website, is_active
		FROM eca_providers`+where+orderBy+`
		LIMIT `+limitPh+` OFFSET `+offsetPh, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []ProviderRow

	for rows.Next() {
		var p ProviderRow
		if err := rows.Scan(&p.ID, &p.Slug, &p.Name, &p.Website, &p.IsActive); err != nil {
			return nil, 0, err
		}

		out = append(out, p)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	return out, total, nil
}

// guideSortColumns maps admin sortable column keys to safe SQL
// expressions — anything not in the map falls back to updated_at DESC so
// user input can never inject into ORDER BY.
var guideSortColumns = map[string]string{
	"destination_space_name": "s.name",
	"provider_name":          "p.name",
	"purpose":                "g.purpose",
	"status":                 "g.status",
	"created_at":             "g.created_at",
	"updated_at":             "g.updated_at",
}

// providerSortColumns maps admin sortable provider column keys to safe SQL
// expressions — anything not in the map falls back to name ASC.
var providerSortColumns = map[string]string{
	"name":       "name",
	"slug":       "slug",
	"website":    "website",
	"is_active":  "is_active",
	"created_at": "created_at",
}

// updateSortColumns maps admin sortable community-update column keys to
// safe SQL expressions — anything not in the map falls back to
// created_at DESC.
var updateSortColumns = map[string]string{
	"created_at":             "u.created_at",
	"status":                 "u.status",
	"step_index":             "u.step_index",
	"turnaround_days":        "u.turnaround_days",
	"user_name":              "up.display_name",
	"provider_name":          "p.name",
	"destination_space_name": "s.name",
}

// parseUpdateSort parses the admin "key:dir" sort param into a whitelisted
// column + direction.
func parseUpdateSort(param string) (string, string, bool) {
	key, dir, _ := strings.Cut(param, ":")

	col, ok := updateSortColumns[key]
	if !ok {
		return "", "", false
	}

	if dir != "asc" {
		dir = "desc"
	}

	return col, dir, true
}

// parseProviderSort parses the admin "key:dir" sort param into a whitelisted
// column + direction.
func parseProviderSort(param string) (string, string, bool) {
	key, dir, _ := strings.Cut(param, ":")

	col, ok := providerSortColumns[key]
	if !ok {
		return "", "", false
	}

	if dir != "asc" {
		dir = "desc"
	}

	return col, dir, true
}

// parseGuideSort parses the admin "key:dir" sort param into a whitelisted
// column + direction.
func parseGuideSort(param string) (string, string, bool) {
	key, dir, _ := strings.Cut(param, ":")

	col, ok := guideSortColumns[key]
	if !ok {
		return "", "", false
	}

	if dir != "asc" {
		dir = "desc"
	}

	return col, dir, true
}

// CreateProvider inserts a provider (admin).
func (s *Store) CreateProvider(ctx context.Context, slug, name string, website *string, isActive pgtype.Bool) (pgtype.UUID, error) {
	var id pgtype.UUID
	err := s.pool.Writer.QueryRow(ctx, `
		INSERT INTO eca_providers (slug, name, website, is_active)
		VALUES ($1, $2, $3, COALESCE($4, true))
		RETURNING id`, slug, name, website, isActive).Scan(&id)

	return id, err
}

// UpdateProvider applies a partial update (admin). Empty strings and
// invalid pgtype values leave the column unchanged.
func (s *Store) UpdateProvider(ctx context.Context, id pgtype.UUID, slug, name string, website *string, isActive pgtype.Bool) error {
	res, err := s.pool.Writer.Exec(ctx, `
		UPDATE eca_providers SET
		  slug = COALESCE(NULLIF($2,''), slug),
		  name = COALESCE(NULLIF($3,''), name),
		  website = COALESCE($4, website),
		  is_active = COALESCE($5, is_active),
		  updated_at = now()
		WHERE id = $1`, id, slug, name, website, isActive)
	if err != nil {
		return err
	}

	if res.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// DeleteProvider removes a provider — eca_guides.provider_id is
// RESTRICT, so a referenced provider raises SQLSTATE 23001 rather than
// orphaning guides (the service maps it to ErrInUse).
func (s *Store) DeleteProvider(ctx context.Context, id pgtype.UUID) error {
	res, err := s.pool.Writer.Exec(ctx, `
		DELETE FROM eca_providers WHERE id = $1`, id)
	if err != nil {
		return err
	}

	if res.RowsAffected() == 0 {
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
	const q = `
SELECT id FROM eca_guides
WHERE guide_id = $1
  AND status = 'published'
  AND is_active = true
ORDER BY created_at, id
LIMIT 1
`

	var id pgtype.UUID
	if err := s.pool.Reader.QueryRow(ctx, q, contentID).Scan(&id); err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// SpaceIDByCountryGeoCode resolves a country-level geo space by its
// geo_code (case-insensitive) — the reverse of the /geo/countries list
// the editorial guide fields are sourced from.
func (s *Store) SpaceIDByCountryGeoCode(ctx context.Context, geoCode string) (pgtype.UUID, error) {
	const q = `
SELECT id FROM spaces
WHERE level = 'country'
  AND UPPER(geo_code) = UPPER($1)
  AND deleted_at IS NULL
ORDER BY created_at, id
LIMIT 1
`

	var id pgtype.UUID
	if err := s.pool.Reader.QueryRow(ctx, q, geoCode).Scan(&id); err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// ProviderIDBySlug resolves an eca_providers row by slug
// (case-insensitive) — the provider field in editorial guides stores the
// slug, matching the ?provider= public filter convention.
func (s *Store) ProviderIDBySlug(ctx context.Context, slug string) (pgtype.UUID, error) {
	const q = `
SELECT id FROM eca_providers
WHERE LOWER(slug) = LOWER($1) AND is_active
ORDER BY created_at, id
LIMIT 1
`

	var id pgtype.UUID
	if err := s.pool.Reader.QueryRow(ctx, q, slug).Scan(&id); err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// GuideIDForCombination returns the id of the guide matching the
// (destination_space, provider, purpose) natural key, in any status — a
// draft still claims the combination so the publish hook never
// duplicates it. Read off Writer: this feeds a write decision.
// Returns pgx.ErrNoRows when no guide matches.
func (s *Store) GuideIDForCombination(ctx context.Context, destSpaceID, providerID pgtype.UUID, purpose string) (pgtype.UUID, error) {
	const q = `
SELECT id FROM eca_guides
WHERE destination_space_id = $1
  AND provider_id = $2
  AND purpose = $3
ORDER BY created_at, id
LIMIT 1
`

	var id pgtype.UUID
	if err := s.pool.Writer.QueryRow(ctx, q, destSpaceID, providerID, purpose).Scan(&id); err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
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

	if _, err := tx.Exec(ctx, `
		UPDATE contents
		SET field_values = COALESCE(field_values, '{}'::jsonb) || jsonb_build_object('guide_id', $2::text),
		    updated_at = now()
		WHERE id = $1
		  AND content_type = 'guide'
		  AND guide_category = 'eca'
		  AND deleted_at IS NULL`, contentID, guideID.String()); err != nil {
		return fmt.Errorf("ecaguide: backfill guide guide_id: %w", err)
	}

	// Do not steal a guide row already canonically linked to another editorial
	// guide. COALESCE keeps repeated publication idempotent and preserves the
	// oldest claimed relationship; the new content still carries its explicit
	// mirror for fallback resolution.
	cmd, err := tx.Exec(ctx, `
		UPDATE eca_guides
		SET guide_id = COALESCE(guide_id, $2), updated_at = now()
		WHERE id = $1`, guideID, contentID)
	if err != nil {
		return fmt.Errorf("ecaguide: link guide to content: %w", err)
	}
	if cmd.RowsAffected() == 0 {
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
	if err := s.pool.Reader.QueryRow(ctx, `
		SELECT geo_code FROM spaces WHERE id = $1`, g.DestinationSpaceID).Scan(&destGeo); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("ecaguide: dest geo lookup: %w", err)
	}
	if g.ProviderSlug != nil && *g.ProviderSlug != "" {
		providerSlug = g.ProviderSlug
	}

	const q = `
SELECT c.slug FROM contents c
WHERE c.content_type = 'guide'
  AND c.guide_category = 'eca'
  AND c.status = 'published'
  AND c.deleted_at IS NULL
  AND (
      c.field_values->>'guide_id' = $1
      OR c.id = (SELECT guide_id FROM eca_guides WHERE id = $1::uuid)
      OR (
          COALESCE(BTRIM(c.field_values->>'guide_id'), '') = ''
          AND UPPER(c.field_values->>'destination_country') = UPPER($2::text)
          AND LOWER(c.field_values->>'provider') = LOWER($3::text)
          AND LOWER(c.field_values->>'purpose') = LOWER($4::text)
      )
  )
ORDER BY (c.field_values->>'guide_id' = $1) DESC, c.created_at, c.id
LIMIT 1
`

	var slug string
	err := s.pool.Reader.QueryRow(ctx, q, g.ID.String(), destGeo, providerSlug, g.Purpose).Scan(&slug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}

		return "", fmt.Errorf("ecaguide: guide slug for guide: %w", err)
	}

	return slug, nil
}
