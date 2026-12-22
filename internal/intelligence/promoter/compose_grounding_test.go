package promoter

// compose_grounding_test.go — verification requirements 1, 3, 4, and 6 of
// spec 2026-12-22-spec-grounded-generation.md: injection shape, relevance-
// floor disappearance, token-budget truncation, degradation paths, and
// provenance. The elevation gate itself is locked in the server package
// where the RBAC checker lives.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jedafe/japa/internal/intelligence/extractor"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
)

const (
	// testStudioSpecPath is the canonical spec-corpus path fixture —
	// extracted per the repo goconst ratchet.
	testStudioSpecPath = "sections/75-ai-content-studio.md"
	// testGroundingTopicTitle is the shared query-construction fixture title.
	testGroundingTopicTitle = "Studio Jobs"
)

// fakeSpecRetriever scripts privileged corpus retrieval and records whether
// it was invoked — the gate tests assert on the call itself, not just output.
type fakeSpecRetriever struct {
	chunks  []SpecChunk
	err     error
	called  bool
	gotTopK int32
}

func (f *fakeSpecRetriever) RetrieveSpecs(_ context.Context, _ string, topK int32) ([]SpecChunk, error) {
	f.called = true

	f.gotTopK = topK
	if f.err != nil {
		return nil, f.err
	}

	return f.chunks, nil
}

// groundedComposer builds a composer wired for grounding with the given
// retriever and resolver config.
func groundedComposer(gw *fakeComposerGateway, retriever *fakeSpecRetriever, cfg SpecGroundingConfig) *GuideComposer {
	c := NewGuideComposer(gw, time.Minute,
		WithComposerSpecRetriever(retriever),
		WithComposerSpecGroundingResolver(func(context.Context) SpecGroundingConfig { return cfg }),
	)
	c.contexts = nil // unit tests never fetch

	return c
}

func groundingTestInput() ComposeInput {
	return ComposeInput{
		EntityType:    testEntityScholarship,
		Title:         "How the JapaConnect content pipeline composes guides",
		TopicPrompt:   "How the JapaConnect content pipeline composes guides",
		Extraction:    extractor.Extraction{},
		Schema:        schemas.Scholarship,
		SpecGrounding: true,
	}
}

func enabledGroundingConfig() SpecGroundingConfig {
	return SpecGroundingConfig{Enabled: true, TopK: 6, MinSimilarity: 0.35, MaxTokens: 2400}
}

// userPromptText extracts the user-turn prompt the gateway received.
func userPromptText(gw *fakeComposerGateway) string {
	for _, msg := range gw.gotReq.Messages {
		if msg.Role == "user" {
			return msg.Content
		}
	}

	return ""
}

func TestComposeSpecGroundingInjectsCorpusSection(t *testing.T) {
	t.Parallel()

	gw := &fakeComposerGateway{response: comprehensiveBody()}
	retriever := &fakeSpecRetriever{chunks: []SpecChunk{
		{Path: testStudioSpecPath, Text: "The Studio generation pipeline composes drafts through one synthesis-only turn.", Similarity: 0.62},
		{Path: "adr/ADR-131-spec-corpus.md", Text: "The engineering spec corpus indexes as private spec_doc rows.", Similarity: 0.41},
	}}

	c := groundedComposer(gw, retriever, enabledGroundingConfig())

	result, err := c.Compose(context.Background(), groundingTestInput())
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	if !retriever.called {
		t.Fatal("retriever never invoked despite all gates passing")
	}

	prompt := userPromptText(gw)
	if !strings.Contains(prompt, "PLATFORM KNOWLEDGE") {
		t.Error("prompt missing the PLATFORM KNOWLEDGE section")
	}

	if !strings.Contains(prompt, testStudioSpecPath) {
		t.Error("prompt missing the first chunk's corpus path heading")
	}

	if !strings.Contains(prompt, "adr/ADR-131-spec-corpus.md") {
		t.Error("prompt missing the second chunk's corpus path heading")
	}

	if !strings.Contains(prompt, "never invent identifiers") {
		t.Error("prompt missing the grounding discipline")
	}

	// Requirement 6 — provenance records count and paths.
	if len(result.SpecPaths) != 2 {
		t.Fatalf("SpecPaths len = %d, want 2", len(result.SpecPaths))
	}

	if result.SpecPaths[0] != testStudioSpecPath {
		t.Errorf("SpecPaths[0] = %q", result.SpecPaths[0])
	}
}

