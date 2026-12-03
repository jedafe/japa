package stores

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
)

// TestPublicSourcesExcludeInternalSystemRows guards the public-directory
// contract: platform-owned source_type='system' rows are routing containers
// (notably the shared user-oneshot aggregate), not publisher profiles. They
// must not appear in directory lists/counts or resolve through the public
// detail query, while genuine public sources remain visible.
func TestPublicSourcesExcludeInternalSystemRows(t *testing.T) {
	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping live Postgres test")
	}

	ctx := t.Context()
	database, err := db.New(ctx, dsn)
	if err != nil {
		t.Skipf("test database unreachable: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	store := NewStore(database)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	token := "publicvisibility" + suffix
	publicSlug := "public-visible-" + suffix
	systemSlug := "system-hidden-" + suffix

	var publicID, systemID pgtype.UUID
	insert := `
		INSERT INTO intel_sources
			(name, slug, domain, source_url, category, source_type, trust_level,
			 crawl_method, crawl_frequency, source_kind, enabled, status)
		VALUES ($1, $2, $3, $4, 'announcement', $5, 4, 'manual', 'manual', $6, true, 'active')
		RETURNING id`

	if err := database.Writer.QueryRow(ctx, insert,
		"Public visible "+token, publicSlug, publicSlug+".example.test", "https://"+publicSlug+".example.test/", "web", "publisher").Scan(&publicID); err != nil {
		t.Fatalf("insert public source: %v", err)
	}
	if err := database.Writer.QueryRow(ctx, insert,
		"Internal system "+token, systemSlug, systemSlug+".example.test", "https://"+systemSlug+".example.test/", "system", "aggregator").Scan(&systemID); err != nil {
		t.Fatalf("insert system source: %v", err)
	}

	t.Cleanup(func() {
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM intel_sources WHERE id = ANY($1::uuid[])`, []pgtype.UUID{publicID, systemID})
	})

	rows, total, err := store.ListPublicSources(ctx, "", "", token, "recent", 20, 0)
	if err != nil {
		t.Fatalf("ListPublicSources: %v", err)
	}
	if total != 1 || len(rows) != 1 || rows[0].ID != publicID {
		t.Fatalf("public directory total=%d rows=%d ids=%v, want only public source %s", total, len(rows), rows, publicID)
	}

	if _, err := store.GetPublicSourceBySlugWithLinkedEntity(ctx, publicSlug); err != nil {
		t.Fatalf("public detail lookup: %v", err)
	}
	if _, err := store.GetPublicSourceBySlugWithLinkedEntity(ctx, systemSlug); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("system detail lookup error = %v, want pgx.ErrNoRows", err)
	}

	// Manual curated collections use a separate query, but they are still a
	// public surface and must apply the same visibility rule.
	var collectionID pgtype.UUID
	if err := database.Writer.QueryRow(ctx,
		`INSERT INTO source_collections (slug, name, collection_type) VALUES ($1, $2, 'manual') RETURNING id`,
		"visibility-collection-"+suffix, "Visibility collection "+suffix).Scan(&collectionID); err != nil {
		t.Fatalf("insert source collection: %v", err)
	}
	t.Cleanup(func() {
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM source_collections WHERE id = $1`, collectionID)
	})
	if _, err := database.Writer.Exec(ctx,
		`INSERT INTO source_collection_items (collection_id, source_id, position) VALUES
		 ($1, $2, 1), ($1, $3, 2)`, collectionID, systemID, publicID); err != nil {
		t.Fatalf("insert collection items: %v", err)
	}

	items, err := store.ListSourceCollectionItems(ctx, collectionID)
	if err != nil {
		t.Fatalf("ListSourceCollectionItems: %v", err)
	}
	if len(items) != 1 || items[0].ID != publicID {
		t.Fatalf("manual collection ids = %v, want only public source %s", items, publicID)
	}
}
