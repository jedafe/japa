package ai

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// knowledgeCleanup lifts the read-only protection at test end so
// t.TempDir removal can delete the tree — the sync leaves it a-w by design.
func knowledgeCleanup(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(func() {
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			_ = os.Chmod(path, 0o700)
			return nil
		})
	})
}

func TestSyncCliKnowledgeCopiesAndPrunes(t *testing.T) {
	src := t.TempDir()
	ws := t.TempDir()
	knowledgeCleanup(t, filepath.Join(ws, "knowledge"))

	// Corpus fixture: a spec file, a docs file, VCS noise that must not cross.
	for path, content := range map[string]string{
		".jeos/sections/20-ai.md":          "rule content",
		".jeos/conventions/valkey-keys.md": "catalog content",
		".jeos/.git":                       "gitdir: ../.git/modules/.jeos",
		"docs/deployment.md":               "deploy content",
	} {
		full := filepath.Join(src, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A nested .git directory must be skipped whole.
	if err := os.MkdirAll(filepath.Join(src, ".jeos", ".git-inner", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	SyncCliKnowledge(context.Background(), src, filepath.Join(ws, "knowledge"))

	knowledge := filepath.Join(ws, "knowledge")
	for rel, want := range map[string]string{
		".jeos/sections/20-ai.md":          "rule content",
		".jeos/conventions/valkey-keys.md": "catalog content",
		"docs/deployment.md":               "deploy content",
	} {
		b, err := os.ReadFile(filepath.Join(knowledge, rel))
		if err != nil || string(b) != want {
			t.Errorf("synced %s: err %v content %q", rel, err, b)
		}
	}
	// The submodule .git pointer file must not cross.
	if _, err := os.Stat(filepath.Join(knowledge, ".jeos", ".git")); !os.IsNotExist(err) {
		t.Error(".git pointer must not sync")
	}

	// Prune: delete a source file, add a stale target-only file, resync.
	if err := os.Remove(filepath.Join(src, "docs", "deployment.md")); err != nil {
		t.Fatal(err)
	}
	// Write-protection: the synced tree must be read-only between syncs.
	for _, probe := range []string{filepath.Join(knowledge, ".jeos", "conventions", "valkey-keys.md"), filepath.Join(knowledge, "docs")} {
		st, statErr := os.Stat(probe)
		if statErr != nil {
			continue
		}
		if st.Mode().Perm()&0o200 != 0 {
			t.Errorf("%s must be read-only between syncs, mode %v", probe, st.Mode().Perm())
		}
	}

	// The tree is read-only between syncs — lift the bit to plant the
	// stale fixture, exactly as the sync itself does for its writes.
	_ = os.Chmod(filepath.Join(knowledge, "docs"), 0o700)
	stale := filepath.Join(knowledge, "docs", "stale.md")
	if err := os.WriteFile(stale, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	SyncCliKnowledge(context.Background(), src, filepath.Join(ws, "knowledge"))
	if _, err := os.Stat(filepath.Join(knowledge, "docs", "deployment.md")); !os.IsNotExist(err) {
		t.Error("deleted source file must prune from knowledge")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale target-only file must prune")
	}
}

func TestSyncCliKnowledgeEmptySourceDisabled(t *testing.T) {
	ws := t.TempDir()
	knowledgeCleanup(t, filepath.Join(ws, "knowledge"))
	SyncCliKnowledge(context.Background(), "", filepath.Join(ws, "knowledge"))
	if _, err := os.Stat(filepath.Join(ws, "knowledge")); !os.IsNotExist(err) {
		t.Error("empty source must disable the sync entirely")
	}
}

func TestSeedCliWorkspaceOrientation(t *testing.T) {
	dir := t.TempDir()
	SeedCliWorkspaceOrientation(dir)
	for _, name := range []string{"CLAUDE.md", "AGENTS.md"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s must seed: %v", name, err)
		}
		if !strings.Contains(string(b), "knowledge/.jeos/") {
			t.Errorf("%s must point at the corpus", name)
		}
		if !strings.Contains(string(b), "MCP") {
			t.Errorf("%s must point at live-data tools", name)
		}
	}
	// Idempotent — second call must not error or corrupt.
	SeedCliWorkspaceOrientation(dir)
}

func TestSyncCliKnowledgeExclusions(t *testing.T) {
	src := t.TempDir()
	ws := t.TempDir()
	knowledgeCleanup(t, filepath.Join(ws, "knowledge"))

	files := map[string]string{
		"internal/server/server.go":             "package server",
		"internal/db/gen/models.go":             "package gen",
		"internal/db/queries/users.sql":         "SELECT 1;",
		"migrations/001_x.up.sql":               "CREATE TABLE x();",
		"migrations/archive/000_old.up.sql":     "CREATE TABLE old();",
		"apps/main/src/routes/+page.svelte":     "<h1>hi</h1>",
		"apps/main/node_modules/dep/index.js":   "noise",
		"apps/main/.svelte-kit/output/index.js": "noise",
		"apps/main/build/index.js":              "noise",
		"apps/main/.env":                        "SECRET=live",
		"apps/main/.env.example":                "SECRET=",
		"apps/main/.env.local":                  "SECRET=live",
		"packages/shared/index.ts":              "export {}",
	}
	for path, content := range files {
		full := filepath.Join(src, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	SyncCliKnowledge(context.Background(), src, filepath.Join(ws, "knowledge"))
	knowledge := filepath.Join(ws, "knowledge")

	mustExist := []string{
		"internal/server/server.go",
		"internal/db/queries/users.sql",
		"migrations/001_x.up.sql",
		"apps/main/src/routes/+page.svelte",
		"packages/shared/index.ts",
	}
	for _, rel := range mustExist {
		if _, err := os.Stat(filepath.Join(knowledge, rel)); err != nil {
			t.Errorf("corpus file must sync: %s", rel)
		}
	}
	mustNotExist := []string{
		"internal/db/gen/models.go",
		"migrations/archive/000_old.up.sql",
		"apps/main/node_modules/dep/index.js",
		"apps/main/.svelte-kit/output/index.js",
		"apps/main/build/index.js",
		"apps/main/.env",
		"apps/main/.env.example",
		"apps/main/.env.local",
	}
	for _, rel := range mustNotExist {
		if _, err := os.Stat(filepath.Join(knowledge, rel)); !os.IsNotExist(err) {
			t.Errorf("excluded noise must not sync: %s", rel)
		}
	}
}

func TestSyncCliKnowledgeIncrementalSkipsUnchanged(t *testing.T) {
	src := t.TempDir()
	ws := t.TempDir()
	knowledgeCleanup(t, filepath.Join(ws, "knowledge"))
	full := filepath.Join(src, "docs", "a.md")
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}

	SyncCliKnowledge(context.Background(), src, filepath.Join(ws, "knowledge"))
	target := filepath.Join(ws, "knowledge", "docs", "a.md")
	st1, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}

	// Second sync: unchanged file must be skipped — inode/mtime untouched.
	SyncCliKnowledge(context.Background(), src, filepath.Join(ws, "knowledge"))
	st2, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if !st1.ModTime().Equal(st2.ModTime()) {
		t.Error("unchanged file must not be rewritten on re-sync")
	}

	// Content change with same length: must re-sync (content compare path).
	if err := os.WriteFile(full, []byte("CHANGE!"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(full, st1.ModTime().AddDate(0, 0, 1), st1.ModTime().AddDate(0, 0, 1))
	SyncCliKnowledge(context.Background(), src, filepath.Join(ws, "knowledge"))
	b, err := os.ReadFile(target)
	if err != nil || string(b) != "CHANGE!" {
		t.Errorf("same-size content change must re-sync: %q err %v", b, err)
	}
}
