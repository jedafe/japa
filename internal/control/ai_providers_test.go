package control

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/jedafe/japa/internal/ai"
)

func TestGetAIProviderTypesIncludesSystemOneCapability(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/control/ai-providers/types", nil)

	(&Handlers{}).GetAIProviderTypes(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", recorder.Code, recorder.Body.String())
	}

	var body struct {
		Data struct {
			ProviderTypes []string `json:"provider_types"`
			Categories    []string `json:"categories"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if !slices.Contains(body.Data.ProviderTypes, ai.TypeSafeProviderType) {
		t.Errorf("provider types = %v, want typesafe", body.Data.ProviderTypes)
	}

	if !slices.Contains(body.Data.Categories, "classification") || !slices.Contains(body.Data.Categories, "moderation") {
		t.Errorf("categories = %v, want classification and moderation", body.Data.Categories)
	}
}
