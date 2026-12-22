package content

import (
	"strings"
	"testing"
)

func TestRenderBodyHTML_PreservesSanitizedFAQBlock(t *testing.T) {
	t.Parallel()

	body := "Intro text.\n\n" + faqBodyHTML + "\n\nClosing text."

	rendered := RenderBodyHTML(body)
	for _, want := range []string{
		`data-type="faq"`,
		`data-type="faq-item"`,
		`data-type="faq-question"`,
		`data-type="faq-answer"`,
		"How long does a visa take?",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered FAQ HTML missing %q:\n%s", want, rendered)
		}
	}

	items := extractFaqItems(rendered)
	if len(items) != 2 {
		t.Fatalf("extractFaqItems(RenderBodyHTML) found %d items, want 2", len(items))
	}
}

func TestRenderBodyHTML_SanitizesRawHTML(t *testing.T) {
	t.Parallel()

	rendered := RenderBodyHTML("safe\n\n<script>alert(1)</script>\n\n<div onclick=\"alert(2)\">text</div>")
	if strings.Contains(strings.ToLower(rendered), "<script") || strings.Contains(rendered, "onclick") {
		t.Fatalf("unsafe raw HTML survived sanitization: %s", rendered)
	}

	if !strings.Contains(rendered, "text") {
		t.Fatalf("benign raw HTML text lost: %s", rendered)
	}
}

func TestRenderBodyHTML_MarkdownStillRenders(t *testing.T) {
	t.Parallel()

	rendered := RenderBodyHTML("# Heading\n\n- one\n- two")
	if !strings.Contains(rendered, "<h1") || !strings.Contains(rendered, "<li>one</li>") {
		t.Fatalf("markdown did not render as expected: %s", rendered)
	}
}
