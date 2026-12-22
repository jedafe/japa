package rag

// speccorpus_scan_test.go — §121 scan-degradation + retrieval-cache
// amendment (2026-12-22) verification: protected-path sweep preservation,
// display-path translation, negative result caching, and post-reindex
// retrieval-cache invalidation.
//
// Ref: japaconnect-engineering/sections/121-engineering-spec-corpus.md

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/valkey-io/valkey-go/valkeycompat"
)

// scanFakeCache implements ValkeyCache in memory, recording writes and
// serving scripted SCAN pages.
type scanFakeCache struct {
	mu        sync.Mutex
	sets      map[string]string
	scanPages map[uint64]scanPage // cursor → page to return
	scanErr   error
	deleted   []string
}

type scanPage struct {
	keys       []string
	nextCursor uint64
}

func newScanFakeCache() *scanFakeCache {
	return &scanFakeCache{
		sets:      map[string]string{},
		scanPages: map[uint64]scanPage{},
	}
}

func (f *scanFakeCache) Get(_ context.Context, key string) *valkeycompat.StringCmd {
	cmd := &valkeycompat.StringCmd{}

	f.mu.Lock()
	defer f.mu.Unlock()

	if val, ok := f.sets[key]; ok {
		cmd.SetVal(val)
	} else {
		cmd.SetErr(errors.New("cache miss"))
	}

	return cmd
}

func (f *scanFakeCache) Set(_ context.Context, key string, value any, _ time.Duration) *valkeycompat.StatusCmd {
	cmd := &valkeycompat.StatusCmd{}

	f.mu.Lock()
	defer f.mu.Unlock()

	if data, ok := value.([]byte); ok {
		f.sets[key] = string(data)
	}

	cmd.SetVal("OK")

	return cmd
}

func (f *scanFakeCache) Del(_ context.Context, keys ...string) *valkeycompat.IntCmd {
	cmd := &valkeycompat.IntCmd{}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.deleted = append(f.deleted, keys...)
	cmd.SetVal(int64(len(keys)))

	return cmd
}

func (f *scanFakeCache) Scan(_ context.Context, cursor uint64, _ string, _ int64) *valkeycompat.ScanCmd {
	cmd := &valkeycompat.ScanCmd{}

	f.mu.Lock()
	defer f.mu.Unlock()

	if f.scanErr != nil {
		cmd.SetErr(f.scanErr)

		return cmd
	}

	page := f.scanPages[cursor]
	cmd.SetVal(page.keys, page.nextCursor)

	return cmd
}

