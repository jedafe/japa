package rag

// speccorpus_integration_test.go — end-to-end DB coverage for the §121
// corpus pipeline: scan → chunk → embed → upsert → skip → sweep → retrieve,
// plus the (file_sha256, embedding_model) freshness key. These behaviors had
// no integration coverage at all — the unit tests exercise pure helpers and
// the production path only ever ran against live embedding providers.
//
// DESTRUCTIVE-INTERACTION GUARD: a single-root reindex is a deliberate
// re-scoping — the sweep deletes registry rows whose paths are absent from
// the scanned tree. Running this against a populated corpus would sweep real
// rows, so every test skips unless the corpus is empty. The window where
// that holds is pre-activation; CI and fresh dev databases qualify.
//
// Ref: japaconnect-engineering/sections/121-engineering-spec-corpus.md

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/db"
	gen "github.com/jedafe/japa/internal/db/gen"
)

// integrationFakeEmbedder produces deterministic 1536-dimension normalized
// vectors keyed by text hash — semantically meaningless but shape-correct,
// which is everything the indexing and retrieval machinery cares about.
type integrationFakeEmbedder struct {
	calls int
}

func (e *integrationFakeEmbedder) GenerateEmbedding(_ context.Context, text, _ string) ([]float32, error) {
	e.calls++

	sum := sha256.Sum256([]byte(text))
	vec := make([]float32, 1536)

	for i := range vec {
		chunk := sum[(i%8)*4 : (i%8)*4+4]
		vec[i] = float32(binary.LittleEndian.Uint32(chunk))/math.MaxUint32 - 0.5
	}

	var norm float64
	for _, v := range vec {
		norm += float64(v) * float64(v)
	}

	norm = math.Sqrt(norm)
	for i := range vec {
		vec[i] = float32(float64(vec[i]) / norm)
	}

	return vec, nil
}

// integrationCorpusService wires a Service against the real dev/test
// database with the fake embedder. Skips without JC_DATABASE_URL or when
// the corpus is populated. Cleanup removes every row the test wrote.
func integrationCorpusService(t *testing.T) (*Service, *integrationFakeEmbedder, context.Context) {
	t.Helper()

	dsn := os.Getenv("JC_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_DATABASE_URL not set; skipping integration test")
	}

	database, err := db.New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}

	t.Cleanup(database.Writer.Close)
	t.Cleanup(database.Reader.Close)

	ctx := t.Context()
	store := NewStore(database)

	existing, err := store.ListSpecSources(ctx)
	if err != nil {
		t.Fatalf("list spec sources: %v", err)
	}

	if len(existing) > 0 {
		t.Skip("spec corpus is populated — a single-root integration reindex would sweep real rows")
	}

	// Enable the corpus through the legacy settings fallback: with no
	// feature checker wired, specCorpusEnabled consults system_settings.
	if _, err := database.Writer.Exec(ctx,
		`INSERT INTO system_settings (key, value) VALUES ('rag.spec_corpus', 'true')
		 ON CONFLICT (key) DO UPDATE SET value = 'true'`); err != nil {
		t.Fatalf("enable spec corpus: %v", err)
	}

	settings := config.NewSettings(database, nil)
	t.Cleanup(settings.Close)

	svc := NewService(store, settings)
	emb := &integrationFakeEmbedder{}

	svc.SetEmbedder(emb)

	// t.Context() is cancelled before cleanup functions run, so cleanup
	// must use an uncancelled context or every delete silently no-ops.
	t.Cleanup(func() {
		cleanupCtx := context.Background()

		rows, err := store.ListSpecSources(cleanupCtx)
		if err == nil {
			for _, src := range rows {
				if err := store.DeleteEntityEmbeddings(cleanupCtx, EntityTypeSpecDoc, src.ID); err != nil {
					t.Logf("cleanup embeddings %s: %v", src.Path, err)
				}

				if err := store.DeleteSpecSource(cleanupCtx, src.ID); err != nil {
					t.Logf("cleanup source %s: %v", src.Path, err)
				}
			}
		}

		// Orphaned chunks have no registry row for the loop above — the
		// blanket delete is what guarantees the corpus returns to empty.
		_, _ = database.Writer.Exec(cleanupCtx, `DELETE FROM content_embeddings WHERE entity_type = 'spec_doc'`)
		_, _ = database.Writer.Exec(cleanupCtx, `DELETE FROM rag_spec_sources`)
		_, _ = database.Writer.Exec(cleanupCtx, `DELETE FROM system_settings WHERE key = 'rag.spec_corpus'`)
		_, _ = database.Writer.Exec(cleanupCtx, `DELETE FROM system_settings WHERE key = 'rag.embedding_model'`)
	})

	return svc, emb, ctx
}

