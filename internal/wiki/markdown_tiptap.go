package wiki

// markdown_tiptap.go — markdown → TipTap JSON conversion for composed wiki
// revisions (spec specs/2026-12-23-unified-composition-architecture.md).
//
// The composition engine emits markdown: headings, lists, links, blockquotes,
// fenced code, embedded images, and the §45 FAQ accordion as raw HTML
// (`<div data-type="faq">…`). Wiki revisions store TipTap JSON and the
// frontend serializer (apps/main/src/lib/tiptap/serialize.ts) renders a
// fixed node vocabulary — heading, paragraph, bulletList/orderedList,
// blockquote, codeBlock, horizontalRule, image, and the structured
// faq/faqItem/faqSummary/faqContent nodes. This converter walks the goldmark
// AST into exactly that vocabulary.
//
// Conversion is lossy-tolerant by design: constructs outside the vocabulary
// degrade to paragraphs carrying their source text rather than dropping
// content — a composed revision must never silently lose evidence-grounded
// prose to a formatting gap.
//
// Ref: japaconnect-engineering/specs/2026-12-23-unified-composition-architecture.md

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"golang.org/x/net/html"
)

// TipTap node type constants — the repeating vocabulary.
const (
	nodeTypeParagraph = "paragraph"
	nodeTypeText      = "text"
)

// tiptapNode is one TipTap JSON node. Content omits nil so leaf nodes stay
// compact; Marks omits empty for the same reason.
type tiptapNode struct {
	Type    string         `json:"type"`
	Attrs   map[string]any `json:"attrs,omitempty"`
	Marks   []tiptapMark   `json:"marks,omitempty"`
	Text    string         `json:"text,omitempty"`
	Content []*tiptapNode  `json:"content,omitempty"`
}

type tiptapMark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

// wikiMarkdownParser shares the platform's goldmark configuration (GFM
// tables, strikethrough, linkify, raw HTML passthrough) so conversion sees
// exactly the constructs the content pipeline can emit.
var wikiMarkdownParser = goldmark.New(
	goldmark.WithExtensions(
		extension.Table,
		extension.Strikethrough,
		extension.Linkify,
	),
	goldmark.WithRendererOptions(
		gmhtml.WithUnsafe(),
	),
)

// MarkdownToTipTapDoc converts a markdown body to a TipTap document JSON
// byte slice. Never fails structurally: unparseable input degrades to a
// single paragraph of source text, matching the lossy-tolerant contract.
func MarkdownToTipTapDoc(md string) []byte {
	faqBlocks, stripped := extractFAQBlocks(md)

	doc := wikiMarkdownParser.Parser().Parse(text.NewReader([]byte(stripped)))

	root := &tiptapNode{Type: "doc", Content: []*tiptapNode{}}

	for child := doc.FirstChild(); child != nil; child = child.NextSibling() {
		nodes := convertBlockNode(child, []byte(stripped))
		root.Content = append(root.Content, nodes...)
	}

	root.Content = restoreFAQBlocks(root.Content, faqBlocks)

	if len(root.Content) == 0 {
		root.Content = append(root.Content, textParagraph(md))
	}

	out, err := json.Marshal(root)
	if err != nil {
		// Structurally impossible (the tree is plain maps/slices), but never
		// return nil — degrade to the legacy plain-paragraph rendering.
		return proseToTipTapDoc(md)
	}

	return out
}

// faqSentinelPrefix marks the placeholder paragraphs standing in for extracted
// FAQ HTML regions during goldmark parsing.
const faqSentinelPrefix = "JCFAQBLOCKSENTINEL"

// extractFAQBlocks pulls `<div data-type="faq">` regions out of the markdown
// before parsing — goldmark HTML blocks split at blank lines, which would
// shred the accordion structure. Each region is balance-scanned (`<div` vs
// `</div>`) and replaced with a sentinel paragraph restored after conversion.
func extractFAQBlocks(md string) (map[string]string, string) {
	blocks := map[string]string{}

	var out strings.Builder

	rest := md
	idx := 0

	for {
		start := strings.Index(rest, `<div data-type="faq"`)
		if start < 0 {
			out.WriteString(rest)
			break
		}

		out.WriteString(rest[:start])

		end := scanBalancedDivClose(rest[start:])
		region := rest[start : start+end]

		sentinel := fmt.Sprintf("%s%d", faqSentinelPrefix, idx)
		blocks[sentinel] = region
		out.WriteString("\n\n" + sentinel + "\n\n")

		rest = rest[start+end:]
		idx++
	}

	return blocks, out.String()
}

