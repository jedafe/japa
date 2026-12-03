// Package slug owns the canonical public URL slug normalizer shared by the
// backend. It is deliberately dependency-free so low-level packages can use
// it without importing the content domain.
// Ref: japaconnect-engineering/conventions/slug-policy.md
package slug

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

var (
	invalidChars           = regexp.MustCompile(`[^a-z0-9-]+`)
	multipleHyphens        = regexp.MustCompile(`-{2,}`)
	leadingTrailingHyphens = regexp.MustCompile(`^-+|-+$`)
)

// MaxLength bounds generated slugs so canonical URLs stay shareable. The
// slug is ASCII-only by the time truncation runs, so byte slicing cannot
// split a multi-byte rune.
const MaxLength = 80

// Slugify converts free-form text into a canonical public URL slug:
// lowercase ASCII, hyphenated, alphanumeric only. Apostrophes are elided,
// Latin accents are folded, and punctuation/whitespace runs collapse to one
// hyphen. Empty or unusable input returns "untitled".
func Slugify(input string) string {
	s := strings.ToLower(strings.TrimSpace(input))
	s = strings.NewReplacer("'", "", "’", "", "‘", "", "`", "").Replace(s)
	s = norm.NFD.String(s)
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, s)
	s = invalidChars.ReplaceAllString(s, "-")
	s = multipleHyphens.ReplaceAllString(s, "-")
	s = leadingTrailingHyphens.ReplaceAllString(s, "")

	if len(s) > MaxLength {
		s = leadingTrailingHyphens.ReplaceAllString(s[:MaxLength], "")
	}
	if s == "" {
		return "untitled"
	}

	return s
}

// WithSuffix appends a numeric collision suffix without exceeding MaxLength.
func WithSuffix(base string, n int) string {
	suffix := "-" + strconv.Itoa(n)
	trimmed := base
	if len(trimmed)+len(suffix) > MaxLength {
		trimmed = leadingTrailingHyphens.ReplaceAllString(trimmed[:MaxLength-len(suffix)], "")
	}
	return trimmed + suffix
}
