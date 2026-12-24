package wiki

// markdown_tiptap_test.go — conversion contract for composed wiki revisions
// (spec 2026-12-23): structure preservation, FAQ accordion nodes, mark
// fidelity, and lossy-tolerant degradation.

import (
	"encoding/json"
	"strings"
	"testing"
)

// testNode mirrors the TipTap JSON shape with typed fields so verification
// needs no type assertions.
type testNode struct {
	Type    string         `json:"type"`
	Attrs   map[string]any `json:"attrs"`
	Marks   []testMark     `json:"marks"`
	Text    string         `json:"text"`
	Content []testNode     `json:"content"`
}

type testMark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs"`
}

// attrString reads a string attr with a checked assertion.
func attrString(attrs map[string]any, key string) string {
	v, _ := attrs[key].(string)

	return v
}

const docTypeName = "doc"

func mustParseDoc(t *testing.T, md string) testNode {
	t.Helper()

	out := MarkdownToTipTapDoc(md)

	var doc testNode
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, out)
	}

	if doc.Type != docTypeName {
		t.Fatalf("root type = %v, want doc", doc.Type)
	}

	return doc
}

func blockTypes(doc testNode) []string {
	types := make([]string, 0, len(doc.Content))

	for _, n := range doc.Content {
		types = append(types, n.Type)
	}

	return types
}

func hasBlockType(types []string, want string) bool {
	for _, typ := range types {
		if typ == want {
			return true
		}
	}

	return false
}

func TestMarkdownToTipTapStructure(t *testing.T) {
	t.Parallel()

	md := `# Moving to Toronto

Relocating to **Toronto** requires planning.

## Before you arrive

- Get your documents ready
- Book accommodation

## Costs

1. First month rent
2. Deposit

> Warning: rental scams target newcomers.

---

Final paragraph.`

	doc := mustParseDoc(t, md)
	types := blockTypes(doc)

	want := []string{"heading", nodeTypeParagraph, "heading", "bulletList", "heading", "orderedList", "blockquote", "horizontalRule", nodeTypeParagraph}
	if len(types) != len(want) {
		t.Fatalf("block types = %v, want %v", types, want)
	}

	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("block %d = %s, want %s (all: %v)", i, types[i], want[i], types)
		}
	}
}

func TestMarkdownToTipTapMarks(t *testing.T) {
	t.Parallel()

	md := "Text with **bold** and *italic* and a [link](https://example.com/page)."

	doc := mustParseDoc(t, md)
	if len(doc.Content) == 0 {
		t.Fatalf("no content blocks")
	}

	var sawBold, sawItalic, sawLink bool

	for _, inline := range doc.Content[0].Content {
		for _, mark := range inline.Marks {
			switch mark.Type {
			case "bold":
				sawBold = true
			case "italic":
				sawItalic = true
			case "link":
				sawLink = true

				if attrString(mark.Attrs, "href") != "https://example.com/page" {
					t.Fatalf("link href = %q, want example.com url", attrString(mark.Attrs, "href"))
				}
			}
		}
	}

	if !sawBold || !sawItalic || !sawLink {
		t.Fatalf("marks missing: bold=%v italic=%v link=%v", sawBold, sawItalic, sawLink)
	}
}

func TestMarkdownToTipTapFAQ(t *testing.T) {
	t.Parallel()

	md := `Article intro paragraph.

<div data-type="faq">
<details name="jc-faq" data-type="faq-item"><summary data-type="faq-question">How much money do I need?</summary><div data-type="faq-answer"><p>At least CAD 13,000 in proof of funds.</p></div></details>
<details name="jc-faq" data-type="faq-item"><summary data-type="faq-question">Can I work while studying?</summary><div data-type="faq-answer"><p>Yes, up to 20 hours per week during term time.</p></div></details>
</div>
`

	doc := mustParseDoc(t, md)
	types := blockTypes(doc)

	if len(types) != 2 || types[1] != "faq" {
		t.Fatalf("block types = %v, want [paragraph faq]", types)
	}

	faq := doc.Content[1]
	if len(faq.Content) != 2 {
		t.Fatalf("faq items = %d, want 2", len(faq.Content))
	}

	item := faq.Content[0]
	if item.Type != "faqItem" {
		t.Fatalf("item type = %v, want faqItem", item.Type)
	}

	summaryText, answerText := faqItemTexts(item)

	if !strings.Contains(summaryText, "How much money") {
		t.Fatalf("summary text = %q", summaryText)
	}

	if !strings.Contains(answerText, "CAD 13,000") {
		t.Fatalf("answer text = %q", answerText)
	}
}

// faqItemTexts flattens the summary and answer text of one faqItem for
// containment assertions.
func faqItemTexts(item testNode) (string, string) {
	var summary, answer strings.Builder

	for _, part := range item.Content {
		switch part.Type {
		case "faqSummary":
			for _, child := range part.Content {
				summary.WriteString(child.Text)
			}
		case "faqContent":
			for _, para := range part.Content {
				for _, child := range para.Content {
					answer.WriteString(child.Text)
				}
			}
		}
	}

	return summary.String(), answer.String()
}

func TestMarkdownToTipTapFAQSplitResilience(t *testing.T) {
	t.Parallel()

	// FAQ regions must survive blank lines inside the HTML — extraction
	// happens before goldmark parsing precisely because goldmark HTML blocks
	// split at blank lines.
	md := `Intro.

<div data-type="faq">

<details name="jc-faq" data-type="faq-item"><summary data-type="faq-question">Question one?</summary><div data-type="faq-answer"><p>Answer one.</p></div></details>

</div>
`

	doc := mustParseDoc(t, md)

	if !hasBlockType(blockTypes(doc), "faq") {
		t.Fatalf("faq block lost to blank-line splitting, types = %v", blockTypes(doc))
	}
}

func TestMarkdownToTipTapDegrades(t *testing.T) {
	t.Parallel()

	// Empty input still yields a valid document — never nil, never invalid.
	doc := mustParseDoc(t, "")
	if doc.Content == nil {
		t.Fatalf("empty input produced nil content")
	}
}

func TestMarkdownToTipTapImage(t *testing.T) {
	t.Parallel()

	md := "Intro text.\n\n![Toronto skyline](https://media.example.com/img.jpg)\n\nMore text."

	doc := mustParseDoc(t, md)

	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("remarshal: %v", err)
	}

	if !strings.Contains(string(raw), `"type":"image"`) || !strings.Contains(string(raw), "media.example.com/img.jpg") {
		t.Fatalf("image node or src missing from output: %s", raw)
	}
}

func TestMarkdownToTipTapCodeBlock(t *testing.T) {
	t.Parallel()

	md := "Before.\n\n```sql\nSELECT 1;\n```\n\nAfter."

	doc := mustParseDoc(t, md)

	if !hasBlockType(blockTypes(doc), "codeBlock") {
		t.Fatalf("codeBlock missing, types = %v", blockTypes(doc))
	}
}
