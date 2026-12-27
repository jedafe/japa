package promoter

import (
	"regexp"
	"strings"
)

// Ref: .jeos/specs/2026-12-23-unified-composition-architecture.md (Amendment 3 —
// query distillation). Editorial prose — topic prompts, article titles — is a
// poor search query verbatim: function words dilute the keyword signal for
// both web research and stock imagery. Distillation is deterministic query
// hygiene, deliberately not a model turn.

// composeQueryTokenPattern extracts alphanumeric tokens; punctuation,
// em-dashes, and connectors become separators.
var composeQueryTokenPattern = regexp.MustCompile(`[a-z0-9]+`)

// composeQueryStopwords are English function words and editorial filler verbs
// that carry no search signal. The list is deliberately conservative — nouns
// stay even when generic ("guide", "things") because they still bias search
// toward the right corpus.
var composeQueryStopwords = map[string]bool{
	"a": true, "an": true, "the": true, "and": true, "or": true, "but": true,
	"of": true, "in": true, "on": true, "at": true, "to": true, "for": true,
	"with": true, "without": true, "by": true, "from": true, "as": true,
	"is": true, "are": true, "was": true, "were": true, "be": true, "been": true,
	"do": true, "does": true, "did": true, "have": true, "has": true, "had": true,
	"what": true, "when": true, "where": true, "which": true, "who": true, "how": true, "why": true,
	"need": true, "needs": true, "know": true, "should": true, "must": true, "can": true, "could": true, "will": true, "would": true,
	"you": true, "your": true, "yours": true, "we": true, "they": true, "them": true, "their": true,
	"it": true, "its": true, "this": true, "that": true, "these": true, "those": true,
	"about": true, "into": true, "over": true, "under": true, "between": true, "through": true,
	"if": true, "then": true, "than": true, "so": true, "such": true, "not": true, "no": true,
	"all": true, "any": true, "some": true, "every": true, "each": true, "both": true, "few": true, "more": true, "most": true,
	// Editorial headline filler — adjectives/adverbs that decorate titles
	// without adding search signal.
	"practical": true, "current": true, "complete": true, "ultimate": true,
	"essential": true, "comprehensive": true, "best": true, "latest": true,
}

// isYearToken reports whether the token looks like a calendar year.
func isYearToken(token string) bool {
	if len(token) != 4 {
		return false
	}

	return (token[0] == '1' && token[1] == '9') || (token[0] == '2' && token[1] == '0')
}

// distillSearchQuery condenses editorial prose into a terse keyword query:
// lowercase tokens, stopwords stripped, order preserved, duplicates removed,
// capped at maxTerms significant tokens. Years and other numerics survive —
// freshness-sensitive topics ("proof of funds 2026") depend on them. When
// distillation would empty the query entirely (a title of pure function
// words), the first maxTerms raw tokens are the fallback — a weak query beats
// no query.
func distillSearchQuery(prose string, maxTerms int) string {
	lower := strings.ToLower(prose)
	tokens := composeQueryTokenPattern.FindAllString(lower, -1)

	if len(tokens) == 0 || maxTerms <= 0 {
		return ""
	}

	years := collectYearTokens(tokens)
	kept := collectContentTokens(tokens, contentCapFor(maxTerms, years))
	kept = append(kept, years...)

	if len(kept) == 0 {
		kept = tokens
		if len(kept) > maxTerms {
			kept = kept[:maxTerms]
		}
	}

	return strings.Join(kept, " ")
}

// collectYearTokens returns the distinct calendar-year tokens in order.
// Years carry freshness signal disproportionate to their position in the
// prose — they are scanned in a first pass so the term cap reserves their
// slots instead of squeezing them out.
func collectYearTokens(tokens []string) []string {
	yearSeen := map[string]bool{}
	years := make([]string, 0, 2)

	for _, token := range tokens {
		if isYearToken(token) && !yearSeen[token] {
			yearSeen[token] = true
			years = append(years, token)
		}
	}

	return years
}

// contentCapFor budgets non-year terms after reserving year slots, always
// leaving room for at least one content term.
func contentCapFor(maxTerms int, years []string) int {
	contentCap := maxTerms - len(years)
	if contentCap < 1 {
		return 1
	}

	return contentCap
}

// collectContentTokens keeps the first limit significant non-year tokens in
// order, dropping stopwords and duplicates.
func collectContentTokens(tokens []string, limit int) []string {
	seen := map[string]bool{}
	kept := make([]string, 0, limit)

	for _, token := range tokens {
		if len(kept) >= limit {
			break
		}

		if composeQueryStopwords[token] || len(token) < 2 {
			continue
		}

		if isYearToken(token) || seen[token] {
			continue
		}

		seen[token] = true
		kept = append(kept, token)
	}

	return kept
}

// stripYearTokens removes calendar-year tokens from a distilled query —
// freshness signal for research, pure noise for stock imagery whose tags
// are not time-indexed.
func stripYearTokens(query string) string {
	terms := strings.Fields(query)
	kept := terms[:0]

	for _, term := range terms {
		if !isYearToken(term) {
			kept = append(kept, term)
		}
	}

	return strings.Join(kept, " ")
}
