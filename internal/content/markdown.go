// Package content — markdown rendering for content bodies.
//
// Body text is stored as plain text / markdown. body_html is the rendered
// HTML form used by the frontend detail pages. This file provides the
// rendering pipeline; SanitizeHTML is then applied to the output so the
// stored HTML matches the whitelist in sanitize.go.
package content

import (
	"bytes"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	gmhtml "github.com/yuin/goldmark/renderer/html"
)

// bodyMarkdown is the shared goldmark renderer for content bodies.
// It enables GFM tables, linkify (auto-link bare URLs), strikethrough, and
// raw HTML passthrough. Raw passthrough is required for the §45 TipTap blocks
// (especially the FAQ accordion) that are legitimately embedded in markdown
// bodies. This is safe only because RenderBodyHTML always runs the output
// through SanitizeHTML before returning it — the sanitizer, not goldmark, is
// the HTML security boundary.
var bodyMarkdown = goldmark.New(
	goldmark.WithExtensions(
		extension.Table,
		extension.Strikethrough,
		extension.Linkify,
	),
	goldmark.WithRendererOptions(
		gmhtml.WithUnsafe(),
	),
)

// RenderBodyHTML converts a markdown/plain-text body to HTML.
// If rendering fails it falls back to the escaped plain text wrapped in a
// paragraph tag so the frontend never receives an empty body_html for a
// non-empty body.
func RenderBodyHTML(body string) string {
	if body == "" {
		return ""
	}

	var buf bytes.Buffer
	if err := bodyMarkdown.Convert([]byte(body), &buf); err != nil {
		return "<p>" + SanitizeText(body) + "</p>"
	}

	rendered := buf.String()
	if rendered == "" {
		rendered = "<p>" + SanitizeText(body) + "</p>"
	}

	return SanitizeHTML(rendered)
}
