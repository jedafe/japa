package seoderive

import "testing"

func TestDerivableContentType(t *testing.T) {
	t.Parallel()

	for _, contentType := range []string{"discussion", "forum_thread", "comparison", "video", "job_listing", "event", "service_listing", "achievement", "roadmap"} {
		if DerivableContentType(contentType) {
			t.Errorf("%q must not use the prose word-count derivation", contentType)
		}
	}
	for _, contentType := range []string{"guide", "story", "list", "news", "blog_post"} {
		if !DerivableContentType(contentType) {
			t.Errorf("%q must use the prose word-count derivation", contentType)
		}
	}
}

func TestProseIndexable(t *testing.T) {
	t.Parallel()

	body := "one two three"
	if !ProseIndexable("published", "public", body, 3) {
		t.Fatal("published public prose at the threshold must be indexable")
	}
	if ProseIndexable("scheduled", "public", body, 3) {
		t.Fatal("scheduled prose must not be indexable")
	}
	if ProseIndexable("published", "private", body, 3) {
		t.Fatal("private prose must not be indexable")
	}
	if ProseIndexable("published", "public", body, 4) {
		t.Fatal("prose below the threshold must not be indexable")
	}
}

func TestManualLocked(t *testing.T) {
	t.Parallel()

	if !ManualLocked([]byte(`{"_seo_indexable_manual":true}`)) {
		t.Fatal("true marker must lock manual mode")
	}
	if ManualLocked([]byte(`{"_seo_indexable_manual":false}`)) {
		t.Fatal("false marker must not lock manual mode")
	}
	if ManualLocked([]byte(`{"editorial":true}`)) || ManualLocked([]byte(`not-json`)) {
		t.Fatal("missing or corrupt markers must not lock manual mode")
	}
}

func TestMinWordsForTypeUsesSpecificThenFallbackKeys(t *testing.T) {
	t.Parallel()

	values := map[string]int{
		"seo.sitemap.content_min_words": 100,
		"seo.sitemap.guide_min_words":   250,
	}
	lookup := func(key string, def int) int {
		if v, ok := values[key]; ok {
			return v
		}
		return def
	}
	if got := MinWordsForType(lookup, "guide"); got != 250 {
		t.Fatalf("guide threshold = %d, want 250", got)
	}
	if got := MinWordsForType(lookup, "news"); got != 100 {
		t.Fatalf("fallback threshold = %d, want 100", got)
	}
}
