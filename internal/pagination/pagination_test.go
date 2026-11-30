package pagination

import (
	"net/http/httptest"
	"testing"
)

func parse(query string) Params {
	r := httptest.NewRequest("GET", "/x?"+query, nil)
	return Parse(r, 20, 100)
}

func TestDefaults(t *testing.T) {
	p := parse("")
	if p.Page != 1 || p.PageSize != 20 || p.Offset != 0 {
		t.Fatalf("defaults: %+v", p)
	}
}

func TestPageDriven(t *testing.T) {
	p := parse("page=3&page_size=25")
	if p.Page != 3 || p.PageSize != 25 || p.Offset != 50 {
		t.Fatalf("page-driven: %+v", p)
	}
}

func TestExplicitOffsetWins(t *testing.T) {
	p := parse("page=5&page_size=10&page_offset=30")
	if p.Offset != 30 || p.Page != 4 {
		t.Fatalf("offset should win and derive page=4: %+v", p)
	}
}

func TestAliases(t *testing.T) {
	for _, q := range []string{"limit=50", "per_page=50"} {
		if p := parse(q); p.PageSize != 50 {
			t.Fatalf("alias %q: size %d", q, p.PageSize)
		}
	}
	// canonical wins over alias when both present
	if p := parse("page_size=30&per_page=50"); p.PageSize != 30 {
		t.Fatalf("precedence: %+v", p)
	}
}

func TestZeroIndexedRejected(t *testing.T) {
	// page=0 must clamp to page 1 — 0-indexing is forbidden
	p := parse("page=0&page_size=10")
	if p.Page != 1 || p.Offset != 0 {
		t.Fatalf("page=0 must clamp to 1: %+v", p)
	}
}

func TestSizeClamps(t *testing.T) {
	if p := parse("page_size=500"); p.PageSize != 100 {
		t.Fatalf("max clamp: %+v", p)
	}
	if p := parse("page_size=0"); p.PageSize != 20 {
		t.Fatalf("zero size falls back to default: %+v", p)
	}
}

func TestMetaEnvelope(t *testing.T) {
	p := parse("page=2&page_size=10")
	m := p.Meta(95)
	if m["total"].(int64) != 95 || m["total_pages"].(int64) != 10 || m["page"].(int32) != 2 {
		t.Fatalf("meta: %+v", m)
	}
	// empty set: 1 page, not 0
	if m := p.Meta(0); m["total_pages"].(int64) != 1 {
		t.Fatalf("empty meta: %+v", m)
	}
}

func TestOverflowSafe(t *testing.T) {
	p := parse("page=999999999&page_size=100")
	if p.Offset < 0 {
		t.Fatalf("offset overflowed negative: %+v", p)
	}
}
