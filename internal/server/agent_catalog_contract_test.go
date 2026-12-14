package server

// agent_catalog_contract_test.go — replays every migration's ai_tools
// INSERT/UPDATE/DELETE statements in order (the same way Postgres would)
// and pins the catalog↔handler↔schema contracts that drift silently
// otherwise:
//
//  1. every enabled tool's config parses and its function_name/handler
//     fields agree with the row name;
//  2. every enabled dedicated tool has a registered Go handler (entity-op
//     rows — <tool_type>.<create|update|delete|assign_geo> — are covered by
//     the generic WritableToolOps mechanism and are checked for toolCatalog
//     membership instead: a row whose type is not even catalogued is dead);
//  3. pinned schema properties for the high-traffic dedicated tools, so a
//     handler-accepted argument that the advertised schema omits (the
//     content.create tags drift) fails CI instead of reaching production.
//
// The replay only supports the UPDATE forms the repo actually uses
// (jsonb_set with literal paths, || merge, direct replacement, scalar
// columns). An unsupported form fails the harness test — future authors
// either keep to the supported forms or extend the parser, but drift
// cannot sneak in silently.
//
// Ref: .jeos/sections/103-ai-agent-executor.md

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/jedafe/japa/internal/ai"
)

// ---------------------------------------------------------------------------
// SQL scanning helpers — string-aware (Postgres '' escaping) tokenizers
// ---------------------------------------------------------------------------

// scanPGString reads a single-quoted Postgres string starting at s[i] == '\”
// and returns its unescaped value plus the index just past the closing quote.
func scanPGString(s string, i int) (string, int) {
	var out strings.Builder
	i++ // opening quote
	for i < len(s) {
		c := s[i]
		if c == '\'' {
			if i+1 < len(s) && s[i+1] == '\'' {
				out.WriteByte('\'')
				i += 2
				continue
			}
			return out.String(), i + 1
		}
		out.WriteByte(c)
		i++
	}
	return out.String(), i
}

// splitTopLevelCommas splits s on commas that sit outside quotes and
// parentheses — used for SET assignment lists and IN(...) tuples.
func splitTopLevelCommas(s string) []string {
	var parts []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\'':
			_, ni := scanPGString(s, i)
			i = ni - 1
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	if tail := strings.TrimSpace(s[start:]); tail != "" {
		parts = append(parts, tail)
	}
	return parts
}

// splitStatements splits a migration file on top-level semicolons while
// stripping comments — in a single lexer pass. The pass ordering matters:
// comments must be recognized before string literals, because an apostrophe
// inside a comment (e.g. "the caller's library") is not a string delimiter.
// The previous split-then-strip order treated comment apostrophes as string
// openers and swallowed every statement boundary up to the next real quote,
// silently dropping INSERTs from the replay (000862/000863/000864/000943/
// 001101/001208 and one baseline row were invisible to the contract tests).
//
// Handles the four lexical elements migrations actually use: -- line
// comments, /* */ block comments, 'single-quoted' strings (with ” doubling),
// and $tag$ dollar-quoted bodies (function definitions whose interior
// semicolons must not split).
func splitStatements(sql string) []string {
	var out []string
	var cur strings.Builder

	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, s)
		}
		cur.Reset()
	}

	for i := 0; i < len(sql); {
		c := sql[i]

		// Line comment — drop everything through the newline.
		if c == '-' && i+1 < len(sql) && sql[i+1] == '-' {
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
			continue
		}

		// Block comment — drop through the closer. Unterminated runs to EOF
		// (same tolerance as the string scanner).
		if c == '/' && i+1 < len(sql) && sql[i+1] == '*' {
			i += 2
			for i+1 < len(sql) && !(sql[i] == '*' && sql[i+1] == '/') {
				i++
			}
			if i+1 < len(sql) {
				i += 2
			}
			continue
		}

		// Dollar-quoted string body — copy verbatim through the matching tag.
		if c == '$' {
			tagEnd := i + 1
			for tagEnd < len(sql) && (sql[tagEnd] == '_' || sql[tagEnd] >= 'a' && sql[tagEnd] <= 'z' || sql[tagEnd] >= 'A' && sql[tagEnd] <= 'Z' || sql[tagEnd] >= '0' && sql[tagEnd] <= '9') {
				tagEnd++
			}
			if tagEnd < len(sql) && sql[tagEnd] == '$' {
				tag := sql[i : tagEnd+1]
				closing := strings.Index(sql[tagEnd+1:], tag)
				if closing >= 0 {
					end := tagEnd + 1 + closing + len(tag)
					cur.WriteString(sql[i:end])
					i = end
					continue
				}
			}
		}

		// Single-quoted string literal — copy verbatim (quotes and doubling
		// intact; downstream parsers decode).
		if c == '\'' {
			_, ni := scanPGString(sql, i)
			cur.WriteString(sql[i:ni])
			i = ni
			continue
		}

		if c == ';' {
			flush()
			i++
			continue
		}

		cur.WriteByte(c)
		i++
	}
	flush()

	return out
}

