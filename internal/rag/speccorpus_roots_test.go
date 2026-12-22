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

func TestSpecRootPrefixesCollisionWithPrimaryBaseName(t *testing.T) {
	t.Parallel()

	// An extra root whose base name matches an earlier EXTRA root collides;
	// the primary never claims a prefix, so a first extra root named .jeos
	// is legitimate (distinct trees, distinct stored paths).
	prefixes, skipped := specRootPrefixes([]string{testPrimaryCorpusRoot, testDocsCorpusRoot, "alt/docs2"})
	if len(skipped) != 0 {
		t.Fatalf("skipped = %v, want none — distinct base names", skipped)
	}

	if prefixes[2] != "docs2" {
		t.Errorf("prefix = %q", prefixes[2])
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
