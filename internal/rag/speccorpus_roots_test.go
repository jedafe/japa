package rag

// speccorpus_roots_test.go — verification requirement 5 of spec
// 2026-12-22-spec-grounded-generation.md: multi-root indexing contract.
// Primary paths stay bare, extra-root paths carry their base-name prefix,
// colliding base names skip the later root. The sweep-deletion behavior is
// locked by the shared onDisk accumulator design — rows missing across
// every root are deletions by construction.
//
// Ref: japaconnect-engineering/specs/2026-12-22-spec-grounded-generation.md

import (
	"testing"
)

// testPrimaryCorpusRoot is the canonical primary corpus root in these
// tests — extracted per the repo goconst ratchet.
const (
	testPrimaryCorpusRoot = ".jeos"
	// testDocsCorpusRoot is the canonical extra-root fixture — extracted per
	// the repo goconst ratchet.
	testDocsCorpusRoot = "docs"
)

func TestSpecRootPrefixesPrimaryStaysBare(t *testing.T) {
	t.Parallel()

	prefixes, skipped := specRootPrefixes([]string{testPrimaryCorpusRoot, testDocsCorpusRoot, "internal"})
	if len(skipped) != 0 {
		t.Fatalf("skipped = %v, want none", skipped)
	}

	if prefixes[0] != "" {
		t.Errorf("primary prefix = %q, want bare (empty)", prefixes[0])
	}

	if prefixes[1] != testDocsCorpusRoot {
		t.Errorf("docs prefix = %q, want %q", prefixes[1], testDocsCorpusRoot)
	}

	if prefixes[2] != "internal" {
		t.Errorf("internal prefix = %q, want %q", prefixes[2], "internal")
	}
}

func TestSpecRootPrefixesNestedRootUsesBaseName(t *testing.T) {
	t.Parallel()

	prefixes, skipped := specRootPrefixes([]string{testPrimaryCorpusRoot, "/srv/japaconnect/docs"})
	if len(skipped) != 0 {
		t.Fatalf("skipped = %v", skipped)
	}

	if prefixes[1] != testDocsCorpusRoot {
		t.Errorf("nested root prefix = %q, want base name %q", prefixes[1], testDocsCorpusRoot)
	}
}

func TestSpecRootPrefixesCollidingBaseNamesSkipLater(t *testing.T) {
	t.Parallel()

	prefixes, skipped := specRootPrefixes([]string{testPrimaryCorpusRoot, "/srv/a/docs", "/srv/b/docs"})

	if prefixes[1] != testDocsCorpusRoot {
		t.Errorf("first docs root prefix = %q, want docs", prefixes[1])
	}

	if prefixes[2] != specRootSkipped {
		t.Errorf("colliding root prefix = %q, want skipped sentinel", prefixes[2])
	}

	if len(skipped) != 1 || skipped[0] != "/srv/b/docs" {
		t.Errorf("skipped = %v, want [/srv/b/docs]", skipped)
	}
}

func TestSpecRootPrefixesExtraRootSharingPrimaryBaseNameIsLegitimate(t *testing.T) {
	t.Parallel()

	// The primary never claims a prefix, so an extra root whose base name
	// matches the primary's own base name is legitimate: the primary stores
	// bare paths (sections/x.md) while the extra tree stores prefixed paths
	// (.jeos/sections/y.md) — distinct trees, distinct stored paths.
	prefixes, skipped := specRootPrefixes([]string{testPrimaryCorpusRoot, testDocsCorpusRoot, "/srv/other/.jeos"})
	if len(skipped) != 0 {
		t.Fatalf("skipped = %v, want none — the primary claims no prefix to collide with", skipped)
	}

	if prefixes[2] != testPrimaryCorpusRoot {
		t.Errorf("prefix = %q, want the shared base name %q", prefixes[2], testPrimaryCorpusRoot)
	}
}

func TestCleanSpecCorpusRootsDropsExactDuplicates(t *testing.T) {
	t.Parallel()

	got := cleanSpecCorpusRoots([]string{testPrimaryCorpusRoot, testDocsCorpusRoot, testDocsCorpusRoot})
	if len(got) != 2 {
		t.Fatalf("clean = %v, want duplicate root dropped", got)
	}

	// Path-form variants of the same tree dedupe on the cleaned form.
	got = cleanSpecCorpusRoots([]string{testPrimaryCorpusRoot, "./" + testPrimaryCorpusRoot + "/"})
	if len(got) != 1 {
		t.Fatalf("clean = %v, want path-form duplicate dropped", got)
	}
}

func TestSpecCorpusPrunedDirMatchesCLIKnowledgeRules(t *testing.T) {
	t.Parallel()

	for _, dir := range []string{".git", "node_modules", ".svelte-kit", "dist", "build", ".turbo", "coverage"} {
		if !specCorpusPrunedDir(dir) {
			t.Errorf("directory %s must be pruned per the CLI knowledge corpus rules", dir)
		}
	}

	if specCorpusPrunedDir("sections") {
		t.Error("ordinary corpus directories must never be pruned")
	}
}

func TestSpecCorpusFileExtsIncludesGo(t *testing.T) {
	t.Parallel()

	for _, ext := range []string{".md", ".yaml", ".yml", ".go"} {
		if !specCorpusFileExts[ext] {
			t.Errorf("extension %s must be indexed per the spec corpus extension contract", ext)
		}
	}

	// Frontend source stays out — UI copy does not ground backend contracts.
	for _, ext := range []string{".svelte", ".ts", ".js", ".tsx"} {
		if specCorpusFileExts[ext] {
			t.Errorf("frontend extension %s must stay out of the corpus", ext)
		}
	}
}

func TestSpecCorpusFileIsSecret(t *testing.T) {
	t.Parallel()

	for _, name := range []string{".env", ".env.local", ".env.production"} {
		if !specCorpusFileIsSecret(name) {
			t.Errorf("%s must never be indexed", name)
		}
	}

	if specCorpusFileIsSecret("environment.md") {
		t.Error("ordinary files mentioning environment must index normally")
	}
}

func TestSpecRowOwnerPrefix(t *testing.T) {
	t.Parallel()

	configured := map[string]bool{"docs": true, "internal": true}

	tests := []struct {
		path string
		want string
	}{
		{"docs/runbooks/deploy.md", "docs"},       // extra-root file
		{"internal/server/server.go", "internal"}, // source-root file
		{"sections/75-ai-content-studio.md", ""},  // bare primary path
		{"docs", ""},                              // exact prefix without child — not owned
		{"docsify/x.md", ""},                      // prefix must match a full segment
		{"other/x.md", ""},                        // unconfigured prefix resolves primary
	}

	for _, tc := range tests {
		if got := specRowOwnerPrefix(tc.path, configured); got != tc.want {
			t.Errorf("owner(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}
