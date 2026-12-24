package wiki

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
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

// fakeDraftComposer records the input and returns a fixed result (or error)
// — the seam the composition-path tests exercise.
type fakeDraftComposer struct {
	gotInput *ComposeInput
	result   ComposeResult
	err      error
}

func (f *fakeDraftComposer) ComposeWikiPage(_ context.Context, in ComposeInput) (ComposeResult, error) {
	inCopy := in
	f.gotInput = &inCopy

	return f.result, f.err
}

func composeTestService(c DraftComposer) *Service {
	return &Service{composer: c}
}

func TestGenerateWikiDraftBody_ComposedPathConvertsStructure(t *testing.T) {
	t.Parallel()

	fake := &fakeDraftComposer{
		result: ComposeResult{
			BodyMarkdown: "# Moving to Lagos\n\nFirst paragraph with **bold**.\n\n- item one\n- item two",
			Model:        "test-model-1",
			Passages:     7,
		},
	}

	svc := composeTestService(fake)

	md, tiptap, model, passages, composed, err := svc.generateWikiDraftBody(context.Background(), pgtype.UUID{}, GenerateDraftRequest{}, "Moving to Lagos", "Lagos", "housing", "lagos", "moving-to-lagos", "prompt", "hash")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !composed {
		t.Fatalf("composed flag false on composer path")
	}

	if model != "test-model-1" || passages != 7 {
		t.Fatalf("provenance mismatch: model=%q passages=%d", model, passages)
	}

	if md != fake.result.BodyMarkdown {
		t.Fatalf("markdown passthrough mismatch")
	}

	// The TipTap conversion must preserve structure — a heading node and a
	// bullet list, not flattened plain paragraphs.
	var doc testNode
	if err := json.Unmarshal(tiptap, &doc); err != nil {
		t.Fatalf("tiptap not valid JSON: %v", err)
	}

	types := blockTypes(doc)
	if !hasBlockType(types, "heading") || !hasBlockType(types, "bulletList") {
		t.Fatalf("structure flattened — types = %v", types)
	}

	// Geo-aware composition input carries the destination context.
	if fake.gotInput == nil || fake.gotInput.SpaceName != "Lagos" || fake.gotInput.Category != "housing" {
		t.Fatalf("compose input mismatch: %+v", fake.gotInput)
	}
}

func TestGenerateWikiDraftBody_ComposerErrorFailsHonestly(t *testing.T) {
	t.Parallel()

	fake := &fakeDraftComposer{err: errors.New("provider outage")}
	svc := composeTestService(fake)

	_, _, _, _, _, err := svc.generateWikiDraftBody(context.Background(), pgtype.UUID{}, GenerateDraftRequest{}, "T", "S", "c", "s", "p", "prompt", "hash")
	if err == nil || !strings.Contains(err.Error(), "composition failed") {
		t.Fatalf("expected honest composition failure, got %v", err)
	}
}

func TestGenerateWikiDraftBody_EmptyCompositionFails(t *testing.T) {
	t.Parallel()

	fake := &fakeDraftComposer{result: ComposeResult{BodyMarkdown: "   "}}
	svc := composeTestService(fake)

	_, _, _, _, _, err := svc.generateWikiDraftBody(context.Background(), pgtype.UUID{}, GenerateDraftRequest{}, "T", "S", "c", "s", "p", "prompt", "hash")
	if err == nil || !strings.Contains(err.Error(), "empty body") {
		t.Fatalf("expected empty-body failure, got %v", err)
	}
}

func TestGenerateWikiDraftBody_LegacyPathWithoutComposer(t *testing.T) {
	t.Parallel()

	// No composer and no dispatcher: the legacy path returns the prompt as
	// the body — the pre-composition behavior preserved for constructions
	// without either collaborator.
	svc := &Service{}

	md, tiptap, model, _, composed, err := svc.generateWikiDraftBody(context.Background(), pgtype.UUID{}, GenerateDraftRequest{}, "T", "S", "c", "s", "p", "the prompt", "hash")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if composed {
		t.Fatalf("composed flag true on legacy path")
	}

	if md != "the prompt" || tiptap != nil || model != "content_agent_v1" {
		t.Fatalf("legacy result shape mismatch: md=%q tiptap=%v model=%q", md, tiptap != nil, model)
	}
}
