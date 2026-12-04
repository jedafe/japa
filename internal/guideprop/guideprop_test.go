package guideprop

import (
	"testing"
)

func TestNormalizeValue(t *testing.T) {
	t.Parallel()

	// Text: strings trim, empty/missing/non-string skip.
	if v, ok := normalizeValue("  hello  ", KindText); !ok || v.text == nil || *v.text != "hello" {
		t.Fatalf("text normalize: %+v ok=%v", v, ok)
	}
	for _, bad := range []any{"", "   ", nil, 42, true, []any{"x"}} {
		if _, ok := normalizeValue(bad, KindText); ok {
			t.Fatalf("text %v must not normalize", bad)
		}
	}

	// Multiline: newline strings and arrays both produce jsonb arrays.
	v, ok := normalizeValue("passport\n\n birth certificate \n", KindMultiline)
	if !ok || string(v.jsonb) != `["passport","birth certificate"]` {
		t.Fatalf("multiline lines: %s ok=%v", v.jsonb, ok)
	}
	v, ok = normalizeValue(`["a","b"]`, KindMultiline)
	if !ok || string(v.jsonb) != `["a","b"]` {
		t.Fatalf("multiline json passthrough: %s ok=%v", v.jsonb, ok)
	}
	if _, ok := normalizeValue("", KindMultiline); ok {
		t.Fatal("empty multiline must skip")
	}

	// Bool: only real booleans propagate.
	if v, ok := normalizeValue(true, KindBool); !ok || v.boolean == nil || !*v.boolean {
		t.Fatalf("bool normalize: %+v ok=%v", v, ok)
	}
	for _, bad := range []any{"true", 1, nil} {
		if _, ok := normalizeValue(bad, KindBool); ok {
			t.Fatalf("bool %v must not normalize", bad)
		}
	}
}

// jsonEqual must treat key order/whitespace as equal and null/empty as
// distinct from populated — the value-equality short-circuit depends on it.
func TestJSONEqual(t *testing.T) {
	t.Parallel()

	if !jsonEqual([]byte(`["a","b"]`), []byte(`[ "a" , "b" ]`)) {
		t.Fatal("whitespace-insensitive comparison failed")
	}
	if jsonEqual([]byte(`["a"]`), []byte(`["a","b"]`)) {
		t.Fatal("different arrays must differ")
	}
	if !jsonEqual(nil, nil) {
		t.Fatal("null equals null")
	}
	if jsonEqual(nil, []byte(`["a"]`)) {
		t.Fatal("null must differ from populated")
	}
}

// mirrorAgrees is the heal guard: a mirror carrying the same value must
// never be rewritten (row churn + false provenance flips), a divergent or
// missing one must be.
func TestMirrorAgrees(t *testing.T) {
	t.Parallel()

	txt := "hello"
	tru := true
	if !mirrorAgrees(&txt, nil, nil, scalarValue{text: &txt}) {
		t.Fatal("equal text must agree")
	}
	other := "other"
	if mirrorAgrees(&other, nil, nil, scalarValue{text: &txt}) {
		t.Fatal("divergent text must not agree")
	}
	if mirrorAgrees(nil, nil, nil, scalarValue{text: &txt}) {
		t.Fatal("missing text slot must not agree")
	}
	if !mirrorAgrees(nil, &tru, nil, scalarValue{boolean: &tru}) {
		t.Fatal("equal bool must agree")
	}
	fals := false
	if mirrorAgrees(nil, &fals, nil, scalarValue{boolean: &tru}) {
		t.Fatal("divergent bool must not agree")
	}
	if !mirrorAgrees(nil, nil, []byte(`["a","b"]`), scalarValue{jsonb: []byte(`[ "a" , "b" ]`)}) {
		t.Fatal("semantically equal jsonb must agree")
	}
	if mirrorAgrees(nil, nil, []byte(`["a"]`), scalarValue{jsonb: []byte(`["a","b"]`)}) {
		t.Fatal("divergent jsonb must not agree")
	}
	// A mirror stored in the wrong slot never agrees.
	if mirrorAgrees(&txt, nil, nil, scalarValue{jsonb: []byte(`"hello"`)}) {
		t.Fatal("cross-kind slots must not agree")
	}
}
