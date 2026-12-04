package jobs

import (
	"errors"
	"strings"
	"testing"

	slugpkg "github.com/jedafe/japa/internal/slug"
)

func TestNormalizeJobSlugInput(t *testing.T) {
	got, err := normalizeJobSlugInput(" Senior Golang Engineer — Côte d'Ivoire ")
	if err != nil {
		t.Fatalf("normalizeJobSlugInput: %v", err)
	}
	if got != "senior-golang-engineer-cote-divoire" {
		t.Fatalf("normalized slug = %q", got)
	}
	if len(got) > slugpkg.MaxLength {
		t.Fatalf("normalized slug exceeds %d bytes", slugpkg.MaxLength)
	}
}

func TestNormalizeJobSlugInputRejectsPunctuationOnly(t *testing.T) {
	if _, err := normalizeJobSlugInput(" —— "); !errors.Is(err, ErrInvalidFieldValue) {
		t.Fatalf("normalizeJobSlugInput punctuation error = %v, want ErrInvalidFieldValue", err)
	}
}

func TestGenerateJobSlugUsesCanonicalFolding(t *testing.T) {
	got := generateJobSlug("Łódź Sønderho Ærø")
	if got != "lodz-sonderho-aero" {
		t.Fatalf("generateJobSlug = %q", got)
	}
	if strings.ContainsAny(got, " _") {
		t.Fatalf("generateJobSlug contains noncanonical whitespace/underscore: %q", got)
	}
}
