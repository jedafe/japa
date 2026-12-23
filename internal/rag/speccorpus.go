// Package rag — speccorpus.go implements the Engineering Spec Corpus
// (§121, ADR-131): indexes the vendored .jeos/ spec tree into
// content_embeddings as private spec_doc chunks and exposes the staff-only
// privileged retrieval path backing the agent's spec.search tool.
//
// Indexing is idempotent: rag_spec_sources.file_sha256 skips unchanged files
// and a sweep pass purges registry rows + chunks for paths no longer on
// disk. spec_doc rows are always visibility='private' with NULL
// space_id/author_id — they are reachable only through RetrievePrivileged,
// which uses the dedicated SearchSpecEmbeddings query that hard-requires
// entity_type='spec_doc' AND visibility='private', so no caller bug can
// widen spec retrieval into user content.
//
// Ref: japaconnect-engineering/sections/121-engineering-spec-corpus.md
//
//	japaconnect-engineering/adr/ADR-131-engineering-spec-corpus.md
//	japaconnect-engineering/sections/69-rag-knowledge-layer.md (scoped retrieval)
package rag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgvector/pgvector-go"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/valkey"
	"github.com/jedafe/japa/internal/worker"
)

// ErrSpecCorpusDisabled is returned when the rag.spec_corpus feature flag is
// off — the indexer task and the spec.search tool both gate on it.
var ErrSpecCorpusDisabled = errors.New("rag: spec corpus disabled (feature flag rag.spec_corpus)")

// specCorpusFileExts is the set of indexed extensions under the corpus root.
// Markdown/yaml are the corpus backbone — the specs are the curated truth
// about the implementation. .go joins the set so operators may point extra
// roots at implementation source for identifier verification (spec
// 2026-12-22-spec-grounded-generation.md); frontend source stays out — UI
// copy does not ground backend contracts.
var specCorpusFileExts = map[string]bool{
	".md":   true,
	".yaml": true,
	".yml":  true,
	".go":   true,
}

// specCorpusFileIsSecret reports filenames that must never be indexed
// regardless of which roots the operator configures — the same exclusion
// the CLI knowledge corpus applies (per-app .env files live inside repo
// trees, and indexing is a one-way trip into embedding rows). The family
// covers .envrc and the *.env suffix alongside .env/.env.* — same secret
// shapes, commonly missed by the narrow rule.
func specCorpusFileIsSecret(name string) bool {
	return knowledgeShapeIsSecretEnv(name)
}

// knowledgeShapeIsSecretEnv is the env-file secret shape shared with the
// CLI knowledge corpus (internal/ai keeps its own copy — the packages must
// not couple, and the rule changes rarely enough that the duplication is
// the cheaper evil; keep them in sync).
func knowledgeShapeIsSecretEnv(name string) bool {
	return name == ".env" || name == ".envrc" ||
		strings.HasPrefix(name, ".env.") || strings.HasSuffix(name, ".env")
}

// specCorpusMaxFileBytes skips oversized files (generated dumps, vendored
// blobs) — 512 KB per the §121 large-catalog amendment.
const specCorpusMaxFileBytes = 512 * 1024

// SpecEntityID returns the deterministic entity UUID for a corpus-relative
// path: UUIDv5(URL namespace, "jeos:"+path). Re-indexing a file maps to the
// same entity; a renamed file is a new entity and the stale one is swept.
func SpecEntityID(relPath string) pgtype.UUID {
	u := uuid.NewSHA1(uuid.NameSpaceURL, []byte("jeos:"+relPath))
	return pgtype.UUID{Bytes: u, Valid: true}
}

// specCorpusEnabled resolves the rag.spec_corpus feature flag; the legacy
// system_settings key is consulted only as a fallback when no checker is
// wired (same pattern as ragEnabled — deprecated fallback, not a minted
// reachability toggle).
func (s *Service) specCorpusEnabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "rag.spec_corpus")
	}

	if s.settings == nil {
		return false
	}

	return s.settings.GetBoolOr(ctx, "rag.spec_corpus", false)
}

