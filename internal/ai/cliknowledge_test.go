package ai

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncCliKnowledgeCopiesAndPrunes(t *testing.T) {
	src := t.TempDir()
	ws := t.TempDir()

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

	SyncCliKnowledge(context.Background(), src, ws)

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
	stale := filepath.Join(knowledge, "docs", "stale.md")
	if err := os.WriteFile(stale, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	SyncCliKnowledge(context.Background(), src, ws)
	if _, err := os.Stat(filepath.Join(knowledge, "docs", "deployment.md")); !os.IsNotExist(err) {
		t.Error("deleted source file must prune from knowledge")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale target-only file must prune")
	}
}

func TestSyncCliKnowledgeEmptySourceDisabled(t *testing.T) {
	ws := t.TempDir()
	SyncCliKnowledge(context.Background(), "", ws)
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
