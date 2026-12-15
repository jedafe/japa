package spaces

import (
	"encoding/json"
	"testing"
)

// TestMergeWikidataIDStamp covers the wiki_content merge contract behind the
// wiki:populate_facts re-run dedup stamp. The critical regression case is
// the jsonb 'null' literal: it unmarshals without error but zeroes the Go
// map, and writing into that nil map panicked before the nil-guard — every
// agent-created space stored exactly that value while the governed lane
// passed []byte("null") instead of SQL NULL.
func TestMergeWikidataIDStamp(t *testing.T) {
	t.Parallel()

	qid := "Q42"

	t.Run("SQL NULL merges into a fresh object", func(t *testing.T) {
		raw, ok := mergeWikidataIDStamp(nil, qid)
		if !ok {
			t.Fatal("expected merge for SQL NULL content")
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("merged output is not valid JSON: %v", err)
		}
		if m["wikidata_id"] != qid {
			t.Fatalf("wikidata_id = %v, want %q", m["wikidata_id"], qid)
		}
	})

	t.Run("jsonb null literal merges instead of panicking", func(t *testing.T) {
		// Regression: json.Unmarshal([]byte("null"), &m) leaves m nil, and
		// m["wikidata_id"] = qid on a nil map is a runtime panic.
		raw, ok := mergeWikidataIDStamp([]byte("null"), qid)
		if !ok {
			t.Fatal("expected merge for jsonb null literal")
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("merged output is not valid JSON: %v", err)
		}
		if m["wikidata_id"] != qid {
			t.Fatalf("wikidata_id = %v, want %q", m["wikidata_id"], qid)
		}
	})

	t.Run("existing object content is preserved", func(t *testing.T) {
		raw, ok := mergeWikidataIDStamp([]byte(`{"title":"Canada","extract":"…"}`), qid)
		if !ok {
			t.Fatal("expected merge into existing object")
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("merged output is not valid JSON: %v", err)
		}
		if m["title"] != "Canada" || m["wikidata_id"] != qid {
			t.Fatalf("unexpected merge result: %v", m)
		}
	})

	t.Run("same qid already stamped is a no-op", func(t *testing.T) {
		if _, ok := mergeWikidataIDStamp([]byte(`{"wikidata_id":"Q42"}`), qid); ok {
			t.Fatal("expected no-op for identical stamp")
		}
	})

	t.Run("different qid overwrites the stamp", func(t *testing.T) {
		raw, ok := mergeWikidataIDStamp([]byte(`{"wikidata_id":"Q1"}`), qid)
		if !ok {
			t.Fatal("expected re-stamp for a different qid")
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("merged output is not valid JSON: %v", err)
		}
		if m["wikidata_id"] != qid {
			t.Fatalf("wikidata_id = %v, want %q", m["wikidata_id"], qid)
		}
	})

	t.Run("non-object JSON is left untouched", func(t *testing.T) {
		for _, content := range [][]byte{[]byte(`["array"]`), []byte(`"scalar"`), []byte(`42`)} {
			if _, ok := mergeWikidataIDStamp(content, qid); ok {
				t.Fatalf("expected skip for non-object content %s", content)
			}
		}
	})

	t.Run("invalid JSON is left untouched", func(t *testing.T) {
		if _, ok := mergeWikidataIDStamp([]byte(`{corrupt`), qid); ok {
			t.Fatal("expected skip for invalid JSON")
		}
	})
}
