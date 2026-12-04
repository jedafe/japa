package coupons

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	slugpkg "github.com/jedafe/japa/internal/slug"
	"github.com/jedafe/japa/internal/slugredirect"
	"github.com/jedafe/japa/internal/valkey"
	"github.com/jedafe/japa/internal/worker"
	"github.com/valkey-io/valkey-go/valkeycompat"
)

// Cache TTLs (Section 55 Valkey Caching / catalog: jc:coupon:{id}, jc:coupon_list:{page_size}).
const (
	couponCacheTTL     = 15 * time.Minute
	couponListCacheTTL = 5 * time.Minute
)

// Enqueuer is the interface for enqueuing background tasks.
type Enqueuer interface {
	Enqueue(taskType string, payload []byte, opts ...interface{}) error
}

// Service provides coupon and affiliate provider operations.
type Service struct {
	store    *Store
	db       *db.DB
	enqueuer Enqueuer
	vk       valkeycompat.Cmdable
	settings settingsReader
}

// settingsReader is the subset of config.Settings the coupons service uses
// for hot-reloadable commission defaults. Defined locally to keep the
// dependency graph clean.
type settingsReader interface {
	GetFloatOr(ctx context.Context, key string, fallback float64) float64
}

// SetSettings injects the hot-reloadable settings reader.
func (s *Service) SetSettings(sr settingsReader) {
	s.settings = sr
}

// NewService is an exported function.
func NewService(database *db.DB) *Service {
	return &Service{
		store:    newStore(gen.New(database.Reader), gen.New(database.Writer)),
		db:       database,
		enqueuer: &noopEnqueuer{},
	}
}

// NewServiceWithEnqueuer is an exported function.
func NewServiceWithEnqueuer(database *db.DB, enqueuer Enqueuer) *Service {
	svc := NewService(database)
	svc.enqueuer = enqueuer

	return svc
}

// SetCache injects a Valkey cache client for coupon detail/list caching
// (Section 55). When nil, the service falls back to direct DB reads.
func (s *Service) SetCache(vk valkeycompat.Cmdable) { s.vk = vk }

type noopEnqueuer struct{}

func (n *noopEnqueuer) Enqueue(_ string, _ []byte, _ ...interface{}) error { return nil }

// ── Provider Operations ─────────────────────────────────────────────

// CreateProviderInput is an exported type.
// Json tags are required — POST/PATCH /admin/affiliate-providers decode this
// struct directly, and untagged fields only match Go field names, which
// silently drops snake_case keys like provider_type/base_url (§55).
type CreateProviderInput struct {
	Name           string          `json:"name"`
	Slug           string          `json:"slug"`
	ProviderType   string          `json:"provider_type"`
	Description    *string         `json:"description"`
	LogoMediaID    *pgtype.UUID    `json:"logo_media_id"`
	BaseURL        *string         `json:"base_url"`
	TrackingParam  *string         `json:"tracking_param"`
	TrackingValue  *string         `json:"tracking_value"`
	CommissionRate *pgtype.Numeric `json:"commission_rate"`
	IsActive       bool            `json:"is_active"`
	IsFeatured     bool            `json:"is_featured"`
	Category       *string         `json:"category"`
}

// CreateProvider is an exported method.
func (s *Service) CreateProvider(ctx context.Context, input CreateProviderInput) (gen.AffiliateProvider, error) {
	if err := validateOutboundURL("base_url", input.BaseURL); err != nil {
		return gen.AffiliateProvider{}, err
	}

	p, err := s.store.createProvider(ctx, gen.CreateAffiliateProviderParams{
		Name:           input.Name,
		Slug:           input.Slug,
		Description:    input.Description,
		ProviderType:   input.ProviderType,
		LogoMediaID:    toNullableUUID(input.LogoMediaID),
		BaseUrl:        input.BaseURL,
		TrackingParam:  input.TrackingParam,
		TrackingValue:  input.TrackingValue,
		CommissionRate: toNullableNumeric(input.CommissionRate),
		IsActive:       input.IsActive,
		IsFeatured:     input.IsFeatured,
		Category:       input.Category,
	})
	if err != nil {
		return gen.AffiliateProvider{}, err
	}

	s.flushProviderCouponCaches(ctx)

	return p, nil
}

// GetProvider is an exported method.
func (s *Service) GetProvider(ctx context.Context, id pgtype.UUID) (gen.AffiliateProvider, error) {
	p, err := s.store.getProviderByID(ctx, id)
	if err != nil {
		if isNoRows(err) {
			return gen.AffiliateProvider{}, ErrProviderNotFound
		}

		return gen.AffiliateProvider{}, fmt.Errorf("getting provider: %w", err)
	}

	return p, nil
}

// ListProviders is an exported method. isActive nil returns all providers
// (including inactive org providers awaiting vetting); non-nil filters on
// affiliate_providers.is_active (§55).
func (s *Service) ListProviders(ctx context.Context, isActive *bool, page, pageSize int32) ([]gen.AffiliateProvider, error) {
	limit, offset := paginate(page, pageSize)
	return s.store.listProviders(ctx, isActive, limit, offset)
}

// UpdateProviderInput is an exported type.
type UpdateProviderInput = CreateProviderInput

// UpdateProvider is an exported method.
func (s *Service) UpdateProvider(ctx context.Context, id pgtype.UUID, input UpdateProviderInput) (gen.AffiliateProvider, error) {
	_, err := s.store.getProviderByID(ctx, id)
	if err != nil {
		if isNoRows(err) {
			return gen.AffiliateProvider{}, ErrProviderNotFound
		}

		return gen.AffiliateProvider{}, fmt.Errorf("checking provider: %w", err)
	}

	if err := validateOutboundURL("base_url", input.BaseURL); err != nil {
		return gen.AffiliateProvider{}, err
	}

	p, err := s.store.updateProvider(ctx, gen.UpdateAffiliateProviderParams{
		ID: id, Name: input.Name, Description: input.Description,
		ProviderType: input.ProviderType, LogoMediaID: toNullableUUID(input.LogoMediaID),
		BaseUrl: input.BaseURL, TrackingParam: input.TrackingParam, TrackingValue: input.TrackingValue,
		CommissionRate: toNullableNumeric(input.CommissionRate), IsActive: input.IsActive, IsFeatured: input.IsFeatured,
		Category: input.Category,
	})
	if err != nil {
		return gen.AffiliateProvider{}, err
	}

	s.flushProviderCouponCaches(ctx)

	return p, nil
}

