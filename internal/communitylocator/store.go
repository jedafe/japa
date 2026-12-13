// Package communitylocator implements the Diaspora Community Locator
// (§101, ADR-109).
// // Community organisations are records in the community_organisations table
// — a standalone table (not part of the Content Type System) tracking
// diaspora groups (cultural associations, churches, mosques, professional
// networks, student unions, informal groups) by origin community and
// destination/city spaces. The package provides filtered listing with
// geo bounding-box search, public detail by slug, community submission
// (status='pending'), admin moderation (publish/archive), verification,
// and an organization claim workflow.
// // Ref: japaconnect-engineering/sections/101-diaspora-community-locator.md
// //	japaconnect-engineering/adr/ADR-109-community-locator.md
package communitylocator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Organisation types (§101).
const (
	OrgTypeCulturalAssociation = "cultural_association"
	OrgTypeChurch              = "church"
	OrgTypeMosque              = "mosque"
	OrgTypeProfessionalNetwork = "professional_network"
	OrgTypeStudentUnion        = "student_union"
	OrgTypeInformalGroup       = "informal_group"
	OrgTypeOther               = "other"
)

// Claim statuses (§101).
const (
	ClaimStatusUnclaimed = "unclaimed"
	ClaimStatusPending   = "pending"
	ClaimStatusClaimed   = "claimed"
)

// Publication statuses (§101 + ADR-088 lifecycle).
const (
	StatusDraft     = "draft"
	StatusAIDraft   = "ai_draft" // ADR-088: AI-generated draft, never visible to end users
	StatusPending   = "pending"
	StatusPublished = "published"
	StatusArchived  = "archived"
)

// Store is the data-access layer for community_organisations. It uses
// direct pgx queries because community_organisations is a new table
// without sqlc-generated queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a community locator store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// OrgRow is the joined result of community_organisations + spaces
// (destination + city) + users (submitter), returned by list and
// get-by-slug queries.
type OrgRow struct {
	ID pgtype.UUID

	Name               string
	Slug               string
	OrgType            string
	OriginCommunity    *string // nullable — OGA9-synced rows carry no origin concept
	DestinationSpaceID pgtype.UUID
	DestSpaceName      *string
	DestSpaceCode      *string
	CitySpaceID        pgtype.UUID
	CitySpaceName      *string
	CitySpaceCode      *string
	Address            *string
	Latitude           *float64
	Longitude          *float64
	WebsiteURL         *string
	MeetingFrequency   *string
	ContactInfo        *string
	JapaconnectSpaceID pgtype.UUID
	JapaconnectOrgID   pgtype.UUID
	// Slug of the linked Geo Space — needed because the public space URL is
	// /spaces/{slug}, not /spaces/{id}.
	JapaconnectSpaceSlug *string
	ClaimStatus          string
	IsVerified           bool
	IsActive             bool
	IsCommunitySubmitted bool
	Status               string
	SubmittedBy          pgtype.UUID
	SubmitterName        *string
	ReviewedBy           pgtype.UUID
	ReviewedAt           pgtype.Timestamptz
	// ADR-088 universal AI content generation columns.
	AiGenerated      bool
	AiModel          *string
	AiPromptHash     *string
	HitlReviewedBy   pgtype.UUID
	HitlReviewedAt   pgtype.Timestamptz
	HitlReviewNotes  *string
	IsJapabotIndexed bool
	CreatedAt        pgtype.Timestamptz
	UpdatedAt        pgtype.Timestamptz
	// §22 claimant tracking (migration 000821): the most recent claimant
	// and the rejection marker that makes a rejected claim appealable.
	ClaimedByUserID pgtype.UUID
	ClaimRejectedAt pgtype.Timestamptz
	DeletedAt       pgtype.Timestamptz

	// ADR-141 federation provenance — empty/invalid for native rows.
	SyncSource        *string
	PairingVerifiedAt pgtype.Timestamptz
}

