package promoter

// Coverage for the screenshot-first imagery machinery of spec
// 2026-12-31-content-imagery §8: citation-ranked capture inventory,
// citation-anchored inline placement, screenshot credit rendering.

import (
	"strings"
	"testing"
	"time"
)

func TestCitationRankedImageryPagesCitedFirst(t *testing.T) {
	t.Parallel()

	inventory := []ComposeSourcePage{
		{URL: "https://www.canada.ca/en/immigration-refugees-citizenship/services/study-canada.html", Title: "Study in Canada"},
		{URL: "https://example.org/uncited", Title: "Uncited research"},
		{URL: "https://example.org/cited", Title: "Cited portal"},
	}

	body := "Introduction paragraph.\n\nApply through the [official portal](https://example.org/cited) carefully.\n\nMore prose with no further links."

	out := citationRankedImageryPages(body, inventory)

	if len(out) != 3 {
		t.Fatalf("expected 3 pages, got %d", len(out))
	}

	if out[0].URL != "https://example.org/cited" {
		t.Fatalf("cited page must lead the capture inventory, got %s", out[0].URL)
	}

	if out[1].URL != inventory[0].URL || out[2].URL != inventory[1].URL {
		t.Fatalf("uncited inventory must follow in research order: %+v", out)
	}
}

func TestCitationRankedImageryPagesDedupesCanonical(t *testing.T) {
	t.Parallel()

	inventory := []ComposeSourcePage{
		{URL: "https://example.org/page/"},
		{URL: "https://example.org/page"},
	}

	out := citationRankedImageryPages("no links", inventory)
	if len(out) != 1 {
		t.Fatalf("canonical duplicates must collapse, got %d entries", len(out))
	}
}

func TestCitationRankedImageryPagesEmptyInventory(t *testing.T) {
	t.Parallel()

	if got := citationRankedImageryPages("body", nil); got != nil {
		t.Fatalf("empty inventory must yield nil, got %+v", got)
	}
}

func TestComposeCitationAnchorPositionMarkdown(t *testing.T) {
	t.Parallel()

	body := "Opening.\n\nSee [the IRCC portal](https://www.canada.ca/apply) for the application.\n\nClosing."

	pos := composeCitationAnchorPosition(body, "https://www.canada.ca/apply")
	if pos < 0 {
		t.Fatal("markdown citation must anchor")
	}

	if !strings.Contains(body[pos:pos+40], "the IRCC portal") {
		t.Fatalf("anchor must sit at the citing link, got %q", body[pos:pos+40])
	}
}

func TestComposeCitationAnchorPositionCanonicalMatch(t *testing.T) {
	t.Parallel()

	// Trailing-slash differences between the body's link and the inventory
	// URL must not lose the anchor — canonical comparison, not byte equality.
	body := "See [portal](https://example.org/apply/) here."

	pos := composeCitationAnchorPosition(body, "https://example.org/apply")
	if pos < 0 {
		t.Fatal("canonical equivalent must anchor")
	}
}

func TestComposeCitationAnchorPositionNoLink(t *testing.T) {
	t.Parallel()

	pos := composeCitationAnchorPosition("No links at all.", "https://example.org/apply")
	if pos != -1 {
		t.Fatalf("uncited page must not anchor, got %d", pos)
	}
}

func TestInsertInlineComposeImageCitationAnchored(t *testing.T) {
	t.Parallel()

	body := "## Overview\n\nOpening words.\n\n## Applying\n\nApply through the [official IRCC portal](https://www.canada.ca/apply) — the form lives there.\n\n## After you apply\n\nClosing words."

	image := ComposeImage{
		URL:           "/media/serve/b/p.png",
		Alt:           "Screenshot of the IRCC portal",
		Kind:          ComposeImageKindScreenshot,
		SourcePageURL: "https://www.canada.ca/apply",
		CapturedAt:    time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
	}

	out := insertInlineComposeImage(body, image)

	imgIdx := strings.Index(out, "![Screenshot of the IRCC portal]")
	linkIdx := strings.Index(out, "[official IRCC portal]")
	afterIdx := strings.Index(out, "## After you apply")

	if imgIdx < 0 {
		t.Fatal("image missing")
	}

	// Citation-anchored: after the citing paragraph (inside the Applying
	// section), before the next H2 — NOT at the H2-heuristic position.
	if imgIdx < linkIdx || imgIdx > afterIdx {
		t.Fatalf("image must sit between the citing paragraph and the next section:\n%s", out)
	}
}

func TestInsertInlineComposeImageScreenshotCredit(t *testing.T) {
	t.Parallel()

	body := "## One\n\nSee [portal](https://www.canada.ca/apply) now.\n\n## Two\n\nText."

	image := ComposeImage{
		URL:           "/media/serve/b/p.png",
		Alt:           "Capture",
		Kind:          ComposeImageKindScreenshot,
		SourcePageURL: "https://www.canada.ca/apply",
		CapturedAt:    time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
	}

	out := insertInlineComposeImage(body, image)
	if !strings.Contains(out, "*Screenshot: [canada.ca](https://www.canada.ca/apply) — captured January 2026.*") {
		t.Fatalf("screenshot credit missing or malformed:\n%s", out)
	}
}

func TestInsertInlineComposeImageFallsBackWithoutAnchor(t *testing.T) {
	t.Parallel()

	// Source page never cited in the body — the H2-position heuristic
	// remains the fallback rather than dropping the image.
	body := "## One\n\nText with no links.\n\n## Two\n\nMore.\n\n## Three\n\nEnd."

	image := ComposeImage{
		URL:           "/media/serve/b/p.png",
		Alt:           "Capture",
		Kind:          ComposeImageKindScreenshot,
		SourcePageURL: "https://example.org/never-cited",
	}

	out := insertInlineComposeImage(body, image)
	if !strings.Contains(out, "![Capture](/media/serve/b/p.png)") {
		t.Fatalf("image must still insert via the fallback heuristic:\n%s", out)
	}
}

func TestComposeImageCreditStockUnchanged(t *testing.T) {
	t.Parallel()

	// Stock credits keep their photographer attribution shape — the
	// screenshot branch must not swallow empty-kind images.
	credit := composeImageCredit(ComposeImage{Photographer: "Jane Doe", Provider: "pexels"})
	if !strings.Contains(credit, "Jane Doe") {
		t.Fatalf("stock credit lost photographer: %s", credit)
	}

	if strings.Contains(credit, "Screenshot") {
		t.Fatalf("stock credit must not render as screenshot: %s", credit)
	}
}

func TestComposeSourcePageHost(t *testing.T) {
	t.Parallel()

	if got := composeSourcePageHost("https://www.canada.ca/en/page"); got != "canada.ca" {
		t.Fatalf("www prefix must strip: %s", got)
	}

	if got := composeSourcePageHost("not a url"); got != "" {
		t.Fatalf("unparseable input must yield empty host: %q", got)
	}
}

func TestScreenshotCreditUsesFinalURL(t *testing.T) {
	t.Parallel()

	// Redirected captures credit the FINAL capture host (spec §8.3) —
	// the page actually captured — not the pre-redirect citation.
	img := ComposeImage{
		Kind:          ComposeImageKindScreenshot,
		SourcePageURL: "https://canada.ca/en/immigration",
		FinalURL:      "https://www.canada.ca/en/services/immigration-citizenship",
		CapturedAt:    time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
	}

	credit := composeImageCredit(img)
	if !strings.Contains(credit, "immigration-citizenship") {
		t.Fatalf("credit must render the final capture URL: %s", credit)
	}
}
