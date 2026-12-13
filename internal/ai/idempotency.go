package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
)

// Ref: .jeos/sections/103-ai-agent-executor.md (Executor-Level Write
// Idempotency) — migration 001309.

// OperationRecord is the stored state of one client-keyed idempotent
// operation. ResponseContent/ResponseMetadata are raw jsonb blobs of the
// terminal ToolResult; nil while the operation is in_progress.
type OperationRecord struct {
	RequestHash      string
	Status           string
	ResponseContent  []byte
	ResponseMetadata []byte
}

// TryStartOperation attempts to insert an in_progress row for
// (userID, toolName, opID). When the insert wins, owned=true and the caller
// must dispatch and later CompleteOperation or AbandonOperation. When the
// key already exists, owned=false and rec describes the existing row.
// // Stale reclamation (§103): before inserting, an existing in_progress row
// for the same key older than agent.idempotency_stale_minutes (default 15 —
// the system_settings value is read in the same statement so operator changes
// are hot) is deleted — a crashed attempt never blocks a retry beyond the
// stale window. A terminal row is never reclaimed here; only the retention
// sweep removes those.
func (s *Store) TryStartOperation(ctx context.Context, userID pgtype.UUID, toolName, opID, hash string) (rec *OperationRecord, owned bool, err error) {
	// Stale reclamation runs as a separate statement: a data-modifying CTE
	// shares one snapshot with the INSERT, so the insert can never observe
	// the delete (the conflict would persist and the row would vanish
	// without a replacement). Two statements race safely — the DELETE is
	// idempotent and the unique constraint still arbitrates ownership.
	if err := gen.New(s.write).ReclaimStaleAgentOperation(ctx, gen.ReclaimStaleAgentOperationParams{
		UserID:            userID,
		ToolName:          toolName,
		ClientOperationID: opID,
	}); err != nil {
		return nil, false, fmt.Errorf("reclaiming stale idempotent operation: %w", err)
	}

	tag, err := gen.New(s.write).TryInsertAgentOperation(ctx, gen.TryInsertAgentOperationParams{
		UserID:            userID,
		ToolName:          toolName,
		ClientOperationID: opID,
		RequestHash:       hash,
	})
	if err != nil {
		return nil, false, fmt.Errorf("starting idempotent operation: %w", err)
	}

	if tag == 1 {
		return nil, true, nil
	}

	rec = &OperationRecord{}
	row, err := gen.New(s.write).GetAgentOperation(ctx, gen.GetAgentOperationParams{
		UserID:            userID,
		ToolName:          toolName,
		ClientOperationID: opID,
	})
	if err == pgx.ErrNoRows {
		// The row vanished between our conflicting INSERT and this SELECT —
		// the first owner abandoned (or the sweep reclaimed) mid-handshake.
		// Retrying the insert re-establishes protection; falling through
		// unprotected would duplicate the very write the key exists to
		// guard.
		tag, err = gen.New(s.write).TryInsertAgentOperation(ctx, gen.TryInsertAgentOperationParams{
			UserID:            userID,
			ToolName:          toolName,
			ClientOperationID: opID,
			RequestHash:       hash,
		})
		if err != nil {
			return nil, false, fmt.Errorf("restarting idempotent operation: %w", err)
		}

		if tag == 1 {
			return nil, true, nil
		}

		// A concurrent retry won the re-insert — read its row and treat
		// this as a conflict.
		row, err = gen.New(s.write).GetAgentOperation(ctx, gen.GetAgentOperationParams{
			UserID:            userID,
			ToolName:          toolName,
			ClientOperationID: opID,
		})
	}

	if err != nil {
		if err == pgx.ErrNoRows {
			// Extremely narrow residual race — fail closed rather than
			// execute without protection.
			return nil, false, fmt.Errorf("idempotent operation row unstable for %q", opID)
		}

		return nil, false, fmt.Errorf("reading idempotent operation: %w", err)
	}

	rec.RequestHash = row.RequestHash
	rec.Status = row.Status
	if row.ResponseContent != nil {
		rec.ResponseContent = []byte(*row.ResponseContent)
	}
	rec.ResponseMetadata = row.ResponseMetadata

	return rec, false, nil
}

// CompleteOperation marks the operation terminal and stores the response
// payload for replay.
func (s *Store) CompleteOperation(ctx context.Context, userID pgtype.UUID, toolName, opID, status string, content, metadata []byte) error {
	if len(content) == 0 {
		content = []byte("{}")
	}

	var contentText *string
	if content != nil {
		t := string(content)
		contentText = &t
	}

	if err := gen.New(s.write).CompleteAgentOperation(ctx, gen.CompleteAgentOperationParams{
		Status:            status,
		ResponseContent:   contentText,
		ResponseMetadata:  metadata,
		UserID:            userID,
		ToolName:          toolName,
		ClientOperationID: opID,
	}); err != nil {
		return fmt.Errorf("completing idempotent operation: %w", err)
	}

	return nil
}

// AbandonOperation deletes the in_progress row so a retry re-executes —
// used when the handler failed with an infrastructure error before
// producing a deterministic result.
func (s *Store) AbandonOperation(ctx context.Context, userID pgtype.UUID, toolName, opID string) error {
	if err := gen.New(s.write).AbandonAgentOperation(ctx, gen.AbandonAgentOperationParams{
		UserID:            userID,
		ToolName:          toolName,
		ClientOperationID: opID,
	}); err != nil {
		return fmt.Errorf("abandoning idempotent operation: %w", err)
	}

	return nil
}