func TestComposeSpecGroundingProvenanceDeduplicatesPaths(t *testing.T) {
	t.Parallel()

	gw := &fakeComposerGateway{response: comprehensiveBody()}
	retriever := &fakeSpecRetriever{chunks: []SpecChunk{
		{Path: testStudioSpecPath, Text: "First chunk from the studio section.", Similarity: 0.66},
		{Path: "sections/75-studio.md", Text: "A chunk from a different file.", Similarity: 0.55},
		{Path: testStudioSpecPath, Text: "Second chunk from the same studio section.", Similarity: 0.44},
	}}

	c := groundedComposer(gw, retriever, enabledGroundingConfig())

	result, err := c.Compose(context.Background(), groundingTestInput())
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	// All three chunks inject (all clear the floor), so the count records
	// chunks — but the paths list deduplicates to distinct files in
	// similarity order. The pair reads "3 chunks from 2 files".
	if result.SpecChunkCount != 3 {
		t.Errorf("SpecChunkCount = %d, want 3", result.SpecChunkCount)
	}

	if len(result.SpecPaths) != 2 {
		t.Fatalf("SpecPaths len = %d, want 2 distinct files", len(result.SpecPaths))
	}

	if result.SpecPaths[0] != testStudioSpecPath || result.SpecPaths[1] != "sections/75-studio.md" {
		t.Errorf("SpecPaths = %v, want similarity-ordered distinct paths", result.SpecPaths)
	}
}

func TestComposeSpecGroundingRelevanceFloorFiltersAll(t *testing.T) {
	t.Parallel()

	gw := &fakeComposerGateway{response: comprehensiveBody()}
	retriever := &fakeSpecRetriever{chunks: []SpecChunk{
		{Path: "sections/69-rag.md", Text: "unrelated noise", Similarity: 0.34},
		{Path: "sections/20-ai.md", Text: "more noise", Similarity: 0.1},
	}}

	c := groundedComposer(gw, retriever, enabledGroundingConfig())

	result, err := c.Compose(context.Background(), groundingTestInput())
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	prompt := userPromptText(gw)
	if strings.Contains(prompt, "PLATFORM KNOWLEDGE") {
		t.Error("below-floor chunks must not inject the knowledge section")
	}

	if len(result.SpecPaths) != 0 {
		t.Errorf("SpecPaths len = %d, want 0 when nothing survives the floor", len(result.SpecPaths))
	}
}

func TestComposeSpecGroundingTokenBudgetTruncates(t *testing.T) {
	t.Parallel()

	gw := &fakeComposerGateway{response: comprehensiveBody()}
	oversized := strings.Repeat("platform internal detail sentence. ", 200) // ~7000 chars
	retriever := &fakeSpecRetriever{chunks: []SpecChunk{
		{Path: "sections/20-ai.md", Text: oversized, Similarity: 0.7},
		{Path: "sections/69-rag.md", Text: "second chunk that no longer fits", Similarity: 0.6},
	}}

	// 256-token budget = 1024 characters of injected corpus text.
	cfg := SpecGroundingConfig{Enabled: true, TopK: 6, MinSimilarity: 0.35, MaxTokens: 256}
	c := groundedComposer(gw, retriever, cfg)

	result, err := c.Compose(context.Background(), groundingTestInput())
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	if len(result.SpecPaths) == 0 {
		t.Fatal("the oversized first chunk should truncate, not drop")
	}

	if len(result.SpecPaths) != 1 {
		t.Errorf("SpecPaths len = %d, want 1 — the second chunk exceeds the budget", len(result.SpecPaths))
	}

	prompt := userPromptText(gw)
	if !strings.Contains(prompt, "PLATFORM KNOWLEDGE") {
		t.Fatal("prompt missing the knowledge section")
	}

	if !strings.Contains(prompt, "…") {
		t.Error("truncated chunk should end with the truncation ellipsis")
	}

	if strings.Contains(prompt, "second chunk that no longer fits") {
		t.Error("the chunk past the budget must not inject at all")
	}

	// Budget adherence: the oversized sentence repeats ~200 times untruncated
	// (~7000 chars); a 1024-character budget admits at most ~31 repetitions.
	if reps := strings.Count(prompt, "platform internal detail sentence"); reps > 31 {
		t.Errorf("oversized chunk injected %d sentence repetitions, budget allows ~29", reps)
	}
}

