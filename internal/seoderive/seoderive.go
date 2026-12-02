// Package seoderive holds the pure §43 seo_indexable substance-gate logic
// shared by the content service, the ingestion promoters, and the
// scheduled-publish worker. It is a leaf package by necessity: worker
// cannot import content (content enqueues worker tasks — a cycle), so the
// derivation lives here and every layer delegates. The content-type
// literals mirror the constants in internal/content — they are immutable
// spec strings (§14); duplicating them is what keeps this package leaf.
package seoderive

import (
	"encoding/json"
	"strings"

	"github.com/jedafe/japa/internal/bots"
)

// DerivableContentType reports whether the word-count derivation governs a
// content type. Discussions/forum threads derive through the discussion
// quality gate (their substance is the comment stream); comparisons
// through the JCE depth-aware path; non-prose types (video, job listings,
// events, service listings, achievements, roadmap rows) keep the editorial
// toggle because their substance lives in media or structured fields.
func DerivableContentType(contentType string) bool {
	switch contentType {
	case "discussion", "forum_thread", "comparison":
		return false
	case "video", "job_listing", "event", "service_listing", "achievement", "roadmap":
		return false
	}
	return true
}

// ProseIndexable is the pure §43 substance gate: published + public +
// body words past the per-type threshold.
func ProseIndexable(status, visibility, body string, minWords int) bool {
	return status == "published" && visibility == "public" &&
		len(strings.Fields(body)) >= minWords
}

// MinWordsForType resolves the §43 gate for a prose type:
// seo.sitemap.{type}_min_words where the type has its own key, else the
// content fallback. lookup mirrors system_settings access (key, default) —
// pass a default-echo func for spec defaults.
func MinWordsForType(lookup func(key string, def int) int, contentType string) int {
	def := bots.DefaultSitemapQualityConfig()
	minWords := lookup("seo.sitemap.content_min_words", def.MinWords)
	switch contentType {
	case "blog_post":
		minWords = lookup("seo.sitemap.blog_min_words", def.BlogMinWords)
	case "story":
		minWords = lookup("seo.sitemap.story_min_words", def.StoryMinWords)
	case "list":
		minWords = lookup("seo.sitemap.list_min_words", def.ListMinWords)
	case "guide":
		minWords = lookup("seo.sitemap.guide_min_words", def.GuideMinWords)
	}
	return minWords
}

// ManualLocked reports whether the field_values bag carries the sticky
// manual-override marker — a row an editor explicitly pinned must not be
// re-derived by any write path.
func ManualLocked(fieldValues []byte) bool {
	if len(fieldValues) == 0 {
		return false
	}
	var m map[string]any
	if err := json.Unmarshal(fieldValues, &m); err != nil {
		return false
	}
	v, ok := m["_seo_indexable_manual"].(bool)
	return ok && v
}

// DefaultGuideMinWords is the §43 spec default for guide substance.
func DefaultGuideMinWords() int {
	return bots.DefaultSitemapQualityConfig().GuideMinWords
}

// DefaultContentMinWords is the §43 fallback for prose types without
// their own key.
func DefaultContentMinWords() int {
	return bots.DefaultSitemapQualityConfig().MinWords
}
