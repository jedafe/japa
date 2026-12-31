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