// stripCast removes a trailing ::type cast from a value expression.
func stripCast(v string) string {
	if idx := strings.Index(v, "::"); idx >= 0 {
		return strings.TrimSpace(v[:idx])
	}
	return v
}

// unquote decodes a SQL string literal or returns the raw token for
// non-string values (true, false, NULL).
func unquote(v string) string {
	v = strings.TrimSpace(stripCast(strings.TrimSpace(v)))
	if strings.HasPrefix(v, "'") {
		val, _ := scanPGString(v, 0)
		return val
	}
	return v
}

// parseValuesTuples parses the tuple list following VALUES in an INSERT
// statement: (...), (...) — string-aware and nested-parenthesis-aware. The
// nesting matters because seed rows end in now(), now(): treating the
// function call's close paren as the tuple terminator silently drops every
// row after the first.
func parseValuesTuples(s string) [][]string {
	var rows [][]string
	i := 0

	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\n' || s[i] == '\t' || s[i] == '\r' || s[i] == ',') {
			i++
		}
		if i >= len(s) || s[i] != '(' {
			break
		}

		i++ // consume tuple-opening '('
		var fields []string
		fieldStart := i
		nested := 0

		for i < len(s) {
			switch s[i] {
			case '\'':
				_, ni := scanPGString(s, i)
				i = ni
				continue
			case '(':
				nested++
			case ')':
				if nested == 0 {
					fields = append(fields, strings.TrimSpace(s[fieldStart:i]))
					i++ // consume tuple-closing ')'
					if len(fields) > 0 {
						rows = append(rows, fields)
					}
					goto nextTuple
				}
				nested--
			case ',':
				if nested == 0 {
					fields = append(fields, strings.TrimSpace(s[fieldStart:i]))
					i++
					for i < len(s) && (s[i] == ' ' || s[i] == '\n' || s[i] == '\t' || s[i] == '\r') {
						i++
					}
					fieldStart = i
					continue
				}
			}
			i++
		}

	nextTuple:
	}

	return rows
}

// ---------------------------------------------------------------------------
// Catalog replay
// ---------------------------------------------------------------------------

type catalogSeedRow struct {
	name         string
	enabled      bool
	requiredPerm string
	config       map[string]any
}

var (
	insertRe = regexp.MustCompile(`(?is)^INSERT INTO\s+(?:public\.)?ai_tools\s*(\([^)]*\))?\s*VALUES\s*(.+)$`)
	updateRe = regexp.MustCompile(`(?is)^UPDATE\s+(?:public\.)?ai_tools\s+SET\s+(.+)$`)
	deleteRe = regexp.MustCompile(`(?is)^DELETE FROM\s+(?:public\.)?ai_tools\s+WHERE\s+(.+)$`)
	nameEqRe = regexp.MustCompile(`(?is)name\s*=\s*'((?:[^']|'')+)'`)
	nameInRe = regexp.MustCompile(`(?is)name\s+IN\s*\(([^)]*)\)`)
)

// replayedCatalog is the output of replaying the migrations, keyed by tool
// name, plus any unsupported UPDATE forms encountered.
type replayedCatalog struct {
	rows        map[string]*catalogSeedRow
	unsupported []string
}

// applyMCPAnnotationBackfill reproduces migration 001259's mass UPDATE in
// Go: exact MCP annotation semantics derived from each row's name and its
// writes_user_data flag at that point in the replay. The migration annotates
// every row that exists when it runs; rows seeded later carry their own
// annotations (or none). Mirrors the SQL CASE expressions exactly:
//
//	read_only:    NOT writes_user_data
//	destructive:  false when read-only or additive (create-style/named);
//	              true otherwise
//	idempotent:   true when read-only, update/delete/reorder/approve/
//	              publish/set-style suffixes, or named; false otherwise
//	open_world:   named external-contacting tools
func applyMCPAnnotationBackfill(cat *replayedCatalog) {
	additiveExact := map[string]bool{
		"comparison.add_dimension":     true,
		"crs.calculate":                true,
		"roadmap.entries.ingest":       true,
		"roadmap.release.attach_items": true,
		"source.discover":              true,
		"wiki_page.submit_revision":    true,
	}
	idempotentSuffixes := []string{
		".update", ".delete", ".assign_geo", ".reorder", ".approve",
		".publish", ".set", ".bulk_set", ".set_status",
	}
	idempotentExact := map[string]bool{
		"comparison.fill_values":       true,
		"content.bulk_publish":         true,
		"docs.organize":                true,
		"forum.threads.solve":          true,
		"roadmap.release.attach_items": true,
		"user.update_profile":          true,
		"wiki_page.review_revision":    true,
	}
	openWorld := map[string]bool{
		"comparison.refresh":             true,
		"content.regenerate_from_source": true,
		"external.fetch":                 true,
		"external.search":                true,
		"record.update_now":              true,
		"source.crawl_now":               true,
		"source.discover":                true,
	}

	for name, row := range cat.rows {
		writes, _ := row.config["writes_user_data"].(bool)

		readOnly := !writes

		destructive := false
		if writes {
			destructive = !(strings.Contains(name, "create") || additiveExact[name])
		}

		idempotent := false
		switch {
		case !writes:
			idempotent = true
		default:
			for _, suf := range idempotentSuffixes {
				if strings.HasSuffix(name, suf) {
					idempotent = true
					break
				}
			}
			if !idempotent {
				idempotent = idempotentExact[name]
			}
		}

		annotations := map[string]any{
			"read_only_hint":   readOnly,
			"destructive_hint": destructive,
			"idempotent_hint":  idempotent,
			"open_world_hint":  openWorld[name],
		}
		// jsonb_set merge semantics: pre-existing annotation keys the
		// backfill does not set survive (there were none before 001259,
		// but the merge is cheap to honor).
		if existing, ok := row.config["mcp_annotations"].(map[string]any); ok {
			for k, v := range annotations {
				existing[k] = v
			}
			row.config["mcp_annotations"] = existing
		} else {
			row.config["mcp_annotations"] = annotations
		}
	}
}

