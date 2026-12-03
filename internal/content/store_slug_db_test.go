package content

// DB integration coverage for canonical slug writes, case-insensitive
// uniqueness, and redirect lookup. Runs when JC_TEST_DATABASE_URL (or
// JC_DATABASE_URL) points at a migrated database; skips otherwise.

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestDBContentSlugNormalizationCaseUniquenessAndRedirect(t *testing.T) {
	d := cmpSeoTestDB(t)
	ctx := context.Background()
	svc := NewService(d)
	author := cmpSeoTestUser(t, ctx, d)
	uniq := fmt.Sprintf("%d", time.Now().UnixNano())

	first, err := svc.CreateContent(ctx, CreateContentInput{
		AuthorID:    author,
		ContentType: TypeBlogPost,
		Title:       "Slug normalization " + uniq,
		Slug:        "My Mixed SLUG!! " + uniq,
		Body:        "first body " + uniq,
		Status:      StatusDraft,
		Visibility:  VisibilityPublic,
	})
	if err != nil {
		t.Fatalf("CreateContent first: %v", err)
	}
	wantFirst := "my-mixed-slug-" + uniq
	if first.Slug != wantFirst {
		t.Fatalf("first slug = %q, want canonical %q", first.Slug, wantFirst)
	}

	second, err := svc.CreateContent(ctx, CreateContentInput{
		AuthorID:    author,
		ContentType: TypeBlogPost,
		Title:       "Slug normalization duplicate " + uniq,
		Slug:        "MY-mixed-slug-" + uniq,
		Body:        "second body " + uniq,
		Status:      StatusDraft,
		Visibility:  VisibilityPublic,
	})
	if err != nil {
		t.Fatalf("CreateContent case-variant duplicate: %v", err)
	}
	if second.Slug != wantFirst+"-2" {
		t.Fatalf("case-variant duplicate slug = %q, want %q", second.Slug, wantFirst+"-2")
	}

	t.Cleanup(func() {
		cctx := context.Background()
		d.Writer.Exec(cctx, `DELETE FROM slug_history WHERE entity_type='content' AND entity_id = ANY($1::uuid[])`, []string{first.ID.String(), second.ID.String()})
		d.Writer.Exec(cctx, `DELETE FROM contents WHERE id = ANY($1::uuid[])`, []string{first.ID.String(), second.ID.String()})
	})

	updated, err := svc.UpdateContent(ctx, first.ID, author, UpdateContentInput{
		Title:      "Slug normalization renamed " + uniq,
		Slug:       "Côte d'Ivoire Test " + uniq,
		Body:       "renamed body " + uniq,
		Status:     StatusDraft,
		Visibility: VisibilityPublic,
	}, true)
	if err != nil {
		t.Fatalf("UpdateContent rename: %v", err)
	}
	wantRenamed := "cote-divoire-test-" + uniq
	if updated.Slug != wantRenamed {
		t.Fatalf("renamed slug = %q, want accent-folded %q", updated.Slug, wantRenamed)
	}

	newSlug, found := svc.ResolveSlugRedirect(ctx, EntityContent, "MY-MIXED-SLUG-"+uniq)
	if !found || newSlug != wantRenamed {
		t.Fatalf("ResolveSlugRedirect uppercase old slug = %q, %v; want %q, true", newSlug, found, wantRenamed)
	}
}
