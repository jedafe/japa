package wiki

import (
	"encoding/json"
	"strings"
	"testing"
)

// proseToTipTapDoc is the rendering boundary between raw model output and
// the stored revision body — multi-block prose must become multiple
// paragraphs and arbitrary model text must survive JSON escaping.
func TestProseToTipTapDoc_SplitsBlankLineBlocks(t *testing.T) {
	doc := proseToTipTapDoc("First paragraph.\n\nSecond paragraph.\n\n\nThird paragraph.")

	var out struct {
		Type    string `json:"type"`
		Content []struct {
			Type    string `json:"type"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"content"`
	}

	if err := json.Unmarshal(doc, &out); err != nil {
		t.Fatalf("output not valid JSON: %v", err)
	}

	if out.Type != "doc" {
		t.Fatalf("type = %q, want doc", out.Type)
	}

	if len(out.Content) != 3 {
		t.Fatalf("paragraph count = %d, want 3 (blank-line blocks split, empty blocks dropped)", len(out.Content))
	}

	if out.Content[0].Content[0].Text != "First paragraph." || out.Content[2].Content[0].Text != "Third paragraph." {
		t.Fatalf("paragraph text mismatch: %+v", out.Content)
	}
}

func TestProseToTipTapDoc_EscapesArbitraryModelOutput(t *testing.T) {
	nasty := `quotes "inside" \backslashes\ 
newlines	and tabs` + "\n" + `<script>alert(1)</script>`
	doc := proseToTipTapDoc(nasty)

	var out struct {
		Content []struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"content"`
	}

	if err := json.Unmarshal(doc, &out); err != nil {
		t.Fatalf("output not valid JSON for hostile input: %v", err)
	}

	got := out.Content[0].Content[0].Text
	if !strings.Contains(got, `<script>alert(1)</script>`) {
		t.Fatalf("text content altered: %q", got)
	}
}

func TestProseToTipTapDoc_EmptyInputProducesValidEmptyDoc(t *testing.T) {
	doc := proseToTipTapDoc("   \n\n  ")

	var out struct {
		Type    string `json:"type"`
		Content []any  `json:"content"`
	}

	if err := json.Unmarshal(doc, &out); err != nil {
		t.Fatalf("output not valid JSON: %v", err)
	}

	if out.Type != "doc" || len(out.Content) != 1 {
		t.Fatalf("empty input must still yield a structurally valid doc: %s", doc)
	}
}
