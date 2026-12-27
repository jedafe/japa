package promoter

// researcher.go — the exported topic-research pipeline (spec 2026-12-23 §5,
// tool-guide alignment). The composer's research machinery — provider search
// as discovery-only, then SSRF-safe platform fetch of the result pages into
// visible-text passages — is the single research implementation for every
// machine authorship surface. Tool-guide services (arrival checklists,
// attestation pathways, housing guides, visa routes, credential checks)
// consume this researcher instead of formatting raw search snippets, so the
// evidence the model reads is fetched page text rather than a ranked title
// list — the difference between grounding and citation theater.

import (
	"context"
	"log/slog"
	"strings"
)

// TopicPassage is one fetched page's extracted evidence text. URL is the
// canonical citation; Text is the visible page body (already length-capped
// by the context builder).
type TopicPassage struct {
	URL  string
	Text string
}

// TopicResearcher runs the search-then-fetch pipeline outside composition.
// It is deliberately narrow: query in, passages out. Consumers own their
// prompt formatting, item parsing, and degradation posture.
type TopicResearcher struct {
	webSearch ComposeWebSearcher
	builder   *composeContextBuilder
}

// NewTopicResearcher builds the researcher over the platform's configured
// external search. A nil searcher disables research entirely — Research then
// returns an empty result with no error, matching the composer's own
// unconfigured-search degradation posture (spec 2026-12-23 §6: soft for
// availability, a quality outage operators must not tolerate silently).
func NewTopicResearcher(searcher ComposeWebSearcher) *TopicResearcher {
	return &TopicResearcher{
		webSearch: searcher,
		builder:   newComposeContextBuilder(),
	}
}

// Research searches for the topic and fetches the result pages, returning
// the passage corpus. Search failure is an error — the caller logs and
// degrades exactly as it does today. Empty results (no hits, every page
// walled or thin) are NOT an error: they return an empty slice so the caller
// cannot distinguish "search broken" from "nothing fetchable" — the honest
// posture, since only the former is operational.
func (r *TopicResearcher) Research(ctx context.Context, query string) ([]TopicPassage, error) {
	query = strings.TrimSpace(query)
	if query == "" || r == nil || r.webSearch == nil {
		return nil, nil
	}

	results, err := r.webSearch(ctx, query, 6)
	if err != nil {
		return nil, err
	}

	bundle := r.builder.buildTopicBundle(ctx, results)

	passages := make([]TopicPassage, 0, len(bundle.Passages))
	for _, p := range bundle.Passages {
		passages = append(passages, TopicPassage(p))
	}

	if len(passages) == 0 && len(results) > 0 {
		slog.Warn("topic research: search returned results but no pages were fetchable", "query", query)
	}

	return passages, nil
}

// passageExcerptCap bounds one passage's contribution to a prompt section.
// Composer passages arrive already capped at 7000 chars; multi-query tool
// prompts carry several passages, so each is excerpted further — enough for
// the facts a checklist item needs, bounded enough that three queries cannot
// crowd out the generation instructions.
const passageExcerptCap = 2000

// FormatPassagesSection renders one query's fetched passages into a
// prompt-consumable evidence block: the query, then per-source excerpts with
// their citation URLs. This is the shared formatting half of the tool-guide
// research unification — the triplicated per-service section builders it
// replaces formatted ranked snippets; this formats fetched evidence text.
func FormatPassagesSection(query string, passages []TopicPassage) string {
	if len(passages) == 0 {
		return ""
	}

	var sb strings.Builder

	sb.WriteString("Query: " + query + "\n")

	for _, p := range passages {
		text := p.Text
		if len([]rune(text)) > passageExcerptCap {
			runes := []rune(text)
			text = string(runes[:passageExcerptCap]) + "…"
		}

		sb.WriteString("\nSource: " + p.URL + "\n")
		sb.WriteString(text + "\n")
	}

	return sb.String()
}

// ResearchQueries runs the passage pipeline across several topic queries and
// assembles the grounded-research prompt section plus the deduplicated
// citation set — the shared replacement for the triplicated per-service
// runWebResearch/buildGroundedResearchSection copies. Per-query failures
// degrade softly (logged, skipped) because partial evidence is strictly
// better than none; only a total failure to produce any section returns the
// error posture callers already handle. The header is caller-supplied so
// each service keeps its established prompt wording.
func (r *TopicResearcher) ResearchQueries(ctx context.Context, queries []string, header string) (string, []string, error) {
	if r == nil {
		return "", nil, nil
	}

	var sections []string

	seenCitations := make(map[string]bool)

	var citations []string

	var firstErr error

	for _, q := range queries {
		passages, err := r.Research(ctx, q)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}

			slog.Warn("topic research: query failed — continuing with remaining queries", "query", q, "error", err)

			continue
		}

		section := FormatPassagesSection(q, passages)
		if section == "" {
			continue
		}

		sections = append(sections, section)

		for _, p := range passages {
			if !seenCitations[p.URL] {
				seenCitations[p.URL] = true

				citations = append(citations, p.URL)
			}
		}
	}

	if len(sections) == 0 {
		// No query produced evidence: surface the first error when every
		// query errored (operational failure the caller logs), else an empty
		// non-error result (nothing fetchable — generation proceeds without
		// research, exactly the established degradation posture).
		return "", nil, firstErr
	}

	var sb strings.Builder

	sb.WriteString(header)

	for _, sec := range sections {
		sb.WriteString(sec)
		sb.WriteString("\n\n")
	}

	if len(citations) > 0 {
		sb.WriteString("Sources:\n")

		for _, c := range citations {
			sb.WriteString("- " + c + "\n")
		}
	}

	return sb.String(), citations, nil
}