// DeleteProvider is an exported method.
func (s *Service) DeleteProvider(ctx context.Context, id pgtype.UUID) error {
	_, err := s.store.getProviderByID(ctx, id)
	if err != nil {
		if isNoRows(err) {
			return ErrProviderNotFound
		}

		return fmt.Errorf("checking provider: %w", err)
	}

	count, err := s.store.countCouponsByProvider(ctx, id)
	if err != nil {
		return fmt.Errorf("counting provider coupons: %w", err)
	}

	if count > 0 {
		return ErrProviderHasCoupons
	}

	if err := s.store.deleteProvider(ctx, id); err != nil {
		return err
	}

	s.flushProviderCouponCaches(ctx)

	return nil
}

// flushProviderCouponCaches clears every coupon cache after a provider
// mutation — provider fields render inside coupon payloads, and the
// provider-active filters in the deal queries change which coupons are
// public (§55). jc:coupon:{id} is covered by the coupon:* glob; the
// list/slug namespaces have their own patterns.
func (s *Service) flushProviderCouponCaches(ctx context.Context) {
	s.deleteKeysByPattern(ctx, valkey.MustKey("coupon:*"))
	s.deleteKeysByPattern(ctx, valkey.MustKey("coupon_list:*"))
	s.deleteKeysByPattern(ctx, valkey.MustKey("coupon_slug:*"))
}

// ── Coupon Operations ───────────────────────────────────────────────

// CreateCouponInput is an exported type.
type CreateCouponInput struct {
	ProviderID    *pgtype.UUID        `json:"provider_id,omitempty"`
	CouponType    string              `json:"coupon_type,omitempty"`
	Title         string              `json:"title"`
	Slug          *string             `json:"slug,omitempty"`
	Code          string              `json:"code"`
	Status        string              `json:"status,omitempty"`
	Description   *string             `json:"description,omitempty"`
	DiscountType  *string             `json:"discount_type,omitempty"`
	DiscountValue *pgtype.Numeric     `json:"discount_value,omitempty"`
	Currency      *string             `json:"currency,omitempty"`
	TermsURL      *string             `json:"terms_url,omitempty"`
	ReferralURL   *string             `json:"referral_url,omitempty"`
	IsVerified    bool                `json:"is_verified,omitempty"`
	ValidFrom     *pgtype.Timestamptz `json:"valid_from,omitempty"`
	ExpiresAt     *pgtype.Timestamptz `json:"expires_at,omitempty"`
	// ValidUntil is the legacy wire spelling kept for older admin/main clients;
	// expires_at is canonical because it matches the coupons column and every
	// public response payload.
	ValidUntil    *pgtype.Timestamptz `json:"valid_until,omitempty"`
	Details       json.RawMessage     `json:"details,omitempty"`
}

// normalizeCouponInput folds the legacy valid_until spelling into expires_at.
// An explicit expires_at wins when both keys are present.
func normalizeCouponInput(input *CreateCouponInput) {
	if input.ExpiresAt == nil {
		input.ExpiresAt = input.ValidUntil
	}
}

// maxCouponDetailsBytes caps the coupons.details JSONB payload (§55).
const maxCouponDetailsBytes = 32 * 1024

// validateCouponDetails accepts nil/empty and JSON objects up to
// maxCouponDetailsBytes; anything else is ErrInvalidDetails.
func validateCouponDetails(raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}

	if len(raw) > maxCouponDetailsBytes {
		return ErrInvalidDetails
	}

	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil || v == nil {
		return ErrInvalidDetails
	}
	// Round-trip the decoded value: inputs like 1e999 decode to +Inf, which
	// re-marshal rejects — Postgres jsonb would reject it too, so surface it
	// here as a 400 instead of an INSERT-time 500 (§55).
	if _, err := json.Marshal(v); err != nil {
		return ErrInvalidDetails
	}

	return nil
}

// validateOutboundURL returns ErrInvalidURL when a non-empty URL field is not
// an absolute http(s) URL. These values are later rendered as href targets
// and emitted as the /deals/{slug}/go Location header, so exotic schemes
// (javascript:, data:, file:) and malformed input are rejected at write time
// (§55).
func validateOutboundURL(field string, u *string) error {
	if u == nil || strings.TrimSpace(*u) == "" {
		return nil
	}

	parsed, err := url.Parse(strings.TrimSpace(*u))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("%w: %s must be an absolute http(s) URL", ErrInvalidURL, field)
	}

	return nil
}

// httpURLOrNil returns u when it holds a non-empty absolute http(s) URL and
// nil otherwise — for propagating caller-controlled URLs (e.g. an org's
// website_url) into fields that become public redirect targets without also
// propagating unsafe or malformed values (§55).
func httpURLOrNil(u *string) *string {
	if u == nil || strings.TrimSpace(*u) == "" {
		return nil
	}

	if validateOutboundURL("url", u) != nil {
		return nil
	}

	return u
}

// detailsParam maps the input details to the nullable sqlc param: empty/nil
// → SQL NULL (a non-pointer nil RawMessage would store the JSON literal
// 'null' instead of a NULL — §55).
func detailsParam(raw json.RawMessage) *json.RawMessage {
	if len(raw) == 0 {
		return nil
	}

	return &raw
}

// validateCouponWrite guards the full-column INSERT/UPDATE paths: a thin
// PATCH or whitespace-only title would otherwise surface as a CHECK/NOT
// NULL violation 500 instead of a 400 (§55). Status must be one of the
// lifecycle constants — never empty.
func validateCouponWrite(input CreateCouponInput) error {
	if strings.TrimSpace(input.Title) == "" {
		return fmt.Errorf("%w: title", errpkg.ErrRequired)
	}

	switch CouponStatus(input.Status) {
	case CouponStatusActive, CouponStatusExpired, CouponStatusSuspended, CouponStatusPending:
	default:
		return fmt.Errorf("%w: %q", ErrInvalidStatus, input.Status)
	}

	if err := validateOutboundURL("terms_url", input.TermsURL); err != nil {
		return err
	}

	return validateOutboundURL("referral_url", input.ReferralURL)
}

// mapCouponWriteErr translates unique-violation insert/update errors on
// coupons into ErrCouponAlreadyExists (409) instead of a raw 500. Slug
// collisions should be pre-resolved by resolveCouponSlug; reaching 23505
// means a concurrent claim or a duplicate code (§55).
func mapCouponWriteErr(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
		(pgErr.ConstraintName == "idx_coupons_slug" || pgErr.ConstraintName == "coupons_code_key") {
		return ErrCouponAlreadyExists
	}

	return err
}

