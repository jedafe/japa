// Package pagination implements the unified list-pagination dialect from
// conventions/api-response-format.md (2026-11-30): every endpoint parses
// ?page= (1-indexed) + ?page_size=, explicit ?page_offset= wins when both
// are present, and ?limit=/?per_page= are tolerated aliases of page_size.
// 0-indexed page numbering is forbidden platform-wide — handlers must not
// implement their own parsing.
//
// Ref: japaconnect-engineering/conventions/api-response-format.md
package pagination

import (
	"net/http"
	"strconv"
)

// Params is the normalized pagination triple. Page is always 1-indexed
// and consistent with Offset (offset = (page-1)*size when page-driven;
// page = offset/size+1 when offset-driven).
type Params struct {
	Page     int32
	PageSize int32
	Offset   int32
}

// firstNonEmpty returns the first query key present with a non-empty value.
func firstNonEmpty(r *http.Request, keys ...string) string {
	q := r.URL.Query()
	for _, k := range keys {
		if v := q.Get(k); v != "" {
			return v
		}
	}
	return ""
}

// Parse extracts the pagination triple. defaultSize applies when no size
// param is present; sizes are clamped to [1, maxSize]. page_offset is
// clamped at zero; page is clamped to a minimum of 1 — negative or zero
// input never produces negative offsets.
func Parse(r *http.Request, defaultSize, maxSize int32) Params {
	size := defaultSize
	if s := firstNonEmpty(r, "page_size", "limit", "per_page"); s != "" {
		if n, err := strconv.ParseInt(s, 10, 32); err == nil {
			size = int32(n) // #nosec G115 -- clamped below
		}
	}
	if size < 1 {
		size = defaultSize
	}
	if maxSize > 0 && size > maxSize {
		size = maxSize
	}

	var offset int32
	explicitOffset := false
	if s := r.URL.Query().Get("page_offset"); s != "" {
		if n, err := strconv.ParseInt(s, 10, 32); err == nil && n >= 0 {
			offset = int32(min(n, 1<<30)) // #nosec G115 -- bounded above
			explicitOffset = true
		}
	}

	page := int32(1)
	if explicitOffset {
		if size > 0 {
			page = offset/size + 1
		}
		return Params{Page: page, PageSize: size, Offset: offset}
	}

	if s := r.URL.Query().Get("page"); s != "" {
		if n, err := strconv.ParseInt(s, 10, 32); err == nil && n > 0 {
			page = int32(min(n, int64(1<<30)/int64(size)+1)) // #nosec G115 -- bounded; keeps (page-1)*size in int32 range
		}
	}
	offset = (page - 1) * size
	return Params{Page: page, PageSize: size, Offset: offset}
}

// Meta renders the standard admin/needs-totals envelope sibling:
// { "page", "page_size", "total", "total_pages" }. total_pages bottoms
// out at 1 — an empty result set is page 1 of 1, not page 1 of 0.
func (p Params) Meta(total int64) map[string]any {
	totalPages := int64(1)
	if p.PageSize > 0 {
		totalPages = (total + int64(p.PageSize) - 1) / int64(p.PageSize)
		if totalPages < 1 {
			totalPages = 1
		}
	}
	return map[string]any{
		"page":        p.Page,
		"page_size":   p.PageSize,
		"total":       total,
		"total_pages": totalPages,
	}
}