// CreateOrgInput holds the fields for inserting a new community
// organisation row.
type CreateOrgInput struct {
	Name                 string      `json:"name"`
	Slug                 string      `json:"slug"`
	OrgType              string      `json:"org_type"`
	OriginCommunity      string      `json:"origin_community"`
	DestinationSpaceID   pgtype.UUID `json:"destination_space_id"`
	CitySpaceID          pgtype.UUID `json:"city_space_id"`
	Address              *string     `json:"address"`
	Latitude             *float64    `json:"latitude"`
	Longitude            *float64    `json:"longitude"`
	WebsiteURL           *string     `json:"website_url"`
	MeetingFrequency     *string     `json:"meeting_frequency"`
	ContactInfo          *string     `json:"contact_info"`
	JapaconnectSpaceID   pgtype.UUID `json:"japaconnect_space_id"`
	JapaconnectOrgID     pgtype.UUID `json:"japaconnect_org_id"`
	IsCommunitySubmitted bool        `json:"is_community_submitted"`
	SubmittedBy          pgtype.UUID `json:"submitted_by"`
	// ADR-088 AI generation metadata (defaults to ai_generated=false for
	// community-submitted orgs).
	AiGenerated  bool    `json:"ai_generated"`
	AiModel      *string `json:"ai_model"`
	AiPromptHash *string `json:"ai_prompt_hash"`
	// Status overrides the default 'pending' insert status. Used by
	// Generate (ADR-088) to insert AI drafts as 'ai_draft' so they are
	// never visible to end users until HITL approval. Empty → 'pending'.
	Status string `json:"status"`
}

// CreateOrg inserts a new community_organisations row. Community submissions
// default to status='pending'; AI-generated drafts (ADR-088) pass
// Status='ai_draft' so they are excluded from the public list endpoint and
// only appear in the admin HITL queue. claim_status defaults to 'unclaimed'.
func japabotIndexedOrFalse(v *bool) bool {
	return v != nil && *v
}

// strPtr adapts a guaranteed-present (NOT NULL) text value to the domain's
// pointer shape exactly as pgx scanning into *string did.
func strPtr(v string) *string {
	return &v
}

// floatPtrToNumeric is the write-side inverse of numericToFloatPtr —
// nil becomes an invalid (NULL) numeric exactly as pgx encoded nil.
func floatPtrToNumeric(f *float64) pgtype.Numeric {
	if f == nil {
		return pgtype.Numeric{}
	}
	var n pgtype.Numeric
	if err := n.Scan(*f); err != nil {
		return pgtype.Numeric{}
	}
	return n
}

// numericToFloatPtr adapts the nullable numeric coordinate columns to the
// domain's *float64 shape — pgx performed the same conversion transparently
// when scanning into *float64.
func numericToFloatPtr(n pgtype.Numeric) *float64 {
	if !n.Valid {
		return nil
	}
	f, err := n.Float64Value()
	if err != nil || !f.Valid {
		return nil
	}
	return &f.Float64
}

func listOrgRowFromGen(row gen.ListCommunityOrgsRow) OrgRow {
	return OrgRow{
		ID:                   row.ID,
		Name:                 row.Name,
		Slug:                 row.Slug,
		OrgType:              row.OrgType,
		OriginCommunity:      row.OriginCommunity,
		DestinationSpaceID:   row.DestinationSpaceID,
		DestSpaceName:        row.DestSpaceName,
		DestSpaceCode:        row.DestSpaceCode,
		CitySpaceID:          row.CitySpaceID,
		CitySpaceName:        row.CitySpaceName,
		CitySpaceCode:        row.CitySpaceCode,
		Address:              row.Address,
		Latitude:             numericToFloatPtr(row.Latitude),
		Longitude:            numericToFloatPtr(row.Longitude),
		WebsiteURL:           row.WebsiteUrl,
		MeetingFrequency:     row.MeetingFrequency,
		ContactInfo:          row.ContactInfo,
		JapaconnectSpaceID:   row.JapaconnectSpaceID,
		JapaconnectOrgID:     row.JapaconnectOrgID,
		JapaconnectSpaceSlug: row.JapaconnectSpaceSlug,
		ClaimStatus:          row.ClaimStatus,
		IsVerified:           row.IsVerified,
		IsActive:             row.IsActive,
		IsCommunitySubmitted: row.IsCommunitySubmitted,
		Status:               row.Status,
		SubmittedBy:          row.SubmittedBy,
		SubmitterName:        row.SubmitterName,
		ReviewedBy:           row.ReviewedBy,
		ReviewedAt:           row.ReviewedAt,
		AiGenerated:          row.AiGenerated,
		AiModel:              row.AiModel,
		AiPromptHash:         row.AiPromptHash,
		HitlReviewedBy:       row.HitlReviewedBy,
		HitlReviewedAt:       row.HitlReviewedAt,
		HitlReviewNotes:      row.HitlReviewNotes,
		IsJapabotIndexed:     japabotIndexedOrFalse(row.IsJapabotIndexed),
		CreatedAt:            row.CreatedAt,
		UpdatedAt:            row.UpdatedAt,
		ClaimedByUserID:      row.ClaimedByUserID,
		ClaimRejectedAt:      row.ClaimRejectedAt,
		DeletedAt:            row.DeletedAt,
		SyncSource:           strPtr(row.SyncSource),
		PairingVerifiedAt:    row.PairingVerifiedAt,
	}
}

