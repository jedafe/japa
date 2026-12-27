package promoter

import (
	"strings"
	"testing"
)

func TestDistillSearchQuery_EditorialProse(t *testing.T) {
	t.Parallel()

	in := "What Nigerian students arriving in Toronto need to know about winter clothing — practical first-winter guidance with current 2026 price ranges"
	got := distillSearchQuery(in, 8)

	// Content words survive in order, function words gone, year retained.
	wantTokens := []string{"nigerian", "students", "toronto", "winter", "clothing", "2026"}
	for _, token := range wantTokens {
		if !containsToken(got, token) {
			t.Fatalf("distilled query %q missing %q", got, token)
		}
	}

	for _, stop := range []string{"what", "need", "know", "about", "the", "to", "with"} {
		if containsToken(got, stop) {
			t.Fatalf("distilled query %q must not carry stopword %q", got, stop)
		}
	}
}

func TestDistillSearchQuery_CapsAtMaxTerms(t *testing.T) {
	t.Parallel()

	in := "nigerian students toronto winter clothing boots coats layering pricing budgeting shopping guide"
	got := distillSearchQuery(in, 5)

	if n := len(splitTokens(got)); n != 5 {
		t.Fatalf("expected exactly 5 terms, got %d in %q", n, got)
	}
}

func TestDistillSearchQuery_ShortQueryPassesThrough(t *testing.T) {
	t.Parallel()

	got := distillSearchQuery("canada express entry proof of funds 2026", 8)
	if got != "canada express entry proof funds 2026" {
		t.Fatalf("terse queries should survive nearly verbatim (only 'of' drops), got %q", got)
	}
}

func TestDistillSearchQuery_DedupesRepeatedTerms(t *testing.T) {
	t.Parallel()

	input := strings.Repeat("winter ", 3) + "clothing winter" // repetition is the fixture, not an accident

	got := distillSearchQuery(input, 8)
	if n := len(splitTokens(got)); n != 2 {
		t.Fatalf("duplicates must collapse: got %q", got)
	}
}

func TestDistillSearchQuery_AllStopwordsFallsBack(t *testing.T) {
	t.Parallel()

	got := distillSearchQuery("the and of in", 4)
	if got == "" {
		t.Fatal("pure-stopword input must fall back to raw tokens rather than empty")
	}
}

func TestDistillSearchQuery_EmptyInput(t *testing.T) {
	t.Parallel()

	if got := distillSearchQuery("", 8); got != "" {
		t.Fatalf("empty input yields empty output, got %q", got)
	}

	if got := distillSearchQuery("— — —", 8); got != "" {
		t.Fatalf("punctuation-only input yields empty output, got %q", got)
	}
}

func splitTokens(s string) []string {
	return composeQueryTokenPattern.FindAllString(s, -1)
}

func containsToken(query, token string) bool {
	for _, q := range splitTokens(query) {
		if q == token {
			return true
		}
	}

	return false
}

func TestStripYearTokens(t *testing.T) {
	t.Parallel()

	if got := stripYearTokens("toronto winter clothing 2026"); got != "toronto winter clothing" {
		t.Fatalf("years must strip for imagery queries, got %q", got)
	}

	if got := stripYearTokens("no years here"); got != "no years here" {
		t.Fatalf("non-year content untouched, got %q", got)
	}
}