func TestSpecPathProtected(t *testing.T) {
	t.Parallel()

	protected := []string{"sections/secret-dir", "docs/exact-file.md"}

	cases := []struct {
		path string
		want bool
	}{
		{"sections/secret-dir", true},                // exact match — protected file/dir itself
		{"sections/secret-dir/inner.md", true},       // beneath a protected directory
		{"sections/secret-dir/deep/nested.md", true}, // deep descendant
		{"docs/exact-file.md", true},                 // protected file
		{"sections/secret-dir2/other.md", false},     // sibling prefix must not match
		{"sections/other/file.md", false},            // unrelated path
		{"docs/exact-file.md.bak", false},            // extension sibling must not match
	}

	for _, tc := range cases {
		if got := specPathProtected(tc.path, protected); got != tc.want {
			t.Errorf("specPathProtected(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}

	if specPathProtected("anything.md", nil) {
		t.Error("nil protected list must protect nothing")
	}
}

func TestSpecCorpusDisplayPath(t *testing.T) {
	t.Parallel()

	// Primary root: bare root-relative forward-slash form.
	got, err := specCorpusDisplayPath(".jeos", "", ".jeos/sections/03-rbac.md")
	if err != nil {
		t.Fatalf("primary translation: %v", err)
	}

	if got != "sections/03-rbac.md" {
		t.Errorf("primary path = %q, want bare sections/03-rbac.md", got)
	}

	// Extra root: base-name prefix applied.
	got, err = specCorpusDisplayPath("docs", "docs", "docs/runbooks/deploy.md")
	if err != nil {
		t.Fatalf("extra translation: %v", err)
	}

	if got != "docs/runbooks/deploy.md" {
		t.Errorf("extra-root path = %q, want docs/runbooks/deploy.md", got)
	}
}

func TestCacheRetrievalResultsCachesEmpty(t *testing.T) {
	t.Parallel()

	cache := newScanFakeCache()
	svc := &Service{cache: cache}

	// The negative-caching contract: an empty result set must still be
	// written — dropping it is the regression this amendment removed.
	svc.cacheRetrievalResults(t.Context(), "jc:rag:query:testhash", nil)

	cache.mu.Lock()
	defer cache.mu.Unlock()

	if _, ok := cache.sets["jc:rag:query:testhash"]; !ok {
		t.Fatal("empty retrieval results must be cached — off-corpus queries otherwise re-pay embedding plus vector search per repetition")
	}
}

func TestCacheRetrievalResultsNilCacheNoop(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	svc.cacheRetrievalResults(context.Background(), "jc:rag:query:x", nil)
}

func TestInvalidateRetrievalCacheScanDelete(t *testing.T) {
	t.Parallel()

	cache := newScanFakeCache()
	cache.scanPages[0] = scanPage{keys: []string{"jc:rag:query:a", "jc:rag:query:b"}, nextCursor: 7}
	cache.scanPages[7] = scanPage{keys: []string{"jc:rag:query:c"}, nextCursor: 0}

	svc := &Service{cache: cache}
	svc.invalidateRetrievalCache(t.Context())

	cache.mu.Lock()
	defer cache.mu.Unlock()

	if len(cache.deleted) != 3 {
		t.Fatalf("deleted %d keys, want 3 across both scan pages", len(cache.deleted))
	}

	joined := strings.Join(cache.deleted, ",")
	for _, want := range []string{"jc:rag:query:a", "jc:rag:query:b", "jc:rag:query:c"} {
		if !strings.Contains(joined, want) {
			t.Errorf("deleted keys %v missing %s", cache.deleted, want)
		}
	}
}

func TestInvalidateRetrievalCacheScanErrorTolerated(t *testing.T) {
	t.Parallel()

	cache := newScanFakeCache()
	cache.scanErr = errors.New("valkey unreachable")

	svc := &Service{cache: cache}
	// Must not panic — invalidation is best-effort; stale entries expire
	// with the TTL.
	svc.invalidateRetrievalCache(t.Context())

	cache.mu.Lock()
	defer cache.mu.Unlock()

	if len(cache.deleted) != 0 {
		t.Errorf("no deletes should issue when the scan itself fails, got %v", cache.deleted)
	}
}

func TestReindexSpecRootDegradesUnreadableFiles(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()

	// A dangling symlink with an indexed extension: Lstat succeeds (the walk
	// reaches it) but ReadFile fails deterministically on every platform —
	// the mid-scan-deletion / broken-permission failure class. Before the
	// scan-degradation amendment this aborted the whole root scan.
	if err := os.Symlink(filepath.Join(tmp, "does-not-exist.md"), filepath.Join(tmp, "broken.md")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	// Non-matching entries are skipped before any read, proving the walk
	// continued past the failure to process the rest of the tree.
	if err := os.WriteFile(filepath.Join(tmp, "ignored.txt"), []byte("not corpus"), 0o600); err != nil {
		t.Fatalf("write ignored: %v", err)
	}

	stats := &SpecReindexStats{}
	onDisk := map[string]bool{}

	var protected []string

	// The nil store is never reached: the dangling symlink skips before any
	// store interaction and the .txt file filters out even earlier.
	svc := &Service{}

	err := svc.reindexSpecRoot(t.Context(), tmp, "", "model", 400, stats, onDisk, &protected)
	if err != nil {
		t.Fatalf("unreadable file must not abort the root scan, got: %v", err)
	}

	if stats.FilesSkippedUnreadable != 1 {
		t.Errorf("FilesSkippedUnreadable = %d, want 1", stats.FilesSkippedUnreadable)
	}

	// Sweep-safety: the unreadable file is marked on disk — it exists, only
	// its bytes are unreachable — so its rows survive the sweep exactly as
	// if it had been indexed.
	if !onDisk["broken.md"] {
		t.Error("unreadable file must be marked onDisk so its rows survive the sweep")
	}
}
