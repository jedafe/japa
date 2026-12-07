// Package servicedir — service.go orchestrates service listing creation,
// editing, filtered listing, admin verification, and organization claim
// workflow. It delegates content row creation to the content.Service (§14)
// and manages the service_listing_meta extension table via the local Store.
// Feature-flagged via service_directory.enabled system_setting (§98).
//
// Ref: japaconnect-engineering/sections/98-service-directory.md
//
//	japaconnect-engineering/adr/ADR-106-service-directory.md
package servicedir

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgvector/pgvector-go"

	"github.com/valkey-io/valkey-go/valkeycompat"

	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/httpx"
	"github.com/jedafe/japa/internal/media"
	"github.com/jedafe/japa/internal/tiers"
)

// ContentService is the subset of content.Service the servicedir package
// needs. Defined as an interface so the servicedir package depends on a
// narrow contract, not the full content service.
type ContentService interface {
	CreateContent(ctx context.Context, input content.CreateContentInput) (gen.CreateContentRow, error)
	GetContent(ctx context.Context, id pgtype.UUID) (gen.GetContentByIDRow, error)
	UpdateContent(ctx context.Context, id, editedBy pgtype.UUID, input content.UpdateContentInput, bypassEditWindow bool) (gen.UpdateContentRow, error)
	DeleteContent(ctx context.Context, id pgtype.UUID) error
}

// ServiceDTO is the API response shape for a single service listing.
type ServiceDTO struct {
	ID                string   `json:"id"`
	Title             string   `json:"title"`
	Slug              string   `json:"slug"`
	Body              string   `json:"body"`
	BodyHTML          string   `json:"body_html"`
	Status            string   `json:"status"`
	Visibility        string   `json:"visibility"`
	ViewCount         int32    `json:"view_count"`
	CommentCount      int32    `json:"comment_count"`
	PublishedAt       string   `json:"published_at"`
	CreatedAt         string   `json:"created_at"`
	UpdatedAt         string   `json:"updated_at"`
	OrgID             string   `json:"org_id,omitempty"`
	OrgName           string   `json:"org_name,omitempty"`
	OrgSlug           string   `json:"org_slug,omitempty"`
	ServiceCategory   string   `json:"service_category,omitempty"`
	DestSpaceID       string   `json:"destination_space_id,omitempty"`
	DestSpaceName     string   `json:"destination_space_name,omitempty"`
	DestSpaceCode     string   `json:"destination_space_code,omitempty"`
	CitySpaceID       string   `json:"city_space_id,omitempty"`
	CitySpaceName     string   `json:"city_space_name,omitempty"`
	CitySpaceCode     string   `json:"city_space_code,omitempty"`
	OriginCommunities []string `json:"origin_communities,omitempty"`
	IsRemote          bool     `json:"is_remote"`
	WebsiteURL        string   `json:"website_url,omitempty"`
	BookingURL        string   `json:"booking_url,omitempty"`
	PriceRange        string   `json:"price_range,omitempty"`
	IsVerified        bool     `json:"is_verified"`
	VerificationType  string   `json:"verification_type,omitempty"`
	ClaimStatus       string   `json:"claim_status,omitempty"`
	ClaimedByOrgID    string   `json:"claimed_by_org_id,omitempty"`
	ClaimedOrgName    string   `json:"claimed_org_name,omitempty"`
	VerifiedBy        string   `json:"verified_by,omitempty"`
	VerifiedAt        string   `json:"verified_at,omitempty"`
	AuthorID          string   `json:"author_id,omitempty"`
	AuthorName        string   `json:"author_name,omitempty"`
	AuthorAvatar      string   `json:"author_avatar,omitempty"`

	// Marketplace card surfaces — populated from the media +
	// review_aggregates JOINs on the listing queries (§98 detail card /
	// marketplace listing spec). FeaturedMediaID serializes
	// contents.featured_image_id so the authoring UI can round-trip the
	// picked media row; FeaturedImageURL is the imgproxy URL, omitted when
	// no live media row exists. RatingAvg/ReviewCount come from the §29
	// review_aggregates rollup (entity_type='service_listing',
	// entity_id=contents.id); omitted when the listing has no reviews yet.
	FeaturedMediaID  string  `json:"featured_media_id,omitempty"`
	FeaturedImageURL string  `json:"featured_image_url,omitempty"`
	RatingAvg        float64 `json:"rating_avg,omitempty"`
	ReviewCount      int32   `json:"review_count,omitempty"`

	// §111 package fields — populated when listing_kind='package'.
	ListingKind    string                `json:"listing_kind"`
	PriceAmount    *int64                `json:"price_amount,omitempty"` // minor units
	PriceCurrency  string                `json:"price_currency,omitempty"`
	PricePer       string                `json:"price_per,omitempty"`
	PurchaseMode   string                `json:"purchase_mode"`
	Capacity       *int32                `json:"capacity,omitempty"`
	AvailableFrom  string                `json:"available_from,omitempty"`
	AvailableUntil string                `json:"available_until,omitempty"`
	Items          []PackageItemDTO      `json:"items,omitempty"`
	Departures     []PackageDepartureDTO `json:"departures,omitempty"`
	// PlatformFee is the computed §17 charge for purchase_mode='paid'
	// bookings — informational on the detail response so the checkout copy
	// can quote it (§111: "Reserve — {fee} platform fee").
	PlatformFee     *int64 `json:"platform_fee,omitempty"`
	AgentBalanceDue *int64 `json:"agent_balance_due,omitempty"`

	// Marketplace coupon surfaces — gated on service_coupons.enabled.
	// Coupons is populated on the public detail payload (active coupons
	// only); the field is omitted entirely when the flag is off.
	// HasCoupon rides list rows only (the SQL EXISTS badge) and is likewise
	// suppressed when the flag is off.
	Coupons   []ListingCoupon `json:"coupons,omitempty"`
	HasCoupon bool            `json:"has_coupon,omitempty"`

	// Marketplace tier surfaces — gated on service_packages.tiers_enabled.
	// Tiers is populated on the package detail payload (active tiers only,
	// position order). MinPrice rides list rows only — the "From $X" card
	// price (lowest active tier, fallback price_amount).
	Tiers    []PackageTierDTO `json:"tiers,omitempty"`
	MinPrice *int64           `json:"min_price,omitempty"`

	// §114 structured content — faqs[]/steps[] ride the listing payloads
	// (detail + list rows); omitted when the stored set is empty.
	Faqs  []ServiceFaqDTO  `json:"faqs,omitempty"`
	Steps []ServiceStepDTO `json:"steps,omitempty"`

	// §114 2026-10-10 page content — the mockup-aligned detail surfaces:
	// selling-point trust chips under the hero, fact cards beside the
	// hero image (package image-overlay stats), highlights/audience
	// checklists, and the what's-included icon grid. All listing kinds;
	// detail payloads only; omitted when the stored set is empty.
	SellingPoints []ServiceIconEntryDTO `json:"selling_points,omitempty"`
	Facts         []ServiceFactDTO      `json:"facts,omitempty"`
	Highlights    []string              `json:"highlights,omitempty"`
	Audience      []string              `json:"audience,omitempty"`
	Included      []ServiceIconEntryDTO `json:"included,omitempty"`

	// §114 derived status ribbon — 'popular' once the listing clears
	// service_marketplace.badges.min_reviews, else 'best_value' when it
	// carries a live coupon and clears service_marketplace.badges.min_rating.
	// 'popular' wins; omitted when neither threshold is met. Stamped on
	// list rows and the detail payload by the call sites that already
	// stamp has_coupon/min_price (rowToDTO has no settings context).
	Badge string `json:"badge,omitempty"`

	// Mentor block (000824 unification) — populated on list + detail
	// payloads when listing_kind='mentorship' so mentor surfaces render
	// capacity/areas without a second fetch. Omitted on all other kinds.
	Mentor *MentorDTO `json:"mentor,omitempty"`
}

// MentorDTO is the mentor-profile card serialized on
// listing_kind='mentorship' payloads (000824 unification). The fields ride
// the author user_profiles join on the listing queries — is_mentor=false
// means the author has lapsed out of the program and the frontend treats
// the listing as unavailable.
type MentorDTO struct {
	Username          string   `json:"username"`
	DisplayName       string   `json:"display_name,omitempty"`
	AvatarURL         string   `json:"avatar_url,omitempty"`
	CoverURL          string   `json:"cover_url,omitempty"`
	Areas             []string `json:"areas,omitempty"`
	Capacity          int32    `json:"capacity"`
	ActiveMenteeCount int32    `json:"active_mentee_count"`
	AvailableSlots    int32    `json:"available_slots"`
	MentorSince       string   `json:"mentor_since,omitempty"`
	IsMentor          bool     `json:"is_mentor"`
	Verified          bool     `json:"verified,omitempty"`
	VerificationType  string   `json:"verification_type,omitempty"`

	// 000829 mentor card fields — the mentorship detail page's headline
	// card, stats row, and "Mentorship details" sidebar. Populated by the
	// detail queries' user_profiles join; detail payloads only.
	Location        string   `json:"location,omitempty"`
	Title           string   `json:"title,omitempty"`
	ResponseTime    string   `json:"response_time,omitempty"`
	Availability    string   `json:"availability,omitempty"`
	SessionType     string   `json:"session_type,omitempty"`
	Languages       []string `json:"languages,omitempty"`
	SessionFormats  []string `json:"session_formats,omitempty"`
	Countries       []string `json:"countries,omitempty"`
	Credentials     []string `json:"credentials,omitempty"`
	YearsExperience int32    `json:"years_experience,omitempty"`
	SuccessLabel    string   `json:"success_label,omitempty"`
	MenteesHelped   int32    `json:"mentees_helped,omitempty"`

	// From the mentor's user profile — profession powers the "Profession"
	// detail row; website_url links out from the mentor block.
	Profession string `json:"profession,omitempty"`
	WebsiteURL string `json:"website_url,omitempty"`
}