func TestComposeSpecGroundingInputFlagOffSkipsRetrieval(t *testing.T) {
	t.Parallel()

	gw := &fakeComposerGateway{response: comprehensiveBody()}
	retriever := &fakeSpecRetriever{chunks: []SpecChunk{
		{Path: testStudioSpecPath, Text: "should never be read", Similarity: 0.9},
	}}

	c := groundedComposer(gw, retriever, enabledGroundingConfig())
	input := groundingTestInput()
	input.SpecGrounding = false // the machine intel-promotion posture

	if _, err := c.Compose(context.Background(), input); err != nil {
		t.Fatalf("compose: %v", err)
	}

	if retriever.called {
		t.Error("retrieval must never run when the caller's elevation decision is false")
	}

	if strings.Contains(userPromptText(gw), "PLATFORM KNOWLEDGE") {
		t.Error("ungrounded turn must not contain the knowledge section")
	}
}

func TestComposeSpecGroundingCapabilityGateOffSkipsRetrieval(t *testing.T) {
	t.Parallel()

	gw := &fakeComposerGateway{response: comprehensiveBody()}
	retriever := &fakeSpecRetriever{chunks: []SpecChunk{
		{Path: testStudioSpecPath, Text: "should never be read", Similarity: 0.9},
	}}

	disabled := enabledGroundingConfig()
	disabled.Enabled = false
	c := groundedComposer(gw, retriever, disabled)

	result, err := c.Compose(context.Background(), groundingTestInput())
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	if retriever.called {
		t.Error("retrieval must never run when either feature flag is off")
	}

	if len(result.SpecPaths) != 0 {
		t.Errorf("SpecPaths len = %d, want 0", len(result.SpecPaths))
	}
}

func TestComposeSpecGroundingEmptyCorpusDegrades(t *testing.T) {
	t.Parallel()

	gw := &fakeComposerGateway{response: comprehensiveBody()}
	retriever := &fakeSpecRetriever{chunks: nil} // corpus empty / embedder missing shape

	c := groundedComposer(gw, retriever, enabledGroundingConfig())

	result, err := c.Compose(context.Background(), groundingTestInput())
	if err != nil {
		t.Fatalf("compose must succeed ungrounded on an empty corpus: %v", err)
	}

	if strings.Contains(userPromptText(gw), "PLATFORM KNOWLEDGE") {
		t.Error("empty corpus must not inject the section")
	}

	if result.Body == "" {
		t.Error("degraded turn must still produce the article body")
	}
}

func TestComposeSpecGroundingRetrievalErrorDegrades(t *testing.T) {
	t.Parallel()

	gw := &fakeComposerGateway{response: comprehensiveBody()}
	retriever := &fakeSpecRetriever{err: errors.New("embedder unreachable")}

	c := groundedComposer(gw, retriever, enabledGroundingConfig())

	result, err := c.Compose(context.Background(), groundingTestInput())
	if err != nil {
		t.Fatalf("retrieval failure must degrade to ungrounded composition, got: %v", err)
	}

	if result.Body == "" {
		t.Error("degraded turn must still produce the article body")
	}

	if len(result.SpecPaths) != 0 {
		t.Errorf("SpecPaths len = %d, want 0", len(result.SpecPaths))
	}
}

