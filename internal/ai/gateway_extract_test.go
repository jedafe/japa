package ai

import "testing"

// Test-local response-key constants — mirror the canonical Raw keys without
// tripping duplication lint across the package's many fixtures.
const (
	testRespKeyText          = "text"
	testRespKeyGeneratedText = "generated_text"
	testRespKeyReply         = "reply"
)

func TestExtractTextAgentProviderCanonicalKeys(t *testing.T) {
	t.Parallel()

	for _, key := range []string{testRespKeyGeneratedText, testRespKeyReply} {
		resp := Response{Raw: map[string]any{key: "the persona comment body"}}

		if got := ExtractText(resp); got != "the persona comment body" {
			t.Errorf("ExtractText with %q key = %q, want the body", key, got)
		}
	}
}

func TestExtractTextStandardKeysTakePrecedence(t *testing.T) {
	t.Parallel()

	resp := Response{Raw: map[string]any{
		testRespKeyText:          "standard completion",
		testRespKeyGeneratedText: "agent output",
	}}

	if got := ExtractText(resp); got != "standard completion" {
		t.Errorf("ExtractText = %q, want standard keys to win when both present", got)
	}
}

func TestExtractTextEmptyKeysFallThrough(t *testing.T) {
	t.Parallel()

	resp := Response{Raw: map[string]any{
		testRespKeyText:          "",
		testRespKeyGeneratedText: "agent output",
	}}

	if got := ExtractText(resp); got != "agent output" {
		t.Errorf("ExtractText = %q, want empty standard keys to fall through to agent keys", got)
	}
}