// ServiceIconEntryDTO is one icon-titled page entry — the shared shape
// for selling_points[] (hero trust chips) and included[] (what-you-get
// cards). Icon is a kebab-case Lucide name the frontend resolves through
// a fixed whitelist (§114 2026-10-10 amendment).
type ServiceIconEntryDTO struct {
	Icon        string `json:"icon"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
}

// ServiceFactDTO is one hero-fact card entry — {icon,label,value}, e.g.
// {icon:"clock", label:"Duration", value:"4 weeks"}.
type ServiceFactDTO struct {
	Icon  string `json:"icon"`
	Label string `json:"label"`
	Value string `json:"value"`
}

// ServiceIconEntryInput / ServiceFactInput are the write-side shapes —
// same replace-on-save contract as faqs[]/steps[] (nil keeps the stored
// set on PATCH, an empty array clears it).
type ServiceIconEntryInput struct {
	Icon        string `json:"icon"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// ServiceFactInput — see ServiceIconEntryInput for the replace contract.
type ServiceFactInput struct {
	Icon  string `json:"icon"`
	Label string `json:"label"`
	Value string `json:"value"`
}

// ServiceFaqDTO is one FAQ entry stored in service_listing_meta.faqs (§114).
type ServiceFaqDTO struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// ServiceStepDTO is one "how it works" step stored in
// service_listing_meta.steps (§114). Icon is an optional kebab-case
// Lucide name resolved through the frontend whitelist (000829).
type ServiceStepDTO struct {
	Icon        string `json:"icon,omitempty"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// ServiceFaqInput / ServiceStepInput are the write-side shapes for the
// faqs[]/steps[] payloads. On PATCH a nil slice pointer means "keep the
// stored set", an empty array clears it — the same replace-on-save
// semantics as items[]/tiers[] (§111).
type ServiceFaqInput struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// ServiceStepInput — see ServiceFaqInput for the replace-on-save contract.
type ServiceStepInput struct {
	Icon        string `json:"icon"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// PackageItemDTO is one ordered component line item of a package (§111).
type PackageItemDTO struct {
	ID                 string `json:"id"`
	Position           int32  `json:"position"`
	Title              string `json:"title"`
	Description        string `json:"description,omitempty"`
	ComponentContentID string `json:"component_content_id,omitempty"`
	Included           bool   `json:"included"`
	Optional           bool   `json:"optional"`
}

// PackageDepartureDTO is one scheduled departure/intake (§111).
type PackageDepartureDTO struct {
	ID          string `json:"id"`
	StartsOn    string `json:"starts_on"`
	EndsOn      string `json:"ends_on,omitempty"`
	Capacity    *int32 `json:"capacity,omitempty"`
	BookedCount int32  `json:"booked_count"`
	Status      string `json:"status"`
}

// PackageItemInput is one item in the create/edit items[] payload.
type PackageItemInput struct {
	Title              string `json:"title"`
	Description        string `json:"description"`
	ComponentContentID string `json:"component_content_id"` // optional link, same-org listings only
	Included           *bool  `json:"included"`
	Optional           *bool  `json:"optional"`
}

// PackageDepartureInput is one departure in the create/edit departures[]
// payload. On PATCH, an id referencing an existing departure of the same
// package updates that row in place (preserving booking links); rows
// without an id insert, and existing rows absent from the payload delete —
// except departures carrying bookings, which are always preserved.
type PackageDepartureInput struct {
	ID       string `json:"id,omitempty"` // edit only: existing departure id
	StartsOn string `json:"starts_on"`    // ISO date
	EndsOn   string `json:"ends_on"`      // optional ISO date
	Capacity *int32 `json:"capacity"`
	Status   string `json:"status"` // open|cancelled ('full' is system-managed)
}

// CreateServiceInput is the request body for POST /services.
type CreateServiceInput struct {
	Title              string `json:"title"`
	Body               string `json:"body"`
	OrgID              string `json:"org_id"`
	ServiceCategory    string `json:"service_category"`
	DestinationSpaceID string `json:"destination_space_id"`
	CitySpaceID        string `json:"city_space_id"`
	OriginCommunities  any    `json:"origin_communities"`
	IsRemote           bool   `json:"is_remote"`
	WebsiteURL         string `json:"website_url"`
	BookingURL         string `json:"booking_url"`
	PriceRange         string `json:"price_range"`
	// FeaturedImageID sets contents.featured_image_id (media row id); the
	// payload name featured_media_id matches the serialized DTO field so
	// the authoring UI round-trips one key. Empty = no featured image.
	FeaturedImageID string `json:"featured_media_id"`

	// §111 package fields (ignored unless listing_kind='package')
	ListingKind    string                  `json:"listing_kind"`
	PriceAmount    *int64                  `json:"price_amount"`
	PriceCurrency  string                  `json:"price_currency"`
	PricePer       string                  `json:"price_per"`
	PurchaseMode   string                  `json:"purchase_mode"`
	Capacity       *int32                  `json:"capacity"`
	AvailableFrom  string                  `json:"available_from"`
	AvailableUntil string                  `json:"available_until"`
	Items          []PackageItemInput      `json:"items"`
	Departures     []PackageDepartureInput `json:"departures"`
	Tiers          []TierInput             `json:"tiers"`

	// §114 structured content (all listing kinds).
	Faqs  []ServiceFaqInput  `json:"faqs"`
	Steps []ServiceStepInput `json:"steps"`

	// §114 2026-10-10 page content (all listing kinds).
	SellingPoints []ServiceIconEntryInput `json:"selling_points"`
	Facts         []ServiceFactInput      `json:"facts"`
	Highlights    []string                `json:"highlights"`
	Audience      []string                `json:"audience"`
	Included      []ServiceIconEntryInput `json:"included"`
}

// EditServiceInput is the request body for PATCH /services/:id.
type EditServiceInput struct {
	Title              *string `json:"title"`
	Body               *string `json:"body"`
	OrgID              *string `json:"org_id"`
	ServiceCategory    *string `json:"service_category"`
	DestinationSpaceID *string `json:"destination_space_id"`
	CitySpaceID        *string `json:"city_space_id"`
	OriginCommunities  any     `json:"origin_communities"`
	IsRemote           *bool   `json:"is_remote"`
	WebsiteURL         *string `json:"website_url"`
	BookingURL         *string `json:"booking_url"`
	PriceRange         *string `json:"price_range"`
	// FeaturedImageID patches contents.featured_image_id — nil keeps the
	// stored media row, "" clears it, a UUID string replaces it.
	FeaturedImageID *string `json:"featured_media_id"`

	// §111 package fields. items[]/departures[]/tiers[] are replace-on-save:
	// a non-nil slice replaces the whole set.
	ListingKind    *string                  `json:"listing_kind"`
	PriceAmount    *int64                   `json:"price_amount"`
	PriceCurrency  *string                  `json:"price_currency"`
	PricePer       *string                  `json:"price_per"`
	PurchaseMode   *string                  `json:"purchase_mode"`
	Capacity       *int32                   `json:"capacity"`
	AvailableFrom  *string                  `json:"available_from"`
	AvailableUntil *string                  `json:"available_until"`
	Items          *[]PackageItemInput      `json:"items"`
	Departures     *[]PackageDepartureInput `json:"departures"`
	Tiers          *[]TierInput             `json:"tiers"`

	// §114 structured content — replace-on-save: nil keeps the stored set,
	// an empty array clears it. Available on all listing kinds.
	Faqs  *[]ServiceFaqInput  `json:"faqs"`
	Steps *[]ServiceStepInput `json:"steps"`

	// §114 2026-10-10 page content — same replace-on-save contract.
	SellingPoints *[]ServiceIconEntryInput `json:"selling_points"`
	Facts         *[]ServiceFactInput      `json:"facts"`
	Highlights    *[]string                `json:"highlights"`
	Audience      *[]string                `json:"audience"`
	Included      *[]ServiceIconEntryInput `json:"included"`
}

// SettingsReader is the narrow settings contract servicedir needs
// (§98/§111 flag + service_packages.* keys). *config.Settings satisfies
// it; tests substitute an in-memory fake.
type SettingsReader interface {
	GetBoolOr(ctx context.Context, key string, fallback bool) bool
	GetIntOr(ctx context.Context, key string, fallback int) int
	GetFloatOr(ctx context.Context, key string, fallback float64) float64
	GetStringOr(ctx context.Context, key, fallback string) string
}

// Service holds the business logic for the Service Directory.
type Service struct {
	store        *Store
	escrow       BookingEscrowCoordinator
	content      ContentService
	settings     SettingsReader
	checker      FeatureChecker
	vk           valkeycompat.Cmdable    // §111 package detail cache (jc:svc_package:*)
	enqueuer     TaskEnqueuer            // §111 booking notifications/fee settlement
	payments     PaymentCreator          // §17 fee payment intents
	dmCreator    DMConversationCreator   // §48 DM seam — mentorship accept auto-open (wired by server)
	tracker      EventTracker            // §102 analytics events (wired by server; nil = best-effort off)
	tierResolver tiers.QuotaTierResolver // 001063: listing quota staff-tier overrides
}

// BookingEscrowCoordinator is the §128 service-escrow seam used before
// booking lifecycle transitions that can strand vault funds. Implemented by
// the server adapter so servicedir stays independent of stablecoin internals.
type BookingEscrowCoordinator interface {
	PrepareCancellation(ctx context.Context, bookingID, actorID pgtype.UUID, note string) error
	PrepareDispute(ctx context.Context, bookingID, actorID pgtype.UUID, reason string) error
	ValidateAdminTransition(ctx context.Context, bookingID pgtype.UUID, targetStatus string) error
}

// ErrEscrowResolutionRequired blocks a booking transition that would strand
// value in a live escrow vault.
var ErrEscrowResolutionRequired = errors.New("servicedir: escrow resolution required")

// SetEscrowCoordinator wires the booking/escrow lifecycle bridge.
func (s *Service) SetEscrowCoordinator(c BookingEscrowCoordinator) { s.escrow = c }

func (s *Service) prepareEscrowCancellation(ctx context.Context, row BookingRow, actorID pgtype.UUID, note string) error {
	if s.escrow == nil || row.PurchaseMode != PurchaseModeFull {
		return nil
	}
	return s.escrow.PrepareCancellation(ctx, row.ID, actorID, note)
}

func (s *Service) prepareEscrowDispute(ctx context.Context, row BookingRow, actorID pgtype.UUID, reason string) error {
	if s.escrow == nil || row.PurchaseMode != PurchaseModeFull {
		return nil
	}
	return s.escrow.PrepareDispute(ctx, row.ID, actorID, reason)
}

func (s *Service) validateEscrowAdminTransition(ctx context.Context, row BookingRow, targetStatus string) error {
	if s.escrow == nil || row.PurchaseMode != PurchaseModeFull {
		return nil
	}
	return s.escrow.ValidateAdminTransition(ctx, row.ID, targetStatus)
}

// SetTierResolver wires the tier resolver for
// services.listings.max_per_user.{tier} quota overrides (001063).
func (s *Service) SetTierResolver(t tiers.QuotaTierResolver) { s.tierResolver = t }

// ErrListingQuotaExceeded is returned when a user exceeds
// services.listings.max_per_user.{tier}.
var ErrListingQuotaExceeded = errors.New("service_listing quota exceeded")

// defaultStaffListingCaps are the staff-tier fallbacks for
// services.listings.max_per_user.{tier}; subscription tiers fall back to the
// flat key. -1 = unlimited.
var defaultStaffListingCaps = map[string]int{
	"staff":       100,
	"admin":       250,
	"super_admin": -1,
}

// EventTracker records platform analytics events (§102). The
// analytics.Service satisfies this via the server package's adapter —
// same signature the mentorship compat layer uses.
type EventTracker interface {
	TrackEvent(ctx context.Context, userID pgtype.UUID, eventType, entityType string, entityID pgtype.UUID, meta map[string]any) error
}

// SetEventTracker wires the analytics tracker for §102 mentorship events.
func (s *Service) SetEventTracker(t EventTracker) { s.tracker = t }

// trackEvent is a best-effort analytics emitter — failures are logged,
// never fatal (mirrors the mentorship compat layer's helper).
func (s *Service) trackEvent(ctx context.Context, userID pgtype.UUID, eventType, entityType string, entityID pgtype.UUID, meta map[string]any) {
	if s.tracker == nil {
		return
	}

	if err := s.tracker.TrackEvent(ctx, userID, eventType, entityType, entityID, meta); err != nil {
		slog.Warn("servicedir: track event", "event_type", eventType, "error", err)
	}
}

// TaskEnqueuer enqueues Asynq tasks (§111 booking lifecycle).
type TaskEnqueuer interface {
	Enqueue(taskType string, payload []byte, opts ...interface{}) error
}

// PaymentCreator is the narrow §17 payments seam for platform-fee intents.
type PaymentCreator interface {
	CreatePayment(ctx context.Context, userID pgtype.UUID, input PaymentInput) (PaymentResult, error)
	// ResumePayment re-initiates a hosted checkout on an existing pending
	// payment row (§111 POST /me/service-bookings/:id/pay).
	ResumePayment(ctx context.Context, paymentID, userID pgtype.UUID, email, returnURL string) (PaymentResult, error)
}

// PaymentInput mirrors payments.CreatePaymentInput (declared here to keep
// the servicedir package free of a payments import cycle — the server
// package wires the adapter). Idempotency is implicit: when the booking
// route runs behind mw.IdempotencyMiddleware the header propagates to the
// payment row via ctx (mw.IdempotencyKeyFromContext → payments.idempotency_key).
type PaymentInput struct {
	Provider    string
	PurposeType string
	PurposeID   string
	Amount      int64
	Currency    string
	Email       string
	Metadata    map[string]interface{}
	ReturnURL   string
}

// PaymentResult mirrors payments.CreatePaymentResult.
type PaymentResult struct {
	PaymentID   string
	CheckoutURL string
	Status      string
}

// NewService creates a service directory service.
func NewService(store *Store, contentSvc ContentService, settings *config.Settings) *Service {
	return &Service{
		store:    store,
		content:  contentSvc,
		settings: settings,
	}
}

// SetCache injects the Valkey client for the §111 package detail cache.
func (s *Service) SetCache(vk valkeycompat.Cmdable) { s.vk = vk }

// SetEnqueuer injects the Asynq enqueuer for §111 booking tasks.
func (s *Service) SetEnqueuer(e TaskEnqueuer) { s.enqueuer = e }

// SetPayments injects the §17 payment creator for platform-fee intents.
func (s *Service) SetPayments(p PaymentCreator) { s.payments = p }

// DMConversationCreator opens a direct-message thread between two users
// (§48/ADR-110 seam). The websocket.DMStore satisfies this signature —
// wired by the server package; until then the field is nil and the
// mentorship-accept auto-open is skipped silently.
type DMConversationCreator interface {
	GetOrCreateConversation(ctx context.Context, participant1ID, participant2ID pgtype.UUID) (gen.DmConversation, error)
	// Non-creating lookup — lets read paths link to an existing thread
	// without minting one (GetBooking → dm_conversation_id).
	GetConversationByParticipants(ctx context.Context, userA, userB pgtype.UUID) (gen.DmConversation, error)
}

// SetDMCreator injects the §48 DM creator used to auto-open a thread
// between mentor and mentee on mentorship-request accept.
func (s *Service) SetDMCreator(d DMConversationCreator) { s.dmCreator = d }

// §111 booking notifications are dispatched inside the Asynq worker
// handlers (service:booking_created / service:booking_status_changed),
// not through a service-level notifier seam — payloads carry booking IDs
// and the worker fans out to org members / the booker.

// FeatureChecker resolves feature flag state from the feature_flags table —
// the single source of truth for reachability (Ref: internal/features/features.go).
// system_settings is consulted only as a fallback when no checker is injected.
type FeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// SetFeatureChecker injects the feature flag checker so Enabled reads the
// feature_flags table instead of drifting against system_settings.
func (s *Service) SetFeatureChecker(c FeatureChecker) { s.checker = c }

// Enabled reads the service_directory.enabled flag (§98). Prefers the
// injected FeatureChecker; falls back to system_settings for backward
// compatibility.
func (s *Service) Enabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "service_directory.enabled")
	}

	if s.settings == nil {
		return false
	}

	return s.settings.GetBoolOr(ctx, "service_directory.enabled", false)
}

// PackagesEnabled reads the service_packages.enabled flag (§111) — gates
// package creation, the bookings pipeline, and the kind=package filter.
// Independent of the directory flag so the directory can ship while
// packages remain dark-launched.
func (s *Service) PackagesEnabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "service_packages.enabled")
	}

	if s.settings == nil {
		return false
	}

	return s.settings.GetBoolOr(ctx, "service_packages.enabled", false)
}

// EscrowServicesEnabled reads feature.escrow_services (§128). It gates the
// full-payment purchase mode whose settlement runs through the service escrow
// vault rather than the legacy hosted platform-fee checkout.
func (s *Service) EscrowServicesEnabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "feature.escrow_services")
	}
	if s.settings == nil {
		return false
	}
	return s.settings.GetBoolOr(ctx, "feature.escrow_services", false)
}

// MentorshipEnabled reads the mentorship.enabled flag (§102/000824) —
// gates mentorship-kind bookings, the provider respond route, the
// role=provider inbox, and the kind=mentorship list filter. Same shape
// as PackagesEnabled.
func (s *Service) MentorshipEnabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "mentorship.enabled")
	}

	if s.settings == nil {
		return false
	}

	return s.settings.GetBoolOr(ctx, "mentorship.enabled", false)
}

// Option is a single selectable value exposed by the option endpoints.
// The taxonomy fields (description/icon/accent_color/applies_to) are
// additive — populated only by DB-backed sources such as
// service_categories; older consumers see the same {value,label} shape.
type Option struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Icon        string `json:"icon,omitempty"`
	AccentColor string `json:"accent_color,omitempty"`
	AppliesTo   string `json:"applies_to,omitempty"`
}

var categoryLabels = map[string]string{
	CategoryImmigrationLegal: "Immigration & legal",
	CategoryRelocation:       "Relocation",
	CategoryFinance:          "Finance",
	CategoryEducation:        "Education",
	CategoryHealth:           "Health",
	CategoryCommunity:        "Community",
	CategoryOther:            "Other",
}

func sortOptions(opts []Option) {
	sort.Slice(opts, func(i, j int) bool { return opts[i].Value < opts[j].Value })
}

// Categories returns the service category options for pickers (Rule 16).
// Primary source is the service_categories table — the dynamic
// marketplace taxonomy, active rows only, in position order; the
// hardcoded §98 enum is the fallback when the store is unwired or the
// query errors so the endpoint never hard-fails.
func (s *Service) Categories(ctx context.Context) []Option {
	if s.store != nil {
		if rows, err := s.store.listCategories(ctx, false); err == nil && len(rows) > 0 {
			out := make([]Option, 0, len(rows))

			for _, r := range rows {
				if !r.IsActive {
					continue
				}

				out = append(out, Option{
					Value:       r.Slug,
					Label:       r.Label,
					Description: strOrEmpty(r.Description),
					Icon:        strOrEmpty(r.Icon),
					AccentColor: strOrEmpty(r.AccentColor),
					AppliesTo:   r.AppliesTo,
				})
			}

			return out
		}
	}

	out := make([]Option, 0, len(categoryLabels))
	for v, label := range categoryLabels {
		out = append(out, Option{Value: v, Label: label})
	}

	sortOptions(out)

	return out
}

// categorySet resolves the valid service_category set. Primary source is
// the service_categories table (dynamic taxonomy); the hardcoded §98 enum
// is the fallback when the store is unwired or the table errors — callers
// must never see a hard failure for category validation.
func (s *Service) categorySet(ctx context.Context) map[string]struct{} {
	if s.store != nil {
		if rows, err := s.store.listCategories(ctx, false); err == nil && len(rows) > 0 {
			set := make(map[string]struct{}, len(rows))

			for _, r := range rows {
				if r.IsActive {
					set[r.Slug] = struct{}{}
				}
			}

			return set
		}
	}

	return validCategories
}

// isValidVerificationTypeDB resolves the managed verification_types
// taxonomy for scope 'service_listing' (migration 001013) with the compiled
// §98 enum as fallback — same contract as categorySet.
func (s *Service) isValidVerificationTypeDB(ctx context.Context, value string) bool {
	if s.store != nil {
		if values, err := s.store.listActiveVerificationTypeValues(ctx); err == nil && len(values) > 0 {
			for _, v := range values {
				if v == value {
					return true
				}
			}
			return false
		}
	}
	return IsValidVerificationType(value)
}

// IsValidCategoryDB reports whether slug is a valid service_category in
// the dynamic taxonomy. Shares categorySet's fallback to the §98 static
// enum when the store is unwired or the query errors — the slug check is
// identical, this exported form exists for admin category tooling.
func (s *Service) IsValidCategoryDB(ctx context.Context, slug string) bool {
	_, ok := s.categorySet(ctx)[slug]
	return ok
}

// ErrInvalidCategory is returned when a create/edit input supplies a
// service_category slug that is not an active row in the dynamic
// service_categories taxonomy (with the §98 enum as fallback).
var ErrInvalidCategory = errors.New("invalid service_category")

// ErrInvalidVerificationType is returned when an admin verify request
// supplies a verification_type that is not in the §98 canonical enum
// (BUG-010).
var ErrInvalidVerificationType = errors.New("invalid verification_type")

// §111 error sentinels.
var (
	// ErrPackagesDisabled — service_packages.enabled flag is off.
	ErrPackagesDisabled = errors.New("service packages are not enabled")
	// ErrOrgRequired — packages must be authored under an organization.
	ErrOrgRequired = errors.New("org_id is required for packages")
	// ErrOrgNotVerified — §111 trust gate: packages require a verified org
	// with business/professional_body verification (403
	// organization_not_verified, same code as §61 self-serve ads).
	ErrOrgNotVerified = errors.New("organization_not_verified")
	// ErrPurchaseModeUnavailable — purchase_mode='full' is deferred (§111
	// Non-Goals); also used when 'paid' is requested while fee_enabled=false.
	ErrPurchaseModeUnavailable = errors.New("purchase_mode_unavailable")
	// ErrInvalidListingKind — unknown listing_kind value.
	ErrInvalidListingKind = errors.New("invalid listing_kind")
	// ErrInvalidPurchaseMode — unknown purchase_mode value.
	ErrInvalidPurchaseMode = errors.New("invalid purchase_mode")
	// ErrInvalidPricePer — unknown price_per value.
	ErrInvalidPricePer = errors.New("invalid price_per")
	// ErrMissingPackagePrice — purchase_mode='paid' requires price_amount +
	// price_currency.
	ErrMissingPackagePrice = errors.New("paid packages require price_amount and price_currency")
	// ErrTooManyPackageItems — exceeds service_packages.max_items.
	ErrTooManyPackageItems = errors.New("too many package items")
	// ErrItemCrossOrg — component_content_id links to a listing owned by a
	// different org (§111: same-org links only).
	ErrItemCrossOrg = errors.New("package items can only link to the same organization's listings")
	// ErrItemIsPackage — a package cannot nest another package as a
	// component (§111: components are services).
	ErrItemIsPackage = errors.New("package items cannot link to another package")
	// ErrInvalidItem — malformed package item input (missing title, bad
	// component reference).
	ErrInvalidItem = errors.New("invalid package item")
	// ErrInvalidDeparture — malformed departure input.
	ErrInvalidDeparture = errors.New("invalid departure")
	// ErrInvalidURL — website_url/booking_url is rendered as <a href> on
	// public listing pages — non-http(s) schemes are stored-XSS vectors.
	ErrInvalidURL = errors.New("url must be a valid http or https URL")
	// ErrNotPackage — a package-scoped route hit a listing_kind='service' row.
	ErrNotPackage = errors.New("not a package listing")
	// ErrDepartureFull — capacity guard rejected a confirm (§111: 409
	// departure_full).
	ErrDepartureFull = errors.New("departure_full")
	// ErrInvalidBookingTransition — the requested status transition is not
	// legal from the booking's current state.
	ErrInvalidBookingTransition = errors.New("invalid_booking_transition")
	// ErrProviderNotConfigured — the booking's payment provider is a valid
	// name but not registered on this deployment (503
	// provider_not_configured). Translated from
	// payments.ErrProviderNotConfigured at the adapter seam.
	ErrProviderNotConfigured = errors.New("provider_not_configured")
	// ErrBookingUnavailable — the listing does not accept bookings (wrong
	// purchase_mode, unlisted, or suspended).
	ErrBookingUnavailable = errors.New("listing does not accept bookings")
	// ErrIdempotencyRequired — Rule 9: paid booking initiation requires the
	// Idempotency-Key header (400 idempotency_key_required).
	ErrIdempotencyRequired = errors.New("idempotency_key_required")
	// ErrInvalidIntent — intent value or intent/purchase_mode mismatch on
	// POST /services/:id/bookings (400 invalid_intent).
	ErrInvalidIntent = errors.New("invalid_intent")
	// ErrMentorshipDisabled — a mentorship-kind surface was hit while the
	// mentorship.enabled flag is off (404 mentorship_disabled).
	ErrMentorshipDisabled = errors.New("mentorship is not enabled")
	// ErrDuplicateRequest — the booker already holds an open mentorship
	// request (pending|confirmed) against the mentor's shadow listing
	// (409 duplicate_request). Replaces the dropped mentorship_connections
	// dedupe (000824).
	ErrDuplicateRequest = errors.New("duplicate_request")
	// ErrDuplicateInquiry — the booker already holds an open inquiry to the
	// same listing author (idx_svc_bookings_mentorship_open_uniq covers
	// every org_id IS NULL row — the author-provider arm included).
	ErrDuplicateInquiry = errors.New("duplicate_inquiry")
	// ErrMentorAtCapacity — the provider's active_mentee_count has reached
	// mentor_capacity (409 mentor_at_capacity).
	ErrMentorAtCapacity = errors.New("mentor_at_capacity")
	// ErrSelfMentorship — the booker is the listing's own author/provider
	// (400 cannot_self_mentor).
	ErrSelfMentorship = errors.New("cannot request mentorship from yourself")

	// ErrSelfBooking — the booker is the listing's own author; a personal
	// listing's inquiry arm delivers to the author, so a self-inquiry has
	// no recipient (409 self_booking).
	ErrSelfBooking = errors.New("cannot send an inquiry to your own listing")
	// ErrMentorshipListingManaged — a write tried to mint or mutate a
	// listing_kind='mentorship' row through the public create/edit paths.
	// Shadow listings are managed exclusively by the mentor-profile
	// pipeline (EnsureMentorShadowListing / RetireMentorShadowListing via
	// PATCH /me/mentor-profile) so the shadow always mirrors the mentor's
	// profile (400 mentorship_listing_managed).
	ErrMentorshipListingManaged = errors.New("mentorship listings are managed via the mentor profile")
	// ErrCheckoutFieldsRequired — provider/email are required to open the
	// platform-fee checkout on a paid booking (400 checkout_fields_required).
	ErrCheckoutFieldsRequired = errors.New("checkout_fields_required")
	// ErrInvalidProvider — the checkout provider is not in the §17 enum
	// (400 invalid_provider). Checked before the booking row is written.
	ErrInvalidProvider = errors.New("invalid_provider")
	// ErrInvalidPreferredDates — the preferred_dates object failed shape
	// or ordering validation (400 invalid_preferred_dates).
	ErrInvalidPreferredDates = errors.New("invalid_preferred_dates")
	// ErrInvalidInput — a well-formed field was supplied that the booking
	// kind does not accept at all (preferred_dates on a mentorship-kind
	// request — rejected outright per the §111 hardening amendment, not
	// silently dropped) (400 invalid_input).
	ErrInvalidInput = errors.New("invalid_input")
	// ErrInvalidID — a UUID path/query parameter failed to parse
	// (400 invalid_id).
	ErrInvalidID = errors.New("invalid_id")
	// ErrInputTooLong — a free-text booking input (note, goals,
	// cancel_reason, dispute_reason, respond note) exceeded the
	// maxBookingTextLen character cap (400 input_too_long).
	ErrInputTooLong = errors.New("input_too_long")
	// ErrPackageOrgImmutable — the selling org of a package cannot change
	// post-create; the merchant of record is bound to the booking pipeline.
	ErrPackageOrgImmutable = errors.New("package_org_immutable")
	// ErrInvalidFeaturedMedia — featured_media_id failed UUID parsing on a
	// create/edit payload (400 invalid_featured_media_id).
	ErrInvalidFeaturedMedia = errors.New("invalid featured_media_id")
	// ErrPaymentPending — the booking's fee checkout hasn't settled yet:
	// the booking exists but the org cannot act on it until money moves
	// (403 payment_pending, not a 404 — the row is real, just not
	// actionable).
	ErrPaymentPending = errors.New("fee payment pending")
)

