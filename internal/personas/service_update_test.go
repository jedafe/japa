package personas

import (
	"strings"
	"testing"
)

// TestPersonaUsernamePattern covers the admin-rename validation rule —
// the same shape auth.ValidateUsername enforces for member signups.
func TestPersonaUsernamePattern(t *testing.T) {
	valid := []string{"fx_guru", "intel-visa", "ci-changelog", "AdaOra9", "abc", "a-b", strings30("a"), "a1_"}
	invalid := []string{"", "ab", "a b", "a.b", "a@b", "a/b", strings31("a"), "héllo"}

	for _, u := range valid {
		if !personaUsernamePattern.MatchString(u) {
			t.Errorf("username %q should be valid", u)
		}
	}
	for _, u := range invalid {
		if personaUsernamePattern.MatchString(u) {
			t.Errorf("username %q should be invalid", u)
		}
	}
}

func strings30(s string) string {
	for len(s) < 30 {
		s += "a"
	}
	return s
}

func strings31(s string) string {
	for len(s) < 31 {
		s += "a"
	}
	return s
}

func TestProvisionVoiceSlugNormalizesPersonaHandle(t *testing.T) {
	t.Parallel()

	if got := provisionVoiceSlug("Ada_Ora9", 1); got != "ada-ora9-voice" {
		t.Fatalf("provisionVoiceSlug = %q, want normalized catalog slug", got)
	}
	if got := provisionVoiceSlug("Ada_Ora9", 2); got != "ada-ora9-voice-2" {
		t.Fatalf("provisionVoiceSlug attempt 2 = %q, want suffixed catalog slug", got)
	}
	if got := provisionVoiceSlug(strings.Repeat("a", 80), 99); len(got) > 64 {
		t.Fatalf("provisionVoiceSlug length = %d, want <= 64", len(got))
	}
}

func TestProvisionVoicePromptOverrideOnlyForExistingVoiceSelection(t *testing.T) {
	t.Parallel()

	if got := provisionVoicePromptOverride("  custom tone  ", false); got == nil || *got != "custom tone" {
		t.Fatalf("override = %v, want trimmed prompt", got)
	}
	if got := provisionVoicePromptOverride("custom tone", true); got != nil {
		t.Fatalf("created-voice override = %q, want nil", *got)
	}
	if got := provisionVoicePromptOverride("   ", false); got != nil {
		t.Fatalf("blank override = %q, want nil", *got)
	}
}

func TestNormalizeVoicePromptPatchPreservesEmptySentinel(t *testing.T) {
	t.Parallel()

	blank := "  custom  "
	if got := normalizeVoicePromptPatch(&blank); got == nil || *got != "custom" {
		t.Fatalf("normalizeVoicePromptPatch = %v, want trimmed prompt", got)
	}
	blank = "   "
	if got := normalizeVoicePromptPatch(&blank); got == nil || *got != "" {
		t.Fatalf("empty sentinel = %v, want non-nil empty string", got)
	}
	if got := normalizeVoicePromptPatch(nil); got != nil {
		t.Fatalf("omitted patch = %v, want nil", *got)
	}
}

func TestValidatePersonaWebsiteURLRequiresHTTPURL(t *testing.T) {
	t.Parallel()

	valid := []string{"", "https://example.com/path", "http://example.com", "HTTPS://example.com"}
	for _, value := range valid {
		if err := validatePersonaWebsiteURL(&value); err != nil {
			t.Errorf("website %q should be valid: %v", value, err)
		}
	}
	invalid := []string{"javascript:alert(1)", "data:text/html,x", "example.com", "http://", "https:example.com", "https://" + strings.Repeat("a", 2050)}
	for _, value := range invalid {
		if err := validatePersonaWebsiteURL(&value); err == nil {
			t.Errorf("website %q should be invalid", value)
		}
	}
}

func TestValidateVoicePromptCountsTrimmedRunes(t *testing.T) {
	t.Parallel()

	prompt := strings.Repeat("é", maxVoicePromptLen)
	if err := validateVoicePrompt(&prompt); err != nil {
		t.Fatalf("%d non-ASCII characters should fit the character budget: %v", maxVoicePromptLen, err)
	}
	padded := "  " + prompt + "  "
	if err := validateVoicePrompt(&padded); err != nil {
		t.Fatalf("surrounding whitespace should not consume the prompt budget: %v", err)
	}
	prompt += "é"
	if err := validateVoicePrompt(&prompt); err == nil {
		t.Fatal("prompt over the character budget should be invalid")
	}
}