// SpecReindexStats summarizes a ReindexSpecCorpus run for logs and the admin
// route response.
type SpecReindexStats struct {
	FilesScanned           int `json:"files_scanned"`
	FilesIndexed           int `json:"files_indexed"`
	FilesSkipped           int `json:"files_skipped_unchanged"`
	FilesSkippedTooBig     int `json:"files_skipped_too_big"`
	FilesSkippedUnreadable int `json:"files_skipped_unreadable"`
	ChunksWritten          int `json:"chunks_written"`
	SourcesSwept           int `json:"sources_swept"`
	// RootsFailed counts extra roots whose scan failed mid-run — the run
	// completed but did not cover the full configured corpus, and the
	// failed roots' rows survived the sweep. A primary-root failure aborts
	// the run outright, so the returned error is the signal there.
	// Collision-skipped roots are excluded: they are a stable configuration
	// error already surfaced by a startup warning on every run, not a
	// transient scan outcome (§121 degraded-root stats amendment).
	RootsFailed int `json:"roots_failed"`
	// OrphanedChunksSwept counts chunk rows purged because their entity
	// never reached the registry (mid-file indexing death followed by file
	// deletion — the one leak the registry-driven sweep cannot see).
	OrphanedChunksSwept int `json:"orphaned_chunks_swept"`
}

// ReindexSpecCorpus walks dir as a single-root corpus — the legacy caller
// shape. Equivalent to ReindexSpecCorpusRoots with a one-element list.
func (s *Service) ReindexSpecCorpus(ctx context.Context, dir string) (*SpecReindexStats, error) {
	return s.ReindexSpecCorpusRoots(ctx, []string{dir})
}

// specRootSkipped marks a root dropped for a base-name collision.
const specRootSkipped = "\x00skipped"

// cleanSpecCorpusRoots trims blank entries, drops exact duplicate roots
// (a repeated tree would otherwise index twice — once bare, once prefixed —
// doubling embedding spend and diluting retrieval with duplicate chunks),
// and falls back to the default primary root when nothing valid remains.
func cleanSpecCorpusRoots(roots []string) []string {
	clean := make([]string, 0, len(roots))
	seen := make(map[string]bool, len(roots))

	for _, root := range roots {
		trimmed := strings.TrimSpace(root)
		if trimmed == "" {
			continue
		}

		// Duplicates are detected on the cleaned path form so ".jeos" and
		// "./.jeos/" cannot slip the same tree in twice.
		canonical := filepath.Clean(trimmed)
		if seen[canonical] {
			slog.Warn("rag: spec corpus: dropping duplicate root", "root", trimmed)
			continue
		}

		seen[canonical] = true

		clean = append(clean, trimmed)
	}

	if len(clean) == 0 {
		clean = []string{".jeos"}
	}

	return clean
}

// specCorpusChunkBudget clamps the chunk token budget to the indexer range.
func specCorpusChunkBudget(maxTokens int) int {
	if maxTokens < 1 {
		return 1
	}

	if maxTokens > 8000 {
		return 8000
	}

	return maxTokens
}

// specRootPrefixes resolves the stored-path prefix per root: the primary
// root indexes bare paths (empty prefix), extra roots carry their base
// directory name, and extra roots whose base name collides with an earlier
// root are marked specRootSkipped. Pure decision logic — the walk consumes
// the result verbatim.
func specRootPrefixes(roots []string) (prefixes, skipped []string) {
	prefixes = make([]string, len(roots))
	used := map[string]bool{}

	for i, root := range roots {
		if i == 0 {
			continue // primary: bare paths
		}

		base := filepath.Base(filepath.Clean(root))
		if base == "" || base == "." || base == "/" || used[base] {
			prefixes[i] = specRootSkipped

			skipped = append(skipped, root)

			continue
		}

		used[base] = true
		prefixes[i] = base
	}

	return prefixes, skipped
}