func slugOrgRowFromGen(row gen.GetCommunityOrgBySlugRow) OrgRow {
	return OrgRow{
		ID:                   row.ID,
		Name:                 row.Name,
		Slug:                 row.Slug,
		OrgType:              row.OrgType,
		OriginCommunity:      row.OriginCommunity,
		DestinationSpaceID:   row.DestinationSpaceID,
		DestSpaceName:        row.DestSpaceName,
		DestSpaceCode:        row.DestSpaceCode,
		CitySpaceID:          row.CitySpaceID,
		CitySpaceName:        row.CitySpaceName,
		CitySpaceCode:        row.CitySpaceCode,
		Address:              row.Address,
		Latitude:             numericToFloatPtr(row.Latitude),
		Longitude:            numericToFloatPtr(row.Longitude),
		WebsiteURL:           row.WebsiteUrl,
		MeetingFrequency:     row.MeetingFrequency,
		ContactInfo:          row.ContactInfo,
		JapaconnectSpaceID:   row.JapaconnectSpaceID,
		JapaconnectOrgID:     row.JapaconnectOrgID,
		JapaconnectSpaceSlug: row.JapaconnectSpaceSlug,
		ClaimStatus:          row.ClaimStatus,
		IsVerified:           row.IsVerified,
		IsActive:             row.IsActive,
		IsCommunitySubmitted: row.IsCommunitySubmitted,
		Status:               row.Status,
		SubmittedBy:          row.SubmittedBy,
		SubmitterName:        row.SubmitterName,
		ReviewedBy:           row.ReviewedBy,
		ReviewedAt:           row.ReviewedAt,
		AiGenerated:          row.AiGenerated,
		AiModel:              row.AiModel,
		AiPromptHash:         row.AiPromptHash,
		HitlReviewedBy:       row.HitlReviewedBy,
		HitlReviewedAt:       row.HitlReviewedAt,
		HitlReviewNotes:      row.HitlReviewNotes,
		IsJapabotIndexed:     japabotIndexedOrFalse(row.IsJapabotIndexed),
		CreatedAt:            row.CreatedAt,
		UpdatedAt:            row.UpdatedAt,
		ClaimedByUserID:      row.ClaimedByUserID,
		ClaimRejectedAt:      row.ClaimRejectedAt,
		DeletedAt:            row.DeletedAt,
		SyncSource:           strPtr(row.SyncSource),
		PairingVerifiedAt:    row.PairingVerifiedAt,
	}
}

func idOrgRowFromGen(row gen.GetCommunityOrgByIDRow) OrgRow {
	return OrgRow{
		ID:                   row.ID,
		Name:                 row.Name,
		Slug:                 row.Slug,
		OrgType:              row.OrgType,
		OriginCommunity:      row.OriginCommunity,
		DestinationSpaceID:   row.DestinationSpaceID,
		DestSpaceName:        row.DestSpaceName,
		DestSpaceCode:        row.DestSpaceCode,
		CitySpaceID:          row.CitySpaceID,
		CitySpaceName:        row.CitySpaceName,
		CitySpaceCode:        row.CitySpaceCode,
		Address:              row.Address,
		Latitude:             numericToFloatPtr(row.Latitude),
		Longitude:            numericToFloatPtr(row.Longitude),
		WebsiteURL:           row.WebsiteUrl,
		MeetingFrequency:     row.MeetingFrequency,
		ContactInfo:          row.ContactInfo,
		JapaconnectSpaceID:   row.JapaconnectSpaceID,
		JapaconnectOrgID:     row.JapaconnectOrgID,
		JapaconnectSpaceSlug: row.JapaconnectSpaceSlug,
		ClaimStatus:          row.ClaimStatus,
		IsVerified:           row.IsVerified,
		IsActive:             row.IsActive,
		IsCommunitySubmitted: row.IsCommunitySubmitted,
		Status:               row.Status,
		SubmittedBy:          row.SubmittedBy,
		SubmitterName:        row.SubmitterName,
		ReviewedBy:           row.ReviewedBy,
		ReviewedAt:           row.ReviewedAt,
		AiGenerated:          row.AiGenerated,
		AiModel:              row.AiModel,
		AiPromptHash:         row.AiPromptHash,
		HitlReviewedBy:       row.HitlReviewedBy,
		HitlReviewedAt:       row.HitlReviewedAt,
		HitlReviewNotes:      row.HitlReviewNotes,
		IsJapabotIndexed:     japabotIndexedOrFalse(row.IsJapabotIndexed),
		CreatedAt:            row.CreatedAt,
		UpdatedAt:            row.UpdatedAt,
		ClaimedByUserID:      row.ClaimedByUserID,
		ClaimRejectedAt:      row.ClaimRejectedAt,
		DeletedAt:            row.DeletedAt,
		SyncSource:           strPtr(row.SyncSource),
		PairingVerifiedAt:    row.PairingVerifiedAt,
	}
}

