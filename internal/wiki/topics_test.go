package wiki

import (
	"reflect"
	"strings"
	"testing"
)

func TestTopicLabelForDisplay_StripsNameToken(t *testing.T) {
	if got := topicLabelForDisplay("{name} Visa Routes"); got != "Visa Routes" {
		t.Fatalf("want token stripped, got %q", got)
	}
	if got := topicLabelForDisplay("Cost of Living"); got != "Cost of Living" {
		t.Fatalf("plain label must pass through, got %q", got)
	}
}

func TestHumanizeTopicToken(t *testing.T) {
	if got := humanizeTopicToken("cost_of_living"); got != "Cost Of Living" {
		t.Fatalf("want title-cased token, got %q", got)
	}
	if got := humanizeTopicToken("overview"); got != "Overview" {
		t.Fatalf("single word passes through title-cased, got %q", got)
	}
}

func TestMergeTopicRows_DropsZeroCountAndSorts(t *testing.T) {
	counts := []topicCountRow{
		{Category: "cost_of_living", PageCount: 5, SpaceCount: 2},
		{Category: "overview", PageCount: 9, SpaceCount: 8},
		{Category: "ghost", PageCount: 0, SpaceCount: 0},
	}
	presentation := map[string]topicPresentationRow{
		"cost_of_living": {Label: "Cost of Living", Icon: "wallet"},
		// overview has NO presentation row — exercises the humanized fallback
	}

	out := mergeTopicRows(counts, presentation, nil)

	if len(out) != 2 {
		t.Fatalf("zero-count rows must drop — want 2 rows, got %d", len(out))
	}
	// overview first: higher page_count wins even without a presentation row
	if out[0].Category != "overview" {
		t.Fatalf("want overview first by count, got %q", out[0].Category)
	}
	if out[0].Label != "Overview" {
		t.Fatalf("missing presentation must fall back to humanized token, got %q", out[0].Label)
	}
	if out[1].Category != "cost_of_living" || out[1].Label != "Cost of Living" || out[1].Icon != "wallet" {
		t.Fatalf("presentation row must map through, got %+v", out[1])
	}
	if out[1].GuideCategories == nil {
		t.Fatal("guide_categories must never be nil — empty array, not null")
	}
}

func TestMergeTopicRows_LabelTiebreak(t *testing.T) {
	counts := []topicCountRow{
		{Category: "zzz", PageCount: 4, SpaceCount: 1},
		{Category: "aaa", PageCount: 4, SpaceCount: 1},
	}
	presentation := map[string]topicPresentationRow{
		"zzz": {Label: "Alpha"},
		"aaa": {Label: "Zulu"},
	}

	out := mergeTopicRows(counts, presentation, nil)

	// Equal counts → label ASC tiebreak: "Alpha" (zzz) before "Zulu" (aaa)
	if out[0].Category != "zzz" {
		t.Fatalf("label tiebreak failed — want zzz first, got %q", out[0].Category)
	}
}

func TestMergeTopicRows_GuideCategoriesResolve(t *testing.T) {
	counts := []topicCountRow{{Category: "visas", PageCount: 3, SpaceCount: 1}}
	resolver := func(cat string) []string {
		if cat == "visas" {
			return []string{"immigration"}
		}
		return nil
	}

	out := mergeTopicRows(counts, nil, resolver)
	if !reflect.DeepEqual(out[0].GuideCategories, []string{"immigration"}) {
		t.Fatalf("resolver output must land on the row, got %v", out[0].GuideCategories)
	}
}

func TestValidTopicCategory(t *testing.T) {
	for _, ok := range []string{"cost_of_living", "overview", "a", "visa2"} {
		if !validTopicCategory.MatchString(ok) {
			t.Fatalf("%q must validate as a category token", ok)
		}
	}
	for _, bad := range []string{"", "Cost_Of_Living", "has-dash", "has space", "../x", "unicode_é"} {
		if validTopicCategory.MatchString(bad) {
			t.Fatalf("%q must NOT validate — malformed tokens 400, not empty pages", bad)
		}
	}
}

func TestTopicExcerpt_TrimsAtWordBoundary(t *testing.T) {
	long := strings.Repeat("word ", 60) // 300 chars
	got := topicExcerpt(long, 160)
	if len(got) > 160 {
		t.Fatalf("excerpt exceeds cap: %d", len(got))
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("excerpt must end with ellipsis, got %q", got[len(got)-10:])
	}
	if strings.HasSuffix(strings.TrimSuffix(got, "…"), "wor") {
		t.Fatalf("excerpt cut mid-word: %q", got)
	}
}

func TestTopicExcerpt_ShortTextPassthrough(t *testing.T) {
	if got := topicExcerpt("short text", 160); got != "short text" {
		t.Fatalf("short text passes through without ellipsis, got %q", got)
	}
}

func TestReadMinutes(t *testing.T) {
	if got := readMinutes(""); got != 0 {
		t.Fatalf("empty prose → 0 minutes (row hides it), got %d", got)
	}
	if got := readMinutes(strings.Repeat("word ", 200)); got != 1 {
		t.Fatalf("200 words → 1 minute floor, got %d", got)
	}
	if got := readMinutes(strings.Repeat("word ", 450)); got != 3 {
		t.Fatalf("450 words → ceil(450/200)=3, got %d", got)
	}
}

func TestClampWikiMinWords(t *testing.T) {
	// Negative floors are meaningless — 0 already disables the gate.
	if got := clampWikiMinWords(-5); got != 0 {
		t.Fatalf("negative clamps to 0, got %d", got)
	}
	// Untouched inside the sane band.
	if got := clampWikiMinWords(250); got != 250 {
		t.Fatalf("250 passes through, got %d", got)
	}
	// Past-2^31 settings must saturate, never wrap negative through the
	// int32 narrowing at the sqlc boundary (which would disable the floor).
	if got := clampWikiMinWords(1 << 33); got != 1_000_000 {
		t.Fatalf("huge values saturate at 1M, got %d", got)
	}
	if got := clampWikiMinWords(1_000_000); got != 1_000_000 {
		t.Fatalf("the cap itself is exact, got %d", got)
	}
}

func TestTopicLabelForDisplay_MidLabelToken(t *testing.T) {
	t.Parallel()
	// Mid-label tokens must not leak the raw placeholder either — the
	// prefix-only strip left "Embassies & Consulates in {name}" visible.
	if got := topicLabelForDisplay("Embassies & Consulates in {name}"); got == "Embassies & Consulates in {name}" || strings.Contains(got, "{name}") {
		t.Fatalf("mid-label token must be stripped, got %q", got)
	}
	if got := topicLabelForDisplay("{name} Cities"); got != "Cities" {
		t.Fatalf("prefix token still stripped, got %q", got)
	}
}