// ReindexSpecCorpusRoots walks every corpus root (JC_SPEC_CORPUS_DIRS, or
// ".jeos" when empty), indexes matching files as spec_doc chunks, and
// sweeps registry rows for paths that no longer exist. Content-hash skip
// makes re-runs cheap: unchanged files never re-embed.
//
// Multi-root path contract (spec 2026-12-22-spec-grounded-generation.md):
// the first root is primary — its stored paths stay bare
// ("sections/75-….md") so existing rows and the path_prefix convention
// are untouched. Extra roots store paths prefixed with the root's base
// directory name ("docs/runbook.md"), which keeps roots collision-free and
// the prefix filter coherent per tree. Two extra roots sharing a base name
// would collide, so the later one is skipped with a warning — root layout
// is operator configuration, not user input.
//
// One run must cover the full effective root set: the sweep treats rows
// missing across every root as deletions. Callers resolve the complete
// configured list — never reindex a subset unless the corpus is genuinely
// being re-scoped.
func (s *Service) ReindexSpecCorpusRoots(ctx context.Context, roots []string) (*SpecReindexStats, error) {
	if !s.specCorpusEnabled(ctx) {
		return nil, ErrSpecCorpusDisabled
	}

	if s.embedder == nil {
		return nil, errors.New("rag: spec corpus: no embedder configured")
	}

	clean := cleanSpecCorpusRoots(roots)
	maxTokens := specCorpusChunkBudget(s.settings.GetIntOr(ctx, "rag.chunk_max_tokens", 400))
	model := s.settings.GetStringOr(ctx, "rag.embedding_model", "text-embedding-3-small")

	stats := &SpecReindexStats{}
	onDisk := make(map[string]bool)

	// Indexed and swept content must be visible to the next query, not after
	// cache expiry — negative entries would otherwise hide fresh content for
	// the TTL (§121 scan/cache amendment). The invalidation fires whenever
	// the run committed writes, including partial runs that then failed
	// mid-scan: those chunks are in the database either way, and cached
	// negative entries must not hide them. Family-wide because both corpora
	// share the key family; acceptable because spec reindex is rare and
	// operator-triggered.
	defer func() {
		if stats.FilesIndexed > 0 || stats.SourcesSwept > 0 {
			s.invalidateRetrievalCache(ctx)
		}
	}()

	var protected []string

	prefixes, skipped := specRootPrefixes(clean)
	for _, skippedRoot := range skipped {
		slog.Warn("rag: spec corpus: skipping root with colliding base name", "root", skippedRoot)
	}

	// scannedPrefix tracks which roots scanned completely — the sweep may
	// only delete rows whose owner root is known-complete. A failed or
	// collision-skipped root leaves its rows in an unknown state: preserving
	// them is the correct failure posture because "not seen" is not
	// "missing" (spec 2026-12-22: the sweep treats rows MISSING across every
	// root as deletions — a root that never scanned proves nothing).
	scannedPrefix := map[string]bool{}

	for i, root := range clean {
		if prefixes[i] == specRootSkipped {
			continue
		}

		if err := s.reindexSpecRoot(ctx, root, prefixes[i], model, maxTokens, stats, onDisk, &protected); err != nil {
			if i == 0 {
				return stats, err
			}

			stats.RootsFailed++

			slog.Warn("rag: spec corpus: extra root failed — its existing rows survive this run's sweep", "root", root, "error", err)

			continue
		}

		scannedPrefix[prefixes[i]] = true

		// Collision detection runs while onDisk holds only primary-tree
		// paths: extra-root files carry their own prefix by design, so a
		// post-loop check could not tell a legitimate prefixed path from a
		// primary-tree imposter.
		if i == 0 {
			warnOnPrefixCollisions(onDisk, prefixes)
		}
	}

	// Sweep: registry rows whose path is gone on disk lose their chunks too.
	if err := s.sweepSpecSources(ctx, onDisk, scannedPrefix, prefixes, protected, stats); err != nil {
		return stats, err
	}

	slog.Info("rag: spec corpus: reindex complete",
		"scanned", stats.FilesScanned,
		"indexed", stats.FilesIndexed,
		"skipped_unchanged", stats.FilesSkipped,
		"skipped_too_big", stats.FilesSkippedTooBig,
		"skipped_unreadable", stats.FilesSkippedUnreadable,
		"chunks", stats.ChunksWritten,
		"swept", stats.SourcesSwept,
		"roots_failed", stats.RootsFailed,
		"orphaned_chunks_swept", stats.OrphanedChunksSwept)

	return stats, nil
}