func adminOrgRowFromGen(row gen.AdminListCommunityOrgsRow) OrgRow {
	return OrgRow{
		ID:                   row.ID,
		Name:                 row.Name,
		Slug:                 row.Slug,
		OrgType:              row.OrgType,
		OriginCommunity:      row.OriginCommunity,
		DestinationSpaceID:   row.DestinationSpaceID,
		DestSpaceName:        row.DestSpaceName,
		DestSpaceCode:        row.DestSpaceCode,
		CitySpaceID:          row.CitySpaceID,
		CitySpaceName:        row.CitySpaceName,
		CitySpaceCode:        row.CitySpaceCode,
		Address:              row.Address,
		Latitude:             numericToFloatPtr(row.Latitude),
		Longitude:            numericToFloatPtr(row.Longitude),
		WebsiteURL:           row.WebsiteUrl,
		MeetingFrequency:     row.MeetingFrequency,
		ContactInfo:          row.ContactInfo,
		JapaconnectSpaceID:   row.JapaconnectSpaceID,
		JapaconnectOrgID:     row.JapaconnectOrgID,
		JapaconnectSpaceSlug: row.JapaconnectSpaceSlug,
		ClaimStatus:          row.ClaimStatus,
		IsVerified:           row.IsVerified,
		IsActive:             row.IsActive,
		IsCommunitySubmitted: row.IsCommunitySubmitted,
		Status:               row.Status,
		SubmittedBy:          row.SubmittedBy,
		SubmitterName:        row.SubmitterName,
		ReviewedBy:           row.ReviewedBy,
		ReviewedAt:           row.ReviewedAt,
		AiGenerated:          row.AiGenerated,
		AiModel:              row.AiModel,
		AiPromptHash:         row.AiPromptHash,
		HitlReviewedBy:       row.HitlReviewedBy,
		HitlReviewedAt:       row.HitlReviewedAt,
		HitlReviewNotes:      row.HitlReviewNotes,
		IsJapabotIndexed:     japabotIndexedOrFalse(row.IsJapabotIndexed),
		CreatedAt:            row.CreatedAt,
		UpdatedAt:            row.UpdatedAt,
		ClaimedByUserID:      row.ClaimedByUserID,
		ClaimRejectedAt:      row.ClaimRejectedAt,
		DeletedAt:            row.DeletedAt,
		SyncSource:           strPtr(row.SyncSource),
		PairingVerifiedAt:    row.PairingVerifiedAt,
	}
}

func (s *Store) CreateOrg(ctx context.Context, in CreateOrgInput) (pgtype.UUID, error) {
	status := in.Status
	if status == "" {
		status = "pending"
	}

	id, err := gen.New(s.pool.Writer).CreateCommunityOrg(ctx, gen.CreateCommunityOrgParams{
		Name:                 in.Name,
		Slug:                 in.Slug,
		OrgType:              in.OrgType,
		OriginCommunity:      strPtr(in.OriginCommunity),
		DestinationSpaceID:   in.DestinationSpaceID,
		CitySpaceID:          in.CitySpaceID,
		Address:              in.Address,
		Latitude:             floatPtrToNumeric(in.Latitude),
		Longitude:            floatPtrToNumeric(in.Longitude),
		WebsiteUrl:           in.WebsiteURL,
		MeetingFrequency:     in.MeetingFrequency,
		ContactInfo:          in.ContactInfo,
		JapaconnectSpaceID:   in.JapaconnectSpaceID,
		JapaconnectOrgID:     in.JapaconnectOrgID,
		IsCommunitySubmitted: in.IsCommunitySubmitted,
		SubmittedBy:          in.SubmittedBy,
		Status:               status,
		AiGenerated:          in.AiGenerated,
		AiModel:              in.AiModel,
		AiPromptHash:         in.AiPromptHash,
	})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("communitylocator: create org: %w", err)
	}

	return id, nil
}

