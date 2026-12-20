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
	"strings"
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
	StatusAmbiguous      = "ambiguous"      // multi-record page, no unique identity match
	StatusTitleMismatch  = "title-mismatch" // extraction proved nothing about THIS row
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
	Warnings   []string `json:"warnings,omitempty"`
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

// titleKeys maps entity type to the extraction field carrying the record's
// display name — the identity anchor for multi-record disambiguation.
var titleKeys = map[string]string{
	schemas.EntityTypeScholarship: "title",
	schemas.EntityTypeVisa:        "name",
}

// extract runs the extraction dependency for the entity type and selects the
// record matching this row. Validation errors do not fail the batch: the
// extractor's cleaned output already nulls hallucinated/invalid fields (the
// errors are per-field corrections, i.e. telemetry) — they surface here as
// warnings. Multi-record pages require a unique identity match against the
// row's own label; anything else is ambiguous and skipped, because filling
// from the wrong record writes another entity's data into a live row.
func (e *Enricher) extract(ctx context.Context, entityType, sourceURL, sourceText, matchLabel string) (extractor.Extraction, []string, string, error) {
	schema, ok := schemas.ForEntityType(entityType)
	if !ok {
		return nil, nil, StatusExtractFailed, fmt.Errorf("no schema registered for entity type %q", entityType)
	}
	res, err := e.extractor.Extract(ctx, schema, sourceURL, "static_html", sourceText)
	if err != nil {
		return nil, nil, StatusExtractFailed, err
	}
	var warnings []string
	for _, ve := range res.Errors {
		warnings = append(warnings, ve.Field+": "+ve.Message)
	}
	titleKey := titleKeys[entityType]
	if len(res.Records) <= 1 {
		if hasAnyValue(res.Extraction) && !titlesCompatible(recordTitle(res.Extraction, titleKey), matchLabel) {
			return nil, warnings, StatusTitleMismatch, fmt.Errorf("extracted title %q is not compatible with row %q — the page is not provably about this row", recordTitle(res.Extraction, titleKey), matchLabel)
		}
		return res.Extraction, warnings, "", nil
	}
	var match extractor.Extraction
	matches := 0
	for _, rec := range res.Records {
		if titlesCompatible(recordTitle(rec, titleKey), matchLabel) {
			match = rec
			matches++
		}
	}
	if matches != 1 {
		return nil, warnings, StatusAmbiguous, fmt.Errorf("%d records on page, %d title matches — refusing to guess", len(res.Records), matches)
	}
	return match, warnings, "", nil
}

// hasAnyValue reports whether the extraction carries at least one non-null
// field value — the difference between a noop-in-waiting and a write
// candidate the identity proof must gate.
func hasAnyValue(rec extractor.Extraction) bool {
	for name, f := range rec {
		if name == "records" {
			continue
		}
		if f.Value != nil {
			return true
		}
	}
	return false
}

// titlesCompatible is the identity proof: normalized containment in either
// direction. Canonical pages carry the program name plus ornamental cruft
// ("Chevening Scholarships | Study in the UK"), rows often carry cycles
// ("Chevening Scholarships 2026-2027") — containment absorbs both shapes.
// A null/empty extracted title proves nothing and fails strict: a canonical
// page virtually always yields the program name. False negatives skip the
// row (safe, visible in the report); false positives write wrong data.
func titlesCompatible(extracted, rowLabel string) bool {
	ex, want := normalizeLabel(extracted), normalizeLabel(rowLabel)
	if ex == "" || want == "" {
		return false
	}
	return strings.Contains(ex, want) || strings.Contains(want, ex)
}

// recordTitle reads the record's display-name field as a string.
func recordTitle(rec extractor.Extraction, key string) string {
	f, ok := rec[key]
	if !ok {
		return ""
	}
	s, _ := f.Value.(string)
	return s
}

// normalizeLabel canonicalizes for identity comparison.
func normalizeLabel(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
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
	if len(o.Warnings) > 0 {
		args = append(args, "warnings", o.Warnings)
	}
	if o.Error != "" {
		args = append(args, "error", o.Error)
	}
	slog.Info("enrich: row", args...)
}