// sweepSpecSources removes registry rows (and their chunks) whose paths no
// longer exist on disk across every successfully scanned root. Rows owned
// by a configured root whose scan failed or was skipped are preserved —
// their absence from onDisk proves nothing. Rows whose prefix belongs to no
// configured root at all are genuinely out of corpus (the operator narrowed
// the root set) and sweep normally. Sweep failures degrade to warnings per
// row — a partial sweep never blocks the index run; a listing failure
// aborts because the sweep cannot know what exists.
func (s *Service) sweepSpecSources(ctx context.Context, onDisk, scannedPrefix map[string]bool, prefixes, protected []string, stats *SpecReindexStats) error {
	registered, err := s.store.ListSpecSources(ctx)
	if err != nil {
		return fmt.Errorf("rag: spec corpus: list sources for sweep: %w", err)
	}

	configuredExtra := map[string]bool{}

	for _, prefix := range prefixes {
		if prefix != "" && prefix != specRootSkipped {
			configuredExtra[prefix] = true
		}
	}

	for _, src := range registered {
		if onDisk[src.Path] {
			continue
		}

		// Walk-error protection: rows at or beneath a path the scan could
		// not reach survive — their absence from onDisk proves nothing.
		if specPathProtected(src.Path, protected) {
			continue
		}

		// Owner resolution: a path carrying a configured extra root's prefix
		// belongs to that root; everything else resolves to the primary.
		// Primary rows are always sweepable here because a primary scan
		// failure aborts the run before the sweep.
		owner := specRowOwnerPrefix(src.Path, configuredExtra)
		if owner != "" && !scannedPrefix[owner] {
			continue
		}

		if err := s.store.DeleteEntityEmbeddings(ctx, EntityTypeSpecDoc, src.ID); err != nil {
			slog.Warn("rag: spec corpus: sweep purge chunks failed", "path", src.Path, "error", err)
		}

		if err := s.store.DeleteSpecSource(ctx, src.ID); err != nil {
			slog.Warn("rag: spec corpus: sweep delete source failed", "path", src.Path, "error", err)
			continue
		}

		stats.SourcesSwept++
	}

	// Orphan cleanup: chunks whose entity never reached the registry
	// (indexing died mid-file and the file vanished before a successful
	// retry) are invisible to the row sweep — purge them here. The query's
	// created_at margin keeps in-flight concurrent indexing safe.
	orphans, err := s.store.DeleteOrphanedSpecEmbeddings(ctx)
	if err != nil {
		slog.Warn("rag: spec corpus: orphan chunk sweep failed", "error", err)
	} else if orphans > 0 {
		stats.OrphanedChunksSwept += int(orphans) // #nosec G115 -- bounded by table size

		slog.Info("rag: spec corpus: swept orphaned chunks", "count", orphans)
	}

	return nil
}

// specPathProtected reports whether a stored row path sits at or beneath a
// scan-protected path. The exact-match arm covers protected files; the
// boundary-suffixed arm covers directory contents without sibling-prefix
// false positives ("spec" must not protect "spec2").
func specPathProtected(path string, protected []string) bool {
	for _, p := range protected {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}

	return false
}

// invalidateRetrievalCache drops every jc:rag:query:* entry — SCAN+DELETE,
// best-effort with warnings. Spec reindex completion is the only caller:
// indexed and swept content must reach the next query rather than hiding
// behind cached entries (negative ones especially) until TTL expiry. SCAN
// iterates the keyspace incrementally, so this never blocks Valkey; the
// family is small in practice.
func (s *Service) invalidateRetrievalCache(ctx context.Context) {
	if s.cache == nil {
		return
	}

	pattern := valkey.MustKey("rag:query:*")

	var (
		cursor  uint64
		deleted int
	)

	for {
		keys, next, err := s.cache.Scan(ctx, cursor, pattern, 200).Result()
		if err != nil {
			slog.Warn("rag: retrieval cache invalidation scan failed — stale entries expire with the TTL", "error", err)

			return
		}

		if len(keys) > 0 {
			if err := s.cache.Del(ctx, keys...).Err(); err != nil {
				slog.Warn("rag: retrieval cache invalidation delete failed — stale entries expire with the TTL", "error", err)

				return
			}

			deleted += len(keys)
		}

		if next == 0 {
			break
		}

		cursor = next
	}

	if deleted > 0 {
		slog.Info("rag: invalidated cached retrieval entries after spec reindex", "count", deleted)
	}
}

// specRowOwnerPrefix resolves which configured extra root owns a stored
// path. Bare paths — including primary-tree files whose first segment
// happens to match no configured prefix — resolve to the primary ("").
func specRowOwnerPrefix(path string, configuredExtra map[string]bool) string {
	for prefix := range configuredExtra {
		if strings.HasPrefix(path, prefix+"/") {
			return prefix
		}
	}

	return ""
}