// CreateCoupon is an exported method.
func (s *Service) CreateCoupon(ctx context.Context, userID pgtype.UUID, input CreateCouponInput) (gen.CreateCouponRow, error) {
	normalizeCouponInput(&input)
	input.Title = strings.TrimSpace(input.Title)
	if err := validateCouponWrite(input); err != nil {
		return gen.CreateCouponRow{}, err
	}

	if err := validateCouponDetails(input.Details); err != nil {
		return gen.CreateCouponRow{}, err
	}

	slug, err := s.resolveCouponSlug(ctx, input.Slug, input.Title, pgtype.UUID{})
	if err != nil {
		return gen.CreateCouponRow{}, err
	}

	c, err := s.store.createCoupon(ctx, gen.CreateCouponParams{
		ProviderID: toNullableUUID(input.ProviderID), CouponType: input.CouponType,
		Title: input.Title, Slug: slug, Description: input.Description, Code: strPtrOrNil(input.Code),
		DiscountType: input.DiscountType, DiscountValue: toNullableNumeric(input.DiscountValue),
		Currency: input.Currency, TermsUrl: input.TermsURL, ReferralUrl: input.ReferralURL,
		IsVerified: input.IsVerified, Status: input.Status,
		ValidFrom: toTimestamptz(input.ValidFrom), ExpiresAt: toTimestamptz(input.ExpiresAt),
		Details: detailsParam(input.Details), CreatedBy: userID,
	})
	if err != nil {
		// A code collision on the global coupons_code_key index surfaces
		// as coupon_code_taken (409), not a generic conflict.
		return gen.CreateCouponRow{}, mapOrgCouponWriteErr(err)
	}

	s.invalidateCouponCaches(ctx, c.ID, c.Slug)

	// Org-linked providers start inactive (providerForOrg); a deal created
	// directly as active approves the org branding — same activation hook as
	// UpdateCoupon (§55).
	if input.Status == string(CouponStatusActive) && c.ProviderID.Valid {
		s.activateOrgProvider(ctx, c.ProviderID)
	}

	return c, nil
}

// maxCouponSlugAttempts bounds the suffix loop in resolveCouponSlug so a
// pathological run of collisions cannot loop forever (mirrors
// content.MaxSlugAttempts).
const maxCouponSlugAttempts = 100

// resolveCouponSlug normalizes an optional admin-supplied slug (or derives
// one from the title via content.Slugify) and returns a unique slug for the
// coupons table. excludeID skips the coupon being updated so an unchanged
// slug still resolves. Reserved slugs that collide with /api/v1/deals
// static segments are suffixed like any other collision.
func (s *Service) resolveCouponSlug(ctx context.Context, input *string, title string, excludeID pgtype.UUID) (string, error) {
	base := content.Slugify(title)
	if input != nil && *input != "" {
		base = content.Slugify(*input)
	}

	if base == "" {
		// A title made entirely of non-ASCII/punctuation slugifies to "" —
		// fall back to a generic base (mirrors providerForOrg's empty-slug
		// guard) rather than storing a coupon with slug '' that no
		// /deal/{provider}/{slug} URL can address (§55).
		base = "deal"
	}

	for i := range maxCouponSlugAttempts {
		candidate := base
		if i > 0 {
			candidate = slugpkg.WithSuffix(base, i+1)
		}

		if reservedCouponSlugs[candidate] {
			continue
		}

		existingID, err := s.store.couponSlugExists(ctx, candidate)
		if err != nil {
			if isNoRows(err) {
				return candidate, nil
			}

			return "", fmt.Errorf("checking coupon slug: %w", err)
		}

		if excludeID.Valid && existingID == excludeID {
			return candidate, nil
		}
	}

	return "", fmt.Errorf("could not find unique coupon slug after %d attempts", maxCouponSlugAttempts)
}

// GetCoupon is an exported method.
func (s *Service) GetCoupon(ctx context.Context, id pgtype.UUID) (gen.GetCouponByIDRow, error) {
	// Try cache first (jc:coupon:{id}, TTL 15min — Section 55).
	cacheKey := valkey.MustKey("coupon:%s", id.String())
	if s.vk != nil {
		if cached, err := s.vk.Get(ctx, cacheKey).Result(); err == nil && cached != "" {
			var c gen.GetCouponByIDRow
			if jsonErr := json.Unmarshal([]byte(cached), &c); jsonErr == nil {
				return c, nil
			}
		}
	}

	c, err := s.store.getCouponByID(ctx, id)
	if err != nil {
		if isNoRows(err) {
			return gen.GetCouponByIDRow{}, ErrCouponNotFound
		}

		return gen.GetCouponByIDRow{}, fmt.Errorf("getting coupon: %w", err)
	}

	// Best-effort cache write.
	if s.vk != nil {
		if data, jsonErr := json.Marshal(c); jsonErr == nil {
			if err := s.vk.Set(ctx, cacheKey, string(data), couponCacheTTL).Err(); err != nil {
				slog.Warn("coupons: failed to cache coupon", "id", id.String(), "error", err)
			}
		}
	}

	return c, nil
}

// GetCouponAdmin returns a coupon for the staff read path — no cache and no
// provider-active filter, so deals parked under inactive org providers stay
// reachable for moderation (§55). Pending visibility is the caller's choice.
func (s *Service) GetCouponAdmin(ctx context.Context, id pgtype.UUID) (gen.GetCouponByIDInternalRow, error) {
	c, err := s.store.getCouponByIDInternal(ctx, id)
	if err != nil {
		if isNoRows(err) {
			return gen.GetCouponByIDInternalRow{}, ErrCouponNotFound
		}

		return gen.GetCouponByIDInternalRow{}, fmt.Errorf("getting coupon: %w", err)
	}

	return c, nil
}

// ListCoupons is an exported method.
func (s *Service) ListCoupons(ctx context.Context, status, couponType, search *string, providerID *pgtype.UUID, sort, sortDir string, page, pageSize int32) ([]gen.ListCouponsRow, error) {
	limit, offset := paginate(page, pageSize)
	var pid pgtype.UUID
	if providerID != nil {
		pid = *providerID
	}
	return s.store.listCoupons(ctx, status, couponType, search, pid, normalizeAdminCouponSort(sort), normalizeSortDir(sortDir), limit, offset)
}

// CountCoupons mirrors ListCoupons's filters for the admin list's pagination
// total (§55).
func (s *Service) CountCoupons(ctx context.Context, status, couponType, search *string, providerID *pgtype.UUID) (int64, error) {
	var pid pgtype.UUID
	if providerID != nil {
		pid = *providerID
	}
	return s.store.countCouponsFiltered(ctx, status, couponType, search, pid)
}