// scanBalancedDivClose returns the byte length of the minimal balanced div
// region starting at s[0] (which must be an opening `<div`). Malformed or
// unterminated input consumes the remainder of the string — the region then
// degrades to text downstream rather than vanishing.
func scanBalancedDivClose(s string) int {
	depth := 0
	pos := 0

	for pos < len(s) {
		open := strings.Index(s[pos:], "<div")
		closeIdx := strings.Index(s[pos:], "</div>")

		if closeIdx < 0 {
			return len(s)
		}

		if open >= 0 && open < closeIdx {
			depth++
			pos += open + 4
		} else {
			depth--
			pos += closeIdx + len("</div>")

			if depth == 0 {
				return pos
			}
		}
	}

	return len(s)
}

// restoreFAQBlocks replaces sentinel paragraphs with the parsed FAQ node
// trees. A sentinel region that fails HTML parsing degrades to a paragraph
// carrying its visible text — never dropped.
func restoreFAQBlocks(content []*tiptapNode, blocks map[string]string) []*tiptapNode {
	if len(blocks) == 0 {
		return content
	}

	out := make([]*tiptapNode, 0, len(content))

	for _, node := range content {
		if node.Type == nodeTypeParagraph && len(node.Content) == 1 && node.Content[0].Type == nodeTypeText {
			if region, ok := blocks[strings.TrimSpace(node.Content[0].Text)]; ok {
				if faqNodes := parseFAQRegion(region); len(faqNodes) > 0 {
					out = append(out, faqNodes...)
					continue
				}

				out = append(out, textParagraph(htmlVisibleText(region)))

				continue
			}
		}

		out = append(out, node)
	}

	return out
}

// parseFAQRegion converts the §45 FAQ HTML shape into structured
// faq/faqItem/faqSummary/faqContent nodes. Anything deviating from the
// contract shape yields no nodes and the caller degrades to text.
//
//nolint:gocyclo // HTML shape walking keeps element-type branches explicit per the §45 contract.
func parseFAQRegion(region string) []*tiptapNode {
	doc, err := html.Parse(strings.NewReader(region))
	if err != nil {
		return nil
	}

	faqDiv := findHTMLNode(doc, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "div" && htmlAttr(n, "data-type") == "faq"
	})
	if faqDiv == nil {
		return nil
	}

	faq := &tiptapNode{Type: "faq", Content: []*tiptapNode{}}

	for child := faqDiv.FirstChild; child != nil; child = child.NextSibling {
		if child.Type != html.ElementNode || child.Data != "details" {
			continue
		}

		item := &tiptapNode{Type: "faqItem", Content: []*tiptapNode{}}

		for part := child.FirstChild; part != nil; part = part.NextSibling {
			if part.Type != html.ElementNode {
				continue
			}

			switch {
			case part.Data == "summary":
				item.Content = append(item.Content, &tiptapNode{
					Type:    "faqSummary",
					Content: inlineTextNodes(part),
				})
			case part.Data == "div" && htmlAttr(part, "data-type") == "faq-answer":
				answer := &tiptapNode{Type: "faqContent", Content: []*tiptapNode{}}
				for p := part.FirstChild; p != nil; p = p.NextSibling {
					if p.Type == html.ElementNode && p.Data == "p" {
						answer.Content = append(answer.Content, &tiptapNode{
							Type:    nodeTypeParagraph,
							Content: inlineTextNodes(p),
						})
					}
				}

				if len(answer.Content) == 0 {
					answer.Content = append(answer.Content, &tiptapNode{
						Type:    nodeTypeParagraph,
						Content: inlineTextNodes(part),
					})
				}

				item.Content = append(item.Content, answer)
			}
		}

		if len(item.Content) > 0 {
			faq.Content = append(faq.Content, item)
		}
	}

	if len(faq.Content) == 0 {
		return nil
	}

	return []*tiptapNode{faq}
}

// inlineTextNodes flattens an HTML element's visible text into TipTap text
// nodes. FAQ markup is machine-generated simple prose; emphasis inside it is
// rare enough that plain text is the honest degradation.
func inlineTextNodes(n *html.Node) []*tiptapNode {
	text := htmlVisibleTextFromNode(n)
	if text == "" {
		return nil
	}

	return []*tiptapNode{{Type: nodeTypeText, Text: text}}
}