// UpdateOrgInput holds the mutable fields for a community organisation
// partial update. Pointer fields that are nil are left unchanged.
type UpdateOrgInput struct {
	Name                 *string             `json:"name,omitempty"`
	Slug                 *string             `json:"slug,omitempty"`
	OrgType              *string             `json:"org_type,omitempty"`
	OriginCommunity      *string             `json:"origin_community,omitempty"`
	DestinationSpaceID   *pgtype.UUID        `json:"destination_space_id,omitempty"`
	CitySpaceID          *pgtype.UUID        `json:"city_space_id,omitempty"`
	Address              *string             `json:"address,omitempty"`
	Latitude             *float64            `json:"latitude,omitempty"`
	Longitude            *float64            `json:"longitude,omitempty"`
	WebsiteURL           *string             `json:"website_url,omitempty"`
	MeetingFrequency     *string             `json:"meeting_frequency,omitempty"`
	ContactInfo          *string             `json:"contact_info,omitempty"`
	JapaconnectSpaceID   *pgtype.UUID        `json:"japaconnect_space_id,omitempty"`
	JapaconnectOrgID     *pgtype.UUID        `json:"japaconnect_org_id,omitempty"`
	ClaimStatus          *string             `json:"claim_status,omitempty"`
	IsVerified           *bool               `json:"is_verified,omitempty"`
	IsActive             *bool               `json:"is_active,omitempty"`
	IsCommunitySubmitted *bool               `json:"is_community_submitted,omitempty"`
	Status               *string             `json:"status,omitempty"`
	SubmittedBy          *pgtype.UUID        `json:"submitted_by,omitempty"`
	ReviewedBy           *pgtype.UUID        `json:"reviewed_by,omitempty"`
	ReviewedAt           *pgtype.Timestamptz `json:"reviewed_at,omitempty"`
	AiGenerated          *bool               `json:"ai_generated,omitempty"`
	AiModel              *string             `json:"ai_model,omitempty"`
	AiPromptHash         *string             `json:"ai_prompt_hash,omitempty"`
	HitlReviewedBy       *pgtype.UUID        `json:"hitl_reviewed_by,omitempty"`
	HitlReviewedAt       *pgtype.Timestamptz `json:"hitl_reviewed_at,omitempty"`
	HitlReviewedNotes    *string             `json:"hitl_reviewed_notes,omitempty"`
}