func TestComposeSpecGroundingQueryTopicAndTitle(t *testing.T) {
	t.Parallel()

	in := ComposeInput{Title: testGroundingTopicTitle, TopicPrompt: "How studio jobs run"}
	if got := specGroundingQuery(in); got != "How studio jobs run — Studio Jobs" {
		t.Errorf("query = %q", got)
	}

	// Identical title/topic dedupes — double lexical mass skews retrieval.
	same := ComposeInput{Title: testGroundingTopicTitle, TopicPrompt: testGroundingTopicTitle}
	if got := specGroundingQuery(same); got != testGroundingTopicTitle {
		t.Errorf("dedupe query = %q", got)
	}

	if got := specGroundingQuery(ComposeInput{}); got != "" {
		t.Errorf("empty input query = %q, want empty", got)
	}
}

func TestFilterSpecChunksClampsAndDropsEmpty(t *testing.T) {
	t.Parallel()

	chunks := []SpecChunk{
		{Path: "a", Text: "   ", Similarity: 0.9},           // whitespace-only drops
		{Path: "b", Text: "real content", Similarity: 0.34}, // below floor drops
		{Path: "c", Text: "real content", Similarity: 0.36}, // survives
	}

	out := filterSpecChunks(chunks, 0.35, 2400)
	if len(out) != 1 || out[0].Path != "c" {
		t.Fatalf("filter = %+v, want only chunk c", out)
	}
}

func TestClampSpecGroundingConfigBounds(t *testing.T) {
	t.Parallel()

	cfg := clampSpecGroundingConfig(SpecGroundingConfig{Enabled: true, TopK: 99, MinSimilarity: 1.4, MaxTokens: 99999})
	if cfg.TopK != specGroundingMaxTopK {
		t.Errorf("TopK = %d, want clamp %d", cfg.TopK, specGroundingMaxTopK)
	}

	if cfg.MinSimilarity != 1 {
		t.Errorf("MinSimilarity = %v, want clamp 1", cfg.MinSimilarity)
	}

	if cfg.MaxTokens != specGroundingMaxMaxTokens {
		t.Errorf("MaxTokens = %d, want clamp %d", cfg.MaxTokens, specGroundingMaxMaxTokens)
	}

	low := clampSpecGroundingConfig(SpecGroundingConfig{Enabled: true, TopK: 0, MinSimilarity: -1, MaxTokens: 10})
	if low.TopK != specGroundingDefaultTopK {
		t.Errorf("unset TopK = %d, want default %d", low.TopK, specGroundingDefaultTopK)
	}

	if low.MinSimilarity != specGroundingDefaultMinSimilarity {
		t.Errorf("invalid MinSimilarity = %v, want default %v", low.MinSimilarity, specGroundingDefaultMinSimilarity)
	}

	if low.MaxTokens != specGroundingMinMaxTokens {
		t.Errorf("below-range MaxTokens = %d, want boundary clamp %d", low.MaxTokens, specGroundingMinMaxTokens)
	}
}

func TestSpecGroundingQueryCapsLongBriefs(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("detailed editorial brief sentence. ", 100) // ~3500 chars
	in := ComposeInput{TopicPrompt: long}

	got := specGroundingQuery(in)
	if len([]rune(got)) != specGroundingQueryMaxRunes {
		t.Errorf("query len = %d runes, want cap %d", len([]rune(got)), specGroundingQueryMaxRunes)
	}

	// Short inputs pass through untouched.
	short := ComposeInput{TopicPrompt: "How studio jobs run"}
	if got := specGroundingQuery(short); got != "How studio jobs run" {
		t.Errorf("short query = %q, want untouched passthrough", got)
	}
}
