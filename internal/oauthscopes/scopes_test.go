package oauthscopes

import "testing"

func scopeSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, value := range values {
		out[value] = true
	}
	return out
}

func TestGrantableScopes(t *testing.T) {
	grantable := scopeSet(Grantable())
	for _, want := range []string{
		OpenID,
		"agent.use",
		"api.read.content",
		"api.write.content",
		"api.write.comments",
		"api.write.media",
	} {
		if !grantable[want] {
			t.Fatalf("Grantable missing %s", want)
		}
	}
	for _, rejected := range []string{"agent.write", "agent.write.docs", "agent.write.wiki", "agent.write.editorial", "agent.write.records", "agent.write.*", "api.write.bookmarks", "api.write.me", "*"} {
		if grantable[rejected] {
			t.Fatalf("Grantable must not include %s", rejected)
		}
	}
}

func TestReadOnlyGrantableExcludesWriteScopes(t *testing.T) {
	readOnly := scopeSet(ReadOnlyGrantable())
	if !readOnly[OpenID] || !readOnly["agent.use"] || !readOnly["api.read.content"] {
		t.Fatalf("ReadOnlyGrantable missing baseline OAuth scopes: %v", readOnly)
	}
	for _, write := range UserConsentedWriteScopes {
		if readOnly[write] {
			t.Fatalf("ReadOnlyGrantable must not include %s", write)
		}
	}
}