// §114 structured-content sentinels — faqs[]/steps[] write validation
// (400 too_many_faqs / invalid_faq / too_many_steps / invalid_step).
var (
	// ErrTooManyFaqs — exceeds service_marketplace.content.max_faqs.
	ErrTooManyFaqs = errors.New("too many faqs")
	// ErrInvalidFaq — malformed faq entry (empty/oversized question,
	// oversized answer).
	ErrInvalidFaq = errors.New("invalid faq")
	// ErrTooManySteps — exceeds service_marketplace.content.max_steps.
	ErrTooManySteps = errors.New("too many steps")
	// ErrInvalidStep — malformed step entry (empty/oversized title,
	// oversized description).
	ErrInvalidStep = errors.New("invalid step")
	// 000829 page-content sentinels (400 too_many_*/invalid_*).
	ErrTooManySellingPoints = errors.New("too many selling points")
	ErrInvalidSellingPoint  = errors.New("invalid selling point")
	ErrTooManyFacts         = errors.New("too many facts")
	ErrInvalidFact          = errors.New("invalid fact")
	ErrTooManyIncluded      = errors.New("too many included entries")
	ErrInvalidIncluded      = errors.New("invalid included entry")
	ErrTooManyHighlights    = errors.New("too many highlights")
	ErrInvalidHighlight     = errors.New("invalid highlight")
	ErrTooManyAudience      = errors.New("too many audience entries")
	ErrInvalidAudience      = errors.New("invalid audience entry")
)

// ---------------------------------------------------------------------------
// Admin service_categories CRUD (marketplace upgrade — dynamic taxonomy)
// ---------------------------------------------------------------------------