// whereNames extracts the tool names a WHERE clause scopes to — supports the
// `name = 'x'` and `name IN ('a','b')` forms the repo uses. Additional AND
// conditions are ignored deliberately: they were true when the migration ran
// (they guard against reapplying state, not against the target rows).
func whereNames(where string) []string {
	if m := nameEqRe.FindStringSubmatch(where); m != nil {
		return []string{strings.ReplaceAll(m[1], "''", "'")}
	}
	if m := nameInRe.FindStringSubmatch(where); m != nil {
		var names []string
		for _, part := range splitTopLevelCommas(m[1]) {
			names = append(names, unquote(part))
		}
		return names
	}
	return nil
}

type jsonbSetAssignment struct {
	path          []string
	rawExpr       string
	createMissing bool
}

var jsonbSetPrefixRe = regexp.MustCompile(`(?is)^config\s*=\s*jsonb_set\(\s*`)

// parseJsonbSetAssignment parses the supported jsonb_set assignment form
// using the same string/parenthesis-aware lexer as the surrounding SQL
// replay. A regular expression cannot separate the replacement expression
// from the optional create_missing boolean reliably: a non-greedy capture
// can absorb the boolean into the JSON expression, silently replaying a
// production no-op as if it had created the key.
func parseJsonbSetAssignment(assign string) (jsonbSetAssignment, bool) {
	var out jsonbSetAssignment

	loc := jsonbSetPrefixRe.FindStringIndex(assign)
	if loc == nil || loc[0] != 0 {
		return out, false
	}

	// The prefix regexp consumes the opening parenthesis. Scan to its
	// matching close while honoring Postgres string literals.
	depth := 1
	start := loc[1]
	end := -1
	for i := start; i < len(assign); i++ {
		switch assign[i] {
		case '\'':
			_, ni := scanPGString(assign, i)
			i = ni - 1
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				end = i
			}
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 || strings.TrimSpace(assign[end+1:]) != "" {
		return out, false
	}

	parts := splitTopLevelCommas(assign[start:end])
	if len(parts) != 3 && len(parts) != 4 {
		return out, false
	}
	if !strings.EqualFold(strings.TrimSpace(parts[0]), "config") {
		return out, false
	}

	pathText := strings.TrimSpace(unquote(parts[1]))
	if len(pathText) < 2 || pathText[0] != '{' || pathText[len(pathText)-1] != '}' {
		return out, false
	}
	pathText = pathText[1 : len(pathText)-1]
	for _, part := range strings.Split(pathText, ",") {
		out.path = append(out.path, strings.TrimSpace(part))
	}

	out.rawExpr = strings.TrimSpace(parts[2])
	out.createMissing = true
	if len(parts) == 4 {
		switch strings.ToLower(strings.TrimSpace(parts[3])) {
		case "true":
			out.createMissing = true
		case "false":
			out.createMissing = false
		default:
			return out, false
		}
	}

	return out, true
}

func applyConfigPatch(cfg map[string]any, path []string, value any, createMissing bool) {
	if len(path) == 1 {
		if !createMissing {
			if _, ok := cfg[path[0]]; !ok {
				return
			}
		}
		cfg[path[0]] = value
		return
	}
	next, ok := cfg[path[0]].(map[string]any)
	if !ok {
		// PostgreSQL jsonb_set never creates missing intermediate path
		// elements, even when create_missing is true.
		return
	}
	applyConfigPatch(next, path[1:], value, createMissing)
}

func mergeConfig(cfg map[string]any, patch map[string]any) {
	for k, v := range patch {
		cfg[k] = v
	}
}

var (
	whereRe   = regexp.MustCompile(`\sWHERE\s`)
	mergeRe   = regexp.MustCompile(`(?is)^config\s*=\s*config\s*\|\|\s*(.+)$`)
	replaceRe = regexp.MustCompile(`(?is)^config\s*=\s*'(.*)$`)
	enabledRe = regexp.MustCompile(`(?is)^is_enabled\s*=\s*(true|false)$`)
	permRe    = regexp.MustCompile(`(?is)^required_permission\s*=\s*(.+)$`)
	ignoredRe = regexp.MustCompile(`(?is)^(updated_at|description|category)\s*=`)
)

// applyUpdate applies one UPDATE statement's assignments to the replayed
// rows matching its WHERE clause. Returns false when the statement uses a
// form the replay does not support.
func applyUpdate(cat *replayedCatalog, stmt string) bool {
	m := updateRe.FindStringSubmatch(stmt)
	if m == nil {
		return true // not an UPDATE — caller filters
	}
	body := m[1]

	var whereClause string

	// Split off WHERE at top level — whitespace-flexible because SET clauses
	// in the repo's migrations often span multiple lines.
	whereLoc := whereRe.FindStringIndex(strings.ToUpper(body))
	if whereLoc == nil {
		cat.unsupported = append(cat.unsupported, "UPDATE without WHERE: "+truncateSQL(stmt))
		return false
	}
	setClause := body[:whereLoc[0]]
	whereClause = body[whereLoc[1]:]

	names := whereNames(whereClause)
	if len(names) == 0 {
		// Non-name-scoped WHEREs are tolerable only when every assignment is
		// contract-neutral (category/description/updated_at) — e.g. the
		// agent_learning → agent_academy category rename. Anything touching
		// config/permissions/enabled state must be replayable.
		neutralOnly := true
		for _, assign := range splitTopLevelCommas(setClause) {
			if !ignoredRe.MatchString(strings.TrimSpace(assign)) {
				neutralOnly = false
				break
			}
		}
		if neutralOnly {
			return true
		}
		cat.unsupported = append(cat.unsupported, "UPDATE with unparseable WHERE: "+truncateSQL(stmt))
		return false
	}

	for _, assign := range splitTopLevelCommas(setClause) {
		assign = strings.TrimSpace(assign)
		jsonbSet, isJSONBSet := parseJsonbSetAssignment(assign)
		switch {
		case ignoredRe.MatchString(assign):
			// description/category/updated_at — no contract impact
		case enabledRe.MatchString(assign):
			mm := enabledRe.FindStringSubmatch(assign)
			for _, n := range names {
				if row, ok := cat.rows[n]; ok {
					row.enabled = mm[1] == "true"
				}
			}
		case permRe.MatchString(assign):
			mm := permRe.FindStringSubmatch(assign)
			v := strings.TrimSpace(mm[1])
			for _, n := range names {
				if row, ok := cat.rows[n]; ok {
					if strings.EqualFold(v, "NULL") {
						row.requiredPerm = ""
					} else {
						row.requiredPerm = unquote(v)
					}
				}
			}
		case isJSONBSet:
			createMissing := jsonbSet.createMissing
			path := jsonbSet.path
			rawExpr := jsonbSet.rawExpr
			toJsonb := false
			if strings.HasPrefix(strings.ToLower(rawExpr), "to_jsonb(") {
				// to_jsonb('text'::text) — a JSON string value of the inner literal
				toJsonb = true
				rawExpr = strings.TrimSpace(rawExpr[len("to_jsonb("):])
				if strings.HasSuffix(rawExpr, ")") {
					rawExpr = strings.TrimSpace(rawExpr[:len(rawExpr)-1])
				}
			}
			rawVal := unquote(rawExpr)
			if toJsonb {
				rawBytes, _ := json.Marshal(rawVal)
				rawVal = string(rawBytes)
			}
			var val any
			if err := json.Unmarshal([]byte(rawVal), &val); err != nil {
				// bare scalar fallback (e.g. 'true' without ::jsonb cast still parses;
				// anything else is genuinely unsupported)
				cat.unsupported = append(cat.unsupported, fmt.Sprintf("jsonb_set value unparseable for %v: %s", path, truncateSQL(stmt)))
				return false
			}
			for _, n := range names {
				if row, ok := cat.rows[n]; ok {
					applyConfigPatch(row.config, path, val, createMissing)
				}
			}
		case mergeRe.MatchString(assign):
			mm := mergeRe.FindStringSubmatch(assign)
			rawVal := unquote(mm[1])
			var patch map[string]any
			if err := json.Unmarshal([]byte(rawVal), &patch); err != nil {
				cat.unsupported = append(cat.unsupported, "merge value unparseable: "+truncateSQL(stmt))
				return false
			}
			for _, n := range names {
				if row, ok := cat.rows[n]; ok {
					mergeConfig(row.config, patch)
				}
			}
		case replaceRe.MatchString(assign):
			rawVal := unquote(assign[len("config ="):])
			var cfg map[string]any
			if err := json.Unmarshal([]byte(rawVal), &cfg); err != nil {
				cat.unsupported = append(cat.unsupported, "replacement config unparseable: "+truncateSQL(stmt))
				return false
			}
			for _, n := range names {
				if row, ok := cat.rows[n]; ok {
					row.config = cfg
				}
			}
		default:
			cat.unsupported = append(cat.unsupported, "unsupported assignment: "+truncateSQL(assign)+" in "+truncateSQL(stmt))
			return false
		}
	}
	return true
}

func truncateSQL(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 110 {
		return s[:110] + "…"
	}
	return s
}

func applyInsert(cat *replayedCatalog, stmt string) {
	m := insertRe.FindStringSubmatch(stmt)
	if m == nil {
		return
	}
	tuples := parseValuesTuples(m[2])
	colList := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(m[1]), "("), ")")

	var colIdx map[string]int
	if colList != "" {
		colIdx = map[string]int{}
		for i, c := range strings.Split(colList, ",") {
			colIdx[strings.TrimSpace(c)] = i
		}
	}

	for _, fields := range tuples {
		get := func(col string, pos int) string {
			if colIdx != nil {
				if idx, ok := colIdx[col]; ok && idx < len(fields) {
					return unquote(fields[idx])
				}
				return ""
			}
			if pos < len(fields) {
				return unquote(fields[pos])
			}
			return ""
		}

		name := get("name", 1)
		if name == "" {
			continue
		}
		cfgRaw := get("config", 4)
		cfg := map[string]any{}
		if cfgRaw != "" {
			_ = json.Unmarshal([]byte(cfgRaw), &cfg)
		}
		if cfg == nil {
			cfg = map[string]any{}
		}
		enabled := strings.EqualFold(get("is_enabled", 5), "true")
		perm := get("required_permission", 6)
		if strings.EqualFold(perm, "NULL") {
			perm = ""
		}

		if existing, ok := cat.rows[name]; ok {
			// ON CONFLICT DO UPDATE replaces the row wholesale — matches the
			// upsert style every seed migration uses.
			_ = existing
		}
		cat.rows[name] = &catalogSeedRow{
			name:         name,
			enabled:      enabled,
			requiredPerm: perm,
			config:       cfg,
		}
	}
}

