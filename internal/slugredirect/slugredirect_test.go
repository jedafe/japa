package slugredirect

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jedafe/japa/internal/db/gen"
)

type fakeQuerier struct {
	edges map[string]string
}

func (f *fakeQuerier) GetSlugRedirect(_ context.Context, p gen.GetSlugRedirectParams) (gen.SlugHistory, error) {
	if next, ok := f.edges[p.OldSlug]; ok {
		return gen.SlugHistory{NewSlug: next}, nil
	}
	return gen.SlugHistory{}, pgx.ErrNoRows
}

func TestResolveFollowsChain(t *testing.T) {
	q := &fakeQuerier{edges: map[string]string{"old": "middle", "middle": "new"}}
	got, ok := Resolve(context.Background(), q, "space", "old")
	if !ok || got != "new" {
		t.Fatalf("Resolve() = %q, %v; want new, true", got, ok)
	}
}

func TestResolveStopsOnCycle(t *testing.T) {
	q := &fakeQuerier{edges: map[string]string{"a": "b", "b": "a"}}
	got, ok := Resolve(context.Background(), q, "space", "a")
	if !ok || got != "a" {
		t.Fatalf("Resolve() = %q, %v; want cyclic target a, true", got, ok)
	}
}
