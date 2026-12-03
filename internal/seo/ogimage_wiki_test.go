package seo

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestLookupWikiPage_ReadabilityContract pins the wiki OG lookup contract:
// locking is an edit restriction, not a visibility restriction, while a page
// without approved prose is still a stub and must not mint a title card.
func TestLookupWikiPage_ReadabilityContract(t *testing.T) {
	t.Parallel()

	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set; skipping integration test")
	}

	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	defer pool.Close()

	var suffix string
	if err := pool.QueryRow(ctx, `SELECT left(replace(gen_random_uuid()::text, '-', ''), 12)`).Scan(&suffix); err != nil {
		t.Fatalf("test id: %v", err)
	}

	var entityID string
	if err := pool.QueryRow(ctx, `SELECT gen_random_uuid()::text`).Scan(&entityID); err != nil {
		t.Fatalf("entity id: %v", err)
	}

	var pageID string
	err = pool.QueryRow(ctx,
		`INSERT INTO wiki_pages (entity_type,entity_id,slug,title,category,is_active,is_locked)
		 VALUES ('visa_route',$1,'og-locked-'||$2,'Locked Wiki Guide','overview',true,true)
		 RETURNING id::text`, entityID, suffix).Scan(&pageID)
	if err != nil {
		t.Fatalf("insert locked page: %v", err)
	}

	var stubID string
	err = pool.QueryRow(ctx,
		`INSERT INTO wiki_pages (entity_type,entity_id,slug,title,category,is_active,is_locked)
		 VALUES ('visa_route',$1,'og-stub-'||$2,'Stub Wiki Guide','overview',true,false)
		 RETURNING id::text`, entityID, suffix).Scan(&stubID)
	if err != nil {
		t.Fatalf("insert stub page: %v", err)
	}

	defer func() {
		cctx := context.WithoutCancel(t.Context())
		_, _ = pool.Exec(cctx, `DELETE FROM wiki_pages WHERE id IN ($1,$2)`, pageID, stubID)
	}()

	if _, err := pool.Exec(ctx,
		`INSERT INTO wiki_revisions (wiki_page_id,content,status,kind)
		 VALUES ($1,'{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"A readable approved wiki guide body."}]}]}'::jsonb,'approved','content')`,
		pageID); err != nil {
		t.Fatalf("insert approved revision: %v", err)
	}

	h := NewOGImageHandler(pool, nil, nil, "Test Site")

	meta := h.lookupWikiPage(ctx, pageID)
	if meta == nil {
		t.Fatal("locked page with approved prose must remain OG-visible")
	}
	if meta.Title != "Locked Wiki Guide" {
		t.Fatalf("title: got %q", meta.Title)
	}
	if meta.ContentType != "wiki_page" {
		t.Fatalf("content type: got %q", meta.ContentType)
	}

	if meta := h.lookupWikiPage(ctx, stubID); meta != nil {
		t.Fatalf("proseless stub must not mint an OG card: %+v", meta)
	}
}
