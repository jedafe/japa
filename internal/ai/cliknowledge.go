package ai

// CLI-agent workspace knowledge grounding (spec 2026-12-21-multi §10): the
// subscription agents are excellent grep-driven readers but arrive knowing
// nothing about japa.to internals — the workspace is the controlled root
// they all share, so the platform materializes a curated knowledge tree
// into it: the JEOS spec corpus + engineering docs, plus orientation files
// teaching the agent how to navigate them. Without this the agent writes
// plausible-sounding but shallow-or-wrong internals content; with it the
// authoritative specs are one grep away inside the sandboxed workspace.

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// knowledgeCorpusSpec describes one repo-relative tree synced into the
// workspace knowledge root, with repo-relative prefix exclusions for
// noise that harms grep-driven exploration (generated code, historical
// archives, dependency trees).
type knowledgeCorpusSpec struct {
	src          string
	skipPrefixes []string
}

// knowledgeGlobalSkipDirs are directory names pruned wherever they appear
// in any corpus — dependency and build-output trees are pure noise to a
// reading agent (and node_modules alone would dwarf the useful corpus).
var knowledgeGlobalSkipDirs = map[string]bool{
	"node_modules": true,
	".git":         true,
	".svelte-kit":  true,
	"build":        true,
	"dist":         true,
	".turbo":       true,
	"coverage":     true,
}

// knowledgeFileIsSecret reports filenames that must never cross into the
// agent workspace regardless of where they appear. Per-app .env files live
// INSIDE the synced trees (verified: apps/*/.env exist in the repo) — the
// corpus curation is the only barrier between them and the agent's
// reading tools. Examples are excluded too: marginal value, same shape.
func knowledgeFileIsSecret(name string) bool {
	// The env-file secret shape is shared with the spec corpus indexer
	// (internal/rag keeps its own copy — the packages must not couple, and
	// the rule changes rarely enough that the duplication is the cheaper
	// evil; keep them in sync). Covers .envrc and the *.env suffix
	// alongside .env/.env.* (§121 confinement amendment 2026-12-22).
	return name == ".env" || name == ".envrc" ||
		strings.HasPrefix(name, ".env.") || strings.HasSuffix(name, ".env")
}

// knowledgeCorpusDirs are the repo-relative trees synced into the workspace
// knowledge root. The specs are the authoritative feature knowledge; the
// repo trees are the implementation ground truth that separates accurate
// guides from plausible ones. Secrets never cross by construction: only
// these named trees sync, and .env/photos/operator files live outside them.
var knowledgeCorpusDirs = []knowledgeCorpusSpec{
	{src: ".jeos"},
	{src: "docs"},
	// implementation ground truth — backend logic, schema, UI surfaces.
	// db/gen is generated sqlc (the .sql sources carry the truth without
	// the verbosity); migrations/archive is superseded history.
	{src: "internal", skipPrefixes: []string{"db/gen"}},
	{src: "cmd"},
	{src: "migrations", skipPrefixes: []string{"archive"}},
	{src: "apps"},
	{src: "packages"},
}

