package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAuthMiddlewareUnauthenticatedJSONError(t *testing.T) {
	handler := AuthMiddleware(nil, nil, nil, nil, nil, "https://api.example.com")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("unauthenticated request reached the wrapped handler")
	}))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	if challenge := rec.Header().Get("WWW-Authenticate"); !strings.Contains(challenge, `resource_metadata="https://api.example.com/.well-known/oauth-protected-resource/api/v1/mcp"`) {
		t.Fatalf("WWW-Authenticate missing MCP resource metadata: %q", challenge)
	}

	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("error body is not JSON: %v", err)
	}
	if body.Error.Code != "unauthenticated" {
		t.Fatalf("error code = %q, want unauthenticated", body.Error.Code)
	}
}
