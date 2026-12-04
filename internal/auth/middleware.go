package auth

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgtype"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/valkey-io/valkey-go/valkeycompat"
)

// UserContextKey is the context key for the authenticated user.
type contextKey struct{ name string }

// UserContextKey is the user context key.
var UserContextKey = contextKey{"user"}

// AuthenticatedUser holds the user info extracted from a validated JWT.
type AuthenticatedUser struct {
	UserID pgtype.UUID

	SessionID string // JTI from the JWT; used as a session-scoped cache key
}

// FromContext extracts the AuthenticatedUser from the request context.
func FromContext(ctx context.Context) *AuthenticatedUser {
	u, _ := ctx.Value(UserContextKey).(*AuthenticatedUser)
	return u
}

// EffectiveUserHook may replace the authenticated identity before it is
// written to the request context. The impersonation subsystem registers one
// (Section 46 identity injection): route-level RequireAuth re-validates the
// token on every protected endpoint and would otherwise overwrite an identity
// swap applied by upstream middleware — applying the hook at the point of
// validation makes the injected identity survive every re-validation.
type EffectiveUserHook func(ctx context.Context, path string, user *AuthenticatedUser) *AuthenticatedUser

var effectiveUserHook atomic.Value // stores EffectiveUserHook

// SetEffectiveUserHook registers the process-wide hook. Called once at server
// startup; nil disables the hook.
func SetEffectiveUserHook(h EffectiveUserHook) {
	if h == nil {
		effectiveUserHook = atomic.Value{}
		return
	}
	effectiveUserHook.Store(h)
}

func applyEffectiveUserHook(ctx context.Context, path string, user *AuthenticatedUser) *AuthenticatedUser {
	if h, ok := effectiveUserHook.Load().(EffectiveUserHook); ok && h != nil {
		if replaced := h(ctx, path, user); replaced != nil {
			return replaced
		}
	}
	return user
}

// RequireAuth is middleware that requires a valid Bearer token.
// It validates the JWT, checks if the JTI has been revoked via Valkey,
// and stores the AuthenticatedUser in context.
// Returns 401 if no token, invalid token, wrong scheme, or revoked token.
func RequireAuth(kr *KeyRotation, vkClient valkeycompat.Cmdable) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				errpkg.WriteError(w, http.StatusUnauthorized, "missing_token", "Authorization header is required")
				return
			}

			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
				errpkg.WriteError(w, http.StatusUnauthorized, "invalid_auth_scheme", "Expected: Bearer <token>")
				return
			}

			claims, err := kr.ValidateAccessToken(parts[1])
			if err != nil {
				errpkg.WriteError(w, http.StatusUnauthorized, "invalid_token", "Token is invalid or expired")
				return
			}

			// Check if this specific token has been revoked.
			if IsTokenRevoked(r.Context(), claims.JTI, vkClient) {
				errpkg.WriteError(w, http.StatusUnauthorized, "token_revoked", "Token has been revoked")
				return
			}

			var userID pgtype.UUID
			if err := userID.Scan(claims.UserID); err != nil {
				errpkg.WriteError(w, http.StatusUnauthorized, "invalid_token", "Token contains invalid user ID")
				return
			}

			var ()

			if err := (error)(nil); err != nil {
				errpkg.WriteError(w, http.StatusUnauthorized, "invalid_token", "Token contains invalid platform ID")
				return
			}

			user := &AuthenticatedUser{
				UserID: userID,

				SessionID: claims.JTI,
			}

			user = applyEffectiveUserHook(r.Context(), r.URL.Path, user)

			ctx := context.WithValue(r.Context(), UserContextKey, user)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// OptionalAuth is middleware that validates a Bearer token if present
// but does not require it. Useful for endpoints that show different
// content for authenticated vs anonymous users. Also checks JTI
// revocation if a Valkey client is provided.
func OptionalAuth(kr *KeyRotation, vkClient valkeycompat.Cmdable) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				next.ServeHTTP(w, r)
				return
			}

			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
				next.ServeHTTP(w, r)
				return
			}

			claims, err := kr.ValidateAccessToken(parts[1])
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}

			// Check if this specific token has been revoked.
			if IsTokenRevoked(r.Context(), claims.JTI, vkClient) {
				next.ServeHTTP(w, r)
				return
			}

			var userID pgtype.UUID
			if err := userID.Scan(claims.UserID); err != nil {
				next.ServeHTTP(w, r)
				return
			}

			var ()

			if err := (error)(nil); err != nil {
				next.ServeHTTP(w, r)
				return
			}

			user := &AuthenticatedUser{
				UserID: userID,

				SessionID: claims.JTI,
			}

			user = applyEffectiveUserHook(r.Context(), r.URL.Path, user)

			ctx := context.WithValue(r.Context(), UserContextKey, user)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