// warnOnPrefixCollisions detects the one collision the prefixing scheme
// cannot prevent: a primary-tree top-level directory whose name equals an
// extra root's base name. Bare primary paths under that segment and the
// extra root's own files would share a namespace — same stored path, same
// deterministic entity id, last-writer-wins per run. The onDisk map MUST
// hold only primary-scanned paths when this runs: extra-root files carry
// their own prefix by design and are indistinguishable from primary
// imposters after the fact. Detection is a warning because resolution is
// operator configuration (rename or relocate a root), not a code decision.
func warnOnPrefixCollisions(onDisk map[string]bool, prefixes []string) {
	extra := map[string]bool{}

	for _, prefix := range prefixes {
		if prefix != "" && prefix != specRootSkipped {
			extra[prefix] = true
		}
	}

	if len(extra) == 0 {
		return
	}

	reported := map[string]bool{}

	for path := range onDisk {
		segments := strings.SplitN(path, "/", 2)
		if len(segments) < 2 {
			continue
		}

		first := segments[0]
		if !extra[first] || reported[first] {
			continue
		}

		reported[first] = true

		slog.Warn("rag: spec corpus: path namespace collision — a tree stores bare paths under a segment that is also an extra root's prefix; rename or relocate one root",
			"segment", first, "example_path", path)
	}
}

// specCorpusPrunedDir reports directory names the walk never descends into —
// VCS internals and dependency/build trees. The CLI knowledge corpus list
// plus vendor: the .go extension invites operators to point roots at Go
// source trees, and an unpruned vendor tree is the node_modules-class noise
// of that world (§121 confinement amendment 2026-12-22 — the CLI corpus
// keeps its original list because its trees are fixed and curated).
func specCorpusPrunedDir(name string) bool {
	switch name {
	case ".git", "node_modules", ".svelte-kit", "dist", "build", ".turbo", "coverage", "vendor":
		return true
	}

	return false
}

// specCorpusDisplayPath computes the canonical stored-path form for one
// filesystem path under a corpus root: forward slashes, root-relative,
// carrying the root's base-name prefix for non-primary roots. Shared by the
// file indexer and the walk-error protector so both speak the same path
// namespace as stored rows.
func specCorpusDisplayPath(root, pathPrefix, path string) (string, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return "", err
	}

	rel = filepath.ToSlash(rel)
	if pathPrefix != "" {
		rel = pathPrefix + "/" + rel
	}

	return rel, nil
}

// indexSpecWalkFile processes one non-directory walk entry: extension and
// secret filtering, stored-path computation, size guard, content-hash skip,
// and indexing. A nil-returning entry is a skip, not a failure. Stat and
// read failures degrade to skips because onDisk is already marked — the
// file exists, only its bytes are unreachable, so its rows must survive
// the sweep exactly as if it had been indexed (§121 scan-degradation
// amendment). Hashing, embedding, and store errors stay fatal: they are
// systemic failure signatures where continuing wastes spend per file.
func (s *Service) indexSpecWalkFile(ctx context.Context, root, path, pathPrefix string, d fs.DirEntry, model string, maxTokens int, stats *SpecReindexStats, onDisk map[string]bool) error {
	// Non-regular entries never index — the same confinement the CLI
	// knowledge corpus applies. This is a security boundary, not noise
	// pruning: os.ReadFile follows symlinks, so a symlink with an indexed
	// extension (architecture.md → ../../.env) would otherwise index the
	// target's bytes straight past the name-based secret exclusion.
	if !d.Type().IsRegular() {
		return nil
	}

	if specCorpusFileIsSecret(d.Name()) {
		return nil
	}

	if !specCorpusFileExts[strings.ToLower(filepath.Ext(path))] {
		return nil
	}

	rel, err := specCorpusDisplayPath(root, pathPrefix, path)
	if err != nil {
		return err
	}

	stats.FilesScanned++
	onDisk[rel] = true

	fi, err := d.Info()
	if err != nil {
		stats.FilesSkippedUnreadable++

		slog.Warn("rag: spec corpus: skipping unstat-able file", "path", rel, "error", err)

		return nil
	}

	if fi.Size() > specCorpusMaxFileBytes {
		stats.FilesSkippedTooBig++

		slog.Warn("rag: spec corpus: skipping oversized file", "path", rel, "bytes", fi.Size())

		return nil
	}

	data, err := os.ReadFile(path) // #nosec G304 G122 -- path is confined to the corpus root by WalkDir
	if err != nil {
		stats.FilesSkippedUnreadable++

		slog.Warn("rag: spec corpus: skipping unreadable file", "path", rel, "error", err)

		return nil
	}

	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])

	// Freshness key is (content hash, embedding model): unchanged content
	// skips re-embedding only when the vectors were produced by the
	// currently configured model. Rows indexed under a previous model —
	// including pre-migration rows backfilled to '' — re-embed exactly once
	// after a model change; without this the hash skip made model drift
	// permanent (§121 model-freshness amendment).
	existing, err := s.store.SpecSourceByPath(ctx, rel)
	if err == nil && existing.FileSha256 == hash && existing.EmbeddingModel == model {
		stats.FilesSkipped++
		return nil
	}

	n, err := s.indexSpecFile(ctx, rel, specDocTitle(rel, string(data)), hash, string(data), model, maxTokens)
	if err != nil {
		return fmt.Errorf("rag: spec corpus: index %s: %w", rel, err)
	}

	if n > 0 {
		stats.FilesIndexed++
		stats.ChunksWritten += n
	}

	return nil
}

