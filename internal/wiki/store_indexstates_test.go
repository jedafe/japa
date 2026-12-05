package wiki

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

// tiptapDoc builds a minimal TipTap doc whose paragraphs carry exactly the
// given words (one paragraph per 40-word chunk, mirroring real editor
// output shape).
func tiptapDoc(words int) string {
	chunk := []string{}
	paras := []string{}
	remaining := words
	for remaining > 0 {
		n := min(remaining, 40)
		words40 := make([]string, n)
		for i := range words40 {
			words40[i] = "word"
		}
		chunk = append(chunk, strings.Join(words40, " "))
		paras = append(paras, fmt.Sprintf(`{"type":"paragraph","content":[{"type":"text","text":%q}]}`, chunk[len(chunk)-1]))
		remaining -= n
	}
	return `{"type":"doc","content":[` + strings.Join(paras, ",") + `]}`
}

// TestPageIndexStates_WordFloorMatchesDetailContract is the regression test
// for the index-listing-vs-detail indexable divergence: the batch SQL path
// double-counted TipTap text nodes (postgres `**` accessor duplication), so
// a page below the min-words floor passed in the listing while the detail
// endpoint — counting in Go — correctly rejected it. The batch contract must
// match the Go reference count.
func TestPageIndexStates_WordFloorMatchesDetailContract(t *testing.T) {
	store, database := opsTestStore(t)
	ctx := t.Context()
	fx := seedOpsFixture(t, ctx, database)

	// 175 words — below the 250 default floor but above half of it, so the
	// pre-fix double count (350) passed while the true count fails.
	content := tiptapDoc(175)

	var revID pgtype.UUID
	if err := database.Writer.QueryRow(ctx,
		`INSERT INTO wiki_revisions (id, wiki_page_id, content, status, kind, submitted_by, created_at)
		 VALUES (gen_random_uuid(), $1, $2::jsonb, 'approved', 'content', $3, now())
		 RETURNING id`,
		fx.pageID, content, fx.userID).Scan(&revID); err != nil {
		t.Fatalf("seed revision: %v", err)
	}

	states, err := store.PageIndexStates(ctx, fx.spaceID, 250)
	if err != nil {
		t.Fatalf("PageIndexStates: %v", err)
	}

	// The true count is 175 < 250 — the page must NOT be indexable.
	var slug string
	if err := database.Writer.QueryRow(ctx, `SELECT slug FROM wiki_pages WHERE id = $1`, fx.pageID).Scan(&slug); err != nil {
		t.Fatalf("read slug: %v", err)
	}
	if states[slug] {
		t.Errorf("page with 175 words reported indexable at a 250 floor — batch count inflated")
	}

	// Control: 300 words must pass in both directions.
	content2 := tiptapDoc(300)
	if _, err := database.Writer.Exec(ctx,
		`INSERT INTO wiki_revisions (id, wiki_page_id, content, status, kind, submitted_by, created_at)
		 VALUES (gen_random_uuid(), $1, $2::jsonb, 'approved', 'content', $3, now() + interval '1 second')`,
		fx.pageID, content2, fx.userID); err != nil {
		t.Fatalf("seed revision 2: %v", err)
	}

	states, err = store.PageIndexStates(ctx, fx.spaceID, 250)
	if err != nil {
		t.Fatalf("PageIndexStates 2: %v", err)
	}
	if !states[slug] {
		t.Errorf("page with 300 words reported NOT indexable at a 250 floor — batch count broken")
	}
}

// TestWikiTiptapText_NoDuplication pins the extraction primitive directly:
// every text node must appear exactly once regardless of nesting depth.
func TestWikiTiptapText_NoDuplication(t *testing.T) {
	_, database := opsTestStore(t)
	ctx := t.Context()

	// Deeply nested: list → listItem → paragraph → text (three array levels).
	nested := `{"type":"doc","content":[{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"alpha beta"}]}]}]}]}`

	var text string
	if err := database.Writer.QueryRow(ctx, `SELECT wiki_tiptap_text($1::jsonb)`, nested).Scan(&text); err != nil {
		t.Fatalf("wiki_tiptap_text: %v", err)
	}
	if got := strings.Count(text, "alpha"); got != 1 {
		t.Errorf("text node extracted %d times — duplication still present (text=%q)", got, text)
	}

	var count int
	if err := database.Writer.QueryRow(ctx, `SELECT wiki_revision_word_count($1::jsonb)`, nested).Scan(&count); err != nil {
		t.Fatalf("wiki_revision_word_count: %v", err)
	}
	if count != 2 {
		t.Errorf("word count = %d, want 2", count)
	}

	// Bare string content passes through (markdown legacy).
	var bare int
	if err := database.Writer.QueryRow(ctx, `SELECT wiki_revision_word_count($1::jsonb)`, `"one two three"`).Scan(&bare); err != nil {
		t.Fatalf("bare count: %v", err)
	}
	if bare != 3 {
		t.Errorf("bare string count = %d, want 3", bare)
	}

	// Empty content counts zero, not one.
	var zero int
	if err := database.Writer.QueryRow(ctx, `SELECT wiki_revision_word_count($1::jsonb)`, `""`).Scan(&zero); err != nil {
		t.Fatalf("empty count: %v", err)
	}
	if zero != 0 {
		t.Errorf("empty string count = %d, want 0", zero)
	}
}
