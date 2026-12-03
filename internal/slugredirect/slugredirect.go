// Package slugredirect provides the shared slug_history chain resolver used
// by every public entity with a mutable URL slug.
package slugredirect

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jedafe/japa/internal/db/gen"
)

type Querier interface {
	GetSlugRedirect(context.Context, gen.GetSlugRedirectParams) (gen.SlugHistory, error)
}

// Resolve follows bounded rename chains with cycle protection. The returned
// slug is the newest reachable target.
func Resolve(ctx context.Context, q Querier, entityType, oldSlug string) (string, bool) {
	current := oldSlug
	seen := map[string]bool{strings.ToLower(current): true}
	latest := ""

	for range 10 {
		history, err := q.GetSlugRedirect(ctx, gen.GetSlugRedirectParams{
			EntityType: entityType,
			OldSlug:    current,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return latest, latest != ""
			}
			return "", false
		}

		latest = history.NewSlug
		key := strings.ToLower(latest)
		if key == "" || seen[key] {
			return latest, true
		}
		seen[key] = true
		current = latest
	}

	return latest, latest != ""
}