func reindexOrFail(ctx context.Context, t *testing.T, svc *Service, root string) *SpecReindexStats {
	t.Helper()

	stats, err := svc.ReindexSpecCorpusRoots(ctx, []string{root})
	if err != nil {
		t.Fatalf("reindex: %v", err)
	}

	return stats
}

func listSourcesOrFail(ctx context.Context, t *testing.T, svc *Service) []gen.ListSpecSourcesRow {
	t.Helper()

	rows, err := svc.store.ListSpecSources(ctx)
	if err != nil {
		t.Fatalf("list sources: %v", err)
	}

	return rows
}

func assertSourceModel(ctx context.Context, t *testing.T, svc *Service, path, wantModel string) {
	t.Helper()

	full, err := svc.store.SpecSourceByPath(ctx, path)
	if err != nil {
		t.Fatalf("source by path %s: %v", path, err)
	}

	if full.EmbeddingModel != wantModel {
		t.Errorf("source %s model = %q, want %q", path, full.EmbeddingModel, wantModel)
	}
}

func writeIntegrationCorpus(t *testing.T, files map[string]string) string {
	t.Helper()

	root := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write corpus file: %v", err)
		}
	}

	return root
}

//nolint:paralleltest // shared corpus state: a parallel sibling's reindex sweep would eat this test's rows
func TestIntegrationReindexSkipsAndSweeps(t *testing.T) {
	svc, emb, ctx := integrationCorpusService(t)

	root := writeIntegrationCorpus(t, map[string]string{
		"alpha.md": "# Alpha\n\nfirst alpha section.\n\n## Details\n\nalpha detail body.",
		"beta.md":  "# Beta\n\nbeta body without subsections.",
	})

	stats := reindexOrFail(ctx, t, svc, root)

	if stats.FilesIndexed != 2 {
		t.Errorf("FilesIndexed = %d, want 2", stats.FilesIndexed)
	}

	if stats.ChunksWritten == 0 {
		t.Error("no chunks written")
	}

	firstCalls := emb.calls
	if firstCalls == 0 {
		t.Fatal("embedder never invoked")
	}

	// Every row must carry the configured embedding model — the freshness
	// key's model half.
	sources := listSourcesOrFail(ctx, t, svc)

	if len(sources) != 2 {
		t.Fatalf("registered sources = %d, want 2", len(sources))
	}

	for _, src := range sources {
		assertSourceModel(ctx, t, svc, src.Path, "text-embedding-3-small")
	}

	// Second run, nothing changed: everything hash+model skips, zero
	// additional embedding calls.
	stats = reindexOrFail(ctx, t, svc, root)

	if stats.FilesIndexed != 0 || stats.FilesSkipped != 2 {
		t.Errorf("indexed = %d skipped = %d, want 0 indexed and 2 skipped", stats.FilesIndexed, stats.FilesSkipped)
	}

	if emb.calls != firstCalls {
		t.Errorf("embedder calls grew on an all-skip run: %d -> %d", firstCalls, emb.calls)
	}

	// Delete one file: the sweep removes its registry row and chunks.
	if err := os.Remove(filepath.Join(root, "beta.md")); err != nil {
		t.Fatalf("remove beta: %v", err)
	}

	stats = reindexOrFail(ctx, t, svc, root)

	if stats.SourcesSwept != 1 {
		t.Errorf("SourcesSwept = %d, want 1", stats.SourcesSwept)
	}

	sources = listSourcesOrFail(ctx, t, svc)

	if len(sources) != 1 || sources[0].Path != "alpha.md" {
		t.Errorf("sources after sweep = %+v, want only alpha.md", sources)
	}
}