// normalizeCouponSort whitelists the public ?sort= values (§55); anything else
// falls back to the default newest-first ordering.
func normalizeCouponSort(sort string) string {
	switch sort {
	case "expiring", "popular":
		return sort
	default:
		return "newest"
	}
}

// normalizeAdminCouponSort whitelists the admin ?sort= column keys (the admin
// deals EntityPage's sortable columns); anything else falls back to
// newest-first ordering via the query's default branch.
func normalizeAdminCouponSort(sort string) string {
	switch sort {
	case "title", "code", "status", "discount_value", "total_clicks", "expires_at":
		return sort
	default:
		return ""
	}
}

// normalizeSortDir whitelists the ?dir= direction; anything else falls back
// to the query's per-column default (text ASC, metrics/dates DESC).
func normalizeSortDir(dir string) string {
	switch dir {
	case "asc", "desc":
		return dir
	default:
		return ""
	}
}

func (s *Service) ListActiveCoupons(ctx context.Context, providerID *pgtype.UUID, couponType, search *string, sort string, page, pageSize int32) ([]gen.ListActiveCouponsRow, error) {
	sort = normalizeCouponSort(sort)

	// Only cache unfiltered first-page lists (jc:coupon_list:{page_size}, TTL 5min — Section 55).
	canCache := providerID == nil && couponType == nil && search == nil && sort == "newest" && page == 1
	cacheKey := valkey.MustKey("coupon_list:%d", pageSize)

	if canCache && s.vk != nil {
		if cached, err := s.vk.Get(ctx, cacheKey).Result(); err == nil && cached != "" {
			var coupons []gen.ListActiveCouponsRow
			if jsonErr := json.Unmarshal([]byte(cached), &coupons); jsonErr == nil {
				return coupons, nil
			}
		}
	}

	limit, offset := paginate(page, pageSize)

	pid := pgtype.UUID{}
	if providerID != nil {
		pid = *providerID
	}

	coupons, err := s.store.listActiveCoupons(ctx, pid, couponType, search, sort, limit, offset)
	if err != nil {
		return nil, err
	}

	// Best-effort cache write (only for unfiltered first page).
	if canCache && s.vk != nil {
		if data, jsonErr := json.Marshal(coupons); jsonErr == nil {
			if err := s.vk.Set(ctx, cacheKey, string(data), couponListCacheTTL).Err(); err != nil {
				slog.Warn("coupons: failed to cache coupon list", "platform", "", "error", err)
			}
		}
	}

	return coupons, nil
}

// UpdateCouponInput is an exported type.
type UpdateCouponInput = CreateCouponInput

// UpdateCoupon is an exported method.
func (s *Service) UpdateCoupon(ctx context.Context, id pgtype.UUID, input UpdateCouponInput) (gen.UpdateCouponRow, error) {
	normalizeCouponInput(&input)
	input.Title = strings.TrimSpace(input.Title)
	if err := validateCouponWrite(input); err != nil {
		return gen.UpdateCouponRow{}, err
	}

	if err := validateCouponDetails(input.Details); err != nil {
		return gen.UpdateCouponRow{}, err
	}

	// Internal lookup — deals under inactive org providers must stay
	// updatable or staff could never moderate them (§55).
	current, err := s.store.getCouponByIDInternal(ctx, id)
	if err != nil {
		if isNoRows(err) {
			return gen.UpdateCouponRow{}, ErrCouponNotFound
		}

		return gen.UpdateCouponRow{}, fmt.Errorf("checking coupon: %w", err)
	}

	slug := current.Slug

	if input.Slug != nil && *input.Slug != "" && content.Slugify(*input.Slug) != current.Slug {
		if slug, err = s.resolveCouponSlug(ctx, input.Slug, input.Title, id); err != nil {
			return gen.UpdateCouponRow{}, err
		}
	}

	c, err := s.store.updateCoupon(ctx, gen.UpdateCouponParams{
		ID: id, Title: input.Title, Slug: slug, Description: input.Description, Code: strPtrOrNil(input.Code),
		ProviderID:   toNullableUUID(input.ProviderID),
		DiscountType: input.DiscountType, DiscountValue: toNullableNumeric(input.DiscountValue),
		Currency: input.Currency, TermsUrl: input.TermsURL, ReferralUrl: input.ReferralURL,
		IsVerified: input.IsVerified, Status: input.Status,
		ValidFrom: toTimestamptz(input.ValidFrom), ExpiresAt: toTimestamptz(input.ExpiresAt),
		Details: detailsParam(input.Details),
	})
	if err != nil {
		// Same code-taken mapping as the create path.
		return gen.UpdateCouponRow{}, mapOrgCouponWriteErr(err)
	}

	s.invalidateCouponCaches(ctx, c.ID, current.Slug, c.Slug)

	// Org-linked providers are created inactive (providerForOrg) so unvetted
	// org branding is never public; approving the org's first deal activates
	// the provider here. This also covers the admin moderation PATCH, which
	// routes through UpdateCoupon (§55).
	if input.Status == string(CouponStatusActive) && c.ProviderID.Valid {
		s.activateOrgProvider(ctx, c.ProviderID)
	}

	return c, nil
}

// DeleteCoupon is an exported method.
func (s *Service) DeleteCoupon(ctx context.Context, id pgtype.UUID) error {
	current, err := s.store.getCouponByIDInternal(ctx, id)
	if err != nil {
		if isNoRows(err) {
			return ErrCouponNotFound
		}

		return fmt.Errorf("checking coupon: %w", err)
	}

	if err := s.store.deleteCoupon(ctx, id); err != nil {
		return err
	}

	s.invalidateCouponCaches(ctx, id, current.Slug)

	return nil
}

// invalidateCouponCaches clears the single-coupon cache (jc:coupon:{id}),
// the slug cache (jc:coupon_slug:{slug}) for every slug given, and every
// coupon list cache (jc:coupon_list:*) after any coupon mutation
// (Section 55). Best-effort: errors are logged.
func (s *Service) invalidateCouponCaches(ctx context.Context, couponID pgtype.UUID, slugs ...string) {
	if s.vk == nil {
		return
	}

	keys := []string{valkey.MustKey("coupon:%s", couponID.String())}

	for _, slug := range slugs {
		if slug != "" {
			keys = append(keys, valkey.MustKey("coupon_slug:%s", slug))
		}
	}

	if err := s.vk.Del(ctx, keys...).Err(); err != nil {
		slog.Warn("coupons: failed to invalidate caches", "keys", keys, "error", err)
	}

	s.deleteKeysByPattern(ctx, valkey.MustKey("coupon_list:*"))
}