func applyDelete(cat *replayedCatalog, stmt string) {
	m := deleteRe.FindStringSubmatch(stmt)
	if m == nil {
		return
	}
	for _, n := range whereNames(m[1]) {
		delete(cat.rows, n)
	}
}

// applyAcademyRename reproduces the exact ai_tools effects of migration
// 000800 (learn → academy product rename) that the statement replay cannot
// evaluate: row renames learn.* → academy.*, permission renames
// learning.* → academy.*, and the config text replacements.
func applyAcademyRename(cat *replayedCatalog) {
	renamed := map[string]*catalogSeedRow{}

	for name, row := range cat.rows {
		if strings.HasPrefix(name, "learn.") {
			delete(cat.rows, name)
			row.name = "academy." + strings.TrimPrefix(name, "learn.")
			renamed[row.name] = row
		}

		if strings.HasPrefix(row.requiredPerm, "learning.") {
			row.requiredPerm = "academy." + strings.TrimPrefix(row.requiredPerm, "learning.")
		}

		raw, err := json.Marshal(row.config)
		if err == nil {
			text := strings.ReplaceAll(string(raw), `"learn.`, `"academy.`)
			text = strings.ReplaceAll(text, `"handler": "Learn`, `"handler": "Academy`)
			var cfg map[string]any
			if json.Unmarshal([]byte(text), &cfg) == nil {
				row.config = cfg
			}
		}
	}

	for name, row := range renamed {
		cat.rows[name] = row
	}
}