func htmlVisibleText(fragment string) string {
	doc, err := html.Parse(strings.NewReader(fragment))
	if err != nil {
		return fragment
	}

	return htmlVisibleTextFromNode(doc)
}

func htmlVisibleTextFromNode(n *html.Node) string {
	var b strings.Builder

	var walk func(*html.Node)

	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			b.WriteString(node.Data)
		}

		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)

	return strings.Join(strings.Fields(b.String()), " ")
}

func findHTMLNode(n *html.Node, match func(*html.Node) bool) *html.Node {
	if match(n) {
		return n
	}

	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := findHTMLNode(c, match); found != nil {
			return found
		}
	}

	return nil
}

func htmlAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}

	return ""
}

// convertBlockNode maps one goldmark block-level node to TipTap nodes. Most
// blocks map 1:1; tight lists and degradations can yield several.
//
//nolint:gocyclo // AST block dispatch is inherently branch-per-node-type; decomposition would scatter the mapping table.
func convertBlockNode(node ast.Node, source []byte) []*tiptapNode {
	switch n := node.(type) {
	case *ast.Heading:
		level := n.Level
		if level < 1 || level > 6 {
			level = 2
		}

		return []*tiptapNode{{
			Type:    "heading",
			Attrs:   map[string]any{"level": level},
			Content: convertInlineChildren(n, source, nil),
		}}

	case *ast.Paragraph:
		return []*tiptapNode{{
			Type:    nodeTypeParagraph,
			Content: convertInlineChildren(n, source, nil),
		}}

	case *ast.TextBlock:
		return []*tiptapNode{{
			Type:    nodeTypeParagraph,
			Content: convertInlineChildren(n, source, nil),
		}}

	case *ast.List:
		listType := "bulletList"
		if n.IsOrdered() {
			listType = "orderedList"
		}

		list := &tiptapNode{Type: listType, Content: []*tiptapNode{}}

		for child := n.FirstChild(); child != nil; child = child.NextSibling() {
			if item, ok := child.(*ast.ListItem); ok {
				list.Content = append(list.Content, convertListItem(item, source))
			}
		}

		return []*tiptapNode{list}

	case *ast.Blockquote:
		quote := &tiptapNode{Type: "blockquote", Content: []*tiptapNode{}}

		for child := n.FirstChild(); child != nil; child = child.NextSibling() {
			quote.Content = append(quote.Content, convertBlockNode(child, source)...)
		}

		return []*tiptapNode{quote}

	case *ast.FencedCodeBlock:
		var body strings.Builder

		for i := range n.Lines().Len() {
			line := n.Lines().At(i)
			body.Write(line.Value(source))
		}

		node := &tiptapNode{
			Type:    "codeBlock",
			Content: []*tiptapNode{{Type: nodeTypeText, Text: strings.TrimRight(body.String(), "\n")}},
		}
		if lang := string(n.Language(source)); lang != "" {
			node.Attrs = map[string]any{"language": lang}
		}

		return []*tiptapNode{node}

	case *ast.CodeBlock:
		var body strings.Builder

		for i := range n.Lines().Len() {
			line := n.Lines().At(i)
			body.Write(line.Value(source))
		}

		return []*tiptapNode{{
			Type:    "codeBlock",
			Content: []*tiptapNode{{Type: nodeTypeText, Text: strings.TrimRight(body.String(), "\n")}},
		}}

	case *ast.ThematicBreak:
		return []*tiptapNode{{Type: "horizontalRule"}}

	case *ast.HTMLBlock:
		// Non-FAQ HTML (FAQ regions were extracted before parsing). Preserve
		// the visible text rather than the markup — raw tags as prose would
		// be worse than losing the formatting.
		var raw strings.Builder

		for i := range n.Lines().Len() {
			line := n.Lines().At(i)
			raw.Write(line.Value(source))
		}

		text := htmlVisibleText(raw.String())
		if text == "" {
			return nil
		}

		return []*tiptapNode{textParagraph(text)}

	default:
		// Tables and anything else outside the vocabulary: degrade to
		// paragraphs of visible text, never silent loss.
		var buf bytes.Buffer
		if rerr := wikiMarkdownParser.Renderer().Render(&buf, source, node); rerr == nil {
			text := htmlVisibleText(buf.String())
			if text != "" {
				return []*tiptapNode{textParagraph(text)}
			}
		}

		return nil
	}
}