// deleteKeysByPattern SCAN-deletes all Valkey keys matching a glob pattern
// (same approach as config settings invalidation — Section 55).
func (s *Service) deleteKeysByPattern(ctx context.Context, pattern string) {
	if s.vk == nil {
		return
	}

	var cursor uint64

	for {
		keys, nextCursor, err := s.vk.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			slog.Warn("coupons: failed to scan valkey for cache invalidation", "pattern", pattern, "error", err)
			return
		}

		if len(keys) > 0 {
			_ = s.vk.Del(ctx, keys...).Err()
		}

		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
}

// ── Deal Pages (Section 55) ─────────────────────────────────────────

// ResolveCouponBySlug returns the coupon row for a deal slug, cached under
// jc:coupon_slug:{slug} (TTL 15min — Section 55). When the slug is not found
// it consults slug_history (entity_type 'coupon') so renamed deals keep
// resolving; the returned row always carries the canonical current slug.
func (s *Service) ResolveCouponBySlug(ctx context.Context, slug string) (gen.GetCouponBySlugRow, error) {
	cacheKey := valkey.MustKey("coupon_slug:%s", slug)
	if s.vk != nil {
		if cached, err := s.vk.Get(ctx, cacheKey).Result(); err == nil && cached != "" {
			var c gen.GetCouponBySlugRow
			if jsonErr := json.Unmarshal([]byte(cached), &c); jsonErr == nil {
				return c, nil
			}
		}
	}

	lookupSlug := slug
	c, err := s.store.getCouponBySlug(ctx, lookupSlug)
	if err != nil {
		if !isNoRows(err) {
			return gen.GetCouponBySlugRow{}, fmt.Errorf("getting coupon by slug: %w", err)
		}

		if renamed, ok := slugredirect.Resolve(ctx, s.store.read, "coupon", slug); ok {
			lookupSlug = renamed
			c, err = s.store.getCouponBySlug(ctx, lookupSlug)
		}
		if err != nil {
			if isNoRows(err) {
				return gen.GetCouponBySlugRow{}, ErrCouponNotFound
			}

			return gen.GetCouponBySlugRow{}, fmt.Errorf("getting coupon by redirected slug: %w", err)
		}
	}

	// Best-effort cache write under the canonical slug. Stale aliases resolve
	// through slug_history on each miss rather than pinning a duplicate copy.
	if s.vk != nil {
		canonicalKey := valkey.MustKey("coupon_slug:%s", lookupSlug)
		if data, jsonErr := json.Marshal(c); jsonErr == nil {
			if err := s.vk.Set(ctx, canonicalKey, string(data), couponCacheTTL).Err(); err != nil {
				slog.Warn("coupons: failed to cache coupon by slug", "slug", lookupSlug, "error", err)
			}
		}
	}

	return c, nil
}

// DealPartnerProviderView is the public provider projection for
// GET /deals/partners/{slug}. Commercial and ownership fields
// (commission_rate, author_commission_pct, tracking_param/tracking_value,
// organization_id, provider_type) are intentionally omitted — the public
// partner page only renders the profile fields below (§55).
type DealPartnerProviderView struct {
	ID          pgtype.UUID `json:"id"`
	Name        string      `json:"name"`
	Slug        string      `json:"slug"`
	Description *string     `json:"description,omitempty"`
	Category    *string     `json:"category,omitempty"`
	LogoMediaID pgtype.UUID `json:"logo_media_id"`
	BaseURL     *string     `json:"base_url,omitempty"`
	IsFeatured  bool        `json:"is_featured"`
}

// DealPartner is the public payload for GET /deals/partners/{slug} — the
// provider profile plus its active coupons.
type DealPartner struct {
	Provider DealPartnerProviderView    `json:"provider"`
	Coupons  []gen.ListActiveCouponsRow `json:"coupons"`
}

// GetDealPartner resolves an active affiliate provider by slug with its
// active coupons for the /deal/{provider} landing page (Section 55).
func (s *Service) GetDealPartner(ctx context.Context, slug string) (*DealPartner, error) {
	p, err := s.store.getProviderBySlug(ctx, slug)
	if err != nil {
		if isNoRows(err) {
			return nil, ErrProviderNotFound
		}

		return nil, fmt.Errorf("getting provider by slug: %w", err)
	}

	if !p.IsActive {
		return nil, ErrProviderNotFound
	}

	coupons, err := s.store.listActiveCoupons(ctx, p.ID, nil, nil, "newest", MaxPageSize, 0)
	if err != nil {
		return nil, fmt.Errorf("listing provider coupons: %w", err)
	}

	if coupons == nil {
		coupons = []gen.ListActiveCouponsRow{}
	}

	return &DealPartner{
		Provider: DealPartnerProviderView{
			ID: p.ID, Name: p.Name, Slug: p.Slug, Description: p.Description,
			Category: p.Category, LogoMediaID: p.LogoMediaID, BaseURL: p.BaseUrl,
			IsFeatured: p.IsFeatured,
		},
		Coupons: coupons,
	}, nil
}

// ResolveDealClick returns the click-through target for /deals/{slug}/go:
// the coupon's referral_url while the deal is live, otherwise the provider's
// base_url as a soft landing. Returns ErrDealRedirectUnavailable when the
// deal has no target at all (Section 55 Deal Pages).
func (s *Service) ResolveDealClick(ctx context.Context, slug string) (target string, coupon gen.GetCouponBySlugRow, err error) {
	coupon, err = s.ResolveCouponBySlug(ctx, slug)
	if err != nil {
		return "", coupon, err
	}

	live := coupon.Status == string(CouponStatusActive)
	if live && coupon.ValidFrom.Valid && coupon.ValidFrom.Time.After(time.Now()) {
		live = false
	}

	if live && coupon.ExpiresAt.Valid && coupon.ExpiresAt.Time.Before(time.Now()) {
		live = false
	}

	// Write paths validate URL schemes, but rows predating that validation (or
	// written by other paths) may hold non-http(s) targets — re-check at read
	// time so /deals/{slug}/go never emits an exotic-scheme Location (§55).
	if live && coupon.ReferralUrl != nil && *coupon.ReferralUrl != "" &&
		validateOutboundURL("referral_url", coupon.ReferralUrl) == nil {
		return *coupon.ReferralUrl, coupon, nil
	}

	if coupon.ProviderBaseUrl != nil && *coupon.ProviderBaseUrl != "" &&
		validateOutboundURL("base_url", coupon.ProviderBaseUrl) == nil {
		return *coupon.ProviderBaseUrl, coupon, nil
	}

	return "", coupon, ErrDealRedirectUnavailable
}

