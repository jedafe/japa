package cookies

import "testing"

// Ref: sections/02-authentication-sessions.md (Environment-scoped cookie
// names amendment, 2026-12-11).

func TestDefaultPrefixPreservesHistoricalNames(t *testing.T) {
	// Production runs with zero configuration — these names are load-bearing
	// contract with every deployed client and must never drift.
	cases := map[string]string{
		Refresh(""):         "jc_refresh",
		Token(""):           "jc_token",
		OAuthState(""):      "jc_oauth_state",
		OAuthVerifier(""):   "jc_oauth_verifier",
		OAuthRedirect(""):   "jc_oauth_redirect",
		Refresh("jc"):       "jc_refresh",
		Token("jc"):         "jc_token",
		OAuthState("jc"):    "jc_oauth_state",
		OAuthVerifier("jc"): "jc_oauth_verifier",
		OAuthRedirect("jc"): "jc_oauth_redirect",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestEnvironmentPrefixIsolatesNames(t *testing.T) {
	// The isolation property: a distinct environment prefix must produce
	// names that share nothing with the default environment's, so a browser
	// carrying both sets never has them overwrite or be misread.
	if Refresh("jcstg") == Refresh("") || Token("jcstg") == Token("") {
		t.Error("prefixed names must differ from default names")
	}
	if got := Refresh("jcstg"); got != "jcstg_refresh" {
		t.Errorf("Refresh(jcstg) = %q, want jcstg_refresh", got)
	}
	if got := Token("jcstg"); got != "jcstg_token" {
		t.Errorf("Token(jcstg) = %q, want jcstg_token", got)
	}
}