func convertListItem(item *ast.ListItem, source []byte) *tiptapNode {
	out := &tiptapNode{Type: "listItem", Content: []*tiptapNode{}}

	for child := item.FirstChild(); child != nil; child = child.NextSibling() {
		out.Content = append(out.Content, convertBlockNode(child, source)...)
	}

	return out
}

// convertInlineChildren walks inline nodes accumulating marks. Emphasis
// level 1 maps to italic, level 2 to bold; links and autolinks carry href;
// images become image nodes inline with the text flow.
//
//nolint:gocyclo // inline AST dispatch is branch-per-node-type by construction, same as the block walker.
func convertInlineChildren(node ast.Node, source []byte, marks []tiptapMark) []*tiptapNode {
	var out []*tiptapNode

	for child := node.FirstChild(); child != nil; child = child.NextSibling() {
		switch n := child.(type) {
		case *ast.Text:
			text := string(n.Segment.Value(source))
			if text != "" {
				out = append(out, &tiptapNode{Type: nodeTypeText, Text: text, Marks: copyMarks(marks)})
			}

			if n.HardLineBreak() {
				out = append(out, &tiptapNode{Type: "hardBreak"})
			} else if n.SoftLineBreak() {
				out = append(out, &tiptapNode{Type: nodeTypeText, Text: " "})
			}

		case *ast.String:
			text := string(n.Value)
			if text != "" {
				out = append(out, &tiptapNode{Type: nodeTypeText, Text: text, Marks: copyMarks(marks)})
			}

		case *ast.Emphasis:
			markType := "italic"

			if n.Level == 2 {
				markType = "bold"
			}

			out = append(out, convertInlineChildren(n, source, appendMark(marks, tiptapMark{Type: markType}))...)

		case *ast.Link:
			out = append(out, convertInlineChildren(n, source, appendMark(marks, tiptapMark{
				Type:  "link",
				Attrs: map[string]any{"href": string(n.Destination)},
			}))...)

		case *ast.AutoLink:
			url := string(n.URL(source))
			label := string(n.Label(source))

			if label == "" {
				label = url
			}

			out = append(out, &tiptapNode{
				Type:  nodeTypeText,
				Text:  label,
				Marks: appendMark(marks, tiptapMark{Type: "link", Attrs: map[string]any{"href": url}}),
			})

		case *ast.CodeSpan:
			var code strings.Builder

			for seg := n.FirstChild(); seg != nil; seg = seg.NextSibling() {
				if t, ok := seg.(*ast.Text); ok {
					code.Write(t.Segment.Value(source))
				}
			}

			out = append(out, &tiptapNode{
				Type:  nodeTypeText,
				Text:  code.String(),
				Marks: appendMark(marks, tiptapMark{Type: "code"}),
			})

		case *ast.Image:
			alt := extractInlineText(n, source)
			out = append(out, &tiptapNode{
				Type:  "image",
				Attrs: map[string]any{"src": string(n.Destination), "alt": alt},
			})

		case *ast.RawHTML:
			// Inline HTML inside paragraphs — keep the visible text only.
			var raw strings.Builder

			for i := range n.Segments.Len() {
				seg := n.Segments.At(i)
				raw.Write(seg.Value(source))
			}

			if text := htmlVisibleText(raw.String()); text != "" {
				out = append(out, &tiptapNode{Type: nodeTypeText, Text: text, Marks: copyMarks(marks)})
			}

		default:
			// Unknown inline with children — recurse so nested content is
			// never dropped.
			if child.HasChildren() {
				out = append(out, convertInlineChildren(child, source, marks)...)
			}
		}
	}

	return out
}

func extractInlineText(node ast.Node, source []byte) string {
	var b strings.Builder

	var walk func(ast.Node)

	walk = func(n ast.Node) {
		if t, ok := n.(*ast.Text); ok {
			b.Write(t.Segment.Value(source))
		}

		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			walk(c)
		}
	}
	walk(node)

	return b.String()
}

func copyMarks(marks []tiptapMark) []tiptapMark {
	if len(marks) == 0 {
		return nil
	}

	out := make([]tiptapMark, len(marks))
	copy(out, marks)

	return out
}

func appendMark(marks []tiptapMark, mark tiptapMark) []tiptapMark {
	out := copyMarks(marks)

	return append(out, mark)
}

func textParagraph(text string) *tiptapNode {
	return &tiptapNode{
		Type:    nodeTypeParagraph,
		Content: []*tiptapNode{{Type: nodeTypeText, Text: text}},
	}
}
