package server

// Coverage for the imagery chain composition logic (spec 2026-12-31 §8.1):
// leg ordering, failure degradation, slot filling, chain resolution.

import (
	"context"
	"errors"
	"testing"
	"unicode/utf8"

	"github.com/jedafe/japa/internal/intelligence/promoter"
)

const (
	testStockServeURL = "/media/serve/b/stock.png"
	testChainSetting  = "compose.imagery_chain"
)

type stubImageryLeg struct {
	images []promoter.ComposeImage
	err    error

	seenCount int
	called    bool
}

func (s *stubImageryLeg) ComposeImages(_ context.Context, req promoter.ComposeImageRequest) ([]promoter.ComposeImage, error) {
	s.called = true
	s.seenCount = req.Count

	if s.err != nil {
		return nil, s.err
	}

	out := s.images
	if len(out) > req.Count {
		out = out[:req.Count]
	}

	return out, nil
}

type stubSettings map[string]string

func (s stubSettings) GetStringOr(_ context.Context, key, fallback string) string {
	if v, ok := s[key]; ok {
		return v
	}

	return fallback
}

func TestChainedImageryScreenshotFirstDegradation(t *testing.T) {
	t.Parallel()

	screenshot := &stubImageryLeg{err: errors.New("render circuit open")}
	stock := &stubImageryLeg{images: []promoter.ComposeImage{{URL: testStockServeURL, Kind: ""}}}

	chain := &chainedComposeImageProvider{
		legs: map[string]promoter.ComposeImageProvider{
			imageryLegScreenshot: screenshot,
			imageryLegStock:      stock,
		},
	}

	out, err := chain.ComposeImages(context.Background(), promoter.ComposeImageRequest{EntityType: imageryEntityGuide, Count: 2})
	if err != nil {
		t.Fatalf("leg failure must degrade, not error: %v", err)
	}

	if !screenshot.called {
		t.Fatal("screenshot leg must lead the guide chain")
	}

	if len(out) != 1 || out[0].URL != testStockServeURL {
		t.Fatalf("stock must fill after screenshot degradation: %+v", out)
	}
}

func TestChainedImageryFillsRemainingSlots(t *testing.T) {
	t.Parallel()

	screenshot := &stubImageryLeg{images: []promoter.ComposeImage{{URL: "/media/serve/b/shot.png", Kind: imageryLegScreenshot}}}
	stock := &stubImageryLeg{images: []promoter.ComposeImage{
		{URL: "/media/serve/b/stock1.png"},
		{URL: "/media/serve/b/stock2.png"},
	}}

	chain := &chainedComposeImageProvider{
		legs: map[string]promoter.ComposeImageProvider{
			imageryLegScreenshot: screenshot,
			imageryLegStock:      stock,
		},
	}

	out, err := chain.ComposeImages(context.Background(), promoter.ComposeImageRequest{EntityType: imageryEntityGuide, Count: 2})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(out) != 2 {
		t.Fatalf("expected both slots filled, got %d", len(out))
	}

	if out[0].Kind != imageryLegScreenshot {
		t.Fatalf("screenshot must fill first: %+v", out[0])
	}

	if stock.seenCount != 1 {
		t.Fatalf("stock must be asked for the one remaining slot, was asked %d", stock.seenCount)
	}
}

func TestChainedImageryDefaultChainStockOnly(t *testing.T) {
	t.Parallel()

	screenshot := &stubImageryLeg{images: []promoter.ComposeImage{{URL: "x"}}}
	stock := &stubImageryLeg{images: []promoter.ComposeImage{{URL: testStockServeURL}}}

	chain := &chainedComposeImageProvider{
		legs: map[string]promoter.ComposeImageProvider{
			imageryLegScreenshot: screenshot,
			imageryLegStock:      stock,
		},
	}

	// Non-instructional entity types keep the pre-chain stock-only behavior.
	out, err := chain.ComposeImages(context.Background(), promoter.ComposeImageRequest{EntityType: "scholarship", Count: 1})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if screenshot.called {
		t.Fatal("default chain must not attempt captures")
	}

	if len(out) != 1 {
		t.Fatalf("stock must serve the default chain: %+v", out)
	}
}

func TestChainedImageryOperatorOverride(t *testing.T) {
	t.Parallel()

	screenshot := &stubImageryLeg{images: []promoter.ComposeImage{{URL: "/media/serve/b/shot.png", Kind: imageryLegScreenshot}}}
	stock := &stubImageryLeg{images: []promoter.ComposeImage{{URL: testStockServeURL}}}

	chain := &chainedComposeImageProvider{
		legs: map[string]promoter.ComposeImageProvider{
			imageryLegScreenshot: screenshot,
			imageryLegStock:      stock,
		},
		settings: stubSettings{
			testChainSetting: `{"guide": ["stock"]}`,
		},
	}

	out, err := chain.ComposeImages(context.Background(), promoter.ComposeImageRequest{EntityType: imageryEntityGuide, Count: 1})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if screenshot.called {
		t.Fatal("operator chain must win over defaults")
	}

	if len(out) != 1 || out[0].URL != testStockServeURL {
		t.Fatalf("operator-configured stock-only guide chain not honored: %+v", out)
	}
}

