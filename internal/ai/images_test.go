package ai

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// providerBeta names the fallback provider in dispatcher tests.
const providerBeta = "beta"

// stubImageProvider implements Provider (inert) + ImageGenerator with
// scripted per-provider failure, for dispatcher fallback tests.
type stubImageProvider struct {
	name     string
	err      error
	calls    int
	succeeds bool
}

func (s *stubImageProvider) Name() string                                       { return s.name }
func (s *stubImageProvider) Models() []ModelInfo                                { return nil }
func (s *stubImageProvider) FetchModels(_ context.Context) ([]ModelInfo, error) { return nil, nil }
func (s *stubImageProvider) VerifyWebhookSignature(_ []byte, _ string) error    { return nil }
func (s *stubImageProvider) SupportsGenerativeDispatch() bool                   { return false }

func (s *stubImageProvider) Send(_ context.Context, _ Request) (Response, error) {
	return Response{}, errors.New("image-only provider")
}

func (s *stubImageProvider) ChatWithTools(_ context.Context, _ ChatWithToolsRequest) (ChatWithToolsResponse, error) {
	return ChatWithToolsResponse{}, errors.New("image-only provider")
}

func (s *stubImageProvider) GenerateImage(_ context.Context, _ ImageGenerationRequest) (ImageGenerationResult, error) {
	s.calls++
	if s.err != nil {
		return ImageGenerationResult{}, s.err
	}

	return ImageGenerationResult{
		Images:   []GeneratedImage{{PNGBytes: []byte{1}, MIMEType: imageMIMETypePNG}},
		Provider: s.name,
	}, nil
}

func TestDispatchImageClientErrorDoesNotFallBack(t *testing.T) {
	t.Parallel()

	// A content-policy refusal (400-class) from provider A must NEVER be
	// shopped to provider B — the identical prompt fails everywhere, and
	// falling back would shop past a correct refusal (spec §6.4).
	first := &stubImageProvider{name: "alpha", err: &HTTPStatusError{Status: 400, Body: "content_policy_violation"}}
	second := &stubImageProvider{name: providerBeta, succeeds: true}

	disp := NewDispatcher()
	disp.RegisterProvider("image_generation", first)
	disp.RegisterProvider("image_generation", second)

	_, err := disp.DispatchImage(context.Background(), ImageGenerationRequest{Prompt: "x", Count: 1})
	if err == nil {
		t.Fatal("expected the refusal to surface")
	}

	if second.calls != 0 {
		t.Fatalf("moderation refusal fell back to the next provider: %d calls", second.calls)
	}

	if !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("rejection should be labeled as such: %v", err)
	}
}

func TestDispatchImageServiceErrorFallsBack(t *testing.T) {
	t.Parallel()

	// Provider-specific failures (5xx, quota, auth) DO fall back — the
	// fallback posture is correct for everything except client-error
	// refusals.
	first := &stubImageProvider{name: "alpha", err: &HTTPStatusError{Status: 500, Body: "internal"}}
	second := &stubImageProvider{name: providerBeta, succeeds: true}

	disp := NewDispatcher()
	disp.RegisterProvider("image_generation", first)
	disp.RegisterProvider("image_generation", second)

	result, err := disp.DispatchImage(context.Background(), ImageGenerationRequest{Prompt: "x", Count: 1})
	if err != nil {
		t.Fatalf("fallback should have succeeded: %v", err)
	}

	if result.Provider != providerBeta {
		t.Fatalf("expected fallback provider, got %s", result.Provider)
	}
}

func TestDispatchImageSkipsIncapableProviders(t *testing.T) {
	t.Parallel()

	// A chat-only provider row misconfigured into the image_generation
	// category is skipped, not mistaken for a generation backend.
	incapable := &errorAgentProvider{name: "chat-only"}
	capable := &stubImageProvider{name: providerBeta, succeeds: true}

	disp := NewDispatcher()
	disp.RegisterProvider("image_generation", incapable)
	disp.RegisterProvider("image_generation", capable)

	result, err := disp.DispatchImage(context.Background(), ImageGenerationRequest{Prompt: "x", Count: 1})
	if err != nil {
		t.Fatalf("capable provider should have served: %v", err)
	}

	if result.Provider != providerBeta {
		t.Fatalf("wrong provider: %s", result.Provider)
	}
}

func TestNormalizeImageStyle(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw   string
		want  string
		valid bool
	}{
		{"", ImageStyleIllustrative, true},
		{"illustrative", ImageStyleIllustrative, true},
		{"photographic", ImageStylePhotographic, true},
		{"cinematic", "", false},
		{"photo", "", false},
		{"PHOTOGRAPHIC", "", false}, // style values are exact — never coerced
	}

	for _, tc := range cases {
		got, valid := NormalizeImageStyle(tc.raw)
		if got != tc.want || valid != tc.valid {
			t.Fatalf("NormalizeImageStyle(%q) = (%q, %v), want (%q, %v)", tc.raw, got, valid, tc.want, tc.valid)
		}
	}
}

func TestWrapEditorialImagePromptIllustrativeDefault(t *testing.T) {
	t.Parallel()

	wrapped := WrapEditorialImagePrompt("a lighthouse at dusk", ImageStyleIllustrative)

	if !strings.Contains(wrapped, "Flat or painterly illustrative style") {
		t.Fatalf("illustrative directive missing: %s", wrapped)
	}

	if !strings.Contains(wrapped, "a lighthouse at dusk") {
		t.Fatal("subject not appended")
	}
}

func TestWrapEditorialImagePromptPhotographic(t *testing.T) {
	t.Parallel()

	wrapped := WrapEditorialImagePrompt("a coastal city hillside at golden hour", ImageStylePhotographic)

	// The photographic directive, and the tightening that makes the style
	// honest: people are absolutely forbidden (any photographic human is
	// photorealistic by construction) and named real landmarks are
	// forbidden (a generated depiction of a real place is a false visual
	// claim) — spec §6.4/§3.2.
	for _, required := range []string{
		"Photorealistic documentary editorial photography",
		"no people whatsoever",
		"no specific named landmarks",
		"a coastal city hillside at golden hour",
	} {
		if !strings.Contains(wrapped, required) {
			t.Fatalf("photographic wrapper missing %q:\n%s", required, wrapped)
		}
	}

	if strings.Contains(wrapped, "Flat or painterly") {
		t.Fatal("photographic wrapper must not carry the illustrative directive")
	}
}

func TestWrapEditorialImagePromptUnknownStyleFallsBackToIllustrative(t *testing.T) {
	t.Parallel()

	// Every caller validates through NormalizeImageStyle at its boundary,
	// but the wrapper itself never produces an unwrapped prompt — an
	// unrecognized value renders illustrative rather than skipping the
	// constraints.
	wrapped := WrapEditorialImagePrompt("subject", "bogus")

	if !strings.Contains(wrapped, "STRICT CONSTRAINTS") || !strings.Contains(wrapped, "Flat or painterly") {
		t.Fatalf("unknown style did not fall back to the illustrative wrapper: %s", wrapped)
	}
}