// ── Coupon Events ───────────────────────────────────────────────────

// RecordCouponEvent is an exported method.
func (s *Service) RecordCouponEvent(ctx context.Context, couponID pgtype.UUID, eventType string, userID, contentID *pgtype.UUID) error {
	var uid, cid pgtype.UUID
	if userID != nil {
		uid = *userID
	}

	if contentID != nil {
		cid = *contentID
	}

	_, err := s.store.createCouponEvent(ctx, gen.CreateCouponEventParams{
		CouponID: couponID, EventType: eventType, UserID: uid, ContentID: cid,
	})
	if err != nil {
		return fmt.Errorf("recording coupon event: %w", err)
	}

	payload := fmt.Sprintf(`{"coupon_id":"%s"}`, couponID.String())
	if err := s.enqueuer.Enqueue(worker.TypeCouponTrackEvents, []byte(payload)); err != nil {
		slog.Warn("failed to enqueue coupon:track_events", "error", err)
	}

	return nil
}

// ── Render Helpers ──────────────────────────────────────────────────

// RenderedCoupon is an exported type.
type RenderedCoupon struct {
	ID             string  `json:"id"`
	Title          string  `json:"title"`
	Code           string  `json:"code"`
	DiscountType   *string `json:"discount_type,omitempty"`
	DiscountValue  *string `json:"discount_value,omitempty"`
	ProviderName   *string `json:"provider_name,omitempty"`
	ProviderSlug   *string `json:"provider_slug,omitempty"`
	ProviderLogoID *string `json:"provider_logo_id,omitempty"`
	ExpiresAt      *string `json:"expires_at,omitempty"`
	IsExpired      bool    `json:"is_expired"`
	ReferralURL    *string `json:"referral_url,omitempty"`
	Status         string  `json:"status"`
}

// ResolveCouponForRender is an exported method.
func (s *Service) ResolveCouponForRender(ctx context.Context, id pgtype.UUID) (*RenderedCoupon, error) {
	r, err := s.store.getCouponForRender(ctx, id)
	if err != nil {
		if isNoRows(err) {
			return nil, ErrCouponNotFound
		}

		return nil, fmt.Errorf("resolving coupon: %w", err)
	}

	isExpired := r.Status != "active"
	if r.ValidFrom.Valid && r.ValidFrom.Time.After(time.Now()) {
		isExpired = true
	}

	if r.ExpiresAt.Valid && r.ExpiresAt.Time.Before(time.Now()) {
		isExpired = true
	}

	return &RenderedCoupon{
		ID: r.ID.String(), Title: r.Title, Code: derefStr(r.Code),
		DiscountType: r.DiscountType, DiscountValue: ptrNumeric(r.DiscountValue),
		ProviderName: r.ProviderName, ProviderSlug: r.ProviderSlug,
		ProviderLogoID: ptrUUID(r.ProviderLogoMediaID), ExpiresAt: ptrTimestamptz(r.ExpiresAt),
		IsExpired: isExpired, ReferralURL: r.ReferralUrl, Status: r.Status,
	}, nil
}

// RenderedAffiliateLink is an exported type.
type RenderedAffiliateLink struct {
	BaseURL       string `json:"base_url"`
	TrackingParam string `json:"tracking_param"`
	TrackingValue string `json:"tracking_value"`
	ResolvedURL   string `json:"resolved_url"`
}

// ResolveAffiliateLinkForRender is an exported method.
func (s *Service) ResolveAffiliateLinkForRender(ctx context.Context, providerID pgtype.UUID, originalURL string) (*RenderedAffiliateLink, error) {
	r, err := s.store.getAffiliateProviderForRender(ctx, providerID)
	if err != nil {
		if isNoRows(err) {
			return nil, ErrProviderNotFound
		}

		return nil, fmt.Errorf("resolving affiliate link: %w", err)
	}

	resolvedURL := appendTrackingParam(originalURL, derefStr(r.TrackingParam), derefStr(r.TrackingValue))

	return &RenderedAffiliateLink{
		BaseURL:       derefStr(r.BaseUrl),
		TrackingParam: derefStr(r.TrackingParam),
		TrackingValue: derefStr(r.TrackingValue),
		ResolvedURL:   resolvedURL,
	}, nil
}

// ResolveAffiliateLinkByURL matches rawURL's host against active providers'
// base_url hosts (exact or subdomain suffix) and returns the tracking-injected
// URL — §125 external tip link monetization. Returns (nil, nil) when no
// provider matches so callers can fall back to the original URL.
func (s *Service) ResolveAffiliateLinkByURL(ctx context.Context, rawURL string) (*RenderedAffiliateLink, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return nil, nil
	}
	host := strings.ToLower(u.Hostname())

	providers, err := s.store.listActiveProvidersForMatch(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing providers for match: %w", err)
	}

	for _, p := range providers {
		pu, perr := url.Parse(derefStr(p.BaseUrl))
		if perr != nil {
			continue
		}
		ph := strings.ToLower(pu.Hostname())
		if ph == "" || (host != ph && !strings.HasSuffix(host, "."+ph)) {
			continue
		}

		return &RenderedAffiliateLink{
			BaseURL:       derefStr(p.BaseUrl),
			TrackingParam: derefStr(p.TrackingParam),
			TrackingValue: derefStr(p.TrackingValue),
			ResolvedURL:   appendTrackingParam(rawURL, derefStr(p.TrackingParam), derefStr(p.TrackingValue)),
		}, nil
	}

	return nil, nil
}

// appendTrackingParam appends ?param=value (& when the URL already carries a
// query). Empty param/value leaves the URL unchanged — shared by the §55
// render-time resolver and the §125 click-time matcher.
func appendTrackingParam(originalURL, param, value string) string {
	if param == "" || value == "" {
		return originalURL
	}
	u, err := url.Parse(originalURL)
	if err != nil {
		return originalURL
	}
	// The platform's value wins — a link already carrying a foreign tag
	// gets it replaced, not appended as a duplicate param.
	q := u.Query()
	q.Set(param, value)
	u.RawQuery = q.Encode()
	return u.String()
}

// ── Helpers ─────────────────────────────────────────────────────────

func paginate(page, pageSize int32) (limit, offset int32) {
	if pageSize <= 0 || pageSize > MaxPageSize {
		pageSize = DefaultPageSize
	}

	if page <= 0 {
		page = 1
	}

	return pageSize, (page - 1) * pageSize
}

func toNullableUUID(u *pgtype.UUID) pgtype.UUID {
	if u == nil {
		return pgtype.UUID{}
	}

	return *u
}