// replayAgentToolSeeds replays every migration's ai_tools statements in
// filename order — the same ordering golang-migrate applies them.
func replayAgentToolSeeds(t *testing.T) *replayedCatalog {
	t.Helper()

	files, err := filepath.Glob("../../migrations/*.up.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("migration glob failed: %v", err)
	}
	sort.Strings(files)

	cat := &replayedCatalog{rows: map[string]*catalogSeedRow{}}

	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read migration %s: %v", f, err)
		}
		renameFile := strings.Contains(f, "000800_academy_rename")
		annotationsFile := strings.Contains(f, "001259_agent_tool_mcp_annotations")
		for _, stmt := range splitStatements(string(raw)) {
			upper := strings.ToUpper(strings.TrimSpace(stmt))
			switch {
			case renameFile && (strings.HasPrefix(upper, "UPDATE PUBLIC.AI_TOOLS") || strings.HasPrefix(upper, "UPDATE AI_TOOLS")):
				// The rename migration transforms rows with SQL expressions
				// the replay cannot evaluate (substring concat, replace()
				// chains) — applyAcademyRename below reproduces its exact
				// semantics instead.
			case annotationsFile && (strings.HasPrefix(upper, "UPDATE PUBLIC.AI_TOOLS") || strings.HasPrefix(upper, "UPDATE AI_TOOLS")):
				// The annotations backfill is a single mass UPDATE without a
				// WHERE clause whose values are CASE expressions over each
				// row's name and writes_user_data flag — applyMCPAnnotationBackfill
				// below reproduces its exact semantics instead.
			case strings.HasPrefix(upper, "INSERT INTO PUBLIC.AI_TOOLS") || strings.HasPrefix(upper, "INSERT INTO AI_TOOLS"):
				applyInsert(cat, stmt)
			case strings.HasPrefix(upper, "UPDATE PUBLIC.AI_TOOLS") || strings.HasPrefix(upper, "UPDATE AI_TOOLS"):
				applyUpdate(cat, stmt)
			case strings.HasPrefix(upper, "DELETE FROM PUBLIC.AI_TOOLS") || strings.HasPrefix(upper, "DELETE FROM AI_TOOLS"):
				applyDelete(cat, stmt)
			}
		}
		if renameFile {
			applyAcademyRename(cat)
		}
		if annotationsFile {
			applyMCPAnnotationBackfill(cat)
		}
	}

	return cat
}