func TestChainedImageryUnknownLegIgnored(t *testing.T) {
	t.Parallel()

	stock := &stubImageryLeg{images: []promoter.ComposeImage{{URL: testStockServeURL}}}

	chain := &chainedComposeImageProvider{
		legs: map[string]promoter.ComposeImageProvider{imageryLegStock: stock},
		settings: stubSettings{
			testChainSetting: `{"guide": ["teleportation", "stock"]}`,
		},
	}

	out, err := chain.ComposeImages(context.Background(), promoter.ComposeImageRequest{EntityType: imageryEntityGuide, Count: 1})
	if err != nil {
		t.Fatalf("unknown legs must not break the chain: %v", err)
	}

	if len(out) != 1 {
		t.Fatalf("valid legs must still serve: %+v", out)
	}
}

func TestChainedImageryEmptyChainSettingFallsToDefaults(t *testing.T) {
	t.Parallel()

	screenshot := &stubImageryLeg{images: []promoter.ComposeImage{{URL: "x", Kind: imageryLegScreenshot}}}

	chain := &chainedComposeImageProvider{
		legs:     map[string]promoter.ComposeImageProvider{imageryLegScreenshot: screenshot},
		settings: stubSettings{testChainSetting: `not json`},
	}

	_, _ = chain.ComposeImages(context.Background(), promoter.ComposeImageRequest{EntityType: imageryEntityGuide, Count: 1})

	if !screenshot.called {
		t.Fatal("unparsable chain config must fall back to shipped defaults")
	}
}

func TestChainedImageryOperatorPartialOverrideKeepsDefaults(t *testing.T) {
	t.Parallel()

	screenshot := &stubImageryLeg{images: []promoter.ComposeImage{{URL: "/media/serve/b/shot.png", Kind: imageryLegScreenshot}}}
	stock := &stubImageryLeg{images: []promoter.ComposeImage{{URL: testStockServeURL}}}

	chain := &chainedComposeImageProvider{
		legs: map[string]promoter.ComposeImageProvider{
			imageryLegScreenshot: screenshot,
			imageryLegStock:      stock,
		},
		settings: stubSettings{
			// Operator customizes guides only — wiki must keep its shipped
			// screenshot-first default rather than falling to stock-only.
			testChainSetting: `{"guide": ["stock"]}`,
		},
	}

	_, err := chain.ComposeImages(context.Background(), promoter.ComposeImageRequest{EntityType: imageryEntityWikiPage, Count: 1})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !screenshot.called {
		t.Fatal("partial operator override must not blank other types' shipped defaults")
	}
}

func TestTruncateAltTextRuneSafety(t *testing.T) {
	t.Parallel()

	// Multibyte titles — Côte d'Ivoire, Japanese portals — must never be
	// cut mid-rune: a byte-sliced truncation produces invalid UTF-8 in
	// reader-facing accessibility attributes.
	multibyte := "Côte d'Ivoire — Guide d'immigration pour les étudiants étrangers — 日本語ポータルガイド"
	out := truncateAltText(multibyte, 40)

	if !utf8.ValidString(out) {
		t.Fatalf("truncation produced invalid UTF-8: %q", out)
	}

	runeCount := len([]rune(out))
	if runeCount > 42 { // 40 + ellipsis + trim slack
		t.Fatalf("truncation exceeded limit: %d runes in %q", runeCount, out)
	}
}

func TestComposeGeneratedStyleForResolution(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		settings   composerImagerySettings
		entityType string
		want       string
	}{
		{
			name:       "nil settings resolve illustrative",
			settings:   nil,
			entityType: "wiki_page",
			want:       "illustrative",
		},
		{
			name:       "absent setting resolves illustrative",
			settings:   stubSettings{},
			entityType: "wiki_page",
			want:       "illustrative",
		},
		{
			name:       "mapped photographic type resolves photographic",
			settings:   stubSettings{"ai.image_generation.compose_styles": `{"wiki_page":"photographic"}`},
			entityType: "wiki_page",
			want:       "photographic",
		},
		{
			name:       "unmapped type stays illustrative beside a mapping",
			settings:   stubSettings{"ai.image_generation.compose_styles": `{"wiki_page":"photographic"}`},
			entityType: "guide",
			want:       "illustrative",
		},
		{
			name:       "explicit illustrative mapping resolves illustrative",
			settings:   stubSettings{"ai.image_generation.compose_styles": `{"guide":"illustrative","wiki_page":"photographic"}`},
			entityType: "guide",
			want:       "illustrative",
		},
		{
			name:       "invalid style value degrades to illustrative",
			settings:   stubSettings{"ai.image_generation.compose_styles": `{"wiki_page":"cinematic"}`},
			entityType: "wiki_page",
			want:       "illustrative",
		},
		{
			name:       "unparsable setting degrades to illustrative",
			settings:   stubSettings{"ai.image_generation.compose_styles": `not json`},
			entityType: "wiki_page",
			want:       "illustrative",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := &composeGeneratedImageProvider{settings: tc.settings}
			if got := provider.styleFor(context.Background(), tc.entityType); got != tc.want {
				t.Fatalf("styleFor(%q) = %q, want %q", tc.entityType, got, tc.want)
			}
		})
	}
}