func toNullableNumeric(n *pgtype.Numeric) pgtype.Numeric {
	if n == nil {
		return pgtype.Numeric{}
	}

	return *n
}

func toTimestamptz(t *pgtype.Timestamptz) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}

	return *t
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}

// strPtrOrNil maps an empty string to nil — coupons.code is nullable (§55
// Deal Feed Import: "deal" offers may carry no code).
func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}

	return &s
}

func ptrNumeric(n pgtype.Numeric) *string {
	if !n.Valid {
		return nil
	}

	s := fmt.Sprintf("%v", n)

	return &s
}

func ptrUUID(u pgtype.UUID) *string {
	if !u.Valid {
		return nil
	}

	s := u.String()

	return &s
}

func ptrTimestamptz(t pgtype.Timestamptz) *string {
	if !t.Valid {
		return nil
	}

	s := t.Time.Format(time.RFC3339)

	return &s
}

var _ = errors.New

// ---------------------------------------------------------------------------
// Affiliate commission recording (Section 55 — Author Revenue Sharing)
// ---------------------------------------------------------------------------

// RecordAffiliateCommissionInput is the admin payload for recording an external
// affiliate commission earned from a content's affiliate link.
type RecordAffiliateCommissionInput struct {
	ProviderID         pgtype.UUID
	ContentID          pgtype.UUID
	ExternalCommission float64 // major currency units (e.g. NGN 1500.00)
	EventDescription   *string // optional description of the commission event
}

// RecordAffiliateCommission records an external affiliate commission for a
// content's affiliate link, computes the author's revenue share from the
// provider's author_commission_pct, inserts the commission row, and enqueues
// the affiliate:credit_author_commission task to credit the author's wallet.
//
// The flow (Section 55):
//  1. Look up the content to get the author_id.
//  2. Look up the provider to get author_commission_pct.
//  3. Compute author_share = external_commission * author_commission_pct / 100.
//  4. INSERT into affiliate_content_commissions.
//  5. Enqueue affiliate:credit_author_commission (fire-and-forget per Rule 8).
//
// AUDIT-BE-TASK-001: this is the missing INSERT site that triggers the
// affiliate:credit_author_commission task.
func (s *Service) RecordAffiliateCommission(ctx context.Context, in RecordAffiliateCommissionInput) (gen.AffiliateContentCommission, error) {
	// 1. Look up the content to get the author_id.
	content, err := s.store.read.GetContentByID(ctx,
		in.ContentID,
	)
	if err != nil {
		return gen.AffiliateContentCommission{}, fmt.Errorf("affiliate: content not found: %w", err)
	}

	if !content.AuthorID.Valid {
		return gen.AffiliateContentCommission{}, errors.New("affiliate: content has no author_id")
	}

	// 2. Look up the provider to get author_commission_pct.
	provider, err := s.store.read.GetAffiliateProviderByID(ctx,
		in.ProviderID,
	)
	if err != nil {
		return gen.AffiliateContentCommission{}, fmt.Errorf("affiliate: provider not found: %w", err)
	}

	// 3. Compute the author share. Providers without an explicit
	// author_commission_pct fall back to the platform default —
	// affiliate.author_commission_default (Rule 3) — not zero.
	pctVal, err := provider.AuthorCommissionPct.Float64Value()
	if err != nil || !pctVal.Valid {
		pctVal.Float64 = 25
		if s.settings != nil {
			pctVal.Float64 = s.settings.GetFloatOr(ctx, "affiliate.author_commission_default", 25)
		}
	}

	authorPct := pctVal.Float64
	authorShare := in.ExternalCommission * authorPct / 100.0

	// 4. Insert the commission row.
	commission, err := s.store.write.InsertAffiliateContentCommission(ctx, gen.InsertAffiliateContentCommissionParams{
		ContentID:           in.ContentID,
		ProviderID:          in.ProviderID,
		AuthorUserID:        content.AuthorID,
		ExternalCommission:  numericFromFloat(in.ExternalCommission),
		AuthorShare:         numericFromFloat(authorShare),
		AuthorCommissionPct: numericFromFloat(authorPct),
		EventDescription:    in.EventDescription,
	})
	if err != nil {
		return gen.AffiliateContentCommission{}, fmt.Errorf("affiliate: insert commission: %w", err)
	}

	// 5. Enqueue the credit task (fire-and-forget per Rule 8).
	if s.enqueuer != nil {
		payload, _ := json.Marshal(map[string]string{
			"commission_id": commission.ID.String(),
		})
		if err := s.enqueuer.Enqueue(worker.TypeAffiliateCreditAuthorCommission, payload); err != nil {
			// Non-fatal — the commission row is recorded. The admin can
			// re-trigger crediting via the pending commissions list.
			slog.Error("affiliate: failed to enqueue credit_author_commission",
				"commission_id", commission.ID.String(), "error", err)
		} else {
			slog.Info("affiliate: recorded commission + enqueued credit task",
				"commission_id", commission.ID.String(),
				"author_user_id", content.AuthorID.String(),
				"author_share", authorShare, "author_pct", authorPct)
		}
	}

	return commission, nil
}

// numericFromFloat converts a float64 to pgtype.Numeric.
func numericFromFloat(f float64) pgtype.Numeric {
	n := pgtype.Numeric{}
	_ = n.Scan(fmt.Sprintf("%.2f", f))

	return n
}

// ── Org Deal Submissions (Section 55 Deals Redesign) ────────────────

// SubmitDealInput is the payload for POST /organizations/{id}/deals —
// provider_id/status/is_verified are server-controlled for org submissions.
type SubmitDealInput = CreateCouponInput

// SubmitOrgDeal creates a pending coupon under the organization's own
// affiliate provider (auto-created from the org on first submission).
// Ref: japaconnect-engineering/sections/55-coupons-external-affiliates.md.
func (s *Service) SubmitOrgDeal(ctx context.Context, org gen.Organization, userID pgtype.UUID, input SubmitDealInput) (gen.CreateCouponRow, error) {
	normalizeCouponInput(&input)
	input.Title = strings.TrimSpace(input.Title)
	if err := validateCouponDetails(input.Details); err != nil {
		return gen.CreateCouponRow{}, err
	}

	if err := validateOutboundURL("terms_url", input.TermsURL); err != nil {
		return gen.CreateCouponRow{}, err
	}

	if err := validateOutboundURL("referral_url", input.ReferralURL); err != nil {
		return gen.CreateCouponRow{}, err
	}

	provider, err := s.providerForOrg(ctx, org)
	if err != nil {
		return gen.CreateCouponRow{}, err
	}

	slug, err := s.resolveCouponSlug(ctx, input.Slug, input.Title, pgtype.UUID{})
	if err != nil {
		return gen.CreateCouponRow{}, err
	}

	c, err := s.store.createCoupon(ctx, gen.CreateCouponParams{
		ProviderID: provider.ID, CouponType: string(CouponTypeExternal),
		Title: input.Title, Slug: slug, Description: input.Description,
		Code: strPtrOrNil(input.Code), DiscountType: input.DiscountType,
		DiscountValue: toNullableNumeric(input.DiscountValue), Currency: input.Currency,
		TermsUrl: input.TermsURL, ReferralUrl: input.ReferralURL,
		IsVerified: false, Status: string(CouponStatusPending),
		ValidFrom: toTimestamptz(input.ValidFrom), ExpiresAt: toTimestamptz(input.ExpiresAt),
		Details: detailsParam(input.Details), CreatedBy: userID,
	})
	if err != nil {
		return gen.CreateCouponRow{}, mapCouponWriteErr(err)
	}

	s.invalidateCouponCaches(ctx, c.ID, c.Slug)

	return c, nil
}

