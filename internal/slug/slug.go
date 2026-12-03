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

// latinASCII folds common Latin letters that have no NFD ASCII
// decomposition. Keep this mapping aligned with packages/ui/src/slug.ts.
var latinASCII = strings.NewReplacer(
	"ı", "i",
	"đ", "d",
	"ø", "o",
	"ð", "d",
	"þ", "th",
	"ł", "l",
	"æ", "ae",
	"œ", "oe",
	"ß", "ss",
	"ŋ", "n",
	"ħ", "h",
	"ə", "e",
	"ș", "s",
	"ț", "t",
	"ŭ", "u",
)

// Normalize converts free-form text into canonical public slug form without
// applying a fallback: input with no usable ASCII letters or digits returns
// "". Use Slugify for generated slugs, and Normalize for caller-supplied
// slugs that should fail validation when nothing usable remains.
func Normalize(input string) string {
	s := strings.ToLower(strings.TrimSpace(input))
	s = strings.NewReplacer("'", "", "’", "", "‘", "", "`", "").Replace(s)
	s = latinASCII.Replace(s)
	s = norm.NFD.String(s)
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.M, r) {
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

	return s
}

// Slugify converts free-form text into a canonical public URL slug. Empty
// or unusable input returns "untitled" for generated slugs.
func Slugify(input string) string {
	if s := Normalize(input); s != "" {
		return s
	}

	return "untitled"
}

// WithSuffixText appends a textual collision suffix without exceeding
// MaxLength. Both parts are normalized; an empty suffix returns the base.
func WithSuffixText(base, suffix string) string {
	base = Normalize(base)
	if base == "" {
		base = "untitled"
	}
	suffix = Normalize(suffix)
	if suffix == "" {
		return base
	}
	// Reserve at least one base character and the joining hyphen even for a
	// pathologically long suffix; otherwise the truncation below could slice
	// at a negative bound.
	if len(suffix) > MaxLength-2 {
		suffix = leadingTrailingHyphens.ReplaceAllString(suffix[:MaxLength-2], "")
		if suffix == "" {
			return base
		}
	}

	extra := len(suffix) + 1
	if len(base)+extra > MaxLength {
		base = leadingTrailingHyphens.ReplaceAllString(base[:MaxLength-extra], "")
	}

	return base + "-" + suffix
}

// WithSuffix appends a numeric collision suffix without exceeding MaxLength.
func WithSuffix(base string, n int) string {
	return WithSuffixText(base, strconv.Itoa(n))
}
