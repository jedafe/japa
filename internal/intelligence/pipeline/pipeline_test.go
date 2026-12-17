package pipeline

import "testing"

func TestJSONEqualSemanticComparison(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		a    string
		b    string
		want bool
	}{
		{"object order", `{"a":1,"b":{"c":2}}`, `{"b":{"c":2},"a":1}`, true},
		{"whitespace", `{"a": [1, 2]}`, "{\"a\":[1,2]}", true},
		{"decimal spelling", `{"confidence":1.0}`, `{"confidence":1}`, true},
		{"exponent spelling", `{"confidence":1e2}`, `{"confidence":100.0}`, true},
		{"array order matters", `[1,2]`, `[2,1]`, false},
		{"string differs from number", `{"a":"1"}`, `{"a":1}`, false},
		{"missing key", `{"a":1}`, `{"a":1,"b":2}`, false},
		{"malformed left", `{`, `{}`, false},
		{"malformed right", `{}`, `{`, false},
		{"trailing data", `{} {}`, `{}`, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := JSONEqual([]byte(tc.a), []byte(tc.b)); got != tc.want {
				t.Errorf("JSONEqual(%s, %s) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestPipelineEdgeKeysAndPayloads(t *testing.T) {
	t.Parallel()

	if got, want := RecordEdgeKey(TaskDedup, "rec-1"), "record:intel:dedup:rec-1"; got != want {
		t.Errorf("RecordEdgeKey = %q, want %q", got, want)
	}

	if got, want := PostPublishEdgeKey("rec-1", "domain-1"), "post_publish:rec-1:domain-1"; got != want {
		t.Errorf("PostPublishEdgeKey = %q, want %q", got, want)
	}

	payload, err := MarshalRecordPayload("rec-1", "channel-1", "", 7)
	if err != nil {
		t.Fatalf("MarshalRecordPayload: %v", err)
	}

	if !JSONEqual(payload, []byte(`{"version":"v1","record_id":"rec-1","channel_id":"channel-1","generation":7}`)) {
		t.Errorf("record payload = %s", payload)
	}

	postPayload, err := MarshalPostPublishPayload("rec-1", "domain-1", "scholarship", "")
	if err != nil {
		t.Fatalf("MarshalPostPublishPayload: %v", err)
	}

	if !JSONEqual(postPayload, []byte(`{"version":"v1","record_id":"rec-1","domain_id":"domain-1","entity_type":"scholarship"}`)) {
		t.Errorf("post-publish payload = %s", postPayload)
	}

	if !GenerationMatches(0, 3) {
		t.Error("GenerationMatches rejected legacy generation-zero payload")
	}

	if !GenerationMatches(3, 3) {
		t.Error("GenerationMatches rejected current generation")
	}

	if GenerationMatches(2, 3) {
		t.Error("GenerationMatches accepted stale generation")
	}
}
