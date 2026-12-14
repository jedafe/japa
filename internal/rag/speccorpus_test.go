package rag

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pgvector/pgvector-go"

	"github.com/jedafe/japa/internal/db/gen"
)

func TestSpecEntityIDDeterministic(t *testing.T) {
	t.Parallel()

	a := SpecEntityID("sections/44-documentation-system.md")
	b := SpecEntityID("sections/44-documentation-system.md")
	c := SpecEntityID("sections/45-other.md")

	if !a.Valid || !b.Valid || !c.Valid {
		t.Fatal("spec entity IDs must be valid UUIDs")
	}

	if a != b {
		t.Error("same path must produce the same deterministic ID")
	}

	if a == c {
		t.Error("different paths must produce different IDs")
	}
}

func TestChunkSpecDocHeadingSplit(t *testing.T) {
	t.Parallel()

	doc := "# Title\n\nintro words here.\n\n## Alpha\n\nalpha body.\n\n## Beta\n\nbeta body.\n\n## Gamma\n\ngamma body."

	chunks := ChunkSpecDoc(doc, 1000)
	if len(chunks) != 1 {
		t.Fatalf("small doc should pack into one chunk, got %d", len(chunks))
	}

	if !strings.Contains(chunks[0], "## Beta") {
		t.Error("packed chunk must retain section headings")
	}
}

func TestChunkSpecDocOversizedSection(t *testing.T) {
	t.Parallel()

	big := "## Big\n\n" + strings.Repeat("word ", 800) // ~1040 tokens > maxTokens
	doc := "# T\n\nshort intro.\n\n" + big + "\n\n## Small\n\ntiny."

	chunks := ChunkSpecDoc(doc, 100)
	if len(chunks) < 3 {
		t.Fatalf("expected intro + split big section + small section, got %d chunks", len(chunks))
	}

	if !strings.HasPrefix(chunks[0], "# T") {
		t.Error("first chunk should be the small intro section")
	}

	if !strings.Contains(chunks[len(chunks)-1], "## Small") {
		t.Error("last chunk should be the trailing small section")
	}
}

func TestChunkSpecDocEmpty(t *testing.T) {
	t.Parallel()

	if got := ChunkSpecDoc("   \n\n", 100); got != nil {
		t.Fatalf("empty input must produce nil, got %v", got)
	}
}

// testFlagChecker satisfies the Service.checker FeatureChecker interface for
// flag-gating tests.
type testFlagChecker struct{ on bool }

func (c testFlagChecker) IsEnabled(_ context.Context, _ string) bool { return c.on }

func TestReindexSpecCorpusFlagOff(t *testing.T) {
	t.Parallel()

	svc := NewService(nil, nil)
	// checker=false → ErrSpecCorpusDisabled before any store/embedder use.
	svc.SetFeatureChecker(testFlagChecker{on: false})

	_, err := svc.ReindexSpecCorpus(t.Context(), t.TempDir())
	if !errors.Is(err, ErrSpecCorpusDisabled) {
		t.Fatalf("expected ErrSpecCorpusDisabled, got %v", err)
	}
}

func TestRetrievePrivilegedFlagOff(t *testing.T) {
	t.Parallel()

	svc := NewService(nil, nil)
	svc.SetFeatureChecker(testFlagChecker{on: false})

	_, err := svc.RetrievePrivileged(t.Context(), "q", "en", "", 5)
	if !errors.Is(err, ErrSpecCorpusDisabled) {
		t.Fatalf("expected ErrSpecCorpusDisabled, got %v", err)
	}
}

var errCaptureSpecQuery = errors.New("capture spec query")

type captureSpecQueryDB struct {
	args []interface{}
}

func (db *captureSpecQueryDB) Exec(context.Context, string, ...interface{}) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errCaptureSpecQuery
}

func (db *captureSpecQueryDB) Query(_ context.Context, _ string, args ...interface{}) (pgx.Rows, error) {
	db.args = append([]interface{}(nil), args...)
	return nil, errCaptureSpecQuery
}

func (db *captureSpecQueryDB) QueryRow(context.Context, string, ...interface{}) pgx.Row {
	return nil
}

func (db *captureSpecQueryDB) CopyFrom(context.Context, pgx.Identifier, []string, pgx.CopyFromSource) (int64, error) {
	return 0, errCaptureSpecQuery
}

func (db *captureSpecQueryDB) SendBatch(context.Context, *pgx.Batch) pgx.BatchResults {
	return nil
}

func TestSearchSpecsEmptyPathPrefixIsNotNull(t *testing.T) {
	t.Parallel()

	dbtx := &captureSpecQueryDB{}
	store := &Store{queries: gen.New(dbtx)}
	vec := pgvector.NewVector(make([]float32, 1536))

	_, err := store.SearchSpecs(t.Context(), vec.Slice(), "en", 3, "")
	if !errors.Is(err, errCaptureSpecQuery) {
		t.Fatalf("expected capture sentinel, got %v", err)
	}
	if len(dbtx.args) != 4 {
		t.Fatalf("expected 4 query args, got %d", len(dbtx.args))
	}

	prefix, ok := dbtx.args[2].(*string)
	if !ok || prefix == nil {
		t.Fatalf("empty path_prefix must bind as an empty string pointer, got %#v", dbtx.args[2])
	}
	if *prefix != "" {
		t.Fatalf("empty path_prefix must stay empty, got %q", *prefix)
	}
}