// SyncCliKnowledge materializes the knowledge tree into knowledgeRoot.
// The root deliberately lives OUTSIDE the agent workspace: the workspace
// is the agents' writable scratchpad (codex's workspace-write sandbox is
// cwd-scoped, claude's acceptEdits is cwd-oriented), so a corpus inside it
// is inside the agents' write scope while a corpus outside is not — a
// prompt-injected turn cannot poison the specs future turns read, at least
// not through the sandboxed write paths. srcDir is the repo checkout the
// corpus is read from; empty srcDir disables the sync honestly (container
// deployments without the repo mounted run ungrounded by explicit operator
// choice). Stale files under knowledgeRoot are pruned so spec deletions
// propagate. Best-effort per file — a partial tree still grounds.
//
// Write-protection layering: the tree is read-only (a-w) between syncs.
// Not a boundary — the agents run as the same uid and could chmod it back
// — but a real speed bump: direct writes fail, and injection payloads
// virtually never think to chmod first. The sync itself lifts and
// restores the bits around its writes.
func SyncCliKnowledge(_ context.Context, srcDir, knowledgeRoot string) {
	if srcDir == "" || knowledgeRoot == "" {
		return
	}

	// Lift the write-protection for the sync's own writes.
	_ = filepath.WalkDir(knowledgeRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			_ = os.Chmod(path, 0o700)
		} else {
			_ = os.Chmod(path, 0o600)
		}
		return nil
	})
	// Re-apply on exit however the sync ends.
	defer func() {
		_ = filepath.WalkDir(knowledgeRoot, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				_ = os.Chmod(path, 0o500)
			} else {
				_ = os.Chmod(path, 0o400)
			}
			return nil
		})
	}()

	synced := map[string]bool{}
	copied := 0
	for _, corpus := range knowledgeCorpusDirs {
		src := filepath.Join(srcDir, corpus.src)
		if st, err := os.Stat(src); err != nil || !st.IsDir() {
			slog.Warn("ai: cli knowledge corpus missing — ungrounded slice", "src", src)
			continue
		}
		dst := filepath.Join(knowledgeRoot, corpus.src)
		err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel, err := filepath.Rel(src, path)
			if err != nil || rel == "." {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			for _, skip := range corpus.skipPrefixes {
				if relSlash == skip || strings.HasPrefix(relSlash, skip+"/") {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
			}
			// Dependency/build trees and VCS metadata never cross — pure
			// noise to a reading agent, and node_modules alone would dwarf
			// the useful corpus.
			if d.IsDir() && knowledgeGlobalSkipDirs[d.Name()] {
				return filepath.SkipDir
			}
			if d.Name() == ".git" {
				return nil
			}
			if !d.IsDir() && knowledgeFileIsSecret(d.Name()) {
				return nil
			}
			target := filepath.Join(dst, rel)
			if d.IsDir() {
				if err := os.MkdirAll(target, 0o700); err != nil {
					return nil
				}
				synced[target] = true
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			if copyFileAtomic(path, target) == nil {
				copied++
			}
			synced[target] = true
			return nil
		})
		if err != nil {
			slog.Warn("ai: cli knowledge sync walk failed", "corpus", corpus, "error", err)
		}
	}

	// Prune anything under knowledge/ the sync no longer owns — spec
	// reorganizations must not leave stale authoritative-looking files.
	_ = filepath.WalkDir(knowledgeRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == knowledgeRoot {
			return nil
		}
		if !synced[path] && !d.IsDir() {
			_ = os.Remove(path)
		}
		return nil
	})
	// Empty pruned directories collapse bottom-up.
	_ = filepath.WalkDir(knowledgeRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || path == knowledgeRoot {
			return nil
		}
		if entries, _ := os.ReadDir(path); len(entries) == 0 {
			_ = os.Remove(path)
		}
		return nil
	})

	if copied > 0 {
		slog.Info("ai: cli workspace knowledge synced", "files", copied, "root", knowledgeRoot)
	}
}

// copyFileAtomic copies one file, writing through a temp sibling so a
// crash mid-sync never leaves a truncated authoritative-looking file.
// Incremental: unchanged files (size + mtime match, rsync semantics) skip
// without any I/O beyond stat — at corpus scale this is what makes per-boot
// re-syncs cheap; git checkouts rewrite mtimes on content change, so the
// heuristic is sound for a repo-sourced corpus.
func copyFileAtomic(src, dst string) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}
	if dstInfo, err := os.Stat(dst); err == nil {
		if dstInfo.Size() == srcInfo.Size() && dstInfo.ModTime().Equal(srcInfo.ModTime()) {
			return nil
		}
		// Size equality with drifted mtime: content-compare before paying
		// the write — same-size edits are common in spec files.
		if dstInfo.Size() == srcInfo.Size() && sameFileContent(src, dst) {
			_ = os.Chtimes(dst, dstInfo.ModTime(), srcInfo.ModTime())
			return nil
		}
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	// Preserve source mtime — the incremental skip depends on it.
	_ = os.Chtimes(dst, srcInfo.ModTime(), srcInfo.ModTime())
	return nil
}

func sameFileContent(a, b string) bool {
	ba, err1 := os.ReadFile(a)
	bb, err2 := os.ReadFile(b)
	return err1 == nil && err2 == nil && len(ba) == len(bb) && string(ba) == string(bb)
}

// cliWorkspaceOrientation is the CLAUDE.md/AGENTS.md content seeded into
// the workspace root (auto-read by claude/codex, whose cwd is the root)
// and into each devin per-conversation dir at creation. It is the map, not
// the territory: agents grep the corpus on demand rather than holding it
// in context. Kept deliberately compact — it is auto-context on every turn.
const cliWorkspaceOrientation = `# JapaConnect agent workspace

You are the JapaConnect platform's publishing agent, running headless as a
subscription-backed CLI provider. Ground yourself before writing:

- ` + "`knowledge/.jeos/`" + ` — the authoritative engineering corpus: feature specs
  (sections/), architecture decisions (adr/), catalogs (conventions/),
  operational rules (AGENTS.md inside it). The spec is the source of truth
  for WHAT and WHY; grep it before writing about any platform feature.
- ` + "`knowledge/docs/`" + ` — operator-facing engineering documentation.
- ` + "`knowledge/internal/`" + `, ` + "`knowledge/apps/`" + `, ` + "`knowledge/cmd/`" + `,
  ` + "`knowledge/migrations/`" + `, ` + "`knowledge/packages/`" + ` — the platform's actual
  source code (implementation ground truth: backend logic, UI surfaces,
  schema). Read it for HOW features actually behave — exact field names,
  validation rules, UI flows. When spec and code disagree, the section
  file wins but flag the discrepancy in your draft.
- Live platform data (existing published content, reference data) comes
  through the japaconnect MCP tools — research what already exists before
  creating anything.

The knowledge tree is READ-ONLY reference material: never write, modify,
move, or delete anything under knowledge/ — it is the shared authoritative
corpus every conversation depends on, and it is re-synced from the
platform's own checkout, so edits there are both destructive and futile.

Editorial truthfulness rules from the publishing plugin apply to everything
you draft: high-stakes content must be grounded in these materials or
sources you fetch — never in training-data memory.
`

