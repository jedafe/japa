package email

import (
	_ "embed"
	"encoding/json"
	"sync"
)

// StockTemplate is the embedded stock content for one seeded email_templates
// row — the canonical design a reset restores.
// Ref: adr/ADR-055-email-templates.md (reset restores embedded stock templates).
type StockTemplate struct {
	Slug          string `json:"slug"`
	Type          string `json:"type"`
	Name          string `json:"name"`
	Subject       string `json:"subject"`
	HTMLBody      string `json:"html_body"`
	PlainTextBody string `json:"plain_text_body"`
}

// stockJSON is generated from the same source as the email_templates seed
// migrations — it was extracted from a freshly migrated database so the
// embedded content is exactly what migrations seed. When a future migration
// refreshes the stock design, regenerate this file in the same commit.
//
//go:embed stock.json
var stockJSON []byte

var (
	stockOnce     sync.Once
	stockBySlug   map[string]StockTemplate
	stockParseErr error
)

func loadStock() {
	var rows []StockTemplate
	if err := json.Unmarshal(stockJSON, &rows); err != nil {
		stockParseErr = err
		return
	}

	stockBySlug = make(map[string]StockTemplate, len(rows))
	for _, row := range rows {
		stockBySlug[row.Slug] = row
	}
}

// LookupStockTemplate returns the embedded stock content for a seeded
// template slug. ok is false when the slug is not part of the stock catalog.
func LookupStockTemplate(slug string) (StockTemplate, bool) {
	stockOnce.Do(loadStock)
	row, ok := stockBySlug[slug]

	return row, ok
}

// StockTemplateError reports a corrupt embedded catalog — a build-time
// invariant violation, not a runtime condition callers should handle.
func StockTemplateError() error {
	stockOnce.Do(loadStock)

	return stockParseErr
}