// reindexSpecRoot walks one corpus root and indexes matching files. Stored
// paths are the root-relative path, prefixed with pathPrefix for non-primary
// roots. onDisk accumulates stored paths across every root so the shared
// sweep can run once per reindex. Entries the walk cannot reach at all
// (unreadable directories, failed Lstat — including files deleted mid-scan)
// append their display path to protected: the sweep preserves rows at or
// beneath those paths because "unscannable" is not "missing" — the same
// failure posture as failed roots, at path granularity. An error reaching
// the root itself remains fatal for the root.
func (s *Service) reindexSpecRoot(ctx context.Context, root, pathPrefix, model string, maxTokens int, stats *SpecReindexStats, onDisk map[string]bool, protected *[]string) error {
	if root == "" {
		root = ".jeos"
	}

	info, err := os.Stat(root)
	if err != nil {
		return fmt.Errorf("rag: spec corpus: stat %s: %w", root, err)
	}

	if !info.IsDir() {
		return fmt.Errorf("rag: spec corpus: %s is not a directory", root)
	}

	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}

			stats.FilesSkippedUnreadable++

			display, relErr := specCorpusDisplayPath(root, pathPrefix, path)
			if relErr != nil {
				slog.Warn("rag: spec corpus: walk error on entry whose path fails translation — aborting root scan", "path", path, "error", err)

				return err
			}

			*protected = append(*protected, display)

			slog.Warn("rag: spec corpus: walk error — rows beneath this entry survive the sweep", "path", display, "error", err)

			return nil
		}

		if d.IsDir() {
			if specCorpusPrunedDir(d.Name()) {
				return fs.SkipDir
			}

			return nil
		}

		return s.indexSpecWalkFile(ctx, root, path, pathPrefix, d, model, maxTokens, stats, onDisk)
	})
}

// QueueSpecReindex enqueues the rag:reindex_specs Asynq task (§11 catalog).
// The admin POST /admin/rag/reindex-specs route calls this. Returns
// ErrSpecCorpusDisabled when the rag.spec_corpus flag is off.
func (s *Service) QueueSpecReindex(ctx context.Context, dir string) error {
	if !s.specCorpusEnabled(ctx) {
		return ErrSpecCorpusDisabled
	}

	if s.enqueuer == nil {
		return errors.New("rag: spec corpus: no task enqueuer configured")
	}

	payload, err := json.Marshal(map[string]string{"dir": dir})
	if err != nil {
		return fmt.Errorf("rag: spec corpus: marshal payload: %w", err)
	}

	return s.enqueuer.Enqueue(worker.TypeRAGReindexSpecs, payload)
}

