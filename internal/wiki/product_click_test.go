package wiki

import (
	"testing"

	"github.com/jedafe/japa/internal/db/gen"
)

func strptr(s string) *string { return &s }

func TestProductProviderDestinationPrefersOfferThenBaseThenProduct(t *testing.T) {
	row := gen.GetProductProviderClickTargetRow{OfferUrl: strptr("https://offer.example/x"), BaseUrl: strptr("https://provider.example"), ProductWebsiteUrl: strptr("https://product.example")}
	if got := productProviderDestination(row); got != "https://offer.example/x" {
		t.Fatalf("offer precedence: %q", got)
	}
	row.OfferUrl = strptr("javascript:alert(1)")
	if got := productProviderDestination(row); got != "https://provider.example" {
		t.Fatalf("base fallback: %q", got)
	}
	row.BaseUrl = nil
	if got := productProviderDestination(row); got != "https://product.example" {
		t.Fatalf("product fallback: %q", got)
	}
}

func TestAppendProviderTracking(t *testing.T) {
	got := appendProviderTracking("https://provider.example/path?a=1", "aff", "jc")
	if got != "https://provider.example/path?a=1&aff=jc" {
		t.Fatalf("unexpected url: %q", got)
	}
	got = appendProviderTracking("https://provider.example/path?aff=foreign", "aff", "jc")
	if got != "https://provider.example/path?aff=jc" {
		t.Fatalf("platform tracking must replace stale/foreign tracking: %q", got)
	}
}