// providerForOrg returns the org's affiliate provider, creating it from the
// org's public profile on first use. affiliate_providers.slug is unique, so
// collisions suffix -2/-3… like resolveCouponSlug.
func (s *Service) providerForOrg(ctx context.Context, org gen.Organization) (gen.AffiliateProvider, error) {
	p, err := s.store.getProviderByOrgID(ctx, org.ID)
	if err == nil {
		return p, nil
	}

	if !isNoRows(err) {
		return gen.AffiliateProvider{}, fmt.Errorf("getting org provider: %w", err)
	}

	base := content.Slugify(org.Slug)
	if base == "" {
		base = content.Slugify(org.Name)
	}

	if base == "" {
		// Slugify can yield "" for a slug/name made entirely of non-ASCII or
		// punctuation — refuse rather than create a provider with slug "".
		return gen.AffiliateProvider{}, fmt.Errorf("organization %s has no slugifiable slug or name", org.ID.String())
	}

	for i := range maxCouponSlugAttempts {
		candidate := base
		if i > 0 {
			candidate = slugpkg.WithSuffix(base, i+1)
		}

		if _, err := s.store.getProviderBySlug(ctx, candidate); err == nil {
			continue
		} else if !isNoRows(err) {
			return gen.AffiliateProvider{}, fmt.Errorf("checking provider slug: %w", err)
		}
		// Inactive until the org's first deal is approved — /deals/partners
		// and /deal/{provider} only expose active providers, so unvetted org
		// branding never goes public at submission time (§55). Activated in
		// UpdateCoupon via activateOrgProvider.
		p, err := s.store.createProvider(ctx, gen.CreateAffiliateProviderParams{
			Name: org.Name, Slug: candidate, Description: org.Description,
			ProviderType: string(ProviderTypeBoth), BaseUrl: httpURLOrNil(org.WebsiteUrl),
			LogoMediaID: org.LogoMediaID, IsActive: false,
			OrganizationID: org.ID,
		})
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				// idx_affiliate_providers_org means a concurrent submission
				// already created this org's provider — re-check on the
				// writer pool (the winner committed on the primary; a read
				// replica could lag) and return it (§55).
				if existing, ferr := s.store.getProviderByOrgIDForWrite(ctx, org.ID); ferr == nil {
					return existing, nil
				}
				// Only a slug-key race retries the next suffix; any other
				// unique constraint is a real failure.
				if pgErr.ConstraintName == "affiliate_providers_slug_key" {
					continue
				}
			}

			return gen.AffiliateProvider{}, fmt.Errorf("creating org provider: %w", err)
		}

		return p, nil
	}

	return gen.AffiliateProvider{}, fmt.Errorf("could not find unique provider slug after %d attempts", maxCouponSlugAttempts)
}

// activateOrgProvider flips an organization-linked provider to active once a
// deal under it is approved (§55 Deals Redesign — org providers start
// inactive). UpdateAffiliateProvider is a full-column overwrite, so every
// existing field is passed back unchanged except is_active. Best-effort: the
// coupon update already committed, so failures are logged, not returned.
func (s *Service) activateOrgProvider(ctx context.Context, providerID pgtype.UUID) {
	p, err := s.store.getProviderByID(ctx, providerID)
	if err != nil {
		slog.Warn("coupons: failed to load provider for org activation",
			"provider_id", providerID.String(), "error", err)
		return
	}

	if !p.OrganizationID.Valid || p.IsActive {
		return
	}

	if _, err := s.store.updateProvider(ctx, gen.UpdateAffiliateProviderParams{
		ID: p.ID, Name: p.Name, Description: p.Description,
		ProviderType: p.ProviderType, LogoMediaID: p.LogoMediaID,
		BaseUrl: p.BaseUrl, TrackingParam: p.TrackingParam, TrackingValue: p.TrackingValue,
		CommissionRate: p.CommissionRate, IsActive: true, IsFeatured: p.IsFeatured,
		Category: p.Category,
	}); err != nil {
		slog.Warn("coupons: failed to activate org provider",
			"provider_id", providerID.String(), "error", err)
		return
	}

	// The provider now renders in /deals/partners — flush coupon caches.
	s.flushProviderCouponCaches(ctx)
}

// ListOrgDeals lists an org's coupons in all statuses (submissions view).
func (s *Service) ListOrgDeals(ctx context.Context, orgID pgtype.UUID, page, pageSize int32) ([]gen.ListCouponsByOrganizationRow, error) {
	limit, offset := paginate(page, pageSize)
	return s.store.listCouponsByOrganization(ctx, orgID, limit, offset)
}

// ListDealPartners returns active providers for GET /deals/partners. The
// index is capped at MaxPageSize rows (default when pageSize is unset or
// out of range) — partners are a small directory, not a paginated list.
func (s *Service) ListDealPartners(ctx context.Context, pageSize int32) ([]DealPartnerRef, error) {
	if pageSize <= 0 || pageSize > MaxPageSize {
		pageSize = MaxPageSize
	}

	rows, err := s.store.listActiveDealPartners(ctx, pageSize)
	if err != nil {
		return nil, err
	}

	refs := make([]DealPartnerRef, 0, len(rows))
	for _, r := range rows {
		refs = append(refs, DealPartnerRef{
			ID: r.ID, Name: r.Name, Slug: r.Slug, Description: r.Description,
			Category: r.Category, LogoMediaID: r.LogoMediaID, BaseURL: r.BaseUrl,
			IsFeatured: r.IsFeatured, OrganizationID: r.OrganizationID,
		})
	}

	return refs, nil
}