// ---------------------------------------------------------------------------
// Contract tests
// ---------------------------------------------------------------------------

func TestAgentToolCatalogReplayHarness(t *testing.T) {
	t.Parallel()

	cat := replayAgentToolSeeds(t)

	if len(cat.rows) < 100 {
		t.Fatalf("replay produced only %d tools — harness is broken", len(cat.rows))
	}

	if len(cat.unsupported) > 0 {
		t.Fatalf("unsupported ai_tools migration forms (%d) — extend the replay parser or keep to supported forms:\n%s",
			len(cat.unsupported), strings.Join(cat.unsupported, "\n"))
	}

	// Every row's config must parse into the executor's ToolConfig shape.
	for name, row := range cat.rows {
		raw, err := json.Marshal(row.config)
		if err != nil {
			t.Fatalf("%s: config re-marshal: %v", name, err)
		}
		var cfg ai.ToolConfig
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Errorf("%s: config does not parse into ToolConfig: %v", name, err)
		}
	}
}

func TestAgentToolConfigNameConsistency(t *testing.T) {
	t.Parallel()

	cat := replayAgentToolSeeds(t)

	for name, row := range cat.rows {
		if !row.enabled {
			continue
		}
		if fn, _ := row.config["function_name"].(string); fn != "" && fn != name {
			t.Errorf("%s: config function_name %q disagrees with row name", name, fn)
		}
	}
}

// entityOpSuffixes are the generic WritableToolOps op names — rows named
// <tool_type>.<op> are backed by the per-entity generic writers rather than
// statically registered handlers.
var entityOpSuffixes = []string{".create", ".update", ".delete", ".assign_geo"}

func entityOpToolType(name string) string {
	for _, suffix := range entityOpSuffixes {
		if strings.HasSuffix(name, suffix) {
			return strings.TrimSuffix(name, suffix)
		}
	}
	return ""
}

func TestAgentToolHandlerParity(t *testing.T) {
	t.Parallel()

	cat := replayAgentToolSeeds(t)

	registry := ai.NewToolHandlerRegistry()
	deps := &ai.ToolDeps{}
	ai.RegisterPhase4Tools(registry, deps)
	ai.RegisterPhase9Tools(registry, deps)

	cataloguedTypes := map[string]bool{}
	for _, def := range toolCatalog {
		cataloguedTypes[def.toolType] = true
	}

	var missing []string
	var uncatalogued []string

	for name, row := range cat.rows {
		if !row.enabled {
			continue
		}

		if registry.Handler(name) != nil {
			continue // statically covered
		}

		if toolType := entityOpToolType(name); toolType != "" {
			if cataloguedTypes[toolType] {
				continue // plausibly covered by the generic writers
			}
			uncatalogued = append(uncatalogued, name)
			continue
		}

		missing = append(missing, name)
	}

	sort.Strings(missing)
	sort.Strings(uncatalogued)

	if len(uncatalogued) > 0 {
		t.Errorf("enabled entity-op tools whose type is not in the server toolCatalog (dead tools):\n%s", strings.Join(uncatalogued, "\n"))
	}
	if len(missing) > 0 {
		t.Errorf("enabled catalog tools with no registered handler (dead tools):\n%s", strings.Join(missing, "\n"))
	}
}