// CliKnowledgeRoot resolves the corpus location: outside the agent
// workspace by default so the tree sits outside the agents' sandboxed
// write scope. Configurable for deployments with different volume layouts.
func CliKnowledgeRoot(ctx context.Context, settings interface {
	GetStringOr(context.Context, string, string) string
}) string {
	if settings == nil {
		return "/var/lib/japaconnect/agent-knowledge"
	}
	return settings.GetStringOr(ctx, "agent.cli.knowledge_dir", "/var/lib/japaconnect/agent-knowledge")
}

// EnsureKnowledgeLink makes <dir>/knowledge a symlink to knowledgeRoot,
// healing stale targets (pre-relocation links, moved deployments). A real
// directory at the link path is left untouched — never auto-delete what
// might be someone's data; a stale one is bounded-harmless because
// corpus content only ever improves forward.
func EnsureKnowledgeLink(dir, knowledgeRoot string) {
	if dir == "" || knowledgeRoot == "" {
		return
	}
	link := filepath.Join(dir, "knowledge")
	if target, err := os.Readlink(link); err == nil {
		if target == knowledgeRoot {
			return
		}
		// Stale symlink — retarget.
		_ = os.Remove(link)
	} else {
		// Not a symlink: missing entirely (create) or a real file/dir
		// (leave untouched — see above).
		if _, lerr := os.Lstat(link); lerr == nil {
			return
		}
	}
	_ = os.Symlink(knowledgeRoot, link)
}

// SeedCliWorkspaceOrientation writes the orientation files into dir —
// idempotent, cheap (they rarely change), and the only reliable channel for
// devin conversation turns whose cwd is the per-conversation subdir.
func SeedCliWorkspaceOrientation(dir string) {
	seedOrientationFiles(dir, cliWorkspaceOrientation)
}

// cliOneShotOrientation is the one-shot variant seeded into per-turn scratch
// dirs. The difference is load-bearing: one-shot turns carry no MCP server
// and shell is always rejected, so the interactive orientation's research
// invitation ("research what already exists through the japaconnect MCP
// tools") sends the agent down paths that cannot succeed — observed in
// production 2026-12-20 as generation turns burning their whole window on
// impossible research instead of writing. This variant states the contract
// honestly: the prompt is self-contained, write directly, corpus grounding
// is optional and rides the read/search tools only.
const cliOneShotOrientation = `# JapaConnect one-shot agent workspace

You are the JapaConnect platform's writing agent, running one headless
one-shot turn. The prompt is self-contained: everything the task requires
— target content, retrieved passages, output contract — rides inside it.

- Write directly from the prompt. Do not research the platform, do not
  look for existing content, do not verify against live data — the prompt
  already carries what the platform chose to give you. Exception: when the
  prompt itself instructs you to fetch specific external sources (a source
  document, an official page), that instruction is part of the contract —
  use your web tools for exactly that research, nothing broader.
- No platform MCP tools exist in this context. Do not probe for them.
- Shell commands are always rejected here. If grounding genuinely helps,
  the read and search tools can browse ` + "`knowledge/`" + ` (the platform
  corpus: specs in ` + "`knowledge/.jeos/`" + `, docs in ` + "`knowledge/docs/`" + `, source
  truth in ` + "`knowledge/internal/`" + `) — but only reach for it when the
  prompt's own material is insufficient for accurate writing.
- The knowledge tree is READ-ONLY: never write, modify, move, or delete
  anything under knowledge/.
- Output exactly what the prompt's contract asks for — no preamble, no
  explanation of process, no tool-use narration.

Editorial truthfulness rules apply to everything you draft: high-stakes
content must be grounded in the prompt's material or the corpus — never in
training-data memory.
`

// SeedCliOneShotOrientation writes the one-shot variant — used for scratch
// dirs of generation/extraction turns, which run MCP-less by design.
func SeedCliOneShotOrientation(dir string) {
	seedOrientationFiles(dir, cliOneShotOrientation)
}

func seedOrientationFiles(dir, content string) {
	for _, name := range []string{"CLAUDE.md", "AGENTS.md"} {
		path := filepath.Join(dir, name)
		if existing, err := os.ReadFile(path); err == nil && string(existing) == content {
			continue
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			slog.Debug("ai: orientation seed failed", "path", path, "error", err)
		}
	}
}