// clientOperationID extracts the executor-level idempotency key from raw
// tool-call arguments, or "" when absent.
func clientOperationID(args json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(args, &m) != nil {
		return ""
	}

	if v, ok := m["client_operation_id"].(string); ok {
		return v
	}

	return ""
}

// hashRequestArgs produces the SHA-256 hex digest of the canonical JSON
// encoding of args with client_operation_id removed. Keys are sorted so
// semantically identical payloads hash identically regardless of key order.
func hashRequestArgs(args json.RawMessage) string {
	var m map[string]any
	// UseNumber preserves integer precision: float64 decoding rounds
	// integers beyond 2^53, which could collide two distinct payloads into
	// one hash — replaying the wrong cached response.
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.UseNumber()
	if dec.Decode(&m) != nil {
		m = map[string]any{}
	}
	delete(m, "client_operation_id")

	canonical := canonicalJSON(m)
	sum := sha256.Sum256([]byte(canonical))

	return hex.EncodeToString(sum[:])
}

// canonicalJSON renders a decoded JSON value deterministically: object keys
// sorted, no whitespace.
func canonicalJSON(v any) string {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		out := "{"
		for i, k := range keys {
			if i > 0 {
				out += ","
			}
			kb, _ := json.Marshal(k)
			out += string(kb) + ":" + canonicalJSON(t[k])
		}

		return out + "}"
	case json.Number:
		return t.String()
	case []any:
		out := "["
		for i, e := range t {
			if i > 0 {
				out += ","
			}
			out += canonicalJSON(e)
		}

		return out + "]"
	default:
		b, _ := json.Marshal(t)

		return string(b)
	}
}

// clientOperationIDValidated extracts the key with validation: the second
// return value is true when the key is present but invalid (non-string,
// blank — including the empty string — or over 128 characters). Absent or
// explicit-null keys are valid with an empty first return: the idempotency
// feature is simply off for the call. An empty-string key is NOT treated
// as absent — a present-but-degenerate key means the client believes it
// has retry protection it would not actually get (all operations sharing
// "" would collide on the idempotency unique index), so the spec requires
// rejection over silent degradation (§103: "never silently ignored").
func clientOperationIDValidated(args json.RawMessage) (string, bool) {
	var m map[string]any
	if json.Unmarshal(args, &m) != nil {
		return "", false
	}

	raw, present := m["client_operation_id"]
	if !present || raw == nil {
		return "", false
	}

	s, ok := raw.(string)
	if !ok {
		return "", true
	}
	if strings.TrimSpace(s) == "" {
		return "", true
	}
	if len(s) > 128 {
		return "", true
	}

	return s, false
}

// clientOperationIDSchemaFragment is the canonical JSON-schema declaration of
// the executor-level idempotency key, injected into every write-classified
// tool's input schema (§103 schema discoverability amendment, 2026-12-12).
// The description intentionally teaches the retry contract — it is the
// text MCP clients and LLM tool-use harnesses read when deciding how to
// call the tool.
func clientOperationIDSchemaFragment() map[string]any {
	return map[string]any{
		"type":      "string",
		"maxLength": 128,
		"description": "Optional idempotency key that makes this write retry-safe. " +
			"Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, " +
			"and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays " +
			"the original response instead of executing twice. Never reuse a key with a different payload — the call " +
			"fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters.",
	}
}

// writeClassified reports whether the tool is a write in MCP annotation
// terms — the inverse of the resolved readOnlyHint, mirroring
// mcp.annotationsForTool: writes_user_data unless an explicit
// mcp_annotations.read_only_hint override exists.
func (c ToolConfig) writeClassified() bool {
	readOnly := !c.WritesUserData
	if c.MCPAnnotations != nil && c.MCPAnnotations.ReadOnlyHint != nil {
		readOnly = *c.MCPAnnotations.ReadOnlyHint
	}

	return !readOnly
}

// EnrichIdempotencySchemas injects the client_operation_id property into the
// input schema of every write-classified tool whose schema does not already
// declare it (§103 schema discoverability amendment, 2026-12-12). The
// property is always optional and never enters required — calls without the
// key are unaffected. Idempotent by construction; returns the number of
// schemas patched so startup can log drift (a nonzero count after the
// seeding migration means a tool row shipped without the declaration).
func (r *ToolHandlerRegistry) EnrichIdempotencySchemas() int {
	if r == nil {
		return 0
	}

	patched := 0

	for name, lt := range r.configs {
		if !lt.config.writeClassified() {
			continue
		}

		params := lt.config.Parameters
		if params == nil {
			params = map[string]any{"type": "object"}
		}

		props, ok := params["properties"].(map[string]any)
		if !ok {
			props = map[string]any{}
			params["properties"] = props
		}

		if _, declared := props["client_operation_id"]; declared {
			continue
		}

		props["client_operation_id"] = clientOperationIDSchemaFragment()
		lt.config.Parameters = params
		r.configs[name] = lt
		patched++
	}

	return patched
}
