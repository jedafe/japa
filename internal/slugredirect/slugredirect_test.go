package slugredirect

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jedafe/japa/internal/db/gen"
)

type fakeQuerier struct {
	edges     map[string]string
	lastParam gen.GetSlugRedirectParams
}

func (f *fakeQuerier) GetSlugRedirect(_ context.Context, p gen.GetSlugRedirectParams) (gen.GetSlugRedirectRow, error) {
	f.lastParam = p
	if next, ok := f.edges[p.OldSlug]; ok {
		return gen.GetSlugRedirectRow{NewSlug: next}, nil
	}
	return gen.GetSlugRedirectRow{}, pgx.ErrNoRows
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

func TestResolveScopedPassesScopeKey(t *testing.T) {
	q := &fakeQuerier{edges: map[string]string{"old": "new"}}
	if _, ok := ResolveScoped(context.Background(), q, "visa_route", "old", "destination_space=abc"); !ok {
		t.Fatal("ResolveScoped did not resolve")
	}
	if q.lastParam.ScopeKey == nil || *q.lastParam.ScopeKey != "destination_space=abc" {
		t.Fatalf("scope key = %#v", q.lastParam.ScopeKey)
	}
}