// indexSpecFile chunks, embeds, and upserts one spec file's chunks plus its
// registry row. Returns the number of chunks written.
func (s *Service) indexSpecFile(ctx context.Context, rel, title, hash, body, model string, maxTokens int) (int, error) {
	entityID := SpecEntityID(rel)

	sections := ChunkSpecDoc(body, maxTokens)
	if len(sections) == 0 {
		// Empty file — purge any chunks and drop the registry row.
		if err := s.store.DeleteEntityEmbeddings(ctx, EntityTypeSpecDoc, entityID); err != nil {
			return 0, err
		}

		return 0, s.store.DeleteSpecSourceByPath(ctx, rel)
	}

	ref := EntityRef{
		Type:       EntityTypeSpecDoc,
		ID:         entityID,
		Visibility: "private",
	}

	prefix := "[spec: " + rel + "]\n\n"

	for i, text := range sections {
		chunkText := prefix + text

		vec, err := s.embedder.GenerateEmbedding(ctx, chunkText, model)
		if err != nil {
			return 0, fmt.Errorf("embed chunk %d: %w", i, err)
		}

		if len(vec) == 0 {
			return 0, fmt.Errorf("empty embedding for chunk %d", i)
		}

		if err := s.store.UpsertChunk(ctx, ref, Chunk{
			Index:  i,
			Text:   chunkText,
			Vector: vec,
		}, "en"); err != nil {
			return 0, fmt.Errorf("upsert chunk %d: %w", i, err)
		}
	}

	// Delete stale tail chunks from a previous, longer index.
	//nolint:gosec // G115: chunk count is bounded by file size
	if err := s.store.DeleteStaleTail(ctx, EntityTypeSpecDoc, entityID, int32(len(sections))); err != nil { // #nosec G115 -- bounded
		slog.Warn("rag: spec corpus: delete stale tail failed", "path", rel, "error", err)
	}

	if err := s.store.UpsertSpecSource(ctx, entityID, rel, title, hash, model, int32(len(sections))); err != nil { // #nosec G115 -- bounded
		return 0, fmt.Errorf("upsert spec source: %w", err)
	}

	return len(sections), nil
}

// specDocTitle extracts the display title: the first markdown H1, else the
// base filename.
func specDocTitle(rel, body string) string {
	for line := range strings.Lines(body) {
		if t, ok := strings.CutPrefix(strings.TrimSpace(line), "# "); ok {
			return strings.TrimSpace(t)
		}
	}

	return filepath.Base(rel)
}

// RetrievePrivileged performs privileged retrieval over the engineering spec
// corpus — the §69 scoped-retrieval CanSeePrivate branch's first production
// caller (§121). It deliberately uses the dedicated SearchSpecEmbeddings
// query, which only ever touches entity_type='spec_doc' rows with
// visibility='private': the privilege boundary is enforced by the query
// shape itself, not by trusting callers to pass the right scope.
//
// pathPrefix optionally narrows results to a subtree ('sections/', 'adr/').
// Results are cached under the same jc:rag:query:{hash} family with the
// privileged bit folded into the scope hash — privileged results can never
// cross into unprivileged cache entries.
func (s *Service) RetrievePrivileged(ctx context.Context, query, language, pathPrefix string, topK int32) ([]RetrievedChunk, error) {
	if !s.specCorpusEnabled(ctx) {
		return nil, ErrSpecCorpusDisabled
	}

	if !s.ragEnabled(ctx) {
		return nil, nil
	}

	if s.embedder == nil {
		slog.Warn("rag: retrieve privileged: no embedder configured")
		return nil, nil
	}

	if query == "" {
		return nil, nil
	}

	model := s.settings.GetStringOr(ctx, "rag.embedding_model", "text-embedding-3-small")

	// Same clamp contract as Retrieve: [1, 50].
	if topK < 1 {
		topK = 1
	} else if topK > 50 {
		topK = 50
	}

	// Privileged scope: CanSeePrivate, no viewer, no memberships. The cache
	// lookup runs before embedding — a hit costs no embedding call, which is
	// the entire point of the composition-path negative-caching contract:
	// repeat off-corpus composition turns must cost nothing.
	scope := RetrievalScope{CanSeePrivate: true}
	cacheKey := ragQueryCacheKey(query, model, language, topK, nil, scope, pathPrefix)

	if s.cache != nil {
		if cached, err := s.cache.Get(ctx, cacheKey).Result(); err == nil && cached != "" {
			var results []RetrievedChunk
			if err := json.Unmarshal([]byte(cached), &results); err == nil {
				return results, nil
			}
		}
	}

	queryVec, err := s.embedder.GenerateEmbedding(ctx, query, model)
	if err != nil {
		return nil, fmt.Errorf("rag: retrieve privileged: embed query: %w", err)
	}

	if len(queryVec) == 0 {
		return nil, errors.New("rag: retrieve privileged: empty query embedding")
	}

	results, err := s.store.SearchSpecs(ctx, queryVec, language, topK, pathPrefix)
	if err != nil {
		return nil, err
	}

	// Negative results cache too — spec-grounded composition queries are
	// predominantly off-corpus (relocation/visa topics), and without a
	// negative entry every composition turn re-pays the embedding plus
	// vector search. Successful reindexes invalidate the family, so fresh
	// content is not hidden behind a negative entry for the TTL.
	s.cacheRetrievalResults(ctx, cacheKey, results)

	return results, nil
}