//nolint:paralleltest // shared corpus state: a parallel sibling's reindex sweep would eat this test's rows
func TestIntegrationEmbeddingModelChangeReindexes(t *testing.T) {
	svc, emb, ctx := integrationCorpusService(t)

	root := writeIntegrationCorpus(t, map[string]string{
		"alpha.md": "# Alpha\n\nalpha body for the model freshness check.",
	})

	if _, err := svc.ReindexSpecCorpusRoots(ctx, []string{root}); err != nil {
		t.Fatalf("first reindex: %v", err)
	}

	firstCalls := emb.calls

	// Model unchanged: the file skips.
	if _, err := svc.ReindexSpecCorpusRoots(ctx, []string{root}); err != nil {
		t.Fatalf("second reindex: %v", err)
	}

	if emb.calls != firstCalls {
		t.Fatalf("unchanged model must skip — calls grew %d -> %d", firstCalls, emb.calls)
	}

	// Change the configured embedding model: the same unchanged file must
	// re-embed because its vectors live in the old model's space. This is
	// the freshness-key contract — before it, the hash skip made model
	// drift permanent.
	dsn := os.Getenv("JC_DATABASE_URL")

	database, err := db.New(ctx, dsn)
	if err != nil {
		t.Fatalf("reconnect: %v", err)
	}

	defer database.Close()

	// system_settings values are JSON-encoded — a string setting needs its
	// quotes. The direct write bypasses the settings API, so no cache
	// invalidation fires; a fresh Settings+Service pair sees the new value
	// exactly as the original pair would after its 5-minute TTL expires.
	if _, err := database.Writer.Exec(ctx,
		`INSERT INTO system_settings (key, value) VALUES ('rag.embedding_model', '"text-embedding-3-large"')
		 ON CONFLICT (key) DO UPDATE SET value = '"text-embedding-3-large"'`); err != nil {
		t.Fatalf("set embedding model: %v", err)
	}

	freshSettings := config.NewSettings(database, nil)
	t.Cleanup(freshSettings.Close)

	freshSvc := NewService(svc.store, freshSettings)
	freshSvc.SetEmbedder(emb)

	stats, err := freshSvc.ReindexSpecCorpusRoots(ctx, []string{root})
	if err != nil {
		t.Fatalf("post-model-change reindex: %v", err)
	}

	if stats.FilesIndexed != 1 {
		t.Errorf("FilesIndexed = %d after model change, want 1 — stale-model rows must re-embed", stats.FilesIndexed)
	}

	if emb.calls == firstCalls {
		t.Error("embedder never re-invoked after the model change")
	}

	assertSourceModel(ctx, t, svc, "alpha.md", "text-embedding-3-large")
}

//nolint:paralleltest // shared corpus state: a parallel sibling's reindex sweep would eat this test's rows
func TestIntegrationOrphanSweepRespectsMargin(t *testing.T) {
	svc, _, ctx := integrationCorpusService(t)

	root := writeIntegrationCorpus(t, map[string]string{
		"young.md": "# Young\n\nyoung orphan body — its chunks stay under the margin.",
		"aged.md":  "# Aged\n\naged orphan body — its chunks age past the margin.",
	})

	if _, err := svc.ReindexSpecCorpusRoots(ctx, []string{root}); err != nil {
		t.Fatalf("seed reindex: %v", err)
	}

	dsn := os.Getenv("JC_DATABASE_URL")

	database, err := db.New(ctx, dsn)
	if err != nil {
		t.Fatalf("reconnect: %v", err)
	}

	defer database.Close()

	// Simulate the crash shape: registry rows vanish (or never landed) while
	// their chunks remain. Age one file's chunks past the one-hour margin,
	// then remove both files so nothing re-indexes them.
	if _, err := database.Writer.Exec(ctx, `DELETE FROM rag_spec_sources`); err != nil {
		t.Fatalf("drop registry rows: %v", err)
	}

	if _, err := database.Writer.Exec(ctx, `
		UPDATE content_embeddings SET created_at = now() - interval '2 hours'
		WHERE entity_type = 'spec_doc' AND chunk_text LIKE '%aged orphan body%'`); err != nil {
		t.Fatalf("age orphan: %v", err)
	}

	for _, f := range []string{"young.md", "aged.md"} {
		if err := os.Remove(filepath.Join(root, f)); err != nil {
			t.Fatalf("remove %s: %v", f, err)
		}
	}

	stats, err := svc.ReindexSpecCorpusRoots(ctx, []string{root})
	if err != nil {
		t.Fatalf("sweep reindex: %v", err)
	}

	// The aged orphan must be swept; the young one must survive — the margin
	// exists so a concurrent indexer mid-file never loses committed chunks.
	if stats.OrphanedChunksSwept != 1 {
		t.Errorf("OrphanedChunksSwept = %d, want exactly 1 (the aged orphan)", stats.OrphanedChunksSwept)
	}

	var youngLeft int
	if err := database.Reader.QueryRow(ctx, `
		SELECT count(*) FROM content_embeddings
		WHERE entity_type = 'spec_doc' AND chunk_text LIKE '%young orphan body%'`).Scan(&youngLeft); err != nil {
		t.Fatalf("count young survivors: %v", err)
	}

	if youngLeft == 0 {
		t.Error("young orphan swept despite the margin — concurrent indexing would lose chunks")
	}
}
