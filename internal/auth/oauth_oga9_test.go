package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// TestOGA9Provider_Exchange verifies the full authorization-code flow against
// a mock OGA9 IdP: form-encoded token exchange with PKCE, envelope-wrapped
// userinfo, and the sub claim surfacing as the provider user id (ADR-028 /
// ADR-141 §3).
func TestOGA9Provider_Exchange(t *testing.T) {
	var gotVerifier, gotSecret string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/oauth/token" && r.Method == http.MethodPost:
			if err := r.ParseForm(); err != nil {
				t.Fatalf("token form parse: %v", err)
			}
			gotVerifier = r.Form.Get("code_verifier")
			gotSecret = r.Form.Get("client_secret")
			if r.Form.Get("grant_type") != "authorization_code" {
				t.Errorf("grant_type = %q, want authorization_code", r.Form.Get("grant_type"))
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "oga9-access-token",
				"token_type":   "Bearer",
				"expires_in":   3600,
			})
		case r.URL.Path == "/oauth/userinfo":
			if r.Header.Get("Authorization") != "Bearer oga9-access-token" {
				t.Errorf("userinfo bearer = %q", r.Header.Get("Authorization"))
			}
			w.Header().Set("Content-Type", "application/json")
			// Envelope-wrapped per OGA9's httpx contract.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"sub":            "oga9-user-uuid-1234",
					"email":          "member@example.org",
					"name":           "Ada Member",
					"email_verified": true,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := &oga9Provider{
		clientID:     "japa-client",
		clientSecret: "the-secret",
		baseURL:      srv.URL,
		redirectURL:  "https://japa.example.com/api/v1/auth/oauth/oga9/callback",
	}

	// AuthURL shape — authorization-code + PKCE.
	u, err := url.Parse(p.AuthURL("state-xyz", "challenge-abc"))
	if err != nil {
		t.Fatalf("auth url parse: %v", err)
	}
	q := u.Query()
	if u.Path != "/oauth/authorize" {
		t.Errorf("auth path = %q", u.Path)
	}
	if q.Get("response_type") != "code" || q.Get("code_challenge") != "challenge-abc" ||
		q.Get("code_challenge_method") != "S256" || q.Get("state") != "state-xyz" {
		t.Errorf("auth params wrong: %s", q.Encode())
	}

	info, err := p.Exchange(context.Background(), "the-code", "the-verifier", "")
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if info.Provider != "oga9" || info.ProviderUserID != "oga9-user-uuid-1234" {
		t.Errorf("identity = %s/%s", info.Provider, info.ProviderUserID)
	}
	if info.Email != "member@example.org" || info.Name != "Ada Member" || !info.EmailVerified {
		t.Errorf("claims wrong: %+v", info)
	}
	if gotVerifier != "the-verifier" || gotSecret != "the-secret" {
		t.Errorf("token exchange missing pkce/secret: verifier=%q secret=%q", gotVerifier, gotSecret)
	}
}

// TestOGA9Provider_MissingSub rejects a userinfo response without the sub
// claim — the identity link would be meaningless.
func TestOGA9Provider_MissingSub(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/oauth/token" {
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "token_type": "Bearer"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"email": "x@y.z"}})
	}))
	defer srv.Close()

	p := &oga9Provider{clientID: "c", clientSecret: "s", baseURL: srv.URL}
	if _, err := p.Exchange(context.Background(), "code", "verifier", ""); err == nil ||
		!strings.Contains(err.Error(), "sub") {
		t.Errorf("missing-sub accepted or wrong error: %v", err)
	}
}
