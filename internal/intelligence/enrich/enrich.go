// Package enrich implements the reverse-enrichment backfill
// (spec .jeos/specs/2026-12-20-intel-enrichment-backfill): walking existing
// domain rows that were born outside the intel pipeline (hand-created or
// seeded, intel_record_id NULL) and filling their EMPTY structured fields
// from their official source content through the real extraction machinery.
//
// The merge is fill-empty-only by contract: already-filled columns join the
// editorial_overrides skip-list before params are built, so the update can
// never overwrite human or prior content — it only fills blanks. Fetch and
// extraction reuse the pipeline's own guards (textprep soft-404/extractable
// checks) and the extractor+schema registry verbatim.
package enrich

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jedafe/japa/internal/intelligence/extractor"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/fetcher"
	"github.com/jedafe/japa/internal/intelligence/textprep"
)

// Outcome statuses — machine-stable, the run report's vocabulary.
const (
	StatusEnriched       = "enriched"
	StatusNoop           = "noop" // extraction produced nothing fillable
	StatusNoSource       = "no-source"
	StatusFetchFailed    = "fetch-failed"
	StatusSoft404        = "soft-404"
	StatusNoText         = "no-extractable-text"
	StatusExtractFailed  = "extract-failed"
	StatusValidateFailed = "validate-failed"
	StatusUpdateFailed   = "update-failed"
	StatusDryRun         = "dry-run"
)

// RowOutcome is one row's audit line in the run report.
type RowOutcome struct {
	Type       string   `json:"type"`
	ID         string   `json:"id"`
	Label      string   `json:"label"`
	SourceURL  string   `json:"source_url,omitempty"`
	Status     string   `json:"status"`
	Filled     []string `json:"filled,omitempty"`
	WouldFill  []string `json:"would_fill,omitempty"`
	Error      string   `json:"error,omitempty"`
	DurationMs int64    `json:"duration_ms"`
}

// ExtractorPort is the extraction dependency subset — the concrete
// *extractor.Extractor satisfies it; tests substitute a fake.
type ExtractorPort interface {
	Extract(ctx context.Context, schema schemas.EntitySchema, sourceURL, sourceType, sourceText string) (extractor.ExtractResult, error)
}

// httpGet is the fetch dependency — the production wiring uses
// fetcher.NewSafeClient (SSRF-guarded); tests substitute a stub.
type httpGet interface {
	Do(req *http.Request) (*http.Response, error)
}

// Enricher runs the fetch→extract→fill pipeline per row. It is deliberately
// sequential and caller-paced: extraction is minute-scale work on bounded
// provider windows.
type Enricher struct {
	extractor ExtractorPort
	client    httpGet
	maxChars  int
	fetchTO   time.Duration
}

// New wires an Enricher with the safe HTTP client and default text budget.
func New(ext ExtractorPort) *Enricher {
	return &Enricher{
		extractor: ext,
		client:    fetcher.NewSafeClient(60*time.Second, 20<<20),
		maxChars:  textprep.DefaultMaxSourceChars,
		fetchTO:   60 * time.Second,
	}
}

// newForTest swaps the HTTP client.
func newForTest(ext ExtractorPort, client httpGet) *Enricher {
	e := New(ext)
	e.client = client
	return e
}

// fetchSource retrieves the URL and returns the extraction-ready text,
// applying the pipeline's own quality gates. The error string is a status
// constant for the soft-failure shapes (soft-404/no-text), nil error with
// empty text never occurs — callers branch on status first.
func (e *Enricher) fetchSource(ctx context.Context, url string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", StatusFetchFailed, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", "JapaConnect-Enrichment/1.0 (+https://japa.to)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,text/plain;q=0.8")

	resp, err := e.client.Do(req)
	if err != nil {
		return "", StatusFetchFailed, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return "", StatusFetchFailed, fmt.Errorf("http %d", resp.StatusCode)
	}

	body, err := io.ReadAll(fetcher.NewMaxBodyReader(resp.Body, 20<<20))
	if err != nil {
		return "", StatusFetchFailed, fmt.Errorf("read body: %w", err)
	}

	raw := string(body)
	contentType := resp.Header.Get("Content-Type")
	if textprep.IsSoft404(raw, contentType, resp.StatusCode) {
		return "", StatusSoft404, fmt.Errorf("soft-404 error page")
	}
	if !textprep.HasExtractableText(raw, contentType) {
		return "", StatusNoText, fmt.Errorf("no extractable text")
	}
	return textprep.SourceText(raw, contentType, e.maxChars), "", nil
}

// extract runs the extraction dependency for the entity type.
func (e *Enricher) extract(ctx context.Context, entityType, sourceURL, sourceText string) (extractor.Extraction, string, error) {
	schema, ok := schemas.ForEntityType(entityType)
	if !ok {
		return nil, StatusExtractFailed, fmt.Errorf("no schema registered for entity type %q", entityType)
	}
	res, err := e.extractor.Extract(ctx, schema, sourceURL, "static_html", sourceText)
	if err != nil {
		return nil, StatusExtractFailed, err
	}
	if len(res.Errors) > 0 {
		return res.Extraction, StatusValidateFailed, fmt.Errorf("validation: %v", res.Errors)
	}
	return res.Extraction, "", nil
}

// logline emits one structured run-report line.
func logline(o RowOutcome) {
	args := []any{
		"type", o.Type, "id", o.ID, "status", o.Status, "ms", o.DurationMs,
	}
	if len(o.Filled) > 0 {
		args = append(args, "filled", o.Filled)
	}
	if len(o.WouldFill) > 0 {
		args = append(args, "would_fill", o.WouldFill)
	}
	if o.Error != "" {
		args = append(args, "error", o.Error)
	}
	slog.Info("enrich: row", args...)
}
