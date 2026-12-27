package main

import (
	"strings"
	"testing"
)

func TestStripImageEmbedRemovesEmbedAndCredit(t *testing.T) {
	t.Parallel()

	body := "First paragraph.\n\n![archival photo](http://x/media/serve/b/img.jpg)\n*Photo by [A](http://a) via [openverse](http://o).*\n\n## Next section\n\nMore text."
	got, removed := stripImageEmbed(body, "img.jpg")

	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}

	want := "First paragraph.\n\n## Next section\n\nMore text."
	if got != want {
		t.Errorf("stripped body mismatch:\n got: %q\nwant: %q", got, want)
	}
}

func TestStripImageEmbedLeavesUntouchedBlankRunsAlone(t *testing.T) {
	t.Parallel()

	// A triple newline elsewhere in the document must survive — the excision
	// is surgical, not a document-wide collapse.
	body := "Intro.\n\n\n![x](http://x/frag.jpg)\n\n## End."
	got, removed := stripImageEmbed(body, "frag.jpg")

	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}

	if !strings.Contains(got, "Intro.\n\n\n") {
		t.Errorf("unrelated blank-line run was collapsed: %q", got)
	}
}

func TestStripImageEmbedKeepsNonMatchingEmbeds(t *testing.T) {
	t.Parallel()

	body := "Text.\n\n![good](http://x/other.jpg)\n\nEnd."
	got, removed := stripImageEmbed(body, "absent-fragment")

	if removed != 0 {
		t.Fatalf("removed = %d, want 0", removed)
	}

	if got != body {
		t.Errorf("body changed when nothing matched:\n got: %q\nwant: %q", got, body)
	}
}