// ---------------------------------------------------------------------------
// Store methods — rag_spec_sources registry + privileged spec search.
// ---------------------------------------------------------------------------

// SpecSourceByPath returns the registry row for a corpus path; pgx.ErrNoRows
// propagates to callers that distinguish found/missing (the indexer treats
// any error as missing).
func (s *Store) SpecSourceByPath(ctx context.Context, path string) (gen.RagSpecSource, error) {
	return s.queries.GetSpecSourceByPath(ctx, path)
}

// UpsertSpecSource inserts or refreshes a registry row keyed by path.
func (s *Store) UpsertSpecSource(ctx context.Context, id pgtype.UUID, path, title, fileSHA256, embeddingModel string, chunkCount int32) error {
	_, err := s.writeQueries.UpsertSpecSource(ctx, gen.UpsertSpecSourceParams{
		ID:             id,
		Path:           path,
		Title:          title,
		FileSha256:     fileSHA256,
		EmbeddingModel: embeddingModel,
		ChunkCount:     chunkCount,
	})
	return err
}

// DeleteOrphanedSpecEmbeddings purges spec_doc chunk rows whose entity has
// no registry row — the mid-file-crash leak the registry-driven sweep
// cannot see. Returns the purged row count.
func (s *Store) DeleteOrphanedSpecEmbeddings(ctx context.Context) (int64, error) {
	return s.writeQueries.DeleteOrphanedSpecEmbeddings(ctx)
}

// ListSpecSources enumerates registered (id, path) pairs for the reindex
// sweep.
func (s *Store) ListSpecSources(ctx context.Context) ([]gen.ListSpecSourcesRow, error) {
	return s.queries.ListSpecSources(ctx)
}

// DeleteSpecSource removes a registry row by entity ID (sweep path).
func (s *Store) DeleteSpecSource(ctx context.Context, id pgtype.UUID) error {
	return s.writeQueries.DeleteSpecSource(ctx, id)
}

// DeleteSpecSourceByPath removes a registry row by path (empty-file purge).
func (s *Store) DeleteSpecSourceByPath(ctx context.Context, path string) error {
	src, err := s.queries.GetSpecSourceByPath(ctx, path)
	if err != nil {
		return nil // not registered — nothing to do
	}

	return s.writeQueries.DeleteSpecSource(ctx, src.ID)
}

// SearchSpecs runs the privileged spec-corpus query — entity_type='spec_doc'
// and visibility='private' are hard-required by the SQL itself.
func (s *Store) SearchSpecs(ctx context.Context, queryVector []float32, language string, topK int32, pathPrefix string) ([]RetrievedChunk, error) {
	vec := pgvector.NewVector(queryVector)

	escaped := escapeLikePrefix(pathPrefix)
	prefix := &escaped

	rows, err := s.queries.SearchSpecEmbeddings(ctx, gen.SearchSpecEmbeddingsParams{
		QueryEmbedding: &vec,
		Language:       language,
		TopK:           topK,
		PathPrefix:     prefix,
	})
	if err != nil {
		return nil, fmt.Errorf("rag: search spec embeddings: %w", err)
	}

	results := make([]RetrievedChunk, 0, len(rows))
	for _, row := range rows {
		results = append(results, RetrievedChunk{
			EntityID:   row.EntityID.String(),
			EntityType: row.EntityType,
			ChunkText:  row.ChunkText,
			Similarity: row.Similarity,
			Tier:       SourceTier(row.EntityType, ""),
			Title:      row.EntityTitle,
			Slug:       row.EntitySlug,
			URL:        "", // spec_doc has no frontend route (§121)
		})
	}

	return results, nil
}

// escapeLikePrefix escapes LIKE wildcards in a caller-supplied path prefix so
// '%'/'_'/” in a path_prefix argument can never widen the match into a
// pattern — it stays a literal prefix filter.
func escapeLikePrefix(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