// UpdateOrg applies a platform-scoped partial update to a community
// organisation. Only non-nil input fields are written; the updated row is
// re-fetched and returned.
func (s *Store) UpdateOrg(ctx context.Context, id pgtype.UUID, in UpdateOrgInput) (OrgRow, error) {
	if in.Name == nil && in.Slug == nil && in.OrgType == nil && in.OriginCommunity == nil &&
		in.DestinationSpaceID == nil && in.CitySpaceID == nil && in.Address == nil &&
		in.Latitude == nil && in.Longitude == nil && in.WebsiteURL == nil &&
		in.MeetingFrequency == nil && in.ContactInfo == nil && in.JapaconnectSpaceID == nil &&
		in.JapaconnectOrgID == nil && in.ClaimStatus == nil && in.IsVerified == nil &&
		in.IsActive == nil && in.IsCommunitySubmitted == nil && in.Status == nil &&
		in.SubmittedBy == nil && in.ReviewedBy == nil && in.ReviewedAt == nil &&
		in.AiGenerated == nil && in.AiModel == nil && in.AiPromptHash == nil &&
		in.HitlReviewedBy == nil && in.HitlReviewedAt == nil && in.HitlReviewedNotes == nil {
		return s.GetByID(ctx, id)
	}

	params := gen.UpdateCommunityOrgParams{ID: id}
	if in.Name != nil {
		params.Name = in.Name
	}
	if in.Slug != nil {
		params.Slug = in.Slug
	}
	if in.OrgType != nil {
		params.OrgType = in.OrgType
	}
	if in.OriginCommunity != nil {
		params.OriginCommunity = in.OriginCommunity
	}
	if in.DestinationSpaceID != nil {
		params.DestinationSpaceID = *in.DestinationSpaceID
	}
	if in.CitySpaceID != nil {
		params.CitySpaceID = *in.CitySpaceID
	}
	if in.Address != nil {
		params.Address = in.Address
	}
	if in.Latitude != nil {
		n := floatPtrToNumeric(in.Latitude)
		params.Latitude = n
	}
	if in.Longitude != nil {
		n := floatPtrToNumeric(in.Longitude)
		params.Longitude = n
	}
	if in.WebsiteURL != nil {
		params.WebsiteUrl = in.WebsiteURL
	}
	if in.MeetingFrequency != nil {
		params.MeetingFrequency = in.MeetingFrequency
	}
	if in.ContactInfo != nil {
		params.ContactInfo = in.ContactInfo
	}
	if in.JapaconnectSpaceID != nil {
		params.JapaconnectSpaceID = *in.JapaconnectSpaceID
	}
	if in.JapaconnectOrgID != nil {
		params.JapaconnectOrgID = *in.JapaconnectOrgID
	}
	if in.ClaimStatus != nil {
		params.ClaimStatus = in.ClaimStatus
	}
	if in.IsVerified != nil {
		params.IsVerified = in.IsVerified
	}
	if in.IsActive != nil {
		params.IsActive = in.IsActive
	}
	if in.IsCommunitySubmitted != nil {
		params.IsCommunitySubmitted = in.IsCommunitySubmitted
	}
	if in.Status != nil {
		params.Status = in.Status
	}
	if in.SubmittedBy != nil {
		params.SubmittedBy = *in.SubmittedBy
	}
	if in.ReviewedBy != nil {
		params.ReviewedBy = *in.ReviewedBy
	}
	if in.ReviewedAt != nil {
		params.ReviewedAt = *in.ReviewedAt
	}
	if in.AiGenerated != nil {
		params.AiGenerated = in.AiGenerated
	}
	if in.AiModel != nil {
		params.AiModel = in.AiModel
	}
	if in.AiPromptHash != nil {
		params.AiPromptHash = in.AiPromptHash
	}
	if in.HitlReviewedBy != nil {
		params.HitlReviewedBy = *in.HitlReviewedBy
	}
	if in.HitlReviewedAt != nil {
		params.HitlReviewedAt = *in.HitlReviewedAt
	}
	if in.HitlReviewedNotes != nil {
		params.HitlReviewNotes = in.HitlReviewedNotes
	}

	cmd, err := gen.New(s.pool.Writer).UpdateCommunityOrg(ctx, params)
	if err != nil {
		return OrgRow{}, fmt.Errorf("communitylocator: update org: %w", err)
	}

	if cmd == 0 {
		return OrgRow{}, pgx.ErrNoRows
	}

	return s.GetByID(ctx, id)
}

// ListOrgsFilter holds the filter parameters for listing community
// organisations.
type ListOrgsFilter struct {
	DestinationSpaceID pgtype.UUID // optional
	CitySpaceID        pgtype.UUID // optional
	OriginCommunity    string      // optional
	OrgType            string      // optional
	Lat                *float64    // optional — proximity centre latitude
	Lng                *float64    // optional — proximity centre longitude
	RadiusKm           *float64    // optional — proximity radius in km
	Status             string      // default: published
	Limit              int32
	Offset             int32
}