// TestAgentToolSchemaDriftPins pins advertised schema properties for the
// dedicated high-traffic tools. The failure mode this catches: the handler
// accepts an argument the schema never advertises — invisible to MCP and
// LLM callers, which strictly follow the advertised schema. When a handler
// legitimately grows an argument, extend the schema seed AND the pin.
func TestAgentToolSchemaDriftPins(t *testing.T) {
	t.Parallel()

	cat := replayAgentToolSeeds(t)

	pins := map[string][]string{
		"content.create": {
			"title", "body", "content_type", "author_id", "geo_space_id",
			"space_id", "organization_id", "publish_at", "guide_category",
			"tags", "field_values",
			"meta_title", "meta_description", "og_image_url",
			"seo_indexable", "featured_image_id", "visibility",
		},
		"content.create_draft": {
			"title", "body", "content_type", "author_id", "geo_space_id",
			"space_id", "organization_id", "publish_at", "guide_category",
			"tags", "field_values", "original_prompt", "ai_persona_id",
		},
		"content.update": {
			"content_id", "author_id", "meta_title", "meta_description", "og_image_url",
			"seo_indexable", "featured_image_id", "visibility",
		},
		"academy.lessons.create": {
			"module_id", "title", "slug", "lesson_type", "content", "media_id",
			"duration_minutes", "sort_order", "is_published", "is_preview",
		},
		"academy.lessons.update": {
			"lesson_id", "title", "lesson_type", "content", "media_id",
			"duration_minutes", "sort_order", "is_published", "is_preview",
		},
		"academy.tracks.update": {
			"track_id", "title", "description", "difficulty", "cover_media_id",
			"is_published", "sort_order", "category", "subscription_eligible",
		},
		"wiki.generate_draft":       {"space_slug", "page_slug", "title", "category", "prompt"},
		"wiki_page.submit_revision": {"space_slug", "page_slug", "content", "ops", "summary"},
		"roadmap.item.create":       {"title", "slug", "summary", "body", "category_id", "status", "sort_order", "is_flagship", "target_window", "feature_flag_key", "release_id"},
		"roadmap.item.update":       {"id", "title", "slug", "summary", "body", "category_id", "sort_order", "is_flagship", "target_window", "feature_flag_key", "release_id"},
		"roadmap.release.create":    {"version", "slug", "title", "summary", "body", "surface", "is_esr", "released_at", "eol_at", "sort_order", "status"},
		"roadmap.release.update":    {"id", "version", "slug", "title", "summary", "body", "surface", "is_esr", "released_at", "eol_at", "sort_order"},
		"tools.list":                {"category"},
		"tools.read":                {"tool_type", "tool_id"},
		"content.campaign.create":   {"prompt", "count", "content_type", "persona_ids", "auto_provision_personas", "auto_assign", "target_space_id", "target_tags", "run_immediately"},
		"crs.calculate": {
			"marital_status", "age", "education", "first_language", "clb_first",
			"clb_second", "french_clb", "canadian_experience_years", "foreign_experience_years",
			"certificate_of_qualification", "spouse", "provincial_nomination", "job_offer",
			"sibling_in_canada", "canadian_education", "ruleset_version",
		},
	}

	for name, wantProps := range pins {
		row, ok := cat.rows[name]
		if !ok {
			t.Errorf("%s: not present in replayed catalog", name)
			continue
		}
		params, _ := row.config["parameters"].(map[string]any)
		props, _ := params["properties"].(map[string]any)
		for _, prop := range wantProps {
			if _, ok := props[prop]; !ok {
				t.Errorf("%s: handler accepts %q but the advertised schema does not (schema/handler drift)", name, prop)
			}
		}
	}

	requiredPins := map[string][]string{
		"academy.tracks.update":   {"track_id"},
		"academy.lessons.update":  {"lesson_id"},
		"tools.read":              {"tool_type", "tool_id"},
		"content.campaign.create": {"prompt", "count"},
	}

	for name, want := range requiredPins {
		row, ok := cat.rows[name]
		if !ok {
			t.Errorf("%s: not present in replayed catalog", name)
			continue
		}
		params, _ := row.config["parameters"].(map[string]any)
		rawRequired, _ := params["required"].([]any)
		got := make(map[string]bool, len(rawRequired))
		for _, v := range rawRequired {
			if sv, ok := v.(string); ok {
				got[sv] = true
			}
		}
		if len(got) != len(want) {
			t.Errorf("%s: required set = %v, want exactly %v", name, rawRequired, want)
			continue
		}
		for _, prop := range want {
			if !got[prop] {
				t.Errorf("%s: required set = %v, missing %q", name, rawRequired, prop)
			}
		}
	}

	descriptionPins := map[string]map[string]string{
		"content.update": {
			"author_id":    "Author UUID. Omit to keep the current author. Changing authorship requires content.assign_author; non-self targets must be AI persona bot accounts",
			"field_values": "Replacement editorial JSONB bag for contents.field_values. Omitted top-level keys whose names begin with _ are preserved server-side, but nested _ai_provenance objects are not deep-merged — read content.field_values, merge provenance keys, resubmit the complete bag, and verify the readback. Not for structured custom field values.",
		},
		"content.create": {
			"field_values": "Free-form JSONB for the contents.field_values column (page builder blocks, workflow provenance). A caller-supplied _ai_provenance object keeps workflow extension keys, while server-resolved ai_generated, prompted_by_user_id, ai_persona_id, and original_prompt fields remain authoritative. Not for structured custom field values — use custom_field_values.bulk_set after content creation.",
		},
		"comparison.create": {
			"depth":      "JCE comparison depth: quick or detailed. Pass explicitly — item_ref use without depth defaults to quick, while omitting depth for plain-name items uses the legacy comparison flow. Quick workspaces are private drafts; detailed matrices are publishable.",
			"visibility": "Visibility for a detailed JCE comparison. Detailed matrices default to private when omitted; quick workspaces are always private. Only the legacy no-depth fallback defaults to members.",
		},
	}

	for name, props := range descriptionPins {
		row, ok := cat.rows[name]
		if !ok {
			t.Errorf("%s: not present in replayed catalog", name)
			continue
		}
		params, _ := row.config["parameters"].(map[string]any)
		schemaProps, _ := params["properties"].(map[string]any)
		for prop, want := range props {
			propSchema, _ := schemaProps[prop].(map[string]any)
			if got, _ := propSchema["description"].(string); got != want {
				t.Errorf("%s.%s description = %q, want %q", name, prop, got, want)
			}
		}
	}
}

