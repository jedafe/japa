package slug

import (
	"strings"
	"testing"
)

func TestSlugifyCanonicalForm(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"Hello World":          "hello-world",
		"Côte d'Ivoire":        "cote-divoire",
		"Sant Julià de Lòria":  "sant-julia-de-loria",
		"Łódź Sønderho Ærø":    "lodz-sonderho-aero",
		"Balıkesir ß":          "balikesir-ss",
		"under_score/slash":    "under-score-slash",
		"  Multiple   Spaces ": "multiple-spaces",
		"!!!":                  "untitled",
		"a\u20dd b":            "a-b",
	}
	for input, want := range tests {
		if got := Slugify(input); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestNormalizeHasNoFallback(t *testing.T) {
	t.Parallel()

	if got := Normalize("!!!"); got != "" {
		t.Fatalf("Normalize punctuation = %q, want empty", got)
	}
	if got := Slugify("!!!"); got != "untitled" {
		t.Fatalf("Slugify punctuation = %q, want untitled", got)
	}
}

func TestSlugifyLengthAndSuffix(t *testing.T) {
	t.Parallel()

	base := Slugify(strings.Repeat("a", 100))
	if len(base) != MaxLength {
		t.Fatalf("len(base) = %d, want %d", len(base), MaxLength)
	}
	if got := WithSuffix(base, 2); len(got) > MaxLength || strings.HasSuffix(got, "--2") {
		t.Fatalf("WithSuffix length/shape invalid: %q (%d)", got, len(got))
	}
	if got := WithSuffixText(base, "ng-12"); len(got) > MaxLength || !strings.HasSuffix(got, "-ng-12") {
		t.Fatalf("WithSuffixText length/shape invalid: %q (%d)", got, len(got))
	}
	if got := WithSuffixText(base, strings.Repeat("z", 100)); len(got) > MaxLength {
		t.Fatalf("WithSuffixText long suffix length invalid: %q (%d)", got, len(got))
	}
}