// ListOrgs returns a paginated, filtered list of community organisations.
// When lat, lng, and radius (km) are all provided, results are filtered
// by the GiST <-> distance operator against point(longitude, latitude)
// (BUG-007: migration 000511 added the GiST index using PostgreSQL's
// core point type — no PostGIS required). Results are ordered nearest-
// first. When no proximity filter is given, results are ordered by
// created_at DESC as before.
func (s *Store) ListOrgs(ctx context.Context, f ListOrgsFilter) ([]OrgRow, int64, error) {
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

	// BUG-007: proximity filter using the GiST <-> distance operator on
	// point(longitude, latitude); radius_deg = radius_km / 111.0 converts
	// to the degree-based approximation. NULL-armed here so the static
	// query serves both the proximity and plain shapes.
	hasProximity := f.Lat != nil && f.Lng != nil && f.RadiusKm != nil

	params := gen.ListCommunityOrgsParams{
		Status:             f.Status,
		DestinationSpaceID: f.DestinationSpaceID,
		CitySpaceID:        f.CitySpaceID,
		OriginCommunity:    f.OriginCommunity,
		OrgType:            f.OrgType,
		HasProximity:       hasProximity,
		LimitRows:          limit,
		OffsetRows:         offset,
	}
	if hasProximity {
		lng := *f.Lng
		lat := *f.Lat
		radiusDeg := *f.RadiusKm / 111.0
		params.Lng = &lng
		params.Lat = &lat
		params.RadiusDeg = &radiusDeg
	}

	rows, err := gen.New(s.pool.Reader).ListCommunityOrgs(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("communitylocator: list orgs: %w", err)
	}

	out := make([]OrgRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, listOrgRowFromGen(row))
	}

	total, err := gen.New(s.pool.Reader).CountCommunityOrgs(ctx, gen.CountCommunityOrgsParams{
		Status:             params.Status,
		DestinationSpaceID: params.DestinationSpaceID,
		CitySpaceID:        params.CitySpaceID,
		OriginCommunity:    params.OriginCommunity,
		OrgType:            params.OrgType,
		HasProximity:       params.HasProximity,
		Lng:                params.Lng,
		Lat:                params.Lat,
		RadiusDeg:          params.RadiusDeg,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("communitylocator: count orgs: %w", err)
	}

	return out, total, nil
}

// GetBySlug returns a single community organisation by its slug for the
// public detail endpoint. Only published, active orgs are returned —
// pending submissions, AI drafts (ADR-088), and archived rows must never
// be reachable via the public slug URL. The submitter is exempt: §22
// community_org appeals mount on the detail page, so an archived or
// removed submission must stay reachable for its owner.
func (s *Store) GetBySlug(ctx context.Context, slug string, viewerID pgtype.UUID) (OrgRow, error) {
	row, err := gen.New(s.pool.Reader).GetCommunityOrgBySlug(ctx, gen.GetCommunityOrgBySlugParams{
		Slug:     slug,
		ViewerID: viewerID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return OrgRow{}, pgx.ErrNoRows
		}

		return OrgRow{}, fmt.Errorf("communitylocator: get org by slug: %w", err)
	}

	return slugOrgRowFromGen(row), nil
}

// GetByID returns a single community organisation by its id.
func (s *Store) GetByID(ctx context.Context, id pgtype.UUID) (OrgRow, error) {
	row, err := gen.New(s.pool.Reader).GetCommunityOrgByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return OrgRow{}, pgx.ErrNoRows
		}

		return OrgRow{}, fmt.Errorf("communitylocator: get org by id: %w", err)
	}

	return idOrgRowFromGen(row), nil
}