// CategoryInput is the admin payload for creating or patching a
// service_categories row. Slug is immutable after creation — listings
// reference it by value via service_listing_meta.service_category — so
// PATCH rejects a body slug that disagrees with the path slug. Position
// and IsActive are pointers so "not supplied" can ride the update query's
// COALESCE; the text fields use "" as not-supplied (clearing a field is
// not supported — set a new value instead).
type CategoryInput struct {
	Slug        string `json:"slug"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	AccentColor string `json:"accent_color"`
	AppliesTo   string `json:"applies_to"`
	Position    *int32 `json:"position"`
	IsActive    *bool  `json:"is_active"`
}

// CategoryInputError is a validation failure on CategoryInput. Msg is
// safe to surface verbatim in the API error envelope (400 invalid_input).
type CategoryInputError struct{ Msg string }

func (e *CategoryInputError) Error() string { return e.Msg }

// ErrCategoryExists is returned when a category create hits the slug
// unique constraint (SQLSTATE 23505) — mapped to 409 category_exists.
var ErrCategoryExists = errors.New("service category slug already exists")

// categorySlugRe constrains taxonomy slugs to lowercase snake_case
// tokens, matching every seeded row in migration 000803.
var categorySlugRe = regexp.MustCompile(`^[a-z][a-z0-9_]{1,48}$`)

// categoryAppliesTo enumerates the CHECK constraint values on
// service_categories.applies_to ('mentorship' added by 000824).
var categoryAppliesTo = map[string]struct{}{
	"service":    {},
	"package":    {},
	"mentorship": {},
	"both":       {},
}

// categoryAccentPalette is the token-mapped palette admins pick from —
// free hex is rejected (marketplace spec §2.1). 'cyan' is included for
// compatibility with the seeded 'insurance' row (migration 000803).
var categoryAccentPalette = map[string]struct{}{
	"violet": {}, "green": {}, "amber": {}, "blue": {}, "sky": {},
	"emerald": {}, "rose": {}, "orange": {}, "slate": {}, "indigo": {},
	"gray": {}, "cyan": {},
}

func categoryInputErr(format string, args ...any) *CategoryInputError {
	return &CategoryInputError{Msg: fmt.Sprintf(format, args...)}
}

// validateCategoryInput enforces the taxonomy constraints shared by
// create and update. Slug format is checked only on create (the slug is
// immutable thereafter); label is required on every write because the
// update query sets it unconditionally.
func validateCategoryInput(in CategoryInput, creating bool) error {
	if creating && !categorySlugRe.MatchString(in.Slug) {
		return categoryInputErr("slug must match ^[a-z][a-z0-9_]{1,48}$")
	}

	if strings.TrimSpace(in.Label) == "" {
		return categoryInputErr("label is required")
	}

	if len(in.Label) > 80 {
		return categoryInputErr("label must be 80 characters or fewer")
	}

	if in.AppliesTo != "" {
		if _, ok := categoryAppliesTo[in.AppliesTo]; !ok {
			return categoryInputErr("applies_to must be one of service|package|mentorship|both")
		}
	}

	if in.AccentColor != "" {
		if _, ok := categoryAccentPalette[in.AccentColor]; !ok {
			return categoryInputErr("accent_color must be one of violet|green|amber|blue|sky|emerald|rose|orange|slate|indigo|gray|cyan")
		}
	}

	return nil
}

// AdminListCategories returns every service_categories row — active and
// inactive — in position order for the admin taxonomy manager.
func (s *Service) AdminListCategories(ctx context.Context) ([]gen.ServiceCategory, error) {
	return s.store.listCategories(ctx, false)
}

// AdminCreateCategory inserts a service_categories row after validation.
// A slug unique-violation maps to ErrCategoryExists (409 category_exists).
func (s *Service) AdminCreateCategory(ctx context.Context, in CategoryInput) (gen.ServiceCategory, error) {
	if err := validateCategoryInput(in, true); err != nil {
		return gen.ServiceCategory{}, err
	}

	// applies_to is COALESCE'd to 'both' — an explicit "" would land in the
	// CHECK constraint, so collapse it to NULL (which means "defaulted").
	var appliesTo interface{}
	if in.AppliesTo != "" {
		appliesTo = in.AppliesTo
	}

	row, err := s.store.createCategory(ctx, gen.CreateServiceCategoryParams{
		Slug:        in.Slug,
		Label:       in.Label,
		Description: nilIfEmpty(&in.Description),
		Icon:        nilIfEmpty(&in.Icon),
		AccentColor: nilIfEmpty(&in.AccentColor),
		AppliesTo:   appliesTo,
		Position:    in.Position, // *int32 — nil encodes as NULL → COALESCE default
		IsActive:    in.IsActive, // *bool — nil encodes as NULL → COALESCE default
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return gen.ServiceCategory{}, ErrCategoryExists
		}

		return gen.ServiceCategory{}, err
	}

	return row, nil
}

// AdminUpdateCategory patches a service_categories row. The slug is
// immutable — a body slug that disagrees with the path slug is rejected.
// description/icon/accent_color are unconditional SETs (sqlc.narg), so an
// omitted field carries the current value forward instead of clearing to
// NULL. Unknown slug surfaces pgx.ErrNoRows (404).
func (s *Service) AdminUpdateCategory(ctx context.Context, slug string, in CategoryInput) (gen.ServiceCategory, error) {
	if in.Slug != "" && in.Slug != slug {
		return gen.ServiceCategory{}, categoryInputErr("slug is immutable and cannot be changed")
	}

	if err := validateCategoryInput(in, false); err != nil {
		return gen.ServiceCategory{}, err
	}

	current, err := s.store.getCategoryBySlug(ctx, slug)
	if err != nil {
		return gen.ServiceCategory{}, err
	}

	description := current.Description
	if in.Description != "" {
		description = &in.Description
	}

	icon := current.Icon
	if in.Icon != "" {
		icon = &in.Icon
	}

	accentColor := current.AccentColor
	if in.AccentColor != "" {
		accentColor = &in.AccentColor
	}

	var appliesTo *string
	if in.AppliesTo != "" {
		appliesTo = &in.AppliesTo
	}

	return s.store.updateCategory(ctx, gen.UpdateServiceCategoryParams{
		Label:       in.Label,
		Description: description,
		Icon:        icon,
		AccentColor: accentColor,
		AppliesTo:   appliesTo,
		Position:    in.Position,
		IsActive:    in.IsActive,
		Slug:        slug,
	})
}

// AdminDeleteCategory removes a service_categories row. Slugs still
// referenced by listings are soft-disabled (is_active=false) so those
// listings keep resolving a label; unreferenced slugs are hard-deleted.
// Unknown slug surfaces pgx.ErrNoRows (404).
func (s *Service) AdminDeleteCategory(ctx context.Context, slug string) error {
	current, err := s.store.getCategoryBySlug(ctx, slug)
	if err != nil {
		return err
	}

	count, err := s.store.countListingsByCategory(ctx, slug)
	if err != nil {
		return err
	}

	if count > 0 {
		// In use → soft-disable via the update query. label/description/
		// icon/accent_color are unconditional SETs, so carry the current
		// values; only is_active actually changes.
		_, err = s.store.updateCategory(ctx, gen.UpdateServiceCategoryParams{
			Label:       current.Label,
			Description: current.Description,
			Icon:        current.Icon,
			AccentColor: current.AccentColor,
			IsActive:    boolPtr(false),
			Slug:        slug,
		})

		return err
	}

	return s.store.deleteCategory(ctx, slug)
}

// boolPtr returns a pointer to b.
func boolPtr(b bool) *bool { return &b }

// Create creates a new service listing — a contents row with
// content_type='service_listing' plus a service_listing_meta row. The
// listing is created in 'in_review' status and enters the admin review
// queue (BUG-013). For listing_kind='package' the §111 gates apply:
// feature flag, org membership, verified-org check, purchase_mode
// validation, items/departures write. canCreatePackage carries the
// caller's service.package.create permission (checked at route level).
func (s *Service) Create(ctx context.Context, authorID pgtype.UUID, input CreateServiceInput, canCreatePackage bool) (ServiceDTO, error) {
	if input.Title == "" {
		return ServiceDTO{}, errors.New("title is required")
	}

	// Per-user listing quota: services.listings.max_per_user.{tier} wins,
	// staff tiers fall back to defaultStaffListingCaps, the flat key or 5
	// otherwise. -1 = unlimited (001063).
	if limit := tiers.QuotaLimit(ctx, s.tierResolver, s.settings, authorID, "services.listings.max_per_user", 5, defaultStaffListingCaps); limit >= 0 {
		if cnt, err := s.store.read.CountServiceListingsByAuthor(ctx, authorID); err == nil && cnt >= int64(limit) {
			return ServiceDTO{}, ErrListingQuotaExceeded
		}
	}
	// BUG-013: validate service_category against the dynamic taxonomy —
	// categorySet resolves the service_categories table with the §98 enum
	// as fallback. Empty is rejected because the column is NOT NULL (and
	// "" never matches a slug).
	if _, ok := s.categorySet(ctx)[input.ServiceCategory]; input.ServiceCategory == "" || !ok {
		return ServiceDTO{}, ErrInvalidCategory
	}

	listingKind := input.ListingKind
	if listingKind == "" {
		listingKind = ListingKindService
	}

	if !IsValidListingKind(listingKind) {
		return ServiceDTO{}, ErrInvalidListingKind
	}

	// 000824: 'mentorship' is a valid column value but not a client-
	// selectable kind — a mentor's shadow listing is minted only by
	// EnsureMentorShadowListing behind the mentorship opt-in +
	// mentorship.become_mentor flow. Accepting it here would let any
	// service.create holder forge a self-attributed shadow
	// (provider_user_id = author) and bypass opt-in entirely.
	if listingKind == ListingKindMentorship {
		return ServiceDTO{}, ErrMentorshipListingManaged
	}

	isPackage := listingKind == ListingKindPackage

	if isPackage && !s.PackagesEnabled(ctx) {
		return ServiceDTO{}, ErrPackagesDisabled
	}

	if isPackage && !canCreatePackage {
		return ServiceDTO{}, ErrNotOwner // surfaced as 403 package_create_required upstream
	}

	var orgID pgtype.UUID
	if input.OrgID != "" {
		if err := orgID.Scan(input.OrgID); err != nil {
			return ServiceDTO{}, fmt.Errorf("invalid org_id: %w", err)
		}
	}

	if isPackage {
		// §111: packages are org-authored only.
		if !orgID.Valid {
			return ServiceDTO{}, ErrOrgRequired
		}

		// The caller must belong to the selling org (financial exposure —
		// stricter than plain listings, mirroring the §61 ads gate).
		isMember, err := s.store.IsOrgMember(ctx, orgID, authorID)
		if err != nil {
			return ServiceDTO{}, fmt.Errorf("servicedir: check org membership: %w", err)
		}

		if !isMember {
			return ServiceDTO{}, ErrNotOrgMember
		}

		// §111 verified-org gate: verified=true AND verification_type IN
		// ('business','professional_body'); relaxed by
		// service_packages.require_verified_org=false for testing.
		if s.settings.GetBoolOr(ctx, "service_packages.require_verified_org", true) {
			v, err := s.store.GetOrgVerification(ctx, orgID)
			if err != nil {
				return ServiceDTO{}, fmt.Errorf("servicedir: org verification check: %w", err)
			}

			vtype := ""
			if v.VerificationType != nil {
				vtype = *v.VerificationType
			}

			if !v.Verified || (vtype != "business" && vtype != VerificationTypeProfessionalBody) {
				return ServiceDTO{}, ErrOrgNotVerified
			}
		}
	}

	// §98: an org-linked plain listing lands in that org's inbox and is
	// editable by its members (service.edit_own), so the author must
	// belong to the named org — without this check any service.create
	// holder could attribute listings to an arbitrary org.
	if !isPackage && orgID.Valid {
		isMember, err := s.store.IsOrgMember(ctx, orgID, authorID)
		if err != nil {
			return ServiceDTO{}, fmt.Errorf("servicedir: check org membership: %w", err)
		}

		if !isMember {
			return ServiceDTO{}, ErrNotOrgMember
		}
	}

	// §111 purchase_mode validation.
	purchaseMode := input.PurchaseMode
	if purchaseMode == "" {
		purchaseMode = PurchaseModeInquiry
	}

	if purchaseMode == PurchaseModeFull && !s.EscrowServicesEnabled(ctx) {
		return ServiceDTO{}, ErrPurchaseModeUnavailable
	}

	if !IsValidPurchaseMode(purchaseMode) {
		return ServiceDTO{}, ErrInvalidPurchaseMode
	}

	if !isPackage && purchaseMode != PurchaseModeInquiry && purchaseMode != PurchaseModeExternal && purchaseMode != PurchaseModeFull {
		// Plain services can link out (external), take inquiries, or use the
		// §128 full-escrow mode. Legacy fiat-fee `paid` remains package-only.
		return ServiceDTO{}, ErrPurchaseModeUnavailable
	}

	if input.PricePer != "" && !IsValidPricePer(input.PricePer) {
		return ServiceDTO{}, ErrInvalidPricePer
	}

	if purchaseMode == PurchaseModePaid || purchaseMode == PurchaseModeFull {
		if input.PriceAmount == nil || *input.PriceAmount <= 0 || input.PriceCurrency == "" {
			return ServiceDTO{}, ErrMissingPackagePrice
		}

		if purchaseMode == PurchaseModePaid && !s.settings.GetBoolOr(ctx, "service_packages.fee_enabled", true) {
			return ServiceDTO{}, ErrPurchaseModeUnavailable
		}
	}

	// Full escrow is a financial settlement mode: it needs an accountable
	// organization inbox/owner exactly like package settlement. An org-less
	// personal listing cannot take booking-intent rows, so accepting the mode
	// here would create a listing nobody could ever book.
	if purchaseMode == PurchaseModeFull {
		if !orgID.Valid {
			return ServiceDTO{}, ErrOrgRequired
		}
		isMember, err := s.store.IsOrgMember(ctx, orgID, authorID)
		if err != nil {
			return ServiceDTO{}, fmt.Errorf("servicedir: check org membership: %w", err)
		}
		if !isMember {
			return ServiceDTO{}, ErrNotOrgMember
		}
		if s.settings.GetBoolOr(ctx, "service_packages.require_verified_org", true) {
			v, err := s.store.GetOrgVerification(ctx, orgID)
			if err != nil {
				return ServiceDTO{}, fmt.Errorf("servicedir: org verification check: %w", err)
			}
			vtype := ""
			if v.VerificationType != nil {
				vtype = *v.VerificationType
			}
			if !v.Verified || (vtype != "business" && vtype != "professional_body") {
				return ServiceDTO{}, ErrOrgNotVerified
			}
		}
	}

	var destSpaceID pgtype.UUID
	if input.DestinationSpaceID != "" {
		if err := destSpaceID.Scan(input.DestinationSpaceID); err != nil {
			return ServiceDTO{}, fmt.Errorf("invalid destination_space_id: %w", err)
		}
	}

	var citySpaceID pgtype.UUID
	if input.CitySpaceID != "" {
		if err := citySpaceID.Scan(input.CitySpaceID); err != nil {
			return ServiceDTO{}, fmt.Errorf("invalid city_space_id: %w", err)
		}
	}

	// contents.featured_image_id is a media row reference — parse only;
	// media existence/ownership is not validated (no FK on the column).
	var featuredImageID pgtype.UUID
	if input.FeaturedImageID != "" {
		if err := featuredImageID.Scan(input.FeaturedImageID); err != nil {
			return ServiceDTO{}, ErrInvalidFeaturedMedia
		}
	}

	originCommunities, err := normalizeOriginCommunities(input.OriginCommunities)
	if err != nil {
		return ServiceDTO{}, fmt.Errorf("invalid origin_communities: %w", err)
	}

	availableFrom, err := parseOptionalDate(input.AvailableFrom)
	if err != nil {
		return ServiceDTO{}, fmt.Errorf("invalid available_from: %w", err)
	}

	availableUntil, err := parseOptionalDate(input.AvailableUntil)
	if err != nil {
		return ServiceDTO{}, fmt.Errorf("invalid available_until: %w", err)
	}

	itemParams, err := s.validatePackageItems(ctx, orgID, input.Items)
	if err != nil {
		return ServiceDTO{}, err
	}

	depParams, err := validatePackageDepartures(input.Departures)
	if err != nil {
		return ServiceDTO{}, err
	}

	// §114: faqs[]/steps[] apply to all listing kinds — validate + encode
	// to the jsonb column shape before any write.
	faqsJSON, err := s.encodeListingFaqs(ctx, input.Faqs)
	if err != nil {
		return ServiceDTO{}, err
	}

	stepsJSON, err := s.encodeListingSteps(ctx, input.Steps)
	if err != nil {
		return ServiceDTO{}, err
	}

	// 000829 page content — same encode-before-write discipline as
	// faqs[]/steps[]; available on every listing kind.
	sellingPointsJSON, err := s.encodeIconEntries(ctx, "selling_points",
		"service_marketplace.content.max_selling_points", 6, input.SellingPoints,
		ErrTooManySellingPoints, ErrInvalidSellingPoint)
	if err != nil {
		return ServiceDTO{}, err
	}

	factsJSON, err := s.encodeFacts(ctx, input.Facts)
	if err != nil {
		return ServiceDTO{}, err
	}

	highlightsJSON, err := s.encodeChecklist(ctx, "highlights",
		"service_marketplace.content.max_highlights", 12, input.Highlights,
		ErrTooManyHighlights, ErrInvalidHighlight)
	if err != nil {
		return ServiceDTO{}, err
	}

	audienceJSON, err := s.encodeChecklist(ctx, "audience",
		"service_marketplace.content.max_audience", 12, input.Audience,
		ErrTooManyAudience, ErrInvalidAudience)
	if err != nil {
		return ServiceDTO{}, err
	}

	includedJSON, err := s.encodeIconEntries(ctx, "included",
		"service_marketplace.content.max_included", 12, input.Included,
		ErrTooManyIncluded, ErrInvalidIncluded)
	if err != nil {
		return ServiceDTO{}, err
	}

	// tiers[] is gated on service_packages.tiers_enabled — with the flag
	// off the field is silently ignored (no validation, no write). Applies
	// to every listing kind (§114 2026-10-10 amendment): service and
	// mentorship detail pages render the same pricing cards; only the
	// booking-side tier_id reference stays paid/package-bound.
	var tierParams []gen.CreateServicePackageTierParams
	if s.TiersEnabled(ctx) {
		tierParams, err = s.validatePackageTiers(ctx, input.Tiers)
		if err != nil {
			return ServiceDTO{}, err
		}
	}

	// BUG-013: create as 'in_review' so the listing enters the admin
	// review queue and can be published. 'draft' would make it
	// invisible with no publish path. Packages additionally require
	// review_before_publish per §111 — when that flag is off, a package
	// goes live immediately instead of entering the queue.
	createStatus := content.StatusInReview
	if isPackage && !s.settings.GetBoolOr(ctx, "service_packages.review_before_publish", true) {
		createStatus = content.StatusPublished
	}

	// mentor- slug reservation (000824): the 'mentor-<username>' namespace
	// belongs to mentor shadow listings. An organic title like "Mentor
	// Training" slugifies into the reserved space — re-suffix it rather
	// than erroring (the listing is legitimate) or silently squatting the
	// canonical shadow slot (the shadow ensure path would then collide).
	createSlug := ""
	if slugged := content.Slugify(input.Title); strings.HasPrefix(slugged, mentorSlugPrefix) {
		createSlug = slugged + "-listing"
	}

	contentRow, err := s.content.CreateContent(ctx, content.CreateContentInput{
		AuthorID:        authorID,
		OrganizationID:  orgID,
		ContentType:     content.TypeServiceListing,
		Title:           input.Title,
		Slug:            createSlug,
		Body:            input.Body,
		Status:          createStatus,
		Visibility:      content.VisibilityPublic,
		GeoSpaceID:      destSpaceID,
		FeaturedImageID: featuredImageID,
	})
	if err != nil {
		return ServiceDTO{}, fmt.Errorf("servicedir: create content: %w", err)
	}

	isRemote := input.IsRemote
	isVerified := false
	params := gen.CreateServiceListingMetaParams{
		ContentID:          contentRow.ID,
		OrgID:              orgID,
		ServiceCategory:    &input.ServiceCategory,
		DestinationSpaceID: destSpaceID,
		CitySpaceID:        citySpaceID,
		OriginCommunities:  originCommunities,
		IsRemote:           &isRemote,
		IsVerified:         &isVerified,
		ListingKind:        &listingKind,
		PriceAmount:        input.PriceAmount,
		Capacity:           input.Capacity,
		AvailableFrom:      availableFrom,
		AvailableUntil:     availableUntil,
		Faqs:               faqsJSON,
		Steps:              stepsJSON,
		SellingPoints:      sellingPointsJSON,
		Facts:              factsJSON,
		Highlights:         highlightsJSON,
		Audience:           audienceJSON,
		Included:           includedJSON,
	}

	// §111: packages are org-authored only — they never enter the §98
	// claim flow, so the row starts pre-claimed (approved) by the owning
	// org rather than 'unclaimed'.
	if isPackage {
		approved := ClaimStatusApproved
		params.ClaimStatus = &approved
		params.ClaimedByOrgID = orgID
	}

	if input.WebsiteURL != "" {
		if !httpx.IsAbsoluteHTTPURL(input.WebsiteURL) {
			return ServiceDTO{}, fmt.Errorf("%w: website_url", ErrInvalidURL)
		}
		params.WebsiteUrl = &input.WebsiteURL
	}

	if input.BookingURL != "" {
		if !httpx.IsAbsoluteHTTPURL(input.BookingURL) {
			return ServiceDTO{}, fmt.Errorf("%w: booking_url", ErrInvalidURL)
		}
		params.BookingUrl = &input.BookingURL
	}

	if input.PriceRange != "" {
		params.PriceRange = &input.PriceRange
	}

	if input.PriceCurrency != "" {
		params.PriceCurrency = &input.PriceCurrency
	}

	if input.PricePer != "" {
		params.PricePer = &input.PricePer
	}

	if purchaseMode != "" {
		params.PurchaseMode = &purchaseMode
	}

	metaRow, err := s.store.CreateMeta(ctx, params)
	if err != nil {
		slog.Error("servicedir: create service_listing_meta failed after content creation", "content_id", contentRow.ID, "error", err)
		// Compensating cleanup: without a meta row the content is an
		// orphaned 'service_listing' that no query can reach.
		s.deleteCreatedListing(ctx, contentRow.ID)

		return ServiceDTO{}, fmt.Errorf("servicedir: create service_listing_meta: %w", err)
	}

	if isPackage {
		// M1: the items/departures/tiers writes below run after the meta
		// commit, so any of them failing would leave a half-built package
		// (meta without items, or items without departures). The child
		// rows all hang off service_listing_meta with ON DELETE CASCADE
		// and the meta hangs off contents the same way — deleting the
		// content row rolls the whole partial package back.
		if err := s.store.ReplacePackageItems(ctx, metaRow.ID, itemParams); err != nil {
			slog.Error("servicedir: create package items failed", "meta_id", metaRow.ID, "error", err)
			s.deleteCreatedListing(ctx, contentRow.ID)

			return ServiceDTO{}, fmt.Errorf("servicedir: create package items: %w", err)
		}

		if err := s.store.ReplacePackageDepartures(ctx, metaRow.ID, nil, depParams); err != nil {
			slog.Error("servicedir: create package departures failed", "meta_id", metaRow.ID, "error", err)
			s.deleteCreatedListing(ctx, contentRow.ID)

			return ServiceDTO{}, fmt.Errorf("servicedir: create package departures: %w", err)
		}
	}

	// tiers[] write sits outside the package block — all listing kinds
	// carry pricing tiers (§114 2026-10-10 amendment).
	if s.TiersEnabled(ctx) {
		if err := s.store.ReplacePackageTiers(ctx, metaRow.ID, tierParams); err != nil {
			slog.Error("servicedir: create package tiers failed", "meta_id", metaRow.ID, "error", err)
			s.deleteCreatedListing(ctx, contentRow.ID)

			return ServiceDTO{}, fmt.Errorf("servicedir: create package tiers: %w", err)
		}
	}

	return s.getServiceDTOByID(ctx, contentRow.ID)
}

// deleteCreatedListing removes a just-created contents row after a
// post-meta failure (M1). Best-effort: the ON DELETE CASCADE chain
// (contents → service_listing_meta → items/departures/tiers) reclaims
// every partial row; a cleanup failure is logged, never surfaced, so the
// caller still sees the original write error.
func (s *Service) deleteCreatedListing(ctx context.Context, contentID pgtype.UUID) {
	if delErr := s.content.DeleteContent(ctx, contentID); delErr != nil {
		slog.Error("servicedir: failed to clean up orphaned content", "content_id", contentID, "error", delErr)
	}
}

// validatePackageItems validates the §111 items[] payload and converts it
// to insert params. Component links must point at service listings owned
// by the same org.
func (s *Service) validatePackageItems(ctx context.Context, orgID pgtype.UUID, items []PackageItemInput) ([]gen.CreateServicePackageItemParams, error) {
	if len(items) == 0 {
		return nil, nil
	}

	maxItems := int32(s.settings.GetIntOr(ctx, "service_packages.max_items", 25)) // #nosec G115 -- operator-configured bound
	if int32(len(items)) > maxItems {                                             // #nosec G115 -- slice length bounded by request-scoped data
		return nil, ErrTooManyPackageItems
	}

	params := make([]gen.CreateServicePackageItemParams, 0, len(items))

	for i, item := range items {
		if item.Title == "" {
			return nil, fmt.Errorf("items[%d]: title is required: %w", i, ErrInvalidItem)
		}

		p := gen.CreateServicePackageItemParams{
			Position: int32(i), //nolint:gosec // bounded by max_items check
			Title:    item.Title,
		}

		if item.Description != "" {
			p.Description = &item.Description
		}

		if item.ComponentContentID != "" {
			var cid pgtype.UUID
			if err := cid.Scan(item.ComponentContentID); err != nil {
				return nil, fmt.Errorf("items[%d]: invalid component_content_id: %w", i, ErrInvalidItem)
			}

			ownerOrg, ownerKind, err := s.store.GetListingOrgID(ctx, cid)
			if err != nil {
				return nil, fmt.Errorf("items[%d]: component listing not found: %w", i, ErrInvalidItem)
			}

			if !ownerOrg.Valid || ownerOrg != orgID {
				return nil, ErrItemCrossOrg
			}

			if ownerKind == ListingKindPackage {
				return nil, fmt.Errorf("items[%d]: %w", i, ErrItemIsPackage)
			}

			p.ComponentContentID = cid
		}

		included := true
		if item.Included != nil {
			included = *item.Included
		}

		p.Included = &included

		optional := false
		if item.Optional != nil {
			optional = *item.Optional
		}

		p.Optional = &optional

		params = append(params, p)
	}

	return params, nil
}

// §114 badge values — the derived status ribbon on listing payloads.
const (
	BadgePopular   = "popular"
	BadgeBestValue = "best_value"
)

// deriveBadge computes the §114 marketplace ribbon: 'popular' once the
// listing's review count clears service_marketplace.badges.min_reviews
// (default 10), else 'best_value' when it carries a live coupon and its
// rating clears service_marketplace.badges.min_rating (default 4.0).
// 'popular' takes precedence; "" means no badge. hasCoupon must already
// reflect the service_coupons.enabled gate (call sites that suppress
// has_coupon when the flag is off pass the gated value through).
func (s *Service) deriveBadge(ctx context.Context, reviewCount int32, ratingAvg float64, hasCoupon bool) string {
	if s.settings == nil {
		return ""
	}

	minReviews := s.settings.GetIntOr(ctx, "service_marketplace.badges.min_reviews", 10)
	if minReviews > 0 && int64(reviewCount) >= int64(minReviews) {
		return BadgePopular
	}

	minRating := s.settings.GetFloatOr(ctx, "service_marketplace.badges.min_rating", 4.0)
	if hasCoupon && ratingAvg >= minRating {
		return BadgeBestValue
	}

	return ""
}

// §114 faqs[]/steps[] field length caps (system_settings cap the count;
// these bound the per-entry text — same convention as the §98 label
// length checks).
const (
	maxFaqStepTitleLen = 300  // question / step title
	maxFaqStepBodyLen  = 2000 // answer / step description
)

// encodeListingFaqs validates the faqs[] write payload against
// service_marketplace.content.max_faqs and the per-entry field caps, then
// marshals to the jsonb column shape. An empty (or nil) set encodes '[]'
// — callers clearing the field on PATCH rely on that.
func (s *Service) encodeListingFaqs(ctx context.Context, faqs []ServiceFaqInput) ([]byte, error) {
	maxFaqs := 12
	if s.settings != nil {
		maxFaqs = s.settings.GetIntOr(ctx, "service_marketplace.content.max_faqs", 12)
	}

	if len(faqs) > maxFaqs {
		return nil, ErrTooManyFaqs
	}

	out := make([]ServiceFaqDTO, 0, len(faqs))

	for i, f := range faqs {
		q := strings.TrimSpace(f.Question)
		if q == "" || len(q) > maxFaqStepTitleLen {
			return nil, fmt.Errorf("faqs[%d]: question must be 1-%d characters: %w", i, maxFaqStepTitleLen, ErrInvalidFaq)
		}

		if len(f.Answer) > maxFaqStepBodyLen {
			return nil, fmt.Errorf("faqs[%d]: answer must be %d characters or fewer: %w", i, maxFaqStepBodyLen, ErrInvalidFaq)
		}

		out = append(out, ServiceFaqDTO{Question: q, Answer: f.Answer})
	}

	b, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("servicedir: marshal faqs: %w", err)
	}

	return b, nil
}

// encodeListingSteps validates the steps[] write payload against
// service_marketplace.content.max_steps and the per-entry field caps,
// then marshals to the jsonb column shape.
func (s *Service) encodeListingSteps(ctx context.Context, steps []ServiceStepInput) ([]byte, error) {
	maxSteps := 8
	if s.settings != nil {
		maxSteps = s.settings.GetIntOr(ctx, "service_marketplace.content.max_steps", 8)
	}

	if len(steps) > maxSteps {
		return nil, ErrTooManySteps
	}

	out := make([]ServiceStepDTO, 0, len(steps))

	for i, st := range steps {
		title := strings.TrimSpace(st.Title)
		if title == "" || len(title) > maxFaqStepTitleLen {
			return nil, fmt.Errorf("steps[%d]: title must be 1-%d characters: %w", i, maxFaqStepTitleLen, ErrInvalidStep)
		}

		if len(st.Description) > maxFaqStepBodyLen {
			return nil, fmt.Errorf("steps[%d]: description must be %d characters or fewer: %w", i, maxFaqStepBodyLen, ErrInvalidStep)
		}

		icon := strings.TrimSpace(st.Icon)
		if len(icon) > maxIconNameLen {
			return nil, fmt.Errorf("steps[%d]: icon must be %d characters or fewer: %w", i, maxIconNameLen, ErrInvalidStep)
		}

		out = append(out, ServiceStepDTO{Icon: icon, Title: title, Description: st.Description})
	}

	b, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("servicedir: marshal steps: %w", err)
	}

	return b, nil
}

// decodeListingFaqs / decodeListingSteps read the jsonb columns back into
// DTO slices — malformed or empty payloads produce nil (omitted from the
// response) rather than failing the read.
func decodeListingFaqs(raw []byte) []ServiceFaqDTO {
	if len(raw) == 0 {
		return nil
	}

	var out []ServiceFaqDTO
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}

	return out
}

func decodeListingSteps(raw []byte) []ServiceStepDTO {
	if len(raw) == 0 {
		return nil
	}

	var out []ServiceStepDTO
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}

	return out
}

// 000829 page-content per-entry caps (§114 2026-10-10 amendment) — count
// caps come from service_marketplace.content.max_* system_settings; these
// bound the per-entry text/icon lengths.
const (
	maxIconNameLen   = 40   // kebab-case Lucide name — whitelist-resolved client-side
	maxEntryTitleLen = 300  // selling-point / included title
	maxEntryDescLen  = 2000 // selling-point / included description
	maxFactLabelLen  = 120  // fact label
	maxFactValueLen  = 300  // fact value
	maxChecklistLen  = 300  // highlights[]/audience[] line
)

// encodeIconEntries validates a selling_points[]/included[] write payload
// against the given service_marketplace.content.max_* count cap and the
// per-entry field caps, then marshals to the jsonb column shape.
func (s *Service) encodeIconEntries(ctx context.Context, field, settingKey string, fallback int, entries []ServiceIconEntryInput, tooMany, invalid error) ([]byte, error) {
	maxEntries := fallback
	if s.settings != nil {
		maxEntries = s.settings.GetIntOr(ctx, settingKey, fallback)
	}

	if len(entries) > maxEntries {
		return nil, tooMany
	}

	out := make([]ServiceIconEntryDTO, 0, len(entries))

	for i, e := range entries {
		icon := strings.TrimSpace(e.Icon)
		if len(icon) > maxIconNameLen {
			return nil, fmt.Errorf("%s[%d]: icon must be %d characters or fewer: %w", field, i, maxIconNameLen, invalid)
		}

		title := strings.TrimSpace(e.Title)
		if title == "" || len(title) > maxEntryTitleLen {
			return nil, fmt.Errorf("%s[%d]: title must be 1-%d characters: %w", field, i, maxEntryTitleLen, invalid)
		}

		if len(e.Description) > maxEntryDescLen {
			return nil, fmt.Errorf("%s[%d]: description must be %d characters or fewer: %w", field, i, maxEntryDescLen, invalid)
		}

		out = append(out, ServiceIconEntryDTO{Icon: icon, Title: title, Description: e.Description})
	}

	b, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("servicedir: marshal %s: %w", field, err)
	}

	return b, nil
}

// encodeFacts validates the facts[] write payload against
// service_marketplace.content.max_facts and the per-entry caps.
func (s *Service) encodeFacts(ctx context.Context, facts []ServiceFactInput) ([]byte, error) {
	maxFacts := 8
	if s.settings != nil {
		maxFacts = s.settings.GetIntOr(ctx, "service_marketplace.content.max_facts", 8)
	}

	if len(facts) > maxFacts {
		return nil, ErrTooManyFacts
	}

	out := make([]ServiceFactDTO, 0, len(facts))

	for i, f := range facts {
		icon := strings.TrimSpace(f.Icon)
		if len(icon) > maxIconNameLen {
			return nil, fmt.Errorf("facts[%d]: icon must be %d characters or fewer: %w", i, maxIconNameLen, ErrInvalidFact)
		}

		label := strings.TrimSpace(f.Label)
		if label == "" || len(label) > maxFactLabelLen {
			return nil, fmt.Errorf("facts[%d]: label must be 1-%d characters: %w", i, maxFactLabelLen, ErrInvalidFact)
		}

		value := strings.TrimSpace(f.Value)
		if value == "" || len(value) > maxFactValueLen {
			return nil, fmt.Errorf("facts[%d]: value must be 1-%d characters: %w", i, maxFactValueLen, ErrInvalidFact)
		}

		out = append(out, ServiceFactDTO{Icon: icon, Label: label, Value: value})
	}

	b, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("servicedir: marshal facts: %w", err)
	}

	return b, nil
}

// encodeChecklist validates a highlights[]/audience[] string-array
// payload against the given count cap — each line must be 1-300 chars
// after trimming; blank lines are dropped rather than stored.
func (s *Service) encodeChecklist(ctx context.Context, field, settingKey string, fallback int, lines []string, tooMany, invalid error) ([]byte, error) {
	maxLines := fallback
	if s.settings != nil {
		maxLines = s.settings.GetIntOr(ctx, settingKey, fallback)
	}

	if len(lines) > maxLines {
		return nil, tooMany
	}

	out := make([]string, 0, len(lines))

	for i, l := range lines {
		line := strings.TrimSpace(l)
		if line == "" {
			continue
		}

		if len(line) > maxChecklistLen {
			return nil, fmt.Errorf("%s[%d]: line must be %d characters or fewer: %w", field, i, maxChecklistLen, invalid)
		}

		out = append(out, line)
	}

	b, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("servicedir: marshal %s: %w", field, err)
	}

	return b, nil
}

// decodeIconEntries / decodeFacts / decodeChecklist read the jsonb
// columns back into DTO slices — malformed or empty payloads produce nil
// (omitted from the response) rather than failing the read.
func decodeIconEntries(raw []byte) []ServiceIconEntryDTO {
	if len(raw) == 0 {
		return nil
	}

	var out []ServiceIconEntryDTO
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}

	return out
}

func decodeFacts(raw []byte) []ServiceFactDTO {
	if len(raw) == 0 {
		return nil
	}

	var out []ServiceFactDTO
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}

	return out
}

func decodeChecklist(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}

	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}

	return out
}

// validatePackageDepartures validates the §111 departures[] payload.
func validatePackageDepartures(deps []PackageDepartureInput) ([]gen.CreateServicePackageDepartureParams, error) {
	if len(deps) == 0 {
		return nil, nil
	}

	params := make([]gen.CreateServicePackageDepartureParams, 0, len(deps))

	// Every rejection wraps ErrInvalidDeparture so the error envelope maps
	// to 400 invalid_departure — a plain fmt.Errorf would surface as a 500.
	for i, d := range deps {
		if d.StartsOn == "" {
			return nil, fmt.Errorf("departures[%d]: starts_on is required: %w", i, ErrInvalidDeparture)
		}

		startsOn, err := parseOptionalDate(d.StartsOn)
		if err != nil || !startsOn.Valid {
			return nil, fmt.Errorf("departures[%d]: invalid starts_on (%w): %w", i, err, ErrInvalidDeparture)
		}

		endsOn, err := parseOptionalDate(d.EndsOn)
		if err != nil {
			return nil, fmt.Errorf("departures[%d]: invalid ends_on (%w): %w", i, err, ErrInvalidDeparture)
		}

		if endsOn.Valid && endsOn.Time.Before(startsOn.Time) {
			return nil, fmt.Errorf("departures[%d]: ends_on precedes starts_on: %w", i, ErrInvalidDeparture)
		}

		// status defaults to open; 'full' is accepted so a loaded row
		// round-trips unchanged (the editor displays it but doesn't offer
		// it — capacity hitting 0 flips it automatically).
		status := DepartureStatusOpen
		if d.Status == DepartureStatusCancelled || d.Status == DepartureStatusFull {
			status = d.Status
		} else if d.Status != "" && d.Status != DepartureStatusOpen {
			return nil, fmt.Errorf("departures[%d]: invalid status %q: %w", i, d.Status, ErrInvalidDeparture)
		}

		if d.Capacity != nil && *d.Capacity <= 0 {
			return nil, fmt.Errorf("departures[%d]: capacity must be positive: %w", i, ErrInvalidDeparture)
		}

		params = append(params, gen.CreateServicePackageDepartureParams{
			StartsOn: startsOn,
			EndsOn:   endsOn,
			Capacity: d.Capacity,
			Status:   &status,
		})
	}

	return params, nil
}

// parseOptionalDate parses an ISO 8601 date string into pgtype.Date;
// empty input produces an invalid (NULL) date.
func parseOptionalDate(v string) (pgtype.Date, error) {
	var d pgtype.Date
	if v == "" {
		return d, nil
	}

	t, err := time.Parse("2006-01-02", v)
	if err != nil {
		return d, err
	}

	d = pgtype.Date{Time: t, Valid: true}

	return d, nil
}

// GetBySlug returns a single published service listing by its slug.
// Anonymous-accessible.
func (s *Service) GetBySlug(ctx context.Context, slug string) (ServiceDTO, error) {
	row, err := s.store.GetBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ServiceDTO{}, pgx.ErrNoRows
		}

		return ServiceDTO{}, fmt.Errorf("servicedir: get by slug: %w", err)
	}

	// §111 review gate: an in_review/draft listing must not be reachable
	// by direct URL — the public detail route serves published rows only.
	if row.Status != content.StatusPublished {
		return ServiceDTO{}, pgx.ErrNoRows
	}

	// Packages vanish with the feature flag — list, booking, and write
	// routes all gate on service_packages.enabled; the detail route does
	// the same so a disabled feature leaves no public surface.
	if row.ListingKind == ListingKindPackage && !s.PackagesEnabled(ctx) {
		return ServiceDTO{}, pgx.ErrNoRows
	}

	// Mentorship-kind listings keep a public detail URL while
	// mentorship.enabled OR the directory flag is on — the
	// /messages/mentorship inbox links here and is mentorship-gated, not
	// directory-gated (000824). They vanish only when both flags are off.
	if row.ListingKind == ListingKindMentorship && !s.Enabled(ctx) && !s.MentorshipEnabled(ctx) {
		return ServiceDTO{}, pgx.ErrNoRows
	}

	dto := rowToDTO(row)

	if row.ListingKind == ListingKindPackage {
		s.attachPackageDataCached(ctx, row.ID, row.MetaID, &dto)
	} else {
		// Service + mentorship kinds carry tiers[] too (§114 2026-10-10
		// amendment) — the §111 package cache is package-only, so these
		// attach straight from the store.
		s.attachTiers(ctx, row.MetaID, &dto)
	}

	// Attached coupons ride the public detail payload when the coupons
	// flag is on (active-window rows only — the same set a redemption
	// could consume). Best-effort like the reviews sidecar: a failure
	// degrades to no coupons rather than failing the detail read.
	if s.CouponsEnabled(ctx) {
		if coupons, err := s.ListingCouponsDTO(ctx, row.MetaID, true); err != nil {
			slog.Warn("servicedir: attach coupons failed", "content_id", row.ID, "error", err)
		} else {
			dto.Coupons = coupons
		}
	}

	// §114: stamp the derived ribbon on the detail payload too — the
	// detail row carries no has_coupon column, so the attached (flag-gated)
	// coupons set stands in for it.
	dto.Badge = s.deriveBadge(ctx, dto.ReviewCount, dto.RatingAvg, dto.HasCoupon || len(dto.Coupons) > 0)

	// §102 analytics: mentor_view — the mentorship listing page IS the
	// mentor profile page post-000824, so the event fires here (the compat
	// /mentors/:username handler also emits it for API consumers).
	if row.ListingKind == ListingKindMentorship {
		s.trackEvent(ctx, row.AuthorID, "mentor_view", "user", row.AuthorID,
			map[string]any{"mentor_username": row.AuthorName})
	}

	return dto, nil
}

// GetListingByContentID fetches the raw listing row by public content id —
// handlers that must branch on listing_kind before the feature gate
// (booking create: mentorship vs package) read it here.
func (s *Service) GetListingByContentID(ctx context.Context, contentID pgtype.UUID) (ServiceRow, error) {
	return s.store.GetByContentID(ctx, contentID)
}

// EnsurePublishedListing applies the same public-visibility gate GetBySlug
// enforces — published status, non-deleted, and the packages flag for
// listing_kind='package' — for the id-keyed public subroutes
// (GET /services/:id/reviews). Returns pgx.ErrNoRows when the listing is
// not publicly visible.
func (s *Service) EnsurePublishedListing(ctx context.Context, contentID pgtype.UUID) error {
	row, err := s.store.GetByContentID(ctx, contentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("servicedir: get by content id: %w", err)
	}

	if row.Status != content.StatusPublished {
		return pgx.ErrNoRows
	}

	if row.ListingKind == ListingKindPackage && !s.PackagesEnabled(ctx) {
		return pgx.ErrNoRows
	}

	// Same OR-gate as GetBySlug — mentorship-kind rows stay publicly
	// visible while mentorship.enabled or the directory flag is on.
	if row.ListingKind == ListingKindMentorship && !s.Enabled(ctx) && !s.MentorshipEnabled(ctx) {
		return pgx.ErrNoRows
	}

	return nil
}

// GetBySlugEditor returns a listing by slug without the published-status
// gate — the /services/:slug?raw=1 editor view. Same permission shape as
// EditOwn / ListPackageDeparturesForEdit: author, owning-org member, or
// service.edit_any. Non-published listings have no public URL, so this is
// the only way an owner can reload an in_review/draft listing.
func (s *Service) GetBySlugEditor(ctx context.Context, slug string, userID pgtype.UUID, isEditAny bool) (ServiceDTO, error) {
	row, err := s.store.GetBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ServiceDTO{}, pgx.ErrNoRows
		}

		return ServiceDTO{}, fmt.Errorf("servicedir: get by slug: %w", err)
	}

	meta, err := s.store.GetMeta(ctx, row.ID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ServiceDTO{}, pgx.ErrNoRows
		}

		return ServiceDTO{}, fmt.Errorf("servicedir: raw get: get meta: %w", err)
	}

	if !isEditAny && row.AuthorID != userID {
		if !meta.OrgID.Valid {
			return ServiceDTO{}, ErrNotOwner
		}

		isMember, err := s.store.IsOrgMember(ctx, meta.OrgID, userID)
		if err != nil {
			return ServiceDTO{}, fmt.Errorf("servicedir: raw get: check org membership: %w", err)
		}

		if !isMember {
			return ServiceDTO{}, ErrNotOwner
		}
	}

	// Package listings stay gated on the feature flag even in the editor —
	// a disabled feature leaves no surface, public or owner-scoped.
	if row.ListingKind == ListingKindPackage && !s.PackagesEnabled(ctx) {
		return ServiceDTO{}, ErrPackagesDisabled
	}

	// Same OR-gate as GetBySlug — mentorship-kind editor views stay
	// reachable while mentorship.enabled or the directory flag is on.
	if row.ListingKind == ListingKindMentorship && !s.Enabled(ctx) && !s.MentorshipEnabled(ctx) {
		return ServiceDTO{}, ErrMentorshipDisabled
	}

	dto := rowToDTO(row)

	if row.ListingKind == ListingKindPackage {
		// Uncached — editor reads shouldn't hit the public detail cache.
		if err := s.attachPackageData(ctx, row.MetaID, &dto); err != nil {
			slog.Warn("servicedir: attach package data failed", "content_id", row.ID, "error", err)
		}
	} else {
		s.attachTiers(ctx, row.MetaID, &dto)
	}

	// §114: same coupon + badge surface as the public detail so the editor
	// sees the ribbon its listing earned. Best-effort like GetBySlug.
	if s.CouponsEnabled(ctx) {
		if coupons, err := s.ListingCouponsDTO(ctx, row.MetaID, true); err == nil {
			dto.Coupons = coupons
		}
	}

	dto.Badge = s.deriveBadge(ctx, dto.ReviewCount, dto.RatingAvg, dto.HasCoupon || len(dto.Coupons) > 0)

	return dto, nil
}

// ListDeparturesForEditor returns ALL departures (open, past, full,
// cancelled) for a package listing — §111 GET /services/:id/departures.
// Gated to the author, an owning-org member, or service.edit_any;
// non-editors get ErrNotOwner so unpublished departures never leak.
func (s *Service) ListDeparturesForEditor(ctx context.Context, contentID, userID pgtype.UUID, isEditAny bool) ([]PackageDepartureDTO, error) {
	if !s.PackagesEnabled(ctx) {
		return nil, ErrPackagesDisabled
	}

	row, err := s.store.GetByContentID(ctx, contentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, pgx.ErrNoRows
		}

		return nil, fmt.Errorf("servicedir: list departures: get listing: %w", err)
	}

	if row.ListingKind != ListingKindPackage {
		return nil, ErrNotPackage
	}

	meta, err := s.store.GetMeta(ctx, row.ID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, pgx.ErrNoRows
		}

		return nil, fmt.Errorf("servicedir: list departures: get meta: %w", err)
	}

	if !isEditAny && row.AuthorID != userID {
		if !meta.OrgID.Valid {
			return nil, ErrNotOwner
		}

		isMember, err := s.store.IsOrgMember(ctx, meta.OrgID, userID)
		if err != nil {
			return nil, fmt.Errorf("servicedir: list departures: check org membership: %w", err)
		}

		if !isMember {
			return nil, ErrNotOwner
		}
	}

	deps, err := s.store.ListPackageDepartures(ctx, meta.ID)
	if err != nil {
		return nil, err
	}

	out := make([]PackageDepartureDTO, 0, len(deps))
	for _, d := range deps {
		out = append(out, departureToDTO(d))
	}

	return out, nil
}

// ListOrgPackages returns an org's package listings — §111 GET
// /org/:org_id/packages. Public callers see published rows only; org
// members additionally see drafts/in_review and every other status.
func (s *Service) ListOrgPackages(ctx context.Context, orgID, viewerID pgtype.UUID, page, limit int32) ([]ServiceDTO, int64, error) {
	if !s.PackagesEnabled(ctx) {
		return nil, 0, ErrPackagesDisabled
	}

	status := "published"

	if viewerID.Valid {
		isMember, err := s.store.IsOrgMember(ctx, orgID, viewerID)
		if err != nil {
			return nil, 0, fmt.Errorf("servicedir: org packages: membership check: %w", err)
		}

		if isMember {
			status = ""
		}
	}

	if limit <= 0 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	rows, err := s.store.ListByOrg(ctx, orgID, status, ListingKindPackage, limit, (page-1)*limit)
	if err != nil {
		return nil, 0, err
	}

	total, err := s.store.CountByOrg(ctx, orgID, status, ListingKindPackage)
	if err != nil {
		return nil, 0, err
	}

	out := make([]ServiceDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, rowToDTO(r))
	}

	return out, total, nil
}

// packageDetailCache is the cached slice of a package detail response —
// items, open departures, active pricing tiers, and the quoted platform
// fee (jc:svc_package:*, 15min per conventions/valkey-keys-catalog.md).
type packageDetailCache struct {
	Items           []PackageItemDTO      `json:"items"`
	Departures      []PackageDepartureDTO `json:"departures"`
	Tiers           []PackageTierDTO      `json:"tiers,omitempty"`
	PlatformFee     *int64                `json:"platform_fee,omitempty"`
	AgentBalanceDue *int64                `json:"agent_balance_due,omitempty"`
}

// attachPackageDataCached serves the §111 package detail fields through
// the Valkey cache when available; a miss falls back to
// attachPackageData and populates the key. Cache failures degrade to a
// direct DB read — the cache is an optimization, not a gate.
func (s *Service) attachPackageDataCached(ctx context.Context, contentID, metaID pgtype.UUID, dto *ServiceDTO) {
	if s.vk != nil {
		cacheKey := "jc:svc_package:" + contentID.String()
		if raw, err := s.vk.Get(ctx, cacheKey).Bytes(); err == nil {
			var cached packageDetailCache
			if json.Unmarshal(raw, &cached) == nil {
				dto.Items = cached.Items
				dto.Departures = cached.Departures
				dto.PlatformFee = cached.PlatformFee
				dto.AgentBalanceDue = cached.AgentBalanceDue

				// Tiers ride the cache but stay suppressed while the flag
				// is off (a flag flip can lag behind cached content).
				if s.TiersEnabled(ctx) {
					dto.Tiers = cached.Tiers
				}

				return
			}
		}
	}

	if err := s.attachPackageData(ctx, metaID, dto); err != nil {
		slog.Warn("servicedir: attach package data failed", "content_id", contentID, "error", err)
		return
	}

	if s.vk == nil {
		return
	}

	payload, err := json.Marshal(packageDetailCache{
		Items:           dto.Items,
		Departures:      dto.Departures,
		Tiers:           dto.Tiers,
		PlatformFee:     dto.PlatformFee,
		AgentBalanceDue: dto.AgentBalanceDue,
	})
	if err != nil {
		return
	}

	cctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := s.vk.Set(cctx, "jc:svc_package:"+contentID.String(), payload, 15*time.Minute).Err(); err != nil {
		slog.Warn("servicedir: package cache set failed", "content_id", contentID, "error", err)
	}
}

// attachPackageData fills the §111 detail fields — ordered items, open
// departures, and the platform-fee quote for paid packages.
func (s *Service) attachPackageData(ctx context.Context, metaID pgtype.UUID, dto *ServiceDTO) error {
	items, err := s.store.ListPackageItems(ctx, metaID)
	if err != nil {
		return err
	}

	dto.Items = make([]PackageItemDTO, 0, len(items))

	for _, it := range items {
		item := PackageItemDTO{
			ID:       it.ID.String(),
			Position: it.Position,
			Title:    it.Title,
		}
		if it.Description != nil {
			item.Description = *it.Description
		}

		if it.ComponentContentID.Valid {
			item.ComponentContentID = it.ComponentContentID.String()
		}

		item.Included = it.Included
		item.Optional = it.Optional

		dto.Items = append(dto.Items, item)
	}

	deps, err := s.store.ListOpenPackageDepartures(ctx, metaID)
	if err != nil {
		return err
	}

	dto.Departures = make([]PackageDepartureDTO, 0, len(deps))
	for _, d := range deps {
		dto.Departures = append(dto.Departures, departureToDTO(d))
	}

	// Active pricing tiers ride the package detail (marketplace spec §2.4)
	// — gated on service_packages.tiers_enabled; flag off → field omitted.
	if s.TiersEnabled(ctx) {
		tiers, err := s.listPackageTiers(ctx, metaID)
		if err != nil {
			return err
		}

		dto.Tiers = tiers
	}

	// Quote the platform fee for paid packages so the checkout copy can
	// show "Reserve — {fee} platform fee" before the user commits (§111).
	if dto.PurchaseMode == PurchaseModePaid && dto.PriceAmount != nil && *dto.PriceAmount > 0 {
		fee := s.computeFee(ctx, *dto.PriceAmount)
		balance := *dto.PriceAmount - fee
		dto.PlatformFee = &fee
		dto.AgentBalanceDue = &balance
	}

	return nil
}

// attachTiers fills dto.Tiers for the non-package listing kinds —
// service + mentorship carry the same tiered pricing cards (§114
// 2026-10-10 amendment) but have no §111 package cache to ride, so they
// read the active set straight from the store. Flag off or a store
// failure leaves the field unset rather than failing the detail read.
func (s *Service) attachTiers(ctx context.Context, metaID pgtype.UUID, dto *ServiceDTO) {
	if !s.TiersEnabled(ctx) {
		return
	}

	tiers, err := s.listPackageTiers(ctx, metaID)
	if err != nil {
		slog.Warn("servicedir: attach tiers failed", "meta_id", metaID, "error", err)
		return
	}

	dto.Tiers = tiers
}

// departureToDTO maps one departure row to the API shape — used by both
// the public detail (open rows only) and the editor list (all rows).
func departureToDTO(d gen.ServicePackageDeparture) PackageDepartureDTO {
	dep := PackageDepartureDTO{
		ID:          d.ID.String(),
		Capacity:    d.Capacity,
		BookedCount: d.BookedCount,
		Status:      d.Status,
	}
	if d.StartsOn.Valid {
		dep.StartsOn = d.StartsOn.Time.Format("2006-01-02")
	}

	if d.EndsOn.Valid {
		dep.EndsOn = d.EndsOn.Time.Format("2006-01-02")
	}

	return dep
}

// List returns a paginated, filtered list of published service listings.
// destSpaceID, citySpaceID, serviceCategory, originCommunity are optional
// geo-aware filters (§98: ?dest=&city=&category=&origin=&verified=&sort=).
func (s *Service) List(ctx context.Context, destSpaceID, citySpaceID pgtype.UUID, serviceCategory, originCommunity string, isVerified *bool, listingKind string, priceMax *int64, dateFrom pgtype.Date, q, sort string, viewerID pgtype.UUID, areas []string, includeUnavailable bool, page, limit int32) ([]ServiceDTO, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := (page - 1) * limit

	// 000824 kind gate: kind=mentorship needs mentorship.enabled — a
	// request for a dark-launched kind is a 404. The 'package' kind
	// was removed from the feature: kind=package is always a 404 and
	// package rows never surface in the unfiltered directory, even
	// with service_packages.enabled on (legacy rows only).
	mentorshipOn := s.MentorshipEnabled(ctx)

	if listingKind == ListingKindPackage {
		return nil, 0, ErrPackagesDisabled
	}

	if listingKind == ListingKindMentorship && !mentorshipOn {
		return nil, 0, ErrMentorshipDisabled
	}

	// The unfiltered pin keeps the removed package kind and the
	// dark-launched mentorship kind out of the directory: with
	// mentorship off the list collapses to kind=service (the
	// pre-000824 behaviour); with it on, package rows are excluded
	// and service + mentorship surface together.
	var excludeKind string
	if listingKind == "" {
		excludeKind = ListingKindPackage

		if !mentorshipOn {
			listingKind = ListingKindService
		}
	}

	// §102 Geo Awareness: on the mentorship kind, when the caller is
	// authenticated and passed no explicit ?dest=, inject their profile's
	// japa-stage destination as the default filter — no UI action needed.
	if listingKind == ListingKindMentorship && !destSpaceID.Valid && viewerID.Valid {
		if row, err := s.store.read.GetMenteeDestinationSpaceID(ctx, viewerID); err == nil && row.DestinationSpaceID.Valid {
			destSpaceID = row.DestinationSpaceID
		}
	}

	// §102 sort=match needs the caller's embedding for the 40% bio-cosine
	// term; absent → the query's keyword-only fallback (weight 1.0).
	var menteeEmbedding *pgvector.Vector
	if listingKind == ListingKindMentorship && sort == "match" && viewerID.Valid {
		if row, err := s.store.read.GetUserEmbedding(ctx, viewerID); err == nil {
			menteeEmbedding = row.MentorEmbedding
		}
	}

	rows, total, err := s.store.ListServices(ctx, ListServicesFilter{
		DestSpaceID:        destSpaceID,
		CitySpaceID:        citySpaceID,
		ServiceCategory:    serviceCategory,
		OriginCommunity:    originCommunity,
		IsVerified:         isVerified,
		ListingKind:        listingKind,
		ExcludeKind:        excludeKind,
		PriceMax:           priceMax,
		DateFrom:           dateFrom,
		Q:                  q,
		Sort:               sort,
		Areas:              areas,
		IncludeUnavailable: includeUnavailable,
		MenteeEmbedding:    menteeEmbedding,
		Status:             content.StatusPublished,
		Limit:              limit,
		Offset:             offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("servicedir: list: %w", err)
	}

	couponsOn := s.CouponsEnabled(ctx)
	tiersOn := s.TiersEnabled(ctx)

	dtos := make([]ServiceDTO, 0, len(rows))

	for _, r := range rows {
		dto := rowToDTO(r)
		if couponsOn {
			dto.HasCoupon = r.HasCoupon
		}
		// min_price COALESCEs the lowest active tier over price_amount —
		// with the tiers flag off a stale tier row would leak a hidden
		// price surface, so fall back to the meta price instead.
		if tiersOn {
			dto.MinPrice = r.MinPrice
		} else {
			dto.MinPrice = r.PriceAmount
		}

		// §114 derived ribbon — has_coupon is already flag-gated above.
		dto.Badge = s.deriveBadge(ctx, dto.ReviewCount, dto.RatingAvg, dto.HasCoupon)

		dtos = append(dtos, dto)
	}

	return dtos, total, nil
}

// EditOwn updates the author's own service listing, or a listing owned by
// the user's organization (§98: service.edit_own = "listing owner org").
// An admin with service.edit_any (checked at route level via
// RequireAnyPermission) bypasses the ownership check (BUG-008, BUG-009).
// Only the provided (non-nil) fields are updated — the meta row is merged
// over the stored row so omitted fields retain their values.
//
// §111: listing_kind is immutable post-create (a service can't be
// retrofitted into a package — component integrity). Package pricing,
// purchase_mode, capacity, availability, items[] and departures[] are
// writable on package listings by service.package.create holders.
func (s *Service) EditOwn(ctx context.Context, contentID, userID pgtype.UUID, input EditServiceInput, isEditAny, canCreatePackage bool) (ServiceDTO, error) {
	// Ownership/shape check shared with the other listing-scoped writes
	// (loadListingForEdit): author, owning-org member, or service.edit_any
	// (BUG-008, BUG-009).
	existing, meta, err := s.loadListingForEdit(ctx, contentID, userID, isEditAny)
	if err != nil {
		return ServiceDTO{}, err
	}

	// 000824: a mentorship-kind row is the mentor's shadow listing — its
	// title/body/category mirror the mentor profile and must stay in sync
	// with it, so the shared listing editor refuses them for everyone
	// (author and service.edit_any alike). The mentor edits through
	// PATCH /me/mentor-profile, which refreshes the shadow via
	// EnsureMentorShadowListing; moderation runs through the contents
	// status paths, not the listing editor.
	if meta.ListingKind == ListingKindMentorship {
		return ServiceDTO{}, ErrMentorshipListingManaged
	}

	isPackage := meta.ListingKind == ListingKindPackage

	// §111 package gates run BEFORE any write — the package.create check
	// must precede the content update or a caller without the permission
	// could still change a package's title/body.
	if isPackage {
		if !s.PackagesEnabled(ctx) {
			return ServiceDTO{}, ErrPackagesDisabled
		}

		if !isEditAny && !canCreatePackage {
			return ServiceDTO{}, ErrNotOwner
		}
	}

	// Merge the patch over the stored meta row — pure input validation,
	// no writes yet.
	params := gen.UpdateServiceListingMetaParams{
		ContentID:          contentID,
		OrgID:              meta.OrgID,
		ServiceCategory:    &meta.ServiceCategory,
		DestinationSpaceID: meta.DestinationSpaceID,
		CitySpaceID:        meta.CitySpaceID,
		OriginCommunities:  meta.OriginCommunities,
		IsRemote:           &meta.IsRemote,
		WebsiteUrl:         meta.WebsiteUrl,
		BookingUrl:         meta.BookingUrl,
		PriceRange:         meta.PriceRange,
		ListingKind:        &meta.ListingKind,
		PriceAmount:        meta.PriceAmount,
		PriceCurrency:      meta.PriceCurrency,
		PricePer:           meta.PricePer,
		PurchaseMode:       &meta.PurchaseMode,
		Capacity:           meta.Capacity,
		AvailableFrom:      meta.AvailableFrom,
		AvailableUntil:     meta.AvailableUntil,
		Faqs:               meta.Faqs,
		Steps:              meta.Steps,
		SellingPoints:      meta.SellingPoints,
		Facts:              meta.Facts,
		Highlights:         meta.Highlights,
		Audience:           meta.Audience,
		Included:           meta.Included,
	}

	if input.OrgID != nil && *input.OrgID != "" {
		// §111: a package's org_id is the merchant of record — open
		// bookings, the org inbox, and fee settlement all key on it, so
		// the selling org cannot change post-create. (Service listings
		// keep the §98 re-attribution behaviour.)
		if isPackage && *input.OrgID != meta.OrgID.String() {
			return ServiceDTO{}, ErrPackageOrgImmutable
		}

		if err := params.OrgID.Scan(*input.OrgID); err != nil {
			return ServiceDTO{}, fmt.Errorf("servicedir: edit: invalid org_id: %w", err)
		}

		// §98 re-attribution keeps the §98 behaviour but must not let an
		// editor park the listing under an org they do not belong to — the
		// claim flow exists precisely to gate ownership, so target-org
		// membership is required whenever the org actually changes.
		if !isPackage && params.OrgID != meta.OrgID {
			isMember, err := s.store.IsOrgMember(ctx, params.OrgID, userID)
			if err != nil {
				return ServiceDTO{}, fmt.Errorf("servicedir: edit: check org membership: %w", err)
			}

			if !isMember {
				return ServiceDTO{}, ErrNotOrgMember
			}
		}
	}

	if input.DestinationSpaceID != nil && *input.DestinationSpaceID != "" {
		if err := params.DestinationSpaceID.Scan(*input.DestinationSpaceID); err != nil {
			return ServiceDTO{}, fmt.Errorf("servicedir: edit: invalid destination_space_id: %w", err)
		}
	}

	if input.CitySpaceID != nil {
		// Present-but-empty clears the city (the column is nullable); only a
		// non-empty value is validated as a UUID.
		if *input.CitySpaceID == "" {
			params.CitySpaceID = pgtype.UUID{}
		} else if err := params.CitySpaceID.Scan(*input.CitySpaceID); err != nil {
			return ServiceDTO{}, fmt.Errorf("servicedir: edit: invalid city_space_id: %w", err)
		}
	}

	if input.ServiceCategory != nil {
		// BUG-013: validate category on edit when supplied — a nil pointer
		// keeps the stored value; a present-but-empty string is rejected
		// (no matching slug) because the column is NOT NULL.
		if _, ok := s.categorySet(ctx)[*input.ServiceCategory]; !ok {
			return ServiceDTO{}, ErrInvalidCategory
		}

		params.ServiceCategory = input.ServiceCategory
	}

	if input.OriginCommunities != nil {
		oc, err := normalizeOriginCommunities(input.OriginCommunities)
		if err != nil {
			return ServiceDTO{}, fmt.Errorf("servicedir: edit: invalid origin_communities: %w", err)
		}

		params.OriginCommunities = oc
	}

	if input.IsRemote != nil {
		params.IsRemote = input.IsRemote
	}

	if input.WebsiteURL != nil {
		if *input.WebsiteURL != "" && !httpx.IsAbsoluteHTTPURL(*input.WebsiteURL) {
			return ServiceDTO{}, fmt.Errorf("%w: website_url", ErrInvalidURL)
		}
		params.WebsiteUrl = nilIfEmpty(input.WebsiteURL)
	}

	if input.BookingURL != nil {
		if *input.BookingURL != "" && !httpx.IsAbsoluteHTTPURL(*input.BookingURL) {
			return ServiceDTO{}, fmt.Errorf("%w: booking_url", ErrInvalidURL)
		}
		params.BookingUrl = nilIfEmpty(input.BookingURL)
	}

	if input.PriceRange != nil {
		params.PriceRange = nilIfEmpty(input.PriceRange)
	}

	// §111: listing_kind is immutable post-create.
	if input.ListingKind != nil && *input.ListingKind != meta.ListingKind {
		return ServiceDTO{}, ErrInvalidListingKind
	}

	// §114 2026-10-10 amendment: purchase-mode + flat price fields apply to
	// every listing kind — service and mentorship detail pages render the
	// same pricing surface as packages. 'paid' stays package-bound (§111):
	// non-package kinds may only take inquiry/external modes.
	if input.PurchaseMode != nil {
		switch {
		case *input.PurchaseMode == PurchaseModeFull && !s.EscrowServicesEnabled(ctx):
			return ServiceDTO{}, ErrPurchaseModeUnavailable
		case !IsValidPurchaseMode(*input.PurchaseMode):
			return ServiceDTO{}, ErrInvalidPurchaseMode
		case !isPackage && *input.PurchaseMode != PurchaseModeInquiry && *input.PurchaseMode != PurchaseModeExternal && *input.PurchaseMode != PurchaseModeFull:
			return ServiceDTO{}, ErrPurchaseModeUnavailable
		case *input.PurchaseMode == PurchaseModeFull && !meta.OrgID.Valid:
			return ServiceDTO{}, ErrOrgRequired
		default:
			params.PurchaseMode = input.PurchaseMode
		}
		if *input.PurchaseMode == PurchaseModeFull && s.settings.GetBoolOr(ctx, "service_packages.require_verified_org", true) {
			v, err := s.store.GetOrgVerification(ctx, meta.OrgID)
			if err != nil {
				return ServiceDTO{}, fmt.Errorf("servicedir: org verification check: %w", err)
			}
			vtype := ""
			if v.VerificationType != nil {
				vtype = *v.VerificationType
			}
			if !v.Verified || (vtype != "business" && vtype != "professional_body") {
				return ServiceDTO{}, ErrOrgNotVerified
			}
		}
	}

	// §111 clear convention: price_amount/capacity take 0 to clear (both
	// are positive-only fields, so 0 is unambiguous); '' clears
	// price_currency via nilIfEmpty and the date fields via
	// parseOptionalDate. Absent fields keep the stored value (JSON null
	// is indistinguishable from absent on pointer fields).
	if input.PriceAmount != nil {
		if *input.PriceAmount < 0 {
			return ServiceDTO{}, errors.New("servicedir: edit: price_amount must be positive")
		}

		if *input.PriceAmount == 0 {
			params.PriceAmount = nil
		} else {
			params.PriceAmount = input.PriceAmount
		}
	}

	if input.PriceCurrency != nil {
		params.PriceCurrency = nilIfEmpty(input.PriceCurrency)
	}

	if input.PricePer != nil {
		if !IsValidPricePer(*input.PricePer) {
			return ServiceDTO{}, ErrInvalidPricePer
		}

		params.PricePer = input.PricePer
	}

	if isPackage {
		if input.Capacity != nil {
			if *input.Capacity < 0 {
				return ServiceDTO{}, errors.New("servicedir: edit: capacity must be positive")
			}

			if *input.Capacity == 0 {
				params.Capacity = nil
			} else {
				params.Capacity = input.Capacity
			}
		}

		if input.AvailableFrom != nil {
			af, err := parseOptionalDate(*input.AvailableFrom)
			if err != nil {
				return ServiceDTO{}, fmt.Errorf("invalid available_from: %w", err)
			}

			params.AvailableFrom = af
		}

		if input.AvailableUntil != nil {
			au, err := parseOptionalDate(*input.AvailableUntil)
			if err != nil {
				return ServiceDTO{}, fmt.Errorf("invalid available_until: %w", err)
			}

			params.AvailableUntil = au
		}

		if *params.PurchaseMode == PurchaseModePaid {
			if params.PriceAmount == nil || *params.PriceAmount <= 0 ||
				params.PriceCurrency == nil || *params.PriceCurrency == "" {
				return ServiceDTO{}, ErrMissingPackagePrice
			}

			if !s.settings.GetBoolOr(ctx, "service_packages.fee_enabled", true) {
				return ServiceDTO{}, ErrPurchaseModeUnavailable
			}
		}
	}

	// §114 faqs[]/steps[] — replace-on-save like items[]: nil keeps the
	// stored set (carried into params above), [] clears it. Not
	// package-gated — plain service listings carry these too.
	if input.Faqs != nil {
		params.Faqs, err = s.encodeListingFaqs(ctx, *input.Faqs)
		if err != nil {
			return ServiceDTO{}, err
		}
	}

	if input.Steps != nil {
		params.Steps, err = s.encodeListingSteps(ctx, *input.Steps)
		if err != nil {
			return ServiceDTO{}, err
		}
	}

	// 000829 page content — same replace-on-save contract.
	if input.SellingPoints != nil {
		params.SellingPoints, err = s.encodeIconEntries(ctx, "selling_points",
			"service_marketplace.content.max_selling_points", 6, *input.SellingPoints,
			ErrTooManySellingPoints, ErrInvalidSellingPoint)
		if err != nil {
			return ServiceDTO{}, err
		}
	}

	if input.Facts != nil {
		params.Facts, err = s.encodeFacts(ctx, *input.Facts)
		if err != nil {
			return ServiceDTO{}, err
		}
	}

	if input.Highlights != nil {
		params.Highlights, err = s.encodeChecklist(ctx, "highlights",
			"service_marketplace.content.max_highlights", 12, *input.Highlights,
			ErrTooManyHighlights, ErrInvalidHighlight)
		if err != nil {
			return ServiceDTO{}, err
		}
	}

	if input.Audience != nil {
		params.Audience, err = s.encodeChecklist(ctx, "audience",
			"service_marketplace.content.max_audience", 12, *input.Audience,
			ErrTooManyAudience, ErrInvalidAudience)
		if err != nil {
			return ServiceDTO{}, err
		}
	}

	if input.Included != nil {
		params.Included, err = s.encodeIconEntries(ctx, "included",
			"service_marketplace.content.max_included", 12, *input.Included,
			ErrTooManyIncluded, ErrInvalidIncluded)
		if err != nil {
			return ServiceDTO{}, err
		}
	}

	// Validate the replace-on-save collections before any write so a
	// rejected edit doesn't leave a half-updated listing (title committed,
	// items rejected, status bounced back into review).
	var itemParams []gen.CreateServicePackageItemParams
	if isPackage && input.Items != nil {
		itemParams, err = s.validatePackageItems(ctx, params.OrgID, *input.Items)
		if err != nil {
			return ServiceDTO{}, err
		}
	}

	// tiers[] mirrors items[] replace-on-save semantics, gated on
	// service_packages.tiers_enabled — flag off → field silently ignored.
	// Applies to every listing kind (§114 2026-10-10 amendment).
	var tierParams []gen.CreateServicePackageTierParams
	if input.Tiers != nil && s.TiersEnabled(ctx) {
		tierParams, err = s.validatePackageTiers(ctx, *input.Tiers)
		if err != nil {
			return ServiceDTO{}, err
		}
	}

	var depInserts []gen.CreateServicePackageDepartureParams

	var depUpdates []gen.UpdateServicePackageDepartureParams

	var keepIDs []pgtype.UUID

	if isPackage && input.Departures != nil {
		depParams, err := validatePackageDepartures(*input.Departures)
		if err != nil {
			return ServiceDTO{}, err
		}

		// §111 id-aware replace: departures carrying an existing row id
		// update in place — delete+reinsert would break the booking
		// departure_id association (and re-sending a booked row would
		// duplicate it). Ids must belong to this package, and capacity
		// can't shrink below seats already booked.
		var existingDeps []gen.ServicePackageDeparture

		hasIDs := false

		for i := range *input.Departures {
			if (*input.Departures)[i].ID != "" {
				hasIDs = true
				break
			}
		}

		if hasIDs {
			existingDeps, err = s.store.ListPackageDepartures(ctx, meta.ID)
			if err != nil {
				return ServiceDTO{}, fmt.Errorf("servicedir: edit: list package departures: %w", err)
			}
		}

		byID := make(map[pgtype.UUID]gen.ServicePackageDeparture, len(existingDeps))
		for _, e := range existingDeps {
			byID[e.ID] = e
		}

		seenUpdate := make(map[pgtype.UUID]bool)

		for i, d := range *input.Departures {
			if d.ID == "" {
				depInserts = append(depInserts, depParams[i])
				continue
			}

			var depID pgtype.UUID
			if err := depID.Scan(d.ID); err != nil {
				return ServiceDTO{}, ErrInvalidDeparture
			}

			ex, ok := byID[depID]
			if !ok || seenUpdate[depID] {
				return ServiceDTO{}, ErrInvalidDeparture
			}

			seenUpdate[depID] = true

			if depParams[i].Capacity != nil && *depParams[i].Capacity < ex.BookedCount {
				return ServiceDTO{}, fmt.Errorf("departures[%d]: capacity below booked seats (%d): %w", i, ex.BookedCount, ErrInvalidDeparture)
			}

			depUpdates = append(depUpdates, gen.UpdateServicePackageDepartureParams{
				ID:            depID,
				PackageMetaID: meta.ID,
				StartsOn:      depParams[i].StartsOn,
				EndsOn:        depParams[i].EndsOn,
				Capacity:      depParams[i].Capacity,
				Status:        depParams[i].Status,
			})

			keepIDs = append(keepIDs, depID)
		}

		// §111: departures that already have bookings are preserved —
		// the keep set also covers rows absent from the payload.
		bookedIDs, err := s.store.DeparturesWithBookings(ctx, meta.ID)
		if err != nil {
			return ServiceDTO{}, fmt.Errorf("servicedir: edit: list booked departures: %w", err)
		}

		keepIDs = append(keepIDs, bookedIDs...)
	}

	// All input validated — start writing. Title/body/featured image go
	// through the §14 content service. UpdateContent preserves fields the
	// input leaves unset; featured image clears go through ClearFeaturedImageID
	// because an invalid UUID now means "keep the stored image".
	updateInput := content.UpdateContentInput{
		Title:           existing.Title,
		Body:            existing.Body,
		FeaturedImageID: existing.FeaturedImageID,
	}
	if input.Title != nil {
		updateInput.Title = *input.Title
	}

	if input.Body != nil {
		updateInput.Body = *input.Body
	}

	// featured_media_id patch: nil keeps the stored row, "" clears the
	// image, a UUID string replaces it. Media existence/ownership is not
	// validated (no FK on contents.featured_image_id).
	if input.FeaturedImageID != nil {
		if *input.FeaturedImageID == "" {
			updateInput.FeaturedImageID = pgtype.UUID{}
			updateInput.ClearFeaturedImageID = true
		} else if err := updateInput.FeaturedImageID.Scan(*input.FeaturedImageID); err != nil {
			return ServiceDTO{}, ErrInvalidFeaturedMedia
		}
	}

	// §111: commercial edits (price_amount, items, purchase_mode, tiers) on
	// a published package re-enter the review queue — same gate as create.
	// A tiers[] change counts only when the tiers flag is on; with it off
	// the field is ignored and must not bounce the listing into review.
	if isPackage && existing.Status == content.StatusPublished &&
		s.settings.GetBoolOr(ctx, "service_packages.review_before_publish", true) &&
		(input.PriceAmount != nil || input.PurchaseMode != nil || input.Items != nil ||
			(input.Tiers != nil && s.TiersEnabled(ctx))) {
		updateInput.Status = content.StatusInReview
	}

	// Skip the contents write when nothing it carries changed — a
	// departures-only or meta-only save must not hit the §14 edit-window
	// guard, or package editors would be locked out of schedule updates
	// once the window expires. The edit form always echoes title/body, so
	// compare values, not field presence.
	contentChanged := updateInput.Status != "" ||
		updateInput.Title != existing.Title ||
		updateInput.Body != existing.Body ||
		updateInput.FeaturedImageID != existing.FeaturedImageID
	if contentChanged {
		// The §49 edit window guards post-publication bait-and-switch —
		// non-published listings (in_review/draft) aren't public yet, so
		// the author must stay able to fix them during review. Bypass the
		// window for anything that isn't published.
		bypassEditWindow := existing.Status != content.StatusPublished
		if _, err := s.content.UpdateContent(ctx, contentID, userID, updateInput, bypassEditWindow); err != nil {
			return ServiceDTO{}, fmt.Errorf("servicedir: edit: update content: %w", err)
		}
	}

	if _, err := s.store.UpdateMeta(ctx, params); err != nil {
		return ServiceDTO{}, fmt.Errorf("servicedir: edit: update service_listing_meta: %w", err)
	}

	if isPackage && input.Items != nil {
		if err := s.store.ReplacePackageItems(ctx, meta.ID, itemParams); err != nil {
			return ServiceDTO{}, fmt.Errorf("servicedir: edit: replace package items: %w", err)
		}
	}

	if isPackage && input.Departures != nil {
		for _, u := range depUpdates {
			if _, err := s.store.UpdatePackageDeparture(ctx, u); err != nil {
				return ServiceDTO{}, fmt.Errorf("servicedir: edit: update package departure: %w", err)
			}
		}

		if err := s.store.ReplacePackageDepartures(ctx, meta.ID, keepIDs, depInserts); err != nil {
			return ServiceDTO{}, fmt.Errorf("servicedir: edit: replace package departures: %w", err)
		}
	}

	if input.Tiers != nil && s.TiersEnabled(ctx) {
		if err := s.store.ReplacePackageTiers(ctx, meta.ID, tierParams); err != nil {
			return ServiceDTO{}, fmt.Errorf("servicedir: edit: replace package tiers: %w", err)
		}
	}

	if isPackage {
		s.invalidatePackageCache(contentID)
	}

	return s.getServiceDTOByID(ctx, contentID)
}

// ErrNotOrgMember is returned when a user tries to claim a listing on
// behalf of an organization they are not a member of (BUG-006).
var ErrNotOrgMember = errors.New("not a member of the claiming organization")

// ErrAlreadyClaimed is returned when a listing is already claimed
// (pending or approved) and a new claim is attempted (BUG-007).
var ErrAlreadyClaimed = errors.New("service listing is already claimed")

// Claim initiates an organization claim on a service listing. Sets
// claim_status to 'pending' and records the claiming org_id. The caller
// must have the service.claim permission (checked at route level). This
// method verifies the user is a member of the claiming org (BUG-006) and
// that the listing is not already claimed (BUG-007).
func (s *Service) Claim(ctx context.Context, contentID, userID, orgID pgtype.UUID) error {
	isMember, err := s.store.IsOrgMember(ctx, orgID, userID)
	if err != nil {
		return fmt.Errorf("servicedir: claim: check org membership: %w", err)
	}

	if !isMember {
		return ErrNotOrgMember
	}

	if err := s.store.ClaimIfUnclaimed(ctx, contentID, orgID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAlreadyClaimed
		}

		return fmt.Errorf("servicedir: claim: %w", err)
	}

	return nil
}

// AdminList returns all service listings (any status) for the moderation
// queue. Supports optional dest filter (BUG-011: geo-aware pattern on
// admin list endpoints) and the §111 ?kind= filter for the package
// review queue.
func (s *Service) AdminList(ctx context.Context, status, claimStatus, serviceCategory, listingKind, q string, isVerified *bool, destSpaceID pgtype.UUID, page, limit int32) ([]ServiceDTO, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := (page - 1) * limit

	rows, total, err := s.store.AdminList(ctx, AdminListFilter{
		DestSpaceID:     destSpaceID,
		Status:          status,
		IsVerified:      isVerified,
		ClaimStatus:     claimStatus,
		ServiceCategory: serviceCategory,
		ListingKind:     listingKind,
		Q:               q,
		Limit:           limit,
		Offset:          offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("servicedir: admin list: %w", err)
	}

	dtos := make([]ServiceDTO, 0, len(rows))

	for _, r := range rows {
		dto := rowToDTO(r)
		// AdminListServiceListings does not project the tier COALESCE —
		// the admin surface emits the meta price unconditionally (no
		// flag gating on the moderation queue).
		dto.MinPrice = r.PriceAmount
		// M7: same §114 derived ribbon as the public list — has_coupon
		// rides the row unconditionally here (the moderation queue shows
		// the true coupon state, not the flag-gated public one).
		dto.HasCoupon = r.HasCoupon
		dto.Badge = s.deriveBadge(ctx, dto.ReviewCount, dto.RatingAvg, r.HasCoupon)

		dtos = append(dtos, dto)
	}

	return dtos, total, nil
}

// AdminVerify marks a service listing as verified by an admin
// (service.verify permission). The verificationType records how the
// verification was performed (§98: self|community|admin|professional_body);
// the admin user_id is recorded in verified_by for audit (ADR-088, BUG-015).
// The verificationType is validated against the §98 enum (BUG-010).
func (s *Service) AdminVerify(ctx context.Context, contentID, verifiedBy pgtype.UUID, verificationType string) error {
	if verificationType == "" {
		verificationType = VerificationTypeAdmin
	}

	if !s.isValidVerificationTypeDB(ctx, verificationType) {
		return ErrInvalidVerificationType
	}

	// Existence check on the meta row the UPDATE targets — the
	// atomic-idempotent UPDATE also returns 0 rows for a no-op, which is
	// indistinguishable from a missing meta row without it.
	if _, err := s.store.GetMeta(ctx, contentID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("servicedir: admin verify: get meta: %w", err)
	}

	if err := s.store.VerifyService(ctx, contentID, verifiedBy, verificationType); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Already verified with the same type — a no-op the atomic
			// predicate, not the possibly-stale read above, decided.
			return nil
		}

		return fmt.Errorf("servicedir: admin verify: %w", err)
	}

	return nil
}

// AdminPublish moves a listing out of the review queue into 'published'
// (service.verify permission). Create mints listings as 'in_review' and
// the verify flag alone never flips status — without this the review
// queue had no path to go live. Only in_review/draft rows publish;
// published rows are a no-op success.
func (s *Service) AdminPublish(ctx context.Context, contentID, adminID pgtype.UUID) error {
	existing, err := s.content.GetContent(ctx, contentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("servicedir: admin publish: get content: %w", err)
	}

	if existing.Status == content.StatusPublished {
		return nil
	}

	if existing.Status != content.StatusInReview && existing.Status != content.StatusDraft {
		return ErrInvalidBookingTransition
	}

	// bypassEditWindow: admins publish other authors' listings past the
	// author edit window — the moderator path, not the author path.
	if _, err := s.content.UpdateContent(ctx, contentID, adminID, content.UpdateContentInput{
		Status: content.StatusPublished,
	}, true); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("servicedir: admin publish: %w", err)
	}

	return nil
}

// AdminUnpublish moves a published listing back to 'draft' — the reverse
// of AdminPublish (takedown without deleting). Only published rows move;
// anything else is an invalid transition.
func (s *Service) AdminUnpublish(ctx context.Context, contentID, adminID pgtype.UUID) error {
	existing, err := s.content.GetContent(ctx, contentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("servicedir: admin unpublish: get content: %w", err)
	}

	if existing.Status == content.StatusDraft {
		return nil
	}

	if existing.Status != content.StatusPublished {
		return ErrInvalidBookingTransition
	}

	if _, err := s.content.UpdateContent(ctx, contentID, adminID, content.UpdateContentInput{
		Status: content.StatusDraft,
	}, true); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("servicedir: admin unpublish: %w", err)
	}

	return nil
}

// AdminUnverify marks a service listing as unverified by an admin
// (service.verify permission). Clears the verified flag and audit trail.
func (s *Service) AdminUnverify(ctx context.Context, contentID pgtype.UUID) error {
	// Existence check on the meta row the UPDATE targets — the
	// atomic-idempotent UPDATE also returns 0 rows for a no-op, which is
	// indistinguishable from a missing meta row without it.
	if _, err := s.store.GetMeta(ctx, contentID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("servicedir: admin unverify: get meta: %w", err)
	}

	if err := s.store.UnverifyService(ctx, contentID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Already unverified — the UPDATE's AND is_verified predicate
			// is the atomic authority.
			return nil
		}

		return fmt.Errorf("servicedir: admin unverify: %w", err)
	}

	return nil
}

// AdminResolveClaim resolves a pending organization claim on a service
// listing. Approving sets claim_status to 'approved' and links the org;
// rejecting sets claim_status to 'rejected' and clears claimed_by_org_id
// (service.verify permission). Only pending claims can be resolved
// (BUG-015).
func (s *Service) AdminResolveClaim(ctx context.Context, contentID, orgID pgtype.UUID, approve bool) error {
	if err := s.store.ResolveClaimIfPending(ctx, contentID, orgID, approve); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("servicedir: admin resolve claim: %w", err)
	}

	return nil
}

// getServiceDTOByID fetches a service listing by content_id and converts
// to DTO.
func (s *Service) getServiceDTOByID(ctx context.Context, contentID pgtype.UUID) (ServiceDTO, error) {
	contentRow, err := s.content.GetContent(ctx, contentID)
	if err != nil {
		return ServiceDTO{}, fmt.Errorf("servicedir: get by id: %w", err)
	}

	meta, err := s.store.GetMeta(ctx, contentID)
	if err != nil {
		return ServiceDTO{}, fmt.Errorf("servicedir: get meta by id: %w", err)
	}

	dto := metaToDTO(contentRow, meta)

	if meta.ListingKind == ListingKindPackage {
		if err := s.attachPackageData(ctx, meta.ID, &dto); err != nil {
			slog.Warn("servicedir: attach package data failed", "content_id", contentID, "error", err)
		}
	} else {
		s.attachTiers(ctx, meta.ID, &dto)
	}

	return dto, nil
}

// ErrNotOwner is returned when a user tries to edit a service listing they
// did not author.
var ErrNotOwner = errors.New("not the service listing author")

// rowToDTO converts a ServiceRow (joined query result) to a ServiceDTO.
func rowToDTO(r ServiceRow) ServiceDTO {
	dto := ServiceDTO{
		ID:           r.ID.String(),
		Title:        r.Title,
		Slug:         r.Slug,
		Body:         r.Body,
		BodyHTML:     r.BodyHTML,
		Status:       r.Status,
		Visibility:   r.Visibility,
		ViewCount:    r.ViewCount,
		CommentCount: r.CommentCount,
		PublishedAt:  formatTs(r.PublishedAt),
		CreatedAt:    formatTs(r.CreatedAt),
		UpdatedAt:    formatTs(r.UpdatedAt),
		IsRemote:     r.IsRemote,
		IsVerified:   r.IsVerified,
	}
	if r.OrgID.Valid {
		dto.OrgID = r.OrgID.String()
	}

	if r.OrgName != nil {
		dto.OrgName = *r.OrgName
	}

	if r.OrgSlug != nil {
		dto.OrgSlug = *r.OrgSlug
	}

	if r.ServiceCategory != nil {
		dto.ServiceCategory = *r.ServiceCategory
	}

	if r.DestSpaceID.Valid {
		dto.DestSpaceID = r.DestSpaceID.String()
	}

	if r.DestSpaceName != nil {
		dto.DestSpaceName = *r.DestSpaceName
	}

	if r.DestSpaceCode != nil {
		dto.DestSpaceCode = *r.DestSpaceCode
	}

	if r.CitySpaceID.Valid {
		dto.CitySpaceID = r.CitySpaceID.String()
	}

	if r.CitySpaceName != nil {
		dto.CitySpaceName = *r.CitySpaceName
	}

	if r.CitySpaceCode != nil {
		dto.CitySpaceCode = *r.CitySpaceCode
	}

	dto.OriginCommunities = r.OriginCommunities
	if r.WebsiteURL != nil {
		dto.WebsiteURL = *r.WebsiteURL
	}

	if r.BookingURL != nil {
		dto.BookingURL = *r.BookingURL
	}

	if r.PriceRange != nil {
		dto.PriceRange = *r.PriceRange
	}

	if r.VerificationType != nil {
		dto.VerificationType = *r.VerificationType
	}

	if r.ClaimStatus != nil {
		dto.ClaimStatus = *r.ClaimStatus
	}

	if r.ClaimedByOrgID.Valid {
		dto.ClaimedByOrgID = r.ClaimedByOrgID.String()
	}

	if r.ClaimedOrgName != nil {
		dto.ClaimedOrgName = *r.ClaimedOrgName
	}

	if r.VerifiedBy.Valid {
		dto.VerifiedBy = r.VerifiedBy.String()
	}

	dto.VerifiedAt = formatTs(r.VerifiedAt)
	if r.AuthorName != nil {
		dto.AuthorName = *r.AuthorName
	}

	if r.AuthorAvatar != nil {
		dto.AuthorAvatar = *r.AuthorAvatar
	}

	if r.AuthorID.Valid {
		dto.AuthorID = r.AuthorID.String()
	}

	// Featured image + review aggregate (media / review_aggregates JOINs).
	// Pattern: internal/story/service.go (media.MediaURL over storage refs);
	// Numeric→float64 coercion mirrors the server review adapter.
	if r.FeaturedImageID.Valid {
		dto.FeaturedMediaID = r.FeaturedImageID.String()
	}

	if r.FeaturedStorageBucket != nil && r.FeaturedStoragePath != nil {
		dto.FeaturedImageURL = media.MediaURL(*r.FeaturedStorageBucket, *r.FeaturedStoragePath, media.ImageProxyOpts{})
	}

	if r.RatingAvg.Valid {
		if avg, err := r.RatingAvg.Float64Value(); err == nil && avg.Valid {
			dto.RatingAvg = avg.Float64
		}
	}

	if r.RatingCount != nil {
		dto.ReviewCount = *r.RatingCount
	}

	// §111 package fields.
	dto.ListingKind = r.ListingKind
	dto.PriceAmount = r.PriceAmount
	dto.PurchaseMode = r.PurchaseMode
	dto.Capacity = r.Capacity
	// MinPrice is stamped by the list call sites (gated on
	// service_packages.tiers_enabled) — rowToDTO has no flag context.
	if r.PriceCurrency != nil {
		dto.PriceCurrency = *r.PriceCurrency
	}

	if r.PricePer != nil {
		dto.PricePer = *r.PricePer
	}

	if r.AvailableFrom.Valid {
		dto.AvailableFrom = r.AvailableFrom.Time.Format("2006-01-02")
	}

	if r.AvailableUntil.Valid {
		dto.AvailableUntil = r.AvailableUntil.Time.Format("2006-01-02")
	}

	// §114 structured content (jsonb arrays on service_listing_meta).
	dto.Faqs = decodeListingFaqs(r.Faqs)
	dto.Steps = decodeListingSteps(r.Steps)

	// 000829 page content (detail queries only — list/admin rows leave
	// the raw columns nil so nothing leaks onto the cards).
	dto.SellingPoints = decodeIconEntries(r.SellingPoints)
	dto.Facts = decodeFacts(r.Facts)
	dto.Highlights = decodeChecklist(r.Highlights)
	dto.Audience = decodeChecklist(r.Audience)
	dto.Included = decodeIconEntries(r.Included)

	// 000824 mentor block — only mentorship-kind listings carry it; the
	// fields ride the author user_profiles join. A missing profile row
	// degrades to is_mentor=false so the surface reads "unavailable".
	if r.ListingKind == ListingKindMentorship {
		dto.Mentor = mentorBlock(r)
	}

	return dto
}

// mentorBlock maps the author-profile join columns onto the mentor card
// DTO. available_slots is capacity − active_mentee_count clamped ≥0 — a
// NULL capacity (never configured) reads as zero slots.
func mentorBlock(r ServiceRow) *MentorDTO {
	m := &MentorDTO{
		Username:    strOrEmpty(r.AuthorName),
		DisplayName: strOrEmpty(r.AuthorDisplayName),
		AvatarURL:   strOrEmpty(r.AuthorAvatar),
		CoverURL:    strOrEmpty(r.AuthorCover),
		Areas:       r.MentorAreas,
		MentorSince: formatTs(r.MentorSince),
	}
	if r.MentorIsMentor != nil {
		m.IsMentor = *r.MentorIsMentor
	}

	if r.AuthorVerified != nil {
		m.Verified = *r.AuthorVerified
	}

	if r.AuthorVerificationType != nil {
		m.VerificationType = *r.AuthorVerificationType
	}

	if r.MentorCapacity != nil {
		m.Capacity = int32(*r.MentorCapacity)
	}

	if r.MentorActiveMenteeCount != nil {
		m.ActiveMenteeCount = int32(*r.MentorActiveMenteeCount)
	}

	if slots := m.Capacity - m.ActiveMenteeCount; slots > 0 {
		m.AvailableSlots = slots
	}

	// 000829 mentor card fields — detail queries only.
	m.Location = strOrEmpty(r.MentorLocation)
	m.Title = strOrEmpty(r.MentorTitle)
	m.Profession = strOrEmpty(r.MentorProfession)
	m.WebsiteURL = strOrEmpty(r.MentorWebsiteURL)
	m.ResponseTime = strOrEmpty(r.MentorResponseTime)
	m.Availability = strOrEmpty(r.MentorAvailability)
	m.SessionType = strOrEmpty(r.MentorSessionType)
	m.Languages = r.MentorLanguages
	m.SessionFormats = r.MentorSessionFormats
	m.Countries = r.MentorCountries
	m.Credentials = r.MentorCredentials
	m.SuccessLabel = strOrEmpty(r.MentorSuccessLabel)
	m.MenteesHelped = r.MenteesHelped

	if r.MentorYearsExperience != nil {
		m.YearsExperience = int32(*r.MentorYearsExperience)
	}

	return m
}

// metaToDTO converts a content row + service_listing_meta into a ServiceDTO.
func metaToDTO(c gen.GetContentByIDRow, m gen.ServiceListingMetum) ServiceDTO {
	dto := ServiceDTO{
		ID:           c.ID.String(),
		Title:        c.Title,
		Slug:         c.Slug,
		Body:         c.Body,
		BodyHTML:     c.BodyHtml,
		Status:       c.Status,
		Visibility:   c.Visibility,
		ViewCount:    c.ViewCount,
		CommentCount: c.CommentCount,
		PublishedAt:  formatTs(c.PublishedAt),
		CreatedAt:    formatTs(c.CreatedAt),
		UpdatedAt:    formatTs(c.UpdatedAt),
		IsRemote:     m.IsRemote,
		IsVerified:   m.IsVerified,
	}
	if m.OrgID.Valid {
		dto.OrgID = m.OrgID.String()
	}

	dto.ServiceCategory = m.ServiceCategory

	if m.DestinationSpaceID.Valid {
		dto.DestSpaceID = m.DestinationSpaceID.String()
	}

	if m.CitySpaceID.Valid {
		dto.CitySpaceID = m.CitySpaceID.String()
	}

	dto.OriginCommunities = m.OriginCommunities
	if m.WebsiteUrl != nil {
		dto.WebsiteURL = *m.WebsiteUrl
	}

	if m.BookingUrl != nil {
		dto.BookingURL = *m.BookingUrl
	}

	if m.PriceRange != nil {
		dto.PriceRange = *m.PriceRange
	}

	if m.VerificationType != nil {
		dto.VerificationType = *m.VerificationType
	}

	dto.ClaimStatus = m.ClaimStatus

	if m.ClaimedByOrgID.Valid {
		dto.ClaimedByOrgID = m.ClaimedByOrgID.String()
	}

	if m.VerifiedBy.Valid {
		dto.VerifiedBy = m.VerifiedBy.String()
	}

	dto.VerifiedAt = formatTs(m.VerifiedAt)
	if c.AuthorID.Valid {
		dto.AuthorID = c.AuthorID.String()
	}

	// contents.featured_image_id → featured_media_id so create/edit write
	// responses round-trip the picked media row (the GetContentByID query
	// has no media JOIN, so featured_image_url stays empty here).
	if c.FeaturedImageID.Valid {
		dto.FeaturedMediaID = c.FeaturedImageID.String()
	}

	// §111 package fields.
	dto.ListingKind = m.ListingKind
	dto.PriceAmount = m.PriceAmount
	dto.PurchaseMode = m.PurchaseMode
	dto.Capacity = m.Capacity

	if m.PriceCurrency != nil {
		dto.PriceCurrency = *m.PriceCurrency
	}

	if m.PricePer != nil {
		dto.PricePer = *m.PricePer
	}

	if m.AvailableFrom.Valid {
		dto.AvailableFrom = m.AvailableFrom.Time.Format("2006-01-02")
	}

	if m.AvailableUntil.Valid {
		dto.AvailableUntil = m.AvailableUntil.Time.Format("2006-01-02")
	}

	// §114 structured content.
	dto.Faqs = decodeListingFaqs(m.Faqs)
	dto.Steps = decodeListingSteps(m.Steps)

	// 000829 page content.
	dto.SellingPoints = decodeIconEntries(m.SellingPoints)
	dto.Facts = decodeFacts(m.Facts)
	dto.Highlights = decodeChecklist(m.Highlights)
	dto.Audience = decodeChecklist(m.Audience)
	dto.Included = decodeIconEntries(m.Included)

	return dto
}

// strOrEmpty dereferences an optional text column to "" when NULL.
func strOrEmpty(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}

// nilIfEmpty collapses a present-but-empty optional text field to NULL so
// PATCH callers can clear website_url / booking_url / price_range instead
// of persisting ”.
func nilIfEmpty(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}

	return s
}

// normalizeOriginCommunities converts the input (any) into a []string for
// storage in the text[] column (§98 schema, BUG-006). Accepts []string,
// []any, or a JSON array string. nil/empty values produce an empty slice.
func normalizeOriginCommunities(v any) ([]string, error) {
	if v == nil {
		return []string{}, nil
	}

	switch val := v.(type) {
	case []string:
		if val == nil {
			return []string{}, nil
		}

		return val, nil
	case []any:
		out := make([]string, 0, len(val))

		for _, item := range val {
			s, ok := item.(string)
			if !ok {
				return nil, errors.New("origin_communities: non-string element")
			}

			if s != "" {
				out = append(out, s)
			}
		}

		return out, nil
	case string:
		if val == "" {
			return []string{}, nil
		}
		// Treat as JSON array string for backward compatibility.
		var arr []string
		if err := json.Unmarshal([]byte(val), &arr); err == nil {
			return arr, nil
		}
		// Fall back: single comma-separated string.
		parts := strings.Split(val, ",")
		out := make([]string, 0, len(parts))

		for _, p := range parts {
			if t := strings.TrimSpace(p); t != "" {
				out = append(out, t)
			}
		}

		return out, nil
	default:
		// Last resort: JSON-encode then decode as []string.
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}

		var arr []string
		if err := json.Unmarshal(b, &arr); err != nil {
			return nil, err
		}

		return arr, nil
	}
}

// formatTs renders a pgtype.Timestamptz as RFC 3339 UTC, or "" if NULL.
func formatTs(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}

	return t.Time.UTC().Format(time.RFC3339)
}