// TestAgentToolMCPAnnotationPins pins exact MCP safety metadata for tools
// seeded after migration 001259. These annotations are connector-directory
// semantics, not writes_user_data approximations: creates/generations that
// append drafts are additive, while update/reorder/delete operations are
// destructive but idempotent.
func TestAgentToolMCPAnnotationPins(t *testing.T) {
	t.Parallel()

	cat := replayAgentToolSeeds(t)

	type pin struct {
		readOnly    bool
		destructive bool
		idempotent  bool
		openWorld   bool
	}

	pins := map[string]pin{
		"academy.modules.list":    {true, false, true, false},
		"academy.modules.create":  {false, false, false, false},
		"academy.modules.update":  {false, true, true, false},
		"academy.modules.reorder": {false, true, true, false},
		"academy.modules.delete":  {false, true, true, false},
		"wiki.generate_draft":     {false, false, false, false},
		"publishing.preflight":    {true, false, true, false},
		"publishing.verify":       {true, false, true, false},
		// Campaign run is a write (batch dispatch), additive rather than
		// destructive, and not safely repeatable without client_operation_id —
		// a bare repeated call errors invalid_status_transition.
		"content.campaign.run": {false, false, false, false},
	}

	for name, want := range pins {
		row, ok := cat.rows[name]
		if !ok {
			t.Errorf("%s: missing from replayed catalog", name)
			continue
		}
		ann, _ := row.config["mcp_annotations"].(map[string]any)
		if ann == nil {
			t.Errorf("%s: missing explicit mcp_annotations", name)
			continue
		}
		got := pin{
			readOnly:    ann["read_only_hint"] == true,
			destructive: ann["destructive_hint"] == true,
			idempotent:  ann["idempotent_hint"] == true,
			openWorld:   ann["open_world_hint"] == true,
		}
		if got != want {
			t.Errorf("%s: mcp_annotations = %+v, want %+v", name, got, want)
		}
	}
}

// TestAgentToolIdempotencySchemaCoverage pins the §103 schema-discoverability
// invariant (2026-12-12): every write-classified tool in the replayed catalog
// declares client_operation_id in its input schema — optional, string-typed,
// maxLength 128 — so MCP clients can discover the retry-safety contract from
// tools/list and strict validators cannot strip it. Write-classified mirrors
// the MCP annotation resolution (writes_user_data unless read_only_hint
// overrides it), the same rule the startup enrichment pass enforces in
// memory. A migration that seeds a write tool without the declaration fails
// here instead of reaching production.
func TestAgentToolIdempotencySchemaCoverage(t *testing.T) {
	t.Parallel()

	cat := replayAgentToolSeeds(t)

	names := make([]string, 0, len(cat.rows))
	for name := range cat.rows {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		row := cat.rows[name]

		writeClassified := false
		if w, ok := row.config["writes_user_data"].(bool); ok && w {
			writeClassified = true
		}
		if ann, _ := row.config["mcp_annotations"].(map[string]any); ann != nil {
			if ro, present := ann["read_only_hint"].(bool); present {
				writeClassified = !ro
			}
		}

		params, _ := row.config["parameters"].(map[string]any)
		props, _ := params["properties"].(map[string]any)
		frag, declared := props["client_operation_id"].(map[string]any)

		if !writeClassified {
			continue
		}

		if !declared {
			t.Errorf("%s: write-classified tool does not declare client_operation_id (§103 schema discoverability)", name)
			continue
		}

		if frag["type"] != "string" {
			t.Errorf("%s: client_operation_id must be string-typed, got %v", name, frag["type"])
		}
		if ml, _ := frag["maxLength"].(float64); ml != 128 {
			t.Errorf("%s: client_operation_id must carry maxLength 128, got %v", name, frag["maxLength"])
		}

		if req, _ := params["required"].([]any); req != nil {
			for _, r := range req {
				if r == "client_operation_id" {
					t.Errorf("%s: client_operation_id must never be required", name)
				}
			}
		}
	}
}
