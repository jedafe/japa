package wiki

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/clientip"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/slugredirect"
	"github.com/jedafe/japa/internal/valkey"
	"github.com/jedafe/japa/internal/worker"
)

// productProviderDestination chooses the most specific safe outbound target:
// product-specific offer URL, then provider base URL, then the product's own
// website. Only absolute http(s) URLs may leave the platform (ADR-142).
func productProviderDestination(target gen.GetProductProviderClickTargetRow) string {
	candidates := []*string{target.OfferUrl, target.BaseUrl, target.ProductWebsiteUrl}
	for _, candidate := range candidates {
		if candidate == nil {
			continue
		}
		raw := strings.TrimSpace(*candidate)
		if raw == "" {
			continue
		}
		if u, err := url.Parse(raw); err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
			return raw
		}
	}
	return ""
}

// appendProviderTracking injects the provider's click-time tracking pair.
func appendProviderTracking(rawURL, param, value string) string {
	if param == "" || value == "" {
		return rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	// The platform's configured tracking value wins — an offer URL already
	// carrying a foreign/stale tag is rewritten, matching coupon resolution.
	q := u.Query()
	q.Set(param, value)
	u.RawQuery = q.Encode()
	return u.String()
}

func sha256HexProductClick(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// resolveReviewAttribution accepts content_id only when it is a published
// review for the same product. Forged/stale ids degrade to platform attribution.
func (h *Handlers) resolveReviewAttribution(ctx context.Context, target gen.GetProductProviderClickTargetRow, raw string) (pgtype.UUID, pgtype.UUID) {
	var zero pgtype.UUID
	if raw == "" {
		return zero, zero
	}
	var contentID pgtype.UUID
	if err := contentID.Scan(raw); err != nil {
		return zero, zero
	}
	row, err := h.service.store.read.GetPublishedReviewAttribution(ctx, gen.GetPublishedReviewAttributionParams{
		ContentID:   contentID,
		ProductID:   target.ProductID.String(),
		ProductSlug: target.ProductSlug,
		ProviderID:  target.ProviderID.String(),
	})
	if err != nil {
		return zero, zero
	}
	return row.ID, row.AuthorID
}

// enqueueProviderClick fire-and-forgets the pre-hashed click payload. Redirect
// latency must never depend on the analytics write (Rule 8 / ADR-142).
func (h *Handlers) enqueueProviderClick(ctx context.Context, target gen.GetProductProviderClickTargetRow, contentID, authorID pgtype.UUID, destination, ipHash, uaHash, referrer string) {
	if h.service.enqueuer == nil {
		return
	}
	payload := map[string]string{
		"product_id":      target.ProductID.String(),
		"provider_id":     target.ProviderID.String(),
		"destination_url": destination,
		"ip_hash":         ipHash,
		"ua_hash":         uaHash,
		"referrer_url":    referrer,
	}
	if contentID.Valid {
		payload["content_id"] = contentID.String()
	}
	if authorID.Valid {
		payload["author_user_id"] = authorID.String()
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	if err := h.service.enqueuer.Enqueue(worker.TypeAffiliateRecordProviderClick, raw); err != nil {
		slog.Warn("product provider click enqueue failed", "product_id", target.ProductID.String(), "provider_id", target.ProviderID.String(), "error", err)
	}
}

// HandleProductProviderGo serves GET /products/{slug}/providers/{provider_id}/go.
// It is the public click-through boundary for product CTAs: validate target,
// dedupe one-hour repeat clicks, enqueue the hashed click event, apply provider
// tracking at click time, and 302. Analytics failures never strand the user.
func (h *Handlers) HandleProductProviderGo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var providerID pgtype.UUID
	if err := providerID.Scan(chi.URLParam(r, "provider_id")); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_provider_id", "Invalid provider id")
		return
	}
	requestedSlug := chi.URLParam(r, "slug")
	target, err := h.service.store.read.GetProductProviderClickTarget(ctx, gen.GetProductProviderClickTargetParams{
		Slug: requestedSlug, ProviderID: providerID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Reviews denormalize the slug at write time for rendering. Resolve a
		// rename chain before giving up so those published CTAs survive renames.
		if renamed, ok := slugredirect.Resolve(ctx, h.service.store.read, "product", requestedSlug); ok && renamed != requestedSlug {
			target, err = h.service.store.read.GetProductProviderClickTarget(ctx, gen.GetProductProviderClickTargetParams{
				Slug: renamed, ProviderID: providerID,
			})
		}
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errpkg.WriteError(w, http.StatusNotFound, "product_provider_not_found", "Product provider not found")
			return
		}
		slog.Error("products: provider click target failed", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "lookup_failed", "Failed to resolve provider")
		return
	}

	destination := productProviderDestination(target)
	if destination == "" {
		errpkg.WriteError(w, http.StatusUnprocessableEntity, "missing_destination", "No safe provider destination is configured")
		return
	}
	if target.ProviderIsActive && target.TrackingParam != nil && target.TrackingValue != nil {
		destination = appendProviderTracking(destination, strings.TrimSpace(*target.TrackingParam), strings.TrimSpace(*target.TrackingValue))
	}

	contentID, authorID := h.resolveReviewAttribution(ctx, target, r.URL.Query().Get("content_id"))
	ipHash := sha256HexProductClick(clientip.FromRequest(r))
	uaHash := sha256HexProductClick(r.Header.Get("User-Agent"))

	fresh := true
	if h.service.vk != nil {
		key := valkey.MustKey("product_provider_click_dedup:%s:%s:%s:%s",
			target.ProductID.String(), target.ProviderID.String(), ipHash, time.Now().UTC().Format("2006-01-02-15"))
		if ok, derr := h.service.vk.SetNX(ctx, key, "1", time.Hour).Result(); derr == nil {
			fresh = ok
		} else {
			slog.Warn("product provider click dedup failed", "error", derr)
		}
	}
	if fresh {
		h.enqueueProviderClick(ctx, target, contentID, authorID, destination, ipHash, uaHash, r.Referer())
	}

	// Click-through redirects must reach the server on every click; otherwise
	// a heuristic browser/proxy cache can suppress later attribution events.
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, destination, http.StatusFound)
}