// InitiateClaim sets claim_status to 'pending' on a community organisation,
// beginning the claim flow. Only published, unclaimed orgs can be claimed.
// The claimant is recorded in claimed_by_user_id (§22 community_org_claim
// appeals need a stable appellant); any prior claim_rejected_at marker is
// cleared because the new pending claim supersedes the old rejection.
func (s *Store) InitiateClaim(ctx context.Context, id, userID pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).InitiateCommunityOrgClaim(ctx, gen.InitiateCommunityOrgClaimParams{
		ClaimedByUserID: userID,
		ID:              id,
	})
	if err != nil {
		return fmt.Errorf("communitylocator: initiate claim: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// AdminListFilter holds filter parameters for the admin moderation list.
type AdminListFilter struct {
	Status             string      // optional
	Q                  string      // optional: search name
	DestinationSpaceID pgtype.UUID // optional: geo-aware ?dest= filter
	OriginCommunity    string      // optional: filter by origin community
	OrgType            string      // optional: filter by organisation type
	Sort               string      // optional: column name (allow-listed)
	Dir                string      // optional: "asc" or "desc" (default "desc")
	Limit              int32
	Offset             int32
}

// adminSortColumns is the allow-list of sortable column names for the admin
// list. Values map to the qualified SQL column expression. This prevents SQL
// injection through the sort parameter.
var adminSortColumns = map[string]string{
	"name":                   "co.name",
	"created_at":             "co.created_at",
	"updated_at":             "co.updated_at",
	"status":                 "co.status",
	"org_type":               "co.org_type",
	"origin_community":       "co.origin_community",
	"destination_space_name": "ds.name",
	"claim_status":           "co.claim_status",
	"is_verified":            "co.is_verified",
}

// adminSortDir returns "ASC" or "DESC" for the given direction string.
// Defaults to "DESC" for any non-"asc" value.
func adminSortDir(dir string) string {
	if strings.EqualFold(dir, "asc") {
		return "ASC"
	}

	return "DESC"
}

// AdminList returns all community organisations (any status) for the
// moderation queue.
func (s *Store) AdminList(ctx context.Context, f AdminListFilter) ([]OrgRow, int64, error) {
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

	// Whitelist validation exactly as the original: unknown keys signal
	// the fallback (empty key → created_at DESC regardless of direction).
	sortKey := f.Sort
	if _, ok := adminSortColumns[sortKey]; !ok {
		sortKey = ""
	}

	sortDir := "desc"
	if strings.EqualFold(f.Dir, "asc") {
		sortDir = "asc"
	}

	params := gen.AdminListCommunityOrgsParams{
		Status:             f.Status,
		DestinationSpaceID: f.DestinationSpaceID,
		OriginCommunity:    f.OriginCommunity,
		OrgType:            f.OrgType,
		Q:                  f.Q,
		SortKey:            sortKey,
		SortDir:            sortDir,
		LimitRows:          limit,
		OffsetRows:         offset,
	}

	rows, err := gen.New(s.pool.Reader).AdminListCommunityOrgs(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("communitylocator: admin list orgs: %w", err)
	}

	out := make([]OrgRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, adminOrgRowFromGen(row))
	}

	total, err := gen.New(s.pool.Reader).AdminCountCommunityOrgs(ctx, gen.AdminCountCommunityOrgsParams{
		Status:             params.Status,
		DestinationSpaceID: params.DestinationSpaceID,
		OriginCommunity:    params.OriginCommunity,
		OrgType:            params.OrgType,
		Q:                  params.Q,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("communitylocator: admin count orgs: %w", err)
	}

	return out, total, nil
}

// ApproveOrg publishes a community organisation: sets status='published',
// records the reviewer and review timestamp. For AI-generated entries
// (ADR-088), also sets hitl_reviewed_by and hitl_reviewed_at — the
// approve action IS the HITL review gate. Accepts both 'pending'
// (community submission) and 'ai_draft' (ADR-088 AI draft) sources so
// the HITL gate can publish AI-generated drafts. Archived or already-
// published orgs are not re-approvable.
func (s *Store) ApproveOrg(ctx context.Context, id, reviewedBy pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).ApproveCommunityOrg(ctx, gen.ApproveCommunityOrgParams{
		ReviewedBy: reviewedBy,
		ID:         id,
	})
	if err != nil {
		return fmt.Errorf("communitylocator: approve org: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ArchiveOrg archives a published community organisation: sets
// status='archived', is_active=false. Only published orgs can be
// archived.
func (s *Store) ArchiveOrg(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).ArchiveCommunityOrg(ctx, id)
	if err != nil {
		return fmt.Errorf("communitylocator: archive org: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// DeleteOrg soft-deletes a community organisation: sets deleted_at=now()
// per Rule 11 (soft deletes only for user content). The org is excluded
// from all list/get queries via the deleted_at IS NULL filter.
func (s *Store) DeleteOrg(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).SoftDeleteCommunityOrg(ctx, id)
	if err != nil {
		return fmt.Errorf("communitylocator: delete org: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// VerifyOrg marks a community organisation as verified by an admin. Only
// published orgs can be verified (prevents verifying pending/archived orgs).
func (s *Store) VerifyOrg(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).VerifyCommunityOrg(ctx, id)
	if err != nil {
		return fmt.Errorf("communitylocator: verify org: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ResolveClaim resolves a pending claim on a community organisation.
// Approving sets claim_status to 'claimed'; rejecting resets it to
// 'unclaimed'. Only orgs with claim_status='pending' can be resolved.
func (s *Store) ResolveClaim(ctx context.Context, id pgtype.UUID, approve bool) error {
	// Rejection keeps claimed_by_user_id and stamps claim_rejected_at so the
	// rejected claimant can appeal (§22 community_org_claim) even though
	// claim_status resets to 'unclaimed' for the next claimant.
	claimStatus := ClaimStatusUnclaimed
	if approve {
		claimStatus = ClaimStatusClaimed
	}

	cmd, err := gen.New(s.pool.Writer).ResolveCommunityOrgClaim(ctx, gen.ResolveCommunityOrgClaimParams{
		ClaimStatus: claimStatus,
		ID:          id,
	})
	if err != nil {
		return fmt.Errorf("communitylocator: resolve claim: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}
